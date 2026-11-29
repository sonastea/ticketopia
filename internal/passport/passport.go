// Package passport is a person's private record of the distinct venues and
// genres they have explored, derived from their own explicit actions: saves,
// Interested choices (with Going and Went), recommendations and follows.
// Nothing here is inferred from page views or clicks, and nothing is public.
//
// Entries are read from the current records, not a parallel log: repeating
// save and unsave never adds an entry, and removing the last action at a
// venue or in a genre removes its entry. The one stored choice is the
// person's optional "next discovery".
package passport

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/discovery"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/radar"
)

var (
	ErrUnavailable = errors.New("passport unavailable")
	// ErrTargetNotFound is a venue or genre with no stored listing.
	ErrTargetNotFound = errors.New("discovery target not found")
)

// Kinds and levels. A level is the furthest an entry has reached.
const (
	KindVenue = "venue"
	KindGenre = "genre"

	LevelDiscovered = "discovered"
	LevelSaved      = "saved"
	LevelAttended   = "attended"
	// LevelNotYet is a next discovery that isn't in the passport yet.
	LevelNotYet = "not_yet"
)

const (
	// UpcomingLimit is how many upcoming events a next discovery lists.
	UpcomingLimit = 5
	// SuggestionLimit is how many venues and how many genres are suggested.
	SuggestionLimit = 4
)

// Entry is one venue or genre in the passport. Counts are distinct events
// of the person's own, by what they did with each.
type Entry struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
	// Location is a venue's city and region, when known.
	Location string `json:"location,omitempty"`
	// CategoryID is a genre's category, which Discover's genre filter needs.
	CategoryID string `json:"category_id,omitempty"`
	Level      string `json:"level"`
	// Since is the earliest of the person's current actions here.
	Since       time.Time `json:"since"`
	Events      int       `json:"events"`
	Saved       int       `json:"saved"`
	Interested  int       `json:"interested"`
	Attended    int       `json:"attended"`
	Recommended int       `json:"recommended"`
	// Followed is a venue follow, or, for a genre, a followed artist whose
	// stored listings are mostly in it.
	Followed bool `json:"followed"`
	// Profile reports whether the venue has a public profile page.
	Profile bool `json:"profile,omitempty"`
}

// Tally counts entries by the level each reached.
type Tally struct {
	Total      int `json:"total"`
	Discovered int `json:"discovered"`
	Saved      int `json:"saved"`
	Attended   int `json:"attended"`
}

type Summary struct {
	Venues Tally `json:"venues"`
	Genres Tally `json:"genres"`
}

// Target is a venue or genre resolved from stored listings.
type Target struct {
	Kind       string `json:"kind"`
	ID         string `json:"id"`
	Name       string `json:"name"`
	CategoryID string `json:"category_id,omitempty"`
	Location   string `json:"location,omitempty"`
	Profile    bool   `json:"profile,omitempty"`
}

// Next is the person's chosen next discovery, with matching upcoming events
// from stored listings: at the venue, or in the genre around their city.
type Next struct {
	Target
	ChosenAt time.Time `json:"chosen_at"`
	// Level is the target's passport level, or not_yet.
	Level    string         `json:"level"`
	Upcoming []models.Event `json:"upcoming"`
	// NeedsLocation is a genre with no saved city to look around.
	NeedsLocation bool `json:"needs_location,omitempty"`
}

// Suggestion is a venue or genre near the person's city, not yet in their
// passport, with how many upcoming stored listings it has in the window.
type Suggestion struct {
	Target
	Upcoming int `json:"upcoming"`
}

type Passport struct {
	Summary Summary `json:"summary"`
	Venues  []Entry `json:"venues"`
	Genres  []Entry `json:"genres"`
	Next    *Next   `json:"next"`
	// Suggestions are empty without a saved city.
	Suggestions []Suggestion `json:"suggestions"`
	Scope       radar.Scope  `json:"scope"`
}

// Action is one of the person's events with what they did with it. Venues
// and Classifications are the stored listing's.
type Action struct {
	EventID         string
	Venues          []models.Venue
	Classifications []models.Classification
	SavedAt         *time.Time
	// Stage is the Interested stage (interested, going or went), if any.
	Stage         string
	InterestedAt  *time.Time
	RecommendedAt *time.Time
}

// VenueFollow is a followed venue with its stored details.
type VenueFollow struct {
	Venue      models.FollowTarget
	FollowedAt time.Time
	Profile    bool
}

// ArtistGenre is a followed artist's most-listed primary genre in stored
// listings.
type ArtistGenre struct {
	ArtistID   string
	Genre      models.NamedID
	CategoryID string
	FollowedAt time.Time
}

// Goal is the stored next discovery.
type Goal struct {
	Target
	ChosenAt time.Time
}

// Candidate is a venue or genre with upcoming listings around the city.
type Candidate struct {
	Target
	Upcoming int
}

// Dataset is one consistent read of everything a passport is built from.
type Dataset struct {
	Preferences  accounts.Preferences
	Actions      []Action
	VenueFollows []VenueFollow
	ArtistGenres []ArtistGenre
	// Profiles are event venues that have a public profile.
	Profiles map[string]bool
	Goal     *Goal
	// Upcoming are the goal's soonest upcoming listings, possibly several
	// dates of one show; the service keeps one per name.
	Upcoming   []models.Event
	Candidates []Candidate
}

// Repository reads a passport's records in one snapshot. scope is the
// person's date window and city; the goal's upcoming events and the
// suggestions come from stored listings within it.
type Repository interface {
	Read(ctx context.Context, owner string, now time.Time, freshFor time.Duration, scope func(accounts.Preferences) radar.Scope) (Dataset, error)
	Target(ctx context.Context, kind, id string) (Target, error)
	SetGoal(ctx context.Context, owner string, t Target, at time.Time) error
	ClearGoal(ctx context.Context, owner string) error
}

type Service struct {
	repo     Repository
	freshFor time.Duration
	now      func() time.Time
}

func New(repo Repository, freshFor time.Duration) *Service {
	if freshFor <= 0 {
		freshFor = 6 * time.Hour
	}
	return &Service{repo, freshFor, func() time.Time { return time.Now().UTC() }}
}

// WithClock replaces the clock, for tests.
func (s *Service) WithClock(now func() time.Time) *Service { s.now = now; return s }

var genreID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// Validate checks a next-discovery choice's shape before any lookup.
func Validate(kind, id string) error {
	switch kind {
	case KindVenue:
		rest, ok := strings.CutPrefix(id, "ticketmaster:")
		if !ok || !genreID.MatchString(rest) {
			return &accounts.ValidationError{Field: "id", Message: "use a ticketmaster: prefixed venue ID from an event or your passport"}
		}
	case KindGenre:
		if !genreID.MatchString(id) {
			return &accounts.ValidationError{Field: "id", Message: "use a genre ID from an event or your passport"}
		}
	default:
		return &accounts.ValidationError{Field: "kind", Message: "choose venue or genre"}
	}
	return nil
}

// Read builds the person's passport.
func (s *Service) Read(ctx context.Context, owner string) (Passport, error) {
	if !accounts.ValidID(owner) {
		return Passport{}, accounts.ErrUnauthenticated
	}
	if s.repo == nil {
		return Passport{}, ErrUnavailable
	}
	now := s.now()
	d, err := s.repo.Read(ctx, owner, now, s.freshFor, func(p accounts.Preferences) radar.Scope { return Scope(p, now) })
	if err != nil {
		return Passport{}, readError(err)
	}
	return Build(d, Scope(d.Preferences, now)), nil
}

// Choose makes a venue or genre with a stored listing the person's next
// discovery, replacing any earlier choice.
func (s *Service) Choose(ctx context.Context, owner, kind, id string) error {
	if !accounts.ValidID(owner) {
		return accounts.ErrUnauthenticated
	}
	if err := Validate(kind, id); err != nil {
		return err
	}
	if s.repo == nil {
		return ErrUnavailable
	}
	t, err := s.repo.Target(ctx, kind, id)
	if err != nil {
		return readError(err)
	}
	return readError(s.repo.SetGoal(ctx, owner, t, s.now()))
}

// SetNext chooses the next discovery and returns the updated passport.
func (s *Service) SetNext(ctx context.Context, owner, kind, id string) (Passport, error) {
	if err := s.Choose(ctx, owner, kind, id); err != nil {
		return Passport{}, err
	}
	return s.Read(ctx, owner)
}

// ClearNext removes the next discovery; clearing none changes nothing.
func (s *Service) ClearNext(ctx context.Context, owner string) error {
	if !accounts.ValidID(owner) {
		return accounts.ErrUnauthenticated
	}
	if s.repo == nil {
		return ErrUnavailable
	}
	return readError(s.repo.ClearGoal(ctx, owner))
}

func readError(err error) error {
	var validation *accounts.ValidationError
	if err == nil || errors.Is(err, ErrTargetNotFound) || errors.As(err, &validation) || errors.Is(err, accounts.ErrUnauthenticated) {
		return err
	}
	return ErrUnavailable
}

// Scope is the person's city and the 90-day window from today in their time
// zone, as Radar uses, with the city's metro area named.
func Scope(p accounts.Preferences, now time.Time) radar.Scope {
	return radar.DateScope(p, now)
}

// Build turns one dataset into a passport. It is pure, so every rule about
// what counts is tested without a database.
func Build(d Dataset, scope radar.Scope) Passport {
	venues, genres := map[string]*Entry{}, map[string]*Entry{}
	type seen struct{ saved, interested, attended, recommended bool }
	add := func(m map[string]*Entry, kind, id, name string, at time.Time) *Entry {
		e := m[id]
		if e == nil {
			e = &Entry{Kind: kind, ID: id, Name: name, Since: at}
			m[id] = e
		}
		if e.Name == "" {
			e.Name = name
		}
		if !at.IsZero() && (e.Since.IsZero() || at.Before(e.Since)) {
			e.Since = at
		}
		return e
	}
	count := func(e *Entry, a Action) {
		e.Events++
		if a.SavedAt != nil {
			e.Saved++
		}
		switch a.Stage {
		case "interested", "going":
			e.Interested++
		case "went":
			e.Attended++
		}
		if a.RecommendedAt != nil {
			e.Recommended++
		}
	}
	for _, a := range d.Actions {
		if upsell(a.Classifications) {
			continue
		}
		at := earliest(a.SavedAt, a.InterestedAt, a.RecommendedAt)
		// One event counts once per venue, even if listed twice.
		done := map[string]bool{}
		for _, v := range a.Venues {
			if v.ID == "" || done[v.ID] {
				continue
			}
			done[v.ID] = true
			e := add(venues, KindVenue, v.ID, strings.TrimSpace(v.Name), at)
			if e.Location == "" {
				e.Location = place(v.Place)
			}
			e.Profile = e.Profile || d.Profiles[v.ID]
			count(e, a)
		}
		if g, category := PrimaryGenre(a.Classifications); g != nil {
			e := add(genres, KindGenre, g.ID, g.Name, at)
			if e.CategoryID == "" {
				e.CategoryID = category
			}
			count(e, a)
		}
	}
	for _, f := range d.VenueFollows {
		e := add(venues, KindVenue, f.Venue.ID, strings.TrimSpace(f.Venue.Name), f.FollowedAt)
		e.Followed = true
		e.Profile = e.Profile || f.Profile
		if e.Location == "" && f.Venue.Location != nil {
			e.Location = place(*f.Venue.Location)
		}
	}
	for _, f := range d.ArtistGenres {
		if !namedGenre(&f.Genre) {
			continue
		}
		e := add(genres, KindGenre, f.Genre.ID, f.Genre.Name, f.FollowedAt)
		e.Followed = true
		if e.CategoryID == "" {
			e.CategoryID = f.CategoryID
		}
	}
	p := Passport{Venues: finish(venues), Genres: finish(genres), Suggestions: []Suggestion{}, Scope: scope}
	p.Summary = Summary{tally(p.Venues), tally(p.Genres)}
	if m, ok := metro(scope); ok {
		p.Scope.Area = m
	}
	if d.Goal != nil {
		n := &Next{Target: d.Goal.Target, ChosenAt: d.Goal.ChosenAt, Level: LevelNotYet, Upcoming: oncePerName(d.Upcoming, UpcomingLimit)}
		list := p.Genres
		if n.Kind == KindVenue {
			list = p.Venues
		}
		for _, e := range list {
			if e.ID == n.ID {
				n.Level = e.Level
				// The passport's current details win over the stored label.
				if e.Name != "" {
					n.Name = e.Name
				}
				n.Profile = n.Profile || e.Profile
			}
		}
		n.NeedsLocation = n.Kind == KindGenre && (scope.City == "" || scope.Country == "")
		p.Next = n
	}
	have := map[string]bool{}
	for _, e := range append(slices.Clone(p.Venues), p.Genres...) {
		have[e.Kind+":"+e.ID] = true
	}
	if d.Goal != nil {
		have[d.Goal.Kind+":"+d.Goal.ID] = true
	}
	perKind := map[string]int{}
	for _, c := range d.Candidates {
		if have[c.Kind+":"+c.ID] || perKind[c.Kind] >= SuggestionLimit || strings.TrimSpace(c.Name) == "" {
			continue
		}
		perKind[c.Kind]++
		p.Suggestions = append(p.Suggestions, Suggestion{c.Target, c.Upcoming})
	}
	return p
}

// metro names the metro area the scope's city belongs to, as Radar does.
func metro(s radar.Scope) (string, bool) {
	if s.City == "" || s.Country == "" {
		return "", false
	}
	m, ok := discovery.MetroFor(s.City, s.Country)
	return m.Name, ok
}

func finish(m map[string]*Entry) []Entry {
	out := make([]Entry, 0, len(m))
	for _, e := range m {
		switch {
		case e.Attended > 0:
			e.Level = LevelAttended
		case e.Saved > 0:
			e.Level = LevelSaved
		default:
			e.Level = LevelDiscovered
		}
		if e.Name == "" {
			e.Name = e.ID
		}
		out = append(out, *e)
	}
	// Newest discoveries first, then by name.
	slices.SortFunc(out, func(a, b Entry) int {
		if c := b.Since.Compare(a.Since); c != 0 {
			return c
		}
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

func tally(entries []Entry) Tally {
	t := Tally{Total: len(entries)}
	for _, e := range entries {
		switch e.Level {
		case LevelAttended:
			t.Attended++
		case LevelSaved:
			t.Saved++
		default:
			t.Discovered++
		}
	}
	return t
}

// PrimaryGenre is the first primary classification's genre and category, or
// nil when it has none or Ticketmaster's "Undefined", as venue profiles count.
func PrimaryGenre(classes []models.Classification) (*models.NamedID, string) {
	for _, c := range classes {
		if !c.Primary {
			continue
		}
		if !namedGenre(c.Genre) {
			return nil, ""
		}
		category := ""
		if c.Segment != nil {
			category = c.Segment.ID
		}
		return c.Genre, category
	}
	return nil, ""
}

func namedGenre(g *models.NamedID) bool {
	return g != nil && g.ID != "" && strings.TrimSpace(g.Name) != "" && g.Name != "Undefined"
}

func upsell(classes []models.Classification) bool {
	return models.Event{Classifications: classes}.Upsell()
}

func earliest(times ...*time.Time) time.Time {
	var out time.Time
	for _, t := range times {
		if t != nil && (out.IsZero() || t.Before(out)) {
			out = *t
		}
	}
	return out
}

func place(p models.Place) string {
	parts := []string{}
	for _, s := range []string{p.City, p.State} {
		if s = strings.TrimSpace(s); s != "" {
			parts = append(parts, s)
		}
	}
	return strings.Join(parts, ", ")
}

// oncePerName keeps the first listing of each exact name, up to n, so a run
// of dates shows once.
func oncePerName(events []models.Event, n int) []models.Event {
	out := []models.Event{}
	seen := map[string]bool{}
	for _, e := range events {
		if seen[e.Name] {
			continue
		}
		seen[e.Name] = true
		out = append(out, e)
		if len(out) == n {
			break
		}
	}
	return out
}
