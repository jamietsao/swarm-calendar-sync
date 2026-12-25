# swarm-calendar-sync

Adds each [Swarm](https://www.swarmapp.com) check-in to Google Calendar, once, at the time of the visit. Written in Go with only the standard library.

## Why I built this

I first started using Foursquare in 2010 for its gamification (e.g. becoming the mayor at places) and social networking appeal. Over time, I stopped caring about those aspects but continued to record check-ins because I found it very useful to be able to search my history of places I've been, first in Foursquare and later in Swarm, the app its check-ins moved to.

In 2013, I also set up an IFTTT applet to add each check-in to my Google Calendar, so I could easily see where I'd been from a calendar perspective. It has worked pretty well all these years, but I kept running into two problems:

- **It garbled events.** It sent each check-in to Google Calendar as a sentence for Google to interpret. A check-in at "24 Hour Fitness" became a 24-hour event called "Fitness", and a place with "Monday" in its name moved to Monday.
- **It had limits.** I hit the cap on IFTTT's free plan, and I wanted something of my own without one.

What changed is how quick and easy AI has made it to build a small tool like this for yourself, so I finally did.

This project replaces that IFTTT applet. It sends the title, time and location as separate fields, so nothing gets misread, and it has no plan to outgrow. I also used it as a chance to repair the 244 old events that had been garbled since 2014. [The design doc](docs/design.md#8-one-time-repair-of-old-events) explains how.

## Built with Claude

I designed and built this with Claude:

- **Design:** I brainstormed the idea in the Claude desktop app and exported the result as a design doc.
- **Implementation:** I gave that doc to Claude Code, which refined it with me, wrote the code and tests, checked the design's assumptions against the real APIs, and ran the one-time repair. I made the decisions, set up the accounts, reviewed the pull requests, and checked the results in my calendar.

It took **a little under 5 hours** of active time in total: about 45 minutes of brainstorming, then about 4 hours to go from the design doc to a live sync, including the repair of old events. It could have taken even less time, but I chose not to "one-shot" it, and instead collaborated with Claude iteratively through each development milestone.

AI has revolutionized how software is created, but I still very much enjoy the craft of building it, so I spent a little extra time making sure the final product was well made and well tested. Even so, it took less than 5 hours to go from an idea to a tool running in production, replacing a solution I had used for over 13 years!

## What it does

It syncs Foursquare/Swarm check-ins to Google Calendar as events. Each run looks for new check-ins and adds each one at the time of the visit, with the venue's name and address, any comment, and a link back to the check-in. Mine runs every 30 minutes on GitHub Actions.

How it behaves:

- **Handles late check-ins.** Check-ins added days or weeks after the visit land on the date of the visit.
- **No database.** The check-in ID doubles as the calendar event ID, so each run compares both sides and adds only what is missing.
- **Leaves your edits alone.** It only adds events. It skips ones you delete, for as long as Google remembers them.
- **Fails loudly.** Any failed check-in makes the run fail, and the next run tries it again.

[docs/design.md](docs/design.md) explains the decisions behind it.

## Set up

You need Go, a Foursquare developer app and a Google Cloud project with the Calendar API turned on. Section 7 of the design covers creating both.

1. Create `.env`, which git ignores:

   ```
   FOURSQUARE_CLIENT_ID=
   FOURSQUARE_CLIENT_SECRET=
   GOOGLE_CLIENT_ID=
   GOOGLE_CLIENT_SECRET=
   ```

2. Sign in to each service. The tokens are saved to `.env`.

   ```sh
   go run ./cmd/auth foursquare
   go run ./cmd/auth google
   ```

3. Check that both APIs behave as expected. This is read-only.

   ```sh
   go run ./cmd/probe
   ```

## Run

`go run ./cmd/sync --dry-run` shows what would be added. Leave out `--dry-run` to add it. To add specific older check-ins, list their IDs with `--only=<id>,<id>`. It ignores the cutoff, and can reach the latest 250 check-ins.

The settings are environment variables:

| Name | Value |
|---|---|
| `FOURSQUARE_TOKEN`, `GOOGLE_CLIENT_ID`, `GOOGLE_CLIENT_SECRET`, `GOOGLE_REFRESH_TOKEN` | Credentials from the setup above |
| `CALENDAR_ID` | `primary`, or another calendar's ID |
| `HOME_TZ` | Your usual time zone, such as `America/Los_Angeles` |
| `SYNC_VISITED_AFTER` | Ignore visits up to this time, such as `2026-01-01T00:00:00Z` |

Never run two syncs at once, because Google may not catch a duplicate event ID.

To run it on a schedule, use a **private** repo. Logs include venue names and times, and Actions logs in a public repo are public. Section 6 of the design has the workflow.

## Renew a sign-in

If a run says a service rejected the credentials, run `go run ./cmd/auth foursquare` or `go run ./cmd/auth google` again. Then update that token's Actions secret.

## Test

`go test ./...` uses fake servers and made-up data. It needs no credentials.
