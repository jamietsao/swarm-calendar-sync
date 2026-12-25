package foursquare

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAddedAt(t *testing.T) {
	got, err := AddedAt("65920080aaaaaaaaaaaaaaaa")
	if want := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC); err != nil || !got.Equal(want) {
		t.Errorf("got %v, %v; want %v", got, err, want)
	}
	for _, id := range []string{"", "65920080", "zz920080aaaaaaaaaaaaaaaa", "65920080aaaaaaaaaaaaaaaaaa"} {
		if _, err := AddedAt(id); err == nil {
			t.Errorf("AddedAt(%q) succeeded", id)
		}
	}
}

func TestRecentFailures(t *testing.T) {
	for name, body := range map[string]string{
		"empty list":    `{"meta":{"code":200},"response":{"checkins":{"items":[]}}}`,
		"bad meta code": `{"meta":{"code":500,"errorType":"server_error"},"response":{}}`,
		"not JSON":      `<html>`,
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte(body)) }))
			defer srv.Close()
			c := New("T")
			c.BaseURL = srv.URL
			if _, err := c.Recent(context.Background()); err == nil {
				t.Error("no error")
			}
		})
	}
}
