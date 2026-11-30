package home

import (
	"strings"
	"testing"

	"github.com/sonastea/ticketopia/internal/models"
)

func TestVenuePageStates(t *testing.T) {
	median, low, high := "45.00", "20.00", "150.00"
	from, to := "2025-12-01", "2026-12-20"
	full := VenuePage{URL: "/venues/ticketmaster:Hall", Follow: VenueFollow{Enabled: true, SignedIn: true, CSRF: "c"},
		Profile: models.VenueProfile{
			Venue:    models.FollowTarget{Kind: "venue", ID: "ticketmaster:Hall", Name: "The Hall", Location: &models.Place{City: "Los Angeles", State: "CA"}},
			Upcoming: []models.VenueShow{{Event: models.Event{ID: "ticketmaster:E1", Name: "Long Run"}, Dates: 3}}, UpcomingMore: true,
			Genres: models.VenueGenreMix{Listings: 40, From: &from, To: &to, Items: []models.VenueGenre{{ID: "r", Name: "Rock", Count: 30}}, Other: 6, Unknown: 4},
			Prices: models.VenuePrices{Currency: "USD", Median: &median, Low: &low, High: &high, Priced: 30, Missing: 10, Enough: true},
		}}
	full.Profile.Prices.ByDay = &models.VenueDayComparison{Currency: "USD", Type: "standard", Fees: "unspecified", MonThu: models.VenueDayPrices{Median: "35.00", Priced: 10, Listings: 15}, FriSun: models.VenueDayPrices{Median: "52.00", Priced: 12, Listings: 25}}
	body := renderNeighbor(t, Venue(full))
	for _, want := range []string{"<h1>The Hall</h1>", "Los Angeles", "Long Run", "3 upcoming dates", "Browse this venue in Discover",
		"USD 35.00 (10 of 15 listings)", "USD 52.00 (12 of 25 listings)", "whether these prices include fees",
		"venue_id=ticketmaster%3AHall", "fold=&amp;", "end_date=", "Based on 40 listings seen on Ticketmaster dated Dec 1, 2025 to Dec 20, 2026.", "Rock",
		"inline-size: 75.0%", "6 in other genres", "4 without a listed genre", "USD 45.00", "USD 20.00 to USD 150.00",
		"30 priced listings dated Dec 1, 2025 to Dec 20, 2026; 10 had no advertised price", "not checkout totals", `action="/follows/venue/ticketmaster:Hall"`,
		`name="return_to" value="/venues/ticketmaster:Hall"`, `aria-label="Follow The Hall"`} {
		if !strings.Contains(body, want) {
			t.Errorf("venue page lacks %q", want)
		}
	}

	stale := full
	stale.Profile.Upcoming = []models.VenueShow{{Event: models.Event{ID: "ticketmaster:E2", Name: "Gone Quiet", Meta: &models.Freshness{Stale: true}}, Dates: 1}}
	stale.Profile.Genres.Capped = true
	body = renderNeighbor(t, Venue(stale))
	for _, want := range []string{"Last-known listing", "Based on the newest 40 listings"} {
		if !strings.Contains(body, want) {
			t.Errorf("stale/capped venue page lacks %q", want)
		}
	}

	sparse := full
	sparse.Follow = VenueFollow{Enabled: true}
	sparse.Profile.Upcoming, sparse.Profile.UpcomingMore = nil, false
	sparse.Profile.Prices = models.VenuePrices{Priced: 2, Missing: 1}
	body = renderNeighbor(t, Venue(sparse))
	for _, want := range []string{"No upcoming listings are stored", "Not enough priced listings yet: 2 of the 5 needed.", "Sign in to follow this venue"} {
		if !strings.Contains(body, want) {
			t.Errorf("sparse venue page lacks %q", want)
		}
	}
	if strings.Contains(body, "median of each") {
		t.Error("a sparse venue showed a median")
	}

	missing := renderNeighbor(t, Venue(VenuePage{Error: "This venue isn't in Ticketopia's listings yet."}))
	if !strings.Contains(missing, "Venue unavailable") || !strings.Contains(missing, "listings yet") {
		t.Error("unknown venue page")
	}
}
