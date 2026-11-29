package home

import (
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/sonastea/ticketopia/internal/passport"
	"github.com/sonastea/ticketopia/internal/radar"
	"github.com/sonastea/ticketopia/views/layouts"
)

// PassportPage is the private discovery passport.
type PassportPage struct {
	Navigation  layouts.AccountNavPermissions
	Enabled     bool
	CSRF, Error string
	Passport    passport.Passport
}

func (p PassportPage) empty() bool {
	return len(p.Passport.Venues) == 0 && len(p.Passport.Genres) == 0
}

func (p PassportPage) located() bool {
	return p.Passport.Scope.City != "" && p.Passport.Scope.Country != ""
}

// isGoal reports whether the entry is the current next discovery.
func (p PassportPage) isGoal(kind, id string) bool {
	return p.Passport.Next != nil && p.Passport.Next.Kind == kind && p.Passport.Next.ID == id
}

func (p PassportPage) suggestions(kind string) []passport.Suggestion {
	out := []passport.Suggestion{}
	for _, s := range p.Passport.Suggestions {
		if s.Kind == kind {
			out = append(out, s)
		}
	}
	return out
}

// passportPlace names where suggestions and genre shows come from.
func passportPlace(s radar.Scope) string {
	if s.Area != "" {
		return "the " + s.Area
	}
	return s.City
}

func passportLevel(level string) string {
	switch level {
	case passport.LevelAttended:
		return "Attended"
	case passport.LevelSaved:
		return "Saved"
	case passport.LevelDiscovered:
		return "Discovered"
	}
	return "Not in your passport yet"
}

func passportKind(kind string) string {
	return ternary(kind == passport.KindVenue, "Venue", "Genre")
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// passportTally reads as "3 venues: 1 attended, 2 discovered", leaving out
// levels nothing reached.
func passportTally(t passport.Tally, one, many string) string {
	if t.Total == 0 {
		return "No " + many + " yet"
	}
	parts := []string{}
	for _, l := range []struct {
		n    int
		name string
	}{{t.Attended, "attended"}, {t.Saved, "saved"}, {t.Discovered, "discovered"}} {
		if l.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", l.n, l.name))
		}
	}
	return plural(t.Total, one, many) + ": " + strings.Join(parts, ", ")
}

// passportActions says what the person did here, in their own terms.
func passportActions(e passport.Entry) string {
	parts := []string{}
	if e.Events > 0 {
		parts = append(parts, plural(e.Events, "event of yours", "events of yours"))
	}
	if e.Saved > 0 {
		parts = append(parts, fmt.Sprintf("%d saved", e.Saved))
	}
	if e.Interested > 0 {
		parts = append(parts, fmt.Sprintf("%d interested or going", e.Interested))
	}
	if e.Attended > 0 {
		parts = append(parts, fmt.Sprintf("%d you went to", e.Attended))
	}
	if e.Recommended > 0 {
		parts = append(parts, fmt.Sprintf("%d recommended", e.Recommended))
	}
	if e.Followed {
		parts = append(parts, ternary(e.Kind == passport.KindVenue, "you follow it", "an artist you follow is mostly listed in it"))
	}
	return strings.Join(parts, " · ")
}

func passportSince(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return "Since " + t.UTC().Format("Jan 2006")
}

// passportDiscoverURL opens Discover on the venue, or on the genre around
// the person's city (Discover's own default city when none is saved).
func passportDiscoverURL(t passport.Target, s radar.Scope, now time.Time) string {
	if t.Kind == passport.KindVenue {
		return venueDiscoverURL(t.ID, now)
	}
	v := url.Values{"genre_id": {t.ID}}
	if t.CategoryID != "" {
		v.Set("category_id", t.CategoryID)
	}
	if s.City != "" && s.Country != "" {
		v.Set("city", s.City)
		v.Set("country", s.Country)
	}
	return "/?" + v.Encode()
}

func entryTarget(e passport.Entry) passport.Target {
	return passport.Target{Kind: e.Kind, ID: e.ID, Name: e.Name, CategoryID: e.CategoryID, Location: e.Location, Profile: e.Profile}
}

func passportUpcomingNote(n *passport.Next, s radar.Scope) string {
	if n.Kind == passport.KindVenue {
		return "Upcoming listings Ticketopia has stored for this venue in the next 90 days."
	}
	return "Upcoming listings Ticketopia has stored in this genre around " + passportPlace(s) + " in the next 90 days."
}

func passportKinds() []string { return []string{passport.KindVenue, passport.KindGenre} }

func suggestionNote(s passport.Suggestion) string {
	n := plural(s.Upcoming, "upcoming listing", "upcoming listings")
	if s.Location != "" {
		return s.Location + " · " + n
	}
	return n
}
