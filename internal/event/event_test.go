package event

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"

	"github.com/jamietsao/swarm-calendar-sync/internal/foursquare"
)

const id = "65920080aaaaaaaaaaaaaaaa"

func la(t *testing.T) *time.Location {
	t.Helper()
	l, err := time.LoadLocation("America/Los_Angeles")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func checkin(name string, at time.Time, offsetMin int) foursquare.Checkin {
	return foursquare.Checkin{ID: id, CreatedAt: at.Unix(), TimeZoneOffset: &offsetMin, Venue: &foursquare.Venue{Name: name}}
}

func TestTitlesAreNeverReinterpreted(t *testing.T) {
	at := time.Date(2026, 1, 5, 18, 0, 0, 0, time.UTC)
	for _, name := range []string{"24 Hour Diner", "Lunch at 3:15PM Cafe", "東京カフェ", "Café Ñandú", "Taco 🌮 Stand"} {
		e := Build(checkin(name, at, -480), "1", la(t))
		if e.Summary != name || e.Location != name {
			t.Errorf("%q became title %q, location %q", name, e.Summary, e.Location)
		}
		if e.Start.DateTime != "2026-01-05T10:00:00-08:00" || e.End.DateTime != "2026-01-05T10:15:00-08:00" {
			t.Errorf("%q: %v to %v", name, e.Start, e.End)
		}
	}
}

func TestTravelDescription(t *testing.T) {
	c := checkin("Example Cafe", time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC), 540)
	c.Shout = " Great coffee "
	want := "Great coffee\nLocal time: Tue Dec 22, 7:00 PM (UTC+09:00)\nhttps://foursquare.com/user/42/checkin/" + id
	if got := Build(c, "42", la(t)).Description; got != want {
		t.Errorf("got:\n%s\nwant:\n%s", got, want)
	}
}

// US daylight saving time began at 10:00 UTC on March 8, 2026.
func TestLocalTimeLineAcrossDST(t *testing.T) {
	before := time.Date(2026, 3, 8, 9, 59, 0, 0, time.UTC)
	after := time.Date(2026, 3, 8, 10, 1, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		at     time.Time
		offset int
		want   bool
	}{
		{"home before", before, -480, false},
		{"home after", after, -420, false},
		{"Phoenix before", before, -420, true},
		{"Phoenix after", after, -420, false},
	} {
		d := Build(checkin("X", tc.at, tc.offset), "1", la(t)).Description
		if got := strings.Contains(d, "Local time:"); got != tc.want {
			t.Errorf("%s: local time line = %v", tc.name, got)
		}
	}
	c := checkin("X", before, 0)
	c.TimeZoneOffset = nil
	if d := Build(c, "1", la(t)).Description; d != Link("1", id) {
		t.Errorf("no offset and no comment: %q", d)
	}
}

func TestLocation(t *testing.T) {
	for _, tc := range []struct {
		loc  foursquare.Location
		want string
	}{
		{foursquare.Location{Address: "100 Example St", City: "San Francisco", State: "CA", PostalCode: "94103", CountryCode: "US", Country: "United States"}, "V, 100 Example St, San Francisco, CA 94103"},
		{foursquare.Location{Address: "1-1 Example", City: "Tokyo", CountryCode: "JP", Country: "Japan"}, "V, 1-1 Example, Tokyo, Japan"},
		{foursquare.Location{FormattedAddress: []string{"Pier 1", "Oslo"}}, "V, Pier 1, Oslo"},
		{foursquare.Location{}, "V"},
	} {
		if got := location(foursquare.Venue{Name: "V", Location: tc.loc}); got != tc.want {
			t.Errorf("got %q, want %q", got, tc.want)
		}
	}
}

func TestJSONTurnsOffReminders(t *testing.T) {
	b, err := json.Marshal(Build(checkin("X", time.Unix(1, 0), 0), "1", la(t)))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"reminders":{"useDefault":false,"overrides":[]}`, `"transparency":"transparent"`, `"checkinId":"` + id + `"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("missing %s in %s", want, b)
		}
	}
}
