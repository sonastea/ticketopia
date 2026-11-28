package discovery

import (
	"context"
	"errors"
	"math/big"
	"slices"
	"time"

	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/persistence/dberr"
)

// ErrVenueNotFound is a venue Ticketopia has never stored a listing for.
var ErrVenueNotFound = errors.New("venue not found")

const (
	// VenueUpcoming is how many upcoming shows a venue profile lists.
	VenueUpcoming = 10
	// venueWindow is how far back a profile's genres and prices look.
	venueWindow = 365 * 24 * time.Hour
)

// VenueReader is an optional Catalog capability: one stored venue's upcoming
// shows (each with Discover's freshness: stale when older than freshFor or
// awaiting a detail check), and for listings dated from since, its genre counts and each
// listing's first-observed price ranges (nil if never observed).
type VenueReader interface {
	VenueProfile(ctx context.Context, id string, now time.Time, since string, upcoming int, freshFor time.Duration) (models.VenueProfile, [][]models.PriceRange, error)
	VenueStored(ctx context.Context, id string) (bool, error)
}

// VenueStored reports whether the venue has a stored record, so pages link
// only to venue profiles that exist. Any failure reads as not stored.
func (s *Service) VenueStored(ctx context.Context, id string) bool {
	r, ok := s.catalog.(VenueReader)
	if !ok || id == "" {
		return false
	}
	stored, err := r.VenueStored(ctx, id)
	return err == nil && stored
}

// VenueProfile describes a venue from stored listings only, with no provider
// request: its next shows and, over the past year and upcoming, its genre mix
// and advertised entry prices.
func (s *Service) VenueProfile(ctx context.Context, id string) (models.VenueProfile, error) {
	if _, err := sourceID(id); err != nil {
		return models.VenueProfile{}, &ValidationError{"venue_id", "use a ticketmaster: prefixed venue ID from an event"}
	}
	r, ok := s.catalog.(VenueReader)
	if !ok {
		// Profiles need the stored catalog; no provider is involved.
		return models.VenueProfile{}, dberr.ErrUnavailable
	}
	now := s.now()
	p, prices, err := r.VenueProfile(ctx, id, now, now.UTC().Add(-venueWindow).Format(time.DateOnly), VenueUpcoming, s.freshFor)
	if err != nil {
		return models.VenueProfile{}, err
	}
	p.Prices = SummarizePrices(prices)
	return p, nil
}

// SummarizePrices reduces each listing's first-observed price ranges to its
// lowest advertised minimum per currency, picks the currency the most listings
// were priced in (ties by code), and reports that currency's median, lowest
// and highest with how many listings were priced in it, had no price, or were
// priced only in other currencies. The result never depends on the order the
// provider listed ranges in. Prices are compared exactly as decimals.
func SummarizePrices(listings [][]models.PriceRange) models.VenuePrices {
	var out models.VenuePrices
	lowest := make([]map[string]*big.Rat, 0, len(listings))
	counts := map[string]int{}
	for _, ranges := range listings {
		mins := map[string]*big.Rat{}
		for _, r := range ranges {
			if r.Min == nil || r.Currency == "" {
				continue
			}
			v, ok := new(big.Rat).SetString(*r.Min)
			if !ok || v.Sign() < 0 {
				continue
			}
			if m := mins[r.Currency]; m == nil || v.Cmp(m) < 0 {
				mins[r.Currency] = v
			}
		}
		if len(mins) == 0 {
			out.Missing++
			continue
		}
		for currency := range mins {
			counts[currency]++
		}
		lowest = append(lowest, mins)
	}
	for currency, n := range counts {
		if n > counts[out.Currency] || (n == counts[out.Currency] && currency < out.Currency) {
			out.Currency = currency
		}
	}
	values := []*big.Rat{}
	for _, mins := range lowest {
		if v := mins[out.Currency]; v != nil {
			values = append(values, v)
		} else {
			out.OtherCurrency++
		}
	}
	out.Priced = len(values)
	out.Enough = out.Priced >= models.MinVenuePrices
	if !out.Enough {
		return out
	}
	slices.SortFunc(values, func(a, b *big.Rat) int { return a.Cmp(b) })
	median := values[len(values)/2]
	if len(values)%2 == 0 {
		median = new(big.Rat).Add(values[len(values)/2-1], values[len(values)/2])
		median.Quo(median, big.NewRat(2, 1))
	}
	money := func(v *big.Rat) *string { s := v.FloatString(2); return &s }
	out.Median, out.Low, out.High = money(median), money(values[0]), money(values[len(values)-1])
	return out
}
