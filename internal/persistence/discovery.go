package persistence

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sonastea/ticketopia/internal/discovery"
	"github.com/sonastea/ticketopia/internal/history"
	"github.com/sonastea/ticketopia/internal/models"
)

type DiscoveryRepository struct {
	db       *sql.DB
	timeout  time.Duration
	database string
}

func (p *Pool) Discovery() *DiscoveryRepository {
	return &DiscoveryRepository{p.db, p.config.QueryTimeout, p.config.Database}
}

const maxDiscoverCountEntries = 1024

type coverageStamp struct {
	status        string
	collectedDays int
	freshDays     int
	stale         bool
	refresh       bool
	dataAsOf      int64
	newestSuccess int64
	newestAttempt int64
	scopes        int
}

type discoverCountEntry struct {
	total     int
	writeGen  uint64
	coverage  coverageStamp
	expiresAt time.Time
}

var (
	discoverCatalogGen atomic.Uint64
	discoverCountsMu   sync.RWMutex
	discoverCounts     = map[string]discoverCountEntry{}
)

func invalidateDiscoverCounts() {
	discoverCatalogGen.Add(1)
}

// Generation counts this process's catalog writes, so the discovery service
// stops sharing a read taken before one (discovery.CatalogGeneration).
func (r *DiscoveryRepository) Generation() uint64 { return discoverCatalogGen.Load() }

var _ discovery.CatalogGeneration = (*DiscoveryRepository)(nil)

func (r *DiscoveryRepository) countCacheKey(q discovery.Query) string {
	dbKey := r.database
	if dbKey == "" {
		dbKey = fmt.Sprintf("%p", r.db)
	}
	return dbKey + "\x00" + q.CountKey()
}

func lookupDiscoverCount(key string, writeGen uint64, coverage coverageStamp, minTotal int, now time.Time) (int, bool) {
	discoverCountsMu.RLock()
	entry, exists := discoverCounts[key]
	discoverCountsMu.RUnlock()
	if !exists || entry.writeGen != writeGen || entry.coverage != coverage || !now.Before(entry.expiresAt) || entry.total < minTotal {
		return 0, false
	}
	return entry.total, true
}

func storeDiscoverCount(key string, total int, writeGen uint64, coverage coverageStamp, ttl time.Duration, now time.Time) {
	if discoverCatalogGen.Load() != writeGen {
		return
	}
	if ttl <= 0 {
		ttl = time.Minute
	}
	discoverCountsMu.Lock()
	if len(discoverCounts) >= maxDiscoverCountEntries {
		for k, v := range discoverCounts {
			if v.writeGen != writeGen || !now.Before(v.expiresAt) {
				delete(discoverCounts, k)
			}
		}
		if len(discoverCounts) >= maxDiscoverCountEntries {
			clear(discoverCounts)
		}
	}
	discoverCounts[key] = discoverCountEntry{
		total:     total,
		writeGen:  writeGen,
		coverage:  coverage,
		expiresAt: now.Add(ttl),
	}
	discoverCountsMu.Unlock()
}

var _ discovery.Catalog = (*DiscoveryRepository)(nil)
var _ discovery.SnapshotReader = (*DiscoveryRepository)(nil)

func searchPlaces(e models.Event) []models.Place {
	places := []models.Place{}
	if e.Place != nil {
		places = append(places, *e.Place)
	}
	for _, v := range e.Venues {
		places = append(places, v.Place)
	}
	return places
}

type searchFacet struct{ kind, value string }

func searchFacets(e models.Event) []searchFacet {
	facets := []searchFacet{}
	for _, a := range e.Artists {
		facets = append(facets, searchFacet{"artist", a.ID})
	}
	for _, v := range e.Venues {
		facets = append(facets, searchFacet{"venue", v.ID})
	}
	for _, c := range e.Classifications {
		if c.Segment != nil {
			facets = append(facets, searchFacet{"category", c.Segment.ID})
		}
		if c.Genre != nil {
			facets = append(facets, searchFacet{"genre", c.Genre.ID})
		}
		// Only the listing type Discover excludes is projected; other types
		// (Undefined on nearly every event) would only add rows.
		if c.Type != nil && c.Type.ID == models.UpsellType {
			facets = append(facets, searchFacet{"type", c.Type.ID})
		}
	}
	return facets
}

// runVenue keys a run by its first venue. A listing without one never folds.
// runName compares titles exactly: the column's collation would also join
// differently cased or accented titles ("Cafe" and "Café").
const (
	runVenue = `COALESCE(JSON_VALUE(e.venues,'$[0].id'),e.event_id)`
	runName  = `BINARY e.name`
	// runClock is a listing's announced local time, never a placeholder.
	runClock = `CASE WHEN e.time_tba=0 AND e.no_specific_time=0 AND e.local_time<>'' THEN e.local_time END`
)

// searchFrom returns the FROM and WHERE of a stored search over events e and
// event_snapshots s. A city and country search starts from that place's rows:
// otherwise MariaDB may read every snapshot in every city, then discard all
// but this one. The place key (event_id, city, country) keeps one row per event.
func searchFrom(q discovery.Query) (string, []any) {
	// A metro reads each member's place rows. An event can have places in two
	// members (venue and event place), so its IDs are made distinct first.
	if m, ok := q.Metro(); ok {
		where, args := searchWhere(q, false)
		head := make([]any, 0, len(m.Cities)+1+len(args))
		for _, city := range m.Cities {
			head = append(head, city)
		}
		head = append(head, m.Country)
		return ` FROM (SELECT DISTINCT event_id FROM event_search_places WHERE city IN (` + placeholders(len(m.Cities)) + `) AND country=?) p STRAIGHT_JOIN events e ON e.event_id=p.event_id STRAIGHT_JOIN event_snapshots s ON s.event_id=e.event_id WHERE ` + where, append(head, args...)
	}
	if q.City != "" && q.Country != "" {
		where, args := searchWhere(q, false)
		return ` FROM event_search_places p STRAIGHT_JOIN events e ON e.event_id=p.event_id STRAIGHT_JOIN event_snapshots s ON s.event_id=e.event_id WHERE p.city=? AND p.country=? AND ` + where, append([]any{q.City, q.Country}, args...)
	}
	where, args := searchWhere(q, true)
	return ` FROM events e JOIN event_snapshots s ON s.event_id=e.event_id WHERE ` + where, args
}

func searchWhere(q discovery.Query, place bool) (string, []any) {
	where, args := `e.local_date BETWEEN ? AND ? AND e.date_tba=0 AND e.date_tbd=0`, []any{q.StartDate, q.EndDate}
	if place && (q.City != "" || q.Country != "") {
		where += ` AND EXISTS (SELECT 1 FROM event_search_places p WHERE p.event_id=e.event_id`
		if q.City != "" {
			where += ` AND p.city=?`
			args = append(args, q.City)
		}
		if q.Country != "" {
			where += ` AND p.country=?`
			args = append(args, q.Country)
		}
		where += `)`
	}
	for _, f := range []struct{ kind, value string }{{"category", q.CategoryID}, {"genre", q.GenreID}, {"artist", q.ArtistID}, {"venue", q.VenueID}} {
		if f.value != "" {
			where += ` AND EXISTS (SELECT 1 FROM event_search_facets f WHERE f.event_id=e.event_id AND f.kind=? AND f.value=?)`
			args = append(args, f.kind, f.value)
		}
	}
	// Literal, case-insensitive substring matching includes short artist/venue
	// names that full-text stopword/minimum-word rules would silently discard.
	if q.Keyword != "" {
		pattern := "%" + strings.NewReplacer("=", "==", "%", "=%", "_", "=_").Replace(q.Keyword) + "%"
		where += ` AND (e.name LIKE ? ESCAPE '=' OR EXISTS (SELECT 1 FROM JSON_TABLE(e.artists,'$[*]' COLUMNS(name VARCHAR(1024) PATH '$.name')) a WHERE a.name LIKE ? ESCAPE '=') OR EXISTS (SELECT 1 FROM JSON_TABLE(e.venues,'$[*]' COLUMNS(name VARCHAR(1024) PATH '$.name')) v WHERE v.name LIKE ? ESCAPE '='))`
		args = append(args, pattern, pattern, pattern)
	}
	// Ticket add-ons are listed like events but are not events. The probe is a
	// primary-key lookup per candidate row.
	where += ` AND NOT EXISTS (SELECT 1 FROM event_search_facets x WHERE x.event_id=e.event_id AND x.kind='type' AND x.value=?)`
	args = append(args, models.UpsellType)
	return where, args
}

func discoverCountQuery(q discovery.Query) (string, []any) {
	from, args := searchFrom(q)
	if q.Budget != "" {
		if q.Fold == discovery.FoldRun {
			// Compare only the representative that will actually be displayed.
			return `SELECT COUNT(*) FROM (SELECT s.min_usd,ROW_NUMBER() OVER (PARTITION BY ` + runName + `,` + runVenue + ` ORDER BY e.local_date,COALESCE(e.local_time,''),e.event_id) rn` + from + `) r WHERE rn=1 AND (min_usd IS NULL OR min_usd<=CAST(? AS DECIMAL(3,0)))`, append(args, q.Budget)
		}
		return `SELECT COUNT(*)` + from + ` AND (s.min_usd IS NULL OR s.min_usd<=CAST(? AS DECIMAL(3,0)))`, append(args, q.Budget)
	}
	if q.Fold == discovery.FoldRun {
		return `SELECT COUNT(DISTINCT ` + runName + `,` + runVenue + `)` + from, args
	}
	return `SELECT COUNT(*)` + from, args
}

func discoverOrder(q discovery.Query, a string) string {
	switch q.Sort {
	case "date_desc":
		return a + `.local_date DESC,` + a + `.local_time DESC,` + a + `.name,` + a + `.event_id`
	case "name_asc":
		return a + `.name,` + a + `.local_date,` + a + `.local_time,` + a + `.event_id`
	}
	return a + `.local_date,` + a + `.local_time,` + a + `.name,` + a + `.event_id`
}

// discoverAfter is the keyset condition for rows after cursor, on alias a.
func discoverAfter(q discovery.Query, cursor *discovery.Cursor, a string) (string, []any) {
	if cursor == nil {
		return "", nil
	}
	clock := `COALESCE(` + a + `.local_time,'')`
	switch q.Sort {
	case "date_desc":
		return ` AND ` + a + `.local_date<=? AND (` + a + `.local_date<? OR (` + a + `.local_date=? AND (` + clock + `<? OR (` + clock + `=? AND (` + a + `.name,` + a + `.event_id)>(?,?)))))`,
			[]any{cursor.Date, cursor.Date, cursor.Date, cursor.Time, cursor.Time, cursor.Name, cursor.ID}
	case "name_asc":
		return ` AND ` + a + `.name>=? AND (` + a + `.name,` + a + `.local_date,` + clock + `,` + a + `.event_id)>(?,?,?,?)`,
			[]any{cursor.Name, cursor.Name, cursor.Date, cursor.Time, cursor.ID}
	}
	return ` AND ` + a + `.local_date>=? AND (` + a + `.local_date,` + clock + `,` + a + `.name,` + a + `.event_id)>(?,?,?,?)`,
		[]any{cursor.Date, cursor.Date, cursor.Time, cursor.Name, cursor.ID}
}

func discoverPageQuery(q discovery.Query, cursor *discovery.Cursor) (string, []any) {
	if q.Fold == discovery.FoldRun {
		return discoverRunPageQuery(q, cursor)
	}
	from, args := searchFrom(q)
	order := discoverOrder(q, "e")
	after, afterArgs := discoverAfter(q, cursor, "e")
	project, result := "", ""
	outerOrder := order
	if q.Budget != "" {
		project, result = ",s.min_usd IS NULL AS budget_unknown", ",e.budget_unknown"
		after, afterArgs = budgetAfter(q, cursor, "s", after, afterArgs)
		order = "budget_unknown," + order
		outerOrder = "e.budget_unknown," + outerOrder
	}
	from += after
	args = append(args, afterArgs...)
	// The derived table's ORDER BY only selects the page; join strategies such as
	// batched key access may return it in another order, so order the outer rows.
	return `SELECT s.snapshot,s.data_as_of,EXISTS(SELECT 1 FROM event_detail_tasks d WHERE d.event_id=e.event_id)` + result + ` FROM (SELECT e.event_id,e.local_date,e.local_time,e.name` + project + from + ` ORDER BY ` + order + ` LIMIT ?) e STRAIGHT_JOIN event_snapshots s ON s.event_id=e.event_id ORDER BY ` + outerOrder, append(args, q.Limit+1)
}

// A known-price cursor may advance into the unknown group regardless of date;
// once there, only the ordinary keyset within that group can advance.
func budgetAfter(q discovery.Query, cursor *discovery.Cursor, alias, after string, args []any) (string, []any) {
	col := alias + ".min_usd"
	unknown := col + " IS NULL"
	if cursor != nil && cursor.BudgetUnknown {
		return " AND " + unknown + after, args
	}
	return " AND (" + unknown + " OR (" + col + "<=CAST(? AS DECIMAL(3,0))" + after + "))", append([]any{q.Budget}, args...)
}

// discoverRunPageQuery pages over runs: listings with the same name at the
// same first venue, among the rows the filters match. Each run is listed as
// its earliest listing, so the keyset cursor keeps its ordinary shape. Runs
// are computed over every matching row, which the city and date filters bound.
func discoverRunPageQuery(q discovery.Query, cursor *discovery.Cursor) (string, []any) {
	from, args := searchFrom(q)
	// day_rn marks each run's first listing on a date, so run_days counts dates.
	price, bucket, result := "", "", ""
	order, outerOrder := discoverOrder(q, "x"), discoverOrder(q, "e")
	if q.Budget != "" {
		price, bucket, result = "s.min_usd,", ",x.min_usd IS NULL AS budget_unknown", ",e.budget_unknown"
		order, outerOrder = "budget_unknown,"+order, "e.budget_unknown,"+outerOrder
	}
	listings := `SELECT e.event_id,e.local_date,e.local_time,e.name,e.status,` + price + runName + ` AS run_name,` + runVenue + ` AS run_venue,` + runClock + ` AS run_clock,
 ROW_NUMBER() OVER (PARTITION BY ` + runName + `,` + runVenue + `,e.local_date ORDER BY COALESCE(e.local_time,''),e.event_id) AS day_rn` + from
	runs := `SELECT r.*,ROW_NUMBER() OVER (PARTITION BY r.run_name,r.run_venue ORDER BY r.local_date,COALESCE(r.local_time,''),r.event_id) AS rn,
 COUNT(*) OVER g AS run_count,SUM(r.day_rn=1) OVER g AS run_days,MAX(r.local_date) OVER g AS run_last,
 MIN(r.run_clock) OVER g AS run_first_time,MAX(r.run_clock) OVER g AS run_last_time,
 SUM(BINARY r.status IN ('cancelled','canceled','postponed','rescheduled')) OVER g AS run_changed
 FROM (` + listings + `) r WINDOW g AS (PARTITION BY r.run_name,r.run_venue)`
	after, afterArgs := discoverAfter(q, cursor, "x")
	if q.Budget != "" {
		after, afterArgs = budgetAfter(q, cursor, "x", after, afterArgs)
	}
	args = append(args, afterArgs...)
	page := `SELECT x.event_id,x.local_date,x.local_time,x.name,x.status,x.run_count,x.run_days,x.run_last,x.run_first_time,x.run_last_time,x.run_changed` + bucket + `
 FROM (` + runs + `) x WHERE x.rn=1` + after + ` ORDER BY ` + order + ` LIMIT ?`
	return `SELECT s.snapshot,s.data_as_of,EXISTS(SELECT 1 FROM event_detail_tasks d WHERE d.event_id=e.event_id),
 e.status,e.run_count,e.run_days,e.run_last,e.run_first_time,e.run_last_time,e.run_changed` + result + `
 FROM (` + page + `) e STRAIGHT_JOIN event_snapshots s ON s.event_id=e.event_id ORDER BY ` + outerOrder, append(args, q.Limit+1)
}

// runSummary is a folded row's Run, or nil for a run of one listing.
func runSummary(status string, count, days int, last string, first, lastTime sql.NullString, changed int) *models.Run {
	if count < 2 {
		return nil
	}
	run := &models.Run{Count: count, Days: days, LastDate: last, Changed: changed}
	switch status {
	case "cancelled", "canceled", "postponed", "rescheduled":
		run.Changed-- // the listed item shows its own status
	}
	if days == 1 && first.Valid && lastTime.Valid {
		run.FirstTime, run.LastTime = &first.String, &lastTime.String
	}
	return run
}

// A zero reference retains the database clock used by live coverage/leases.
// Benchmarks supply a fixed reference through the same repository read path.
func scheduledCoverageQuery(q discovery.Query, freshFor time.Duration, now time.Time) (string, []any) {
	cutoff, args := `?`, []any{now.Add(-freshFor).UTC()}
	if now.IsZero() {
		cutoff, args = `TIMESTAMPADD(MICROSECOND,-?,UTC_TIMESTAMP(6))`, []any{freshFor.Microseconds()}
	}
	// Case/accent-insensitive city matching can find several task identities
	// for one local date, so aggregate each date's newest evidence first.
	return `SELECT COUNT(success),COALESCE(SUM(fresh),0),MIN(success),MAX(success),MAX(attempt) FROM (SELECT MAX(last_success) AS success,MAX(last_success>=` + cutoff + ` AND last_failure='') AS fresh,MAX(last_attempt) AS attempt FROM collection_tasks WHERE city=? AND country=? AND local_date BETWEEN ? AND ? GROUP BY local_date) d`, append(args, q.City, q.Country, q.StartDate, q.EndDate)
}

func onDemandCoverageQuery(scope discovery.Query, freshFor time.Duration, now time.Time) (string, []any) {
	cutoff, clock, args := `?`, `?`, []any{now.Add(-freshFor).UTC()}
	if now.IsZero() {
		cutoff, clock, args = `TIMESTAMPADD(MICROSECOND,-?,UTC_TIMESTAMP(6))`, `UTC_TIMESTAMP(6)`, []any{freshFor.Microseconds()}
	}
	at := func() {
		if !now.IsZero() {
			args = append(args, now.UTC())
		}
	}
	at()
	args = append(args, scope.StartDate, scope.EndDate)
	at()
	// An enclosing scope that hit the provider cap may never reach the
	// requested dates; its cooldown cannot block the shorter-range remedy.
	return `SELECT last_success,data_as_of,status,last_success<` + cutoff + `,((next_refresh>` + clock + ` AND (status<>'limited' OR (start_date=? AND end_date=?))) OR COALESCE(lease_until>` + clock + `,0)) FROM discovery_scopes WHERE city=? AND country=? AND start_date<=? AND end_date>=? AND artist_id=? AND venue_id=? ORDER BY last_success DESC`, append(args, scope.City, scope.Country, scope.StartDate, scope.EndDate, scope.ArtistID, scope.VenueID)
}

func (r *DiscoveryRepository) Search(ctx context.Context, q discovery.Query, freshFor time.Duration) (discovery.CatalogRead, error) {
	return r.searchAt(ctx, q, freshFor, time.Time{})
}

func (r *DiscoveryRepository) searchAt(ctx context.Context, q discovery.Query, freshFor time.Duration, now time.Time) (discovery.CatalogRead, error) {
	coverageNow := now
	if now.IsZero() {
		now = time.Now()
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	read := discovery.CatalogRead{List: models.EventList{Items: []models.Event{}}}
	if q.Stored || q.Cursor != nil || q.Page > 0 {
		if !q.Stored || !q.ValidCursor() {
			return read, &discovery.ValidationError{Field: "cursor", Message: "invalid cursor or filters changed; start a new search"}
		}
	}
	writeGen := discoverCatalogGen.Load()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return read, safeError("discover read", err)
	}
	defer tx.Rollback()
	var cursor *discovery.Cursor
	if q.Cursor != nil {
		c := *q.Cursor
		if c.Name == "" {
			if err := tx.QueryRowContext(ctx, `SELECT name FROM events WHERE event_id=?`, c.ID).Scan(&c.Name); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return read, &discovery.ValidationError{Field: "cursor", Message: "invalid cursor or filters changed; start a new search"}
				}
				return read, safeError("discover cursor", err)
			}
		}
		cursor = &c
	}
	meta, refresh, stamp, due, err := areaCoverageAtTx(ctx, tx, q, freshFor, coverageNow)
	if err != nil {
		return read, safeError("discover coverage", err)
	}
	read.List.Meta, read.Refresh, read.RefreshScopes = meta, refresh, due
	// Fresh complete coverage dates the list itself. Retained events it omitted
	// (cancelled, moved or removed upstream) carry their own last-known meta
	// instead, so one unverifiable event cannot mark every page stale.
	covered := meta.Coverage != nil && meta.Coverage.Status == "complete" && !meta.Stale && !meta.DataAsOf.IsZero()
	pageSQL, pageArgs := discoverPageQuery(q, cursor)
	rows, err := tx.QueryContext(ctx, pageSQL, pageArgs...)
	if err != nil {
		return read, safeError("discover page", err)
	}
	hasMore := false
	for rows.Next() {
		if len(read.List.Items) == q.Limit {
			hasMore = true
			break
		}
		var data []byte
		var at time.Time
		var unconfirmed bool
		var event models.Event
		var run struct {
			status              string
			count, days, change int
			last                string
			first, lastTime     sql.NullString
		}
		fields := []any{&data, &at, &unconfirmed}
		if q.Fold == discovery.FoldRun {
			fields = append(fields, &run.status, &run.count, &run.days, &run.last, &run.first, &run.lastTime, &run.change)
		}
		if q.Budget != "" {
			fields = append(fields, &event.BudgetUnknown)
		}
		err = rows.Scan(fields...)
		if err != nil {
			break
		}
		if err = json.Unmarshal(data, &event); err != nil {
			break
		}
		if q.Fold == discovery.FoldRun {
			event.Run = runSummary(run.status, run.count, run.days, run.last, run.first, run.lastTime, run.change)
		}
		item := models.Freshness{DataAsOf: at, Stale: now.Sub(at) > freshFor || unconfirmed}
		event.Meta = &item
		read.List.Items = append(read.List.Items, event)
		if covered {
			continue
		}
		if read.List.Meta.DataAsOf.IsZero() || at.Before(read.List.Meta.DataAsOf) {
			read.List.Meta.DataAsOf = at
		}
		if item.Stale {
			read.List.Meta.Stale = true
		}
	}
	if err == nil {
		err = rows.Err()
	}
	rows.Close()
	if err != nil {
		return read, safeError("discover page", err)
	}
	cacheKey := r.countCacheKey(q)
	if cursor == nil && !hasMore {
		read.List.Total = len(read.List.Items)
		storeDiscoverCount(cacheKey, read.List.Total, writeGen, stamp, freshFor, now)
	} else {
		minTotal := q.Limit + 1
		if cursor != nil {
			if hasMore {
				minTotal = q.Limit + 2
			} else if len(read.List.Items) > 0 {
				minTotal = max(q.Limit+1, len(read.List.Items)+1)
			}
		}
		// A cursor's carried total is unversioned: after a restart or eviction
		// nothing proves the catalog is unchanged since it was minted, so a
		// cache miss recounts.
		cachedTotal, ok := lookupDiscoverCount(cacheKey, writeGen, stamp, minTotal, now)
		if ok && (cursor == nil || len(read.List.Items) > 0) {
			read.List.Total = cachedTotal
		} else {
			query, args := discoverCountQuery(q)
			if err := tx.QueryRowContext(ctx, query, args...).Scan(&read.List.Total); err != nil {
				return read, safeError("discover count", err)
			}
			storeDiscoverCount(cacheKey, read.List.Total, writeGen, stamp, freshFor, now)
		}
	}
	if hasMore {
		last := read.List.Items[len(read.List.Items)-1]
		var date, clock string
		if last.Start.LocalDate != nil {
			date = *last.Start.LocalDate
		}
		if last.Start.LocalTime != nil {
			clock = *last.Start.LocalTime
		}
		cursor := q.NextCursor(discovery.Cursor{Date: date, Time: clock, Name: last.Name, ID: last.ID, Total: read.List.Total, BudgetUnknown: last.BudgetUnknown})
		read.List.NextCursor = &cursor
	}
	read.List.Limited = read.List.Meta.Coverage.Status == "partial"
	return read, nil
}

// areaCoverageAtTx is coverageStampAtTx for a city or a metro. A metro is as
// covered as its least-covered member: complete only when every member is,
// dated by its oldest member's data, and in need of refresh if any member is.
// Its stamp changes whenever any member's receipts change.
// It also returns the members due for refresh; only those are collected.
func areaCoverageAtTx(ctx context.Context, tx *sql.Tx, q discovery.Query, freshFor time.Duration, now time.Time) (models.Freshness, bool, coverageStamp, []discovery.Query, error) {
	if _, ok := q.Metro(); !ok {
		meta, refresh, stamp, err := coverageStampAtTx(ctx, tx, q, freshFor, now)
		return meta, refresh, stamp, nil, err
	}
	var meta models.Freshness
	var stamp coverageStamp
	var due []discovery.Query
	refresh := false
	counts := map[string]int{}
	members := q.MemberQueries()
	for i, member := range members {
		m, r, s, err := coverageStampAtTx(ctx, tx, member, freshFor, now)
		if err != nil {
			return meta, false, stamp, nil, err
		}
		refresh = refresh || r
		if r {
			due = append(due, member)
		}
		counts[m.Coverage.Status]++
		if i == 0 || m.Coverage.CollectedDays < meta.Coverage.CollectedDays {
			meta.Coverage = &models.Coverage{Status: "", CollectedDays: m.Coverage.CollectedDays, TotalDays: m.Coverage.TotalDays}
		}
		if !m.DataAsOf.IsZero() && (meta.DataAsOf.IsZero() || m.DataAsOf.Before(meta.DataAsOf)) {
			meta.DataAsOf = m.DataAsOf
		}
		meta.Stale = meta.Stale || m.Stale
		stamp.newestSuccess += s.newestSuccess
		stamp.newestAttempt += s.newestAttempt
		stamp.scopes += s.scopes
		stamp.freshDays += s.freshDays
	}
	switch {
	case counts["complete"] == len(members):
		meta.Coverage.Status = "complete"
	case counts["not_collected"] == len(members):
		meta.Coverage.Status = "not_collected"
	case counts["partial"]+counts["not_collected"] > 0:
		meta.Coverage.Status = "partial"
	default:
		meta.Coverage.Status = "stale"
	}
	stamp.status, stamp.collectedDays, stamp.stale, stamp.refresh = meta.Coverage.Status, meta.Coverage.CollectedDays, meta.Stale, refresh
	if !meta.DataAsOf.IsZero() {
		stamp.dataAsOf = meta.DataAsOf.UTC().UnixMicro()
	}
	return meta, refresh, stamp, due, nil
}

func coverageTx(ctx context.Context, tx *sql.Tx, q discovery.Query, freshFor time.Duration) (models.Freshness, bool, error) {
	meta, refresh, _, err := coverageStampTx(ctx, tx, q, freshFor)
	return meta, refresh, err
}

func coverageStampTx(ctx context.Context, tx *sql.Tx, q discovery.Query, freshFor time.Duration) (models.Freshness, bool, coverageStamp, error) {
	return coverageStampAtTx(ctx, tx, q, freshFor, time.Time{})
}

func coverageStampAtTx(ctx context.Context, tx *sql.Tx, q discovery.Query, freshFor time.Duration, now time.Time) (models.Freshness, bool, coverageStamp, error) {
	queryNow := now
	if now.IsZero() {
		now = time.Now()
	}
	start, _ := time.Parse(time.DateOnly, q.StartDate)
	end, _ := time.Parse(time.DateOnly, q.EndDate)
	days := int(end.Sub(start)/(24*time.Hour)) + 1
	c := &models.Coverage{Status: "not_collected", TotalDays: days}
	meta := models.Freshness{Coverage: c}
	var stamp coverageStamp
	scope := q.CollectionScope()
	var count, fresh int
	var oldest, newestSuccess, newestAttempt sql.NullTime
	if q.City != "" && q.Country != "" {
		query, args := scheduledCoverageQuery(q, freshFor, queryNow)
		err := tx.QueryRowContext(ctx, query, args...).Scan(&count, &fresh, &oldest, &newestSuccess, &newestAttempt)
		if err != nil {
			return meta, false, stamp, err
		}
		c.CollectedDays = count
		if count > 0 {
			meta.DataAsOf = oldest.Time
			c.Status = "partial"
			// Collected days older than freshness are stale even before every
			// requested day has evidence.
			meta.Stale = fresh < count
		}
		if count == days {
			c.Status = "complete"
			meta.Stale = fresh < days
			if meta.Stale {
				c.Status = "stale"
			}
		}
		if newestSuccess.Valid {
			stamp.newestSuccess = newestSuccess.Time.UTC().UnixMicro()
		}
		if newestAttempt.Valid {
			stamp.newestAttempt = newestAttempt.Time.UTC().UnixMicro()
		}
		if fresh == days {
			stamp.status, stamp.collectedDays, stamp.freshDays, stamp.stale = c.Status, c.CollectedDays, fresh, meta.Stale
			if !meta.DataAsOf.IsZero() {
				stamp.dataAsOf = meta.DataAsOf.UTC().UnixMicro()
			}
			return meta, false, stamp, nil
		}
	}
	// A successfully collected enclosing on-demand range covers narrowed dates
	// and all local filters. Broader/other-country queries need their own evidence.
	query, args := onDemandCoverageQuery(scope, freshFor, queryNow)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return meta, false, stamp, err
	}
	defer rows.Close()
	refresh := true
	// Unsuccessful scopes sort in no particular order; report the newest attempt
	// rather than whichever row (perhaps an abandoned older range) comes last.
	var newestPartial time.Time
	// A complete scope settles coverage, but later rows still feed the count
	// stamp: another replica's newer receipt must invalidate cached totals.
	complete := false
	for rows.Next() {
		stamp.scopes++
		var success, at sql.NullTime
		var status string
		var old sql.NullBool
		var waiting bool
		if err := rows.Scan(&success, &at, &status, &old, &waiting); err != nil {
			return meta, false, stamp, err
		}
		if at.Valid && at.Time.UTC().UnixMicro() > stamp.newestAttempt {
			stamp.newestAttempt = at.Time.UTC().UnixMicro()
		}
		if success.Valid && success.Time.UTC().UnixMicro() > stamp.newestSuccess {
			stamp.newestSuccess = success.Time.UTC().UnixMicro()
		}
		if complete {
			continue
		}
		if success.Valid {
			if !old.Bool && status == "complete" {
				c.CollectedDays, c.Status = days, "complete"
				meta.DataAsOf, meta.Stale = success.Time, false
				complete = true
				continue
			}
			if c.CollectedDays < days || success.Time.After(meta.DataAsOf) {
				c.CollectedDays, c.Status = days, "stale"
				meta.DataAsOf, meta.Stale = success.Time, true
			}
		} else if at.Valid && c.CollectedDays < days && at.Time.After(newestPartial) {
			newestPartial = at.Time
			c.Status = "partial"
			meta.DataAsOf = at.Time
			meta.Stale = now.Sub(at.Time) >= freshFor || status == "failed"
		}
		if waiting {
			refresh = false
		}
	}
	if err := rows.Err(); err != nil {
		return meta, false, stamp, err
	}
	if complete {
		stamp.status, stamp.collectedDays, stamp.freshDays, stamp.stale, stamp.refresh = c.Status, c.CollectedDays, fresh, meta.Stale, false
		stamp.dataAsOf = meta.DataAsOf.UTC().UnixMicro()
		return meta, false, stamp, nil
	}
	if c.Status == "not_collected" {
		// Scheduled partial pages are evidence even before a complete day.
		var at sql.NullTime
		if err := tx.QueryRowContext(ctx, `SELECT MAX(p.collected_at) FROM collection_tasks t JOIN collection_runs r ON r.task_id=t.task_id JOIN collection_pages p ON p.run_id=r.run_id WHERE t.city=? AND t.country=? AND t.local_date BETWEEN ? AND ?`, q.City, q.Country, q.StartDate, q.EndDate).Scan(&at); err != nil {
			return meta, false, stamp, err
		}
		if at.Valid {
			c.Status = "partial"
			meta.DataAsOf = at.Time
			meta.Stale = true
		}
	}
	stamp.status, stamp.collectedDays, stamp.freshDays, stamp.stale, stamp.refresh = c.Status, c.CollectedDays, fresh, meta.Stale, refresh
	if !meta.DataAsOf.IsZero() {
		stamp.dataAsOf = meta.DataAsOf.UTC().UnixMicro()
	}
	return meta, refresh, stamp, nil
}

func newToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("collection ownership unavailable")
	}
	return hex.EncodeToString(b[:]), nil
}

func (r *DiscoveryRepository) ClaimSearch(ctx context.Context, q discovery.Query) (string, error) {
	q = q.CollectionScope()
	token, err := newToken()
	if err != nil {
		return "", err
	}
	err = historyTransaction(ctx, r.db, r.timeout, "discover claim", func(ctx context.Context, tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO discovery_scopes (scope_id,city,country,start_date,end_date,artist_id,venue_id) VALUES (?,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE scope_id=scope_id`, q.ScopeID(), q.City, q.Country, q.StartDate, q.EndDate, q.ArtistID, q.VenueID); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE discovery_scopes SET token=?,lease_until=TIMESTAMPADD(SECOND,30,UTC_TIMESTAMP(6)),last_attempt=UTC_TIMESTAMP(6),pages=0,low_total=0,high_total=0,status='running' WHERE scope_id=? AND next_refresh<=UTC_TIMESTAMP(6) AND (lease_until IS NULL OR lease_until<=UTC_TIMESTAMP(6))`, token, q.ScopeID())
		if err != nil {
			return err
		}
		n, err := result.RowsAffected()
		if n == 0 {
			token = ""
		}
		return err
	})
	return token, err
}

func lockSearch(ctx context.Context, tx *sql.Tx, q discovery.Query, token string) (int, error) {
	var pages int
	err := tx.QueryRowContext(ctx, `SELECT pages FROM discovery_scopes WHERE scope_id=? AND token=? AND lease_until>UTC_TIMESTAMP(6) FOR UPDATE`, q.ScopeID(), token).Scan(&pages)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, history.ErrLeaseLost
	}
	return pages, err
}

func (r *DiscoveryRepository) SearchPage(ctx context.Context, q discovery.Query, token string, page int, list models.EventList) error {
	if page < 0 || page >= 10 || list.Meta.Stale || list.Meta.DataAsOf.IsZero() || len(list.Items) > 100 || list.Total < 0 {
		return fmt.Errorf("invalid discover collection page")
	}
	// A page is an atomic batch of up to 100 observations/catalog projections,
	// not one ordinary read. Its deadline is also clipped by the caller's bounded
	// collection context; never retry an uncertain commit.
	return historyTransaction(ctx, r.db, max(r.timeout, 10*time.Second), "discover ingestion", func(ctx context.Context, tx *sql.Tx) error {
		pages, err := lockSearch(ctx, tx, q, token)
		if err != nil {
			return err
		}
		if page < pages {
			return nil
		}
		if page != pages {
			return fmt.Errorf("noncontiguous discover page")
		}
		ids, err := upsertPageSnapshotsTx(ctx, tx, list)
		if err != nil {
			return err
		}
		receipts := make([][]any, len(ids))
		for i, id := range ids {
			receipts[i] = []any{q.ScopeID(), id, token}
		}
		if err := insertRowsTx(ctx, tx, `INSERT INTO discovery_scope_events (scope_id,event_id,token) VALUES `, ` ON DUPLICATE KEY UPDATE token=VALUES(token)`, receipts); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `UPDATE discovery_scopes SET data_as_of=?,low_total=IF(pages=0,?,LEAST(low_total,?)),high_total=GREATEST(high_total,?),pages=pages+1,lease_until=TIMESTAMPADD(SECOND,30,UTC_TIMESTAMP(6)) WHERE scope_id=?`, list.Meta.DataAsOf.UTC(), list.Total, list.Total, list.Total, q.ScopeID())
		return err
	})
}

func (r *DiscoveryRepository) FinishSearch(ctx context.Context, q discovery.Query, token, status string, delay time.Duration) (string, error) {
	if (status != "complete" && status != "limited" && status != "partial" && status != "failed") || delay < time.Second || delay > 7*24*time.Hour {
		return "", fmt.Errorf("invalid discover outcome")
	}
	err := historyTransaction(ctx, r.db, r.timeout, "discover completion", func(ctx context.Context, tx *sql.Tx) error {
		pages, err := lockSearch(ctx, tx, q, token)
		if err != nil {
			return err
		}
		if status == "complete" {
			var low, high, distinct int
			if err := tx.QueryRowContext(ctx, `SELECT low_total,high_total,(SELECT COUNT(*) FROM discovery_scope_events WHERE scope_id=? AND token=?) FROM discovery_scopes WHERE scope_id=?`, q.ScopeID(), token, q.ScopeID()).Scan(&low, &high, &distinct); err != nil {
				return err
			}
			if pages == 0 || low != high || distinct != high {
				status = "partial"
			}
		}
		// Revisit only known events missing from this scope. No deletion/status
		// inference; detail calls are separately leased, paced and quota-accounted.
		if status == "complete" {
			if _, err := tx.ExecContext(ctx, `INSERT IGNORE INTO event_detail_tasks (event_id) SELECT event_id FROM discovery_scope_events WHERE scope_id=? AND token<>?`, q.ScopeID(), token); err != nil {
				return err
			}
			from, args := searchFrom(q.CollectionScope())
			args = append(args, q.ScopeID(), token)
			if _, err := tx.ExecContext(ctx, `INSERT IGNORE INTO event_detail_tasks (event_id) SELECT e.event_id`+from+` AND NOT EXISTS (SELECT 1 FROM discovery_scope_events current WHERE current.scope_id=? AND current.token=? AND current.event_id=e.event_id)`, args...); err != nil {
				return err
			}
		}
		_, err = tx.ExecContext(ctx, `UPDATE discovery_scopes SET token=NULL,lease_until=NULL,status=?,last_success=IF(?='complete',data_as_of,last_success),next_refresh=TIMESTAMPADD(MICROSECOND,?,UTC_TIMESTAMP(6)) WHERE scope_id=?`, status, status, delay.Microseconds(), q.ScopeID())
		return err
	})
	return status, err
}

func (r *DiscoveryRepository) Snapshot(ctx context.Context, id string) (models.EventDetail, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	detail, err := (&SavedRepository{r.db, r.timeout}).Snapshot(ctx, id)
	if err != nil {
		return detail, err
	}
	// Omitted events awaiting detail verification are last-known facts even
	// when the previous observation is still inside the usual freshness TTL.
	err = r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM event_detail_tasks WHERE event_id=?)`, id).Scan(&detail.Meta.Stale)
	if err != nil {
		return models.EventDetail{}, safeError("event confirmation", err)
	}
	return detail, nil
}

// Snapshots reads last-known public snapshots for display enrichment, such as
// Happening Now artwork. It is one bounded read with no provider work and no
// private joins; unknown or undecodable events are omitted.
func (r *DiscoveryRepository) Snapshots(ctx context.Context, ids []string) (map[string]models.Event, error) {
	events := map[string]models.Event{}
	ids = ids[:min(len(ids), discovery.MaxSnapshotBatch)]
	if len(ids) == 0 {
		return events, nil
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := r.db.QueryContext(ctx, `SELECT event_id,snapshot FROM event_snapshots WHERE event_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, args...)
	if err != nil {
		return events, safeError("event snapshots", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var data []byte
		if err := rows.Scan(&id, &data); err != nil {
			return events, safeError("event snapshots", err)
		}
		var event models.Event
		if json.Unmarshal(data, &event) == nil {
			events[id] = event
		}
	}
	if err := rows.Err(); err != nil {
		return events, safeError("event snapshots", err)
	}
	return events, nil
}

// Dates lists stored listings with e's name at e's first venue on local dates
// from through to, soonest first, at most limit. It is the run Discover folds,
// read for one event page; ticket add-ons, undated listings and listings that
// started before notBefore are omitted (a listing without an instant stays).
func (r *DiscoveryRepository) Dates(ctx context.Context, e models.Event, from, to string, notBefore time.Time, limit int) ([]models.EventDate, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	venue := e.ID
	if len(e.Venues) > 0 && e.Venues[0].ID != "" {
		venue = e.Venues[0].ID
	}
	dates := []models.EventDate{}
	// e.name=? uses the name index; the binary comparison keeps the run exact.
	err := queryRowsTx(ctx, r.db, `SELECT e.event_id,e.local_date,`+runClock+`,e.status FROM events e
 WHERE e.name=? AND `+runName+`=? AND `+runVenue+`=? AND e.local_date BETWEEN ? AND ? AND e.date_tba=0 AND e.date_tbd=0
 AND (e.start_utc IS NULL OR e.start_utc>=?)
 AND NOT EXISTS (SELECT 1 FROM event_search_facets x WHERE x.event_id=e.event_id AND x.kind='type' AND x.value=?)
 ORDER BY e.local_date,COALESCE(e.local_time,''),e.event_id LIMIT ?`,
		[]any{e.Name, e.Name, venue, from, to, notBefore.UTC(), models.UpsellType, limit}, func(rows *sql.Rows) error {
			var d models.EventDate
			var clock sql.NullString
			if err := rows.Scan(&d.ID, &d.LocalDate, &clock, &d.Status); err != nil {
				return err
			}
			if clock.Valid && clock.String != "" {
				d.LocalTime = &clock.String
			}
			dates = append(dates, d)
			return nil
		})
	if err != nil {
		return nil, safeError("event dates", err)
	}
	return dates, nil
}

func (r *DiscoveryRepository) Observe(ctx context.Context, d models.EventDetail) error {
	if d.Meta.Stale {
		return nil
	}
	args, data, err := prepareSnapshot(d)
	if err != nil {
		return err
	}
	return historyTransaction(ctx, r.db, r.timeout, "event observation", func(ctx context.Context, tx *sql.Tx) error { return upsertSnapshotTx(ctx, tx, d, args, data) })
}

func (r *DiscoveryRepository) History(ctx context.Context, id string, before time.Time, limit int) (*models.EventHistory, error) {
	if limit < 1 || limit > 100 {
		return nil, fmt.Errorf("history limit must be from 1 to 100")
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	h := &models.EventHistory{Changes: []models.EventChange{}}
	var changed sql.NullTime
	err := r.db.QueryRowContext(ctx, `SELECT first_seen,last_seen,last_changed FROM event_history_state WHERE event_id=?`, id).Scan(&h.FirstSeen, &h.LastSeen, &changed)
	if errors.Is(err, sql.ErrNoRows) {
		var exists int
		if err := r.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM events WHERE event_id=?`, id).Scan(&exists); err != nil {
			return nil, safeError("history read", err)
		}
		if exists == 0 {
			return nil, discovery.ErrNotFound
		}
		return nil, nil
	}
	if err != nil {
		return nil, safeError("history read", err)
	}
	if changed.Valid {
		h.LastChanged = &changed.Time
	}
	query, args := `SELECT observed_at,changes FROM event_observations WHERE event_id=? AND has_changes=1`, []any{id}
	if !before.IsZero() {
		query += ` AND observed_at<?`
		args = append(args, before.UTC())
	}
	query += ` ORDER BY observed_at DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, safeError("history changes", err)
	}
	defer rows.Close()
	n := 0
	var last time.Time
	for rows.Next() {
		var at time.Time
		var data []byte
		var changes []history.Change
		if err := rows.Scan(&at, &data); err != nil {
			return nil, safeError("history changes", err)
		}
		if n == limit {
			h.NextBefore = &last
			break
		}
		n++
		last = at
		if err := json.Unmarshal(data, &changes); err != nil {
			return nil, fmt.Errorf("invalid history changes")
		}
		for _, c := range changes {
			summary := history.ChangeSummary(c)
			h.Changes = append(h.Changes, models.EventChange{ObservedAt: at, Kind: c.Kind, Summary: summary, Before: c.Before, After: c.After})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, safeError("history changes", err)
	}
	rows.Close()
	ids := map[string]bool{}
	for _, c := range h.Changes {
		if c.Kind == "venue" {
			var before []string
			if json.Unmarshal(c.Before, &before) == nil {
				for _, id := range before {
					ids[id] = true
				}
			}
		}
	}
	if len(ids) > 0 {
		args := []any{}
		for id := range ids {
			args = append(args, id)
		}
		names := map[string]string{}
		rows, err := r.db.QueryContext(ctx, `SELECT venue_id,JSON_UNQUOTE(JSON_EXTRACT(snapshot,'$.name')) FROM venues WHERE venue_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(args)), ",")+`)`, args...)
		if err != nil {
			return nil, safeError("history venues", err)
		}
		for rows.Next() {
			var id, name string
			if err := rows.Scan(&id, &name); err != nil {
				rows.Close()
				return nil, safeError("history venues", err)
			}
			names[id] = name
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, safeError("history venues", err)
		}
		for i, c := range h.Changes {
			if c.Kind != "venue" {
				continue
			}
			var before []string
			if json.Unmarshal(c.Before, &before) != nil || len(before) == 0 {
				continue
			}
			for j, id := range before {
				if names[id] != "" {
					before[j] = names[id]
				}
			}
			h.Changes[i].Summary = "Moved from " + strings.Join(before, ", ")
		}
	}
	return h, nil
}

// OperationalStatus is an operator-only aggregate. It exposes no key hashes,
// account identities, search keywords, or raw provider errors.
func (r *DiscoveryRepository) OperationalStatus(ctx context.Context, freshFor time.Duration) (map[string]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	result := map[string]int64{}
	for _, item := range []struct {
		name, query string
		args        []any
	}{
		{"collected_days", `SELECT COUNT(*) FROM collection_tasks WHERE last_success IS NOT NULL`, nil},
		{"stale_days", `SELECT COUNT(*) FROM collection_tasks WHERE last_success IS NULL OR last_success<TIMESTAMPADD(MICROSECOND,-?,UTC_TIMESTAMP(6))`, []any{freshFor.Microseconds()}},
		{"failed_days", `SELECT COUNT(*) FROM collection_tasks WHERE last_failure<>''`, nil},
		{"on_demand_scopes", `SELECT COUNT(*) FROM discovery_scopes`, nil},
		{"stale_scopes", `SELECT COUNT(*) FROM discovery_scopes WHERE last_success IS NULL OR last_success<TIMESTAMPADD(MICROSECOND,-?,UTC_TIMESTAMP(6))`, []any{freshFor.Microseconds()}},
		{"partial_scopes", `SELECT COUNT(*) FROM discovery_scopes WHERE status IN ('limited','partial') OR (status='running' AND lease_until<UTC_TIMESTAMP(6))`, nil},
		{"failed_scopes", `SELECT COUNT(*) FROM discovery_scopes WHERE status='failed'`, nil},
		{"pending_details", `SELECT COUNT(*) FROM event_detail_tasks`, nil},
		{"failed_details", `SELECT COUNT(*) FROM event_detail_tasks WHERE last_failure<>''`, nil},
		{"quota_used", `SELECT COALESCE(SUM(used),0) FROM provider_budgets WHERE window_start>TIMESTAMPADD(HOUR,-24,UTC_TIMESTAMP(6))`, nil},
		{"quota_budget", `SELECT COALESCE(SUM(budget),0) FROM provider_budgets WHERE window_start>TIMESTAMPADD(HOUR,-24,UTC_TIMESTAMP(6))`, nil},
		{"provider_cooldowns", `SELECT COUNT(*) FROM provider_budgets WHERE blocked_until>UTC_TIMESTAMP(6)`, nil},
	} {
		var n int64
		if err := r.db.QueryRowContext(ctx, item.query, item.args...).Scan(&n); err != nil {
			return nil, safeError("collection status", err)
		}
		result[item.name] = n
	}
	return result, nil
}
