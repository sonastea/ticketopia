package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/activity"
	"github.com/sonastea/ticketopia/internal/appmcp"
	"github.com/sonastea/ticketopia/internal/discovery"
	"github.com/sonastea/ticketopia/internal/discussionfollows"
	"github.com/sonastea/ticketopia/internal/discussions"
	"github.com/sonastea/ticketopia/internal/eventactivity"
	"github.com/sonastea/ticketopia/internal/interests"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/recommendations"
	"github.com/sonastea/ticketopia/internal/saved"
	"github.com/sonastea/ticketopia/internal/useractivity"
)

func TestEventCommunitySeparatesPublicCountsFromViewerState(t *testing.T) {
	a, account, recs, browser, bearer, _, id := recommendationAPI(t)
	activity := &eventActivityStub{}
	WithEventActivity(activity)(a)
	owner := account.account.ID
	other := accounts.ID()
	interestRepo := &interestStub{items: map[string]map[string]interests.Item{
		owner: {id: {Event: models.Event{ID: id}, Visibility: "private"}},
		other: {id: {Event: models.Event{ID: id}, Visibility: "private"}},
	}}
	a.interests = interests.New(interestRepo, a.saved)
	recs.items[owner] = map[string]recommendations.Item{id: {Event: models.Event{ID: id}}}
	if _, _, err := a.saved.Save(t.Context(), owner, id); err != nil {
		t.Fatal(err)
	}
	path := "/api/v1/events/" + id + "/community"

	read := func(cookie, token string) (int, map[string]json.RawMessage, string) {
		w := accountRequest(a, "GET", path, "", cookie, token, "", "", "")
		if w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatal("community state is cacheable", w.Header().Get("Cache-Control"))
		}
		var body map[string]json.RawMessage
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w.Code, body, w.Body.String()
	}

	code, body, raw := read("", "")
	if code != 200 || string(body["viewer"]) != "null" || !strings.Contains(raw, `"counts":{"interested":2,"going":0,"went":0,"recommendations":1,"discussions":2}`) {
		t.Fatal("anonymous read lost counts or invented a viewer", code, raw)
	}
	for _, credential := range [][2]string{{browser, ""}, {"", bearer}} {
		code, body, raw = read(credential[0], credential[1])
		if code != 200 || string(body["viewer"]) != `{"saved":true,"interested":true,"interest_visibility":"private","recommended":true}` {
			t.Fatal("signed-in viewer state wrong", credential, code, raw)
		}
		if !strings.Contains(raw, `"interested":2`) {
			t.Fatal("viewer read changed public counts", raw)
		}
	}
	if strings.Contains(raw, other) || strings.Contains(raw, account.account.Email) {
		t.Fatal("aggregate leaked identities", raw)
	}

	// Another signed-in person sees the same totals and only their own state.
	account.account.ID = accounts.ID()
	if _, body, raw = read("", bearer); string(body["viewer"]) != `{"saved":false,"interested":false,"recommended":false}` {
		t.Fatal("viewer state crossed accounts", raw)
	}
	account.account.ID = owner

	for _, tc := range []struct {
		name, path, token string
		status            int
	}{
		{"rejected bearer is not anonymous", path, "not-a-token", 401},
		{"query rejected", path + "?limit=1", "", 400},
		{"invalid event", "/api/v1/events/invalid/community", "", 400},
	} {
		if w := accountRequest(a, "GET", tc.path, "", "", tc.token, "", "", ""); w.Code != tc.status {
			t.Fatal(tc.name, w.Code, w.Body.String())
		}
	}
	activity.fail = true
	if code, _, raw = read("", ""); code != 503 || strings.Contains(raw, `"counts"`) {
		t.Fatal("failed counts were fabricated", code, raw)
	}
	activity.fail = false
	interestRepo.unavailable = true
	if code, _, _ = read("", ""); code != 503 {
		t.Fatal("failed interest totals were fabricated", code)
	}
	a.eventActivity = nil
	if code, _, _ = read("", ""); code != 503 {
		t.Fatal("unwired activity reported availability", code)
	}
}

type userActivityStub struct {
	owner string
	query useractivity.Query
	items []useractivity.Item
	calls int
}

func (r *userActivityStub) List(_ context.Context, owner string, q useractivity.Query) ([]useractivity.Item, error) {
	r.calls++
	r.owner, r.query = owner, q
	return r.items, nil
}

func TestUserActivityPaginatesPublicTimeline(t *testing.T) {
	a, account, _, _, _ := accountAPI(t)
	owner := account.account.ID
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)
	event := models.Event{ID: "ticketmaster:Timeline", Name: "Timeline show"}
	post := accounts.ID()
	repo := &userActivityStub{items: []useractivity.Item{
		{Type: useractivity.TypeRecommendation, At: at, Event: event, Recommendation: &useractivity.Recommendation{Reason: "Great venue", RecommendedAt: at, UpdatedAt: at}},
		{Type: useractivity.TypeDiscussionPost, At: at, Event: event, Post: &useractivity.Post{ID: post, ThreadID: post, Body: "Doors at 7?", CreatedAt: at, UpdatedAt: at}},
		{Type: useractivity.TypeInterest, At: at.Add(-time.Hour), Event: event},
	}}
	WithUserActivity(repo)(a)
	path := "/api/v1/users/" + owner + "/activity"

	w := accountRequest(a, "GET", path+"?limit=2", "", "", "", "", "", "")
	var page useractivity.List
	if w.Code != 200 || w.Header().Get("Cache-Control") != "private, no-store" || json.Unmarshal(w.Body.Bytes(), &page) != nil {
		t.Fatal("activity page failed", w.Code, w.Body.String())
	}
	if repo.owner != owner || repo.query.Limit != 2 || len(page.Items) != 2 || page.NextCursor == nil || page.Items[1].Post == nil || page.Items[1].Post.Body != "Doors at 7?" {
		t.Fatal("activity page shape wrong", repo.owner, repo.query, w.Body.String())
	}
	if strings.Contains(w.Body.String(), account.account.Email) || strings.Contains(w.Body.String(), "Secret city") {
		t.Fatal("private account fields leaked", w.Body.String())
	}

	// The cursor resumes after the last item in (time, type, key) order.
	w = accountRequest(a, "GET", path+"?limit=2&cursor="+*page.NextCursor, "", "", "", "", "", "")
	c := repo.query.Cursor
	if w.Code != 200 || c == nil || !c.At.Equal(at) || c.Rank != useractivity.Rank(useractivity.TypeDiscussionPost) || c.ID != post {
		t.Fatal("cursor did not round-trip", w.Code, c)
	}

	calls := repo.calls
	for _, tc := range []struct {
		name, path string
		status     int
	}{
		{"cursor bound to another profile", "/api/v1/users/" + accounts.ID() + "/activity?cursor=" + *page.NextCursor, 400},
		{"limit bound", path + "?limit=101", 400},
		{"unknown filter", path + "?type=interest", 400},
		{"repeated limit", path + "?limit=1&limit=2", 400},
		{"malformed cursor", path + "?cursor=not!base64", 400},
		{"unknown profile", "/api/v1/users/" + accounts.ID() + "/activity", 404},
	} {
		if w := accountRequest(a, "GET", tc.path, "", "", "", "", "", ""); w.Code != tc.status {
			t.Fatal(tc.name, w.Code, w.Body.String())
		}
	}
	if repo.calls != calls {
		t.Fatal("rejected requests read activity")
	}

	a.userActivity = nil
	if w := accountRequest(a, "GET", path, "", "", "", "", "", ""); w.Code != 503 {
		t.Fatal("unwired activity reported availability", w.Code)
	}
}

// Agents get exactly what the HTTP routes return, including the token
// account's own state, through the same shared reads.
func TestCommunityToolsMatchHTTPRoutes(t *testing.T) {
	a, account, recs, browser, bearer, csrf, id := recommendationAPI(t)
	WithEventActivity(&eventActivityStub{})(a)
	WithUserActivity(&userActivityStub{items: []useractivity.Item{{Type: useractivity.TypeInterest, At: time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC), Event: models.Event{ID: id}}}})(a)
	at := time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)
	post := discussions.Post{ID: accounts.ID(), EventID: id, Body: "Doors at 7?", CreatedAt: at, UpdatedAt: at, Profile: &accounts.PublicProfile{ID: account.account.ID, DisplayName: "Contributor"}}
	post.ThreadID = post.ID
	a.discussions = discussions.New(&discussionStub{post: post}, a.saved)
	follows := &fixedFollowStub{follow: discussionfollows.Follow{EventID: id, ThreadID: post.ID, Frequency: "daily", CreatedAt: at, Root: post}}
	a.discussionFollows = discussionfollows.New(follows)
	a.runCtx = t.Context()
	WithMCP(appmcp.Config{Enabled: true, RatePerMinute: 600, MaxInFlight: 8})(a)
	routes := a.Routes()
	owner := account.account.ID
	recs.items[owner] = map[string]recommendations.Item{id: {Event: models.Event{ID: id}, Profile: account.account.Public(), Reason: "Worth it", RecommendedAt: time.Date(2026, 11, 2, 0, 0, 0, 0, time.UTC)}}
	// mark_notification_read writes for the token's account, as the PUT route does.
	if r := mcpPost(t, routes, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"mark_notification_read","arguments":{"notification_id":"`+post.ID+`"}}}`,
		map[string]string{"Authorization": "Bearer " + bearer}); r.Code != 200 || strings.Contains(r.Body.String(), `"isError":true`) || len(follows.read) != 1 || follows.read[0] != owner+" "+post.ID {
		t.Fatalf("mark_notification_read: %d %s %q", r.Code, r.Body.String(), follows.read)
	}
	// follow_discussion returns what the follow route then reads.
	{
		r := mcpPost(t, routes, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"follow_discussion","arguments":{"event_id":"`+id+`","thread_id":"`+post.ID+`","frequency":"weekly"}}}`,
			map[string]string{"Authorization": "Bearer " + bearer})
		var reply struct {
			Result struct {
				IsError           bool `json:"isError"`
				StructuredContent struct {
					Follow json.RawMessage `json:"follow"`
				} `json:"structuredContent"`
			} `json:"result"`
		}
		_ = json.Unmarshal(r.Body.Bytes(), &reply)
		route := accountRequest(a, "GET", "/api/v1/events/"+id+"/discussions/"+post.ID+"/follow", "", "", bearer, "", "", "")
		var got, want any
		_ = json.Unmarshal(reply.Result.StructuredContent.Follow, &got)
		_ = json.Unmarshal(route.Body.Bytes(), &want)
		if reply.Result.IsError || route.Code != 200 || !reflect.DeepEqual(got, want) || follows.follow.Frequency != "weekly" {
			t.Fatalf("follow_discussion: %s vs %s", r.Body.String(), route.Body.String())
		}
	}
	// discussion_thread is the thread route and its replies route together.
	{
		response := mcpPost(t, routes, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"discussion_thread","arguments":{"event_id":"`+id+`","thread_id":"`+post.ID+`"}}}`,
			map[string]string{"Authorization": "Bearer " + bearer})
		var reply struct {
			Result struct {
				IsError           bool `json:"isError"`
				StructuredContent struct {
					Thread, Replies json.RawMessage
				} `json:"structuredContent"`
			} `json:"result"`
		}
		_ = json.Unmarshal(response.Body.Bytes(), &reply)
		thread := accountRequest(a, "GET", "/api/v1/events/"+id+"/discussions/"+post.ID, "", "", bearer, "", "", "")
		replies := accountRequest(a, "GET", "/api/v1/events/"+id+"/discussions/"+post.ID+"/replies", "", "", bearer, "", "", "")
		var gotThread, wantThread, gotReplies, wantReplies any
		_ = json.Unmarshal(reply.Result.StructuredContent.Thread, &gotThread)
		_ = json.Unmarshal(thread.Body.Bytes(), &wantThread)
		_ = json.Unmarshal(reply.Result.StructuredContent.Replies, &gotReplies)
		_ = json.Unmarshal(replies.Body.Bytes(), &wantReplies)
		if reply.Result.IsError || thread.Code != 200 || replies.Code != 200 || !reflect.DeepEqual(gotThread, wantThread) || !reflect.DeepEqual(gotReplies, wantReplies) {
			t.Fatalf("discussion_thread differs from its routes: %s", response.Body.String())
		}
	}
	if w := accountRequest(a, "PUT", "/api/v1/me/event-interests/"+id, `{"visibility":"public"}`, browser, "", csrf, "", ""); w.Code != 201 {
		t.Fatal("public interest fixture", w.Code, w.Body.String())
	}
	for _, tc := range []struct {
		tool, args, path string
	}{
		{"event_community", `{"event_id":"` + id + `"}`, "/api/v1/events/" + id + "/community"},
		{"profile_activity", `{"user_id":"` + owner + `"}`, "/api/v1/users/" + owner + "/activity"},
		{"profile_activity", `{}`, "/api/v1/users/" + owner + "/activity"},
		{"user_profile", `{"user_id":"` + owner + `"}`, "/api/v1/users/" + owner},
		{"user_profile", `{}`, "/api/v1/users/" + owner},
		{"event_recommendations", `{"event_id":"` + id + `","limit":1}`, "/api/v1/events/" + id + "/recommendations?limit=1"},
		{"event_interested_people", `{"event_id":"` + id + `"}`, "/api/v1/events/" + id + "/interested-users"},
		{"event_discussions", `{"event_id":"` + id + `"}`, "/api/v1/events/" + id + "/discussions"},
		{"community_recommendations", `{"limit":5}`, "/api/v1/community/recommendations?limit=5"},
		{"my_followed_discussions", `{"limit":5}`, "/api/v1/me/discussions?limit=5"},
		{"my_notifications", `{}`, "/api/v1/me/notifications"},
		{"my_preferences", `{}`, "/api/v1/me/preferences"},
		{"community_discussions", `{"city":"Chicago"}`, "/api/v1/community/discussions?city=Chicago"},
	} {
		http := accountRequest(a, "GET", tc.path, "", "", bearer, "", "", "")
		response := mcpPost(t, routes, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"`+tc.tool+`","arguments":`+tc.args+`}}`,
			map[string]string{"Authorization": "Bearer " + bearer})
		var reply struct {
			Result struct {
				IsError           bool            `json:"isError"`
				StructuredContent json.RawMessage `json:"structuredContent"`
			} `json:"result"`
		}
		if http.Code != 200 || response.Code != 200 || json.Unmarshal(response.Body.Bytes(), &reply) != nil || reply.Result.IsError {
			t.Fatalf("%s %s: http %d, mcp %d %s", tc.tool, tc.args, http.Code, response.Code, response.Body.String())
		}
		var fromHTTP, fromTool any
		_ = json.Unmarshal(http.Body.Bytes(), &fromHTTP)
		_ = json.Unmarshal(reply.Result.StructuredContent, &fromTool)
		if !reflect.DeepEqual(fromHTTP, fromTool) {
			t.Fatalf("%s differs from %s:\n tool %s\n http %s", tc.tool, tc.path, reply.Result.StructuredContent, http.Body.String())
		}
	}
}

// happening_now returns the anonymous /api/v1/community/activity snapshot for
// the same filter. as_of is refreshed on every read, so only items compare.
func TestHappeningNowToolMatchesHTTPRoute(t *testing.T) {
	t.Setenv("IP_GEOLOCATION_ENABLED", "false")
	service := activity.New(t.Context(), &liveRepository{}, 2)
	defer service.Close()
	routes := mcpRoutesFor(t, WithLiveActivity(service, 600), enabledMCP(600))
	for _, tc := range []struct{ args, filter string }{
		{`{}`, ""},
		{`{"category_ids":["Music"]}`, `{"category_ids":["Music"]}`},
	} {
		path := "/api/v1/community/activity"
		if tc.filter != "" {
			path += "?filter=" + url.QueryEscape(tc.filter)
		}
		w := httptest.NewRecorder()
		routes.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		response := mcpPost(t, routes, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"happening_now","arguments":`+tc.args+`}}`, nil)
		var reply struct {
			Result struct {
				IsError           bool `json:"isError"`
				StructuredContent struct {
					Items json.RawMessage `json:"items"`
				} `json:"structuredContent"`
			} `json:"result"`
		}
		var fromHTTP struct {
			Items json.RawMessage `json:"items"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &fromHTTP) != nil || json.Unmarshal(response.Body.Bytes(), &reply) != nil || reply.Result.IsError {
			t.Fatalf("%s: http %d %s, mcp %s", tc.args, w.Code, w.Body.String(), response.Body.String())
		}
		var got, want any
		_ = json.Unmarshal(reply.Result.StructuredContent.Items, &got)
		_ = json.Unmarshal(fromHTTP.Items, &want)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: tool items %s, route items %s", tc.args, reply.Result.StructuredContent.Items, fromHTTP.Items)
		}
	}
}

// fixedFollowStub answers the same follow and notification on every read, so
// tool and route results compare exactly.
type fixedFollowStub struct {
	discussionfollows.Repository
	follow discussionfollows.Follow
	read   []string
}

func (r *fixedFollowStub) Get(context.Context, string, string, string) (discussionfollows.Follow, error) {
	return r.follow, nil
}

func (r *fixedFollowStub) Set(_ context.Context, _, event, thread, frequency string) (discussionfollows.Follow, error) {
	r.follow.EventID, r.follow.ThreadID, r.follow.Frequency = event, thread, frequency
	return r.follow, nil
}

func (r *fixedFollowStub) Read(_ context.Context, who, id string) error {
	r.read = append(r.read, who+" "+id)
	return nil
}

func (r *fixedFollowStub) Notifications(context.Context, string, discussionfollows.Query) ([]discussionfollows.Notification, error) {
	f := r.follow
	return []discussionfollows.Notification{{ID: f.Root.ID, EventID: f.EventID, ThreadID: f.ThreadID, PostID: f.Root.ID, EventName: "Event", ReplyCount: 1, AvailableAt: f.CreatedAt}}, nil
}

func (r *fixedFollowStub) List(context.Context, string, discussionfollows.Query) ([]discussionfollows.Follow, error) {
	return []discussionfollows.Follow{r.follow}, nil
}

type quietActivity struct{}

func (quietActivity) Previews(context.Context, []string) (map[string]eventactivity.Preview, error) {
	return map[string]eventactivity.Preview{}, nil
}

type detailFailure struct{ err error }

func (d detailFailure) Event(context.Context, string) (models.EventDetail, error) {
	return models.EventDetail{}, d.err
}

// An event nobody has acted on still reads as zeros, but an ID that names no
// event is not found, as event details are, so a caller can tell a quiet
// event from a wrong ID. A failed lookup never turns a real event into 404.
func TestEventCommunityTellsQuietEventsFromUnknownOnes(t *testing.T) {
	a, _, _, _, bearer, _, id := recommendationAPI(t)
	WithEventActivity(quietActivity{})(a)
	for _, token := range []string{"", bearer} {
		w := accountRequest(a, "GET", "/api/v1/events/"+id+"/community", "", "", token, "", "", "")
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"counts":{"interested":0,"going":0,"went":0,"recommendations":0,"discussions":0}`) {
			t.Fatal("quiet event", token != "", w.Code, w.Body.String())
		}
		w = accountRequest(a, "GET", "/api/v1/events/ticketmaster:Unknown/community", "", "", token, "", "", "")
		if w.Code != 404 || !strings.Contains(w.Body.String(), `"event_not_found"`) {
			t.Fatal("unknown event", token != "", w.Code, w.Body.String())
		}
	}
	snapshots := a.saved
	a.saved = saved.New(&savedStub{items: map[string]map[string]saved.Item{}}, detailFailure{&discovery.UnavailableError{RetryAfter: time.Minute}})
	if w := accountRequest(a, "GET", "/api/v1/events/ticketmaster:Unknown/community", "", "", "", "", "", ""); w.Code != 200 {
		t.Fatal("an unavailable provider hid a quiet event", w.Code, w.Body.String())
	}
	a.saved = snapshots
}
