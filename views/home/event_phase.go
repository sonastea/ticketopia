package home

import (
	"time"

	"github.com/sonastea/ticketopia/internal/models"
)

// EventPhase is models.EventPhase: where the event's date falls, locally.
type EventPhase = models.EventPhase

const (
	PhaseBefore = models.PhaseBefore
	PhaseToday  = models.PhaseToday
	PhaseAfter  = models.PhaseAfter
)

// PhaseOf is models.PhaseOf.
func PhaseOf(e models.Event, now time.Time) EventPhase { return models.PhaseOf(e, now) }

// composerStarters work for any event category: they ask about going, not
// about a particular kind of performer.
var composerStarters = map[EventPhase][]string{
	PhaseBefore: {
		"First time at this venue. Any tips for getting in?",
		"What time should I arrive?",
		"Has anyone been to one of these before?",
	},
	PhaseToday: {
		"Heading there tonight. Which entrance is quickest?",
		"How early is everyone getting there?",
		"Tip for tonight: ",
	},
	PhaseAfter: {
		"Tip for the next visitor: ",
		"How did getting in and out go?",
		"What would you do differently next time?",
	},
}

// phaseEmpty is the empty Questions & tips line for each phase.
func phaseEmpty(p EventPhase) string {
	switch p {
	case PhaseToday:
		return "No questions or tips yet. Heading there tonight? Share a tip, or ask what you'd like to know."
	case PhaseAfter:
		return "No questions or tips yet. How was it? Share something that helps the next visitor."
	}
	return "No questions or tips yet. First time at this venue? Ask what you'd like to know before you go, or share something that would help others."
}
