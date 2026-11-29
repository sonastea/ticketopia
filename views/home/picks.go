package home

import (
	"fmt"
	"net/url"
	"time"

	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/picks"
	"github.com/sonastea/ticketopia/views/layouts"
)

// PicksPage is the person's received or sent picks.
type PicksPage struct {
	Navigation      layouts.AccountNavPermissions
	Enabled         bool
	Box, URL, Error string
	List            picks.Page
}

// PickPage is a pick opened from its link.
type PickPage struct {
	Pick  picks.Pick
	CSRF  string
	Token string
	// Closed and Missing explain a link that no longer opens.
	Closed, Missing bool
	Error           string
	Report          ReportDraft
}

// ReportDraft keeps a report form's choices after a failed submit.
type ReportDraft struct{ Reason, Context string }

// PickThreadPage is a pick the person sent or received, with its thread and,
// for a pick back, some of their saved upcoming events to choose from.
type PickThreadPage struct {
	Navigation layouts.AccountNavPermissions
	Thread     picks.Thread
	CSRF       string
	Error      string
	Saved      []models.Event
	Report     ReportDraft
}

// NewPickPage writes a pick of one event: a new link, or a pick back to a
// pick the person received.
type NewPickPage struct {
	Navigation layouts.AccountNavPermissions
	Event      models.Event
	CSRF       string
	Reason     string
	ReplyTo    string
	// Waiting are received picks that can still get a pick back.
	Waiting []picks.Pick
	Error   string
}

// PickCreatedPage shows a new pick's link, once.
type PickCreatedPage struct {
	Navigation layouts.AccountNavPermissions
	Created    picks.Created
}

// PickURL is a pick's page in the person's picks.
func PickURL(id string) string { return "/me/picks/" + id }

// NewPickURL writes a pick of an event, optionally as a pick back.
func NewPickURL(event, replyTo string) string {
	v := url.Values{"event_id": {event}}
	if replyTo != "" {
		v.Set("reply_to", replyTo)
	}
	return "/me/picks/new?" + v.Encode()
}

func pickReaction(r string) string {
	switch r {
	case picks.ReactionSaved:
		return "Saved it"
	case picks.ReactionNotForMe:
		return "Not for me"
	case picks.ReactionWent:
		return "Went"
	}
	return ""
}

func pickReactions() []string {
	return []string{picks.ReactionSaved, picks.ReactionNotForMe, picks.ReactionWent}
}

// pickReactionHelp says what a reaction does beyond telling the sender.
func pickReactionHelp(r string) string {
	switch r {
	case picks.ReactionSaved:
		return "also saves the show to your private saved events"
	case picks.ReactionWent:
		return "self-reported; Ticketopia doesn't check it"
	}
	return "no reason needed"
}

// canGo reports whether "Went" applies yet: the show's day has started.
func canGo(e models.Event, now time.Time) bool { return models.PhaseOf(e, now) != models.PhaseBefore }

// pickStatus is the pick's state in words, for its sender or recipient.
func pickStatus(p picks.Pick) string {
	switch p.Status {
	case picks.StatusHidden:
		return "Reason hidden by a moderator"
	case picks.StatusWithdrawn:
		return ternary(p.Role == picks.RoleSender, "You withdrew this pick", "Withdrawn by its sender")
	case picks.StatusExpired:
		return "Link expired before anyone reacted"
	case picks.StatusReacted:
		if p.Role == picks.RoleSender {
			return fmt.Sprintf("%s reacted: %s", p.To, pickReaction(p.Reaction))
		}
		return "You reacted: " + pickReaction(p.Reaction)
	}
	if p.Role == picks.RoleSender {
		if p.Link && p.To == "" {
			return "Waiting for someone to open your link and react"
		}
		return fmt.Sprintf("Waiting for %s to react", p.To)
	}
	return "Waiting for your reaction"
}

// pickPeople says who a pick is between, from the viewer's side.
func pickPeople(p picks.Pick) string {
	switch {
	case p.Role == picks.RoleSender && p.To != "":
		return "Your pick for " + p.To
	case p.Role == picks.RoleSender:
		return "Your pick (link not opened yet)"
	case p.ReplyTo != "":
		return p.From + " picked one back for you"
	}
	return "A pick from " + p.From
}

// withheldNote explains a reason the viewer can't see.
func withheldNote(p picks.Pick) string {
	if p.Withheld == picks.StatusHidden {
		if p.Role == picks.RoleSender {
			return "A moderator hid this reason from its recipient. See Moderation outcomes to ask for another review."
		}
		return "A moderator hid this pick's reason."
	}
	return "The sender withdrew this pick, so its reason isn't shown."
}

func picksBoxURL(box string) string {
	if box == "sent" {
		return "/me/picks?box=sent"
	}
	return "/me/picks"
}

func pickExpiry(p picks.Pick) string {
	return "Link open until " + p.ExpiresAt.UTC().Format("Jan 2, 2006")
}
