package discovery

import (
	"slices"
	"strconv"
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/models"
)

func TestVenueDaysSelectsLargestQualifyingBasis(t *testing.T) {
	low, high := "9.99", "99"
	included, excluded := true, false
	base := models.PriceRange{Currency: "USD", Type: "standard", Min: &low, FeesIncluded: &included}
	higher := base
	higher.Min = &high
	euro := higher
	euro.Currency = "EUR"
	otherFees := base
	otherFees.FeesIncluded = &excluded
	// Every local day appears; both samples qualify. One listing can have
	// several ranges for a basis but contributes only its lowest minimum.
	var listings []VenueListingPrice
	for i := range 28 {
		date := time.Date(2026, time.November, 2+i, 0, 0, 0, 0, time.UTC)
		listings = append(listings, VenueListingPrice{date.Format(time.DateOnly), []models.PriceRange{base, higher, euro, otherFees}})
	}
	got := compareVenueDays(listings)
	if got == nil || got.Currency != "EUR" || got.MonThu.Priced != 16 || got.FriSun.Priced != 12 {
		t.Fatalf("tie on priced count: %+v", got)
	}
	listings = append(listings, VenueListingPrice{"2026-11-29", []models.PriceRange{higher, base}})
	slices.Reverse(listings)
	got = compareVenueDays(listings)
	if got == nil || got.Currency != "USD" || got.Fees != "included" || got.FriSun.Median != low || got.FriSun.Priced != 13 {
		t.Fatalf("larger sample or lowest per listing: %+v", got)
	}
}

func TestComparableVenueDays(t *testing.T) {
	listings := []VenueListingPrice{{LocalDate: "2026-11-26"}, {LocalDate: "not a date"}}
	for i := range 10 {
		minimum := strconv.Itoa(i)
		r := models.PriceRange{Currency: "USD", Type: "standard", Min: &minimum}
		listings = append(listings, VenueListingPrice{"2026-11-26", []models.PriceRange{r, r}})
		weekend := "24.99"
		r.Min = &weekend
		listings = append(listings, VenueListingPrice{"2026-11-27", []models.PriceRange{r}})
	}
	got := compareVenueDays(listings)
	if got == nil || got.Fees != "unspecified" || got.MonThu != (models.VenueDayPrices{Median: "4.50", Priced: 10, Listings: 11}) || got.FriSun != (models.VenueDayPrices{Median: "24.99", Priced: 10, Listings: 10}) {
		t.Fatalf("comparison: %+v", got)
	}
	r := &listings[len(listings)-1].Ranges[0]
	included := true
	r.FeesIncluded = &included
	if compareVenueDays(listings) != nil {
		t.Fatal("mixed fee bases to meet threshold")
	}
	r.FeesIncluded = nil
	r.Type = "VIP"
	if compareVenueDays(listings) != nil {
		t.Fatal("mixed price types to meet threshold")
	}
	r.Type = "standard"
	r.Currency = "EUR"
	if compareVenueDays(listings) != nil {
		t.Fatal("mixed currencies to meet threshold")
	}
}

func TestSummarizePrices(t *testing.T) {
	r := func(currency, min string) models.PriceRange { return models.PriceRange{Currency: currency, Min: &min} }
	one := func(ranges ...models.PriceRange) []models.PriceRange { return ranges }
	// Each listing contributes its lowest minimum; unparseable, negative and
	// missing minimums count as missing; another currency is left out.
	listings := [][]models.PriceRange{
		one(r("USD", "40.00"), r("USD", "25.50")),
		one(r("USD", "30")),
		one(r("USD", "100.00")),
		one(r("USD", "45.25")),
		one(r("USD", "20.00"), r("USD", "75.00")),
		one(r("USD", "60.00")),
		one(r("EUR", "10.00")),
		one(r("USD", "free"), models.PriceRange{Currency: "USD"}),
		nil,
	}
	got := SummarizePrices(listings)
	// USD lowest: 20, 25.50, 30, 45.25, 60, 100 -> median (30+45.25)/2.
	if got.Currency != "USD" || !got.Enough || *got.Median != "37.63" || *got.Low != "20.00" || *got.High != "100.00" ||
		got.Priced != 6 || got.Missing != 2 || got.OtherCurrency != 1 {
		t.Fatalf("summary: %+v median=%v", got, deref(got.Median))
	}
	// Fewer than five priced listings report counts but no figures.
	few := SummarizePrices(listings[:4])
	if few.Enough || few.Median != nil || few.Priced != 4 {
		t.Fatalf("too few: %+v", few)
	}
	// A listing priced in two currencies counts toward each, whichever
	// order the provider listed them in.
	mixed := func(first, second models.PriceRange) [][]models.PriceRange {
		l := [][]models.PriceRange{one(first, second)}
		for range 5 {
			l = append(l, one(r("USD", "10.00")))
		}
		return l
	}
	a, b := SummarizePrices(mixed(r("EUR", "9.00"), r("USD", "11.00"))), SummarizePrices(mixed(r("USD", "11.00"), r("EUR", "9.00")))
	if a.Currency != "USD" || a.Priced != 6 || a.OtherCurrency != 0 || *a.Median != *b.Median || a.Priced != b.Priced {
		t.Fatalf("order-dependent: %+v vs %+v", a, b)
	}
	if empty := SummarizePrices(nil); empty.Enough || empty.Currency != "" || empty.Priced != 0 {
		t.Fatalf("empty: %+v", empty)
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}
