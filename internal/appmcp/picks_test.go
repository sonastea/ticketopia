package appmcp

import (
	"context"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/sonastea/ticketopia/internal/moderation"
	"github.com/sonastea/ticketopia/internal/picks"
)

type fakePicks struct{ *fakeAccount }

func (f fakePicks) List(_ context.Context, owner string, v url.Values) (picks.Page, error) {
	f.record("picks.List " + owner + " " + v.Encode())
	return picks.Page{Items: []picks.Pick{}}, nil
}
func (f fakePicks) Get(_ context.Context, viewer, id string) (picks.Thread, error) {
	f.record("picks.Get " + viewer + " " + id)
	return picks.Thread{Pick: picks.Pick{ID: id}, Picks: []picks.Pick{}}, nil
}
func (f fakePicks) Open(_ context.Context, viewer, link string) (picks.Pick, error) {
	f.record("picks.Open " + viewer + " " + link)
	return picks.Pick{ID: "p", Role: picks.RoleViewer}, nil
}
func (f fakePicks) Create(_ context.Context, owner, event, reason, replyTo string) (picks.Created, error) {
	f.record("picks.Create " + owner + " " + event + " " + reason + " " + replyTo)
	return picks.Created{Pick: picks.Pick{ID: "p"}, LinkURL: "https://events.example/p/x"}, nil
}
func (f fakePicks) React(_ context.Context, viewer, id, link, reaction string) (picks.Pick, error) {
	f.record("picks.React " + viewer + " " + id + " " + link + " " + reaction)
	return picks.Pick{ID: id, Reaction: reaction}, nil
}
func (f fakePicks) Withdraw(_ context.Context, owner, id string) error {
	f.record("picks.Withdraw " + owner + " " + id)
	return nil
}
func (f fakePicks) ReportPick(_ context.Context, who, pick, link, reason, text string) (moderation.Report, bool, error) {
	f.record("picks.Report " + who + " " + pick + " " + reason)
	return moderation.Report{ID: "r", Kind: moderation.SubjectPick, PickID: pick}, true, nil
}

// Pick tools act as the token's account; reads work with a read-only token,
// and every change needs write.
func TestPickTools(t *testing.T) {
	f := &fakeAccount{}
	base := privateServer(t, f).URL
	for name, args := range map[string]map[string]any{
		"my_picks":       {"box": "sent"},
		"pick_details":   {"pick_id": "p"},
		"open_pick_link": {"link": "https://events.example/p/x"},
	} {
		if reply := tool(t, base, "reader-token", name, args); reply.Result.IsError {
			t.Fatalf("%s: %+v", name, reply.Result)
		}
	}
	writes := map[string]map[string]any{
		"send_pick":     {"event_id": "ticketmaster:x", "reason": "You'd love it"},
		"react_to_pick": {"pick_id": "p", "reaction": "saved", "link": "x"},
		"withdraw_pick": {"pick_id": "p"},
		"report_pick":   {"pick_id": "p", "reason": "abuse"},
	}
	before := len(f.calls)
	for name, args := range writes {
		if reply := tool(t, base, "reader-token", name, args); !reply.Result.IsError || !strings.Contains(reply.Result.Content[0].Text, "can't make changes") {
			t.Fatalf("read-only %s: %+v", name, reply.Result)
		}
	}
	if len(f.calls) != before {
		t.Fatalf("read-only writes reached services: %v", f.calls[before:])
	}
	for name, args := range writes {
		if reply := tool(t, base, "owner-token", name, args); reply.Result.IsError {
			t.Fatalf("%s: %+v", name, reply.Result)
		}
	}
	for _, want := range []string{"picks.List owner-id box=sent", "picks.Create owner-id ticketmaster:x You'd love it ", "picks.React owner-id p x saved", "picks.Withdraw owner-id p", "picks.Report owner-id p abuse"} {
		if !slices.Contains(f.calls, want) {
			t.Errorf("missing call %q in %v", want, f.calls)
		}
	}
}
