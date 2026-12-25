// Command sync adds new Swarm check-ins to Google Calendar. It is safe to run repeatedly.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"

	"github.com/jamietsao/swarm-calendar-sync/internal/event"
	"github.com/jamietsao/swarm-calendar-sync/internal/foursquare"
	"github.com/jamietsao/swarm-calendar-sync/internal/gcal"
	"github.com/jamietsao/swarm-calendar-sync/internal/httpx"
)

type config struct {
	foursquareToken string
	google          gcal.Credentials
	calendarID      string
	home            *time.Location
	// visitedAfter excludes visits that were already on the calendar at go-live.
	visitedAfter time.Time
}

func loadConfig(getenv func(string) string) (config, error) {
	var errs []error
	need := func(k string) string {
		v := getenv(k)
		if v == "" {
			errs = append(errs, fmt.Errorf("%s is not set", k))
		}
		return v
	}
	cfg := config{
		foursquareToken: need("FOURSQUARE_TOKEN"),
		google: gcal.Credentials{
			ClientID:     need("GOOGLE_CLIENT_ID"),
			ClientSecret: need("GOOGLE_CLIENT_SECRET"),
			RefreshToken: need("GOOGLE_REFRESH_TOKEN"),
		},
		calendarID: need("CALENDAR_ID"),
	}
	var err error
	if tz := need("HOME_TZ"); tz != "" {
		if cfg.home, err = time.LoadLocation(tz); err != nil {
			errs = append(errs, fmt.Errorf("HOME_TZ: %w", err))
		}
	}
	if s := need("SYNC_VISITED_AFTER"); s != "" {
		if cfg.visitedAfter, err = time.Parse(time.RFC3339, s); err != nil {
			errs = append(errs, fmt.Errorf("SYNC_VISITED_AFTER: %w", err))
		}
	}
	return cfg, errors.Join(errs...)
}

func main() {
	log.SetFlags(0)
	dryRun := flag.Bool("dry-run", false, "show what would be added, without adding it")
	onlyList := flag.String("only", "", "comma-separated check-in IDs to add, ignoring the cutoff and all other check-ins")
	flag.Parse()

	cfg, err := loadConfig(os.Getenv)
	if err != nil {
		log.Fatalf("configuration:\n%v", err)
	}
	var only []string
	if *onlyList != "" {
		only = strings.Split(*onlyList, ",")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	fsq := foursquare.New(cfg.foursquareToken)
	cal := gcal.New(cfg.google, cfg.calendarID)
	if err := run(ctx, cfg, fsq, cal, only, *dryRun, log.Default()); err != nil {
		log.Fatalf("sync failed: %v", err)
	}
}

// run adds check-ins that are not on the calendar yet. If only is not empty, it
// considers just those check-in IDs, and fails before writing if any is not found.
func run(ctx context.Context, cfg config, fsq *foursquare.Client, cal *gcal.Client, only []string, dryRun bool, lg *log.Logger) error {
	checkins, err := fsq.Recent(ctx)
	if err != nil {
		return err
	}

	scope := "visited after " + cfg.visitedAfter.Format(time.RFC3339)
	if len(only) > 0 {
		scope = "chosen with --only"
		if checkins, err = choose(checkins, only); err != nil {
			return err
		}
	}

	var pending []foursquare.Checkin
	var added, existing, skipped, failed int
	for _, c := range checkins {
		switch {
		case c.ID == "" || c.CreatedAt <= 0:
			lg.Printf("FAILED check-in %q: no ID or visit time", c.ID)
			failed++
		case len(only) == 0 && !c.VisitedAt().After(cfg.visitedAfter):
		case c.Venue == nil || c.Venue.Name == "":
			lg.Printf("skipped %s: no venue", c.ID)
			skipped++
		default:
			pending = append(pending, c)
		}
	}
	lg.Printf("checked %d check-ins, %d eligible (%s)", len(checkins), len(pending), scope)

	if len(pending) > 0 {
		first, last := pending[0].VisitedAt(), pending[0].VisitedAt()
		for _, c := range pending {
			if t := c.VisitedAt(); t.Before(first) {
				first = t
			} else if t.After(last) {
				last = t
			}
		}
		ids, err := cal.EventIDs(ctx, first.AddDate(0, 0, -1), last.AddDate(0, 0, 1))
		if err != nil {
			return err
		}
		for _, c := range pending {
			if ids[c.ID] {
				existing++
				continue
			}
			what := fmt.Sprintf("%s %q at %s", c.ID, c.Venue.Name, c.VisitedAt().In(cfg.home).Format(time.RFC3339))
			if dryRun {
				lg.Printf("would add %s", what)
				added++
				continue
			}
			created, err := cal.Insert(ctx, event.Build(c, cfg.home))
			var auth *httpx.AuthError
			switch {
			case errors.As(err, &auth):
				return err
			case err != nil:
				lg.Printf("FAILED %s: %v", what, err)
				failed++
			case created:
				lg.Printf("added %s", what)
				added++
			default:
				existing++
			}
		}
	}

	verb := "added"
	if dryRun {
		verb = "would add"
	}
	lg.Printf("%s %d, already on calendar %d, skipped %d, failed %d", verb, added, existing, skipped, failed)
	if failed > 0 {
		return fmt.Errorf("%d check-in(s) failed", failed)
	}
	return nil
}

// choose returns the check-ins with the given IDs.
func choose(checkins []foursquare.Checkin, ids []string) ([]foursquare.Checkin, error) {
	var chosen []foursquare.Checkin
	for _, id := range ids {
		i := slices.IndexFunc(checkins, func(c foursquare.Checkin) bool { return c.ID == id })
		if i < 0 {
			return nil, fmt.Errorf("check-in %q is not among the latest %d", id, len(checkins))
		}
		chosen = append(chosen, checkins[i])
	}
	return chosen, nil
}
