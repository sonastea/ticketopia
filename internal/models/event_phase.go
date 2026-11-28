package models

import (
	"sync"
	"time"
)

// EventPhase is where an event's date falls, in its own time zone, for
// conversation prompts and for when Going and Went apply.
type EventPhase string

const (
	// PhaseBefore is also the default for an unknown or unannounced date.
	PhaseBefore EventPhase = ""
	PhaseToday  EventPhase = "today"
	PhaseAfter  EventPhase = "after"
)

// PhaseOf compares the event's local date with today in the event's (or, when
// that is unusable, its first venue's) time zone. Without a usable zone, it is today from one day
// before to one day after UTC's date, so no event looks over early.
func PhaseOf(e Event, now time.Time) EventPhase {
	s := e.Start
	if s.LocalDate == nil || s.DateTBA || s.DateTBD {
		return PhaseBefore
	}
	day, err := time.Parse(time.DateOnly, *s.LocalDate)
	if err != nil {
		return PhaseBefore
	}
	if loc, ok := eventZone(e); ok {
		today := now.In(loc).Format(time.DateOnly)
		switch {
		case *s.LocalDate > today:
			return PhaseBefore
		case *s.LocalDate < today:
			return PhaseAfter
		}
		return PhaseToday
	}
	today, _ := time.Parse(time.DateOnly, now.UTC().Format(time.DateOnly))
	switch {
	case day.After(today.AddDate(0, 0, 1)):
		return PhaseBefore
	case day.Before(today.AddDate(0, 0, -1)):
		return PhaseAfter
	}
	return PhaseToday
}

// eventZone is the event's named time zone, else its first venue's. Blank,
// unloadable and "Local" (the server's own zone) names don't count.
func eventZone(e Event) (*time.Location, bool) {
	names := []string{}
	if e.Start.Timezone != nil {
		names = append(names, *e.Start.Timezone)
	}
	if len(e.Venues) > 0 {
		names = append(names, e.Venues[0].Timezone)
	}
	for _, name := range names {
		if name == "" || name == "Local" {
			continue
		}
		if loc, ok := loadZone(name); ok {
			return loc, true
		}
	}
	return nil, false
}

// zones memoizes time.LoadLocation, which reads zoneinfo on every call.
var zones sync.Map

func loadZone(name string) (*time.Location, bool) {
	if loc, ok := zones.Load(name); ok {
		return loc.(*time.Location), true
	}
	loc, err := time.LoadLocation(name)
	if err != nil {
		return nil, false
	}
	zones.Store(name, loc)
	return loc, true
}
