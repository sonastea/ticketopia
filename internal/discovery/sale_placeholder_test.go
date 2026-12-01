package discovery

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/sonastea/ticketopia/internal/models"
)

func TestPublicSalePlaceholder(t *testing.T) {
	for _, tc := range []struct {
		value string
		known bool
	}{
		{"1900-01-01T06:00:00Z", false},
		{"1900-01-01T18:00:00Z", false},
		{"1899-12-31T22:00:00-08:00", false}, // same instant as the first
		{"2025-01-01T18:00:00Z", true},
	} {
		t.Run(tc.value, func(t *testing.T) {
			var raw providerEvent
			raw.Sales.Public.StartDateTime = tc.value
			if got := normalizeEvent(raw).PublicSale.Start != nil; got != tc.known {
				t.Errorf("provider known = %v", got)
			}
			var stored models.Event
			err := json.Unmarshal([]byte(`{"public_sale":{"start":"`+tc.value+`","end":"2026-12-01T18:00:00Z"}}`), &stored)
			if err != nil || (stored.PublicSale.Start != nil) != tc.known || stored.PublicSale.End == nil {
				t.Errorf("stored sale = %+v, %v", stored.PublicSale, err)
			}
			at, _ := time.Parse(time.RFC3339, tc.value)
			event := time.Date(2026, 12, 1, 19, 0, 0, 0, time.UTC)
			if _, ok := SaleLeadDays(models.EventStart{DateTime: &event}, models.PublicSale{Start: &at}); ok != tc.known {
				t.Errorf("venue lead counted = %v", ok)
			}
		})
	}
}
