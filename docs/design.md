# Swarm to Google Calendar sync: design

| | |
|---|---|
| **Status** | Live since December 24, 2026 |
| **Stack** | Go, GitHub Actions |
| **Repos** | This public repo holds the code. A private repo, `swarm-calendar-sync-runner`, holds the schedule and secrets. |

## Working rules

1. Never print, log or commit a token or client secret.
2. This repo is public. Never commit real check-ins, venues, check-in IDs or calendar data. Tests and docs use made-up values.
3. Test against fake servers. Changing existing events in the real calendar needs the owner's approval first.
4. Keep it simple. Features not in this document need a decision first.

---

## 1. Problem

This project replaces an IFTTT applet that added a Google Calendar event for each Foursquare/Swarm check-in. The calendar serves as a historical record of places visited. The applet had three problems:

- **Garbled events.** It sent the check-in as a sentence to Google's natural-language "Quick Add". A check-in at "24 Hour Diner" at 9:15 AM became a 24-hour event titled "Diner at 9:15AM", with the location "9:15AM".
- **Private check-ins were skipped.** The applet's own description says it only works with public check-ins.
- **Late check-ins were unreliable.** Swarm lets people add a check-in days or weeks after the visit, from suggestions in the app. These must be captured on the date of the visit.

## 2. Goals and non-goals

**Goals**

- G1. Every check-in for a visit after go-live appears once on the owner's existing calendar, at the time of the visit.
- G2. Late check-ins are caught, up to at least 2 weeks after the visit.
- G3. Running the job any number of times gives the same result: no duplicates.
- G4. Failures are visible by email. The job never fails silently while reporting success.

**Non-goals**

- Repairing the applet's old garbled events as part of the sync. That was a separate one-time job (section 8).
- Automatically backfilling check-ins from before go-live. `sync --only` can add chosen ones by ID.
- Real-time sync. The schedule asks for a run every 30 minutes, and a few a day is acceptable.
- Copying later edits or deletions from Swarm to the calendar. The sync only adds events.
- A database, web UI, public endpoint or webhook.
- Support for other users.

## 3. Decisions

| # | Decision | Reason |
|---|---|---|
| D1 | GitHub Actions on a schedule | No server or endpoint, failure emails, 90-day logs. Cloudflare's free 10 ms CPU limit was too tight. Vercel was close, but its free tier keeps logs for 1 hour and its scheduler is in beta. |
| D2 | Go, standard library only | Only a few HTTP endpoints are needed. No third-party packages means faster builds and less supply-chain risk in a job that holds tokens. |
| D3 | Stateless: compare both sides on every run | Every run is identical, and missed runs fix themselves. |
| D4 | Check-in ID is the calendar event ID | Google allows a caller-chosen ID of 5 to 1024 characters from `a-v` and `0-9`, unique per calendar. Check-in IDs are 24 hex characters, so they fit unchanged. Makes duplicates detectable without storing anything. |
| D5 | Go-live cutoff is based on the visit date | Avoids duplicating IFTTT's events. A visit from before go-live that is added afterwards is not synced, so the owner adds any outstanding ones first. |
| D6 | Structured `events.insert`, never Quick Add | Removes the cause of the garbled events. |
| D7 | Existing calendar, not a new one | Keeps the whole history in one place. |
| D8 | Use the `canonicalUrl` in the list response as the check-in link | Every check-in has one, though Foursquare's docs don't show it on this endpoint. It avoids an extra API call per check-in. |
| D9 | Public code repo, private runner repo | Actions logs in a public repo are public, and check-in IDs and run history reveal when someone is out. GitHub also turns off schedules in public repos after 60 days without activity. |
| D10 | Include private and friends-only check-ins | The calendar is a complete personal record. |

## 4. Event format

| Field | Value |
|---|---|
| Title | Venue name only, exactly as Foursquare returns it |
| Start | The actual moment of the check-in (`createdAt`) |
| End | Start + 15 minutes |
| Location | Venue name, then address: `Example Cafe, 100 Example St, San Francisco, CA 94103` |
| Description | Comment (if any), then a link to the check-in. For check-ins in another time zone, add the local time. |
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

- **Link.** The check-in's `canonicalUrl`, exactly as returned. It is a share link: anyone who has it can open the check-in without signing in. If it is ever missing, leave the link out.
- **Location.** Plain text. The Calendar API has no field for a Google Maps place; Calendar opens a map search for the text.
- **Local time line.** Add it only when the check-in's `timeZoneOffset` (minutes) differs from the offset of `HOME_TZ` *at that moment*. Comparing at that moment handles daylight saving time.
- **No venue.** Skip it and log the ID. This is not a failure.
- **No address.** Use the venue name alone.
- **Private extended properties.** Set `app=swarm-calendar-sync` and `checkinId=<id>`, so the project's events can be found later.

## 5. Sync design

```
scheduled every 30 minutes (GitHub may start fewer)
   |
   v
1. Fetch the newest 250 check-ins            (Foursquare, 1 call)
2. Keep visits after SYNC_VISITED_AFTER
3. List calendar events covering their dates (Google, usually 1 call)
4. For each check-in with no matching event ID:
      build the event, insert it
5. Log counts. Exit non-zero if anything failed.
```

### Details

**Step 1: fetch.** `GET https://api.foursquare.com/v2/users/self/checkins?limit=250&offset=0&v=YYYYMMDD`. Do not send `afterTimestamp` or `sort`. They are undocumented on this endpoint, and one developer reported they are ignored. Covering 14 days with 250 check-ins allows about 17 a day.

If the list comes back empty, treat it as a failure. The account has history, so an empty list means something is wrong.

**Step 2: cutoff.** Keep check-ins whose `createdAt` is after `SYNC_VISITED_AFTER`. `createdAt` is the time of the visit, even for a late check-in. The API does not say when a check-in was added: the first 8 characters of the ID hold the visit time too.

A check-in without an ID or a visit time is an error, not a skip.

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

**Logging.** Log counts, check-in IDs, venue names and visit times. Runs happen in the private runner repo, so this is not public. Do not log comments, addresses, response bodies or anything containing a token.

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
cmd/sync/       scheduled job; flags: --dry-run, --only
cmd/auth/       local sign-in helper; argument: foursquare | google
cmd/probe/      checks both sign-ins and what Foursquare returns, read-only
internal/foursquare/   API client and types
internal/gcal/         API client and types
internal/event/        check-in -> calendar event (pure)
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
| `SYNC_VISITED_AFTER` | Workflow file | RFC 3339 UTC. The job must refuse to run if it is missing or invalid. Set to the moment the IFTTT applet was turned off. |

Foursquare's client ID and secret are only needed locally for sign-in. They do not go into Actions. No credential is committed to either repo: the workflow file holds only secret names, and GitHub supplies the values at run time.

### Workflow (in the runner repo)

Scheduled runs are real runs. Manual runs are dry runs unless `dry_run` is unticked.

```yaml
name: sync
on:
  schedule:
    - cron: "13,43 * * * *"  # avoid the hour and half hour, when GitHub is busiest
  workflow_dispatch:
    inputs:
      dry_run:
        description: Show what would be added, without adding it
        type: boolean
        default: true
permissions: {}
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
          SYNC_VISITED_AFTER: "<RFC 3339 time>"
```

Pin `setup-go` and the sync code to full commit SHAs.

**Reliability.** GitHub does not start every scheduled run. The first one here started on December 25, 2026, about 10 hours after it was first due, while manual runs worked throughout. Of 285 public repos with a 30-minute schedule checked that day, about two thirds had run 3 to 5 times in 24 hours instead of 48. [Others report the same](https://github.com/orgs/community/discussions/207346) since late August 2026. Changing the times, or turning the workflow off and on, did not visibly help.

This is accepted for now, because each run catches up on what earlier ones missed. If check-ins need to appear sooner, the fallback is an outside scheduler, such as a Cloudflare scheduled job, that starts this workflow through GitHub's API. It would need a GitHub token limited to the runner repo.

**Cost.** Every 30 minutes would be 1,488 runs in a 31-day month. A run takes about 40 seconds and is billed as 1 minute, against 2,000 free private-repo minutes a month, shared with the account's other private repos.

## 7. Sign-in setup (one time)

**Foursquare**

1. Create an app in the Foursquare developer console, with redirect URL `http://localhost:8788/foursquare`.
2. Put the client ID and secret in `.env`, then run `go run ./cmd/auth foursquare`.

**Google**

1. Using the Google account that owns the calendar, open the [Personal app setup page](https://console.cloud.google.com/auth/overview/personal) and create a project there. **Personal** avoids app verification and the 7-day sign-in expiry that applies to "External" apps in "Testing". A project cannot be switched to or from it later.
2. Create an OAuth client of type **Desktop app**. It needs no redirect URL. Google shows the full client secret only once.
3. Enable the Google Calendar API in that same project.
4. Put the client ID and secret in `.env`, then run `go run ./cmd/auth google`.

**The `cmd/auth` helper** listens on localhost only, checks the OAuth `state` value, asks Google for `access_type=offline`, `prompt=consent` and only the `calendar.events` scope, and writes the token to `.env` with file mode 0600. It never prints a token.

**Copy to the runner repo's secrets** without putting values in shell history. For example:

```sh
grep -E '^(FOURSQUARE_TOKEN|GOOGLE_)' .env | gh secret set -f - -R <owner>/swarm-calendar-sync-runner
```

| Endpoint | URL |
|---|---|
| Foursquare authorize | `https://foursquare.com/oauth2/authenticate` |
| Foursquare token | `https://foursquare.com/oauth2/access_token` |
| Google authorize | `https://accounts.google.com/o/oauth2/v2/auth` |
| Google token | `https://oauth2.googleapis.com/token` |

## 8. One-time repair of old events

The applet had garbled 244 events since 2014. Quick Add read parts of venue names as times or dates: a "24 Hour" venue became an all-day event, and one with a weekday or month in its name moved to that day. All 244 were repaired on December 24, 2026.

This was a local script, not part of this repo, because the sync cannot create events like these. It worked as follows:

1. **Match.** Each garbled event was paired with exactly one check-in from the full Foursquare history. Newer events had the check-in time in the title. Older ones were matched on venue, comment and the time the event was created.
2. **Back up** every original event.
3. **Try three,** including an undo and redo, and have the owner check them.
4. **Patch in place** to the section 4 format. An `If-Match` header with the event's `etag` meant an event edited in the meantime would be skipped, not overwritten.
5. **Rescan** the calendar to confirm that nothing garbled was left and that no other event had changed.

Repaired events carry the same private properties as synced ones, plus `repaired=ifttt`.

## 9. Verification

### Assumptions about the APIs

The docs left these open. A1 to A4 were checked against the real services.

| # | Assumption | Status | Check | If wrong |
|---|---|---|---|---|
| A1 | The ID contains the time the check-in was *added* | **Wrong.** It holds the visit time | A late check-in's ID decoded to the visit, and all 250 recent IDs matched `createdAt` | Done: the cutoff uses the visit date |
| A2 | `createdAt` is the time of the *visit* for late check-ins | Confirmed | A check-in added 4 days late had the visit's date and time | |
| A3 | Late check-ins appear in the newest 250 | Confirmed. The list is ordered by visit time. | The late check-in was in its place by date, on the first page | |
| A4 | The list includes a working link to each check-in | Confirmed on all 250 recent check-ins | The link opened without signing in, so treat it as a share link | Build `https://foursquare.com/user/{user ID}/checkin/{id}`, which also works but needs a sign-in |
| A5 | These endpoints are free | **Not confirmed yet.** Foursquare's pricing page groups check-ins as free, without naming the exact paths | Check the usage dashboard after a day | Ask the owner |

### Tests

The tests use fake HTTP servers, never the real calendar. Required tests:

- Titles are never reinterpreted: `24 Hour Diner`, `Lunch at 3:15PM Cafe`, non-English names, emoji
- Missing venue, address or comment
- Check-in link is included
- Travel time line, including either side of a daylight saving change
- Check-in with no ID or visit time
- Late check-in: added after a later visit has already synced, and lands on the visit date
- Visit before the cutoff is not synced
- Second run adds nothing; a deleted event is not recreated; 409 counts as existing
- One failure in several: the rest are added and the exit code is non-zero
- Empty Foursquare list fails
- Tokens never appear in errors or logs
- `--dry-run` makes no write calls

### Go-live checks

These passed with real check-ins on the real calendar:

1. The event had every field in section 4, and clicking its location opened the venue on a map.
2. A second run added nothing.
3. After the event was deleted, another run did not bring it back.
4. With a fake token, the run failed with a clear message and GitHub sent an email.

**Rollback.** Run `gh workflow disable sync` against the runner repo and turn the IFTTT applet back on. Events added by this project can be found by their `app` property.

## 10. Risks

| Risk | Mitigation |
|---|---|
| A sign-in expires or is revoked. Google drops tokens that are unused for 6 months or revoked. Foursquare's docs don't state an expiry. | The job fails, GitHub emails the owner, and the README explains how to renew it |
| GitHub delays or drops scheduled runs, which happens often (section 6) | The next run catches up |
| The schedule stops without failing, so no email is sent | Accepted. The schedule lives in the private runner repo because GitHub turns off schedules in *public* repos after 60 days without activity. |
| Foursquare changes or retires the v2 API | The job fails visibly. Existing events are unaffected. |
| A deleted event comes back. Google appears to forget deleted events after a while, possibly about 30 days, and the sync looks back over the latest 250 check-ins. | Accepted. Events are rarely deleted. Limiting the sync to visits from the last 28 days would prevent it. |
| Location history leaks | Runs and logs stay in the private runner repo, only made-up data in this repo |

## 11. Sources

- Foursquare: [Get User Checkins](https://docs.foursquare.com/developer/reference/get-user-checkins), [Get Checkin Details](https://docs.foursquare.com/developer/reference/get-checkin-details), [upcoming changes and pricing](https://docs.foursquare.com/developer/reference/upcoming-changes)
- Foursquare sign-in steps and sample responses: [Terence Eden's walkthrough, June 2026](https://shkspr.mobi/blog/2026/06/using-foursquares-api-to-post-location-checkins-to-social-media/)
- Report that date filters are ignored: [kevinmorenome/Life PR 97](https://github.com/kevinmorenome/Life/pull/97). Conflicting report on offset paging: [airalcorn2/swarm-explorer](https://github.com/airalcorn2/swarm-explorer)
- Google: [events.insert](https://developers.google.com/workspace/calendar/api/v3/reference/events/insert), [events.list](https://developers.google.com/workspace/calendar/api/v3/reference/events/list), [events.patch](https://developers.google.com/workspace/calendar/api/v3/reference/events/patch), [Personal user type](https://support.google.com/cloud/answer/15549945), [token expiry rules](https://developers.google.com/identity/protocols/oauth2)
- GitHub: [schedule and manual triggers](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows), [Actions billing](https://docs.github.com/en/billing/concepts/product-billing/github-actions), [log retention](https://docs.github.com/en/organizations/managing-organization-settings/configuring-the-retention-period-for-github-actions-artifacts-and-logs-in-your-organization)
- Similar project, useful as a reference: [orvn/foursquare-calendar-relay](https://github.com/orvn/foursquare-calendar-relay) (JavaScript, Apache 2.0). 
