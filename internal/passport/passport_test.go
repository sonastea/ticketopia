package passport

import (
	"fmt"
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/radar"
)

func at(day int) *time.Time {
	t := time.Date(2026, 11, day, 0, 0, 0, 0, time.UTC)
	return &t
}

func classes(id, name string) []models.Classification {
	return []models.Classification{{Primary: true, Segment: &models.NamedID{ID: "music", Name: "Music"}, Genre: &models.NamedID{ID: id, Name: name}}}
}

// Levels follow the furthest action: Went is attended, any save is saved,
// anything else (Interested, Going, a recommendation, a follow) discovered.
// An event counts once per venue, add-ons and unnamed genres never count,
// and the earliest current action dates the entry.
func TestBuildLevelsAndCounts(t *testing.T) {
	hall := models.Venue{ID: "ticketmaster:Hall", Place: models.Place{Name: "Hall", City: "Berlin", State: "BE"}}
	d := Dataset{
		Actions: []Action{
			{EventID: "a", Venues: []models.Venue{hall, hall}, Classifications: classes("rock", "Rock"), Stage: "going", InterestedAt: at(5)},
			{EventID: "b", Venues: []models.Venue{hall}, Classifications: classes("rock", "Rock"), SavedAt: at(3), RecommendedAt: at(9)},
			{EventID: "c", Venues: []models.Venue{{ID: "ticketmaster:Club", Place: models.Place{Name: "Club"}}}, Classifications: classes("jazz", "Jazz"), Stage: "went", InterestedAt: at(7)},
			{EventID: "d", Venues: []models.Venue{{ID: "ticketmaster:Lot"}}, Classifications: []models.Classification{{Primary: true, Type: &models.NamedID{ID: models.UpsellType}}}, SavedAt: at(1)},
			{EventID: "e", Venues: []models.Venue{{ID: "ticketmaster:Barn", Place: models.Place{Name: "Barn"}}}, Classifications: classes("x", "Undefined"), Stage: "interested", InterestedAt: at(8)},
		},
		VenueFollows: []VenueFollow{{Venue: models.FollowTarget{Kind: "venue", ID: "ticketmaster:Hall", Name: "Hall"}, FollowedAt: time.Date(2026, 10, 1, 0, 0, 0, 0, time.UTC), Profile: true}},
		ArtistGenres: []ArtistGenre{{ArtistID: "a1", Genre: models.NamedID{ID: "folk", Name: "Folk"}, CategoryID: "music", FollowedAt: *at(2)}, {ArtistID: "a2", Genre: models.NamedID{ID: "u", Name: "Undefined"}}},
	}
	p := Build(d, radar.Scope{})
	byID := map[string]Entry{}
	for _, e := range append(p.Venues, p.Genres...) {
		byID[e.Kind+":"+e.ID] = e
	}
	hallEntry := byID["venue:ticketmaster:Hall"]
	if hallEntry.Level != LevelSaved || hallEntry.Events != 2 || hallEntry.Saved != 1 || hallEntry.Interested != 1 || hallEntry.Recommended != 1 || !hallEntry.Followed || !hallEntry.Profile || hallEntry.Location != "Berlin, BE" {
		t.Fatalf("hall: %+v", hallEntry)
	}
	if !hallEntry.Since.Equal(d.VenueFollows[0].FollowedAt) {
		t.Fatalf("hall dates from its earliest action: %v", hallEntry.Since)
	}
	if c := byID["venue:ticketmaster:Club"]; c.Level != LevelAttended || c.Attended != 1 || c.Interested != 0 {
		t.Fatalf("club: %+v", c)
	}
	if b := byID["venue:ticketmaster:Barn"]; b.Level != LevelDiscovered {
		t.Fatalf("barn: %+v", b)
	}
	for _, missing := range []string{"venue:ticketmaster:Lot", "genre:x", "genre:u"} {
		if _, ok := byID[missing]; ok {
			t.Fatalf("%s counted", missing)
		}
	}
	if f := byID["genre:folk"]; !f.Followed || f.Level != LevelDiscovered || f.CategoryID != "music" {
		t.Fatalf("folk: %+v", f)
	}
	if r := byID["genre:rock"]; r.Events != 2 || r.Level != LevelSaved {
		t.Fatalf("rock: %+v", r)
	}
	if p.Summary.Venues != (Tally{Total: 3, Discovered: 1, Saved: 1, Attended: 1}) || p.Summary.Genres != (Tally{Total: 3, Discovered: 1, Saved: 1, Attended: 1}) {
		t.Fatalf("summary: %+v", p.Summary)
	}
	// Newest first.
	if p.Venues[0].ID != "ticketmaster:Barn" {
		t.Fatalf("order: %+v", p.Venues)
	}
}

// The next discovery reports its passport level and lists one listing per
// name; suggestions skip the passport and the goal, four per kind; a genre
// goal without a city needs one.
func TestBuildNextAndSuggestions(t *testing.T) {
	d := Dataset{
		Actions: []Action{{EventID: "a", Venues: []models.Venue{{ID: "ticketmaster:Hall", Place: models.Place{Name: "Hall"}}}, Classifications: classes("rock", "Rock"), SavedAt: at(1)}},
		Goal:    &Goal{Target: Target{Kind: KindGenre, ID: "rock", Name: "Old label"}},
		Upcoming: []models.Event{{ID: "1", Name: "Run"}, {ID: "2", Name: "Run"}, {ID: "3", Name: "B"}, {ID: "4", Name: "C"}, {ID: "5", Name: "D"},
			{ID: "6", Name: "E"}, {ID: "7", Name: "F"}},
	}
	d.Candidates = append(d.Candidates, Candidate{Target: Target{Kind: KindVenue, ID: "ticketmaster:Hall", Name: "Hall"}, Upcoming: 9}, Candidate{Target: Target{Kind: KindGenre, ID: "rock", Name: "Rock"}, Upcoming: 9})
	for i := range 6 {
		d.Candidates = append(d.Candidates, Candidate{Target: Target{Kind: KindVenue, ID: fmt.Sprintf("ticketmaster:V%d", i), Name: fmt.Sprintf("V%d", i)}, Upcoming: 5})
	}
	d.Candidates = append(d.Candidates, Candidate{Target: Target{Kind: KindGenre, ID: "jazz", Name: "Jazz"}, Upcoming: 2})
	p := Build(d, radar.Scope{City: "Berlin", Country: "DE"})
	if p.Next == nil || p.Next.Level != LevelSaved || p.Next.Name != "Rock" || len(p.Next.Upcoming) != UpcomingLimit || p.Next.Upcoming[1].Name != "B" || p.Next.NeedsLocation {
		t.Fatalf("next: %+v", p.Next)
	}
	venues, genres := 0, 0
	for _, s := range p.Suggestions {
		if s.ID == "ticketmaster:Hall" || s.ID == "rock" {
			t.Fatalf("suggested what the passport has: %+v", s)
		}
		if s.Kind == KindVenue {
			venues++
		} else {
			genres++
		}
	}
	if venues != SuggestionLimit || genres != 1 {
		t.Fatalf("suggestions: %+v", p.Suggestions)
	}
	if p := Build(d, radar.Scope{}); !p.Next.NeedsLocation {
		t.Fatal("a genre goal without a city needs one")
	}
	d.Goal = &Goal{Target: Target{Kind: KindVenue, ID: "ticketmaster:New", Name: "New"}}
	if p := Build(d, radar.Scope{}); p.Next.Level != LevelNotYet || p.Next.NeedsLocation {
		t.Fatalf("venue goal: %+v", p.Next)
	}
}

func TestValidate(t *testing.T) {
	for _, ok := range [][2]string{{KindVenue, "ticketmaster:KovZpZA7AAEA"}, {KindGenre, "KnvZfZ7vAvF"}} {
		if err := Validate(ok[0], ok[1]); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, bad := range [][2]string{{KindVenue, "KovZpZA7AAEA"}, {KindVenue, "ticketmaster:a/b"}, {KindGenre, ""}, {KindGenre, "a b"}, {"artist", "ticketmaster:x"}} {
		if err := Validate(bad[0], bad[1]); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
