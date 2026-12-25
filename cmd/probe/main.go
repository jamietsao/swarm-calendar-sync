// Command probe checks the assumptions this project makes about both APIs. It is
// read-only. Its output includes real check-ins, so do not share it.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/jamietsao/swarm-calendar-sync/internal/dotenv"
	"github.com/jamietsao/swarm-calendar-sync/internal/event"
	"github.com/jamietsao/swarm-calendar-sync/internal/foursquare"
	"github.com/jamietsao/swarm-calendar-sync/internal/gcal"
)

const (
	// A late check-in is one added at least lateBy after the visit.
	lateBy = 20 * time.Hour
	// The probe looks for a late check-in added within this long before now.
	recent = 24 * time.Hour
)

func main() {
	log.SetFlags(0)
	env, err := dotenv.Load(".env")
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	failed := false
	report := func(ok bool, format string, args ...any) {
		mark := "PASS"
		if !ok {
			mark, failed = "FAIL", true
		}
		fmt.Printf("%s  %s\n", mark, fmt.Sprintf(format, args...))
	}

	fsq := foursquare.New(env["FOURSQUARE_TOKEN"])
	userID, err := fsq.UserID(ctx)
	if err != nil {
		log.Fatal(err)
	}
	checkins, err := fsq.Recent(ctx)
	if err != nil {
		log.Fatal(err)
	}
	report(true, "Foursquare sign-in works. FOURSQUARE_USER_ID=%s, %d check-ins on the first page", userID, len(checkins))

	undecodable := 0
	for _, c := range checkins {
		if _, err := foursquare.AddedAt(c.ID); err != nil {
			undecodable++
		}
	}
	report(undecodable == 0, "A1: every check-in ID decodes to a time (%d do not)", undecodable)

	if c, added, ok := findLate(checkins, time.Now()); ok {
		report(true, "A1-A3: found a late check-in on the first page")
		fmt.Printf("      %s\n      visited %s\n      added   %s\n      Confirm that both times are right.\n",
			venue(c), c.VisitedAt().Local().Format(time.RFC1123), added.Local().Format(time.RFC1123))
	} else {
		report(false, "A1-A3: no late check-in found. Add one in Swarm for a visit at least a day old, then rerun within a day. If you already did, an assumption is wrong.")
	}

	fmt.Println("\nA4: open each link and confirm it shows the check-in:")
	for _, private := range []bool{false, true} {
		kind := "public "
		if private {
			kind = "private"
		}
		if c, ok := first(checkins, private); ok {
			fmt.Printf("      %s  %s  %s\n", kind, venue(c), event.Link(userID, c.ID))
		} else {
			fmt.Printf("      %s  none on the first page\n", kind)
		}
	}
	fmt.Println()

	cal := gcal.New(gcal.Credentials{ClientID: env["GOOGLE_CLIENT_ID"], ClientSecret: env["GOOGLE_CLIENT_SECRET"], RefreshToken: env["GOOGLE_REFRESH_TOKEN"]}, "primary")
	ids, err := cal.EventIDs(ctx, time.Now().AddDate(0, 0, -7), time.Now())
	if err != nil {
		report(false, "Google Calendar: %v", err)
	} else {
		report(true, "Google sign-in works. %d calendar events in the last 7 days, including deleted ones", len(ids))
	}
	if failed {
		os.Exit(1)
	}
}

func venue(c foursquare.Checkin) string {
	if c.Venue == nil {
		return "(no venue)"
	}
	return c.Venue.Name
}

// findLate returns the most recently added late check-in.
func findLate(cs []foursquare.Checkin, now time.Time) (late foursquare.Checkin, added time.Time, ok bool) {
	for _, c := range cs {
		at, err := foursquare.AddedAt(c.ID)
		if err != nil || at.Before(now.Add(-recent)) || at.Sub(c.VisitedAt()) < lateBy {
			continue
		}
		if !ok || at.After(added) {
			late, added, ok = c, at, true
		}
	}
	return late, added, ok
}

func first(cs []foursquare.Checkin, private bool) (foursquare.Checkin, bool) {
	for _, c := range cs {
		if (c.Private || c.Visibility == "private") == private {
			return c, true
		}
	}
	return foursquare.Checkin{}, false
}
