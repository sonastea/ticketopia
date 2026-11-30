package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/sonastea/ticketopia/internal/discovery"
	"github.com/sonastea/ticketopia/internal/models"
)

// venueListingCap bounds the listings one profile summarizes: the newest
// within the window. A venue rarely lists this many in a year.
const venueListingCap = 2000

// venueGenreItems is how many genres a profile names before "other".
const venueGenreItems = 6

// venueListings selects the venue's stored listings with an announced date,
// without Ticketmaster upsell add-ons, from the search facets (search_facet
// index). Facets come only from stored listings, never from follows.
const venueListings = ` FROM event_search_facets f STRAIGHT_JOIN events e ON e.event_id=f.event_id
 WHERE f.kind='venue' AND f.value=? AND e.date_tba=0 AND e.date_tbd=0
 AND NOT EXISTS(SELECT 1 FROM event_search_facets u WHERE u.event_id=e.event_id AND u.kind='type' AND u.value=?)`

// venueDay is a listing's local date, or its UTC date when only the instant
// is known; venueTime its announced local time, sorting untimed ones last.
const (
	venueDay  = `COALESCE(e.local_date,DATE_FORMAT(e.start_utc,'%Y-%m-%d'))`
	venueTime = `COALESCE(` + runClock + `,'99')`
)

// Both venue reads take the same bounded window before joining snapshot data.
func venueSampleWindow(columns string) string {
	return `SELECT e.event_id,e.local_date,e.start_utc,e.timezone,` + columns + venueDay + ` day` + venueListings + ` AND ` + venueDay + `>=? ORDER BY day DESC,e.event_id LIMIT ?`
}

type venueSaleDates struct {
	instant    *time.Time
	zone, sale *string
}

func (d venueSaleDates) appendLead(leads []int, localDate string) []int {
	if d.sale == nil {
		return leads
	}
	at, err := time.Parse(time.RFC3339Nano, *d.sale)
	if err != nil {
		return leads
	}
	start := models.EventStart{DateTime: d.instant, Timezone: d.zone}
	if localDate != "" {
		start.LocalDate = &localDate
	}
	if days, ok := discovery.SaleLeadDays(start, models.PublicSale{Start: &at}); ok {
		return append(leads, days)
	}
	return leads
}

func summarizeSaleLeads(leads []int) models.VenueSaleLead {
	out := models.VenueSaleLead{Known: len(leads)}
	if n := len(leads); n >= models.MinVenueSaleLeads {
		slices.Sort(leads)
		median := float64(leads[(n-1)/2]+leads[n/2]) / 2
		out.MedianDays = &median
	}
	return out
}

func countVenueDay(sample *models.VenueGenreMix, day string) bool {
	if sample.Listings == venueListingCap {
		sample.Capped = true
		return false
	}
	sample.Listings++
	if sample.To == nil {
		sample.To = &day
	}
	sample.From = &day
	return true
}

// VenueSaleTiming only reads dates. The event disclosure needs neither
// upcoming shows nor price observations, genre counts, or account data.
func (r *DiscoveryRepository) VenueSaleTiming(ctx context.Context, id, since string) (models.VenueGenreMix, models.VenueSaleLead, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	var sample models.VenueGenreMix
	var leads []int
	err := queryRowsTx(ctx, r.db, `SELECT w.day,COALESCE(w.local_date,''),w.start_utc,w.timezone,s.public_sale_start
 FROM (`+venueSampleWindow("")+`) w LEFT JOIN event_snapshots s ON s.event_id=w.event_id ORDER BY w.day DESC,w.event_id`,
		[]any{id, models.UpsellType, since, venueListingCap + 1}, func(rows *sql.Rows) error {
			var day, localDate string
			var dates venueSaleDates
			if err := rows.Scan(&day, &localDate, &dates.instant, &dates.zone, &dates.sale); err != nil {
				return err
			}
			if countVenueDay(&sample, day) {
				leads = dates.appendLead(leads, localDate)
			}
			return nil
		})
	if err != nil {
		return sample, models.VenueSaleLead{}, safeError("venue sale timing", err)
	}
	return sample, summarizeSaleLeads(leads), nil
}

// VenueStored reports whether the venue has a stored record and at least one
// stored listing, so its profile exists. A follow alone stores the record but
// never a listing, so it never makes a venue's profile public.
func (r *DiscoveryRepository) VenueStored(ctx context.Context, id string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	var stored bool
	err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM venues WHERE venue_id=?) AND EXISTS(SELECT 1 FROM event_search_facets WHERE kind='venue' AND value=?)`, id, id).Scan(&stored)
	if err != nil {
		return false, safeError("venue lookup", err)
	}
	return stored, nil
}

// VenueProfile reads one stored venue in a single consistent snapshot: its
// next upcoming shows (one per exact name, soonest first by local date and
// time, cancelled listings left out, each with Discover's freshness), and for
// the newest listings dated from since (capped), a primary-genre count and
// each listing's first-observed price ranges (nil when collection never
// observed it). Unknown venues, and venues without a stored listing, are
// discovery.ErrVenueNotFound.
func (r *DiscoveryRepository) VenueProfile(ctx context.Context, id string, now time.Time, since string, upcoming int, freshFor time.Duration) (models.VenueProfile, []discovery.VenueListingPrice, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	var p models.VenueProfile
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return p, nil, safeError("venue profile", err)
	}
	defer tx.Rollback()
	var data []byte
	var listed bool
	err = tx.QueryRowContext(ctx, `SELECT snapshot,EXISTS(SELECT 1 FROM event_search_facets WHERE kind='venue' AND value=?) FROM venues WHERE venue_id=?`, id, id).Scan(&data, &listed)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !listed) {
		return p, nil, discovery.ErrVenueNotFound
	}
	if err != nil {
		return p, nil, safeError("venue profile", err)
	}
	var v models.Venue
	if json.Unmarshal(data, &v) != nil {
		return p, nil, &discovery.UnavailableError{RetryAfter: time.Minute}
	}
	v.ID = id
	p.Venue = models.VenueTarget(v)

	// Upcoming: started listings are past; a date-only one lasts through its
	// own local day where its zone is known, else through yesterday in UTC,
	// so it never leaves early.
	utc := now.UTC()
	yesterday := utc.AddDate(0, 0, -1).Format(time.DateOnly)
	type show struct {
		id    string
		dates int
		meta  models.Freshness
	}
	shows := []show{}
	err = queryRowsTx(ctx, tx, `SELECT x.event_id,x.dates,s.data_as_of,EXISTS(SELECT 1 FROM event_detail_tasks d WHERE d.event_id=x.event_id),s.snapshot FROM (
 SELECT l.event_id,l.day,l.clock,ROW_NUMBER() OVER (PARTITION BY l.name ORDER BY l.day,l.clock,l.event_id) rn,COUNT(*) OVER (PARTITION BY l.name) dates
 FROM (SELECT e.event_id,`+runName+` name,`+venueDay+` day,`+venueTime+` clock`+venueListings+`
  AND e.status NOT IN ('cancelled','canceled')
  AND (e.start_utc>=? OR (e.start_utc IS NULL AND e.local_date IS NOT NULL
   AND e.local_date>=COALESCE(DATE(CONVERT_TZ(?,'+00:00',e.timezone)),?)))) l
) x JOIN event_snapshots s ON s.event_id=x.event_id WHERE x.rn=1 ORDER BY x.day,x.clock,x.event_id LIMIT ?`,
		[]any{id, models.UpsellType, utc, utc, yesterday, upcoming + 1}, func(rows *sql.Rows) error {
			var sh show
			var unconfirmed bool
			var snapshot []byte
			if err := rows.Scan(&sh.id, &sh.dates, &sh.meta.DataAsOf, &unconfirmed, &snapshot); err != nil {
				return err
			}
			// As stored Discover rows: last-known when old or awaiting a check.
			sh.meta.Stale = now.Sub(sh.meta.DataAsOf) > freshFor || unconfirmed
			if len(shows) < upcoming {
				var e models.Event
				if err := json.Unmarshal(snapshot, &e); err != nil {
					return err
				}
				meta := sh.meta
				e.Meta = &meta
				p.Upcoming = append(p.Upcoming, models.VenueShow{Event: e, Dates: sh.dates})
			}
			shows = append(shows, sh)
			return nil
		})
	if err != nil {
		return p, nil, safeError("venue profile", err)
	}
	if p.Upcoming == nil {
		p.Upcoming = []models.VenueShow{}
	}
	p.UpcomingMore = len(shows) > upcoming

	// The window's newest listings, read once: genres and prices come from
	// the same rows, so their counts always agree.
	prices := []discovery.VenueListingPrice{}
	genres := map[string]*models.VenueGenre{}
	order := []string{}
	named := 0
	var leads []int
	err = queryRowsTx(ctx, tx, `SELECT w.day,COALESCE(w.local_date,''),w.classifications,JSON_EXTRACT(o.snapshot,'$.price_ranges'),w.start_utc,w.timezone,s.public_sale_start FROM (
 `+venueSampleWindow("e.classifications,")+`) w
 LEFT JOIN event_snapshots s ON s.event_id=w.event_id
 LEFT JOIN event_history_state h ON h.event_id=w.event_id LEFT JOIN event_observations o ON o.event_id=h.event_id AND o.observed_at=h.first_seen
 ORDER BY w.day DESC,w.event_id`,
		[]any{id, models.UpsellType, since, venueListingCap + 1}, func(rows *sql.Rows) error {
			var day, localDate string
			var classes, raw []byte
			var dates venueSaleDates
			if err := rows.Scan(&day, &localDate, &classes, &raw, &dates.instant, &dates.zone, &dates.sale); err != nil {
				return err
			}
			if !countVenueDay(&p.Genres, day) {
				return nil
			}
			leads = dates.appendLead(leads, localDate)
			if g := primaryGenre(classes); g != nil {
				if genres[g.ID] == nil {
					genres[g.ID], order = &models.VenueGenre{ID: g.ID, Name: g.Name}, append(order, g.ID)
				}
				genres[g.ID].Count++
				named++
			}
			var ranges []models.PriceRange
			if raw != nil && json.Unmarshal(raw, &ranges) != nil {
				ranges = nil
			}
			prices = append(prices, discovery.VenueListingPrice{LocalDate: localDate, Ranges: ranges})
			return nil
		})
	if err != nil {
		return p, nil, safeError("venue profile", err)
	}
	p.Genres.Items, p.Genres.Other = topGenres(genres, order, venueGenreItems)
	p.Genres.Unknown = p.Genres.Listings - named
	p.SaleLead = summarizeSaleLeads(leads)
	return p, prices, nil
}

// primaryGenre is the first primary classification's genre; Ticketmaster's
// "Undefined" (or a missing genre) is unknown.
func primaryGenre(data []byte) *models.NamedID {
	var classes []models.Classification
	if json.Unmarshal(data, &classes) != nil {
		return nil
	}
	for _, c := range classes {
		if !c.Primary {
			continue
		}
		if c.Genre == nil || c.Genre.ID == "" || c.Genre.Name == "" || c.Genre.Name == "Undefined" {
			return nil
		}
		return c.Genre
	}
	return nil
}

// topGenres names the n most common genres (ties by name, then ID) and
// counts the rest.
func topGenres(genres map[string]*models.VenueGenre, order []string, n int) ([]models.VenueGenre, int) {
	all := make([]models.VenueGenre, 0, len(order))
	for _, id := range order {
		all = append(all, *genres[id])
	}
	slices.SortFunc(all, func(a, b models.VenueGenre) int {
		if a.Count != b.Count {
			return b.Count - a.Count
		}
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	other := 0
	if len(all) > n {
		for _, g := range all[n:] {
			other += g.Count
		}
		all = all[:n]
	}
	return all, other
}
