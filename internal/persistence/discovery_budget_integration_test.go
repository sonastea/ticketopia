package persistence

import (
	"slices"
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/discovery"
	"github.com/sonastea/ticketopia/internal/models"
)

func TestMariaDBDiscoverBudgetPages(t *testing.T) {
	f := newMaria(t)
	f.migrate(t)
	r := f.open(t).Discovery()
	observe := func(id, name, day, currency, amount string) {
		e := areaEvent(id, name, "hall", "Chicago", "2026-10-"+day, "19:00:00")
		e.PriceRanges = []models.PriceRange{{Currency: currency, Min: &amount}}
		observeAll(t, r, e)
	}
	observe("a", "Opening", "08", "CAD", "1")
	observe("b", "Repeat", "09", "USD", "50.000000000001")
	observe("c", "Repeat", "10", "USD", "0")
	observe("d", "Closing", "11", "USD", "50")
	observe("e", "Final", "12", "USD", "invalid")
	for _, tc := range []struct {
		filter string
		want   []string
	}{
		{"", []string{"c", "d", "a", "e"}},
		{"&sort=name_asc", []string{"d", "c", "e", "a"}},
		{"&fold=run", []string{"d", "a", "e"}},
		{"&fold=run&sort=date_desc", []string{"d", "e", "a"}},
	} {
		q := catalogQuery(t, "city=Chicago&country=US&start_date=2026-10-08&end_date=2026-10-12&budget=50&limit=1"+tc.filter)
		var got []string
		for range len(tc.want) {
			read, err := r.Search(t.Context(), q, time.Hour)
			if err != nil || read.List.Total != len(tc.want) || len(read.List.Items) != 1 {
				t.Fatalf("%s: total=%d items=%d err=%v", tc.filter, read.List.Total, len(read.List.Items), err)
			}
			e := read.List.Items[0]
			if e.BudgetUnknown != (e.Source.ID == "a" || e.Source.ID == "e") {
				t.Fatalf("%s: wrong budget group for %s", tc.filter, e.ID)
			}
			got = append(got, e.Source.ID)
			if read.List.NextCursor == nil {
				break
			}
			if len(got) == len(tc.want) {
				t.Fatal("unexpected extra page")
			}
			v := q.Values()
			v.Set("cursor", *read.List.NextCursor)
			q, err = discovery.ParseQuery(v, time.Now())
			if err != nil {
				t.Fatal(err)
			}
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %v want %v", tc.filter, got, tc.want)
		}
	}
}
