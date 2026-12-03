package home

import (
	"cmp"
	"fmt"
	"hash/fnv"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/a-h/templ"
	"github.com/sonastea/ticketopia/internal/discovery"
	"github.com/sonastea/ticketopia/internal/discussions"
	"github.com/sonastea/ticketopia/internal/eventactivity"
	"github.com/sonastea/ticketopia/internal/interests"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/radar"
	"github.com/sonastea/ticketopia/internal/recommendations"
	"github.com/sonastea/ticketopia/internal/saved"
)

type SearchPage struct {
	Filters               discovery.Query
	Events                models.EventList
	Categories            models.CategoryList
	CategoriesUnavailable bool
	LocationSource        string
	// Areas reports that metro areas apply (stored discovery only).
	Areas             bool
	NeedsLocation     bool
	Error             string
	ReturnURL         string
	SelectedID        string
	Selected          *models.EventDetail
	SameNight         []interests.Item
	SelectionError    string
	Section           string
	Saves             SaveView
	Interests         InterestView
	Participants      interests.Participants
	ParticipantsError string
	Recommendations   RecommendationView
	Discussions       DiscussionView
	Thread            *DiscussionPage
	ActionReturnURL   string
	Activity          map[string]eventactivity.Preview
	ActivityError     string
	// PageCursor read the last rendered page; empty for the first page.
	PageCursor string
	// Today is the browsed city's calendar day (YYYY-MM-DD) once its time
	// zone is known; Discover's agenda headings are relative to it.
	Today string
}

type EventPage struct {
	Detail    models.EventDetail
	SameNight []interests.Item
	// StoredVenue means the event's venue has a profile page to link to.
	StoredVenue       bool
	Section           string
	ReturnURL         string
	Error             string
	RetryURL          string
	Saves             SaveView
	Interests         InterestView
	Participants      interests.Participants
	ParticipantsError string
	Recommendations   RecommendationView
	Discussions       DiscussionView
	Thread            *DiscussionPage
	ActionReturnURL   string
}

func eventPresentation(panel bool) string {
	if panel {
		return "context"
	}
	return "standalone"
}

type SaveView struct {
	Reminders bool
	// Picks offers "Pick for a friend" (private pick swaps).
	Picks    bool
	Enabled  bool
	SignedIn bool
	CSRF     string
	States   map[string]bool
	Error    string
}

type RecommendationView struct {
	Enabled, SignedIn, Open          bool
	CSRF, ViewerID, Error, ListError string
	Own                              *recommendations.Item
	List                             recommendations.List
}

func (v RecommendationView) reason() string {
	if v.Own != nil {
		return v.Own.Reason
	}
	return ""
}

type CommunityPage struct {
	Enabled               bool
	Filters               recommendations.Query
	List                  recommendations.Feed
	Categories            []models.Category
	CategoriesUnavailable bool
	ReturnURL, Error      string
	// OpenQuestions counts unanswered questions in the same city, country and
	// category, for the "Can you help?" line; zero hides it.
	OpenQuestions int
}

// openQuestionsLink keeps the community filters on the way to open questions.
func (p CommunityPage) openQuestionsLink() string {
	v := url.Values{}
	for key, value := range map[string]string{"city": p.Filters.City, "country": p.Filters.Country, "category_id": p.Filters.CategoryID} {
		if value != "" {
			v.Set(key, value)
		}
	}
	if len(v) == 0 {
		return "/community/questions"
	}
	return "/community/questions?" + v.Encode()
}

func (p CommunityPage) openQuestionsLabel() string {
	where := ""
	if p.Filters.City != "" {
		where = " in " + p.Filters.City
	}
	if p.OpenQuestions == 1 {
		return "1 open question" + where
	}
	return fmt.Sprintf("%d open questions", p.OpenQuestions) + where
}

// listContext tells a shared list where it renders, so its empty state can name
// the action available there instead of sending people somewhere else.
type listContext struct {
	Place   listPlace
	EventID string // the single event, when Place is inEvent
	// FirstPage links back to the newest items from a later cursor page; it is
	// empty on the first page, which reserves "on this page" copy for later ones.
	FirstPage string
	Filtered  bool   // collection filters narrowed the results
	ViewerID  string // the signed-in viewer, whose own entry is marked on the event
}

type listPlace int

const (
	inEvent listPlace = iota
	inCommunity
	onProfile
)

func (c listContext) showsEvent() bool { return c.Place != inEvent }

func eventContext(id string) listContext { return listContext{Place: inEvent, EventID: id} }

func communityContext(pageURL, city, country, category string) listContext {
	return listContext{Place: inCommunity, FirstPage: laterPage(pageURL, "cursor"), Filtered: city != "" || country != "" || category != ""}
}

// laterPage returns the first-page URL when raw is a later cursor page,
// keeping filters and return context, and "" otherwise.
func laterPage(raw, key string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	values := u.Query()
	if values.Get(key) == "" {
		return ""
	}
	values.Del(key)
	u.RawQuery = values.Encode()
	return u.String()
}

func recommendationAction(id string) string { return "/recommendations/" + url.PathEscape(id) }
func recommendationListURL(id, origin string) string {
	path := "/events/" + url.PathEscape(id) + "/recommendations"
	if origin != "" && origin != "/" {
		path += "?" + url.Values{"return_to": {origin}}.Encode()
	}
	return path
}
func profileRecommendationNextURL(raw string, cursor *string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "/"
	}
	values := u.Query()
	if cursor != nil {
		values.Set("recommendation_cursor", *cursor)
	}
	u.RawQuery = values.Encode()
	return u.String()
}
func isCommunityURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Path == "/community" || u.Path == "/community/discussions")
}
func isHappeningNowURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Path == "/happening-now"
}
func isProfileURL(raw string) bool {
	u, err := url.Parse(raw)
	// The owner's own profile, /me, returns its recent public activity there.
	return err == nil && (strings.HasPrefix(u.Path, "/users/") || raw == "/me")
}
func recommendationCountLabel(count int) string {
	if count == 1 {
		return "recommendation"
	}
	return "recommendations"
}

// CommunityFilterBar is the shared compact filter form for Community lists.
type CommunityFilterBar struct {
	Action, Prefix, Label     string
	City, Country, CategoryID string
	Categories                []models.Category
	// ShowConnections offers the signed-in "Your events" choice; Mine is
	// that choice selected.
	ShowConnections, Mine bool
}

func (f CommunityFilterBar) hasCategory() bool {
	for _, category := range f.Categories {
		if category.ID == f.CategoryID {
			return true
		}
	}
	return false
}

func (f CommunityFilterBar) summary() string {
	parts := make([]string, 0, 3)
	if location := strings.Trim(strings.Join([]string{f.City, f.Country}, ", "), ", "); location != "" {
		parts = append(parts, location)
	}
	if f.CategoryID != "" && f.CategoryID != "all" {
		categoryName := f.CategoryID
		for _, category := range f.Categories {
			if category.ID == f.CategoryID {
				categoryName = category.Name
				break
			}
		}
		parts = append(parts, categoryName)
	}
	if f.Mine {
		parts = append(parts, "Your events")
	}
	if len(parts) == 0 {
		return "All events"
	}
	return strings.Join(parts, " · ")
}

// initials draws a profile's avatar letters from its first and last words.
func initials(name string) string {
	words := strings.Fields(name)
	if len(words) == 0 {
		return ""
	}
	letter := func(word string) string { r, _ := utf8.DecodeRuneInString(word); return string(unicode.ToUpper(r)) }
	if len(words) == 1 {
		return letter(words[0])
	}
	return letter(words[0]) + letter(words[len(words)-1])
}
func returnOrigin(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "/"
	}
	if strings.HasPrefix(u.Path, "/events/") {
		if origin := u.Query().Get("return_to"); origin != "" {
			return origin
		}
		return "/"
	}
	values := u.Query()
	values.Del("selected_event")
	values.Del("section")
	values.Del("selected_thread")
	values.Del("reply_to")
	values.Del("discussion_cursor")
	values.Del("discussion_post")
	values.Del("discussion_from")
	values.Del("recommend")
	u.RawQuery = values.Encode()
	return u.String()
}

type SavedPage struct {
	List      saved.List
	Saves     SaveView
	Interests InterestView
	ReturnURL string
	Error     string
}

func (page SavedPage) nextURL() string {
	u, _ := url.Parse(page.ReturnURL)
	values := u.Query()
	if page.List.NextCursor != nil {
		values.Set("cursor", *page.List.NextCursor)
	}
	return "/saved?" + values.Encode()
}
func saveAction(id string) string { return "/saved/" + url.PathEscape(id) }
func signInURL(returnURL string) string {
	return "/auth/sign-in?return_to=" + url.QueryEscape(returnURL)
}

// saveSignInURL asks sign-in to complete the Save for the event it returns to.
func saveSignInURL(returnURL string) string { return signInURL(returnURL) + "&intent=save" }

// Signing in resumes the event, not just the collection containing its control.
// Preserve an already selected section/thread; a different row starts at Overview.
func EventSignInReturn(id, returnURL string) string {
	u, err := url.Parse(returnURL)
	if err != nil {
		return eventURL(id, "overview", "/")
	}
	if u.Path == "/" {
		if u.Query().Get("selected_event") == id {
			return returnURL
		}
		return SelectionURL(returnOrigin(returnURL), id, "overview")
	}
	if strings.HasPrefix(u.Path, "/events/") {
		return returnURL
	}
	return eventURL(id, "overview", returnURL)
}

func recommendationSignInReturn(id, returnURL string) string {
	u, err := url.Parse(EventSignInReturn(id, returnURL))
	if err != nil {
		return returnURL
	}
	values := u.Query()
	values.Set("section", "community")
	values.Del("selected_thread")
	values.Del("reply_to")
	values.Del("discussion_cursor")
	values.Del("discussion_post")
	values.Del("discussion_from")
	if index := strings.Index(u.Path, "/discussions/"); index >= 0 {
		u.Path = u.Path[:index]
		values.Del("cursor")
		values.Del("limit")
		values.Del("post_id")
	}
	values.Set("recommend", "true")
	u.RawQuery = values.Encode()
	return u.String()
}
func saveVerb(isSaved bool) string {
	if isSaved {
		return "remove"
	}
	return "save"
}

// saveLabel names the Save action for its accessible name.
func saveLabel(isSaved bool) string {
	if isSaved {
		return "Remove from Saved"
	}
	return "Save"
}

// saveText is the button's short visible label: the state (Saved) where the
// event is shown for other reasons, and the action (Remove) in Saved itself,
// where pressing it takes the event off the list. The accessible name always
// says the action and contains this text.
func saveText(isSaved bool, returnURL string) string {
	switch {
	case !isSaved:
		return "Save"
	case isSavedURL(returnURL):
		return "Remove"
	}
	return "Saved"
}

// rowInterest is the Interested control a result row adds after Tickets and
// Save, only on the Interests collection.
func rowInterest(event models.Event, returnURL, actionReturnURL string, interests InterestView) templ.Component {
	if !isInterestsURL(returnURL) {
		return nil
	}
	return InterestControl(event.ID, event.Name, interests, actionReturnURL)
}

func isSavedURL(raw string) bool { u, err := url.Parse(raw); return err == nil && u.Path == "/saved" }

type InterestView struct {
	Enabled, SignedIn              bool
	CSRF, Error, DefaultVisibility string
	States                         map[string]interests.State
	ShowCollectionStages           bool
}

func (v InterestView) visibility(id string) string {
	if state := v.States[id]; state.Interested {
		return state.Visibility
	}
	if v.DefaultVisibility == "public" {
		return "public"
	}
	return "private"
}
func interestLabel(visibility string) string {
	if visibility == "public" {
		return "Public"
	}
	return "Private"
}

func interestButtonText(view InterestView, id, returnURL string) string {
	if isInterestsURL(returnURL) && view.States[id].Interested {
		return "Remove interest · " + interestLabel(view.visibility(id))
	}
	if l := stageLabel(view.States[id].Stage); l != "" {
		return l + " · " + interestLabel(view.visibility(id))
	}
	return "Interested · " + interestLabel(view.visibility(id))
}
func interestVerb(selected bool) string {
	if selected {
		return "remove"
	}
	return "set"
}
func interestActionLabel(selected bool) string {
	if selected {
		return "Remove"
	}
	return "Mark"
}
func interestCountLabel(count int) string {
	if count == 1 {
		return "person interested"
	}
	return "people interested"
}
func interestAction(id string) string { return "/interests/" + url.PathEscape(id) }
func participantsURL(id, origin string) string {
	path := "/events/" + url.PathEscape(id) + "/interested-users"
	if origin != "" && origin != "/" {
		path += "?" + url.Values{"return_to": {origin}}.Encode()
	}
	return path
}
func isInterestsURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Path == "/me/interests"
}
func CollectionNextURL(raw string, cursor *string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return "/"
	}
	values := u.Query()
	if cursor != nil {
		values.Set("cursor", *cursor)
	}
	values.Del("saved")
	u.RawQuery = values.Encode()
	return u.String()
}

func hasCollectionCursor(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Query().Get("cursor") != ""
}

type InterestCollectionPage struct {
	List                    interests.List
	Saves                   SaveView
	Interests               InterestView
	ReturnURL, Stage, Error string
	InvalidQuery            bool
}

func interestStageURL(stage string) string {
	if stage == "" {
		return "/me/interests"
	}
	return "/me/interests?stage=" + url.QueryEscape(stage)
}

func interestStageFilterURL(stage string) string {
	return interestStageURL(stage) + "#" + interestStageAnchor(stage)
}

func interestCollectionLandingURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Path != "/me/interests" {
		return raw
	}
	stage := u.Query().Get("stage")
	if stage == "" || interests.Stage(stage) == nil {
		u.Fragment = interestStageAnchor(stage)
	}
	return u.String()
}

func interestStageAnchor(stage string) string {
	if stage == "" {
		stage = "all"
	}
	return "interest-stage-" + stage
}

func (p InterestCollectionPage) events() []models.Event {
	items := make([]models.Event, 0, len(p.List.Items))
	for _, item := range p.List.Items {
		event := item.Event
		event.Meta = &item.Meta
		items = append(items, event)
	}
	return items
}
func SelectionURL(returnURL, id, section string) string {
	u, err := url.Parse(returnURL)
	if err != nil || u.Path != "/" {
		return returnURL
	}
	values := u.Query()
	values.Set("selected_event", id)
	if section != "overview" {
		values.Set("section", section)
	} else {
		values.Del("section")
	}
	u.RawQuery = values.Encode()
	return u.String()
}

func eventPageTitle(page EventPage) string {
	if page.Error != "" {
		return "Event unavailable"
	}
	return page.Detail.Item.Name
}

func activityCount(count int, singular, plural string) string {
	if count == 1 {
		return "1 " + singular
	}
	return fmt.Sprintf("%d %s", count, plural)
}

func eventURL(id, section, returnURL string) string {
	values := url.Values{}
	if returnURL != "" && returnURL != "/" {
		values.Set("return_to", returnURL)
	}
	if section != "" && section != "overview" {
		values.Set("section", section)
	}
	path := "/events/" + url.PathEscape(id)
	if len(values) > 0 {
		path += "?" + values.Encode()
	}
	return path
}

func sectionURL(page EventPage, section string) string {
	return eventURL(page.Detail.Item.ID, section, page.ReturnURL)
}

// EventActionURL uses only the validated return context and selected section.
func EventActionURL(page EventPage) string {
	return sectionURL(page, page.Section)
}

// transitionStyle names an event's artwork or title so cross-document view
// transitions can carry it between rows, the context panel and the event page.
// Provider IDs are escaped into a valid CSS identifier.
func transitionStyle(part, id string) templ.SafeCSS {
	if id == "" {
		return ""
	}
	var name strings.Builder
	name.WriteString("event-" + part + "-")
	for _, r := range id {
		if r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			name.WriteRune(r)
		} else {
			fmt.Fprintf(&name, "_%x", r)
		}
	}
	return templ.SafeCSS("view-transition-name:" + name.String())
}

// tintStyle carries the stored artwork colour into the event header. Only a
// strict #rrggbb value is emitted; anything else keeps the brand fallback.
// artStyle names the artwork for view transitions and gives its fallback a
// colour of its own (--art-tint): the artwork's stored tint, or, for an event
// without artwork, a hue derived from its ID at the stored tints' fixed
// lightness and chroma, so placeholders differ but stay in the same family.
func artStyle(event models.Event) templ.SafeCSS {
	style := string(transitionStyle("art", event.ID))
	tint := fallbackTint(event)
	if tint == "" {
		return templ.SafeCSS(style)
	}
	if style != "" {
		style += ";"
	}
	return templ.SafeCSS(style + "--art-tint:" + tint)
}

func fallbackTint(event models.Event) string {
	if style := tintStyle(event); style != "" {
		return event.Tint
	}
	if event.ID == "" {
		return ""
	}
	hash := fnv.New32a()
	hash.Write([]byte(event.ID))
	// Finalize (murmur3 fmix32) so IDs differing in one character spread
	// across the whole palette rather than alternating.
	h := hash.Sum32()
	h ^= h >> 16
	h *= 0x85ebca6b
	h ^= h >> 13
	h *= 0xc2b2ae35
	h ^= h >> 16
	return fmt.Sprintf("oklch(0.66 0.08 %d)", fallbackHues[h%uint32(len(fallbackHues))])
}

// fallbackHues sit beside plum: plum, rose, amber, sage, teal, indigo, orchid.
var fallbackHues = []int{337, 12, 65, 150, 200, 265, 305}

func tintStyle(event models.Event) templ.SafeCSS {
	t := event.Tint
	if len(t) != 7 || t[0] != '#' {
		return ""
	}
	for _, r := range t[1:] {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return ""
		}
	}
	return templ.SafeCSS("--event-tint:" + t)
}

func datePart(start models.EventStart, format string) string {
	if start.LocalDate != nil && !start.DateTBA && !start.DateTBD {
		if date, err := time.Parse(time.DateOnly, *start.LocalDate); err == nil {
			return date.Format(format)
		}
	}
	if format == "Jan" {
		return "Date"
	}
	return "TBA"
}

func classificationLabel(event models.Event) string {
	return cmp.Or(eventCategory(event), "Category not listed")
}

func eventCategory(event models.Event) string {
	label := func(classification models.Classification) string {
		var names []string
		for _, item := range []*models.NamedID{classification.Segment, classification.Genre} {
			if item != nil && strings.TrimSpace(item.Name) != "" && !strings.EqualFold(item.Name, "Undefined") {
				names = append(names, item.Name)
			}
		}
		return strings.Join(names, " · ")
	}
	for _, classification := range event.Classifications {
		if classification.Primary && label(classification) != "" {
			return label(classification)
		}
	}
	for _, classification := range event.Classifications {
		if value := label(classification); value != "" {
			return value
		}
	}
	return ""
}

func eventIcon(event models.Event) string {
	for _, classification := range event.Classifications {
		if classification.Segment != nil && classification.Segment.Name == "Music" {
			return "music"
		}
	}
	return "ticket"
}

func dateRangeLabel(query discovery.Query) string {
	start, firstErr := time.Parse(time.DateOnly, query.StartDate)
	end, lastErr := time.Parse(time.DateOnly, query.EndDate)
	if firstErr != nil || lastErr != nil {
		return "Choose dates"
	}
	return start.Format("Jan 2") + " – " + end.Format("Jan 2, 2006")
}

func (page SearchPage) category() models.Category {
	for _, category := range page.Categories.Items {
		if category.ID == page.Filters.CategoryID {
			return category
		}
	}
	return models.Category{}
}

func categoryFilterLabel(page SearchPage) string {
	if page.Filters.CategoryID == "" {
		return "All categories"
	}
	category := page.category()
	name := category.Name
	if name == "" {
		name = page.Filters.CategoryID
	}
	for _, genre := range category.Genres {
		if genre.ID == page.Filters.GenreID {
			return name + " · " + genre.Name
		}
	}
	if page.Filters.GenreID != "" {
		return name + " · " + page.Filters.GenreID
	}
	return name
}

type dateChip struct {
	Label, Href string
	Current     bool
}

func dateChips(page SearchPage) []dateChip { return dateChipsAt(page, time.Now()) }

func searchResultsHeading(page SearchPage) string {
	for _, chip := range dateChips(page) {
		if chip.Current && page.Filters.City != "" {
			return chip.Label + " in " + placeName(page)
		}
	}
	return "Upcoming events"
}

// placeName is the searched place in a sentence: a metro reads as "the Los
// Angeles area", any other search as its city.
func placeName(page SearchPage) string {
	if m, ok := page.Filters.Metro(); ok && page.Areas {
		return "the " + m.Name
	}
	return page.Filters.City
}

// areaURL is this search widened to its metro, or narrowed to its city.
func areaURL(q discovery.Query, area string) string {
	return "/?" + q.WithArea(area).Values().Encode()
}

func clearSearchKeyword(page SearchPage) string {
	values := page.Filters.Values()
	values.Del("keyword")
	return "/?" + values.Encode()
}

// Chips are plain links to start_date/end_date URLs that keep the other
// filters. Only the first matching range is marked current.
func dateChipsAt(page SearchPage, now time.Time) []dateChip {
	chips := []dateChip{}
	matched := false
	for _, p := range discovery.DatePresets(searchToday(page.Events.Items, now)) {
		current := !matched && page.Filters.StartDate == p.StartDate && page.Filters.EndDate == p.EndDate
		matched = matched || current
		chips = append(chips, dateChip{Label: p.Label, Href: "/?" + page.Filters.WithDates(p.StartDate, p.EndDate).Values().Encode(), Current: current})
	}
	return chips
}

func chipCurrent(current bool) string {
	if current {
		return "true"
	}
	return "false"
}

// searchToday takes the calendar day in the browsed city's time zone, read
// from its events, so "Tonight" in Los Angeles is not the server's UTC date.
func searchToday(events []models.Event, now time.Time) time.Time {
	today, _ := discovery.EventsToday(events, now)
	return today
}

func cityLabel(page SearchPage) string {
	if _, ok := page.Filters.Metro(); ok && page.Areas {
		return placeName(page)
	}
	if page.Filters.Country != "" {
		return page.Filters.City + ", " + page.Filters.Country
	}
	return page.Filters.City
}

func nextURL(page SearchPage) string {
	values := page.Filters.Values()
	if page.Events.NextCursor != nil {
		values.Set("cursor", *page.Events.NextCursor)
	}
	return "/?" + values.Encode()
}

func resultsTitle(total int) string {
	if total == 1 {
		return "1 event"
	}
	return fmt.Sprintf("%d events", total)
}

func startLabel(start models.EventStart) string {
	date, ok := eventDay(start)
	if !ok {
		return "Event date to be announced"
	}
	return withTime(date.Format("Mon, Jan 2, 2006"), start)
}

// agendaStartLabel shortens a row's visible date under an agenda heading,
// which (with the date stub) already says when: the weekday inside a week,
// the day without the year inside a month. Undated rows keep startLabel.
func agendaStartLabel(start models.EventStart, kind string) string {
	date, ok := eventDay(start)
	if !ok {
		return ""
	}
	switch kind {
	case "day", "week":
		return withTime(date.Format("Monday"), start)
	case "later", "month":
		return withTime(date.Format("Mon, Jan 2"), start)
	}
	return ""
}

// runLabel describes the other listings a folded row stands for. The row's
// own date and time stay those of the listing it opens, so this says what
// else there is rather than restating a range.
func runLabel(run *models.Run) string {
	if run == nil || run.Count < 2 {
		return ""
	}
	var label string
	switch {
	case run.Days <= 1:
		more := run.Count - 1
		label = fmt.Sprintf("Also %d more %s that day", more, ternary(more == 1, "time", "times"))
		if run.LastTime != nil {
			if clock, err := time.Parse(time.TimeOnly, *run.LastTime); err == nil {
				label += ", until " + clock.Format("3:04 PM")
			}
		}
	case run.Count == run.Days:
		more := run.Days - 1
		label = fmt.Sprintf("Also on %d more %s", more, ternary(more == 1, "date", "dates"))
	default:
		label = fmt.Sprintf("%d times over %d days", run.Count, run.Days)
	}
	if run.Days > 1 {
		if last, err := time.Parse(time.DateOnly, run.LastDate); err == nil {
			label += ", through " + last.Format("Mon, Jan 2")
		}
	}
	if run.Changed > 0 {
		label += ". Some dates changed"
	}
	return label
}

// eventDatesShown is how many of an event's dates show before a disclosure.
const eventDatesShown = 10

// otherDateLabel is one listing in an event page's run.
func otherDateLabel(d models.EventDate) string {
	start := models.EventStart{LocalDate: &d.LocalDate, LocalTime: d.LocalTime, NoSpecificTime: d.LocalTime == nil}
	return startLabel(start)
}

func withTime(label string, start models.EventStart) string {
	if start.NoSpecificTime {
		return label
	}
	if clock, ok := eventClock(start); ok {
		return label + " · " + clock.Format("3:04 PM")
	}
	return label + " · Time to be announced"
}

func eventClock(start models.EventStart) (time.Time, bool) {
	if start.NoSpecificTime || start.TimeTBA || start.LocalTime == nil {
		return time.Time{}, false
	}
	clock, err := time.Parse(time.TimeOnly, *start.LocalTime)
	return clock, err == nil
}

// HTML supports a local date and time without a timezone offset. Never turn an
// unknown showtime into midnight, or present a UTC stamp as the venue's time.
func eventDateTime(start models.EventStart) string {
	date, ok := eventDay(start)
	if !ok {
		return ""
	}
	value := date.Format(time.DateOnly)
	if clock, ok := eventClock(start); ok {
		value += "T" + clock.Format(time.TimeOnly)
	}
	return value
}

func venueLabel(event models.Event) string {
	var place models.Place
	if len(event.Venues) > 0 {
		place = event.Venues[0].Place
	} else if event.Place != nil {
		place = *event.Place
	}
	var parts []string
	for _, value := range []string{place.Name, place.City, place.State, place.CountryCode} {
		if value != "" {
			parts = append(parts, value)
		}
	}
	if len(parts) == 0 {
		return "Venue to be announced"
	}
	return strings.Join(parts, " · ")
}

func artistsLabel(artists []models.Artist) string {
	names := make([]string, 0, len(artists))
	for _, artist := range artists {
		if artist.Name != "" {
			names = append(names, artist.Name)
		}
	}
	return strings.Join(names, ", ")
}

// featuringLabel omits performers already named by the event title, so rows and
// Overview don't repeat "Featuring X" beneath "X: The Tour".
func featuringLabel(event models.Event) string {
	title := strings.ToLower(event.Name)
	var rest []models.Artist
	for _, artist := range event.Artists {
		if name := strings.TrimSpace(artist.Name); name != "" && !strings.Contains(title, strings.ToLower(name)) {
			rest = append(rest, artist)
		}
	}
	return artistsLabel(rest)
}

func statusLabel(status string) string {
	switch status {
	case "onsale":
		return "On sale"
	case "offsale":
		return "Off sale"
	case "soldout", "sold_out":
		return "Sold out"
	case "canceled", "cancelled":
		return "Canceled"
	case "postponed":
		return "Postponed"
	case "rescheduled":
		return "Rescheduled"
	default:
		return "Sale status unknown"
	}
}

func priceLabel(prices []models.PriceRange) string {
	for _, price := range prices {
		if price.Min != nil && price.Currency != "" {
			label := price.Currency + " " + *price.Min
			if price.Max != nil && *price.Max != *price.Min {
				label += " - " + *price.Max
			}
			return label
		}
	}
	return "Price not listed"
}

// fromPriceLabel is the lowest known price, as a card's lead fact. Provider
// ranges arrive in any order, so minima are compared numerically within the
// first priced currency. It is a fixed price ("USD 25.00") only when that
// currency has one range with equal bounds; otherwise "From USD 25.00". It is
// empty when unknown (the card keeps priceLabel's explicit "Price not listed").
func fromPriceLabel(prices []models.PriceRange) string {
	currency, lowest, lowestValue, ranges, fixed := "", "", 0.0, 0, false
	for _, price := range prices {
		if price.Min == nil || price.Currency == "" || currency != "" && price.Currency != currency {
			continue
		}
		value, err := strconv.ParseFloat(*price.Min, 64)
		if err != nil {
			continue
		}
		currency, ranges = price.Currency, ranges+1
		if lowest == "" || value < lowestValue {
			lowest, lowestValue = *price.Min, value
		}
		fixed = price.Max != nil && *price.Max == *price.Min
	}
	switch {
	case lowest == "":
		return ""
	case ranges == 1 && fixed:
		return currency + " " + lowest
	}
	return "From " + currency + " " + lowest
}

func cardPrice(prices []models.PriceRange, budget bool) string {
	if !budget {
		return fromPriceLabel(prices)
	}
	if amount := models.MinimumUSD(prices); amount != nil {
		return "From USD " + *amount
	}
	return "USD price unknown"
}

func saleLabel(event models.Event) string {
	if event.PublicSale.Start == nil || event.PublicSale.StartTBD {
		return ""
	}
	date := event.PublicSale.Start.UTC()
	if event.Start.Timezone != nil {
		if zone, ok := discovery.LoadZone(*event.Start.Timezone); ok {
			date = date.In(zone)
		}
	}
	return "Public sale: " + date.Format("Jan 2, 2006, 3:04 PM MST")
}

func eventSaleTiming(event models.Event) string {
	days, ok := discovery.SaleLeadDays(event.Start, event.PublicSale)
	if !ok || saleWithdrawn(event.Status) {
		return ""
	}
	label := strings.TrimPrefix(saleLabel(event), "Public sale: ")
	switch days {
	case 0:
		return label + " (event day)"
	case 1:
		return label + " (1 day before the event)"
	default:
		return fmt.Sprintf("%s (%d days before the event)", label, days)
	}
}

// upcomingSaleLabel names a public sale that is still ahead, even when the
// provider already reports a presale as on sale. A canceled or postponed
// event has no sale to wait for. Past sale times live in pastSaleLabel.
func upcomingSaleLabel(event models.Event, now time.Time) string {
	if event.PublicSale.Start == nil || !event.PublicSale.Start.After(now) || saleWithdrawn(event.Status) {
		return ""
	}
	return strings.Replace(saleLabel(event), "Public sale: ", "Public sale starts ", 1)
}

// pastSaleLabel keeps a public sale that already started for the event's
// source and history, out of the identity facts.
func pastSaleLabel(event models.Event, now time.Time) string {
	if event.PublicSale.Start == nil || event.PublicSale.Start.After(now) {
		return ""
	}
	return strings.Replace(saleLabel(event), "Public sale: ", "Public sale started ", 1)
}

func saleWithdrawn(status string) bool {
	switch status {
	case "canceled", "cancelled", "postponed":
		return true
	}
	return false
}

func ticketReviewLabel(status string, stale bool) string {
	switch {
	case saleWithdrawn(status):
		return "Check event updates"
	case stale || status == "rescheduled":
		return "Verify ticket details"
	default:
		return ""
	}
}

func freshnessLabel(at time.Time) string { return at.UTC().Format("Jan 2, 15:04 UTC") }

// artSlot names where event artwork is drawn, so its sizes hint describes the
// widths that frame actually covers.
type artSlot int

const (
	artResult     artSlot = iota // result rows and cards
	artThumb                     // fixed 5.5rem squares (Happening Now)
	artCollection                // stacked art, 8rem squares or community cards
	artDetail                    // preview banner
	artHeader                    // compact artwork beside the full event heading
	artLead                      // Discover's Up next card: full width in lists, half the card grid
)

// artBand is one viewport range of a slot: the frame's inline size, in rem or
// vw, and its aspect ratio. maxWidth is empty for the widest range.
type artBand struct {
	maxWidth string
	size     float64
	vw       bool
	aspect   float64
}

// Bands follow the app.css layouts at the default text size: results stack
// below an 18rem container, keep a 5.5rem thumbnail to 26rem, a thumbnail of at
// most 11rem to 48rem and become cards beyond; viewport bounds add the page
// gutters. Hints may round up but never down, so artwork stays sharp.
var artBands = map[artSlot][]artBand{
	artResult: {
		{"20rem", 100, true, 16.0 / 9},
		{"28.5rem", 5.5, false, 1},
		{"51rem", 11, false, 1},
		{"", 26, false, 16.0 / 9},
	},
	artThumb:      {{"", 5.5, false, 1}},
	artCollection: {{"42rem", 100, true, 16.0 / 9}, {"", 30, false, 16.0 / 9}},
	artDetail:     {{"62rem", 100, true, 2}, {"", 50, false, 2}},
	artHeader:     {{"42rem", 100, true, 2}, {"", 14, false, 2}},
	// Stacked full width up to 48rem results (about 51rem of viewport), then
	// the start of a full-row card, at most about 55% of a 120rem workspace.
	artLead: {{"51rem", 100, true, 16.0 / 9}, {"", 40, false, 16.0 / 9}},
}

type eventArt struct{ Src, SrcSet, Sizes string }

// artFor picks one crop of the artwork and lists its renditions, so the
// browser can download the smallest that covers the frame and switching
// between them never reframes the picture. Small frames prefer the tallest
// crop and the detail banner the widest, since those waste the fewest pixels;
// a crop needs two renditions to offer a choice.
func artFor(images []models.Image, slot artSlot) eventArt {
	// Wide frames (the event banner and Discover's lead card) prefer the
	// widest crop and a larger fallback.
	wide := slot == artDetail || slot == artLead || slot == artHeader
	target := 480
	if wide && slot != artHeader {
		target = 1000
	}
	crops := map[string][]models.Image{}
	var order []string
	for _, image := range images {
		if image.URL == "" {
			continue
		}
		if _, ok := crops[image.Ratio]; !ok {
			order = append(order, image.Ratio)
		}
		crops[image.Ratio] = append(crops[image.Ratio], image)
	}
	var chosen []models.Image
	aspect := 0.0
	for _, ratio := range order {
		crop := renditions(crops[ratio])
		if len(crop) < 2 {
			continue
		}
		a := cropAspect(crop)
		if chosen == nil || (wide && a > aspect) || (!wide && a < aspect) {
			chosen, aspect = crop, a
		}
	}
	if chosen == nil {
		if src := closestImage(images, target); src.URL != "" {
			return eventArt{Src: src.URL}
		}
		return eventArt{}
	}
	sources := make([]string, len(chosen))
	for i, image := range chosen {
		sources[i] = fmt.Sprintf("%s %dw", image.URL, image.Width)
	}
	return eventArt{
		Src:    closestImage(chosen, target).URL,
		SrcSet: strings.Join(sources, ", "),
		Sizes:  artSizes(artBands[slot], aspect),
	}
}

// renditions orders a crop by width, one image per width.
func renditions(images []models.Image) []models.Image {
	var out []models.Image
	for _, image := range images {
		if image.Width <= 0 || slices.ContainsFunc(out, func(seen models.Image) bool { return seen.Width == image.Width }) {
			continue
		}
		out = append(out, image)
	}
	slices.SortFunc(out, func(a, b models.Image) int { return a.Width - b.Width })
	return out
}

func cropAspect(crop []models.Image) float64 {
	if a, b, ok := strings.Cut(crop[0].Ratio, "_"); ok {
		w, errW := strconv.ParseFloat(a, 64)
		h, errH := strconv.ParseFloat(b, 64)
		if errW == nil && errH == nil && w > 0 && h > 0 {
			return w / h
		}
	}
	for _, image := range crop {
		if image.Height > 0 {
			return float64(image.Width) / float64(image.Height)
		}
	}
	return 16.0 / 9
}

// artSizes gives each band the width a covering (object-fit: cover) image
// needs: a crop wider than its frame is scaled to the frame's height.
func artSizes(bands []artBand, aspect float64) string {
	parts := make([]string, len(bands))
	for i, band := range bands {
		// Round up to a tenth, ignoring floating-point noise.
		width := math.Ceil(band.size*max(1, aspect/band.aspect)*10-1e-9) / 10
		unit := "rem"
		if band.vw {
			unit = "vw"
		}
		parts[i] = strconv.FormatFloat(width, 'f', -1, 64) + unit
		if band.maxWidth != "" {
			parts[i] = "(max-width: " + band.maxWidth + ") " + parts[i]
		}
	}
	return strings.Join(parts, ", ")
}

func closestImage(images []models.Image, width int) models.Image {
	var best models.Image
	distance := int(^uint(0) >> 1)
	for _, image := range images {
		diff := image.Width - width
		if diff < 0 {
			diff = -diff
		}
		if image.URL != "" && diff < distance {
			best, distance = image, diff
		}
	}
	return best
}

func eventPlace(event models.Event) models.Place {
	if len(event.Venues) > 0 {
		return event.Venues[0].Place
	}
	if event.Place != nil {
		return *event.Place
	}
	return models.Place{}
}

// mapsURL opens the venue in Google Maps' universal search link, which Android
// hands to its Maps app and every other browser serves on the web. app.js sends
// iPhone and iPad taps to Apple Maps instead, from the same query.
func mapsURL(event models.Event) string {
	return "https://www.google.com/maps/search/?api=1&query=" + url.QueryEscape(mapsQuery(event))
}

func mapsQuery(event models.Event) string {
	place := eventPlace(event)
	var parts []string
	for _, value := range []string{place.Name, place.Address, place.City, place.State, place.PostalCode, place.CountryCode} {
		if value = strings.TrimSpace(value); value != "" {
			parts = append(parts, value)
		}
	}
	return strings.Join(parts, ", ")
}

// calendarURL is the event's public iCalendar file (internal/api/calendar.go).
func calendarURL(id string) string { return "/api/v1/events/" + url.PathEscape(id) + "/calendar.ics" }

// shareURL is the event's canonical path, without the reader's return context.
func shareURL(id string) string { return eventURL(id, "overview", "/") }

// noticeBullet matches the provider's inline " - " bullets, including one that
// opens the notice or a line.
var noticeBullet = regexp.MustCompile(`(?:^|\s)-\s+`)

// noticeList splits a provider "Before you go" notice written as inline
// " - " bullets into an optional lead-in and its items. It only changes the
// display: prose with a stray dash (for example "7pm - 11pm") stays a paragraph
// unless it has two or more items after an empty or sentence-ending lead-in.
func noticeList(text string) (string, []string) {
	parts := noticeBullet.Split(strings.TrimSpace(text), -1)
	if len(parts) < 3 {
		return "", nil
	}
	intro := strings.TrimSpace(parts[0])
	if intro != "" && !strings.ContainsAny(intro[len(intro)-1:], ":.!?") {
		return "", nil
	}
	var items []string
	for _, part := range parts[1:] {
		if part = strings.TrimSpace(part); part != "" {
			items = append(items, part)
		}
	}
	if len(items) < 2 {
		return "", nil
	}
	return intro, items
}

func hasGenre(genres []models.Genre, id string) bool {
	for _, genre := range genres {
		if genre.ID == id {
			return true
		}
	}
	return false
}

// viaLabel is "via Name (host)", or "via Name" for API clients without a host.
func viaLabel(item recommendations.Item) string { return viaText(item.Via, item.ViaHost) }

// postViaLabel names the app whose draft the person published as this post.
func postViaLabel(post discussions.Post) string { return viaText(post.Via, post.ViaHost) }

// viaText is the public attribution label: the app's own name, then its
// verified host when there is one.
func viaText(via, host string) string {
	if host == "" {
		return "via " + via
	}
	return "via " + via + " (" + host + ")"
}

// anyStale reports whether any community event shows last-known details, so
// the list explains them once.
func anyStale(feed recommendations.Feed) bool {
	for _, group := range feed.Items {
		if group.Meta.Stale {
			return true
		}
	}
	return false
}

// scopeDates shows a Radar date range ("2026-11-19", "2027-02-16") as
// "Nov 19, 2026 – Feb 16, 2027", leaving unparseable values as they came.
// radarPlace names where Radar looks: the city's metro area when it has one.
func radarPlace(scope radar.Scope) string {
	if scope.Area != "" {
		return scope.Area + " (around " + scope.City + "), " + scope.Country
	}
	return scope.City + ", " + scope.Country
}

func scopeDates(start, end string) string {
	label := func(raw string) string {
		if day, err := time.Parse("2006-01-02", raw); err == nil {
			return day.Format("Jan 2, 2006")
		}
		return raw
	}
	return label(start) + " – " + label(end)
}
