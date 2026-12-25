// Package httpx sends API requests with retries, and keeps credentials out of errors.
package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	maxAttempts   = 3
	maxRetryAfter = time.Minute
	maxBody       = 32 << 20
)

// StatusError is a non-2xx response. It never includes the URL or the body.
type StatusError struct {
	Service string
	Code    int
	Reason  string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("%s returned HTTP %d %s", e.Service, e.Code, e.Reason)
}

// AuthError means the service rejected the credentials, so retrying cannot help.
type AuthError struct {
	Service string
	Reason  string
}

func (e *AuthError) Error() string {
	return fmt.Sprintf("%s rejected the credentials (%s): redo the %s sign-in, see README", e.Service, e.Reason, e.Service)
}

// Client sends requests to one service.
type Client struct {
	Service string
	HTTP    *http.Client
	// Sleep waits between attempts. Tests replace it.
	Sleep func(context.Context, time.Duration) error
}

// New returns a Client. Redirects are not followed, because Go would copy the
// original URL, including any token in its query, into the Referer header.
func New(service string) *Client {
	return &Client{
		Service: service,
		HTTP: &http.Client{
			Timeout:       30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		Sleep: sleep,
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// Do sends the request and returns the body of a 2xx response. It retries network
// errors, rate limits and 5xx responses. build is called once per attempt.
func (c *Client) Do(ctx context.Context, build func() (*http.Request, error)) ([]byte, error) {
	for attempt := 1; ; attempt++ {
		body, wait, err := c.once(ctx, build)
		if err == nil {
			return body, nil
		}
		if wait < 0 || attempt == maxAttempts || ctx.Err() != nil {
			return nil, err
		}
		if wait == 0 {
			wait = time.Second << (2 * (attempt - 1)) // 1s, then 4s
		}
		if wait > maxRetryAfter {
			return nil, err
		}
		if serr := c.Sleep(ctx, wait); serr != nil {
			return nil, err
		}
	}
}

// once makes one attempt. A negative wait means the error is permanent, and zero
// means the caller should choose the delay.
func (c *Client) once(ctx context.Context, build func() (*http.Request, error)) (body []byte, wait time.Duration, err error) {
	req, err := build()
	if err != nil {
		return nil, -1, Redact(err)
	}
	resp, err := c.HTTP.Do(req.WithContext(ctx))
	if err != nil {
		return nil, 0, Redact(err)
	}
	defer resp.Body.Close()
	body, err = io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, 0, Redact(err)
	}
	if resp.StatusCode/100 == 2 {
		return body, 0, nil
	}

	r := reason(body)
	serr := &StatusError{Service: c.Service, Code: resp.StatusCode, Reason: r}
	switch {
	case resp.StatusCode == http.StatusTooManyRequests, resp.StatusCode >= 500, isRateLimit(resp.StatusCode, r):
		return nil, retryAfter(resp.Header.Get("Retry-After"), time.Now()), serr
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode == http.StatusForbidden:
		return nil, -1, &AuthError{Service: c.Service, Reason: strings.TrimSpace(fmt.Sprintf("HTTP %d %s", resp.StatusCode, r))}
	}
	return nil, -1, serr
}

// isRateLimit reports whether a 403 is a rate limit. Both services can use 403 for that.
func isRateLimit(code int, reason string) bool {
	return code == http.StatusForbidden &&
		strings.Contains(strings.ToLower(strings.ReplaceAll(reason, "_", "")), "ratelimitexceeded")
}

func retryAfter(h string, now time.Time) time.Duration {
	if s, err := strconv.Atoi(h); err == nil && s > 0 {
		return time.Duration(s) * time.Second
	}
	if t, err := http.ParseTime(h); err == nil && t.After(now) {
		return t.Sub(now)
	}
	return 0
}

// reason extracts the short machine-readable error code used by Google's APIs,
// Google's token endpoint or Foursquare.
func reason(body []byte) string {
	var v struct {
		Error json.RawMessage `json:"error"`
		Meta  struct {
			ErrorType string `json:"errorType"`
		} `json:"meta"`
	}
	if json.Unmarshal(body, &v) != nil {
		return ""
	}
	if v.Meta.ErrorType != "" {
		return v.Meta.ErrorType
	}
	var code string
	if json.Unmarshal(v.Error, &code) == nil {
		return code
	}
	var g struct {
		Status string `json:"status"`
		Errors []struct {
			Reason string `json:"reason"`
		} `json:"errors"`
	}
	if json.Unmarshal(v.Error, &g) == nil {
		if len(g.Errors) > 0 {
			return g.Errors[0].Reason
		}
		return g.Status
	}
	return ""
}

// Redact removes the query string from a *url.Error, because it can hold a token.
func Redact(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		if u, perr := url.Parse(ue.URL); perr == nil {
			u.RawQuery = ""
			ue.URL = u.String()
		} else {
			ue.URL = "(unparseable URL)"
		}
	}
	return err
}
