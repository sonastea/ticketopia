package discovery

import (
	"testing"

	"github.com/sonastea/ticketopia/internal/models"
)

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
