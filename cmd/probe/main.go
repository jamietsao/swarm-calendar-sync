// Command probe checks that both sign-ins work and that Foursquare returns what the
// sync relies on. It is read-only. Its output includes a real check-in, so do not share it.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"time"

	"github.com/jamietsao/swarm-calendar-sync/internal/dotenv"
	"github.com/jamietsao/swarm-calendar-sync/internal/foursquare"
	"github.com/jamietsao/swarm-calendar-sync/internal/gcal"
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

	checkins, err := foursquare.New(env["FOURSQUARE_TOKEN"]).Recent(ctx)
	if err != nil {
		log.Fatal(err)
	}
	oldest := checkins[len(checkins)-1].VisitedAt()
	report(true, "Foursquare sign-in works: %d check-ins, back to %s", len(checkins), oldest.Local().Format(time.DateOnly))
	report(newestFirst(checkins), "check-ins are listed by visit time, newest first")
	report(missingLinks(checkins) == 0, "every check-in has a link (%d do not)", missingLinks(checkins))
	fmt.Printf("      Open this one to confirm it works: %s\n", checkins[0].CanonicalURL)

	cal := gcal.New(gcal.Credentials{ClientID: env["GOOGLE_CLIENT_ID"], ClientSecret: env["GOOGLE_CLIENT_SECRET"], RefreshToken: env["GOOGLE_REFRESH_TOKEN"]}, "primary")
	ids, err := cal.EventIDs(ctx, time.Now().AddDate(0, 0, -7), time.Now())
	if err != nil {
		report(false, "Google Calendar: %v", err)
	} else {
		report(true, "Google sign-in works: %d calendar events in the last 7 days, including deleted ones", len(ids))
	}
	if failed {
		os.Exit(1)
	}
}

func newestFirst(cs []foursquare.Checkin) bool {
	for i := 1; i < len(cs); i++ {
		if cs[i].CreatedAt > cs[i-1].CreatedAt {
			return false
		}
	}
	return true
}

func missingLinks(cs []foursquare.Checkin) int {
	n := 0
	for _, c := range cs {
		if c.CanonicalURL == "" {
			n++
		}
	}
	return n
}
