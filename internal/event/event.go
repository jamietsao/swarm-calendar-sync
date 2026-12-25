// Package event turns a check-in into a calendar event.
package event

import (
	"strings"
	"time"

	"github.com/jamietsao/swarm-calendar-sync/internal/foursquare"
	"github.com/jamietsao/swarm-calendar-sync/internal/gcal"
)

const (
	appName  = "swarm-calendar-sync"
	duration = 15 * time.Minute
)

// Build returns the event for a check-in, which must have a venue. home is the
// time zone the calendar is normally viewed in.
func Build(c foursquare.Checkin, userID string, home *time.Location) gcal.Event {
	start := c.VisitedAt().In(home)
	return gcal.Event{
		ID:           c.ID,
		Summary:      c.Venue.Name,
		Location:     location(*c.Venue),
		Description:  description(c, userID, start),
		Start:        gcal.Time{DateTime: start.Format(time.RFC3339)},
		End:          gcal.Time{DateTime: start.Add(duration).Format(time.RFC3339)},
		Transparency: "transparent",
		Reminders:    gcal.Reminders{Overrides: []any{}},
		ExtendedProperties: gcal.ExtendedProperties{
			Private: map[string]string{"app": appName, "checkinId": c.ID},
		},
	}
}

// Link is the web address of a check-in.
func Link(userID, checkinID string) string {
	return "https://foursquare.com/user/" + userID + "/checkin/" + checkinID
}

func description(c foursquare.Checkin, userID string, start time.Time) string {
	var lines []string
	if s := strings.TrimSpace(c.Shout); s != "" {
		lines = append(lines, s)
	}
	if c.TimeZoneOffset != nil {
		offset := *c.TimeZoneOffset * 60
		if _, homeOffset := start.Zone(); offset != homeOffset {
			local := start.In(time.FixedZone("", offset))
			lines = append(lines, local.Format("Local time: Mon Jan 2, 3:04 PM (UTC-07:00)"))
		}
	}
	return strings.Join(append(lines, Link(userID, c.ID)), "\n")
}

// location is the venue name followed by its address. The country is left out for US venues.
func location(v foursquare.Venue) string {
	l := v.Location
	parts := []string{l.Address, l.City, strings.TrimSpace(l.State + " " + l.PostalCode)}
	if strings.Join(parts, "") == "" {
		parts = l.FormattedAddress
	} else if l.CountryCode != "US" {
		parts = append(parts, l.Country)
	}
	out := []string{v.Name}
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, ", ")
}
