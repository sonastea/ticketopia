package home

import (
	"strings"
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/passport"
	"github.com/sonastea/ticketopia/internal/radar"
)

// The passport page's states: empty, with entries and suggestions, with a
// next discovery (venue and genre), and a genre goal without a city.
func TestPassportPageStates(t *testing.T) {
	empty := renderNeighbor(t, Passport(PassportPage{Enabled: true, CSRF: "c", Passport: passport.Passport{Suggestions: []passport.Suggestion{}}}))
	for _, want := range []string{"Your passport is empty", "Browsing alone never adds anything", "For nearby ideas, choose a city", "Attendance is what you report", "Optional: pick one venue or genre"} {
		if !strings.Contains(empty, want) {
			t.Errorf("empty page lacks %q", want)
		}
	}

	since := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	full := passport.Passport{
		Scope:   radar.Scope{City: "Los Angeles", Country: "US", Area: "Los Angeles area"},
		Summary: passport.Summary{Venues: passport.Tally{Total: 2, Attended: 1, Discovered: 1}, Genres: passport.Tally{Total: 1, Saved: 1}},
		Venues: []passport.Entry{
			{Kind: "venue", ID: "ticketmaster:Hall", Name: "The Hall", Location: "Los Angeles, CA", Level: passport.LevelAttended, Since: since, Events: 2, Attended: 1, Saved: 1, Profile: true},
			{Kind: "venue", ID: "ticketmaster:Club", Name: "The Club", Level: passport.LevelDiscovered, Since: since, Followed: true},
		},
		Genres:      []passport.Entry{{Kind: "genre", ID: "rock", Name: "Rock", CategoryID: "music", Level: passport.LevelSaved, Since: since, Events: 1, Saved: 1}},
		Suggestions: []passport.Suggestion{{Target: passport.Target{Kind: "venue", ID: "ticketmaster:New", Name: "New Room", Location: "Glendale, CA"}, Upcoming: 12}, {Target: passport.Target{Kind: "genre", ID: "jazz", Name: "Jazz"}, Upcoming: 1}},
	}
	body := renderNeighbor(t, Passport(PassportPage{Enabled: true, CSRF: "c", Passport: full}))
	for _, want := range []string{"2 venues: 1 attended, 1 discovered", "1 genre: 1 saved", "Attended", "Since Nov 2026", "2 events of yours · 1 saved · 1 you went to",
		"you follow it", `href="/venues/ticketmaster:Hall"`, "genre_id=rock", "category_id=music", "city=Los+Angeles", "around the Los Angeles area",
		"New Room", "Glendale, CA · 12 upcoming listings", "1 upcoming listing", `Aim for this<span class="sr-only">: New Room</span>`, `name="kind" value="venue"`, `name="csrf_token" value="c"`} {
		if !strings.Contains(body, want) {
			t.Errorf("full page lacks %q", want)
		}
	}
	if strings.Contains(body, `href="/venues/ticketmaster:Club"`) {
		t.Error("a venue without a profile links to one")
	}

	withGoal := full
	withGoal.Suggestions = []passport.Suggestion{}
	withGoal.Next = &passport.Next{Target: passport.Target{Kind: "venue", ID: "ticketmaster:Hall", Name: "The Hall", Profile: true}, Level: passport.LevelAttended,
		Upcoming: []models.Event{{ID: "ticketmaster:E1", Name: "Late Show", Meta: &models.Freshness{Stale: true}}}}
	body = renderNeighbor(t, Passport(PassportPage{Enabled: true, CSRF: "c", Passport: withGoal}))
	for _, want := range []string{"Late Show", "Last-known listing", "Stop aiming for this", `value="clear"`, "Venue profile", "Your next discovery", "Aim for this instead", "stored for this venue"} {
		if !strings.Contains(body, want) {
			t.Errorf("goal page lacks %q", want)
		}
	}
	if strings.Contains(body, `Aim for this instead<span class="sr-only">: The Hall</span>`) {
		t.Error("the current goal offers itself again")
	}

	genre := withGoal
	genre.Scope = radar.Scope{}
	genre.Next = &passport.Next{Target: passport.Target{Kind: "genre", ID: "jazz", Name: "Jazz"}, Level: passport.LevelNotYet, Upcoming: []models.Event{}, NeedsLocation: true}
	body = renderNeighbor(t, Passport(PassportPage{Enabled: true, CSRF: "c", Passport: genre}))
	for _, want := range []string{"Not in your passport yet", "Choose your city", "Jazz"} {
		if !strings.Contains(body, want) {
			t.Errorf("genre goal page lacks %q", want)
		}
	}
	quiet := withGoal
	quiet.Next = &passport.Next{Target: passport.Target{Kind: "venue", ID: "ticketmaster:Hall", Name: "The Hall"}, Level: passport.LevelNotYet, Upcoming: []models.Event{}}
	if body := renderNeighbor(t, Passport(PassportPage{Enabled: true, Passport: quiet})); !strings.Contains(body, "check back another week") {
		t.Error("a quiet goal doesn't say it stays")
	}
}
