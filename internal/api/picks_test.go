package api

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/picks"
	"github.com/sonastea/ticketopia/internal/saved"
)

// pickStub keeps picks in memory with the repository's claim rule.
type pickStub struct {
	mu      sync.Mutex
	records map[string]*picks.Record
	hashes  map[string]string
}

func (s *pickStub) Create(_ context.Context, owner string, d models.EventDetail, reason string, hash []byte, replyTo string, now time.Time) (picks.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	id := accounts.ID()
	r := &picks.Record{ID: id, SenderID: owner, SenderName: "Owner", EventID: d.Item.ID, Event: d.Item, Reason: reason, ThreadID: id, Linked: hash != nil, CreatedAt: now, ExpiresAt: now.Add(picks.Lifetime)}
	s.records[id] = r
	if hash != nil {
		s.hashes[string(hash)] = id
	}
	return *r, nil
}
func (s *pickStub) Get(_ context.Context, id string) (picks.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if r, ok := s.records[id]; ok {
		return *r, nil
	}
	return picks.Record{}, picks.ErrNotFound
}
func (s *pickStub) ByLink(ctx context.Context, hash []byte) (picks.Record, error) {
	s.mu.Lock()
	id, ok := s.hashes[string(hash)]
	s.mu.Unlock()
	if !ok {
		return picks.Record{}, picks.ErrNotFound
	}
	return s.Get(ctx, id)
}
func (s *pickStub) Thread(ctx context.Context, viewer, thread string) ([]picks.Record, error) {
	r, err := s.Get(ctx, thread)
	return []picks.Record{r}, err
}
func (s *pickStub) List(_ context.Context, owner string, q picks.Query) ([]picks.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []picks.Record{}
	for _, r := range s.records {
		if (q.Box == "sent" && r.SenderID == owner) || (q.Box != "sent" && r.RecipientID == owner) {
			out = append(out, *r)
		}
	}
	return out, nil
}
func (s *pickStub) React(_ context.Context, viewer, id string, hash []byte, reaction string, now time.Time) (picks.Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := s.records[id]
	if r.RecipientID == "" && s.hashes[string(hash)] != id {
		return picks.Record{}, picks.ErrNotFound
	}
	r.RecipientID, r.RecipientName, r.Reaction, r.ReactedAt = viewer, "Owner", reaction, &now
	return *r, nil
}
func (s *pickStub) Withdraw(_ context.Context, owner, id string, now time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.records[id]
	if !ok || r.SenderID != owner {
		return picks.ErrNotFound
	}
	r.RevokedAt = &now
	return nil
}

type pickEvents struct{}

func (pickEvents) Detail(_ context.Context, id string) (models.EventDetail, error) {
	date := time.Now().AddDate(0, 0, 3).Format(time.DateOnly)
	return models.EventDetail{Item: models.Event{ID: id, Name: "Lake <Show>", Start: models.EventStart{LocalDate: &date}}}, nil
}

type pickSaves struct{ saved []string }

func (s *pickSaves) Save(_ context.Context, owner, id string) (saved.Item, bool, error) {
	s.saved = append(s.saved, owner+" "+id)
	return saved.Item{}, true, nil
}

// Picks are owner-only on the web and the API: a signed-out link signs in
// and comes back, the plain reaction form claims the link with CSRF, Saved
// it saves, and the link itself is returned once and never listed again.
func TestPickRoutes(t *testing.T) {
	a, auth, browser, bearer, csrf := accountAPI(t)
	stub := &pickStub{records: map[string]*picks.Record{}, hashes: map[string]string{}}
	saves := &pickSaves{}
	a.picks = picks.New(stub, pickEvents{}, saves, func() string { return a.authConfig.BaseURL })
	other := accounts.ID()
	friend, err := picks.New(stub, pickEvents{}, saves, func() string { return "https://events.example" }).Create(t.Context(), other, "ticketmaster:Lake", "You'd <love> it", "")
	if err != nil {
		t.Fatal(err)
	}
	token := friend.LinkURL[strings.LastIndex(friend.LinkURL, "/")+1:]
	link := "/p/" + token

	if w := accountRequest(a, "GET", link, "", "", "", "", "", ""); w.Code != 303 || !strings.Contains(w.Header().Get("Location"), url.QueryEscape(link)) {
		t.Fatal("signed-out link", w.Code, w.Header())
	}
	page := accountRequest(a, "GET", link, "", browser, "", "", "", "")
	if page.Code != 200 || page.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(page.Body.String(), "You&#39;d &lt;love&gt; it") || !strings.Contains(page.Body.String(), "Report this pick privately") {
		t.Fatal("open link", page.Code, page.Body.String())
	}
	if w := accountRequest(a, "GET", "/p/short", "", browser, "", "", "", ""); w.Code != 404 {
		t.Fatal("bad token", w.Code)
	}
	form := url.Values{"action": {"react"}, "reaction": {"saved"}}
	if w := accountRequest(a, "POST", link, form.Encode(), browser, "", "", "https://events.example", "application/x-www-form-urlencoded"); w.Code != 403 {
		t.Fatal("react without CSRF", w.Code)
	}
	form.Set("csrf_token", csrf)
	if w := accountRequest(a, "POST", link, form.Encode(), browser, "", "", "https://events.example", "application/x-www-form-urlencoded"); w.Code != 303 || w.Header().Get("Location") != "/me/picks/"+friend.Pick.ID {
		t.Fatal("react", w.Code, w.Body.String())
	}
	if len(saves.saved) != 1 || saves.saved[0] != auth.account.ID+" ticketmaster:Lake" {
		t.Fatalf("Saved it didn't save: %v", saves.saved)
	}
	var opened picks.Pick
	w := accountRequest(a, "GET", "/api/v1/pick-links/"+token, "", "", bearer, "", "", "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &opened) != nil || opened.Role != picks.RoleRecipient || opened.Reaction != picks.ReactionSaved {
		t.Fatal("open by API", w.Code, w.Body.String())
	}

	// The API creates a link once; lists and reads never repeat it.
	w = accountRequest(a, "POST", "/api/v1/me/picks", `{"event_id":"ticketmaster:Lake","reason":"Go"}`, browser, "", "", "", "")
	if w.Code != 403 {
		t.Fatal("cookie create without CSRF", w.Code)
	}
	w = accountRequest(a, "POST", "/api/v1/me/picks", `{"event_id":"ticketmaster:Lake","reason":"Go","extra":1}`, "", bearer, "", "", "")
	if w.Code != 400 {
		t.Fatal("unknown field", w.Code)
	}
	w = accountRequest(a, "POST", "/api/v1/me/picks", `{"event_id":"ticketmaster:Lake","reason":"`+strings.Repeat("a", picks.MaxReason+1)+`"}`, "", bearer, "", "", "")
	if w.Code != 400 {
		t.Fatal("long reason", w.Code)
	}
	var created picks.Created
	w = accountRequest(a, "POST", "/api/v1/me/picks", `{"event_id":"ticketmaster:Lake","reason":"Go"}`, "", bearer, "", "", "")
	if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &created) != nil || !strings.HasPrefix(created.LinkURL, "https://events.example/p/") {
		t.Fatal("create", w.Code, w.Body.String())
	}
	secret := created.LinkURL[strings.LastIndex(created.LinkURL, "/")+1:]
	for _, path := range []string{"/api/v1/me/picks?box=sent", "/api/v1/me/picks/" + created.Pick.ID, "/me/picks?box=sent", "/me/picks/" + created.Pick.ID} {
		cookie, token := "", bearer
		if strings.HasPrefix(path, "/me/") {
			cookie, token = browser, ""
		}
		w := accountRequest(a, "GET", path, "", cookie, token, "", "", "")
		if w.Code != 200 || strings.Contains(w.Body.String(), secret) {
			t.Fatal("listing repeats the link or failed", path, w.Code)
		}
	}
	// The web form shows the new link in its response, never in a redirect.
	web := url.Values{"csrf_token": {csrf}, "event_id": {"ticketmaster:Lake"}, "reason": {"Bring a friend"}}
	w = accountRequest(a, "POST", "/me/picks", web.Encode(), browser, "", "", "https://events.example", "application/x-www-form-urlencoded")
	if w.Code != 201 || !strings.Contains(w.Body.String(), "https://events.example/p/") || !strings.Contains(w.Body.String(), "shown only once") || w.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal("web create", w.Code, w.Body.String())
	}
	if w := accountRequest(a, "PUT", "/api/v1/me/picks/"+created.Pick.ID+"/reaction", `{"reaction":"saved"}`, "", bearer, "", "", ""); w.Code != 400 {
		t.Fatal("sender reacted", w.Code, w.Body.String())
	}
	if w := accountRequest(a, "DELETE", "/api/v1/me/picks/"+friend.Pick.ID, "", "", bearer, "", "", ""); w.Code != 404 {
		t.Fatal("withdrew someone else's pick", w.Code)
	}
	if w := accountRequest(a, "DELETE", "/api/v1/me/picks/"+created.Pick.ID, "", "", bearer, "", "", ""); w.Code != 204 {
		t.Fatal("withdraw", w.Code)
	}
	if w := accountRequest(a, "GET", "/p/"+secret, "", browser, "", "", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "You withdrew this pick") {
		t.Fatal("sender opens own withdrawn link", w.Code)
	}
}
