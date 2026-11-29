package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/discovery"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/passport"
	"github.com/sonastea/ticketopia/internal/radar"
)

// PassportRepository reads a person's passport from their own records and
// stores their optional next discovery.
type PassportRepository struct {
	db      *sql.DB
	timeout time.Duration
}

func (p *Pool) Passport() *PassportRepository {
	return &PassportRepository{p.db, p.config.QueryTimeout}
}

var _ passport.Repository = (*PassportRepository)(nil)

// passportCandidates is how many venues and genres around the city are read
// before those already in the passport are left out.
const passportCandidates = 100

// passportArtistWindow is how far back a followed artist's listings count
// toward their genre, bounding the read for artists with long histories.
const passportArtistWindow = 2 * 365 * 24 * time.Hour

// passportUpcomingRows bounds the goal's listings read before one per name
// is kept.
const passportUpcomingRows = 40

// Read takes one read-only snapshot of the person's actions, follows, goal,
// the goal's upcoming listings and nearby candidates.
func (r *PassportRepository) Read(ctx context.Context, owner string, now time.Time, freshFor time.Duration, scopeOf func(accounts.Preferences) radar.Scope) (passport.Dataset, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	d := passport.Dataset{Profiles: map[string]bool{}}
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return d, safeError("passport read", err)
	}
	defer tx.Rollback()
	a, err := scanAccount(tx.QueryRowContext(ctx, `SELECT `+accountColumns+` FROM accounts WHERE account_id=?`, owner))
	if err != nil {
		return d, err
	}
	d.Preferences = a.Preferences

	// Every event the person saved, marked Interested (any stage) or still
	// recommends, once each, with the listing's venues and classifications.
	err = queryRowsTx(ctx, tx, `SELECT a.event_id,e.venues,e.classifications,a.saved_at,a.stage,a.interested_at,a.recommended_at FROM (
 SELECT x.event_id,MIN(x.saved_at) saved_at,MAX(x.stage) stage,MIN(x.interested_at) interested_at,MIN(x.recommended_at) recommended_at FROM (
  SELECT event_id,saved_at,NULL stage,NULL interested_at,NULL recommended_at FROM saved_events WHERE account_id=?
  UNION ALL SELECT event_id,NULL,CAST(stage AS CHAR),interested_at,NULL FROM event_interests WHERE account_id=?
  UNION ALL SELECT event_id,NULL,NULL,NULL,recommended_at FROM event_recommendations WHERE account_id=? AND withdrawn_at IS NULL
 ) x GROUP BY x.event_id) a JOIN events e ON e.event_id=a.event_id`,
		[]any{owner, owner, owner}, func(rows *sql.Rows) error {
			var a passport.Action
			var venues, classes []byte
			var stage sql.NullString
			if err := rows.Scan(&a.EventID, &venues, &classes, &a.SavedAt, &stage, &a.InterestedAt, &a.RecommendedAt); err != nil {
				return err
			}
			// Listings whose stored metadata can't be read add nothing.
			if json.Unmarshal(venues, &a.Venues) != nil || json.Unmarshal(classes, &a.Classifications) != nil {
				return nil
			}
			a.Stage = stage.String
			d.Actions = append(d.Actions, a)
			return nil
		})
	if err != nil {
		return d, safeError("passport actions", err)
	}
	ids, seen := []string{}, map[string]bool{}
	addID := func(id string) {
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	for _, a := range d.Actions {
		for _, v := range a.Venues {
			addID(v.ID)
		}
	}

	var g passport.Goal
	var category sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT kind,target_id,category_id,name,location,chosen_at FROM passport_goals WHERE account_id=?`, owner).
		Scan(&g.Kind, &g.ID, &category, &g.Name, &g.Location, &g.ChosenAt)
	switch {
	case errors.Is(err, sql.ErrNoRows):
	case err != nil:
		return d, safeError("passport goal", err)
	default:
		g.CategoryID = category.String
		d.Goal = &g
		if g.Kind == passport.KindVenue {
			addID(g.ID)
		}
	}

	err = queryRowsTx(ctx, tx, `SELECT f.venue_id,f.followed_at,v.snapshot FROM venue_follows f JOIN venues v ON v.venue_id=f.venue_id WHERE f.account_id=?`,
		[]any{owner}, func(rows *sql.Rows) error {
			var f passport.VenueFollow
			var data []byte
			if err := rows.Scan(&f.Venue.ID, &f.FollowedAt, &data); err != nil {
				return err
			}
			var v models.Venue
			if json.Unmarshal(data, &v) == nil {
				v.ID = f.Venue.ID
				f.Venue = models.VenueTarget(v)
			}
			d.VenueFollows = append(d.VenueFollows, f)
			addID(f.Venue.ID)
			return nil
		})
	if err != nil {
		return d, safeError("passport follows", err)
	}
	// A venue has a public profile with a stored record and listing.
	for start := 0; start < len(ids); start += 500 {
		batch := ids[start:min(start+500, len(ids))]
		args := make([]any, len(batch))
		for i, id := range batch {
			args[i] = id
		}
		err = queryRowsTx(ctx, tx, `SELECT v.venue_id FROM venues v WHERE v.venue_id IN (`+placeholders(len(batch))+`) AND EXISTS(SELECT 1 FROM event_search_facets f WHERE f.kind='venue' AND f.value=v.venue_id)`,
			args, func(rows *sql.Rows) error {
				var id string
				err := rows.Scan(&id)
				d.Profiles[id] = true
				return err
			})
		if err != nil {
			return d, safeError("passport profiles", err)
		}
	}
	for i := range d.VenueFollows {
		d.VenueFollows[i].Profile = d.Profiles[d.VenueFollows[i].Venue.ID]
	}
	if d.Goal != nil && d.Goal.Kind == passport.KindVenue {
		d.Goal.Profile = d.Profiles[d.Goal.ID]
	}

	// Each followed artist's primary genres across their stored listings
	// dated within the artist window, add-ons left out; the most-listed one
	// counts.
	type artistGenre struct {
		passport.ArtistGenre
		n int
	}
	best := map[string]artistGenre{}
	order := []string{}
	err = queryRowsTx(ctx, tx, `SELECT af.artist_id,af.followed_at,j.gid,MAX(j.gname),MAX(j.sid),COUNT(*) n
 FROM artist_follows af JOIN event_search_facets f ON f.kind='artist' AND f.value=af.artist_id JOIN events e ON e.event_id=f.event_id,
 JSON_TABLE(e.classifications,'$[*]' COLUMNS(p VARCHAR(8) PATH '$.primary',gid VARCHAR(300) PATH '$.genre.id',gname VARCHAR(300) PATH '$.genre.name',sid VARCHAR(300) PATH '$.segment.id')) j
 WHERE af.account_id=? AND e.local_date>=? AND j.p='true' AND j.gid IS NOT NULL AND j.gid<>'' AND j.gname IS NOT NULL AND j.gname<>'Undefined'
 AND NOT EXISTS (SELECT 1 FROM event_search_facets x WHERE x.event_id=e.event_id AND x.kind='type' AND x.value=?)
 GROUP BY af.artist_id,af.followed_at,j.gid`, []any{owner, now.UTC().Add(-passportArtistWindow).Format(time.DateOnly), models.UpsellType}, func(rows *sql.Rows) error {
		var g artistGenre
		var category sql.NullString
		if err := rows.Scan(&g.ArtistID, &g.FollowedAt, &g.Genre.ID, &g.Genre.Name, &category, &g.n); err != nil {
			return err
		}
		g.CategoryID = category.String
		cur, ok := best[g.ArtistID]
		if !ok {
			order = append(order, g.ArtistID)
		}
		// Ties go to the genre named first, then the lower ID.
		if !ok || g.n > cur.n || (g.n == cur.n && (g.Genre.Name < cur.Genre.Name || (g.Genre.Name == cur.Genre.Name && g.Genre.ID < cur.Genre.ID))) {
			best[g.ArtistID] = g
		}
		return nil
	})
	if err != nil {
		return d, safeError("passport artist genres", err)
	}
	for _, id := range order {
		d.ArtistGenres = append(d.ArtistGenres, best[id].ArtistGenre)
	}

	scope := scopeOf(d.Preferences)
	located := scope.City != "" && scope.Country != ""
	area := discovery.Query{City: scope.City, Country: scope.Country, StartDate: scope.StartDate, EndDate: scope.EndDate}.WithArea(discovery.AreaMetro)
	upcoming := ` AND BINARY e.status NOT IN ('cancelled','canceled','postponed') AND (e.start_utc IS NULL OR e.start_utc>=?)`
	if d.Goal != nil {
		var from string
		var args []any
		switch {
		case d.Goal.Kind == passport.KindVenue:
			// Every listing at the venue, wherever the person's city is.
			from, args = ` FROM event_search_facets f STRAIGHT_JOIN events e ON e.event_id=f.event_id STRAIGHT_JOIN event_snapshots s ON s.event_id=e.event_id
 WHERE f.kind='venue' AND f.value=? AND e.local_date BETWEEN ? AND ? AND e.date_tba=0 AND e.date_tbd=0
 AND NOT EXISTS (SELECT 1 FROM event_search_facets x WHERE x.event_id=e.event_id AND x.kind='type' AND x.value=?)`, []any{d.Goal.ID, scope.StartDate, scope.EndDate, models.UpsellType}
		case located:
			// The genre facet covers every classification; the passport
			// counts primary genres, so the listing's primary genre must match.
			q := area
			q.GenreID = d.Goal.ID
			from, args = searchFrom(q)
			from += ` AND EXISTS (SELECT 1 FROM JSON_TABLE(e.classifications,'$[*]' COLUMNS(p VARCHAR(8) PATH '$.primary',gid VARCHAR(300) PATH '$.genre.id')) j WHERE j.p='true' AND j.gid=?)`
			args = append(args, d.Goal.ID)
		}
		if from != "" {
			err = queryRowsTx(ctx, tx, `SELECT s.snapshot,s.data_as_of,EXISTS(SELECT 1 FROM event_detail_tasks t WHERE t.event_id=e.event_id)`+from+upcoming+
				` ORDER BY e.local_date,e.local_time,e.name,e.event_id LIMIT ?`,
				append(args, now.UTC(), passportUpcomingRows), func(rows *sql.Rows) error {
					var data []byte
					var meta models.Freshness
					var unconfirmed bool
					if err := rows.Scan(&data, &meta.DataAsOf, &unconfirmed); err != nil {
						return err
					}
					var e models.Event
					if json.Unmarshal(data, &e) != nil {
						return nil
					}
					meta.Stale = unconfirmed || now.Sub(meta.DataAsOf) > freshFor
					e.Meta = &meta
					d.Upcoming = append(d.Upcoming, e)
					return nil
				})
			if err != nil {
				return d, safeError("passport upcoming", err)
			}
		}
	}

	// Suggestions help choose a next discovery, so they are read only while
	// none is chosen, and only around a saved city.
	if located && d.Goal == nil {
		from, args := searchFrom(area)
		inner := `SELECT e.event_id` + from + upcoming
		args = append(args, now.UTC())
		// Venues count from the indexed venue facets; one sample listing per
		// venue supplies its name and place.
		samples := map[string]string{}
		var sampleIDs []any
		err = queryRowsTx(ctx, tx, `SELECT f.value,COUNT(*) n,MIN(x.event_id),EXISTS(SELECT 1 FROM venues v WHERE v.venue_id=f.value)
 FROM (`+inner+`) x JOIN event_search_facets f ON f.event_id=x.event_id AND f.kind='venue' GROUP BY f.value ORDER BY n DESC,f.value LIMIT ?`,
			append(slices.Clone(args), passportCandidates), func(rows *sql.Rows) error {
				c := passport.Candidate{Target: passport.Target{Kind: passport.KindVenue}}
				var sample string
				if err := rows.Scan(&c.ID, &c.Upcoming, &sample, &c.Profile); err != nil {
					return err
				}
				samples[c.ID] = sample
				sampleIDs = append(sampleIDs, sample)
				d.Candidates = append(d.Candidates, c)
				return nil
			})
		if err != nil {
			return d, safeError("passport suggestions", err)
		}
		listed := map[string][]models.Venue{}
		if len(sampleIDs) > 0 {
			err = queryRowsTx(ctx, tx, `SELECT event_id,venues FROM events WHERE event_id IN (`+placeholders(len(sampleIDs))+`)`, sampleIDs, func(rows *sql.Rows) error {
				var id string
				var data []byte
				if err := rows.Scan(&id, &data); err != nil {
					return err
				}
				var venues []models.Venue
				if json.Unmarshal(data, &venues) == nil {
					listed[id] = venues
				}
				return nil
			})
			if err != nil {
				return d, safeError("passport suggestions", err)
			}
		}
		for i := range d.Candidates {
			c := &d.Candidates[i]
			for _, v := range listed[samples[c.ID]] {
				if v.ID == c.ID {
					c.Name = strings.TrimSpace(v.Name)
					c.Location = strings.Join(slices.DeleteFunc([]string{strings.TrimSpace(v.City), strings.TrimSpace(v.State)}, func(s string) bool { return s == "" }), ", ")
				}
			}
		}
		err = queryRowsTx(ctx, tx, `SELECT j.gid,MAX(j.gname),MAX(j.sid),COUNT(DISTINCT x.event_id) n
 FROM (SELECT e.event_id,e.classifications`+from+upcoming+`) x, JSON_TABLE(x.classifications,'$[*]' COLUMNS(p VARCHAR(8) PATH '$.primary',gid VARCHAR(300) PATH '$.genre.id',gname VARCHAR(300) PATH '$.genre.name',sid VARCHAR(300) PATH '$.segment.id')) j
 WHERE j.p='true' AND j.gid IS NOT NULL AND j.gid<>'' AND j.gname IS NOT NULL AND j.gname<>'Undefined' GROUP BY j.gid ORDER BY n DESC,MAX(j.gname),j.gid LIMIT ?`,
			append(slices.Clone(args), passportCandidates), func(rows *sql.Rows) error {
				c := passport.Candidate{Target: passport.Target{Kind: passport.KindGenre}}
				var name, category sql.NullString
				if err := rows.Scan(&c.ID, &name, &category, &c.Upcoming); err != nil {
					return err
				}
				c.Name, c.CategoryID = strings.TrimSpace(name.String), category.String
				d.Candidates = append(d.Candidates, c)
				return nil
			})
		if err != nil {
			return d, safeError("passport suggestions", err)
		}
	}
	return d, nil
}

// Target resolves a venue or genre from stored listings. A venue needs a
// stored listing at it; its name comes from its venue record when there is
// one, else from the newest listing. A genre needs a stored listing whose
// primary genre it is, and takes that listing's name and category.
func (r *PassportRepository) Target(ctx context.Context, kind, id string) (passport.Target, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	t := passport.Target{Kind: kind, ID: id}
	switch kind {
	case passport.KindVenue:
		var venues, snapshot []byte
		err := r.db.QueryRowContext(ctx, `SELECT e.venues,(SELECT v.snapshot FROM venues v WHERE v.venue_id=?) FROM event_search_facets f JOIN events e ON e.event_id=f.event_id
 WHERE f.kind='venue' AND f.value=? AND NOT EXISTS (SELECT 1 FROM event_search_facets x WHERE x.event_id=e.event_id AND x.kind='type' AND x.value=?)
 ORDER BY e.local_date DESC,e.event_id LIMIT 1`, id, id, models.UpsellType).Scan(&venues, &snapshot)
		if errors.Is(err, sql.ErrNoRows) {
			return t, passport.ErrTargetNotFound
		}
		if err != nil {
			return t, safeError("passport target", err)
		}
		var v models.Venue
		if snapshot != nil && json.Unmarshal(snapshot, &v) == nil && strings.TrimSpace(v.Name) != "" {
			t.Profile = true
		} else {
			var list []models.Venue
			_ = json.Unmarshal(venues, &list)
			for _, candidate := range list {
				if candidate.ID == id {
					v = candidate
				}
			}
		}
		t.Name = strings.TrimSpace(v.Name)
		t.Location = strings.Join(slices.DeleteFunc([]string{strings.TrimSpace(v.City), strings.TrimSpace(v.State)}, func(s string) bool { return s == "" }), ", ")
		if t.Name == "" {
			return t, passport.ErrTargetNotFound
		}
		return t, nil
	case passport.KindGenre:
		var classes []byte
		err := r.db.QueryRowContext(ctx, `SELECT e.classifications FROM event_search_facets f JOIN events e ON e.event_id=f.event_id,
 JSON_TABLE(e.classifications,'$[*]' COLUMNS(p VARCHAR(8) PATH '$.primary',gid VARCHAR(300) PATH '$.genre.id')) j
 WHERE f.kind='genre' AND f.value=? AND j.p='true' AND j.gid=?
 AND NOT EXISTS (SELECT 1 FROM event_search_facets x WHERE x.event_id=e.event_id AND x.kind='type' AND x.value=?)
 ORDER BY e.local_date DESC,e.event_id LIMIT 1`, id, id, models.UpsellType).Scan(&classes)
		if errors.Is(err, sql.ErrNoRows) {
			return t, passport.ErrTargetNotFound
		}
		if err != nil {
			return t, safeError("passport target", err)
		}
		var list []models.Classification
		_ = json.Unmarshal(classes, &list)
		g, category := passport.PrimaryGenre(list)
		if g == nil || g.ID != id {
			return t, passport.ErrTargetNotFound
		}
		t.Name, t.CategoryID = g.Name, category
		return t, nil
	}
	return t, passport.ErrTargetNotFound
}

// SetGoal replaces the person's next discovery.
func (r *PassportRepository) SetGoal(ctx context.Context, owner string, t passport.Target, at time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	var category any
	if t.CategoryID != "" {
		category = t.CategoryID
	}
	_, err := r.db.ExecContext(ctx, `INSERT INTO passport_goals (account_id,kind,target_id,category_id,name,location,chosen_at) VALUES (?,?,?,?,?,?,?)
 ON DUPLICATE KEY UPDATE kind=VALUES(kind),target_id=VALUES(target_id),category_id=VALUES(category_id),name=VALUES(name),location=VALUES(location),chosen_at=VALUES(chosen_at)`,
		owner, t.Kind, t.ID, category, truncateRunes(t.Name, 300), truncateRunes(t.Location, 300), at.UTC())
	if err != nil {
		return safeError("passport goal", err)
	}
	return nil
}

// ClearGoal removes the person's next discovery, if any.
func (r *PassportRepository) ClearGoal(ctx context.Context, owner string) error {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	_, err := r.db.ExecContext(ctx, `DELETE FROM passport_goals WHERE account_id=?`, owner)
	if err != nil {
		return safeError("passport goal", err)
	}
	return nil
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n])
	}
	return s
}
