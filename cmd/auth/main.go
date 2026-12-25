// Command auth signs in to Foursquare or Google in a browser and saves the token to .env.
package main

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jamietsao/swarm-calendar-sync/internal/dotenv"
	"github.com/jamietsao/swarm-calendar-sync/internal/httpx"
)

const (
	envFile = ".env"
	addr    = "127.0.0.1:8788"
)

type provider struct {
	name         string
	path         string
	authorizeURL string
	tokenURL     string
	// tokenMethod is GET when the token endpoint takes its parameters in the query.
	tokenMethod string
	idKey       string
	secretKey   string
	extra       url.Values
	// tokenField is the response field to save, and tokenKey is its name in .env.
	tokenField string
	tokenKey   string
}

var providers = map[string]provider{
	"foursquare": {
		name:         "Foursquare",
		path:         "/foursquare",
		authorizeURL: "https://foursquare.com/oauth2/authenticate",
		tokenURL:     "https://foursquare.com/oauth2/access_token",
		tokenMethod:  http.MethodGet,
		idKey:        "FOURSQUARE_CLIENT_ID",
		secretKey:    "FOURSQUARE_CLIENT_SECRET",
		tokenField:   "access_token",
		tokenKey:     "FOURSQUARE_TOKEN",
	},
	"google": {
		name:         "Google",
		path:         "/google",
		authorizeURL: "https://accounts.google.com/o/oauth2/v2/auth",
		tokenURL:     "https://oauth2.googleapis.com/token",
		tokenMethod:  http.MethodPost,
		idKey:        "GOOGLE_CLIENT_ID",
		secretKey:    "GOOGLE_CLIENT_SECRET",
		extra: url.Values{
			"access_type": {"offline"},
			"prompt":      {"consent"},
			"scope":       {"https://www.googleapis.com/auth/calendar.events"},
		},
		tokenField: "refresh_token",
		tokenKey:   "GOOGLE_REFRESH_TOKEN",
	},
}

func (p provider) redirectURL() string { return "http://localhost:8788" + p.path }

func (p provider) signInURL(clientID, state string) string {
	q := url.Values{"client_id": {clientID}, "response_type": {"code"}, "redirect_uri": {p.redirectURL()}, "state": {state}}
	for k, v := range p.extra {
		q[k] = v
	}
	return p.authorizeURL + "?" + q.Encode()
}

func main() {
	log.SetFlags(0)
	var p provider
	ok := len(os.Args) == 2
	if ok {
		p, ok = providers[os.Args[1]]
	}
	if !ok {
		log.Fatal("usage: go run ./cmd/auth foursquare|google")
	}
	if err := signIn(p); err != nil {
		log.Fatalf("sign-in failed: %v", err)
	}
	log.Printf("Saved %s to %s.", p.tokenKey, envFile)
}

func signIn(p provider) error {
	env, err := dotenv.Load(envFile)
	if err != nil {
		return err
	}
	id, secret := env[p.idKey], env[p.secretKey]
	if id == "" || secret == "" {
		return fmt.Errorf("set %s and %s in %s first", p.idKey, p.secretKey, envFile)
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return err
	}
	state := hex.EncodeToString(b)

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	codes, errs := make(chan string, 1), make(chan error, 1)
	srv := &http.Server{Handler: callback(p.path, state, codes, errs), ReadHeaderTimeout: 10 * time.Second}
	go srv.Serve(ln)
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		srv.Shutdown(ctx) // lets the browser receive the final page
	}()

	log.Printf("Open this address in your browser:\n\n%s\n", p.signInURL(id, state))
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	select {
	case code := <-codes:
		token, err := exchange(ctx, httpx.New(p.name), p, id, secret, code)
		if err != nil {
			return err
		}
		return dotenv.Set(envFile, p.tokenKey, token)
	case err := <-errs:
		return err
	case <-ctx.Done():
		return errors.New("timed out waiting for the browser")
	}
}

// callback receives the browser's redirect. Requests with the wrong state are ignored.
func callback(path, state string, codes chan<- string, errs chan<- error) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+path, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			http.Error(w, "state does not match", http.StatusBadRequest)
			return
		}
		if q.Get("code") == "" {
			http.Error(w, "Sign-in was not completed. See the terminal.", http.StatusBadRequest)
			select {
			case errs <- fmt.Errorf("the service returned no code: %q", q.Get("error")):
			default:
			}
			return
		}
		fmt.Fprintln(w, "Done. You can close this tab and return to the terminal.")
		select {
		case codes <- q.Get("code"):
		default:
		}
	})
	return mux
}

func exchange(ctx context.Context, c *httpx.Client, p provider, id, secret, code string) (string, error) {
	form := url.Values{"client_id": {id}, "client_secret": {secret}, "grant_type": {"authorization_code"},
		"redirect_uri": {p.redirectURL()}, "code": {code}}.Encode()
	body, err := c.Do(ctx, func() (*http.Request, error) {
		if p.tokenMethod == http.MethodGet {
			return http.NewRequest(http.MethodGet, p.tokenURL+"?"+form, nil)
		}
		req, err := http.NewRequest(http.MethodPost, p.tokenURL, strings.NewReader(form))
		if err == nil {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		return req, err
	})
	if err != nil {
		return "", err
	}
	var r map[string]any
	if json.Unmarshal(body, &r) != nil {
		return "", fmt.Errorf("%s returned an unreadable token response", p.name)
	}
	token, _ := r[p.tokenField].(string)
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return "", fmt.Errorf("%s returned no %s", p.name, p.tokenField)
	}
	return token, nil
}
