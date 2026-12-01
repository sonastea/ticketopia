package persistence

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/api"
	"github.com/sonastea/ticketopia/internal/discovery"
	"github.com/sonastea/ticketopia/internal/kv"
	"github.com/sonastea/ticketopia/internal/saved"
)

func TestMariaDBSavedUpdates(t *testing.T) {
	t.Setenv("TICKETMASTER_KEY", "")
	t.Setenv("IP_GEOLOCATION_ENABLED", "false")
	f := newMaria(t)
	f.migrate(t)
	p := f.open(t)
	auth := accounts.New(p.Accounts(), accountProviderFixture{})
	owner, token := loginAccount(t, auth, "updates-owner")
	other, otherToken := loginAccount(t, auth, "updates-other")
	detail := savedDetail("saved-updates")
	detail.Item.Venues[0].Name = "East Hall"
	id := detail.Item.ID
	for _, account := range []accounts.Account{owner, other} {
		if _, _, err := p.Saved().Save(t.Context(), account.ID, detail); err != nil {
			t.Fatal(err)
		}
	}
	at := detail.Meta.DataAsOf.Add(time.Minute)
	execSQL(t, f.admin, `UPDATE `+f.runtime.Database+`.saved_events SET saved_at=CASE WHEN account_id=? THEN ? ELSE ? END`,
		owner.ID, at, at.Add(2*time.Hour))
	execSQL(t, p.db, `INSERT INTO venues (venue_id,snapshot,first_seen,last_seen) VALUES (?, ?, ?, ?), (?, ?, ?, ?)`,
		"venue:before", `{"name":"North Hall"}`, at, at, "venue:after", `{"name":"East Hall"}`, at, at)
	for hour, changes := range []string{
		`[{"kind":"cancellation","before":"onsale","after":"cancelled"}]`,
		`[{"kind":"venue","before":["venue:before"],"after":["venue:after"]},{"kind":"sale_time"}]`,
		`[{"kind":"sale_time"}]`,
		`[]`,
	} {
		execSQL(t, p.db, `INSERT INTO event_observations (event_id,observed_at,snapshot,changes)
SELECT event_id,?,snapshot,? FROM event_snapshots WHERE event_id=?`, at.Add(time.Duration(hour)*time.Hour), changes, id)
	}
	s := saved.New(p.Saved(), nil)
	list, err := s.ListPage(t.Context(), owner.ID, url.Values{})
	if err != nil || len(list.Items) != 1 {
		t.Fatalf("saved page: %+v %v", list, err)
	}
	update := list.Items[0].Update
	if update == nil || !update.ObservedAt.Equal(at.Add(time.Hour)) || len(update.Changes) != 1 ||
		update.Changes[0].Kind != "venue" || update.VenueNames["venue:before"] != "North Hall" || update.VenueNames["venue:after"] != "East Hall" {
		t.Fatalf("latest relevant update: %+v", update)
	}
	encoded, err := json.Marshal(list)
	if err != nil || !json.Valid(encoded) || len(encoded) == 0 {
		t.Fatal("invalid list response", err)
	}
	plain, err := s.List(t.Context(), owner.ID, url.Values{})
	if err != nil || len(plain.Items) != 1 || plain.Items[0].Update != nil {
		t.Fatalf("plain list: %+v %v", plain, err)
	}
	plainJSON, err := json.Marshal(plain)
	if err != nil || string(encoded) != string(plainJSON) {
		t.Fatal("page-only updates changed the API payload", err)
	}
	assertNoUpdate := func(account string) {
		t.Helper()
		list, err := s.ListPage(t.Context(), account, url.Values{})
		if err != nil || len(list.Items) != 1 || list.Items[0].Update != nil {
			t.Fatalf("unexpected update for save cutoff: %+v %v", list, err)
		}
	}
	assertNoUpdate(other.ID)
	if script := os.Getenv("SAVED_UPDATES_BROWSER_SCRIPT"); script != "" {
		server := httptest.NewUnstartedServer(nil)
		base := "http://" + server.Listener.Addr().String()
		server.Config.Handler = savedUpdatesHandler(t, p, p.Saved(), auth, base)
		server.Start()
		defer server.Close()
		command := exec.CommandContext(t.Context(), "node", script)
		command.Env = append(os.Environ(), "SAVED_BASE_URL="+base, "SAVED_FIXTURE_TOKEN="+token, "SAVED_OTHER_TOKEN="+otherToken)
		if output, err := command.CombinedOutput(); err != nil {
			t.Fatalf("browser review: %v\n%s", err, output)
		} else {
			t.Log(string(output))
		}
	}
	execSQL(t, p.db, `INSERT INTO event_observations (event_id,observed_at,snapshot,changes)
SELECT event_id,?,snapshot,'[{"kind":"cancellation","before":"onsale","after":"cancelled"}]'
FROM event_snapshots WHERE event_id=?`, at.Add(4*time.Hour), id)
	list, err = s.ListPage(t.Context(), owner.ID, url.Values{})
	if err != nil || len(list.Items) != 1 || list.Items[0].Update == nil ||
		len(list.Items[0].Update.Changes) != 1 || list.Items[0].Update.Changes[0].Kind != "cancellation" {
		t.Fatalf("new cancellation supersedes the venue update: %+v %v", list, err)
	}
	if err := p.Saved().Remove(t.Context(), owner.ID, id); err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Saved().Save(t.Context(), owner.ID, detail); err != nil {
		t.Fatal(err)
	}
	assertNoUpdate(owner.ID)
}

func BenchmarkMariaDBSavedUpdates(b *testing.B) {
	f := newMaria(b)
	f.migrate(b)
	p := f.open(b)
	auth := accounts.New(p.Accounts(), accountProviderFixture{})
	owner, token := loginAccount(b, auth, "updates-benchmark")
	at := time.Date(2026, 10, 6, 10, 0, 0, 0, time.UTC)
	for n := range 100 {
		if _, _, err := p.Saved().Save(b.Context(), owner.ID, savedDetail(fmt.Sprintf("saved-bench-%03d", n))); err != nil {
			b.Fatal(err)
		}
	}
	execSQL(b, f.admin, `UPDATE `+f.runtime.Database+`.saved_events SET saved_at=? WHERE account_id=?`, at, owner.ID)
	execSQL(b, p.db, `INSERT INTO venues (venue_id,snapshot,first_seen,last_seen) VALUES
('venue:before','{"name":"North Hall"}',UTC_TIMESTAMP(),UTC_TIMESTAMP()),
('venue:after','{"name":"East Hall"}',UTC_TIMESTAMP(),UTC_TIMESTAMP())`)
	// Most refreshes are unchanged. A fifth of listings have a relevant
	// update buried behind 10 later sale-only changes and 100 routine reads.
	execSQL(b, p.db, `INSERT INTO event_observations (event_id,observed_at,snapshot,changes)
SELECT e.event_id,TIMESTAMPADD(SECOND,CAST(seq AS SIGNED)-60,?),e.snapshot,
CASE WHEN seq=70 AND RIGHT(e.event_id,1) IN ('0','5') THEN '[{"kind":"venue","before":["venue:before"],"after":["venue:after"]}]'
     WHEN seq BETWEEN 71 AND 80 THEN '[{"kind":"sale_time"}]' ELSE '[]' END
FROM event_snapshots e CROSS JOIN seq_1_to_180 WHERE seq<>60`, at)
	query, args := savedListQuery(owner.ID, saved.Query{Limit: 20, IncludeUpdates: true})
	var plan string
	if err := p.db.QueryRowContext(b.Context(), "ANALYZE FORMAT=JSON "+query, args...).Scan(&plan); err != nil {
		b.Fatal(err)
	}
	b.Log(plan)
	for _, size := range []int{20, 100} {
		for _, include := range []bool{false, true} {
			b.Run(fmt.Sprintf("limit_%d/updates_%t", size, include), func(b *testing.B) {
				q := saved.Query{Limit: size, IncludeUpdates: include}
				b.ReportAllocs()
				for b.Loop() {
					items, err := p.Saved().List(b.Context(), owner.ID, q)
					if err != nil || len(items) < size {
						b.Fatalf("list: got %d rows, %v", len(items), err)
					}
				}
			})
		}
	}
	for _, include := range []bool{false, true} {
		b.Run(fmt.Sprintf("http_limit_20/updates_%t", include), func(b *testing.B) {
			const base = "http://localhost"
			var repo saved.Repository = p.Saved()
			if !include {
				repo = savedWithoutUpdates{p.Saved()}
			}
			handler := savedUpdatesHandler(b, p, repo, auth, base)
			request := httptest.NewRequest("GET", base+"/saved?limit=20", nil)
			request.AddCookie(&http.Cookie{Name: "ticketopia_session", Value: token})
			var times [2048]time.Duration
			count := 0
			b.ReportAllocs()
			for b.Loop() {
				start := time.Now()
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, request)
				times[count%len(times)] = time.Since(start)
				count++
				if response.Code != http.StatusOK {
					b.Fatalf("saved page: %d", response.Code)
				}
			}
			samples := times[:min(count, len(times))]
			slices.Sort(samples)
			b.ReportMetric(float64(samples[(len(samples)-1)*95/100].Microseconds()), "p95-µs")
		})
	}
}

type savedWithoutUpdates struct{ *SavedRepository }

func (r savedWithoutUpdates) List(ctx context.Context, owner string, q saved.Query) ([]saved.Item, error) {
	q.IncludeUpdates = false
	return r.SavedRepository.List(ctx, owner, q)
}

func savedUpdatesHandler(t testing.TB, p *Pool, repo saved.Repository, auth *accounts.Service, base string) http.Handler {
	t.Helper()
	cache := kv.NewMemory()
	t.Cleanup(func() { cache.Close() })
	events := discovery.New(t.Context(), cache, zerolog.Nop(), discovery.Config{Catalog: p.Discovery()})
	app, err := api.NewAPI(t.Context(), zerolog.Nop(), cache, api.WithDiscovery(events),
		api.WithAccounts(accounts.Config{Enabled: true, BaseURL: base, ClientID: "fixture", ClientSecret: "fixture"}, auth),
		api.WithSavedEvents(repo), api.WithEventInterests(p.Interests()))
	if err != nil {
		t.Fatal(err)
	}
	return app.Routes()
}
