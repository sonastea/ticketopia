package persistence

import (
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/discovery"
	"github.com/sonastea/ticketopia/internal/kv"
	"github.com/sonastea/ticketopia/internal/models"
)

// A venue profile reads only stored listings at that venue: upcoming shows
// folded by name and soonest first (cancelled and add-ons left out), genres
// counted once per listing in the window, and each listing's first-observed
// price, not a later refresh.
func TestMariaDBVenueProfile(t *testing.T) {
	f := newMaria(t)
	f.migrate(t)
	p := f.open(t)
	auth := accounts.New(p.Accounts(), accountProviderFixture{})
	owner, _ := loginAccount(t, auth, "venue-profile-owner")
	now := time.Now().UTC()
	const venue = "ticketmaster:ProfileHall"
	execSQL(t, p.db, `INSERT INTO venues (venue_id,snapshot,first_seen,last_seen) VALUES (?,?,UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`, venue,
		`{"id":"ticketmaster:ProfileHall","name":"Profile Hall","timezone":"America/Los_Angeles","city":"Los Angeles","country_code":"US"}`)
	genre := func(id, name string) []models.Classification {
		return []models.Classification{{Primary: true, Segment: &models.NamedID{ID: "music", Name: "Music"}, Genre: &models.NamedID{ID: id, Name: name}}}
	}
	listing := func(id, name string, start time.Time, status string, classes []models.Classification, firstPrice, laterPrice string) {
		t.Helper()
		d := savedDetail(id)
		date := start.Format(time.DateOnly)
		d.Item.Name, d.Item.Status, d.Item.Classifications = name, status, classes
		d.Item.Start.DateTime, d.Item.Start.LocalDate = &start, &date
		d.Item.Start.Timezone = pointer("UTC")
		d.Item.PublicSale = models.PublicSale{}
		if firstPrice != "" {
			at := start.AddDate(0, 0, -21)
			d.Item.PublicSale.Start = &at
		}
		d.Item.Venues = []models.Venue{{ID: venue, Place: models.Place{Name: "Profile Hall"}}}
		if _, _, err := p.Saved().Save(t.Context(), owner.ID, d); err != nil {
			t.Fatal(err)
		}
		execSQL(t, p.db, `INSERT IGNORE INTO event_search_facets (event_id,kind,value) VALUES (?,'venue',?)`, d.Item.ID, venue)
		execSQL(t, p.db, `UPDATE event_snapshots SET data_as_of=UTC_TIMESTAMP(6) WHERE event_id=?`, d.Item.ID)
		// Replace whatever saving observed with the observations under test.
		db := f.runtime.Database
		execSQL(t, f.admin, `DELETE FROM `+db+`.event_observations WHERE event_id=?`, d.Item.ID)
		execSQL(t, f.admin, `DELETE FROM `+db+`.event_history_state WHERE event_id=?`, d.Item.ID)
		if firstPrice == "" {
			return
		}
		observe := func(at time.Time, price string) {
			e := d.Item
			e.PriceRanges = []models.PriceRange{{Currency: "USD", Min: &price}}
			data, _ := json.Marshal(e)
			execSQL(t, p.db, `INSERT INTO event_observations (event_id,observed_at,snapshot,changes) VALUES (?,?,?,'[]')`, d.Item.ID, at, string(data))
		}
		first := now.Add(-40 * 24 * time.Hour)
		observe(first, firstPrice)
		observe(now.Add(-time.Hour), laterPrice)
		data, _ := json.Marshal(d.Item)
		execSQL(t, p.db, `INSERT INTO event_history_state (event_id,first_seen,last_seen,snapshot) VALUES (?,?,?,?)`, d.Item.ID, first, now.Add(-time.Hour), string(data))
	}
	rock, jazz := genre("rock", "Rock"), genre("jazz", "Jazz")
	day := 24 * time.Hour
	// Upcoming: a three-night run, a single show, a cancelled show, an add-on.
	listing("VPRun1", "Long Run", now.Add(3*day), "onsale", rock, "30.00", "90.00")
	listing("VPRun2", "Long Run", now.Add(2*day), "onsale", rock, "30.00", "90.00")
	listing("VPRun3", "Long Run", now.Add(4*day), "onsale", rock, "30.00", "90.00")
	listing("VPSolo", "Solo Night", now.Add(day), "onsale", jazz, "50.00", "50.00")
	listing("VPGone", "Called Off", now.Add(day/2), "cancelled", jazz, "", "")
	listing("VPAddOn", "Parking Pass", now.Add(day), "onsale", []models.Classification{{Primary: true, Type: &models.NamedID{ID: models.UpsellType}}}, "", "")
	execSQL(t, p.db, `INSERT IGNORE INTO event_search_facets (event_id,kind,value) VALUES ('ticketmaster:VPAddOn','type',?)`, models.UpsellType)
	// An unannounced date never counts; an accented title is a different show.
	listing("VPTBA", "Maybe Someday", now.Add(5*day), "onsale", rock, "15.00", "15.00")
	execSQL(t, p.db, `UPDATE events SET date_tba=TRUE WHERE event_id='ticketmaster:VPTBA'`)
	listing("VPCafe", "Cafe Night", now.Add(6*day), "onsale", jazz, "", "")
	listing("VPCafeAccent", "Café Night", now.Add(7*day), "onsale", jazz, "", "")
	// The accented show's stored data is old: it is last-known.
	execSQL(t, p.db, `UPDATE event_snapshots SET data_as_of=UTC_TIMESTAMP(6)-INTERVAL 30 DAY WHERE event_id='ticketmaster:VPCafeAccent'`)
	// Past: within the year, one beyond it, and one at another venue.
	listing("VPPast1", "Old Favourite", now.Add(-30*day), "onsale", rock, "20.00", "20.00")
	listing("VPPast2", "Quiet Evening", now.Add(-60*day), "onsale", nil, "", "")
	listing("VPAncient", "Long Ago", now.Add(-400*day), "onsale", jazz, "99.00", "99.00")
	other := savedDetail("VPElsewhere")
	if _, _, err := p.Saved().Save(t.Context(), owner.ID, other); err != nil {
		t.Fatal(err)
	}

	cache := kv.NewMemory()
	t.Cleanup(func() { _ = cache.Close() })
	svc := discovery.New(t.Context(), cache, zerolog.Nop(), discovery.Config{Catalog: p.Discovery(), FreshFor: 24 * time.Hour})
	profile, err := svc.VenueProfile(t.Context(), venue)
	if err != nil {
		t.Fatal(err)
	}
	if profile.Venue.Name != "Profile Hall" || profile.Venue.ID != venue {
		t.Fatalf("venue: %+v", profile.Venue)
	}
	names := []string{}
	for _, s := range profile.Upcoming {
		names = append(names, s.Event.Name)
	}
	if len(profile.Upcoming) != 4 || names[0] != "Solo Night" || names[1] != "Long Run" || names[2] != "Cafe Night" || names[3] != "Café Night" ||
		profile.Upcoming[1].Dates != 3 || profile.Upcoming[1].Event.ID != "ticketmaster:VPRun2" || profile.UpcomingMore {
		t.Fatalf("upcoming: %v %+v", names, profile.Upcoming)
	}
	for _, s := range profile.Upcoming {
		if s.Event.Meta == nil || s.Event.Meta.Stale != (s.Event.ID == "ticketmaster:VPCafeAccent") {
			t.Fatalf("freshness of %s: %+v", s.Event.ID, s.Event.Meta)
		}
	}
	// Window: 3 run nights + solo + cancelled + 2 cafés + 2 past = 9; the
	// unannounced date, add-ons, the year-old show and other venues never count.
	g := profile.Genres
	if lead := profile.SaleLead; lead.Known != 5 || lead.MedianDays == nil || *lead.MedianDays != 21 {
		t.Fatalf("sale lead: %+v", lead)
	}
	// A corrected sale can become TBD even when the old timestamp remains.
	execSQL(t, p.db, `UPDATE event_snapshots SET snapshot=JSON_SET(snapshot,'$.public_sale.start_tbd',true) WHERE event_id='ticketmaster:VPSolo'`)
	corrected, err := svc.VenueProfile(t.Context(), venue)
	if err != nil || corrected.SaleLead.Known != 4 || corrected.SaleLead.MedianDays != nil {
		t.Fatalf("corrected sample: %+v, %v", corrected.SaleLead, err)
	}
	// Six leads of 0, 0, 0, 21, 21, 21 days. Keep legitimate same-day sales
	// and average the middle two rather than choosing one or rounding it.
	execSQL(t, p.db, `UPDATE event_snapshots SET snapshot=JSON_SET(snapshot,'$.public_sale.start',JSON_VALUE(snapshot,'$.start.date_time')) WHERE event_id IN ('ticketmaster:VPCafe','ticketmaster:VPCafeAccent','ticketmaster:VPRun1')`)
	even, err := svc.VenueProfile(t.Context(), venue)
	if err != nil || even.SaleLead.Known != 6 || even.SaleLead.MedianDays == nil || *even.SaleLead.MedianDays != 10.5 {
		t.Fatalf("even sample: %+v, %v", even.SaleLead, err)
	}
	sample, inline, err := svc.VenueSaleTiming(t.Context(), venue)
	if err != nil || sample.Listings != g.Listings || *sample.From != *g.From || *sample.To != *g.To ||
		inline.Known != even.SaleLead.Known || inline.MedianDays == nil || *inline.MedianDays != 10.5 {
		t.Fatalf("event disclosure differs from profile: %+v, %+v, %v", sample, inline, err)
	}
	if g.Listings != 9 || len(g.Items) != 2 || g.Items[0].Name != "Jazz" || g.Items[0].Count != 4 || g.Items[1].Name != "Rock" || g.Items[1].Count != 4 || g.Unknown != 1 || g.From == nil || g.Capped {
		t.Fatalf("genres: %+v", g)
	}
	// First-seen prices: 30, 30, 30, 50, 20 (never the later 90s); the
	// cancelled and unobserved listings are missing.
	pr := profile.Prices
	if !pr.Enough || pr.Currency != "USD" || *pr.Median != "30.00" || *pr.Low != "20.00" || *pr.High != "50.00" || pr.Priced != 5 || pr.Missing != 4 {
		t.Fatalf("prices: %+v", pr)
	}
	if _, err := svc.VenueProfile(t.Context(), "ticketmaster:NoSuchHall"); !errors.Is(err, discovery.ErrVenueNotFound) {
		t.Fatalf("unknown venue: %v", err)
	}
	// A venue stored only because someone followed it has no listings, so it
	// has no public profile and no link.
	execSQL(t, p.db, `INSERT INTO venues (venue_id,snapshot,first_seen,last_seen) VALUES ('ticketmaster:FollowedOnly','{"name":"Followed Only"}',UTC_TIMESTAMP(6),UTC_TIMESTAMP(6))`)
	if _, err := svc.VenueProfile(t.Context(), "ticketmaster:FollowedOnly"); !errors.Is(err, discovery.ErrVenueNotFound) {
		t.Fatalf("followed-only venue: %v", err)
	}
	if svc.VenueStored(t.Context(), "ticketmaster:FollowedOnly") || !svc.VenueStored(t.Context(), venue) {
		t.Fatal("VenueStored must require a stored listing")
	}
	// Keep the first price but group by the latest schedule. The first of
	// eleven Thursdays moves to Friday, giving ten priced shows on each side.
	thursday := now.AddDate(0, 0, int(time.Thursday-now.Weekday())+7)
	for i := range 20 {
		start, price := thursday, "10.00"
		if i >= 11 {
			start, price = thursday.AddDate(0, 0, 1), "20.00"
		}
		id := fmt.Sprintf("VPCompare%d", i)
		listing(id, "Comparison show", start, "onsale", jazz, price, "99.99")
		execSQL(t, f.admin, `UPDATE `+f.runtime.Database+`.event_observations SET snapshot=JSON_SET(snapshot,'$.price_ranges[0].type','standard') WHERE event_id=?`, "ticketmaster:"+id)
	}
	execSQL(t, p.db, `UPDATE events SET local_date=? WHERE event_id='ticketmaster:VPCompare0'`, thursday.AddDate(0, 0, 1).Format(time.DateOnly))
	profile, err = svc.VenueProfile(t.Context(), venue)
	if err != nil {
		t.Fatal(err)
	}
	comp := profile.Prices.ByDay
	if comp == nil || comp.MonThu.Priced != 10 || comp.MonThu.Median != "10.00" || comp.FriSun.Priced != 10 || comp.FriSun.Median != "20.00" {
		t.Fatalf("first prices by latest local date: %+v", comp)
	}
	listing("VPUnpriced", "No price", thursday, "onsale", jazz, "", "")
	listing("VPUTC", "Instant only", thursday, "onsale", jazz, "7.00", "7.00")
	execSQL(t, p.db, `UPDATE events SET local_date=NULL WHERE event_id='ticketmaster:VPUTC'`)
	profile, err = svc.VenueProfile(t.Context(), venue)
	if err != nil {
		t.Fatal(err)
	}
	after := profile.Prices.ByDay
	if after == nil || after.MonThu.Listings != comp.MonThu.Listings+1 || after.MonThu.Priced != comp.MonThu.Priced || after.FriSun != comp.FriSun {
		t.Fatalf("day denominators before %+v after %+v", comp, after)
	}
}

func TestMariaDBVenueSaleTimingCap(t *testing.T) {
	f := newMaria(t)
	f.migrate(t)
	p := f.open(t)
	db := f.runtime.Database
	execSQL(t, f.admin, `INSERT INTO `+db+`.events (event_id,name,source_url,local_date,timezone,date_tba,date_tbd,time_tba,no_specific_time,status,venues,artists,classifications,place)
 SELECT CONCAT('ticketmaster:cap',seq),'Busy venue','',IF(seq=1,'2026-02-01','2026-03-01'),'UTC',0,0,0,0,'onsale','[]','[]','[]','null' FROM `+db+`.seq_1_to_2001`)
	execSQL(t, f.admin, `INSERT INTO `+db+`.event_search_facets(event_id,kind,value) SELECT event_id,'venue','ticketmaster:busy' FROM `+db+`.events`)
	execSQL(t, f.admin, `INSERT INTO `+db+`.event_snapshots(event_id,snapshot,data_as_of) SELECT event_id,'{"public_sale":{"start":"2026-02-20T00:00:00Z","start_tbd":false}}',UTC_TIMESTAMP() FROM `+db+`.events`)
	// A snapshot written before placeholder normalization still belongs in the
	// denominator, but its projected timestamp must not count as a known sale.
	execSQL(t, f.admin, `UPDATE `+db+`.event_snapshots SET snapshot=JSON_SET(snapshot,'$.public_sale.start','1900-01-01T18:00:00Z') WHERE event_id='ticketmaster:cap2'`)
	begin := time.Now()
	sample, lead, err := p.Discovery().VenueSaleTiming(t.Context(), "ticketmaster:busy", "2026-01-01")
	t.Logf("2,001 listings, dates-only query and summarization: %s", time.Since(begin))
	if err != nil || !sample.Capped || sample.Listings != 2000 || *sample.From != "2026-03-01" || *sample.To != *sample.From ||
		lead.Known != 1999 || lead.MedianDays == nil || *lead.MedianDays != 9 {
		t.Fatalf("capped sample: %+v, %+v, %v", sample, lead, err)
	}
}
