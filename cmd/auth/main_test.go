package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/jamietsao/swarm-calendar-sync/internal/httpx"
)

func TestCallbackChecksState(t *testing.T) {
	codes, errs := make(chan string, 1), make(chan error, 1)
	h := callback("/google", "good", codes, errs)
	get := func(q string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "/google?"+q, nil))
		return rec.Code
	}
	if get("state=bad&code=x") != 400 || get("code=x") != 400 || len(codes)+len(errs) != 0 {
		t.Error("accepted a request with the wrong state")
	}
	if get("state=good&error=access_denied") != 400 || len(errs) != 1 {
		t.Error("denial was not reported")
	}
	if get("state=good&code=x") != 200 || <-codes != "x" {
		t.Error("rejected a valid request")
	}
}

func TestSignInURLAsksForOneScope(t *testing.T) {
	u, err := url.Parse(providers["google"].signInURL("id", "st"))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	if q.Get("scope") != "https://www.googleapis.com/auth/calendar.events" || q.Get("access_type") != "offline" ||
		q.Get("prompt") != "consent" || q.Get("state") != "st" || q.Get("redirect_uri") != "http://localhost:8788/google" {
		t.Errorf("query: %v", q)
	}
}

func TestExchange(t *testing.T) {
	for name, p := range providers {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != p.tokenMethod || r.FormValue("code") != "CODE" || r.FormValue("client_secret") != "SEC" {
				t.Errorf("%s: bad request", name)
			}
			w.Write([]byte(`{"` + p.tokenField + `":"TOK"}`))
		}))
		p.tokenURL = srv.URL
		got, err := exchange(context.Background(), httpx.New(p.name), p, "ID", "SEC", "CODE")
		if err != nil || got != "TOK" {
			t.Errorf("%s: %q, %v", name, got, err)
		}
		srv.Close()
	}
}
