package discovery

import (
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/models"
)

func TestSaleLeadDays(t *testing.T) {
	at := time.Date(2026, 3, 8, 7, 30, 0, 0, time.UTC) // March 7 in LA
	end := at.Add(40 * time.Hour)
	date, zone, invalid := "2026-03-09", "America/Los_Angeles", "Invalid/Zone"
	sale := models.PublicSale{Start: &at}
	for _, test := range []struct {
		name  string
		start models.EventStart
		sale  models.PublicSale
		want  int
		ok    bool
	}{
		{"date only across DST", models.EventStart{LocalDate: &date, Timezone: &zone}, sale, 2, true},
		{"instants in UTC", models.EventStart{DateTime: &end}, sale, 1, true},
		{"same instant", models.EventStart{DateTime: &at}, sale, 0, true},
		{"late sale", models.EventStart{DateTime: &at}, models.PublicSale{Start: &end}, 0, false},
		{"unknown zone date only", models.EventStart{LocalDate: &date, Timezone: &invalid}, sale, 0, false},
		{"sale TBD", models.EventStart{DateTime: &end}, models.PublicSale{Start: &at, StartTBD: true}, 0, false},
		{"event TBD", models.EventStart{DateTime: &end, DateTBD: true}, sale, 0, false},
		{"event TBA", models.EventStart{DateTime: &end, DateTBA: true}, sale, 0, false},
		{"missing sale", models.EventStart{DateTime: &end}, models.PublicSale{}, 0, false},
		{"missing start", models.EventStart{}, sale, 0, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			days, ok := SaleLeadDays(test.start, test.sale)
			if ok != test.ok || ok && days != test.want {
				t.Fatalf("got (%d, %v), want (%d, %v)", days, ok, test.want, test.ok)
			}
		})
	}
}
