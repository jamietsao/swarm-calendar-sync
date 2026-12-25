package foursquare

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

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
