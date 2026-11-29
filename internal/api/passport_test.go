package api

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/passport"
	"github.com/sonastea/ticketopia/internal/radar"
)

type passportStub struct {
	owner string
	goal  *passport.Goal
}

func (s *passportStub) Read(_ context.Context, owner string, _ time.Time, _ time.Duration, _ func(accounts.Preferences) radar.Scope) (passport.Dataset, error) {
	if owner != s.owner {
		return passport.Dataset{}, nil
	}
	saved := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	return passport.Dataset{
		Actions: []passport.Action{{EventID: "ticketmaster:e", SavedAt: &saved,
			Venues:          []models.Venue{{ID: "ticketmaster:Hall", Place: models.Place{Name: "Private <Hall>", City: "Berlin"}}},
			Classifications: []models.Classification{{Primary: true, Segment: &models.NamedID{ID: "music", Name: "Music"}, Genre: &models.NamedID{ID: "rock", Name: "Rock"}}}}},
		Goal: s.goal,
	}, nil
}
func (s *passportStub) Target(_ context.Context, kind, id string) (passport.Target, error) {
	if id != "ticketmaster:Hall" && id != "rock" {
		return passport.Target{}, passport.ErrTargetNotFound
	}
	return passport.Target{Kind: kind, ID: id, Name: "Private <Hall>"}, nil
}
func (s *passportStub) SetGoal(_ context.Context, owner string, t passport.Target, at time.Time) error {
	if owner == s.owner {
		s.goal = &passport.Goal{Target: t, ChosenAt: at}
	}
	return nil
}
func (s *passportStub) ClearGoal(_ context.Context, owner string) error {
	if owner == s.owner {
		s.goal = nil
	}
	return nil
}

// The passport is owner-only on the web and the API, which share one
// service; writes need CSRF and the plain form works without JavaScript.
func TestPassportRoutes(t *testing.T) {
	a, auth, browser, bearer, csrf := accountAPI(t)
	stub := &passportStub{owner: auth.account.ID}
	a.passport = passport.New(stub, time.Hour)
	for _, tc := range []struct {
		method, path, body, cookie, token, csrf string
		status                                  int
	}{
		{"GET", "/api/v1/me/passport", "", "", "", "", 401},
		{"GET", "/api/v1/me/passport", "", browser, "", "", 200},
		{"GET", "/api/v1/me/passport?owner=x", "", "", bearer, "", 400},
		{"PUT", "/api/v1/me/passport/next", `{"kind":"venue","id":"ticketmaster:Hall"}`, browser, "", "", 403},
		{"PUT", "/api/v1/me/passport/next", `{"kind":"venue","id":"ticketmaster:Nowhere"}`, "", bearer, "", 404},
		{"PUT", "/api/v1/me/passport/next", `{"kind":"artist","id":"x"}`, "", bearer, "", 400},
		{"PUT", "/api/v1/me/passport/next", `{"kind":"venue","id":"ticketmaster:Hall","extra":1}`, "", bearer, "", 400},
		{"DELETE", "/api/v1/me/passport/next", "x", "", bearer, "", 400},
		{"GET", "/me/passport?x=1", "", browser, "", "", 400},
	} {
		w := accountRequest(a, tc.method, tc.path, tc.body, tc.cookie, tc.token, tc.csrf, "", "")
		if w.Code != tc.status || w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal(tc, w.Code, w.Body.String())
		}
	}
	if w := accountRequest(a, "GET", "/me/passport", "", "", "", "", "", ""); w.Code != 303 || !strings.Contains(w.Header().Get("Location"), url.QueryEscape("/me/passport")) {
		t.Fatal("signed-out page", w.Code, w.Header())
	}
	w := accountRequest(a, "PUT", "/api/v1/me/passport/next", `{"kind":"venue","id":"ticketmaster:Hall"}`, "", bearer, "", "", "")
	var got passport.Passport
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Next == nil || got.Next.Level != passport.LevelSaved || len(got.Venues) != 1 {
		t.Fatal(w.Code, w.Body.String())
	}
	page := accountRequest(a, "GET", "/me/passport", "", browser, "", "", "", "").Body.String()
	for _, want := range []string{"Private &lt;Hall&gt;", "Your next discovery", "Stop aiming for this", `aria-current="page"`, "1 venue: 1 saved"} {
		if !strings.Contains(page, want) {
			t.Fatalf("page lacks %q: %s", want, page)
		}
	}
	// The plain form clears and sets, returning to the next discovery.
	form := url.Values{"csrf_token": {csrf}, "action": {"clear"}}.Encode()
	if w := accountRequest(a, "POST", "/me/passport/next", form, browser, "", "", "https://events.example", "application/x-www-form-urlencoded"); w.Code != 303 || w.Header().Get("Location") != "/me/passport#next-discovery" || stub.goal != nil {
		t.Fatal("form clear", w.Code, w.Body.String())
	}
	form = url.Values{"csrf_token": {csrf}, "action": {"set"}, "kind": {"genre"}, "id": {"rock"}}.Encode()
	if w := accountRequest(a, "POST", "/me/passport/next", form, browser, "", "", "https://events.example", "application/x-www-form-urlencoded"); w.Code != 303 || stub.goal == nil || stub.goal.ID != "rock" {
		t.Fatal("form set", w.Code, w.Body.String())
	}
	form = url.Values{"action": {"clear"}}.Encode()
	if w := accountRequest(a, "POST", "/me/passport/next", form, browser, "", "", "https://events.example", "application/x-www-form-urlencoded"); w.Code != 403 || stub.goal == nil {
		t.Fatal("form without CSRF", w.Code)
	}
}
