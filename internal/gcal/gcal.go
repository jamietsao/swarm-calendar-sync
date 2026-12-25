// Package gcal lists and creates events with the Google Calendar v3 API.
package gcal

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/jamietsao/swarm-calendar-sync/internal/httpx"
)

const (
	BaseURL  = "https://www.googleapis.com/calendar/v3"
	TokenURL = "https://oauth2.googleapis.com/token"
)

type Event struct {
	ID                 string             `json:"id"`
	Summary            string             `json:"summary"`
	Location           string             `json:"location,omitempty"`
	Description        string             `json:"description,omitempty"`
	Start              Time               `json:"start"`
	End                Time               `json:"end"`
	Transparency       string             `json:"transparency"`
	Reminders          Reminders          `json:"reminders"`
	ExtendedProperties ExtendedProperties `json:"extendedProperties"`
}

type Time struct {
	DateTime string `json:"dateTime"` // RFC 3339
}

// Reminders must send an explicit false and an empty list to turn off the defaults.
type Reminders struct {
	UseDefault bool  `json:"useDefault"`
	Overrides  []any `json:"overrides"`
}

type ExtendedProperties struct {
	Private map[string]string `json:"private"`
}

type Credentials struct {
	ClientID, ClientSecret, RefreshToken string
}

type Client struct {
	BaseURL    string
	TokenURL   string
	CalendarID string
	Creds      Credentials
	HTTP       *httpx.Client

	accessToken string
}

func New(creds Credentials, calendarID string) *Client {
	return &Client{BaseURL: BaseURL, TokenURL: TokenURL, CalendarID: calendarID, Creds: creds, HTTP: httpx.New("Google")}
}

// authorize gets an access token on first use. It lasts about an hour, far longer than a run.
func (c *Client) authorize(ctx context.Context) error {
	if c.accessToken != "" {
		return nil
	}
	form := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {c.Creds.ClientID},
		"client_secret": {c.Creds.ClientSecret},
		"refresh_token": {c.Creds.RefreshToken},
	}.Encode()
	body, err := c.HTTP.Do(ctx, func() (*http.Request, error) {
		req, err := http.NewRequest(http.MethodPost, c.TokenURL, strings.NewReader(form))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		return req, err
	})
	var se *httpx.StatusError
	if errors.As(err, &se) && se.Reason == "invalid_grant" {
		return &httpx.AuthError{Service: "Google", Reason: se.Reason}
	}
	if err != nil {
		return err
	}
	var r struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.Unmarshal(body, &r); err != nil || r.AccessToken == "" {
		return errors.New("Google returned no access token")
	}
	c.accessToken = r.AccessToken
	return nil
}

func (c *Client) do(ctx context.Context, method string, q url.Values, payload []byte) ([]byte, error) {
	if err := c.authorize(ctx); err != nil {
		return nil, err
	}
	u := c.BaseURL + "/calendars/" + url.PathEscape(c.CalendarID) + "/events?" + q.Encode()
	return c.HTTP.Do(ctx, func() (*http.Request, error) {
		req, err := http.NewRequest(method, u, bytes.NewReader(payload))
		if err == nil {
			req.Header.Set("Authorization", "Bearer "+c.accessToken)
			req.Header.Set("Content-Type", "application/json")
		}
		return req, err
	})
}

// EventIDs returns the IDs of all events between min and max, including deleted ones.
func (c *Client) EventIDs(ctx context.Context, min, max time.Time) (map[string]bool, error) {
	ids := map[string]bool{}
	q := url.Values{
		"timeMin":      {min.UTC().Format(time.RFC3339)},
		"timeMax":      {max.UTC().Format(time.RFC3339)},
		"showDeleted":  {"true"},
		"singleEvents": {"false"},
		"maxResults":   {"2500"},
		"fields":       {"items(id,status),nextPageToken"},
	}
	for {
		body, err := c.do(ctx, http.MethodGet, q, nil)
		if err != nil {
			return nil, err
		}
		var r struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
			NextPageToken string `json:"nextPageToken"`
		}
		if err := json.Unmarshal(body, &r); err != nil {
			return nil, fmt.Errorf("decode Google response: %w", err)
		}
		for _, it := range r.Items {
			ids[it.ID] = true
		}
		if r.NextPageToken == "" {
			return ids, nil
		}
		q.Set("pageToken", r.NextPageToken)
	}
}

// Insert creates the event. It returns false if an event with that ID already exists.
func (c *Client) Insert(ctx context.Context, e Event) (bool, error) {
	payload, err := json.Marshal(e)
	if err != nil {
		return false, err
	}
	_, err = c.do(ctx, http.MethodPost, url.Values{"sendUpdates": {"none"}}, payload)
	var se *httpx.StatusError
	if errors.As(err, &se) && se.Code == http.StatusConflict {
		return false, nil
	}
	return err == nil, err
}
