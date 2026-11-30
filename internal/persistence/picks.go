package persistence

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/models"
	"github.com/sonastea/ticketopia/internal/picks"
)

// PickRepository stores pick swaps and their inbox updates.
type PickRepository struct {
	db      *sql.DB
	timeout time.Duration
}

func (p *Pool) Picks() *PickRepository { return &PickRepository{p.db, p.config.QueryTimeout} }

var _ picks.Repository = (*PickRepository)(nil)

// personName is what another person sees: the first name chosen for live
// activity, else the display name.
func personName(alias string) string {
	return `COALESCE(NULLIF(` + alias + `.activity_first_name,''),` + alias + `.display_name)`
}

var pickColumns = `k.pick_id,k.account_id,COALESCE(k.recipient_id,''),k.event_id,k.reason,k.thread_id,COALESCE(k.reply_to,''),
 COALESCE((SELECT b.pick_id FROM picks b WHERE b.reply_to=k.pick_id),''),` + personName("s") + `,COALESCE(` + personName("r") + `,''),
 e.snapshot,k.link_hash IS NOT NULL,COALESCE(k.reaction,''),k.reacted_at,k.created_at,k.expires_at,k.revoked_at,k.hidden_at`

const pickJoin = ` FROM picks k JOIN accounts s ON s.account_id=k.account_id LEFT JOIN accounts r ON r.account_id=k.recipient_id JOIN event_snapshots e ON e.event_id=k.event_id`

func scanPick(row interface{ Scan(...any) error }) (picks.Record, error) {
	var r picks.Record
	var snapshot []byte
	err := row.Scan(&r.ID, &r.SenderID, &r.RecipientID, &r.EventID, &r.Reason, &r.ThreadID, &r.ReplyTo, &r.PickBack, &r.SenderName, &r.RecipientName,
		&snapshot, &r.Linked, &r.Reaction, &r.ReactedAt, &r.CreatedAt, &r.ExpiresAt, &r.RevokedAt, &r.HiddenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return r, picks.ErrNotFound
	}
	if err != nil {
		return r, safeError("pick read", err)
	}
	if json.Unmarshal(snapshot, &r.Event) != nil {
		return r, picks.ErrUnavailable
	}
	return r, nil
}

// Create stores a pick under the sender's account lock, which serializes the
// daily and open limits. A pick back needs the viewer to be the recipient of
// an open replyTo with no pick back yet; it goes to that pick's sender.
func (r *PickRepository) Create(ctx context.Context, owner string, detail models.EventDetail, reason string, linkHash []byte, replyTo string, now time.Time) (picks.Record, error) {
	args, data, err := prepareSnapshot(detail)
	if err != nil {
		return picks.Record{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return picks.Record{}, safeError("pick write", err)
	}
	defer tx.Rollback()
	if err = upsertSnapshotTx(ctx, tx, detail, args, data); err != nil {
		return picks.Record{}, safeError("pick write", err)
	}
	var locked string
	if err = tx.QueryRowContext(ctx, `SELECT account_id FROM accounts WHERE account_id=? FOR UPDATE`, owner).Scan(&locked); err != nil {
		return picks.Record{}, safeError("pick write", err)
	}
	// Every pick sent in the last 24 hours counts toward the day; a pick is
	// open for its 30 days while nobody has reacted and it isn't withdrawn or
	// hidden, so an unanswered pick back never holds a slot for good.
	var day, open int
	if err = tx.QueryRowContext(ctx, `SELECT COALESCE(SUM(created_at>?),0),COALESCE(SUM(reaction IS NULL AND revoked_at IS NULL AND hidden_at IS NULL AND expires_at>?),0)
 FROM picks WHERE account_id=? AND (created_at>? OR reaction IS NULL)`, now.Add(-24*time.Hour), now, owner, now.Add(-24*time.Hour)).Scan(&day, &open); err != nil {
		return picks.Record{}, safeError("pick limits", err)
	}
	switch {
	case day >= picks.DailyLimit:
		return picks.Record{}, picks.ErrDailyLimit
	case open >= picks.OpenLimit:
		return picks.Record{}, picks.ErrOpenLimit
	}
	id := accounts.ID()
	thread, recipient := id, any(nil)
	var reply any
	if replyTo != "" {
		var to, sender string
		var closed, taken bool
		err = tx.QueryRowContext(ctx, `SELECT thread_id,account_id,COALESCE(recipient_id,''),revoked_at IS NOT NULL OR hidden_at IS NOT NULL,EXISTS(SELECT 1 FROM picks b WHERE b.reply_to=picks.pick_id)
 FROM picks WHERE pick_id=? FOR UPDATE`, replyTo).Scan(&thread, &sender, &to, &closed, &taken)
		switch {
		case errors.Is(err, sql.ErrNoRows) || (err == nil && to != owner):
			return picks.Record{}, picks.ErrNotFound
		case err != nil:
			return picks.Record{}, safeError("pick write", err)
		case closed:
			return picks.Record{}, picks.ErrClosed
		case taken:
			return picks.Record{}, picks.ErrPickedBack
		}
		recipient, reply = sender, replyTo
	}
	var link any
	if linkHash != nil {
		link = linkHash
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO picks (pick_id,account_id,event_id,reason,link_hash,thread_id,reply_to,recipient_id,created_at,expires_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		id, owner, detail.Item.ID, reason, link, thread, reply, recipient, now, now.Add(picks.Lifetime)); err != nil {
		return picks.Record{}, safeError("pick write", err)
	}
	if recipient != nil {
		if err = notifyPick(ctx, tx, recipient.(string), id, "pick", now); err != nil {
			return picks.Record{}, safeError("pick notification", err)
		}
	}
	rec, err := scanPick(tx.QueryRowContext(ctx, `SELECT `+pickColumns+pickJoin+` WHERE k.pick_id=?`, id))
	if err != nil {
		return rec, err
	}
	if err = tx.Commit(); err != nil {
		return picks.Record{}, safeError("pick write", err)
	}
	return rec, nil
}

// notifyPick queues or refreshes an inbox update, unless the account has
// paused notifications. A refreshed update is unread again.
func notifyPick(ctx context.Context, tx *sql.Tx, account, pick, kind string, now time.Time) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO pick_notifications (notification_id,account_id,pick_id,kind,available_at)
 SELECT ?,a.account_id,?,?,? FROM accounts a WHERE a.account_id=? AND a.notifications_paused=FALSE
 ON DUPLICATE KEY UPDATE available_at=VALUES(available_at),read_at=NULL`, accounts.ID(), pick, kind, now, account)
	return err
}

func (r *PickRepository) Get(ctx context.Context, id string) (picks.Record, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	return scanPick(r.db.QueryRowContext(ctx, `SELECT `+pickColumns+pickJoin+` WHERE k.pick_id=?`, id))
}

func (r *PickRepository) ByLink(ctx context.Context, linkHash []byte) (picks.Record, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	return scanPick(r.db.QueryRowContext(ctx, `SELECT `+pickColumns+pickJoin+` WHERE k.link_hash=?`, linkHash))
}

// Thread is every pick in a thread that the viewer sent or received.
func (r *PickRepository) Thread(ctx context.Context, viewer, thread string) ([]picks.Record, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	out := []picks.Record{}
	err := queryRowsTx(ctx, r.db, `SELECT `+pickColumns+pickJoin+` WHERE k.thread_id=? AND (k.account_id=? OR k.recipient_id=?) ORDER BY k.created_at,k.pick_id LIMIT 200`,
		[]any{thread, viewer, viewer}, func(rows *sql.Rows) error {
			rec, err := scanPick(rows)
			if err == nil {
				out = append(out, rec)
			}
			return err
		})
	if err != nil {
		return nil, safeError("pick thread", err)
	}
	return out, nil
}

// List reads the owner's sent or received picks, newest first, Limit+1.
func (r *PickRepository) List(ctx context.Context, owner string, q picks.Query) ([]picks.Record, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	column := "k.recipient_id"
	if q.Box == "sent" {
		column = "k.account_id"
	}
	where, args := ` WHERE `+column+`=?`, []any{owner}
	if q.After != "" {
		where += ` AND (k.created_at<? OR (k.created_at=? AND k.pick_id<?))`
		args = append(args, q.At, q.At, q.After)
	}
	out := []picks.Record{}
	err := queryRowsTx(ctx, r.db, `SELECT `+pickColumns+pickJoin+where+` ORDER BY k.created_at DESC,k.pick_id DESC LIMIT ?`, append(args, q.Limit+1), func(rows *sql.Rows) error {
		rec, err := scanPick(rows)
		if err == nil {
			out = append(out, rec)
		}
		return err
	})
	if err != nil {
		return nil, safeError("pick list", err)
	}
	return out, nil
}

// React claims an unclaimed pick for the viewer when linkHash matches, or
// changes the recipient's reaction, and tells the sender. The claim and the
// reaction are one locked update, so only one account can ever claim.
func (r *PickRepository) React(ctx context.Context, viewer, id string, linkHash []byte, reaction string, now time.Time) (picks.Record, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return picks.Record{}, safeError("pick reaction", err)
	}
	defer tx.Rollback()
	var sender, recipient, previousReaction string
	var hash []byte
	var closed, expired bool
	err = tx.QueryRowContext(ctx, `SELECT account_id,COALESCE(recipient_id,''),COALESCE(reaction,''),link_hash,revoked_at IS NOT NULL OR hidden_at IS NOT NULL,expires_at<=? FROM picks WHERE pick_id=? FOR UPDATE`, now, id).
		Scan(&sender, &recipient, &previousReaction, &hash, &closed, &expired)
	if errors.Is(err, sql.ErrNoRows) {
		return picks.Record{}, picks.ErrNotFound
	}
	if err != nil {
		return picks.Record{}, safeError("pick reaction", err)
	}
	switch {
	case sender == viewer:
		return picks.Record{}, &accounts.ValidationError{Field: "pick_id", Message: "you sent this pick; the person you sent it to reacts"}
	case recipient != "" && recipient != viewer:
		return picks.Record{}, picks.ErrNotFound
	case recipient == "" && (linkHash == nil || string(hash) != string(linkHash)):
		return picks.Record{}, picks.ErrNotFound
	case closed || (recipient == "" && expired):
		return picks.Record{}, picks.ErrClosed
	}
	if previousReaction == reaction {
		return scanPick(tx.QueryRowContext(ctx, `SELECT `+pickColumns+pickJoin+` WHERE k.pick_id=?`, id))
	}
	if _, err = tx.ExecContext(ctx, `UPDATE picks SET recipient_id=?,reaction=?,reacted_at=? WHERE pick_id=?`, viewer, reaction, now, id); err != nil {
		return picks.Record{}, safeError("pick reaction", err)
	}
	if err = notifyPick(ctx, tx, sender, id, "reaction", now); err != nil {
		return picks.Record{}, safeError("pick notification", err)
	}
	rec, err := scanPick(tx.QueryRowContext(ctx, `SELECT `+pickColumns+pickJoin+` WHERE k.pick_id=?`, id))
	if err != nil {
		return rec, err
	}
	var savedNew bool
	if reaction == picks.ReactionSaved {
		savedNew, err = saveBookmarkTx(ctx, tx, viewer, rec.EventID)
		if err != nil {
			return picks.Record{}, safeError("pick reaction", err)
		}
	}
	if err = tx.Commit(); err != nil {
		return picks.Record{}, safeError("pick reaction", err)
	}
	if savedNew {
		invalidateDiscoverCounts()
		notifyActivityMembership(r.db, viewer)
	}
	return rec, nil
}

// Withdraw stops the owner's pick; repeating it changes nothing.
func (r *PickRepository) Withdraw(ctx context.Context, owner, id string, now time.Time) error {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	var found bool
	if err := r.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM picks WHERE pick_id=? AND account_id=?)`, id, owner).Scan(&found); err != nil {
		return safeError("pick withdrawal", err)
	}
	if !found {
		return picks.ErrNotFound
	}
	if _, err := r.db.ExecContext(ctx, `UPDATE picks SET revoked_at=COALESCE(revoked_at,?) WHERE pick_id=? AND account_id=?`, now, id, owner); err != nil {
		return safeError("pick withdrawal", err)
	}
	return nil
}
