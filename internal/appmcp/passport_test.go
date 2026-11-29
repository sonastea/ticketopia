package appmcp

import (
	"context"
	"slices"
	"testing"

	"github.com/sonastea/ticketopia/internal/passport"
)

type fakePassport struct{ *fakeAccount }

func (f fakePassport) Read(_ context.Context, owner string) (passport.Passport, error) {
	f.record("passport.Read " + owner)
	return passport.Passport{Venues: []passport.Entry{}, Genres: []passport.Entry{}, Suggestions: []passport.Suggestion{}}, nil
}
func (f fakePassport) SetNext(_ context.Context, owner, kind, id string) (passport.Passport, error) {
	f.record("passport.SetNext " + owner + " " + kind + " " + id)
	return passport.Passport{Venues: []passport.Entry{}, Genres: []passport.Entry{}, Suggestions: []passport.Suggestion{}, Next: &passport.Next{Target: passport.Target{Kind: kind, ID: id, Name: "Hall"}}}, nil
}
func (f fakePassport) ClearNext(_ context.Context, owner string) error {
	f.record("passport.ClearNext " + owner)
	return nil
}

// The passport tools act on the token's own account; a read-only token can
// read the passport but never change the next discovery.
func TestPassportTools(t *testing.T) {
	f := &fakeAccount{}
	base := privateServer(t, f).URL
	if reply := tool(t, base, "reader-token", "my_passport", map[string]any{}); reply.Result.IsError || !slices.Contains(f.calls, "passport.Read owner-id") {
		t.Fatalf("my_passport: %+v %v", reply.Result, f.calls)
	}
	f.calls = nil
	for name, args := range map[string]map[string]any{"set_next_discovery": {"kind": "venue", "id": "ticketmaster:Hall"}, "clear_next_discovery": {}} {
		if reply := tool(t, base, "reader-token", name, args); !reply.Result.IsError || len(f.calls) != 0 {
			t.Fatalf("read-only %s: %+v %v", name, reply.Result, f.calls)
		}
	}
	if reply := tool(t, base, "owner-token", "set_next_discovery", map[string]any{"kind": "venue", "id": "ticketmaster:Hall"}); reply.Result.IsError || !slices.Contains(f.calls, "passport.SetNext owner-id venue ticketmaster:Hall") {
		t.Fatalf("set_next_discovery: %+v %v", reply.Result, f.calls)
	}
	if reply := tool(t, base, "owner-token", "clear_next_discovery", map[string]any{}); reply.Result.IsError || !slices.Contains(f.calls, "passport.ClearNext owner-id") {
		t.Fatalf("clear_next_discovery: %+v %v", reply.Result, f.calls)
	}
	if reply := tool(t, base, "", "my_passport", map[string]any{}); !reply.Result.IsError {
		t.Fatalf("signed out: %+v", reply.Result)
	}
}
