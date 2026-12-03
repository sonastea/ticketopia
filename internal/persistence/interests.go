package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"runtime/trace"
	"strings"
	"time"

	"github.com/sonastea/ticketopia/internal/interests"
	"github.com/sonastea/ticketopia/internal/models"
)

var _ interests.Repository = (*InterestRepository)(nil)

type InterestRepository struct {
	db      *sql.DB
	timeout time.Duration
}

func (p *Pool) Interests() *InterestRepository {
	return &InterestRepository{p.db, p.config.QueryTimeout}
}

const interestColumns = `e.snapshot,e.data_as_of,i.interested_at,i.visibility,i.stage`

func scanInterest(row interface{ Scan(...any) error }) (interests.Item, error) {
	var item interests.Item
	var snapshot []byte
	err := row.Scan(&snapshot, &item.Meta.DataAsOf, &item.InterestedAt, &item.Visibility, &item.Stage)
	if errors.Is(err, sql.ErrNoRows) {
		return item, interests.ErrNotFound
	}
	if err != nil {
		return item, safeError("event interest read", err)
	}
	if json.Unmarshal(snapshot, &item.Event) != nil {
		return item, interests.ErrUnavailable
	}
	item.Meta.Stale = true
	return item, nil
}
func (r *InterestRepository) Get(ctx context.Context, owner, id string) (interests.Item, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	return scanInterest(r.db.QueryRowContext(ctx, `SELECT `+interestColumns+` FROM event_interests i JOIN event_snapshots e ON e.event_id=i.event_id WHERE i.account_id=? AND i.event_id=?`, owner, id))
}
func (r *InterestRepository) Set(ctx context.Context, owner string, detail models.EventDetail, visibility string) (interests.Item, bool, error) {
	return r.set(ctx, owner, detail, visibility, false, "")
}

// SetStage writes the choice's stage under the same row lock as visibility
// changes; a new choice gets visibility, and an existing one keeps its own
// when preserve is set.
func (r *InterestRepository) SetStage(ctx context.Context, owner string, detail models.EventDetail, stage, visibility string, preserve bool) (interests.Item, bool, error) {
	if err := interests.Stage(stage); err != nil {
		return interests.Item{}, false, err
	}
	return r.set(ctx, owner, detail, visibility, preserve, stage)
}

// Add applies a default visibility only to a new choice. The existence check
// happens under the row lock, so an explicit choice committed after the
// caller's read keeps its visibility.
func (r *InterestRepository) Add(ctx context.Context, owner string, detail models.EventDetail, visibility string) (interests.Item, bool, error) {
	return r.set(ctx, owner, detail, visibility, true, "")
}

// set writes a choice; stage "" keeps an existing choice's stage (a new one
// is Interested).
func (r *InterestRepository) set(ctx context.Context, owner string, detail models.EventDetail, visibility string, preserve bool, stage string) (interests.Item, bool, error) {
	if err := interests.Visibility(visibility); err != nil {
		return interests.Item{}, false, err
	}
	args, data, err := prepareSnapshot(detail)
	if err != nil {
		return interests.Item{}, false, interests.ErrUnavailable
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	for attempt := range 3 {
		item, created, retry, err := r.setOnce(ctx, owner, detail, visibility, preserve, stage, args, data)
		if err == nil {
			if created {
				notifyActivityMembership(r.db, owner)
			}
			return item, created, nil
		}
		if !retry || attempt == 2 {
			return interests.Item{}, false, safeError("event interest write", err)
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return interests.Item{}, false, safeError("event interest write", ctx.Err())
		case <-timer.C:
		}
	}
	panic("unreachable")
}
func (r *InterestRepository) setOnce(ctx context.Context, owner string, detail models.EventDetail, visibility string, preserve bool, stage string, args []any, data []byte) (interests.Item, bool, bool, error) {
	defer trace.StartRegion(ctx, "sql.tx").End()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return interests.Item{}, false, retryable(err), err
	}
	defer tx.Rollback()
	if err := upsertSnapshotTx(ctx, tx, detail, args, data); err != nil {
		return interests.Item{}, false, retryable(err), err
	}
	var count int
	// Lock an existing choice through the upsert. Otherwise a concurrent removal
	// could turn a visibility-only update into an unrevisioned re-insertion.
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM event_interests WHERE account_id=? AND event_id=? FOR UPDATE`, owner, detail.Item.ID).Scan(&count); err != nil {
		return interests.Item{}, false, retryable(err), err
	}
	// stage_at is assigned before stage, so it compares against the old stage.
	_, err = tx.ExecContext(ctx, `INSERT INTO event_interests (account_id,event_id,visibility,stage,stage_at) VALUES (?,?,?,IF(?='','interested',?),IF(?='',NULL,UTC_TIMESTAMP(6)))
 ON DUPLICATE KEY UPDATE visibility=IF(?,visibility,VALUES(visibility)),stage_at=IF(?<>'' AND stage<>?,UTC_TIMESTAMP(6),stage_at),stage=IF(?='',stage,?)`,
		owner, detail.Item.ID, visibility, stage, stage, stage, preserve, stage, stage, stage, stage)
	if err != nil {
		return interests.Item{}, false, retryable(err), err
	}
	if count == 0 {
		if err = bumpActivityMembership(ctx, tx, owner); err != nil {
			return interests.Item{}, false, retryable(err), err
		}
	}
	item, err := scanInterest(tx.QueryRowContext(ctx, `SELECT `+interestColumns+` FROM event_interests i JOIN event_snapshots e ON e.event_id=i.event_id WHERE i.account_id=? AND i.event_id=?`, owner, detail.Item.ID))
	if err != nil {
		return interests.Item{}, false, false, err
	}
	commit := trace.StartRegion(ctx, "sql.commit")
	err = tx.Commit()
	commit.End()
	if err != nil {
		return interests.Item{}, false, false, err
	}
	invalidateDiscoverCounts()
	return item, count == 0, false, nil
}
func (r *InterestRepository) Remove(ctx context.Context, owner, id string) error {
	changed := false
	err := historyTransaction(ctx, r.db, r.timeout, "event interest removal", func(ctx context.Context, tx *sql.Tx) error {
		changed = false
		result, err := tx.ExecContext(ctx, `DELETE FROM event_interests WHERE account_id=? AND event_id=?`, owner, id)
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

// Counts include private interest; viewer fields are selected only for the owner.
// One grouped query batches all card aggregates and personal states.
func (r *InterestRepository) States(ctx context.Context, owner string, ids []string) (map[string]interests.State, error) {
	result := map[string]interests.State{}
	if len(ids) == 0 {
		return result, nil
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	args := []any{owner, owner}
	for _, id := range ids {
		args = append(args, id)
		result[id] = interests.State{}
	}
	args = append([]any{owner}, args...)
	rows, err := r.db.QueryContext(ctx, `SELECT event_id,COUNT(*),SUM(stage='going'),SUM(stage='went'),MAX(account_id=?),COALESCE(MAX(CASE WHEN account_id=? THEN visibility END),''),COALESCE(MAX(CASE WHEN account_id=? THEN stage END),'') FROM event_interests WHERE event_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")+`) GROUP BY event_id`, args...)
	if err != nil {
		return nil, safeError("event interest states", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var state interests.State
		if err := rows.Scan(&id, &state.Count, &state.Going, &state.Went, &state.Interested, &state.Visibility, &state.Stage); err != nil {
			return nil, safeError("event interest states", err)
		}
		result[id] = state
	}
	if err := rows.Err(); err != nil {
		return nil, safeError("event interest states", err)
	}
	return result, nil
}
func (r *InterestRepository) List(ctx context.Context, owner string, public bool, q interests.Query) ([]interests.Item, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	query := `SELECT ` + interestColumns + ` FROM event_interests i JOIN event_snapshots e ON e.event_id=i.event_id WHERE i.account_id=?`
	args := []any{owner}
	if public {
		query += ` AND i.visibility='public'`
	}
	if q.Stage != "" {
		query += ` AND i.stage=?`
		args = append(args, q.Stage)
	}
	if q.Cursor != nil {
		query += ` AND (i.interested_at<? OR (i.interested_at=? AND i.event_id<?))`
		args = append(args, q.Cursor.Before.UTC(), q.Cursor.Before.UTC(), q.Cursor.ID)
	}
	query += ` ORDER BY i.interested_at DESC,i.event_id DESC LIMIT ?`
	args = append(args, q.Limit+1)
	return r.readItems(ctx, query, args...)
}

func (r *InterestRepository) GoingOnDate(ctx context.Context, owner, date, exceptID string) ([]interests.Item, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	return r.readItems(ctx, `SELECT `+interestColumns+` FROM event_interests i
		JOIN event_snapshots e ON e.event_id=i.event_id JOIN events d ON d.event_id=i.event_id
		WHERE i.account_id=? AND i.stage='going' AND i.event_id<>?
		AND d.local_date=? AND d.date_tba=0 AND d.date_tbd=0
		AND d.status NOT IN ('canceled','cancelled','postponed')
		ORDER BY d.local_time IS NULL,d.local_time,d.name,d.event_id`, owner, exceptID, date)
}

func (r *InterestRepository) readItems(ctx context.Context, query string, args ...any) ([]interests.Item, error) {
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, safeError("interest collection", err)
	}
	defer rows.Close()
	items := []interests.Item{}
	for rows.Next() {
		item, err := scanInterest(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, safeError("interest collection", err)
	}
	return items, nil
}
func (r *InterestRepository) Participants(ctx context.Context, id string, q interests.Query) ([]interests.Participant, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	query := `SELECT a.account_id,a.display_name,a.bio,i.interested_at,i.stage FROM event_interests i JOIN accounts a ON a.account_id=i.account_id WHERE i.event_id=? AND i.visibility='public'`
	args := []any{id}
	if q.Cursor != nil {
		query += ` AND (i.interested_at<? OR (i.interested_at=? AND i.account_id<?))`
		args = append(args, q.Cursor.Before.UTC(), q.Cursor.Before.UTC(), q.Cursor.ID)
	}
	query += ` ORDER BY i.interested_at DESC,i.account_id DESC LIMIT ?`
	args = append(args, q.Limit+1)
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, safeError("public interest participants", err)
	}
	defer rows.Close()
	items := []interests.Participant{}
	for rows.Next() {
		var item interests.Participant
		if err := rows.Scan(&item.Profile.ID, &item.Profile.DisplayName, &item.Profile.Bio, &item.InterestedAt, &item.Stage); err != nil {
			return nil, safeError("public interest participants", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, safeError("public interest participants", err)
	}
	return items, nil
}
