package interests

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/models"
)

type stageRepository struct {
	visibilityRepository
	stage, visibility string
	preserve          bool
}

func (r *stageRepository) SetStage(_ context.Context, _ string, detail models.EventDetail, stage, visibility string, preserve bool) (Item, bool, error) {
	r.writes++
	r.stage, r.visibility, r.preserve = stage, visibility, preserve
	return Item{Event: detail.Item, Stage: stage, Visibility: visibility}, errors.Is(r.err, ErrNotFound), nil
}

// Going fits until the event's local day is over and Went from that day on,
// in the event's own zone; an unannounced date allows Going only. A new
// choice takes the default visibility, an existing one keeps its own.
func TestSetStageFollowsTheEventsDate(t *testing.T) {
	owner, id := accounts.ID(), "ticketmaster:Stage"
	zone := "America/Los_Angeles"
	event := func(date string, tba bool) models.Event {
		return models.Event{ID: id, Start: models.EventStart{LocalDate: &date, Timezone: &zone, DateTBA: tba}}
	}
	// 07:30 UTC on Nov 28 is still Nov 27 in Los Angeles.
	now := time.Date(2026, 11, 28, 7, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, stage string
		event       models.Event
		ok          bool
	}{
		{"going before", StageGoing, event("2026-12-01", false), true},
		{"going on the day", StageGoing, event("2026-11-27", false), true},
		{"going after", StageGoing, event("2026-11-26", false), false},
		{"went before", StageWent, event("2026-11-28", false), false},
		{"went on the day", StageWent, event("2026-11-27", false), true},
		{"went after", StageWent, event("2026-11-01", false), true},
		{"went, date to be announced", StageWent, event("2026-11-01", true), false},
		{"going, date to be announced", StageGoing, event("2026-11-01", true), true},
		{"back to interested after", StageInterested, event("2026-11-01", false), true},
	} {
		repo := &stageRepository{visibilityRepository: visibilityRepository{err: ErrNotFound}}
		s := New(repo, &visibilityDetails{detail: models.EventDetail{Item: tc.event}}).WithClock(func() time.Time { return now })
		_, _, err := s.SetStage(t.Context(), owner, id, tc.stage, nil, "private")
		if (err == nil) != tc.ok {
			t.Errorf("%s: err=%v", tc.name, err)
		}
		if err == nil && (repo.stage != tc.stage || repo.visibility != "private" || !repo.preserve) {
			t.Errorf("%s: wrote %+v", tc.name, repo)
		}
		if err != nil && repo.writes != 0 {
			t.Errorf("%s: a refused stage was written", tc.name)
		}
	}
	// An existing choice is checked against its own stored event, and an
	// explicit visibility is written rather than preserved.
	public := "public"
	repo := &stageRepository{visibilityRepository: visibilityRepository{item: Item{Event: event("2026-12-01", false), Visibility: "private"}}}
	s := New(repo, nil).WithClock(func() time.Time { return now })
	if _, _, err := s.SetStage(t.Context(), owner, id, StageGoing, &public, "private"); err != nil || repo.visibility != "public" || repo.preserve {
		t.Fatalf("explicit visibility: %v %+v", err, repo)
	}
	if _, _, err := s.SetStage(t.Context(), owner, id, "attending", nil, "private"); err == nil {
		t.Fatal("an unknown stage was accepted")
	}
}
