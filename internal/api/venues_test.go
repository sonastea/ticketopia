package api

import (
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/sonastea/ticketopia/internal/kv"
)

// The venue routes reach the profile service with the venue ID from the path
// (beside /api/v1/venues/:target_id), reject queries and bad IDs, and without
// a stored catalog answer 503, never a misleading 404.
func TestVenueProfileRoutes(t *testing.T) {
	t.Setenv("IP_GEOLOCATION_ENABLED", "false")
	t.Setenv("TICKETMASTER_KEY", "")
	app, err := NewAPI(t.Context(), zerolog.Nop(), kv.NewMemory())
	if err != nil {
		t.Fatal(err)
	}
	e := app.Routes()
	get := func(path string) (int, string, string) {
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		body, _ := io.ReadAll(rec.Body)
		return rec.Code, rec.Header().Get("Content-Type"), string(body)
	}
	for _, tc := range []struct {
		path, want string
		status     int
	}{
		{"/api/v1/venues/ticketmaster:Hall/profile", "temporarily_unavailable", 503},
		{"/api/v1/venues/ticketmaster:Hall/profile?x=1", `"query"`, 400},
		{"/api/v1/venues/ticketmaster:Hall/profile?;", `"query"`, 400},
		{"/api/v1/venues/ticketmaster:Hall/profile?", `"query"`, 400},
		{"/api/v1/venues/not-a-venue/profile", `"venue_id"`, 400},
		{"/venues/ticketmaster:Hall", "Venue unavailable", 503},
		{"/venues/not-a-venue", "Venue unavailable", 400},
	} {
		status, _, body := get(tc.path)
		if status != tc.status || !strings.Contains(body, tc.want) {
			t.Errorf("%s: %d %.200s", tc.path, status, body)
		}
	}
}

// Signing in or following from a venue page returns to that page, rebuilt
// from a valid venue ID; anything else falls back.
func TestVenueReturnPaths(t *testing.T) {
	for raw, want := range map[string]string{
		"/venues/ticketmaster:Hall":         "/venues/ticketmaster:Hall",
		"/venues/ticketmaster%3AHall":       "/venues/ticketmaster:Hall",
		"/venues/ticketmaster:Hall?x=1":     "/me",
		"/venues/ticketmaster:Hall#top":     "/me",
		"/venues/ticketmaster:Hall/../../x": "/me",
		"/venues/not-a-venue":               "/me",
		"//evil.example/venues/x":           "/me",
	} {
		if got := safeAuthReturn(raw); got != want {
			t.Errorf("sign-in %q: %q, want %q", raw, got, want)
		}
		followWant := want
		if want == "/me" {
			followWant = "/follows"
		}
		if got := safeFollowReturn(raw); got != followWant {
			t.Errorf("follow %q: %q, want %q", raw, got, followWant)
		}
	}
}
