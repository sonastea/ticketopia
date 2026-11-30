package appmcp

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/sonastea/ticketopia/internal/discovery"
	"github.com/sonastea/ticketopia/internal/models"
)

type fakeVenues struct{}

func (fakeVenues) VenueProfile(_ context.Context, id string) (models.VenueProfile, error) {
	if id != "ticketmaster:Hall" {
		return models.VenueProfile{}, discovery.ErrVenueNotFound
	}
	median := "45.00"
	return models.VenueProfile{Venue: models.FollowTarget{Kind: "venue", ID: id, Name: "The Hall"},
		Upcoming: []models.VenueShow{{Event: models.Event{ID: "ticketmaster:E1", Name: "Opening night"}, Dates: 3}},
		Genres:   models.VenueGenreMix{Listings: 42, Items: []models.VenueGenre{{ID: "g", Name: "Rock", Count: 39}}, Unknown: 3},
		Prices: models.VenuePrices{Currency: "USD", Median: &median, Priced: 22, OtherCurrency: 20, Enough: true,
			ByDay: &models.VenueDayComparison{Currency: "EUR", Type: "standard", Fees: "unspecified", MonThu: models.VenueDayPrices{Median: "15.00", Priced: 10, Listings: 32}, FriSun: models.VenueDayPrices{Median: "18.00", Priced: 10, Listings: 10}}}}, nil
}

// venue_profile is public: it answers without sign-in, with the service's
// profile, and reports unknown venues and missing arguments in words.
func TestVenueProfileTool(t *testing.T) {
	server := NewServer(Deps{Events: &fakeEvents{}, Details: &fakeEvents{}, Venues: fakeVenues{},
		Describe: func(err error) string { return "described: " + err.Error() }})
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	if _, err := server.Connect(t.Context(), serverTransport, nil); err != nil {
		t.Fatal(err)
	}
	s, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(t.Context(), clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	result, out := call(t, s, "venue_profile", map[string]any{"venue_id": "ticketmaster:Hall"})
	if result.IsError {
		t.Fatal(text(result))
	}
	venue, _ := out["venue"].(map[string]any)
	prices, _ := out["prices"].(map[string]any)
	byDay, _ := prices["by_day"].(map[string]any)
	if venue["name"] != "The Hall" || prices["median"] != "45.00" || prices["enough"] != true || prices["currency"] != "USD" || byDay["currency"] != "EUR" {
		t.Fatalf("profile: %v", out)
	}
	if result, _ := call(t, s, "venue_profile", map[string]any{"venue_id": "ticketmaster:Nowhere"}); !result.IsError || !strings.Contains(text(result), "venue not found") {
		t.Fatalf("unknown venue: %s", text(result))
	}
	if result, _ := call(t, s, "venue_profile", map[string]any{}); !result.IsError || !strings.Contains(text(result), "venue_id: required") {
		t.Fatalf("missing venue_id: %s", text(result))
	}
}
