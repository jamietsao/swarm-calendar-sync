package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jamietsao/swarm-calendar-sync/internal/foursquare"
	"github.com/jamietsao/swarm-calendar-sync/internal/gcal"
	"github.com/jamietsao/swarm-calendar-sync/internal/httpx"
)

var cutoff = time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

// world fakes both services. Its calendar enforces the time window and unique IDs.
type world struct {
	t        *testing.T
	checkins []map[string]any
	events   map[string]gcal.Event
	deleted  map[string]bool
	hidden   map[string]bool // stored, but missing from list results
	failID   string
	insertSt int
	grantErr bool
	inserts  int
	lists    int
	logs     bytes.Buffer
	srv      *httptest.Server
}

func newWorld(t *testing.T) *world {
	w := &world{t: t, events: map[string]gcal.Event{}, deleted: map[string]bool{}, hidden: map[string]bool{}, insertSt: 500}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /fsq/users/self/checkins", func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("oauth_token") != "FSQ-SECRET" {
			t.Error("missing Foursquare token")
		}
		json.NewEncoder(rw).Encode(map[string]any{"meta": map[string]any{"code": 200},
			"response": map[string]any{"checkins": map[string]any{"items": w.checkins}}})
	})
	mux.HandleFunc("POST /token", func(rw http.ResponseWriter, _ *http.Request) {
		if w.grantErr {
			rw.WriteHeader(400)
			fmt.Fprint(rw, `{"error":"invalid_grant"}`)
			return
		}
		fmt.Fprint(rw, `{"access_token":"ACCESS-SECRET"}`)
	})
	mux.HandleFunc("GET /cal/calendars/primary/events", func(rw http.ResponseWriter, r *http.Request) {
		w.lists++
		q := r.URL.Query()
		min, _ := time.Parse(time.RFC3339, q.Get("timeMin"))
		max, _ := time.Parse(time.RFC3339, q.Get("timeMax"))
		if q.Get("pageToken") == "" { // the first page is empty, so paging must be followed
			fmt.Fprint(rw, `{"items":[],"nextPageToken":"p2"}`)
			return
		}
		items := []map[string]string{}
		for id, e := range w.events {
			at, _ := time.Parse(time.RFC3339, e.Start.DateTime)
			if at.Before(min) || at.After(max) || w.hidden[id] || (w.deleted[id] && q.Get("showDeleted") != "true") {
				continue
			}
			items = append(items, map[string]string{"id": id})
		}
		json.NewEncoder(rw).Encode(map[string]any{"items": items})
	})
	mux.HandleFunc("POST /cal/calendars/primary/events", func(rw http.ResponseWriter, r *http.Request) {
		w.inserts++
		if r.Header.Get("Authorization") != "Bearer ACCESS-SECRET" {
			t.Error("missing Google token")
		}
		var e gcal.Event
		if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
			t.Error(err)
		}
		if e.ID == w.failID {
			rw.WriteHeader(w.insertSt)
			return
		}
		if _, ok := w.events[e.ID]; ok {
			rw.WriteHeader(409)
			return
		}
		w.events[e.ID] = e
		fmt.Fprint(rw, `{}`)
	})
	w.srv = httptest.NewServer(mux)
	t.Cleanup(w.srv.Close)
	return w
}

// add creates a check-in and returns its ID.
func (w *world) add(name string, visited time.Time) string {
	id := fmt.Sprintf("%08x%016x", visited.Unix(), len(w.checkins))
	w.checkins = append(w.checkins, map[string]any{"id": id, "createdAt": visited.Unix(), "timeZoneOffset": -420,
		"venue": map[string]any{"name": name}})
	return id
}

func (w *world) sync(dryRun bool, only ...string) error {
	w.t.Helper()
	noSleep := func(context.Context, time.Duration) error { return nil }
	fsq := foursquare.New("FSQ-SECRET")
	fsq.BaseURL, fsq.HTTP.Sleep = w.srv.URL+"/fsq", noSleep
	cal := gcal.New(gcal.Credentials{ClientID: "c", ClientSecret: "CLIENT-SECRET", RefreshToken: "REFRESH-SECRET"}, "primary")
	cal.BaseURL, cal.TokenURL, cal.HTTP.Sleep = w.srv.URL+"/cal", w.srv.URL+"/token", noSleep
	home, _ := time.LoadLocation("America/Los_Angeles")
	err := run(context.Background(), config{home: home, visitedAfter: cutoff}, fsq, cal, only, dryRun, log.New(&w.logs, "", 0))
	if out := w.logs.String() + fmt.Sprint(err); strings.Contains(out, "SECRET") {
		w.t.Errorf("credential in output:\n%s", out)
	}
	return err
}

func TestSyncAddsOnceAndRespectsCutoff(t *testing.T) {
	w := newWorld(t)
	first := w.add("24 Hour Diner", cutoff.AddDate(0, 0, 20))
	w.add("Old Cafe", cutoff.Add(-time.Hour))
	w.add("Boundary Cafe", cutoff)
	if err := w.sync(false); err != nil {
		t.Fatal(err)
	}
	if len(w.events) != 1 || w.events[first].Summary != "24 Hour Diner" {
		t.Fatalf("events: %+v", w.events)
	}

	w.deleted[first] = true
	if err := w.sync(false); err != nil {
		t.Fatal(err)
	}
	if w.inserts != 1 {
		t.Errorf("second run tried %d more inserts", w.inserts-1)
	}
}

func TestLateCheckinLandsOnVisitDate(t *testing.T) {
	w := newWorld(t)
	w.add("Cafe", cutoff.AddDate(0, 0, 20))
	if err := w.sync(false); err != nil {
		t.Fatal(err)
	}
	late := w.add("Late Cafe", cutoff.AddDate(0, 0, 6)) // appears 14 days after the visit
	if err := w.sync(false); err != nil {
		t.Fatal(err)
	}
	if got := w.events[late].Start.DateTime; got != "2026-06-06T17:00:00-07:00" || w.inserts != 2 {
		t.Errorf("late check-in at %q after %d inserts", got, w.inserts)
	}
}

func TestOnlyAddsChosenCheckins(t *testing.T) {
	w := newWorld(t)
	old := w.add("24 Hour Diner", cutoff.AddDate(0, 0, -30))
	w.add("Other Old Cafe", cutoff.AddDate(0, 0, -20))
	w.add("New Cafe", cutoff.AddDate(0, 0, 1))
	if err := w.sync(false, old, "unknown"); err == nil || w.inserts != 0 {
		t.Errorf("unknown ID: inserts %d, err %v", w.inserts, err)
	}
	for range 2 {
		if err := w.sync(false, old); err != nil {
			t.Fatal(err)
		}
	}
	if len(w.events) != 1 || w.inserts != 1 || w.events[old].Summary != "24 Hour Diner" {
		t.Errorf("inserts %d, events %+v", w.inserts, w.events)
	}
}

func TestConflictCountsAsExisting(t *testing.T) {
	w := newWorld(t)
	id := w.add("Cafe", cutoff.Add(time.Hour))
	w.events[id], w.hidden[id] = gcal.Event{ID: id}, true
	if err := w.sync(false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(w.logs.String(), "added 0, already on calendar 1") {
		t.Error(w.logs.String())
	}
}

func TestOneFailureDoesNotStopTheRest(t *testing.T) {
	w := newWorld(t)
	w.failID = w.add("Bad", cutoff.Add(time.Hour))
	w.add("Good", cutoff.Add(2*time.Hour))
	w.checkins = append(w.checkins, map[string]any{"id": "no-visit-time"})
	if err := w.sync(false); err == nil {
		t.Error("no error")
	}
	if len(w.events) != 1 {
		t.Errorf("%d events", len(w.events))
	}
	if !strings.Contains(w.logs.String(), "failed 2") {
		t.Error(w.logs.String())
	}
}

func TestAuthFailuresStopAtOnce(t *testing.T) {
	var ae *httpx.AuthError
	w := newWorld(t)
	w.failID, w.insertSt = w.add("A", cutoff.Add(time.Hour)), 401
	w.add("B", cutoff.Add(time.Hour))
	if err := w.sync(false); !errors.As(err, &ae) || w.inserts != 1 {
		t.Errorf("inserts %d, err %v", w.inserts, err)
	}

	w = newWorld(t)
	w.grantErr = true
	w.add("A", cutoff.Add(time.Hour))
	if err := w.sync(false); !errors.As(err, &ae) || !strings.Contains(err.Error(), "Google sign-in") {
		t.Errorf("err %v", err)
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	w := newWorld(t)
	w.add("Cafe", cutoff.Add(time.Hour))
	if err := w.sync(true); err != nil {
		t.Fatal(err)
	}
	if w.inserts != 0 || !strings.Contains(w.logs.String(), "would add 1") {
		t.Errorf("inserts %d, logs:\n%s", w.inserts, w.logs.String())
	}
}

func TestNothingEligibleSkipsGoogle(t *testing.T) {
	w := newWorld(t)
	w.add("Old", cutoff.Add(-time.Hour))
	w.add("No venue", cutoff.Add(time.Hour))
	delete(w.checkins[1], "venue")
	if err := w.sync(false); err != nil || w.lists != 0 {
		t.Errorf("lists %d, err %v", w.lists, err)
	}
	if !strings.Contains(w.logs.String(), "skipped 1") {
		t.Error(w.logs.String())
	}
}

func TestEmptyListFails(t *testing.T) {
	if err := newWorld(t).sync(false); err == nil {
		t.Error("no error")
	}
}

func TestLoadConfig(t *testing.T) {
	env := map[string]string{"FOURSQUARE_TOKEN": "a", "GOOGLE_CLIENT_ID": "b", "GOOGLE_CLIENT_SECRET": "c",
		"GOOGLE_REFRESH_TOKEN": "d", "CALENDAR_ID": "primary", "HOME_TZ": "America/Los_Angeles", "SYNC_VISITED_AFTER": "2026-06-01T00:00:00Z"}
	get := func(k string) string { return env[k] }
	if _, err := loadConfig(get); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"", "yesterday"} {
		env["SYNC_VISITED_AFTER"] = bad
		if _, err := loadConfig(get); err == nil || !strings.Contains(err.Error(), "SYNC_VISITED_AFTER") {
			t.Errorf("SYNC_VISITED_AFTER=%q: %v", bad, err)
		}
	}
}
