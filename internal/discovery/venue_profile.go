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
	VenueProfile(ctx context.Context, id string, now time.Time, since string, upcoming int, freshFor time.Duration) (models.VenueProfile, []VenueListingPrice, error)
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

func (s *Service) VenueSaleTiming(ctx context.Context, id string) (models.VenueGenreMix, models.VenueSaleLead, error) {
	if _, err := sourceID(id); err != nil {
		return models.VenueGenreMix{}, models.VenueSaleLead{}, &ValidationError{"venue_id", "use a ticketmaster: prefixed venue ID from an event"}
	}
	r, ok := s.catalog.(interface {
		VenueSaleTiming(context.Context, string, string) (models.VenueGenreMix, models.VenueSaleLead, error)
	})
	if !ok {
		return models.VenueGenreMix{}, models.VenueSaleLead{}, dberr.ErrUnavailable
	}
	return r.VenueSaleTiming(ctx, id, s.now().UTC().Add(-venueWindow).Format(time.DateOnly))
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
	ranges := make([][]models.PriceRange, len(prices))
	for i, listing := range prices {
		ranges[i] = listing.Ranges
	}
	p.Prices = SummarizePrices(ranges)
	p.Prices.ByDay = compareVenueDays(prices)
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
	m := medianPrice(values)
	low, high := values[0].FloatString(2), values[len(values)-1].FloatString(2)
	out.Median, out.Low, out.High = &m, &low, &high
	return out
}

// medianPrice sorts a non-empty sample in place.
func medianPrice(values []*big.Rat) string {
	slices.SortFunc(values, func(a, b *big.Rat) int { return a.Cmp(b) })
	median := values[len(values)/2]
	if len(values)%2 == 0 {
		median = new(big.Rat).Add(values[len(values)/2-1], values[len(values)/2])
		median.Quo(median, big.NewRat(2, 1))
	}
	return median.FloatString(2)
}

type VenueListingPrice struct {
	LocalDate string
	Ranges    []models.PriceRange
}

func compareVenueDays(listings []VenueListingPrice) *models.VenueDayComparison {
	type basis [3]string // currency, price type, fee treatment
	type sample [2][]*big.Rat
	groups := map[basis]*sample{}
	var totals [2]int
	for _, listing := range listings {
		date, err := time.Parse(time.DateOnly, listing.LocalDate)
		if err != nil {
			continue
		}
		day := 0
		if date.Weekday() == time.Friday || date.Weekday() == time.Saturday || date.Weekday() == time.Sunday {
			day = 1
		}
		totals[day]++
		mins := map[basis]*big.Rat{}
		for _, r := range listing.Ranges {
			if r.Currency == "" || r.Min == nil || r.Type == "" {
				continue
			}
			v, ok := new(big.Rat).SetString(*r.Min)
			if !ok || v.Sign() < 0 {
				continue
			}
			fees := "unspecified"
			if r.FeesIncluded != nil {
				if *r.FeesIncluded {
					fees = "included"
				} else {
					fees = "excluded"
				}
			}
			key := basis{r.Currency, r.Type, fees}
			if prev := mins[key]; prev == nil || prev.Cmp(v) > 0 {
				mins[key] = v
			}
		}
		for key, v := range mins {
			if groups[key] == nil {
				groups[key] = new(sample)
			}
			groups[key][day] = append(groups[key][day], v)
		}
	}
	var best basis
	bestCount := 0
	for key, s := range groups {
		if min(len(s[0]), len(s[1])) < 10 {
			continue
		}
		n := len(s[0]) + len(s[1])
		if n > bestCount || (n == bestCount && slices.Compare(key[:], best[:]) < 0) {
			best, bestCount = key, n
		}
	}
	if bestCount == 0 {
		return nil
	}
	s := groups[best]
	group := func(day int) models.VenueDayPrices {
		return models.VenueDayPrices{Median: medianPrice(s[day]), Priced: len(s[day]), Listings: totals[day]}
	}
	return &models.VenueDayComparison{Currency: best[0], Type: best[1], Fees: best[2], MonThu: group(0), FriSun: group(1)}
}
