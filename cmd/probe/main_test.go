package main

import (
	"testing"

	"github.com/jamietsao/swarm-calendar-sync/internal/foursquare"
)

func TestChecks(t *testing.T) {
	a := foursquare.Checkin{CreatedAt: 2, CanonicalURL: "https://example.com"}
	b := foursquare.Checkin{CreatedAt: 1}
	if !newestFirst([]foursquare.Checkin{a, b}) || newestFirst([]foursquare.Checkin{b, a}) {
		t.Error("newestFirst is wrong")
	}
	if n := missingLinks([]foursquare.Checkin{a, b}); n != 1 {
		t.Errorf("missingLinks = %d", n)
	}
}
