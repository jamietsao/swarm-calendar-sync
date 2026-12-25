package main

import (
	"fmt"
	"testing"
	"time"

	"github.com/jamietsao/swarm-calendar-sync/internal/foursquare"
)

func TestFindLate(t *testing.T) {
	now := time.Date(2026, 6, 10, 12, 0, 0, 0, time.UTC)
	mk := func(added, visited time.Time) foursquare.Checkin {
		return foursquare.Checkin{ID: fmt.Sprintf("%08x%016x", added.Unix(), 0), CreatedAt: visited.Unix()}
	}
	onTime := mk(now.Add(-time.Hour), now.Add(-time.Hour))
	oldLate := mk(now.AddDate(0, 0, -5), now.AddDate(0, 0, -9))
	want := mk(now.Add(-2*time.Hour), now.AddDate(0, 0, -3))
	if _, _, ok := findLate([]foursquare.Checkin{onTime, oldLate}, now); ok {
		t.Error("found a late check-in where there is none")
	}
	if got, _, ok := findLate([]foursquare.Checkin{onTime, oldLate, want}, now); !ok || got.ID != want.ID {
		t.Errorf("got %+v", got)
	}
}
