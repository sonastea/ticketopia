package persistence

import (
	"errors"
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/interests"
	"github.com/sonastea/ticketopia/internal/models"
)

// Going and Went are stages of the one Interested choice: they keep its
// visibility and interested_at, count anonymously, name only public choices,
// and leave with the choice. Visibility changes keep the stage.
func TestMariaDBAttendanceStages(t *testing.T) {
	f := newMaria(t)
	f.migrate(t)
	p := f.open(t)
	auth := accounts.New(p.Accounts(), accountProviderFixture{})
	quiet, _ := loginAccount(t, auth, "attendance-quiet")
	loud, _ := loginAccount(t, auth, "attendance-loud")
	viewer, _ := loginAccount(t, auth, "attendance-viewer")
	upcoming := futureDetail("AttendSoon", 48*time.Hour)
	past := futureDetail("AttendPast", -72*time.Hour)
	repo := p.Interests()
	svc := interests.New(repo, nil)

	// A new Going choice takes the default visibility; an existing one keeps
	// its own and its original time.
	first, created, err := repo.SetStage(t.Context(), quiet.ID, upcoming, interests.StageGoing, "private", true)
	if err != nil || !created || first.Stage != interests.StageGoing || first.Visibility != "private" {
		t.Fatalf("new going: %+v %v %v", first, created, err)
	}
	if _, _, err := repo.Set(t.Context(), loud.ID, upcoming, "public"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Millisecond)
	moved, created, err := repo.SetStage(t.Context(), loud.ID, upcoming, interests.StageGoing, "private", true)
	if err != nil || created || moved.Visibility != "public" || moved.Stage != interests.StageGoing {
		t.Fatalf("existing to going: %+v %v %v", moved, created, err)
	}
	// Changing visibility keeps the stage.
	if item, _, err := repo.Set(t.Context(), quiet.ID, upcoming, "private"); err != nil || item.Stage != interests.StageGoing || !item.InterestedAt.Equal(first.InterestedAt) {
		t.Fatalf("visibility change lost the stage or time: %+v %v", item, err)
	}
	if _, _, err := repo.Set(t.Context(), viewer.ID, upcoming, "private"); err != nil {
		t.Fatal(err)
	}
	other := upcoming.Item
	other.ID = "ticketmaster:OtherShow"
	for _, tc := range []struct {
		owner string
		want  int
	}{
		{quiet.ID, 1},  // Own private Going choice.
		{loud.ID, 1},   // Own public Going choice.
		{viewer.ID, 0}, // Interested only, despite the other viewers' plans.
	} {
		matches, err := svc.SameNight(t.Context(), tc.owner, other)
		if err != nil || len(matches) != tc.want || (len(matches) > 0 && matches[0].Event.ID != upcoming.Item.ID) {
			t.Fatalf("same-night matches: %+v, %v", matches, err)
		}
	}
	for _, event := range []models.Event{upcoming.Item, past.Item} {
		matches, err := svc.SameNight(t.Context(), quiet.ID, event)
		if err != nil || len(matches) != 0 {
			t.Fatalf("unexpected same-night match: %+v, %v", matches, err)
		}
	}
	var stageAt *time.Time
	if err := p.db.QueryRowContext(t.Context(), `SELECT stage_at FROM event_interests WHERE account_id=? AND event_id=?`, loud.ID, upcoming.Item.ID).Scan(&stageAt); err != nil || stageAt == nil {
		t.Fatalf("stage_at not recorded: %v %v", stageAt, err)
	}

	states, err := svc.States(t.Context(), viewer.ID, []string{upcoming.Item.ID, past.Item.ID})
	if err != nil {
		t.Fatal(err)
	}
	if s := states[upcoming.Item.ID]; s.Count != 3 || s.Going != 2 || s.Went != 0 || s.Stage != interests.StageInterested || !s.Interested {
		t.Fatalf("states: %+v", s)
	}
	if own, _ := svc.States(t.Context(), quiet.ID, []string{upcoming.Item.ID}); own[upcoming.Item.ID].Stage != interests.StageGoing {
		t.Fatalf("own stage: %+v", own)
	}
	// Only the public choice is named, with its stage.
	people, err := svc.Participants(t.Context(), upcoming.Item.ID, nil)
	if err != nil || len(people.Items) != 1 || people.Items[0].Profile.ID != loud.ID || people.Items[0].Stage != interests.StageGoing {
		t.Fatalf("participants: %+v %v", people, err)
	}

	// Went on a past event; removing the choice removes the stage with it.
	if _, _, err := repo.SetStage(t.Context(), loud.ID, past, interests.StageWent, "public", true); err != nil {
		t.Fatal(err)
	}
	if s, _ := svc.States(t.Context(), "", []string{past.Item.ID}); s[past.Item.ID].Went != 1 {
		t.Fatalf("went count: %+v", s)
	}
	list, err := svc.List(t.Context(), loud.ID, true, nil)
	if err != nil || len(list.Items) != 2 {
		t.Fatalf("public list: %+v %v", list, err)
	}
	for _, item := range list.Items {
		if want := map[string]string{upcoming.Item.ID: interests.StageGoing, past.Item.ID: interests.StageWent}[item.Event.ID]; item.Stage != want {
			t.Fatalf("listed stage of %s: %s", item.Event.ID, item.Stage)
		}
	}
	if err := svc.Remove(t.Context(), loud.ID, past.Item.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get(t.Context(), loud.ID, past.Item.ID); !errors.Is(err, interests.ErrNotFound) {
		t.Fatalf("removed choice still there: %v", err)
	}
	// Interested again re-creates a plain choice, not the old stage.
	if item, _, err := repo.Set(t.Context(), loud.ID, past, "private"); err != nil || item.Stage != interests.StageInterested {
		t.Fatalf("re-added choice: %+v %v", item, err)
	}
}
