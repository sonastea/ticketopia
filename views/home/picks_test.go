package home

import (
	"strings"
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/discussionfollows"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/moderation"
	"github.com/sonastea/ticketopia/internal/picks"
)

func pickEvent(days int) models.Event {
	date := time.Now().AddDate(0, 0, days).Format(time.DateOnly)
	zone := "UTC"
	return models.Event{ID: "ticketmaster:E", Name: "Lake Show", Start: models.EventStart{LocalDate: &date, Timezone: &zone}}
}

// A pick's pages say who it's between and why, offer only the fixed
// reactions (Went once the show's day starts), and explain closed links and
// withheld reasons without showing them.
func TestPickPageStates(t *testing.T) {
	open := picks.Pick{ID: "p1", Event: pickEvent(3), Reason: "You loved their album", From: "Mai", Role: picks.RoleViewer, Status: picks.StatusOpen, Link: true, CanReact: true, CanReport: true}
	body := renderNeighbor(t, PickLink(PickPage{Pick: open, CSRF: "c", Token: strings.Repeat("a", 43)}))
	for _, want := range []string{"A pick from Mai", "You loved their album", "— Mai", "Saved it", "Not for me", "also saves the show", "Reacting makes this pick yours", "Report this pick privately", `value="react"`, "There's no message to write"} {
		if !strings.Contains(body, want) {
			t.Errorf("open link lacks %q", want)
		}
	}
	if strings.Contains(body, `value="went"`) || strings.Contains(body, "<textarea name=\"message") {
		t.Error("Went offered before the show, or free text offered")
	}
	past := open
	past.Event, past.Role, past.Reaction, past.Status, past.CanPickBack = pickEvent(-2), picks.RoleRecipient, picks.ReactionSaved, picks.StatusReacted, true
	body = renderNeighbor(t, PickLink(PickPage{Pick: past, CSRF: "c", Token: strings.Repeat("a", 43)}))
	for _, want := range []string{`value="went"`, `aria-pressed="true"`, "You reacted: Saved it", "Send a pick back", "Change your reaction"} {
		if !strings.Contains(body, want) {
			t.Errorf("reacted link lacks %q", want)
		}
	}
	for page, want := range map[*PickPage]string{{Closed: true}: "This pick link is closed", {Missing: true}: "This pick isn&#39;t available"} {
		if body := renderNeighbor(t, PickLink(*page)); !strings.Contains(body, want) {
			t.Errorf("link state lacks %q", want)
		}
	}

	withheld := past
	withheld.Reason, withheld.Withheld, withheld.Status, withheld.CanReact, withheld.CanPickBack, withheld.CanReport = "", picks.StatusWithdrawn, picks.StatusWithdrawn, false, false, false
	body = renderNeighbor(t, PickThread(PickThreadPage{Thread: picks.Thread{Pick: withheld, Picks: []picks.Pick{withheld}}, CSRF: "c"}))
	if !strings.Contains(body, "The sender withdrew this pick") || strings.Contains(body, "You loved their album") || strings.Contains(body, "How does it land") {
		t.Error("a withdrawn pick shows its reason or reactions")
	}
	sender := picks.Pick{ID: "p2", Event: pickEvent(3), Reason: "Try it", From: "Me", To: "Alex", Role: picks.RoleSender, Status: picks.StatusReacted, Reaction: picks.ReactionNotForMe, CanWithdraw: true}
	body = renderNeighbor(t, PickThread(PickThreadPage{Thread: picks.Thread{Pick: sender, Picks: []picks.Pick{sender}}, CSRF: "c"}))
	for _, want := range []string{"Your pick for Alex", "Alex reacted: Not for me", "Withdraw this pick", "no longer shown to Alex"} {
		if !strings.Contains(body, want) {
			t.Errorf("sender thread lacks %q", want)
		}
	}
	back := past
	back.CanPickBack = true
	body = renderNeighbor(t, PickThread(PickThreadPage{Thread: picks.Thread{Pick: back, Picks: []picks.Pick{back}}, Saved: []models.Event{{ID: "ticketmaster:S", Name: "Saved Gig"}}}))
	if !strings.Contains(body, "Send a pick back to Mai") || !strings.Contains(body, "/me/picks/new?event_id=ticketmaster%3AS&amp;reply_to=p1") {
		t.Error("pick back ideas missing")
	}

	created := renderNeighbor(t, PickCreated(PickCreatedPage{Created: picks.Created{Pick: sender, LinkURL: "https://events.example/p/abc"}}))
	if !strings.Contains(created, `value="https://events.example/p/abc"`) || !strings.Contains(created, "shown only once") {
		t.Error("created page lacks the link")
	}
	newPick := renderNeighbor(t, NewPick(NewPickPage{Event: pickEvent(3), CSRF: "c", Waiting: []picks.Pick{{ID: "w1", From: "Alex", Event: models.Event{Name: "Their Show"}}}}))
	for _, want := range []string{`maxlength="280"`, "A new pick link", "A pick back to Alex", `value="w1"`} {
		if !strings.Contains(newPick, want) {
			t.Errorf("new pick lacks %q", want)
		}
	}
}

func TestPickUpdates(t *testing.T) {
	if got := pickUpdate(discussionfollows.Notification{Kind: discussionfollows.KindPickReaction, From: "Alex", Reaction: picks.ReactionWent}); got != "Alex reacted to your pick: Went" {
		t.Error(got)
	}
	if got := pickUpdate(discussionfollows.Notification{Kind: discussionfollows.KindPickBack}); got != "Someone sent you a pick back" {
		t.Error(got)
	}
}

// Moderators review a pick like a post: its reason, reports and decisions,
// with pick-specific choices and links to the pick case.
func TestPickModerationViews(t *testing.T) {
	k := &moderation.PickSubject{ID: "k1", EventName: "Lake Show", Reason: "Something unkind", SenderID: "sender", CreatedAt: time.Now()}
	queue := renderNeighbor(t, ModerationQueue(ModerationQueuePage{List: moderation.List[moderation.QueueItem]{Items: []moderation.QueueItem{{Kind: moderation.SubjectPick, Pick: k, PendingReports: 1}}}}))
	for _, want := range []string{"Pick on Lake Show", `href="/moderation/picks/k1"`, "Something unkind", "Shown to its recipient"} {
		if !strings.Contains(queue, want) {
			t.Errorf("queue lacks %q", want)
		}
	}
	page := renderNeighbor(t, ModerationCase(ModerationCasePage{Case: moderation.Case{Kind: moderation.SubjectPick, Pick: k, AuthorID: "sender", CurrentBody: k.Reason}, ViewerID: "mod", CSRF: "c"}))
	for _, want := range []string{`action="/moderation/picks/k1"`, "Hide it", "withheld from the recipient", "Sender account: sender", "sender review request"} {
		if !strings.Contains(page, want) {
			t.Errorf("pick case lacks %q", want)
		}
	}
	if strings.Contains(page, "Restore it") {
		t.Error("restore offered on a visible pick")
	}
	own := renderNeighbor(t, OwnModeration(OwnModerationPage{OutcomesView: true, Outcomes: moderation.List[moderation.Outcome]{Items: []moderation.Outcome{{ID: "d1", Kind: moderation.SubjectPick, PickID: "k1", EventName: "Lake Show", Action: "hide", Reason: "Unkind", CanAppeal: true}}}}))
	for _, want := range []string{"Pick hidden", "Your pick", `href="/me/picks/k1"`, "Request another review"} {
		if !strings.Contains(own, want) {
			t.Errorf("outcomes lack %q", want)
		}
	}
}
