package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/saved"
)

var _ saved.Repository = (*SavedRepository)(nil)

type SavedRepository struct {
	db      *sql.DB
	timeout time.Duration
}

func (p *Pool) Saved() *SavedRepository { return &SavedRepository{p.db, p.config.QueryTimeout} }

// Saved reads are always last-known snapshots, not a freshness claim or an
// ingestion scheduler. They require no cache or upstream calls.
func scanSaved(row interface{ Scan(...any) error }) (saved.Item, error) {
	var item saved.Item
	var snapshot []byte
	err := row.Scan(&snapshot, &item.Meta.DataAsOf, &item.SavedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return item, saved.ErrNotFound
	}
	if err != nil {
		return item, safeError("saved event read", err)
	}
	err = decodeSaved(&item, snapshot)
	return item, err
}

func decodeSaved(item *saved.Item, snapshot []byte) error {
	if json.Unmarshal(snapshot, &item.Event) != nil {
		return saved.ErrUnavailable
	}
	item.Meta.Stale = true
	return nil
}
func (r *SavedRepository) Get(ctx context.Context, owner, id string) (saved.Item, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	return scanSaved(r.db.QueryRowContext(ctx, `SELECT e.snapshot, e.data_as_of, s.saved_at FROM saved_events s JOIN event_snapshots e ON e.event_id=s.event_id WHERE s.account_id=? AND s.event_id=?`, owner, id))
}
func (r *SavedRepository) Snapshot(ctx context.Context, id string) (models.EventDetail, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	var detail models.EventDetail
	var snapshot []byte
	err := r.db.QueryRowContext(ctx, `SELECT snapshot, data_as_of FROM event_snapshots WHERE event_id=?`, id).Scan(&snapshot, &detail.Meta.DataAsOf)
	if errors.Is(err, sql.ErrNoRows) {
		return detail, saved.ErrNotFound
	}
	if err != nil {
		return detail, safeError("event snapshot read", err)
	}
	if json.Unmarshal(snapshot, &detail.Item) != nil {
		return detail, saved.ErrUnavailable
	}
	detail.Meta.Stale = true
	return detail, nil
}
func (r *SavedRepository) Save(ctx context.Context, owner string, detail models.EventDetail) (saved.Item, bool, error) {
	args, data, err := prepareSnapshot(detail)
	if err != nil {
		return saved.Item{}, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	for attempt := range 3 {
		item, created, retry, err := r.saveOnce(ctx, owner, detail, args, data)
		if err == nil {
			if created {
				notifyActivityMembership(r.db, owner)
			}
			return item, created, nil
		}
		if !retry || attempt == 2 {
			return saved.Item{}, false, safeError("saved event write", err)
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return saved.Item{}, false, safeError("saved event write", ctx.Err())
		case <-timer.C:
		}
	}
	panic("unreachable")
}

// Saves and interest share durable event metadata, never personal activity.
func prepareSnapshot(detail models.EventDetail) ([]any, []byte, error) {
	e := detail.Item
	e.Meta = nil
	e.BudgetUnknown = false
	if err := validateEvent(e); err != nil {
		return nil, nil, err
	}
	if detail.Meta.DataAsOf.IsZero() || detail.Meta.DataAsOf.Year() < 1000 || detail.Meta.DataAsOf.Year() > 9999 {
		return nil, nil, saved.ErrUnavailable
	}
	data, err := json.Marshal(e)
	if err != nil || len(data) > 1024*1024 {
		return nil, nil, saved.ErrUnavailable
	}
	args := []any{e.ID, e.Name, e.Source.URL, e.Start.DateTime, e.Start.LocalDate, e.Start.LocalTime, e.Start.Timezone, e.Start.DateTBA, e.Start.DateTBD, e.Start.TimeTBA, e.Start.NoSpecificTime, e.Status}
	for _, value := range []any{e.Venues, e.Artists, e.Classifications, e.Place} {
		v, err := json.Marshal(value)
		if err != nil {
			return nil, nil, saved.ErrUnavailable
		}
		args = append(args, string(v))
	}
	return args, data, nil
}

// upsertSnapshotTx writes one event detail through the set-based page writer,
// so its statement count does not grow with the lineup.
func upsertSnapshotTx(ctx context.Context, tx *sql.Tx, detail models.EventDetail, args []any, data []byte) error {
	_, err := upsertSnapshotsTx(ctx, tx, detail.Meta, []pageEvent{{detail.Item, args, data}})
	return err
}
func (r *SavedRepository) saveOnce(ctx context.Context, owner string, detail models.EventDetail, args []any, data []byte) (saved.Item, bool, bool, error) {
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return saved.Item{}, false, retryable(err), err
	}
	defer tx.Rollback()
	if err = upsertSnapshotTx(ctx, tx, detail, args, data); err != nil {
		return saved.Item{}, false, retryable(err), err
	}
	created, err := saveBookmarkTx(ctx, tx, owner, detail.Item.ID)
	if err != nil {
		return saved.Item{}, false, retryable(err), err
	}
	item, err := scanSaved(tx.QueryRowContext(ctx, `SELECT e.snapshot,e.data_as_of,s.saved_at FROM saved_events s JOIN event_snapshots e ON e.event_id=s.event_id WHERE s.account_id=? AND s.event_id=?`, owner, detail.Item.ID))
	if err != nil {
		return saved.Item{}, false, false, err
	}
	// Commit failures are uncertain; retrying PUT resolves the existing bookmark.
	if err = tx.Commit(); err != nil {
		return saved.Item{}, false, false, err
	}
	invalidateDiscoverCounts()
	return item, created, false, nil
}

// saveBookmarkTx references an existing snapshot and preserves the original saved_at on repeats.
func saveBookmarkTx(ctx context.Context, tx *sql.Tx, owner, event string) (bool, error) {
	_, err := tx.ExecContext(ctx, `INSERT INTO saved_events (account_id,event_id) VALUES (?,?)`, owner, event)
	var duplicate *mysql.MySQLError
	if errors.As(err, &duplicate) && duplicate.Number == 1062 {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, bumpActivityMembership(ctx, tx, owner)
}

func (r *SavedRepository) Remove(ctx context.Context, owner, id string) error {
	changed := false
	err := historyTransaction(ctx, r.db, r.timeout, "saved event removal", func(ctx context.Context, tx *sql.Tx) error {
		changed = false
		var who string
		if err := tx.QueryRowContext(ctx, `SELECT account_id FROM accounts WHERE account_id=? FOR UPDATE`, owner).Scan(&who); err != nil {
			return err
		}
		if err := stopRemindersTx(ctx, tx, owner, id); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `DELETE FROM saved_events WHERE account_id=? AND event_id=?`, owner, id)
		if err != nil {
			return err
		}
		if n, _ := result.RowsAffected(); n > 0 {
			changed = true
			return bumpActivityMembership(ctx, tx, owner)
		}
		return nil
	})
	if err == nil && changed {
		notifyActivityMembership(r.db, owner)
	}
	return err
}
func savedListQuery(owner string, q saved.Query) (string, []any) {
	query := `SELECT e.snapshot,e.data_as_of,s.saved_at`
	if q.IncludeUpdates {
		// Look up just the newest qualifying observation for each saved row.
		// MariaDB otherwise favors scanning the primary key backwards, including
		// routine refreshes. The change index preserves the same date order.
		query += `,(SELECT JSON_OBJECT('ObservedAt',DATE_FORMAT(o.observed_at,'%Y-%m-%dT%H:%i:%s.%fZ'),'Changes',JSON_EXTRACT(o.changes,'$'))
FROM event_observations o FORCE INDEX (observation_changes)
WHERE o.event_id=s.event_id AND o.has_changes=1 AND o.observed_at>s.saved_at
AND JSON_OVERLAPS(JSON_EXTRACT(o.changes,'$[*].kind'),'["date","venue","cancellation","postponement"]')
ORDER BY o.observed_at DESC LIMIT 1)`
	}
	query += ` FROM saved_events s JOIN event_snapshots e ON e.event_id=s.event_id WHERE s.account_id=?`
	args := []any{owner}
	if q.Cursor != nil {
		query += ` AND (s.saved_at<? OR (s.saved_at=? AND s.event_id<?))`
		args = append(args, q.Cursor.Before.UTC(), q.Cursor.Before.UTC(), q.Cursor.ID)
	}
	query += ` ORDER BY s.saved_at DESC,s.event_id DESC LIMIT ?`
	args = append(args, q.Limit+1)
	return query, args
}

func (r *SavedRepository) List(ctx context.Context, owner string, q saved.Query) ([]saved.Item, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	query, args := savedListQuery(owner, q)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, safeError("saved collection read", err)
	}
	defer rows.Close()
	items := make([]saved.Item, 0, q.Limit+1)
	for rows.Next() {
		var item saved.Item
		var snapshot, update []byte
		dest := []any{&snapshot, &item.Meta.DataAsOf, &item.SavedAt}
		if q.IncludeUpdates {
			dest = append(dest, &update)
		}
		err := rows.Scan(dest...)
		if err != nil {
			return nil, safeError("saved collection read", err)
		}
		if err := decodeSaved(&item, snapshot); err != nil {
			return nil, err
		}
		if len(update) != 0 && len(items) < q.Limit {
			item.Update = decodeSavedUpdate(update)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, safeError("saved collection read", err)
	}
	rows.Close()
	if q.IncludeUpdates {
		r.resolveSavedVenues(ctx, items)
	}
	return items, nil
}
func (r *SavedRepository) States(ctx context.Context, owner string, ids []string) (map[string]bool, error) {
	result := make(map[string]bool)
	if len(ids) == 0 {
		return result, nil
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	args := []any{owner}
	for _, id := range ids {
		args = append(args, id)
	}
	rows, err := r.db.QueryContext(ctx, `SELECT event_id FROM saved_events WHERE account_id=? AND event_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`)`, args...)
	if err != nil {
		return nil, safeError("saved state read", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, safeError("saved state read", err)
		}
		result[id] = true
	}
	if err := rows.Err(); err != nil {
		return nil, safeError("saved state read", err)
	}
	return result, nil
}
