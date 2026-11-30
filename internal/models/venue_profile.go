package models

// VenueProfile describes one venue from stored listings only: what is coming
// up, what has played there, and its advertised entry prices. Every figure
// describes observed Ticketmaster listings, which may be only part of a
// venue's programme; none is a prediction or a checkout price.
type VenueProfile struct {
	Venue FollowTarget `json:"venue"`
	// Upcoming are the next shows, one per name (a run of same-named
	// listings shows once), soonest first. UpcomingMore means more names
	// follow.
	Upcoming     []VenueShow `json:"upcoming"`
	UpcomingMore bool        `json:"upcoming_more"`
	// Genres and Prices summarize listings from the past year and upcoming.
	Genres   VenueGenreMix `json:"genres"`
	Prices   VenuePrices   `json:"prices"`
	SaleLead VenueSaleLead `json:"sale_lead"`
}

type VenueSaleLead struct {
	Known      int      `json:"known"`
	MedianDays *float64 `json:"median_days"`
}

const MinVenueSaleLeads = 5

// VenueShow is one upcoming show: its earliest stored listing and how many
// upcoming listings share its name at the venue.
type VenueShow struct {
	Event Event `json:"event"`
	Dates int   `json:"dates"`
}

// VenueGenreMix counts each listing once by its primary genre.
type VenueGenreMix struct {
	// Listings is every counted listing; From and To are the earliest and
	// latest of their local dates.
	Listings int     `json:"listings"`
	From     *string `json:"from"`
	To       *string `json:"to"`
	// Items are the most common genres, most listings first. Other counts
	// listings in genres beyond them; Unknown counts listings without one.
	Items   []VenueGenre `json:"items"`
	Other   int          `json:"other"`
	Unknown int          `json:"unknown"`
	// Capped means the window held more listings than are summarized; the
	// summary covers the newest ones, from From to To.
	Capped bool `json:"capped"`
}

type VenueGenre struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// VenuePrices summarizes each listing's lowest advertised price as first
// observed, so refreshes never count a show twice. Median, Low and High are
// set only when Enough priced listings share the reported currency.
type VenuePrices struct {
	Currency string  `json:"currency,omitempty"`
	Median   *string `json:"median"`
	Low      *string `json:"low"`
	High     *string `json:"high"`
	// Priced listings had a price in Currency when first seen; Missing had
	// none (or were never observed by collection); OtherCurrency were priced
	// in another currency and are left out.
	Priced        int                 `json:"priced"`
	Missing       int                 `json:"missing"`
	OtherCurrency int                 `json:"other_currency"`
	Enough        bool                `json:"enough"`
	ByDay         *VenueDayComparison `json:"by_day,omitempty"`
}

type VenueDayComparison struct {
	Currency string         `json:"currency"`
	Type     string         `json:"type"`
	Fees     string         `json:"fees"`
	MonThu   VenueDayPrices `json:"mon_thu"`
	FriSun   VenueDayPrices `json:"fri_sun"`
}

type VenueDayPrices struct {
	Median   string `json:"median"`
	Priced   int    `json:"priced"`
	Listings int    `json:"listings"`
}

// MinVenuePrices is the fewest priced listings a median is shown for.
const MinVenuePrices = 5
