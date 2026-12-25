package httpx

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTest(t *testing.T, h http.HandlerFunc) (*Client, func() (*http.Request, error), *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	c := New("Example")
	var slept []time.Duration
	c.Sleep = func(_ context.Context, d time.Duration) error { slept = append(slept, d); return nil }
	return c, func() (*http.Request, error) {
		return http.NewRequest("GET", srv.URL+"/x?oauth_token=SECRET", nil)
	}, &slept
}

func TestRetriesThenSucceeds(t *testing.T) {
	n := 0
	c, req, slept := newTest(t, func(w http.ResponseWriter, _ *http.Request) {
		n++
		switch n {
		case 1:
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(429)
		case 2:
			w.WriteHeader(503)
		default:
			w.Write([]byte("ok"))
		}
	})
	b, err := c.Do(context.Background(), req)
	if err != nil || string(b) != "ok" {
		t.Fatalf("got %q, %v", b, err)
	}
	if len(*slept) != 2 || (*slept)[0] != 7*time.Second || (*slept)[1] != 4*time.Second {
		t.Errorf("slept %v", *slept)
	}
}

func TestStopsAfterThreeAttempts(t *testing.T) {
	n := 0
	c, req, _ := newTest(t, func(w http.ResponseWriter, _ *http.Request) { n++; w.WriteHeader(500) })
	_, err := c.Do(context.Background(), req)
	var se *StatusError
	if !errors.As(err, &se) || n != 3 {
		t.Fatalf("attempts %d, err %v", n, err)
	}
}

func TestLongRetryAfterGivesUp(t *testing.T) {
	n := 0
	c, req, _ := newTest(t, func(w http.ResponseWriter, _ *http.Request) {
		n++
		w.Header().Set("Retry-After", "3600")
		w.WriteHeader(429)
	})
	if _, err := c.Do(context.Background(), req); err == nil || n != 1 {
		t.Fatalf("attempts %d, err %v", n, err)
	}
}

func TestForbidden(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		attempts   int
		auth       bool
	}{
		{"rejected", `{"error":{"errors":[{"reason":"insufficientPermissions"}]}}`, 1, true},
		{"google rate limit", `{"error":{"errors":[{"reason":"userRateLimitExceeded"}]}}`, 3, false},
		{"foursquare rate limit", `{"meta":{"errorType":"rate_limit_exceeded"}}`, 3, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 0
			c, req, _ := newTest(t, func(w http.ResponseWriter, _ *http.Request) {
				n++
				w.WriteHeader(403)
				w.Write([]byte(tc.body))
			})
			_, err := c.Do(context.Background(), req)
			var ae *AuthError
			if errors.As(err, &ae) != tc.auth || n != tc.attempts {
				t.Errorf("attempts %d, err %v", n, err)
			}
		})
	}
}

func TestErrorsNeverContainToken(t *testing.T) {
	c := New("Example")
	c.Sleep = func(context.Context, time.Duration) error { return nil }
	srv := httptest.NewServer(http.NotFoundHandler())
	addr := srv.URL
	srv.Close()
	_, err := c.Do(context.Background(), func() (*http.Request, error) {
		return http.NewRequest("GET", addr+"/x?oauth_token=SECRET", nil)
	})
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("connection error: %v", err)
	}
	_, err = c.Do(context.Background(), func() (*http.Request, error) {
		return http.NewRequest("GET", "http://bad host/?oauth_token=SECRET", nil)
	})
	if err == nil || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("parse error: %v", err)
	}
}

func TestDoesNotFollowRedirects(t *testing.T) {
	n := 0
	c, req, _ := newTest(t, func(w http.ResponseWriter, r *http.Request) { n++; http.Redirect(w, r, "/y", 302) })
	if _, err := c.Do(context.Background(), req); err == nil || n != 1 {
		t.Errorf("requests %d, err %v", n, err)
	}
}
