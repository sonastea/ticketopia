package home

import (
	"fmt"

	"github.com/sonastea/ticketopia/internal/interests"
)

// attendanceCounts adds Going and Went totals to the interest count line.
func attendanceCounts(state interests.State) string {
	s := ""
	if state.Going > 0 {
		s += fmt.Sprintf(" · %d going", state.Going)
	}
	if state.Went > 0 {
		s += fmt.Sprintf(" · %d went", state.Went)
	}
	return s
}

// stageLabel names a public participant's stage beside their name.
func stageLabel(stage string) string {
	switch stage {
	case interests.StageGoing:
		return "Going"
	case interests.StageWent:
		return "Went"
	}
	return ""
}

// planStatus names the viewer's own choice for the Your plans shortcut
// (Interested, Going or Went), or "" when there is none to show. interests.js
// mirrors it after confirmed changes.
func planStatus(view InterestView, id string) string {
	if !view.Enabled || !view.SignedIn || view.Error != "" || !view.States[id].Interested {
		return ""
	}
	if l := stageLabel(view.States[id].Stage); l != "" {
		return l
	}
	return "Interested"
}

func publicStageNote(stage string) string {
	switch stage {
	case interests.StageGoing:
		return "Going (self-reported)"
	case interests.StageWent:
		return "Went (self-reported)"
	}
	return "Public event interest"
}
