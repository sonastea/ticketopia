package models

import (
	"encoding/json"
	"time"
)

// Event is a client-independent view of one occurrence, never a title-based group.
type Event struct {
	BudgetUnknown   bool             `json:"budget_unknown,omitempty"`
	ID              string           `json:"id"`
	Name            string           `json:"name"`
	Source          Source           `json:"source"`
	Start           EventStart       `json:"start"`
	Status          string           `json:"status"`
	PublicSale      PublicSale       `json:"public_sale"`
	Presales        []Presale        `json:"presales"`
	PriceRanges     []PriceRange     `json:"price_ranges"`
	Images          []Image          `json:"images"`
	Artists         []Artist         `json:"artists"`
	Venues          []Venue          `json:"venues"`
	Place           *Place           `json:"place"`
	Classifications []Classification `json:"classifications"`
	Info            string           `json:"info"`
	PleaseNote      string           `json:"please_note"`
	// Tint is an artwork-derived "#rrggbb" header colour, computed once when the
	// event is cached or stored. Empty means no usable colour; use the brand.
	Tint string `json:"tint,omitempty"`
	// Meta is a stored list read's per-event freshness. It is attached at read
	// time and never persisted with the snapshot.
	Meta *Freshness `json:"meta,omitempty"`
	// Run summarizes the other listings this item stands for in a folded list
	// read (fold=run). Like Meta, it is attached at read time only.
	Run *Run `json:"run,omitempty"`
}

// Run describes a folded list item: same-named listings at the same venue
// within the searched dates, which the item (the earliest) represents.
type Run struct {
	// Count includes the item itself, so it is at least 2.
	Count int `json:"count"`
	// Days is the number of distinct local dates.
	Days     int    `json:"days"`
	LastDate string `json:"last_date"`
	// FirstTime and LastTime span a one-day run's local times when known.
	FirstTime *string `json:"first_time,omitempty"`
	LastTime  *string `json:"last_time,omitempty"`
	// Changed counts other listings that are cancelled, postponed or rescheduled.
	Changed int `json:"changed"`
}

// EventDate is one listing of the same event at the same venue.
type EventDate struct {
	ID        string  `json:"id"`
	LocalDate string  `json:"local_date"`
	LocalTime *string `json:"local_time"`
	Status    string  `json:"status"`
}

type Source struct {
	Provider string `json:"provider"`
	ID       string `json:"id"`
	URL      string `json:"url"`
}

type EventStart struct {
	DateTime       *time.Time `json:"date_time"`
	LocalDate      *string    `json:"local_date"`
	LocalTime      *string    `json:"local_time"`
	Timezone       *string    `json:"timezone"`
	DateTBA        bool       `json:"date_tba"`
	DateTBD        bool       `json:"date_tbd"`
	TimeTBA        bool       `json:"time_tba"`
	NoSpecificTime bool       `json:"no_specific_time"`
}

type PublicSale struct {
	Start    *time.Time `json:"start"`
	End      *time.Time `json:"end"`
	StartTBD bool       `json:"start_tbd"`
}

// KnownStart excludes Ticketmaster's January 1, 1900 UTC placeholder. Its
// clock time varies between listings; a long lead alone is not a placeholder.
func (s PublicSale) KnownStart() *time.Time {
	if s.StartTBD || s.Start == nil {
		return nil
	}
	y, m, d := s.Start.UTC().Date()
	if y == 1900 && m == time.January && d == 1 {
		return nil
	}
	return s.Start
}

// Normalize existing snapshots and cached responses as they are decoded, so
// callers need not wait for another provider refresh to receive a null start.
func (s *PublicSale) UnmarshalJSON(data []byte) error {
	type wire PublicSale
	if err := json.Unmarshal(data, (*wire)(s)); err != nil {
		return err
	}
	s.Start = s.KnownStart()
	return nil
}

type Presale struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	URL         string     `json:"url"`
	Start       *time.Time `json:"start"`
	End         *time.Time `json:"end"`
}

type PriceRange struct {
	Type         string  `json:"type"`
	Currency     string  `json:"currency"`
	Min          *string `json:"min"`
	Max          *string `json:"max"`
	FeesIncluded *bool   `json:"fees_included"`
}

type Image struct {
	URL      string `json:"url"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Ratio    string `json:"ratio"`
	Fallback bool   `json:"fallback"`
}

type Artist struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Source Source `json:"source"`
}

type Place struct {
	Name        string `json:"name"`
	Address     string `json:"address"`
	City        string `json:"city"`
	State       string `json:"state"`
	Country     string `json:"country"`
	CountryCode string `json:"country_code"`
	PostalCode  string `json:"postal_code"`
	Latitude    string `json:"latitude"`
	Longitude   string `json:"longitude"`
}

type Venue struct {
	ID       string `json:"id"`
	Source   Source `json:"source"`
	Timezone string `json:"timezone"`
	Place
}

type NamedID struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type Classification struct {
	Primary  bool     `json:"primary"`
	Segment  *NamedID `json:"segment"`
	Genre    *NamedID `json:"genre"`
	Subgenre *NamedID `json:"subgenre"`
	// Type is Ticketmaster's listing type, such as Upsell for ticket add-ons.
	Type *NamedID `json:"type,omitempty"`
}

// UpsellType is Ticketmaster's classification type for ticket add-ons (seat
// upgrades, viewing decks), which are listed like events but are not events.
const UpsellType = "KZAyXgnZfZ7v7nJ"

// Upsell reports whether the provider marks this listing as a ticket add-on.
func (e Event) Upsell() bool {
	for _, c := range e.Classifications {
		if c.Type != nil && c.Type.ID == UpsellType {
			return true
		}
	}
	return false
}

type Genre struct {
	NamedID
	Subgenres []NamedID `json:"subgenres"`
}

type Category struct {
	NamedID
	Genres []Genre `json:"genres"`
}

type CategoryList struct {
	Items []Category `json:"items"`
	Meta  Freshness  `json:"meta"`
}

type Freshness struct {
	// FreshUntil is discovery-owned policy metadata, not part of the JSON contract.
	FreshUntil time.Time `json:"-"`
	DataAsOf   time.Time `json:"data_as_of"`
	Stale      bool      `json:"stale"`
	Coverage   *Coverage `json:"coverage,omitempty"`
}

// A scope with no successful collection has no data timestamp, not an invented
// year-one observation. Keep time.Time internally for existing shared readers.
func (f Freshness) MarshalJSON() ([]byte, error) {
	var at *time.Time
	if !f.DataAsOf.IsZero() {
		at = &f.DataAsOf
	}
	return json.Marshal(struct {
		DataAsOf *time.Time `json:"data_as_of"`
		Stale    bool       `json:"stale"`
		Coverage *Coverage  `json:"coverage,omitempty"`
	}{at, f.Stale, f.Coverage})
}

// Coverage describes collection, not ticket availability. Missing evidence is
// never an authoritative empty result.
type Coverage struct {
	Status        string `json:"status"`
	CollectedDays int    `json:"collected_days"`
	TotalDays     int    `json:"total_days"`
}

type EventHistory struct {
	FirstSeen   time.Time     `json:"first_seen"`
	LastSeen    time.Time     `json:"last_seen"`
	LastChanged *time.Time    `json:"last_changed"`
	Changes     []EventChange `json:"changes"`
	NextBefore  *time.Time    `json:"next_before"`
}

type EventChange struct {
	ObservedAt time.Time       `json:"observed_at"`
	Kind       string          `json:"kind"`
	Summary    string          `json:"summary"`
	Before     json.RawMessage `json:"before"`
	After      json.RawMessage `json:"after"`
}

type EventList struct {
	Items      []Event   `json:"items"`
	NextCursor *string   `json:"next_cursor"`
	Total      int       `json:"total"`
	Limited    bool      `json:"limited"`
	Meta       Freshness `json:"meta"`
	// Area names a metro search and the venue cities it read.
	Area *Area `json:"area,omitempty"`
}

type Area struct {
	Name    string   `json:"name"`
	Country string   `json:"country"`
	Cities  []string `json:"cities"`
}

type EventDetail struct {
	Item    Event         `json:"item"`
	Meta    Freshness     `json:"meta"`
	History *EventHistory `json:"history,omitempty"`
	// Dates lists upcoming listings with the same name at the same venue,
	// including this one, when there are others; at most MaxEventDates.
	Dates []EventDate `json:"dates,omitempty"`
	// DatesMore reports more upcoming listings beyond Dates.
	DatesMore bool `json:"dates_more,omitempty"`
}

// MaxEventDates bounds EventDetail.Dates.
const MaxEventDates = 100

type GenreList struct {
	Items []Genre   `json:"items"`
	Meta  Freshness `json:"meta"`
}
