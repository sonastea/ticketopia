package persistence

import (
	"errors"
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/interests"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/passport"
)

// A passport is built only from the person's own current actions: repeated
// saves add nothing, withdrawn recommendations and ticket add-ons count for
// nothing, another person's activity never appears, and Went is the only
// attendance. A followed artist adds the genre most of their stored listings
// are in. Suggestions come from listings around the saved city and leave out
// what the passport already has; the next discovery lists its upcoming shows
// once per name and survives until cleared.
func TestMariaDBPassport(t *testing.T) {
	f := newMaria(t)
	f.migrate(t)
	p := f.open(t)
	auth := accounts.New(p.Accounts(), accountProviderFixture{})
	owner, _ := loginAccount(t, auth, "passport-owner")
	other, _ := loginAccount(t, auth, "passport-other")
	execSQL(t, p.db, `UPDATE accounts SET city='Berlin',country='DE',timezone='Europe/Berlin' WHERE account_id=?`, owner.ID)
	music := &models.NamedID{ID: "music", Name: "Music"}
	genre := func(id, name string) []models.Classification {
		return []models.Classification{{Primary: true, Segment: music, Genre: &models.NamedID{ID: id, Name: name}}}
	}
	listing := func(id, name, venue string, classes []models.Classification, artists ...string) models.EventDetail {
		d := futureDetail(id, 48*time.Hour)
		d.Item.Name, d.Item.Classifications = name, classes
		d.Item.Venues = []models.Venue{{ID: "ticketmaster:" + venue, Place: models.Place{Name: venue + " Hall", City: "Berlin", State: "BE", CountryCode: "DE"}}}
		for _, a := range artists {
			d.Item.Artists = append(d.Item.Artists, models.Artist{ID: "ticketmaster:" + a, Name: a})
		}
		return d
	}
	ctx := t.Context()
	saved, interest, recs := p.Saved(), p.Interests(), p.Recommendations()
	rock := listing("PPRock", "Rock Night", "VenueA", genre("rock", "Rock"))
	jazz := listing("PPJazz", "Jazz Night", "VenueA", genre("jazz", "Jazz"))
	for range 3 {
		if _, _, err := saved.Save(ctx, owner.ID, rock); err != nil {
			t.Fatal(err)
		}
		if err := saved.Remove(ctx, owner.ID, rock.Item.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := saved.Save(ctx, owner.ID, rock); err != nil {
		t.Fatal(err)
	}
	if _, _, err := interest.SetStage(ctx, owner.ID, jazz, interests.StageWent, "private", true); err != nil {
		t.Fatal(err)
	}
	if _, _, err := recs.Set(ctx, owner.ID, listing("PPRec", "Recommended Show", "VenueB", genre("rock", "Rock")), "Great"); err != nil {
		t.Fatal(err)
	}
	withdrawn := listing("PPGone", "Withdrawn Show", "VenueC", genre("blues", "Blues"))
	if _, _, err := recs.Set(ctx, owner.ID, withdrawn, "Maybe"); err != nil {
		t.Fatal(err)
	}
	if _, err := recs.WithdrawAttributed(ctx, owner.ID, withdrawn.Item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := recs.withdraw(ctx, owner.ID, withdrawn.Item.ID, false); err != nil {
		t.Fatal(err)
	}
	addOn := listing("PPAddOn", "Parking", "VenueD", []models.Classification{{Primary: true, Type: &models.NamedID{ID: models.UpsellType}}})
	if _, _, err := saved.Save(ctx, owner.ID, addOn); err != nil {
		t.Fatal(err)
	}
	venue := followDetail("venue", "VenueE")
	if _, _, err := p.Follows().Follow(ctx, owner.ID, venue); err != nil {
		t.Fatal(err)
	}
	// The followed artist plays folk twice and rock once in stored listings,
	// none of them the owner's own events.
	for i, g := range [][]models.Classification{genre("folk", "Folk"), genre("folk", "Folk"), genre("rock", "Rock")} {
		d := listing("PPArtist"+string(rune('1'+i)), "Folk Tour", "VenueG", g, "Singer")
		if _, _, err := saved.Save(ctx, other.ID, d); err != nil {
			t.Fatal(err)
		}
	}
	// Add-ons tied to the artist outnumber the real listings but never count.
	for i := range 4 {
		d := listing("PPArtistAddOn"+string(rune('1'+i)), "VIP upgrade", "VenueG", []models.Classification{{Primary: true, Segment: music, Genre: &models.NamedID{ID: "polka", Name: "Polka"}, Type: &models.NamedID{ID: models.UpsellType}}}, "Singer")
		if _, _, err := saved.Save(ctx, other.ID, d); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := p.Follows().Follow(ctx, owner.ID, followDetail("artist", "Singer")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := saved.Save(ctx, other.ID, listing("PPOther", "Other's Show", "VenueF", genre("metal", "Metal"))); err != nil {
		t.Fatal(err)
	}

	svc := passport.New(p.Passport(), time.Hour)
	got, err := svc.Read(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	venues := map[string]passport.Entry{}
	for _, e := range got.Venues {
		venues[e.ID] = e
	}
	genres := map[string]passport.Entry{}
	for _, e := range got.Genres {
		genres[e.ID] = e
	}
	if len(venues) != 3 || len(genres) != 3 {
		t.Fatalf("entries: venues %+v genres %+v", got.Venues, got.Genres)
	}
	if a := venues["ticketmaster:VenueA"]; a.Level != passport.LevelAttended || a.Events != 2 || a.Saved != 1 || a.Attended != 1 || a.Name != "VenueA Hall" || a.Location != "Berlin, BE" {
		t.Fatalf("venue A: %+v", a)
	}
	if b := venues["ticketmaster:VenueB"]; b.Level != passport.LevelDiscovered || b.Recommended != 1 {
		t.Fatalf("venue B: %+v", b)
	}
	if e := venues["ticketmaster:VenueE"]; !e.Followed || e.Events != 0 || e.Level != passport.LevelDiscovered || e.Profile {
		t.Fatalf("followed venue without a listing has no profile: %+v", e)
	}
	if r := genres["rock"]; r.Level != passport.LevelSaved || r.Events != 2 || r.CategoryID != "music" || r.Followed {
		t.Fatalf("rock: %+v", r)
	}
	if j := genres["jazz"]; j.Level != passport.LevelAttended {
		t.Fatalf("jazz: %+v", j)
	}
	if folk := genres["folk"]; !folk.Followed || folk.Events != 0 {
		t.Fatalf("artist genre: %+v", folk)
	}
	if got.Summary.Venues != (passport.Tally{Total: 3, Discovered: 2, Attended: 1}) || got.Summary.Genres != (passport.Tally{Total: 3, Discovered: 1, Saved: 1, Attended: 1}) {
		t.Fatalf("summary: %+v", got.Summary)
	}
	if got.Next != nil {
		t.Fatalf("no goal yet: %+v", got.Next)
	}
	// Suggestions around Berlin leave out the passport's venues and genres.
	suggested := map[string]passport.Suggestion{}
	for _, s := range got.Suggestions {
		suggested[s.Kind+":"+s.ID] = s
	}
	if s, ok := suggested["venue:ticketmaster:VenueG"]; !ok || s.Upcoming != 3 || s.Name != "VenueG Hall" {
		t.Fatalf("suggestions: %+v", got.Suggestions)
	}
	if _, ok := suggested["genre:metal"]; !ok {
		t.Fatalf("metal suggested: %+v", got.Suggestions)
	}
	for _, key := range []string{"venue:ticketmaster:VenueA", "genre:rock", "genre:folk", "venue:ticketmaster:VenueD"} {
		if _, ok := suggested[key]; ok {
			t.Fatalf("%s is already in the passport or an add-on: %+v", key, got.Suggestions)
		}
	}

	// A next discovery resolves from stored listings and lists the run once.
	// The venue isn't in the passport yet but has a stored record, so its
	// profile is linked; suggestions wait until no goal is chosen.
	execSQL(t, p.db, `INSERT IGNORE INTO venues (venue_id,snapshot,first_seen,last_seen) VALUES ('ticketmaster:VenueG','{"id":"ticketmaster:VenueG","name":"VenueG Hall"}',UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`)
	next, err := svc.SetNext(ctx, owner.ID, passport.KindVenue, "ticketmaster:VenueG")
	if err != nil {
		t.Fatal(err)
	}
	if n := next.Next; n == nil || n.Name != "VenueG Hall" || n.Level != passport.LevelNotYet || !n.Profile || len(n.Upcoming) != 1 || n.Upcoming[0].Name != "Folk Tour" || n.Upcoming[0].Meta == nil {
		t.Fatalf("venue goal: %+v", next.Next)
	}
	if len(next.Suggestions) != 0 {
		t.Fatalf("suggestions beside a goal: %+v", next.Suggestions)
	}
	next, err = svc.SetNext(ctx, owner.ID, passport.KindGenre, "jazz")
	if err != nil || next.Next == nil || next.Next.Name != "Jazz" || next.Next.CategoryID != "music" || next.Next.Level != passport.LevelAttended || len(next.Next.Upcoming) != 1 {
		t.Fatalf("genre goal replaces the venue: %+v %v", next.Next, err)
	}
	for _, bad := range []struct{ kind, id string }{{passport.KindGenre, "nope"}, {passport.KindVenue, "ticketmaster:Nowhere"}, {passport.KindVenue, "ticketmaster:VenueE"}} {
		if _, err := svc.SetNext(ctx, owner.ID, bad.kind, bad.id); !errors.Is(err, passport.ErrTargetNotFound) {
			t.Fatalf("%v: %v", bad, err)
		}
	}
	// Other people never see it; the goal survives until cleared.
	if theirs, err := svc.Read(ctx, other.ID); err != nil || theirs.Next != nil || len(theirs.Venues) != 2 {
		t.Fatalf("other passport: %+v %v", theirs, err)
	}
	if err := svc.ClearNext(ctx, owner.ID); err != nil {
		t.Fatal(err)
	}
	if err := svc.ClearNext(ctx, owner.ID); err != nil {
		t.Fatal(err)
	}
	if after, err := svc.Read(ctx, owner.ID); err != nil || after.Next != nil {
		t.Fatalf("cleared: %+v %v", after.Next, err)
	}
	// Removing the last action at a venue removes its entry.
	if err := interest.Remove(ctx, owner.ID, jazz.Item.ID); err != nil {
		t.Fatal(err)
	}
	after, err := svc.Read(ctx, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range after.Genres {
		if e.ID == "jazz" {
			t.Fatalf("jazz stays after its only action was removed: %+v", e)
		}
	}
}
