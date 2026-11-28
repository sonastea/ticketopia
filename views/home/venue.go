package home

import (
	"fmt"
	"net/url"
	"time"

	"github.com/sonastea/ticketopia/internal/models"
)

// VenuePage is a venue's profile from stored listings.
type VenuePage struct {
	Profile models.VenueProfile
	Follow  VenueFollow
	URL     string
	Error   string
}

// VenueFollow is the viewer's follow control: a form when signed in, a
// sign-in link when signed out, nothing when follows are off.
type VenueFollow struct {
	Enabled, SignedIn, Followed bool
	CSRF, Error                 string
}

// VenueURL is a venue's page.
func VenueURL(id string) string { return "/venues/" + url.PathEscape(id) }

// venueDiscoverURL opens Discover on the venue's individual listings (no run
// folding) in every category, from today through the longest range Discover
// allows.
func venueDiscoverURL(id string, now time.Time) string {
	start := now.UTC()
	return "/?" + url.Values{"venue_id": {id}, "category_id": {"all"}, "fold": {""},
		"start_date": {start.Format(time.DateOnly)}, "end_date": {start.AddDate(0, 0, 365).Format(time.DateOnly)}}.Encode()
}

func venueAddress(v models.FollowTarget) string {
	if v.Location == nil {
		return ""
	}
	return followLocation(v)
}

func venueDates(n int) string {
	if n <= 1 {
		return ""
	}
	return fmt.Sprintf("%d upcoming dates", n)
}

// venueDay formats a stored local date ("2026-03-04") for prose.
func venueDay(day *string) string {
	if day == nil {
		return ""
	}
	t, err := time.Parse(time.DateOnly, *day)
	if err != nil {
		return *day
	}
	return t.Format("Jan 2, 2006")
}

func venueSample(g models.VenueGenreMix) string {
	if g.Listings == 0 {
		return "No listings seen in the past year yet."
	}
	listings := ternary(g.Listings == 1, "1 listing", fmt.Sprintf("%d listings", g.Listings))
	newest := ternary(g.Capped, "the newest ", "")
	if g.From != nil && g.To != nil && *g.From != *g.To {
		return fmt.Sprintf("Based on %s%s seen on Ticketmaster dated %s to %s.", newest, listings, venueDay(g.From), venueDay(g.To))
	}
	return fmt.Sprintf("Based on %s%s seen on Ticketmaster dated %s.", newest, listings, venueDay(g.From))
}

// venueShare is a genre's share of the counted listings, as a CSS length for
// its bar.
func venueShare(n, total int) string {
	if total == 0 {
		return "0%"
	}
	return fmt.Sprintf("%.1f%%", 100*float64(n)/float64(total))
}

func venuePrice(p models.VenuePrices, v *string) string {
	if v == nil {
		return ""
	}
	return p.Currency + " " + *v
}

func venuePriceSample(p models.VenuePrices, g models.VenueGenreMix) string {
	s := fmt.Sprintf("From %d priced %s", p.Priced, ternary(p.Priced == 1, "listing", "listings"))
	if g.From != nil && g.To != nil {
		s += fmt.Sprintf(" dated %s to %s", venueDay(g.From), venueDay(g.To))
	}
	if p.Missing > 0 {
		s += fmt.Sprintf("; %d had no advertised price when first seen", p.Missing)
	}
	if p.OtherCurrency > 0 {
		s += fmt.Sprintf("; %d priced in another currency are left out", p.OtherCurrency)
	}
	return s + "."
}

const minVenuePrices = models.MinVenuePrices

func venueEventURL(id string) string { return "/events/" + url.PathEscape(id) }
