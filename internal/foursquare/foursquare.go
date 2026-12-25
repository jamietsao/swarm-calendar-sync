// Package foursquare reads check-ins from the Foursquare v2 API.
package foursquare

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/jamietsao/swarm-calendar-sync/internal/httpx"
)

const (
	BaseURL = "https://api.foursquare.com/v2"
	// PageSize is the most check-ins the API returns in one call.
	PageSize = 250
	// apiVersion is the date whose API behavior this client expects.
	apiVersion = "20261201"
)

type Checkin struct {
	ID        string `json:"id"`
	CreatedAt int64  `json:"createdAt"` // Unix seconds
	// TimeZoneOffset is in minutes east of UTC, at the place and time of the check-in.
	TimeZoneOffset *int   `json:"timeZoneOffset"`
	Shout          string `json:"shout"`
	Private        bool   `json:"private"`
	Visibility     string `json:"visibility"`
	Venue          *Venue `json:"venue"`
}

type Venue struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Location Location `json:"location"`
}

type Location struct {
	Address          string   `json:"address"`
	City             string   `json:"city"`
	State            string   `json:"state"`
	PostalCode       string   `json:"postalCode"`
	CountryCode      string   `json:"cc"`
	Country          string   `json:"country"`
	FormattedAddress []string `json:"formattedAddress"`
}

// VisitedAt is when the visit happened.
func (c Checkin) VisitedAt() time.Time { return time.Unix(c.CreatedAt, 0).UTC() }

// AddedAt is when the check-in was added, which can be long after the visit.
// The first 4 bytes of the ID hold that time in Unix seconds.
func AddedAt(id string) (time.Time, error) {
	b, err := hex.DecodeString(id)
	if err != nil || len(b) != 12 {
		return time.Time{}, fmt.Errorf("unexpected check-in ID format: %q", id)
	}
	return time.Unix(int64(binary.BigEndian.Uint32(b[:4])), 0).UTC(), nil
}

type Client struct {
	BaseURL string
	Token   string
	HTTP    *httpx.Client
}

func New(token string) *Client {
	return &Client{BaseURL: BaseURL, Token: token, HTTP: httpx.New("Foursquare")}
}

// Recent returns the first page of the user's check-ins. An empty page is an error,
// because the account is expected to have history.
func (c *Client) Recent(ctx context.Context) ([]Checkin, error) {
	var r struct {
		Checkins struct {
			Items []Checkin `json:"items"`
		} `json:"checkins"`
	}
	q := url.Values{"limit": {strconv.Itoa(PageSize)}, "offset": {"0"}}
	if err := c.get(ctx, "/users/self/checkins", q, &r); err != nil {
		return nil, err
	}
	if len(r.Checkins.Items) == 0 {
		return nil, errors.New("Foursquare returned no check-ins")
	}
	return r.Checkins.Items, nil
}

// UserID returns the ID of the signed-in user.
func (c *Client) UserID(ctx context.Context) (string, error) {
	var r struct {
		User struct {
			ID string `json:"id"`
		} `json:"user"`
	}
	if err := c.get(ctx, "/users/self", url.Values{}, &r); err != nil {
		return "", err
	}
	if r.User.ID == "" {
		return "", errors.New("Foursquare returned no user ID")
	}
	return r.User.ID, nil
}

func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	q.Set("v", apiVersion)
	q.Set("oauth_token", c.Token)
	body, err := c.HTTP.Do(ctx, func() (*http.Request, error) {
		return http.NewRequest(http.MethodGet, c.BaseURL+path+"?"+q.Encode(), nil)
	})
	if err != nil {
		return err
	}
	var env struct {
		Meta struct {
			Code      int    `json:"code"`
			ErrorType string `json:"errorType"`
		} `json:"meta"`
		Response json.RawMessage `json:"response"`
	}
	if err := json.Unmarshal(body, &env); err != nil {
		return fmt.Errorf("decode Foursquare response: %w", err)
	}
	switch env.Meta.Code {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return &httpx.AuthError{Service: "Foursquare", Reason: fmt.Sprintf("meta code %d %s", env.Meta.Code, env.Meta.ErrorType)}
	default:
		return fmt.Errorf("Foursquare returned meta code %d %s", env.Meta.Code, env.Meta.ErrorType)
	}
	if err := json.Unmarshal(env.Response, out); err != nil {
		return fmt.Errorf("decode Foursquare response: %w", err)
	}
	return nil
}
