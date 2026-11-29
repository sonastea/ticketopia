// Package picks owns pick swaps: one person sends one friend one show with a
// sentence about why they might like it. A pick travels as a private link the
// sender shares however they like; the first other signed-in account to react
// becomes its recipient, and from then on only the two of them see it. The
// recipient reacts with a fixed choice (never free text) and can send one
// pick back in the same thread. This is not messaging: there is no inbox
// between people, no replies, and nothing is public.
package picks

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/saved"
)

var (
	// ErrNotFound is a pick that doesn't exist or that the viewer can't see:
	// someone else's, or one claimed by another account. It never says which.
	ErrNotFound = errors.New("pick not found")
	// ErrClosed is a pick link that was withdrawn, has expired or was hidden
	// by moderators before anyone reacted.
	ErrClosed      = errors.New("pick closed")
	ErrUnavailable = errors.New("picks unavailable")
	// ErrDailyLimit and ErrOpenLimit bound how many picks an account sends.
	ErrDailyLimit = errors.New("daily pick limit reached")
	ErrOpenLimit  = errors.New("open pick limit reached")
	// ErrPickedBack is a second pick back to the same pick.
	ErrPickedBack = errors.New("already picked back")
)

const (
	MaxReason = 280
	// DailyLimit is how many picks (links and picks back) an account sends
	// in any 24 hours; OpenLimit how many can wait for a reaction at once.
	DailyLimit = 10
	OpenLimit  = 5
	// Lifetime is how long an unclaimed link can be opened and claimed.
	Lifetime = 30 * 24 * time.Hour
)

// Reactions are the only responses: no free text.
const (
	ReactionSaved    = "saved"
	ReactionNotForMe = "not_for_me"
	ReactionWent     = "went"
)

// Roles and statuses as the viewer sees them.
const (
	RoleSender    = "sender"
	RoleRecipient = "recipient"
	// RoleViewer is a signed-in person holding an unclaimed link.
	RoleViewer = "viewer"

	StatusOpen      = "open"
	StatusReacted   = "reacted"
	StatusWithdrawn = "withdrawn"
	StatusExpired   = "expired"
	StatusHidden    = "hidden"
)

// Pick is one pick as its viewer sees it. A withheld reason (withdrawn, or
// hidden by moderators) is empty for the recipient, and Withheld says why.
type Pick struct {
	ID       string       `json:"id"`
	Event    models.Event `json:"event"`
	Reason   string       `json:"reason"`
	Withheld string       `json:"withheld,omitempty"`
	// From is the sender's live-activity first name, else display name; To
	// is the recipient's, once someone reacted. Nothing else about either.
	From      string     `json:"from"`
	To        string     `json:"to,omitempty"`
	Role      string     `json:"role"`
	ThreadID  string     `json:"thread_id"`
	ReplyTo   string     `json:"reply_to,omitempty"`
	PickBack  string     `json:"pick_back,omitempty"`
	Reaction  string     `json:"reaction,omitempty"`
	ReactedAt *time.Time `json:"reacted_at,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	ExpiresAt time.Time  `json:"expires_at"`
	Status    string     `json:"status"`
	// Link says whether the pick travels as a link (picks back don't).
	Link        bool `json:"link"`
	CanReact    bool `json:"can_react"`
	CanPickBack bool `json:"can_pick_back"`
	CanWithdraw bool `json:"can_withdraw"`
	CanReport   bool `json:"can_report"`
}

// Created is a new pick; LinkURL is its private link, returned only once.
type Created struct {
	Pick    Pick   `json:"pick"`
	LinkURL string `json:"link_url,omitempty"`
}

// Thread is a pick with every pick in its thread the viewer took part in,
// oldest first.
type Thread struct {
	Pick  Pick   `json:"pick"`
	Picks []Pick `json:"picks"`
}

type Page struct {
	Items      []Pick  `json:"items"`
	NextCursor *string `json:"next_cursor"`
}

// Record is a stored pick with its people, before the viewer's rules apply.
type Record struct {
	ID, SenderID, RecipientID, EventID, Reason, ThreadID, ReplyTo, PickBack string
	SenderName, RecipientName                                               string
	Event                                                                   models.Event
	Linked                                                                  bool
	Reaction                                                                string
	ReactedAt                                                               *time.Time
	CreatedAt, ExpiresAt                                                    time.Time
	RevokedAt, HiddenAt                                                     *time.Time
}

type Query struct {
	Box   string
	Limit int
	At    time.Time
	After string
}

// Repository stores picks. Create enforces the limits under the sender's
// row lock; React claims an unclaimed pick for the viewer when linkHash
// matches, in one statement, so two people can't both claim it.
type Repository interface {
	Create(ctx context.Context, owner string, detail models.EventDetail, reason string, linkHash []byte, replyTo string, now time.Time) (Record, error)
	Get(ctx context.Context, id string) (Record, error)
	ByLink(ctx context.Context, linkHash []byte) (Record, error)
	Thread(ctx context.Context, viewer, thread string) ([]Record, error)
	List(ctx context.Context, owner string, q Query) ([]Record, error)
	React(ctx context.Context, viewer, id string, linkHash []byte, reaction string, now time.Time) (Record, error)
	Withdraw(ctx context.Context, owner, id string, now time.Time) error
}

// Details resolves an event for a new pick, as saves and recommendations do.
type Details interface {
	Detail(ctx context.Context, id string) (models.EventDetail, error)
}

// Saver saves the event for a recipient who reacts "Saved it".
type Saver interface {
	Save(ctx context.Context, owner, id string) (saved.Item, bool, error)
}

type Service struct {
	repo    Repository
	details Details
	saver   Saver
	base    func() string
	now     func() time.Time
}

// New builds the service. base returns the site's absolute origin for links.
func New(repo Repository, details Details, saver Saver, base func() string) *Service {
	return &Service{repo, details, saver, base, func() time.Time { return time.Now().UTC() }}
}

func (s *Service) WithClock(now func() time.Time) *Service { s.now = now; return s }

func invalid(field, message string) error {
	return &accounts.ValidationError{Field: field, Message: message}
}

// Reason checks a pick's reason: plain text, 1 to 280 characters.
func Reason(value string) (string, error) {
	if !utf8.ValidString(value) || strings.ContainsFunc(value, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' }) {
		return "", invalid("reason", "use plain text up to 280 characters")
	}
	value = strings.Join(strings.Fields(value), " ")
	switch n := utf8.RuneCountInString(value); {
	case n == 0:
		return "", invalid("reason", "say in one sentence why they might like this show")
	case n > MaxReason:
		return "", invalid("reason", "use up to 280 characters (this is "+strconv.Itoa(n)+")")
	}
	return value, nil
}

// Reaction checks a reaction choice.
func Reaction(value string) error {
	switch value {
	case ReactionSaved, ReactionNotForMe, ReactionWent:
		return nil
	}
	return invalid("reaction", "choose saved, not_for_me or went")
}

// ID checks a pick ID.
func ID(id string) error {
	if !accounts.ValidID(id) {
		return invalid("pick_id", "use a pick ID from your picks")
	}
	return nil
}

var tokenPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// Token extracts a link token from a token, a /p/{token} path or a full
// link URL.
func Token(link string) (string, error) {
	link = strings.TrimSpace(link)
	if u, err := url.Parse(link); err == nil && strings.Contains(link, "/") {
		link = strings.TrimSuffix(u.Path, "/")
		link = link[strings.LastIndex(link, "/")+1:]
	}
	if !tokenPattern.MatchString(link) {
		return "", invalid("link", "use the pick link exactly as it was shared")
	}
	return link, nil
}

// Hash is the stored form of a link token.
func Hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

func newToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// LinkPath is a link token's page.
func LinkPath(token string) string { return "/p/" + token }

// Create sends a new pick of an event with a reason: as a private link, or,
// with replyTo, as a pick back to the person who sent replyTo.
func (s *Service) Create(ctx context.Context, owner, eventID, reason, replyTo string) (Created, error) {
	if !accounts.ValidID(owner) {
		return Created{}, accounts.ErrUnauthenticated
	}
	if err := saved.ValidateID(eventID); err != nil {
		return Created{}, err
	}
	reason, err := Reason(reason)
	if err != nil {
		return Created{}, err
	}
	if replyTo != "" {
		if err := ID(replyTo); err != nil {
			return Created{}, invalid("reply_to", "use the ID of a pick sent to you")
		}
	}
	if s.repo == nil || s.details == nil {
		return Created{}, ErrUnavailable
	}
	detail, err := s.details.Detail(ctx, eventID)
	if err != nil {
		return Created{}, err
	}
	if detail.Item.ID != eventID {
		return Created{}, ErrUnavailable
	}
	var token string
	var hash []byte
	if replyTo == "" {
		token = newToken()
		hash = Hash(token)
	}
	now := s.now()
	r, err := s.repo.Create(ctx, owner, detail, reason, hash, replyTo, now)
	if err != nil {
		return Created{}, err
	}
	c := Created{Pick: view(r, owner, now)}
	if token != "" {
		c.LinkURL = strings.TrimRight(s.base(), "/") + LinkPath(token)
	}
	return c, nil
}

// Open shows a pick from its link: to its sender, its recipient, or, while
// nobody has reacted, any other signed-in person.
func (s *Service) Open(ctx context.Context, viewer, link string) (Pick, error) {
	if !accounts.ValidID(viewer) {
		return Pick{}, accounts.ErrUnauthenticated
	}
	token, err := Token(link)
	if err != nil {
		return Pick{}, err
	}
	if s.repo == nil {
		return Pick{}, ErrUnavailable
	}
	r, err := s.repo.ByLink(ctx, Hash(token))
	if err != nil {
		return Pick{}, err
	}
	return s.visible(r, viewer)
}

// visible applies who may see a pick: its sender and recipient always (a
// withdrawn or hidden reason is withheld from the recipient), anyone else
// only an open link nobody has reacted to.
func (s *Service) visible(r Record, viewer string) (Pick, error) {
	now := s.now()
	switch {
	case viewer == r.SenderID, viewer == r.RecipientID:
		return view(r, viewer, now), nil
	case r.RecipientID != "":
		return Pick{}, ErrNotFound
	case !r.Linked:
		return Pick{}, ErrNotFound
	case r.RevokedAt != nil || r.HiddenAt != nil || !now.Before(r.ExpiresAt):
		return Pick{}, ErrClosed
	}
	return view(r, viewer, now), nil
}

// Get shows a pick the viewer sent or received, with its thread.
func (s *Service) Get(ctx context.Context, viewer, id string) (Thread, error) {
	if !accounts.ValidID(viewer) {
		return Thread{}, accounts.ErrUnauthenticated
	}
	if err := ID(id); err != nil {
		return Thread{}, err
	}
	if s.repo == nil {
		return Thread{}, ErrUnavailable
	}
	r, err := s.repo.Get(ctx, id)
	if err != nil {
		return Thread{}, err
	}
	if viewer != r.SenderID && viewer != r.RecipientID {
		return Thread{}, ErrNotFound
	}
	records, err := s.repo.Thread(ctx, viewer, r.ThreadID)
	if err != nil {
		return Thread{}, err
	}
	now := s.now()
	t := Thread{Pick: view(r, viewer, now), Picks: []Pick{}}
	for _, x := range records {
		t.Picks = append(t.Picks, view(x, viewer, now))
	}
	return t, nil
}

// ParseQuery reads box (sent or received), limit and cursor.
func ParseQuery(values url.Values, owner string) (Query, error) {
	q := Query{Box: "received", Limit: 20}
	for k, v := range values {
		if len(v) != 1 || (k != "box" && k != "limit" && k != "cursor") {
			return q, invalid(k, "use one value for box, limit or cursor")
		}
	}
	if v := values.Get("box"); v != "" {
		if v != "sent" && v != "received" {
			return q, invalid("box", "choose sent or received")
		}
		q.Box = v
	}
	if v, ok := values["limit"]; ok {
		n, err := strconv.Atoi(v[0])
		if err != nil || n < 1 || n > 100 {
			return q, invalid("limit", "use an integer from 1 to 100")
		}
		q.Limit = n
	}
	if v, ok := values["cursor"]; ok {
		at, id, ok := decodeCursor(v[0], owner+":"+q.Box)
		if !ok {
			return q, invalid("cursor", "use next_cursor from the same list")
		}
		q.At, q.After = at, id
	}
	return q, nil
}

func encodeCursor(scope string, at time.Time, id string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(scope + "|" + at.UTC().Format(time.RFC3339Nano) + "|" + id))
}

func decodeCursor(raw, scope string) (time.Time, string, bool) {
	if len(raw) > 512 {
		return time.Time{}, "", false
	}
	data, err := base64.RawURLEncoding.Strict().DecodeString(raw)
	if err != nil {
		return time.Time{}, "", false
	}
	parts := strings.Split(string(data), "|")
	if len(parts) != 3 || parts[0] != scope || !accounts.ValidID(parts[2]) {
		return time.Time{}, "", false
	}
	at, err := time.Parse(time.RFC3339Nano, parts[1])
	return at, parts[2], err == nil
}

// List is the owner's received or sent picks, newest first.
func (s *Service) List(ctx context.Context, owner string, values url.Values) (Page, error) {
	if !accounts.ValidID(owner) {
		return Page{}, accounts.ErrUnauthenticated
	}
	q, err := ParseQuery(values, owner)
	if err != nil {
		return Page{}, err
	}
	if s.repo == nil {
		return Page{}, ErrUnavailable
	}
	records, err := s.repo.List(ctx, owner, q)
	if err != nil {
		return Page{}, err
	}
	now := s.now()
	p := Page{Items: []Pick{}}
	for i, r := range records {
		if i == q.Limit {
			next := encodeCursor(owner+":"+q.Box, records[i-1].CreatedAt, records[i-1].ID)
			p.NextCursor = &next
			break
		}
		p.Items = append(p.Items, view(r, owner, now))
	}
	return p, nil
}

// React records the viewer's reaction, claiming an unclaimed pick when link
// (its token or URL) is given. "Saved it" also saves the event privately;
// "Went" is self-reported and needs the event's day to have started.
func (s *Service) React(ctx context.Context, viewer, id, link, reaction string) (Pick, error) {
	if !accounts.ValidID(viewer) {
		return Pick{}, accounts.ErrUnauthenticated
	}
	if err := ID(id); err != nil {
		return Pick{}, err
	}
	if err := Reaction(reaction); err != nil {
		return Pick{}, err
	}
	var hash []byte
	if link != "" {
		token, err := Token(link)
		if err != nil {
			return Pick{}, err
		}
		hash = Hash(token)
	}
	if s.repo == nil {
		return Pick{}, ErrUnavailable
	}
	r, err := s.repo.Get(ctx, id)
	if err != nil {
		return Pick{}, err
	}
	now := s.now()
	switch {
	case viewer == r.SenderID:
		return Pick{}, invalid("pick_id", "you sent this pick; the person you sent it to reacts")
	case r.RecipientID != "" && viewer != r.RecipientID:
		return Pick{}, ErrNotFound
	case r.RecipientID == "" && hash == nil:
		// Without the link, an unclaimed pick is someone else's.
		return Pick{}, ErrNotFound
	case r.RevokedAt != nil || r.HiddenAt != nil || (r.RecipientID == "" && !now.Before(r.ExpiresAt)):
		return Pick{}, ErrClosed
	}
	if reaction == ReactionWent && models.PhaseOf(r.Event, now) == models.PhaseBefore {
		return Pick{}, invalid("reaction", "this show hasn't happened yet; choose saved or not_for_me")
	}
	if reaction == ReactionSaved {
		if s.saver == nil {
			return Pick{}, ErrUnavailable
		}
		if _, _, err := s.saver.Save(ctx, viewer, r.EventID); err != nil {
			return Pick{}, err
		}
	}
	r, err = s.repo.React(ctx, viewer, id, hash, reaction, now)
	if err != nil {
		return Pick{}, err
	}
	return view(r, viewer, now), nil
}

// Withdraw stops a pick the owner sent: its link no longer opens, and its
// reason is withheld from its recipient. Withdrawing again changes nothing.
func (s *Service) Withdraw(ctx context.Context, owner, id string) error {
	if !accounts.ValidID(owner) {
		return accounts.ErrUnauthenticated
	}
	if err := ID(id); err != nil {
		return err
	}
	if s.repo == nil {
		return ErrUnavailable
	}
	return s.repo.Withdraw(ctx, owner, id, s.now())
}

// view applies the viewer's role to a stored pick.
func view(r Record, viewer string, now time.Time) Pick {
	p := Pick{ID: r.ID, Event: r.Event, Reason: r.Reason, From: r.SenderName, To: r.RecipientName, ThreadID: r.ThreadID, ReplyTo: r.ReplyTo,
		PickBack: r.PickBack, Reaction: r.Reaction, ReactedAt: r.ReactedAt, CreatedAt: r.CreatedAt, ExpiresAt: r.ExpiresAt, Link: r.Linked, Role: RoleViewer}
	switch viewer {
	case r.SenderID:
		p.Role = RoleSender
	case r.RecipientID:
		p.Role = RoleRecipient
	}
	switch {
	case r.HiddenAt != nil:
		p.Status = StatusHidden
	case r.RevokedAt != nil:
		p.Status = StatusWithdrawn
	case r.Reaction != "":
		p.Status = StatusReacted
	case r.RecipientID == "" && !now.Before(r.ExpiresAt):
		p.Status = StatusExpired
	default:
		p.Status = StatusOpen
	}
	closed := r.HiddenAt != nil || r.RevokedAt != nil
	if p.Role != RoleSender && closed {
		p.Reason, p.Withheld = "", p.Status
	}
	if p.Role == RoleSender && r.HiddenAt != nil {
		p.Withheld = StatusHidden
	}
	open := !closed && (r.RecipientID != "" || now.Before(r.ExpiresAt))
	p.CanReact = p.Role != RoleSender && open
	p.CanPickBack = p.Role == RoleRecipient && r.PickBack == "" && !closed
	p.CanWithdraw = p.Role == RoleSender && r.RevokedAt == nil
	p.CanReport = p.Role != RoleSender && !closed
	return p
}
