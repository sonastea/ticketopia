package persistence

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/discussionfollows"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/moderation"
	"github.com/sonastea/ticketopia/internal/picks"
	"github.com/sonastea/ticketopia/internal/saved"
)

type pickDetails map[string]models.EventDetail

func (d pickDetails) Detail(_ context.Context, id string) (models.EventDetail, error) {
	if e, ok := d[id]; ok {
		return e, nil
	}
	return models.EventDetail{}, saved.ErrNotFound
}

// A pick link is claimed by the first other account to react, and then only
// the two people see it; the sender hears about reactions and picks back in
// Notifications. Limits count picks per sender. Withdrawing closes the link
// and withholds the reason; a moderator can hide a reported reason, which
// the sender may ask to have reviewed again.
func TestMariaDBPickSwaps(t *testing.T) {
	f := newMaria(t)
	f.migrate(t)
	p := f.open(t)
	auth := accounts.New(p.Accounts(), accountProviderFixture{})
	maya, _ := loginAccount(t, auth, "pick-maya")
	alex, _ := loginAccount(t, auth, "pick-alex")
	sam, _ := loginAccount(t, auth, "pick-sam")
	mod, _ := loginAccount(t, auth, "pick-mod")
	first := "Mai"
	if _, err := auth.UpdateProfile(t.Context(), maya.ID, accounts.ProfilePatch{ActivityFirstName: &first}); err != nil {
		t.Fatal(err)
	}
	operator, err := Open(t.Context(), f.migration)
	if err != nil {
		t.Fatal(err)
	}
	defer operator.Close()
	if _, err := operator.SetModerator(t.Context(), mod.ID, "pick test", true); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	soon, past := futureDetail("PickSoon", 72*time.Hour), futureDetail("PickPast", -72*time.Hour)
	details := pickDetails{soon.Item.ID: soon, past.Item.ID: past}
	now := time.Now().UTC().Truncate(time.Microsecond)
	clock := now
	svc := picks.New(p.Picks(), details, func() string { return "https://events.example" }).WithClock(func() time.Time { return clock })

	created, err := svc.Create(ctx, maya.ID, soon.Item.ID, "  You loved   their last album,\nand it's nearby. ", "")
	if err != nil {
		t.Fatal(err)
	}
	link := created.LinkURL
	if created.Pick.Reason != "You loved their last album, and it's nearby." || created.Pick.From != "Mai" || created.Pick.Role != picks.RoleSender || link == "" {
		t.Fatalf("created: %+v %q", created, link)
	}
	if u, _ := url.Parse(link); u.Host != "events.example" || len(u.Path) != len("/p/")+43 {
		t.Fatalf("link: %s", link)
	}
	// Anyone signed in can open the unclaimed link.
	if seen, err := svc.Open(ctx, sam.ID, link); err != nil || seen.Role != picks.RoleViewer || !seen.CanReact || seen.Reason == "" {
		t.Fatalf("viewer open: %+v %v", seen, err)
	}
	// Without the link, nobody else can claim it by ID.
	if _, err := svc.React(ctx, alex.ID, created.Pick.ID, "", picks.ReactionNotForMe); !errors.Is(err, picks.ErrNotFound) {
		t.Fatalf("claim without link: %v", err)
	}
	if _, err := svc.React(ctx, maya.ID, created.Pick.ID, link, picks.ReactionSaved); err == nil {
		t.Fatal("the sender reacted to their own pick")
	}
	if _, err := svc.React(ctx, alex.ID, created.Pick.ID, link, picks.ReactionWent); err == nil {
		t.Fatal("went before the show")
	}
	if _, err := svc.React(ctx, sam.ID, created.Pick.ID, strings.Repeat("a", 43), picks.ReactionSaved); !errors.Is(err, picks.ErrNotFound) {
		t.Fatalf("saved with incorrect link: %v", err)
	}
	if _, err := p.Saved().Get(ctx, sam.ID, soon.Item.ID); !errors.Is(err, saved.ErrNotFound) {
		t.Fatalf("rejected reaction changed saved events: %v", err)
	}
	reacted, err := svc.React(ctx, alex.ID, created.Pick.ID, link, picks.ReactionSaved)
	if err != nil || reacted.Role != picks.RoleRecipient || reacted.Reaction != picks.ReactionSaved || !reacted.CanPickBack {
		t.Fatalf("react: %+v %v", reacted, err)
	}
	if _, err := p.Saved().Get(ctx, alex.ID, soon.Item.ID); err != nil {
		t.Fatalf("Saved it didn't save: %v", err)
	}
	// Claimed: the link no longer opens for anyone else.
	if _, err := svc.Open(ctx, sam.ID, link); !errors.Is(err, picks.ErrNotFound) {
		t.Fatalf("claimed link opened for another account: %v", err)
	}
	if _, err := svc.React(ctx, sam.ID, created.Pick.ID, link, picks.ReactionSaved); !errors.Is(err, picks.ErrNotFound) {
		t.Fatalf("second claim: %v", err)
	}
	if seen, err := svc.Open(ctx, maya.ID, link); err != nil || seen.To == "" || seen.Status != picks.StatusReacted {
		t.Fatalf("sender sees the recipient: %+v %v", seen, err)
	}

	// The sender hears about it; changing the reaction makes it unread again.
	follows := discussionfollows.New(p.DiscussionFollows())
	inbox := func(who string) []discussionfollows.Notification {
		t.Helper()
		page, err := follows.Notifications(ctx, who, url.Values{})
		if err != nil {
			t.Fatal(err)
		}
		return page.Items
	}
	items := inbox(maya.ID)
	if len(items) != 1 || items[0].Kind != discussionfollows.KindPickReaction || items[0].Reaction != picks.ReactionSaved || items[0].URL != "/me/picks/"+created.Pick.ID || items[0].From == "" {
		t.Fatalf("maya's inbox: %+v", items)
	}
	if err := follows.Read(ctx, maya.ID, items[0].ID); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(time.Second)
	retry, err := svc.React(ctx, alex.ID, created.Pick.ID, "", picks.ReactionSaved)
	if err != nil || retry.ReactedAt == nil || !retry.ReactedAt.Equal(*reacted.ReactedAt) {
		t.Fatalf("identical reaction changed its timestamp: %v", err)
	}
	if items := inbox(maya.ID); len(items) != 1 || !items[0].Read {
		t.Fatal("identical reaction made the notification unread")
	}
	clock = now
	if _, err := svc.React(ctx, alex.ID, created.Pick.ID, "", picks.ReactionNotForMe); err != nil {
		t.Fatal(err)
	}
	if items := inbox(maya.ID); len(items) != 1 || items[0].Read || items[0].Reaction != picks.ReactionNotForMe {
		t.Fatalf("changed reaction: %+v", items)
	}

	// Alex sends one pick back; it reaches Maya in the same thread.
	back, err := svc.Create(ctx, alex.ID, past.Item.ID, "Your turn: this one was great.", created.Pick.ID)
	if err != nil || back.LinkURL != "" || back.Pick.ThreadID != created.Pick.ID {
		t.Fatalf("pick back: %+v %v", back, err)
	}
	if _, err := svc.Create(ctx, alex.ID, past.Item.ID, "Again", created.Pick.ID); !errors.Is(err, picks.ErrPickedBack) {
		t.Fatalf("second pick back: %v", err)
	}
	if _, err := svc.Create(ctx, sam.ID, past.Item.ID, "Me too", created.Pick.ID); !errors.Is(err, picks.ErrNotFound) {
		t.Fatalf("pick back by a stranger: %v", err)
	}
	kinds := map[string]discussionfollows.Notification{}
	for _, n := range inbox(maya.ID) {
		kinds[n.Kind] = n
	}
	if n, ok := kinds[discussionfollows.KindPickBack]; len(kinds) != 2 || !ok || n.PickID != back.Pick.ID || n.From == "" {
		t.Fatalf("pick back update: %+v", kinds)
	}
	thread, err := svc.Get(ctx, maya.ID, back.Pick.ID)
	if err != nil || len(thread.Picks) != 2 || thread.Pick.Role != picks.RoleRecipient || !thread.Pick.CanReact {
		t.Fatalf("thread: %+v %v", thread, err)
	}
	if _, err := svc.React(ctx, maya.ID, back.Pick.ID, "", picks.ReactionWent); err != nil {
		t.Fatalf("went to a past show: %v", err)
	}
	if _, err := svc.Get(ctx, sam.ID, created.Pick.ID); !errors.Is(err, picks.ErrNotFound) {
		t.Fatalf("stranger read the thread: %v", err)
	}
	sent, err := svc.List(ctx, maya.ID, url.Values{"box": {"sent"}})
	if err != nil || len(sent.Items) != 1 {
		t.Fatalf("sent: %+v %v", sent, err)
	}
	received, err := svc.List(ctx, maya.ID, url.Values{})
	if err != nil || len(received.Items) != 1 || received.Items[0].ID != back.Pick.ID {
		t.Fatalf("received: %+v %v", received, err)
	}

	// Limits: 5 open at a time, 10 a day. Sam has none open yet.
	for i := range picks.OpenLimit {
		if _, err := svc.Create(ctx, sam.ID, soon.Item.ID, "Try this", ""); err != nil {
			t.Fatalf("open pick %d: %v", i, err)
		}
	}
	if _, err := svc.Create(ctx, sam.ID, soon.Item.ID, "One more", ""); !errors.Is(err, picks.ErrOpenLimit) {
		t.Fatalf("open limit: %v", err)
	}
	opened, err := svc.List(ctx, sam.ID, url.Values{"box": {"sent"}, "limit": {"2"}})
	if err != nil || len(opened.Items) != 2 || opened.NextCursor == nil {
		t.Fatalf("paging: %+v %v", opened, err)
	}
	all, _ := svc.List(ctx, sam.ID, url.Values{"box": {"sent"}})
	for _, pk := range all.Items {
		if err := svc.Withdraw(ctx, sam.ID, pk.ID); err != nil {
			t.Fatal(err)
		}
	}
	for i := range picks.DailyLimit - picks.OpenLimit {
		c, err := svc.Create(ctx, sam.ID, soon.Item.ID, "Try this", "")
		if err != nil {
			t.Fatalf("daily pick %d: %v", i, err)
		}
		_ = svc.Withdraw(ctx, sam.ID, c.Pick.ID)
	}
	if _, err := svc.Create(ctx, sam.ID, soon.Item.ID, "Eleventh", ""); !errors.Is(err, picks.ErrDailyLimit) {
		t.Fatalf("daily limit: %v", err)
	}
	clock = now.Add(25 * time.Hour)
	if _, err := svc.Create(ctx, sam.ID, soon.Item.ID, "Next day", ""); err != nil {
		t.Fatalf("a day later: %v", err)
	}

	// Withdrawn and expired links close; the recipient keeps a withheld record.
	clock = now
	other, err := svc.Create(ctx, maya.ID, soon.Item.ID, "Another one for you", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.Withdraw(ctx, alex.ID, other.Pick.ID); !errors.Is(err, picks.ErrNotFound) {
		t.Fatalf("withdraw by someone else: %v", err)
	}
	clock = now.Add(picks.Lifetime + time.Minute)
	if _, err := svc.Open(ctx, sam.ID, other.LinkURL); !errors.Is(err, picks.ErrClosed) {
		t.Fatalf("expired link: %v", err)
	}
	if _, err := svc.Open(ctx, maya.ID, other.LinkURL); !errors.Is(err, picks.ErrClosed) {
		t.Fatalf("sender opened expired link: %v", err)
	}
	clock = now
	if err := svc.Withdraw(ctx, maya.ID, created.Pick.ID); err != nil {
		t.Fatal(err)
	}
	for _, who := range []string{maya.ID, alex.ID} {
		if _, err := svc.Open(ctx, who, link); !errors.Is(err, picks.ErrClosed) {
			t.Fatalf("participant opened withdrawn link: %v", err)
		}
	}
	if seen, err := svc.Get(ctx, alex.ID, created.Pick.ID); err != nil || seen.Pick.Reason != "" || seen.Pick.Withheld != picks.StatusWithdrawn || seen.Pick.CanReact {
		t.Fatalf("withdrawn for the recipient: %+v %v", seen.Pick, err)
	}
	for _, n := range inbox(maya.ID) {
		if n.PickID == created.Pick.ID {
			t.Fatal("a withdrawn pick's update still shows")
		}
	}

	// Moderation: the recipient reports a pick's reason, a moderator hides
	// it, and its sender can ask for another review.
	rude, err := svc.Create(ctx, maya.ID, soon.Item.ID, "Something unkind", "")
	if err != nil {
		t.Fatal(err)
	}
	m := moderation.New(p.Moderation())
	if _, err := m.PickCase(ctx, mod.ID, rude.Pick.ID, url.Values{}); !errors.Is(err, moderation.ErrNotFound) {
		t.Fatalf("moderator read unreported pick: %v", err)
	}
	initialVersion := int64(0)
	if _, err := m.DecidePick(ctx, mod.ID, rude.Pick.ID, moderation.Review{Action: "hide", Reason: "Review", ExpectedVersion: &initialVersion, ExpectedUpdatedAt: rude.Pick.CreatedAt}); !errors.Is(err, moderation.ErrNotFound) {
		t.Fatalf("moderator decided unreported pick: %v", err)
	}
	if _, _, err := m.ReportPick(ctx, sam.ID, rude.Pick.ID, nil, "abuse", ""); !errors.Is(err, moderation.ErrNotFound) {
		t.Fatalf("report without the link: %v", err)
	}
	report, created2, err := m.ReportPick(ctx, sam.ID, rude.Pick.ID, picks.Hash(rude.LinkURL[len(rude.LinkURL)-43:]), "abuse", "Not nice")
	if err != nil || !created2 || report.Kind != moderation.SubjectPick || report.PickID != rude.Pick.ID {
		t.Fatalf("report: %+v %v", report, err)
	}
	if _, err := svc.Get(ctx, sam.ID, rude.Pick.ID); !errors.Is(err, picks.ErrNotFound) {
		t.Fatalf("reporting granted thread access: %v", err)
	}
	if pick, err := svc.React(ctx, alex.ID, rude.Pick.ID, rude.LinkURL, picks.ReactionNotForMe); err != nil || pick.Role != picks.RoleRecipient {
		t.Fatalf("first reaction after report did not claim pick: %v", err)
	}
	queue, err := m.Queue(ctx, mod.ID, url.Values{})
	if err != nil || len(queue.Items) != 1 || queue.Items[0].Kind != moderation.SubjectPick || queue.Items[0].Pick.Reason != "Something unkind" || queue.Items[0].PendingReports != 1 {
		t.Fatalf("queue: %+v %v", queue, err)
	}
	if n, ok, err := m.PendingCases(ctx, mod.ID); err != nil || !ok || n != 1 {
		t.Fatalf("pending: %d %v %v", n, ok, err)
	}
	c, err := m.PickCase(ctx, mod.ID, rude.Pick.ID, url.Values{})
	if err != nil || c.Pick == nil || len(c.Reports) != 1 || c.Reports[0].ReportedBody != "Something unkind" {
		t.Fatalf("case: %+v %v", c, err)
	}
	if _, err := m.PickCase(ctx, maya.ID, rude.Pick.ID, url.Values{}); !errors.Is(err, moderation.ErrForbidden) {
		t.Fatalf("sender read the case: %v", err)
	}
	version := c.Version
	outcome, err := m.DecidePick(ctx, mod.ID, rude.Pick.ID, moderation.Review{Action: "hide", Reason: "Unkind to the recipient", ExpectedVersion: &version, ExpectedUpdatedAt: c.Pick.CreatedAt})
	if err != nil || outcome.Kind != moderation.SubjectPick || !outcome.CanAppeal {
		t.Fatalf("hide: %+v %v", outcome, err)
	}
	if seen, err := svc.Get(ctx, alex.ID, rude.Pick.ID); err != nil || seen.Pick.Reason != "" || seen.Pick.Withheld != picks.StatusHidden {
		t.Fatalf("hidden for the recipient: %+v %v", seen.Pick, err)
	}
	reports, err := m.Reports(ctx, sam.ID, url.Values{})
	if err != nil || len(reports.Items) != 1 || reports.Items[0].Outcome == nil || reports.Items[0].Outcome.Action != "hide" {
		t.Fatalf("reporter's reports: %+v %v", reports, err)
	}
	outcomes, err := m.Outcomes(ctx, maya.ID, url.Values{})
	if err != nil || len(outcomes.Items) != 1 || outcomes.Items[0].PickID != rude.Pick.ID {
		t.Fatalf("sender's outcomes: %+v %v", outcomes, err)
	}
	if err := m.Appeal(ctx, maya.ID, outcome.ID, "It was a joke between friends"); err != nil {
		t.Fatal(err)
	}
	if queue, err := m.Queue(ctx, mod.ID, url.Values{}); err != nil || len(queue.Items) != 1 || queue.Items[0].PendingAppeals != 1 {
		t.Fatalf("appeal in queue: %+v %v", queue, err)
	}

	// Two people hit Saved it together. Only the recipient gets a bookmark.
	contest, err := svc.Create(ctx, maya.ID, past.Item.ID, "One for you", "")
	if err != nil {
		t.Fatal(err)
	}
	type claim struct {
		who string
		err error
	}
	start := make(chan struct{})
	results := make(chan claim, 2)
	for _, who := range []string{alex.ID, sam.ID} {
		go func() {
			<-start
			_, err := svc.React(ctx, who, contest.Pick.ID, contest.LinkURL, picks.ReactionSaved)
			results <- claim{who, err}
		}()
	}
	close(start)
	winners := 0
	for range 2 {
		result := <-results
		_, saveErr := p.Saved().Get(ctx, result.who, past.Item.ID)
		switch {
		case result.err == nil && saveErr == nil:
			winners++
		case errors.Is(result.err, picks.ErrNotFound) && errors.Is(saveErr, saved.ErrNotFound):
		default:
			t.Fatalf("inconsistent concurrent claim: reaction=%v bookmark=%v", result.err, saveErr)
		}
	}
	if winners != 1 {
		t.Fatalf("concurrent winners: %d", winners)
	}
}
