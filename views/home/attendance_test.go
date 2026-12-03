package home

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/interests"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/views/layouts"
)

func TestAttendanceControlStates(t *testing.T) {
	now := time.Date(2026, 11, 28, 20, 0, 0, 0, time.UTC)
	ctx := layouts.WithNow(context.Background(), now)
	utc := "UTC"
	event := func(date string) models.Event {
		return models.Event{ID: "ticketmaster:A", Name: "Show", Start: models.EventStart{LocalDate: &date, Timezone: &utc}}
	}
	view := func(stage string) InterestView {
		v := InterestView{Enabled: true, SignedIn: true, CSRF: "c", DefaultVisibility: "private", States: map[string]interests.State{}}
		if stage != "" {
			v.States["ticketmaster:A"] = interests.State{Interested: true, Stage: stage, Visibility: "private"}
		}
		return v
	}
	render := func(e models.Event, v InterestView) string {
		var b strings.Builder
		if err := AttendanceControl(e, v, "/events/ticketmaster:A", "/events/ticketmaster:A?section=discussion").Render(ctx, &b); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	for _, tc := range []struct {
		name, date, stage string
		want, not         []string
	}{
		{"before, not going", "2026-12-01", "", []string{"I&#39;m going", `value="going"`}, []string{"Did you go?", "I went"}},
		{"before, going", "2026-12-01", interests.StageGoing, []string{"re going", "Not going", `value="interested"`}, []string{"Did you go?"}},
		{"after, going", "2026-11-20", interests.StageGoing, []string{"Did you go?", "Yes, I went", `value="went"`, `value="remove"`, `role="group"`}, []string{"I&#39;m going"}},
		{"after, went", "2026-11-20", interests.StageWent, []string{"You went", "Share a tip for the next visitor", "section=discussion", "data-panel-link", "Undo", "you stay Interested", `value="interested"`}, []string{"Did you go?", `value="remove"`}},
		{"after, interested", "2026-11-20", interests.StageInterested, []string{"I went"}, []string{"Did you go?", "I&#39;m going"}},
	} {
		body := render(event(tc.date), view(tc.stage))
		for _, w := range tc.want {
			if !strings.Contains(body, w) {
				t.Errorf("%s: lacks %q", tc.name, w)
			}
		}
		for _, n := range tc.not {
			if strings.Contains(body, n) {
				t.Errorf("%s: has %q", tc.name, n)
			}
		}
	}
	// Signed out, or with interest unavailable, there is no control.
	signedOut := view("")
	signedOut.SignedIn = false
	if body := render(event("2026-12-01"), signedOut); strings.Contains(body, "<form") {
		t.Error("a signed-out viewer got an attendance form")
	}
	// The Interested button names the stage; public participants show it.
	v := view(interests.StageGoing)
	if got := interestButtonText(v, "ticketmaster:A", "/events/ticketmaster:A"); got != "Going · Private" {
		t.Errorf("button text: %q", got)
	}
	if got := attendanceCounts(interests.State{Going: 2, Went: 1}); got != " · 2 going · 1 went" {
		t.Errorf("counts: %q", got)
	}
}

// The Your plans shortcut names only the signed-in viewer's own confirmed
// choice, after its "Your plans" name, and renders an empty hidden slot
// otherwise so interests.js can fill it after a confirmed change.
func TestPlansShortcutNamesTheViewersChoice(t *testing.T) {
	date := "2026-12-20"
	event := models.Event{ID: "ticketmaster:A", Name: "Show", Start: models.EventStart{LocalDate: &date}}
	state := func(stage string) map[string]interests.State {
		if stage == "" {
			return map[string]interests.State{}
		}
		return map[string]interests.State{event.ID: {Interested: true, Stage: stage, Visibility: "private"}}
	}
	for _, tc := range []struct {
		name string
		view InterestView
		want string // visible status; "" means a hidden, empty slot
		slot bool   // whether the slot renders at all
	}{
		{"guest", InterestView{Enabled: true}, "", true},
		{"no choice", InterestView{Enabled: true, SignedIn: true, States: state("")}, "", true},
		{"interested", InterestView{Enabled: true, SignedIn: true, States: state(interests.StageInterested)}, "Interested", true},
		{"going", InterestView{Enabled: true, SignedIn: true, States: state(interests.StageGoing)}, "Going", true},
		{"went", InterestView{Enabled: true, SignedIn: true, States: state(interests.StageWent)}, "Went", true},
		{"state unavailable", InterestView{Enabled: true, SignedIn: true, Error: "Unavailable", States: state(interests.StageGoing)}, "", true},
		{"interest disabled", InterestView{}, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := EventPage{Detail: models.EventDetail{Item: event}, Section: "overview", Saves: SaveView{Enabled: true}, Interests: tc.view}
			var b strings.Builder
			if err := EventPrimaryActions(page, false).Render(context.Background(), &b); err != nil {
				t.Fatal(err)
			}
			markup := b.String()
			start := strings.Index(markup, `<span class="plans-jump-status"`)
			if !tc.slot {
				if start >= 0 {
					t.Fatal("status slot rendered without event interest")
				}
				return
			}
			if start < 0 || strings.Index(markup, "Your plans</span>") > start {
				t.Fatalf("status slot missing or before the shortcut's name: %s", markup)
			}
			// The slot ends at the first </span> after its spoken separator.
			separator := strings.Index(markup[start:], `, </span>`)
			if separator < 0 {
				t.Fatalf("slot lacks its spoken separator: %s", markup[start:])
			}
			end := start + separator + len(`, </span>`)
			slot := markup[start : end+strings.Index(markup[end:], "</span>")+len("</span>")]
			if !strings.Contains(slot, `data-plans-status="ticketmaster:A"`) || !strings.Contains(slot, `<span class="sr-only">, </span>`) {
				t.Fatalf("slot lacks its event id or spoken separator: %s", slot)
			}
			if hidden := strings.Contains(slot, " hidden"); hidden != (tc.want == "") {
				t.Fatalf("hidden=%v for %q: %s", hidden, tc.want, slot)
			}
			if !strings.HasSuffix(slot, `, </span>`+tc.want+`</span>`) {
				t.Fatalf("want status %q: %s", tc.want, slot)
			}
		})
	}
}
