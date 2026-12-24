# Swarm to Google Calendar sync: design

| | |
|---|---|
| **Status** | Ready to build. Phase 0 checks must pass before go-live. |
| **Stack** | Go, GitHub Actions |
| **Repos** | This public repo holds the code. A private repo, `swarm-calendar-sync-runner`, holds the schedule and secrets. |

## Working rules

1. Work in the phase order in section 9. Stop at each **STOP** marker for the owner's approval.
2. Items marked **Unverified** are assumptions. Check them in Phase 0. If one is wrong, follow the fallback given.
3. Never print, log or commit a token or client secret.
4. Never write to the real calendar unless a phase says to and the owner has approved it.
5. This repo is public. Never commit real check-ins, venues, check-in IDs or calendar data. Tests and docs use made-up values.
6. Keep it simple. Features not in this document need a decision first.

---

## 1. Problem

An IFTTT applet adds a Google Calendar event for each Foursquare/Swarm check-in. The calendar serves as a historical record of places visited. The applet has three problems:

- **Garbled events.** It sends the check-in as a sentence to Google's natural-language "Quick Add". A check-in at "24 Hour Diner" at 9:15 AM becomes a 24-hour event titled "Diner at 9:15AM", with the location "9:15AM".
- **Private check-ins are skipped.** The applet's own description says it only works with public check-ins.
- **Late check-ins are a risk.** Swarm lets people add a check-in days or weeks after the visit, from suggestions in the app. These must be captured on the date of the visit.

## 2. Goals and non-goals

**Goals**

- G1. Every check-in added after go-live appears once on the owner's existing calendar, at the time of the visit.
- G2. Late check-ins are caught, up to at least 2 weeks after the visit.
- G3. Running the job any number of times gives the same result: no duplicates.
- G4. Failures are visible by email. The job never fails silently while reporting success.
- G5. A one-time cleanup repairs the existing garbled events, with a preview, a backup and a way to undo it.

**Non-goals**

- Real-time sync. An hourly run is fine.
- Copying later edits or deletions from Swarm to the calendar. The sync only adds events.
- A database, web UI, public endpoint or webhook.
- Support for other users.

## 3. Decisions

| # | Decision | Reason |
|---|---|---|
| D1 | GitHub Actions on a schedule | No server or endpoint, failure emails, 90-day logs. Cloudflare's free 10 ms CPU limit was too tight. Vercel was close, but its free tier keeps logs for 1 hour and its scheduler is in beta. |
| D2 | Go, standard library only | Only a few HTTP endpoints are needed. No third-party packages means faster builds and less supply-chain risk in a job that holds tokens. |
| D3 | Stateless: compare both sides on every run | Every run is identical, and missed runs fix themselves. |
| D4 | Check-in ID is the calendar event ID | Makes duplicates detectable without storing anything. |
| D5 | Go-live cutoff is based on when a check-in was *added*, not the visit date | Avoids duplicating IFTTT's events, while still catching late check-ins for visits before go-live. |
| D6 | Structured `events.insert`, never Quick Add | Removes the cause of the garbled events. |
| D7 | Existing calendar, not a new one | Keeps the whole history in one place. |
| D8 | Cleanup runs locally, not in GitHub Actions | Its reports contain location history, which should not end up in CI logs or artifacts. |
| D9 | Public code repo, private runner repo | Actions logs in a public repo are public, and check-in IDs and run history reveal when someone is out. GitHub also turns off schedules in public repos after 60 days without activity. |
| D10 | Include private and friends-only check-ins | The calendar is a complete personal record. |

## 4. Event format

| Field | Value |
|---|---|
| Title | Venue name only, exactly as Foursquare returns it |
| Start | The actual moment of the check-in (`createdAt`) |
| End | Start + 15 minutes |
| Location | Venue name, then address: `Example Cafe, 100 Example St, San Francisco, CA 94103` |
| Description | Comment (if any), then a link to the check-in. If there is no check-in link, use a link to the place. For check-ins in another time zone, add the local time. |
| Later edits in Swarm | Ignored |

Defaults:

| Field | Value | Reason |
|---|---|---|
| Availability | Free (`transparency: "transparent"`) | A record of the past should not block time |
| Reminders | None (`useDefault: false`, `overrides: []`) | Same |

### Example

Check-in at 7:00 PM in Tokyo, seen from San Francisco:

```
Title:        Example Cafe
When:         2:00 AM to 2:15 AM Pacific (same moment as 7:00 PM in Tokyo)
Location:     Example Cafe, 1-1 Example, Tokyo, Japan
Description:  Great coffee
              Local time: Tue Dec 22, 7:00 PM (UTC+09:00)
              <link to check-in>
```

### Field rules

- **Link.** Call `GET /v2/checkins/{id}` once per *new* check-in and use `checkinShortUrl`. If the call succeeds but has no link, fall back to `https://foursquare.com/v/{venue.id}`. If the call fails after retries, do not create the event. Count it as failed so the next run retries it. Otherwise a brief outage would leave the wrong link permanently.
- **Local time line.** Add it only when the check-in's `timeZoneOffset` (minutes) differs from the offset of `HOME_TZ` *at that moment*. Comparing at that moment handles daylight saving time.
- **No venue.** Skip it and log the ID. This is not a failure.
- **No address.** Use the venue name alone.
- **Private extended properties.** Set `app=swarm-calendar-sync` and `checkinId=<id>`, so the project's events can be found later.

## 5. Sync design

```
hourly cron
   |
   v
1. Fetch the newest 250 check-ins            (Foursquare, 1 call)
2. Keep those added after SYNC_ADDED_AFTER   (decoded from the ID)
3. List calendar events covering their dates (Google, usually 1 call)
4. For each check-in with no matching event ID:
      fetch its details for the link, build the event, insert it
5. Log counts. Exit non-zero if anything failed.
```

### Details

**Step 1: fetch.** `GET https://api.foursquare.com/v2/users/self/checkins?limit=250&offset=0&v=YYYYMMDD`. Do not send `afterTimestamp` or `sort`. They are undocumented on this endpoint, and one developer reported they are ignored. Covering 14 days with 250 check-ins allows about 17 a day.

If the list comes back empty, treat it as a failure. The account has history, so an empty list means something is wrong.

**Step 2: cutoff.** Check-in IDs are 24 hex characters, and the first 8 appear to be the creation time in Unix seconds. Tested code:

```go
func AddedAt(id string) (time.Time, error) {
	b, err := hex.DecodeString(id)
	if err != nil || len(b) != 12 {
		return time.Time{}, fmt.Errorf("unexpected check-in ID format: %q", id)
	}
	return time.Unix(int64(binary.BigEndian.Uint32(b[:4])), 0).UTC(), nil
}
```

An ID that does not decode is an error, not a skip.

**Step 3: list events.** `events.list` with:

- `timeMin` and `timeMax`: earliest and latest check-in, padded by a day each side
- `showDeleted=true`, so events the owner deleted are not recreated
- `singleEvents=false`, `maxResults=2500`, and follow `nextPageToken`
- `fields=items(id,status),nextPageToken`, to avoid pulling other calendar content

If no check-ins pass step 2, skip steps 3 and 4.

**Step 4: insert.** Treat HTTP 409 as "already exists". Do not rely on it alone: Google's docs warn that ID collisions may not be detected at creation. That is why step 3 exists, and why the workflow must not run twice at once.

**Errors**

| Case | Behavior |
|---|---|
| 429, 5xx or network error | Up to 3 attempts with increasing delay. Respect `Retry-After`. |
| 401 or 403 from either API, or `invalid_grant` from Google | Stop at once with a clear message naming which sign-in to redo |
| One check-in fails | Log it, continue with the rest, exit non-zero at the end |
| Foursquare returns HTTP 200 with `meta.code` other than 200 | Treat as a failure |

**Logging.** Log counts and check-in IDs only. Do not log venue names, comments, addresses or response bodies.

**Token leak to prevent.** Foursquare's token travels in the URL query string, and Go's HTTP errors include the full URL. This was tested: a plain connection error printed the token. Remove the query string from every `*url.Error` before returning it, and add a test:

```go
func redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		if u, e := url.Parse(ue.URL); e == nil {
			u.RawQuery = ""
			ue.URL = u.String()
		}
	}
	return err
}
```

## 6. Repo layout

```
cmd/sync/       hourly job; flag: --dry-run
cmd/cleanup/    one-time repair; subcommands: plan, apply, restore
cmd/auth/       local sign-in helper; argument: foursquare | google
cmd/probe/      Phase 0 checks, read-only
internal/foursquare/   API client and types
internal/gcal/         API client and types
internal/event/        check-in -> calendar event (pure, shared by sync and cleanup)
internal/match/        cleanup matching rules (pure)
.github/workflows/ci.yml       go vet and go test on push; uses no secrets
.gitignore                     .env, out/
README.md                      setup, operations, how to renew each sign-in
```

The private `swarm-calendar-sync-runner` repo holds only `.github/workflows/sync.yml` and the Actions secrets. It runs this repo's code at a pinned commit, so a push here cannot reach the secrets until the pin is updated on purpose.

Import `time/tzdata` so time zones work on any machine.

### Configuration

All of this lives in the runner repo.

| Name | Where | Notes |
|---|---|---|
| `FOURSQUARE_TOKEN` | Actions secret | |
| `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `GOOGLE_REFRESH_TOKEN` | Actions secrets | |
| `CALENDAR_ID` | Workflow file | `primary` |
| `HOME_TZ` | Workflow file | IANA name, such as `America/Los_Angeles` |
| `SYNC_ADDED_AFTER` | Workflow file | RFC 3339 UTC. The job must refuse to run if it is missing or invalid. Use a recent time for dry runs, then set the real value at go-live. |

Foursquare's client ID and secret are only needed locally for sign-in. They do not go into Actions.

### Workflow (in the runner repo)

The `schedule` block is added at go-live. Until then the workflow only runs by hand.

```yaml
name: sync
on:
  schedule:
    - cron: "23 * * * *"   # avoid the top of the hour, when GitHub is busiest
  workflow_dispatch:
    inputs:
      dry_run:
        description: Show what would be added, without adding it
        type: boolean
        default: true
permissions:
  contents: read
concurrency:
  group: sync
  cancel-in-progress: false
jobs:
  sync:
    runs-on: ubuntu-latest
    timeout-minutes: 5
    steps:
      - uses: actions/setup-go@<commit SHA>
        with:
          go-version: <version in go.mod>
          cache: false
      - run: go run github.com/jamietsao/swarm-calendar-sync/cmd/sync@<commit SHA> --dry-run=${{ inputs.dry_run || false }}
        env:
          FOURSQUARE_TOKEN: ${{ secrets.FOURSQUARE_TOKEN }}
          GOOGLE_CLIENT_ID: ${{ secrets.GOOGLE_CLIENT_ID }}
          GOOGLE_CLIENT_SECRET: ${{ secrets.GOOGLE_CLIENT_SECRET }}
          GOOGLE_REFRESH_TOKEN: ${{ secrets.GOOGLE_REFRESH_TOKEN }}
          CALENDAR_ID: primary
          HOME_TZ: America/Los_Angeles
          SYNC_ADDED_AFTER: "<RFC 3339 time>"
```

Pin `setup-go` and the sync code to full commit SHAs.

**Cost.** Hourly is 744 runs in a 31-day month. Each run is billed as at least 1 minute, against 2,000 free private-repo minutes a month, shared with the account's other private repos.

## 7. Sign-in setup (one time)

**Foursquare**

1. Create an app in the Foursquare developer console, with redirect URL `http://localhost:8788/foursquare`.
2. Put the client ID and secret in `.env`, then run `go run ./cmd/auth foursquare`.

**Google**

1. Using the Google account that owns the calendar, create a new Google Cloud project and enable the Calendar API.
2. Set the app's user type to **Personal**. This choice is permanent for the project. It avoids app verification and the 7-day sign-in expiry that applies to "External" apps in "Testing".
3. Create an OAuth client that allows the redirect `http://localhost:8788/google`. Google's help page does not say which client type Personal setup creates, so check this in the console.
4. Put the client ID and secret in `.env`, then run `go run ./cmd/auth google`.

**The `cmd/auth` helper** listens on localhost only, checks the OAuth `state` value, asks Google for `access_type=offline`, `prompt=consent` and only the `calendar.events` scope, and writes the token to `.env` with file mode 0600. It never prints a token.

**Copy to the runner repo's secrets** without putting values in shell history. For example, pipe each value into `gh secret set NAME --repo <owner>/swarm-calendar-sync-runner`.

| Endpoint | URL |
|---|---|
| Foursquare authorize | `https://foursquare.com/oauth2/authenticate` |
| Foursquare token | `https://foursquare.com/oauth2/access_token` |
| Google authorize | `https://accounts.google.com/o/oauth2/v2/auth` |
| Google token | `https://oauth2.googleapis.com/token` |

## 8. One-time cleanup design

Principle: **preview, approve, back up, change, verify.** Everything runs on the owner's machine and writes to `out/`, which is gitignored.

### `cleanup plan` (read-only)

1. **Fetch the full check-in history**, 250 at a time, using `offset`. Reports conflict on whether paging works past a few hundred results. Remove duplicates by ID, stop when a page adds nothing new, and compare the total with `response.checkins.count`. If it falls short, try paging with `beforeTimestamp`. If it is still short, say so clearly in the report.
2. **Fetch calendar events** from the first check-in to now.
3. **Look at the real data first.** Print a count of the title and location patterns found. The rules below come from three examples, so adjust them if the data disagrees.
4. **Match and classify.**

Known patterns:

| Type | Title | Location | Length |
|---|---|---|---|
| Healthy, with comment | `"<comment>" at <venue>` | `<venue>` | 15 min |
| Healthy, no comment | `"" at <venue>` | `<venue>` | 15 min |
| Garbled | `Diner at 9:15AM` | `9:15AM` | 24 hours, from midnight |

| Class | Rule | Action |
|---|---|---|
| Healthy | Title matches a healthy pattern and the start is within 2 minutes of the check-in | None |
| **Garbled, certain** | Location is only a clock time, or the event lasts 23 hours or more; **and** exactly one check-in on that local date matches the time in the title and shares a word with the venue name | **Fix** |
| Garbled, uncertain | Looks garbled, but has zero or several possible check-ins | Report only |
| Travel | Healthy, but shifted by the time zone difference | Report only |
| Edited by hand | Has guests, repeats, has a description, or was updated well after it was created | Report only |
| Missing | Check-in with no event | Report only, with a likely reason (private, or added late) |

Outputs: `out/report.md` with before and after for each fix, and `out/plan.json` for the next step.

**STOP.** The owner reviews the report and decides whether to add any of the missing check-ins.

### `cleanup apply`

- Reads only `plan.json` and changes only entries marked as fixes.
- Before the first change, saves the full original events to `out/backup-<timestamp>.json`.
- `--limit 3` comes first. The owner checks those three in the calendar before the rest.
- Uses `events.patch` with the section 4 format and `sendUpdates=none`. The event keeps its ID.
- Sends the event's `etag` in an `If-Match` header, so an event changed since the plan is skipped, not overwritten.
- Sets `date` to `null` when writing `dateTime`, in case an old event is stored as all-day.
- `--add-missing` adds approved missing check-ins, using the check-in ID as the event ID.
- Safe to rerun after an interruption.

### `cleanup restore <backup file>`

Puts the changed fields back to their original values.

## 9. Phases

### Phase 0: access and checks

The owner completes section 7. Then `cmd/probe` (read-only) tests the assumptions and prints pass or fail. Before running it, the owner adds one late check-in in Swarm for a visit at least a day old.

| # | Assumption | Status | Check | If wrong |
|---|---|---|---|---|
| A1 | The ID contains the time the check-in was *added* | Matched on 2 public samples, neither a late check-in | The late check-in's ID decodes to about now | Use a baseline file in the private runner repo: commit the IDs of the newest 500 check-ins at go-live and sync only IDs not in it |
| A2 | `createdAt` is the time of the *visit* for late check-ins | **Unverified** | The late check-in's `createdAt` is the visit date | Look for the visit time in `checkins/{id}`. If it is not there, stop and ask the owner. |
| A3 | Late check-ins appear in the newest 250 | **Unverified.** The docs don't state the order. | The late check-in is in the first page | Page further back |
| A4 | `checkins/{id}` returns `checkinShortUrl` | Reported by a developer, not in Foursquare's docs | Field is present, and the link opens | Use the place link |
| A5 | These endpoints are free | Foursquare's pricing page groups check-ins as free, without naming the exact paths | Check the usage dashboard after a day | Ask the owner |

**STOP.** Share the results with the owner before continuing.

### Phase 1: build the sync

Build `internal/foursquare`, `internal/gcal`, `internal/event`, `cmd/sync` and the CI workflow here, plus the manual-only sync workflow in the runner repo. Test against fake HTTP servers, never the real calendar. This can start before Phase 0 finishes.

Required tests:

- Titles are never reinterpreted: `24 Hour Diner`, `Lunch at 3:15PM Cafe`, non-English names, emoji
- Missing venue, address or comment
- Travel time line, including either side of a daylight saving change
- ID decoding, including malformed IDs
- Late check-in: visit before the cutoff, added after it, is synced
- Check-in added before the cutoff is not synced
- Second run adds nothing; a deleted event is not recreated; 409 counts as existing
- One failure in several: the rest are added and the exit code is non-zero
- Empty Foursquare list fails
- Tokens never appear in errors or logs
- `--dry-run` makes no write calls

**Done when** all tests pass and a manual dry run in Actions succeeds with real tokens.

### Phase 2: go live

**STOP.** Do this with the owner, a few hours or more after their last check-in.

1. Confirm the latest check-in is already on the calendar through IFTTT.
2. Turn off the IFTTT applet. In the runner repo, set `SYNC_ADDED_AFTER` to that moment, commit and push.
3. The owner checks in somewhere. Run the workflow with `dry_run` off. Check every field against section 4.
4. Run it again. It must add nothing.
5. Delete that event and run again. It must not come back.
6. The owner adds a late check-in. It must appear on the visit date.
7. In GitHub notification settings, turn on email for failed Actions runs. Test it by temporarily breaking a secret.
8. Add the hourly `schedule` block, and confirm the first scheduled run succeeds.

**Rollback.** Run `gh workflow disable sync` against the runner repo and turn the IFTTT applet back on. Events added by this project can be found by their `app` property.

### Phase 3: cleanup

Build and run section 8. Start only after the sync has run cleanly for a few days, so that problems in one are not confused with the other.

**Done when** every "garbled, certain" event is fixed, the owner has decided on the rest, and a new `plan` finds nothing left to fix.

## 10. Risks

| Risk | Mitigation |
|---|---|
| A sign-in expires or is revoked. Google drops tokens that are unused for 6 months or revoked. Foursquare's docs don't state an expiry. | The job fails, GitHub emails the owner, and the README explains how to renew it |
| GitHub delays or drops a scheduled run | The next run catches up |
| The schedule stops without failing, so no email is sent | Accepted. The schedule lives in the private runner repo because GitHub turns off schedules in *public* repos after 60 days without activity. |
| Foursquare changes or retires the v2 API | The job fails visibly. Existing events are unaffected. |
| Cleanup damages good events | Strict matching, preview, backup, three-event trial, `etag` check, restore |
| Location history leaks | Runs and logs stay in the private runner repo, no personal details in logs, cleanup stays local, only made-up data in this repo |

## 11. Open decision

Healthy old events keep titles like `"" at Example Cafe`, while new ones will be `Example Cafe`. Should the cleanup also retitle the old ones? Decide before Phase 3. Default: leave them alone.

## 12. Sources

- Foursquare: [Get User Checkins](https://docs.foursquare.com/developer/reference/get-user-checkins), [Get Checkin Details](https://docs.foursquare.com/developer/reference/get-checkin-details), [upcoming changes and pricing](https://docs.foursquare.com/developer/reference/upcoming-changes)
- Foursquare sign-in steps and sample responses: [Terence Eden's walkthrough, June 2026](https://shkspr.mobi/blog/2026/06/using-foursquares-api-to-post-location-checkins-to-social-media/)
- Report that date filters are ignored: [kevinmorenome/Life PR 97](https://github.com/kevinmorenome/Life/pull/97). Conflicting report on offset paging: [airalcorn2/swarm-explorer](https://github.com/airalcorn2/swarm-explorer)
- Google: [events.insert](https://developers.google.com/workspace/calendar/api/v3/reference/events/insert), [events.list](https://developers.google.com/workspace/calendar/api/v3/reference/events/list), [events.patch](https://developers.google.com/workspace/calendar/api/v3/reference/events/patch), [Personal user type](https://support.google.com/cloud/answer/15549945), [token expiry rules](https://developers.google.com/identity/protocols/oauth2)
- GitHub: [schedule and manual triggers](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows), [Actions billing](https://docs.github.com/en/billing/concepts/product-billing/github-actions), [log retention](https://docs.github.com/en/organizations/managing-organization-settings/configuring-the-retention-period-for-github-actions-artifacts-and-logs-in-your-organization)
- Similar project, useful as a reference: [orvn/foursquare-calendar-relay](https://github.com/orvn/foursquare-calendar-relay) (JavaScript, Apache 2.0). Its scheduled sync filters on `createdAt`, so it would miss late check-ins.
