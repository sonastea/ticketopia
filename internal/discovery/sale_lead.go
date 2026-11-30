package discovery

import (
	"time"

	"github.com/sonastea/ticketopia/internal/models"
)

// SaleLeadDays compares calendar dates in the event's zone, including across
// daylight-saving changes. Without a zone, compare UTC only for two instants.
func SaleLeadDays(start models.EventStart, sale models.PublicSale) (int, bool) {
	if start.DateTBA || start.DateTBD || sale.StartTBD || sale.Start == nil ||
		(start.DateTime != nil && sale.Start.After(*start.DateTime)) {
		return 0, false
	}
	loc := time.UTC
	local := false
	if start.Timezone != nil && *start.Timezone != "" && *start.Timezone != "Local" {
		if zone, ok := LoadZone(*start.Timezone); ok {
			loc, local = zone, true
		}
	}
	var eventDay time.Time
	if local && start.LocalDate != nil {
		var err error
		eventDay, err = time.Parse(time.DateOnly, *start.LocalDate)
		if err != nil {
			return 0, false
		}
	} else if start.DateTime != nil {
		y, m, d := start.DateTime.In(loc).Date()
		eventDay = time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	} else {
		return 0, false
	}
	y, m, d := sale.Start.In(loc).Date()
	saleDay := time.Date(y, m, d, 0, 0, 0, 0, time.UTC)
	days := int((eventDay.Unix() - saleDay.Unix()) / 86400)
	return days, days >= 0
}
