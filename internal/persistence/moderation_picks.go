package persistence

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/sonastea/ticketopia/internal/accounts"
	"github.com/sonastea/ticketopia/internal/moderation"
)

// Picks are moderated like posts: reports and decisions name the pick
// instead of a post, its reason is the reviewed text, and hiding withholds
// the reason from its recipient. A pick has no author edits or removal.

const pickReportColumns = `r.report_id,'',r.pick_id,k.event_id,` + eventNameColumn + `,'',k.created_at,r.reason,r.context,r.created_at,
 COALESCE(d.decision_id,''),COALESCE(d.action,''),COALESCE(d.reason,''),d.created_at,
 EXISTS(SELECT 1 FROM moderation_appeals ap WHERE ap.decision_id=d.decision_id),
 EXISTS(SELECT 1 FROM moderation_appeals ap WHERE ap.decision_id=d.decision_id AND ap.reviewed_by IS NOT NULL)`
const pickReportJoin = ` FROM moderation_reports r JOIN picks k ON k.pick_id=r.pick_id JOIN event_snapshots e ON e.event_id=k.event_id LEFT JOIN moderation_decisions d ON d.decision_id=r.decision_id`

const pickOutcomeJoin = ` FROM moderation_decisions d JOIN picks k ON k.pick_id=d.pick_id JOIN event_snapshots e ON e.event_id=k.event_id`
const pickOutcomeColumns = `d.decision_id,'',d.pick_id,k.event_id,` + eventNameColumn + `,'',k.created_at,d.action,d.reason,d.created_at,
 EXISTS(SELECT 1 FROM moderation_appeals ap WHERE ap.decision_id=d.decision_id),
 EXISTS(SELECT 1 FROM moderation_appeals ap WHERE ap.decision_id=d.decision_id AND ap.reviewed_by IS NOT NULL),
 (d.action='hide' AND k.hidden_at IS NOT NULL
 AND NOT EXISTS(SELECT 1 FROM moderation_appeals ap WHERE ap.decision_id=d.decision_id)
 AND NOT EXISTS(SELECT 1 FROM moderation_decisions newer WHERE newer.pick_id=d.pick_id AND (newer.created_at>d.created_at OR (newer.created_at=d.created_at AND newer.decision_id>d.decision_id))))`

// newestFirst merges keyset pages read per subject into one page of at most
// n, newest first with the larger ID first on ties, as each page is ordered.
func newestFirst[T any](items []T, n int, key func(T) (time.Time, string)) []T {
	slices.SortFunc(items, func(a, b T) int {
		at, aid := key(a)
		bt, bid := key(b)
		if c := bt.Compare(at); c != 0 {
			return c
		}
		return strings.Compare(bid, aid)
	})
	if len(items) > n {
		items = items[:n]
	}
	return items
}

const pickPendingReports = `(SELECT COUNT(*) FROM moderation_reports r WHERE r.pick_id=k.pick_id AND r.decision_id IS NULL)`
const pickPendingAppeals = `(SELECT COUNT(*) FROM moderation_appeals ap JOIN moderation_decisions d ON d.decision_id=ap.decision_id WHERE d.pick_id=k.pick_id AND ap.reviewed_by IS NULL)`

const pickSubjectColumns = `k.pick_id,k.event_id,` + eventNameColumn + `,k.reason,k.account_id,k.created_at,k.hidden_at IS NOT NULL,k.revoked_at IS NOT NULL`

func scanPickSubject(row interface{ Scan(...any) error }) (*moderation.PickSubject, error) {
	var v moderation.PickSubject
	err := row.Scan(&v.ID, &v.EventID, &v.EventName, &v.Reason, &v.SenderID, &v.CreatedAt, &v.Hidden, &v.Withdrawn)
	return &v, err
}

// pickQueue is the queue's pick cases, keyed like posts by when the subject
// was created. Moderators never see cases about picks they sent.
func (r *ModerationRepository) pickQueue(ctx context.Context, who string, q moderation.Query) ([]moderation.QueueItem, error) {
	after, args := reviewAfter("k", "pick_id", q)
	args = append([]any{who}, args...)
	where := ` WHERE k.account_id<>? AND (EXISTS(SELECT 1 FROM moderation_reports r WHERE r.pick_id=k.pick_id) OR EXISTS(SELECT 1 FROM moderation_decisions d WHERE d.pick_id=k.pick_id))` + after
	if q.State == "pending" {
		where += ` AND (` + pickPendingReports + `>0 OR ` + pickPendingAppeals + `>0)`
	}
	args = append(args, q.Limit+1)
	items := []moderation.QueueItem{}
	err := queryRowsTx(ctx, r.db, `SELECT `+pickSubjectColumns+`,`+pickPendingReports+`,`+pickPendingAppeals+`,
 (SELECT d.action FROM moderation_decisions d WHERE d.pick_id=k.pick_id ORDER BY d.created_at DESC,d.decision_id DESC LIMIT 1)
 FROM picks k JOIN event_snapshots e ON e.event_id=k.event_id`+where+` ORDER BY k.created_at DESC,k.pick_id DESC LIMIT ?`, args, func(rows *sql.Rows) error {
		v := moderation.QueueItem{Kind: moderation.SubjectPick, Pick: &moderation.PickSubject{}, PendingReasons: []moderation.ReasonCount{}}
		var action sql.NullString
		p := v.Pick
		if err := rows.Scan(&p.ID, &p.EventID, &p.EventName, &p.Reason, &p.SenderID, &p.CreatedAt, &p.Hidden, &p.Withdrawn, &v.PendingReports, &v.PendingAppeals, &action); err != nil {
			return err
		}
		v.LastAction = action.String
		items = append(items, v)
		return nil
	})
	if err != nil || len(items) == 0 {
		if err != nil {
			return nil, safeError("moderation queue", err)
		}
		return items, nil
	}
	index := map[string]int{}
	ids := make([]any, len(items))
	for i, v := range items {
		index[v.Pick.ID], ids[i] = i, v.Pick.ID
	}
	waiting := func(i int, at time.Time) {
		if v := &items[i]; v.WaitingSince == nil || at.Before(*v.WaitingSince) {
			t := at.UTC()
			v.WaitingSince = &t
		}
	}
	in := placeholders(len(ids))
	err = queryRowsTx(ctx, r.db, `SELECT pick_id,reason,COUNT(*),MIN(created_at) FROM moderation_reports WHERE decision_id IS NULL AND pick_id IN (`+in+`) GROUP BY pick_id,reason ORDER BY pick_id,reason`, ids, func(rows *sql.Rows) error {
		var pick, reason string
		var n int
		var at time.Time
		if err := rows.Scan(&pick, &reason, &n, &at); err != nil {
			return err
		}
		i := index[pick]
		items[i].PendingReasons = append(items[i].PendingReasons, moderation.ReasonCount{Reason: reason, Count: n})
		waiting(i, at)
		return nil
	})
	if err == nil {
		err = queryRowsTx(ctx, r.db, `SELECT d.pick_id,MIN(ap.created_at) FROM moderation_appeals ap JOIN moderation_decisions d ON d.decision_id=ap.decision_id WHERE ap.reviewed_by IS NULL AND d.pick_id IN (`+in+`) GROUP BY d.pick_id`, ids, func(rows *sql.Rows) error {
			var pick string
			var at time.Time
			if err := rows.Scan(&pick, &at); err != nil {
				return err
			}
			waiting(index[pick], at)
			return nil
		})
	}
	if err != nil {
		return nil, safeError("moderation queue summary", err)
	}
	return items, nil
}

// ReportPick stores one immutable report per reporter and pick, with the
// reason as reported. The reporter must be the pick's recipient, or hold its
// open, unclaimed link, which makes them its recipient so nobody else can
// claim it. The sender can't report their own pick, and a hidden pick can't
// be reported again.
func (r *ModerationRepository) ReportPick(ctx context.Context, who, pick string, linkHash []byte, reason, text string) (moderation.Report, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return moderation.Report{}, false, safeError("report write", err)
	}
	defer tx.Rollback()
	var sender, recipient, body string
	var hash []byte
	var hidden, revoked, expired bool
	err = tx.QueryRowContext(ctx, `SELECT account_id,COALESCE(recipient_id,''),reason,link_hash,hidden_at IS NOT NULL,revoked_at IS NOT NULL,expires_at<=UTC_TIMESTAMP(6) FROM picks WHERE pick_id=? FOR UPDATE`, pick).
		Scan(&sender, &recipient, &body, &hash, &hidden, &revoked, &expired)
	if errors.Is(err, sql.ErrNoRows) {
		return moderation.Report{}, false, moderation.ErrNotFound
	}
	if err != nil {
		return moderation.Report{}, false, safeError("report write", err)
	}
	claim := recipient == "" && linkHash != nil && string(hash) == string(linkHash) && !revoked && !expired
	if sender == who {
		return moderation.Report{}, false, &accounts.ValidationError{Field: "pick_id", Message: "withdraw your own pick instead"}
	}
	if recipient != who && !claim {
		return moderation.Report{}, false, moderation.ErrNotFound
	}
	previous, err := scanReport(tx.QueryRowContext(ctx, `SELECT `+pickReportColumns+pickReportJoin+` WHERE r.reporter_id=? AND r.pick_id=?`, who, pick))
	if err == nil {
		return previous, false, nil
	}
	if !errors.Is(err, moderation.ErrNotFound) {
		return moderation.Report{}, false, err
	}
	if hidden {
		return moderation.Report{}, false, moderation.ErrNotFound
	}
	if claim {
		if _, err = tx.ExecContext(ctx, `UPDATE picks SET recipient_id=? WHERE pick_id=? AND recipient_id IS NULL`, who, pick); err != nil {
			return moderation.Report{}, false, safeError("report write", err)
		}
	}
	id := accounts.ID()
	if _, err = tx.ExecContext(ctx, `INSERT INTO moderation_reports (report_id,pick_id,reporter_id,reason,context,reported_body) VALUES (?,?,?,?,?,?)`, id, pick, who, reason, text, body); err != nil {
		return moderation.Report{}, false, safeError("report write", err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE picks SET review_version=review_version+1 WHERE pick_id=?`, pick); err != nil {
		return moderation.Report{}, false, safeError("report version", err)
	}
	result, err := scanReport(tx.QueryRowContext(ctx, `SELECT `+pickReportColumns+pickReportJoin+` WHERE r.report_id=?`, id))
	if err != nil {
		return moderation.Report{}, false, err
	}
	if err = tx.Commit(); err != nil {
		return moderation.Report{}, false, safeError("report write", err)
	}
	return result, true, nil
}

// PickCase is a pick's evidence for a moderator other than its sender:
// the current reason, reports with the reason as reported, decisions and
// review requests, each paged like a post case.
func (r *ModerationRepository) PickCase(ctx context.Context, who, pick string, q moderation.CaseQuery) (moderation.Case, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return moderation.Case{}, safeError("moderation case", err)
	}
	defer tx.Rollback()
	c := moderation.Case{Kind: moderation.SubjectPick, Reports: []moderation.ReviewReport{}, Decisions: []moderation.Decision{}, Appeals: []moderation.Appeal{}}
	c.Pick, err = scanPickSubject(tx.QueryRowContext(ctx, `SELECT `+pickSubjectColumns+` FROM picks k JOIN event_snapshots e ON e.event_id=k.event_id WHERE k.pick_id=?
 AND EXISTS (SELECT 1 FROM moderation_reports r WHERE r.pick_id=k.pick_id)`, pick))
	if errors.Is(err, sql.ErrNoRows) {
		return moderation.Case{}, moderation.ErrNotFound
	}
	if err != nil {
		return moderation.Case{}, safeError("moderation case", err)
	}
	if c.Pick.SenderID == who {
		return moderation.Case{}, moderation.ErrForbidden
	}
	c.AuthorID, c.CurrentBody = c.Pick.SenderID, c.Pick.Reason
	if err = tx.QueryRowContext(ctx, `SELECT review_version FROM picks WHERE pick_id=?`, pick).Scan(&c.Version); err != nil {
		return c, safeError("moderation case", err)
	}
	after, args := reviewAfter("r", "report_id", q.Reports)
	err = queryRowsTx(ctx, tx, `SELECT report_id,reporter_id,reason,context,reported_body,created_at,decision_id IS NOT NULL FROM moderation_reports r WHERE pick_id=?`+after+` ORDER BY created_at DESC,report_id DESC LIMIT ?`,
		append(append([]any{pick}, args...), q.Reports.Limit+1), func(rows *sql.Rows) error {
			var v moderation.ReviewReport
			if err := rows.Scan(&v.ID, &v.ReporterID, &v.Reason, &v.Context, &v.ReportedBody, &v.CreatedAt, &v.Reviewed); err != nil {
				return err
			}
			v.Kind, v.PickID, v.EventID, v.EventName, v.PostCreatedAt = moderation.SubjectPick, pick, c.Pick.EventID, c.Pick.EventName, c.Pick.CreatedAt
			c.Reports = append(c.Reports, v)
			return nil
		})
	if err != nil {
		return c, safeError("moderation case reports", err)
	}
	after, args = reviewAfter("d", "decision_id", q.Decisions)
	err = queryRowsTx(ctx, tx, `SELECT `+pickOutcomeColumns+`,d.moderator_id,d.notes`+pickOutcomeJoin+` WHERE d.pick_id=?`+after+` ORDER BY d.created_at DESC,d.decision_id DESC LIMIT ?`,
		append(append([]any{pick}, args...), q.Decisions.Limit+1), func(rows *sql.Rows) error {
			var v moderation.Decision
			if err := rows.Scan(append(outcomeTargets(&v.Outcome), &v.ModeratorID, &v.Notes)...); err != nil {
				return err
			}
			v.Kind = moderation.SubjectPick
			c.Decisions = append(c.Decisions, v)
			return nil
		})
	if err != nil {
		return c, safeError("moderation case decisions", err)
	}
	after, args = reviewAfter("ap", "decision_id", q.Appeals)
	err = queryRowsTx(ctx, tx, `SELECT ap.decision_id,ap.context,ap.created_at,ap.reviewed_by IS NOT NULL FROM moderation_appeals ap JOIN moderation_decisions d ON d.decision_id=ap.decision_id WHERE d.pick_id=?`+after+` ORDER BY ap.created_at DESC,ap.decision_id DESC LIMIT ?`,
		append(append([]any{pick}, args...), q.Appeals.Limit+1), func(rows *sql.Rows) error {
			var v moderation.Appeal
			if err := rows.Scan(&v.DecisionID, &v.Context, &v.CreatedAt, &v.Reviewed); err != nil {
				return err
			}
			c.Appeals = append(c.Appeals, v)
			return nil
		})
	if err != nil {
		return c, safeError("moderation case appeals", err)
	}
	if err = tx.Commit(); err != nil {
		return c, safeError("moderation case", err)
	}
	return c, nil
}

// DecidePick records keep, hide or restore on a pick for a moderator other
// than its sender, resolving its pending reports and review requests. The
// review must name the case version and the pick's creation time (a pick's
// reason never changes after it is sent).
func (r *ModerationRepository) DecidePick(ctx context.Context, who, pick string, review moderation.Review) (moderation.Outcome, error) {
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	tx, err := r.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return moderation.Outcome{}, safeError("moderation decision", err)
	}
	defer tx.Rollback()
	if err = lockModerator(ctx, tx, who); err != nil {
		return moderation.Outcome{}, err
	}
	var sender string
	var version int64
	var created time.Time
	var hidden bool
	err = tx.QueryRowContext(ctx, `SELECT account_id,review_version,created_at,hidden_at IS NOT NULL FROM picks k WHERE pick_id=?
 AND EXISTS (SELECT 1 FROM moderation_reports r WHERE r.pick_id=k.pick_id) FOR UPDATE`, pick).Scan(&sender, &version, &created, &hidden)
	if errors.Is(err, sql.ErrNoRows) {
		return moderation.Outcome{}, moderation.ErrNotFound
	}
	if err != nil {
		return moderation.Outcome{}, safeError("moderation decision", err)
	}
	if sender == who {
		return moderation.Outcome{}, moderation.ErrForbidden
	}
	if version != *review.ExpectedVersion || !created.Equal(review.ExpectedUpdatedAt) {
		return moderation.Outcome{}, moderation.ErrConflict
	}
	if (review.Action == "restore" && !hidden) || (review.Action == "keep" && hidden) {
		return moderation.Outcome{}, &accounts.ValidationError{Field: "action", Message: "choose an action compatible with the current pick state"}
	}
	id := accounts.ID()
	var at time.Time
	if err = tx.QueryRowContext(ctx, `SELECT GREATEST(UTC_TIMESTAMP(6),COALESCE(MAX(created_at)+INTERVAL 1 MICROSECOND,UTC_TIMESTAMP(6))) FROM moderation_decisions WHERE pick_id=?`, pick).Scan(&at); err != nil {
		return moderation.Outcome{}, safeError("moderation decision", err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO moderation_decisions (decision_id,pick_id,moderator_id,action,reason,notes,created_at) VALUES (?,?,?,?,?,?,?)`, id, pick, who, review.Action, review.Reason, review.Notes, at); err != nil {
		return moderation.Outcome{}, safeError("moderation decision", err)
	}
	state := `hidden_at`
	switch review.Action {
	case "hide":
		state = `COALESCE(hidden_at,UTC_TIMESTAMP(6))`
	case "restore":
		state = `NULL`
	}
	if _, err = tx.ExecContext(ctx, `UPDATE picks SET hidden_at=`+state+`,review_version=review_version+1 WHERE pick_id=?`, pick); err != nil {
		return moderation.Outcome{}, safeError("moderation visibility", err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE moderation_reports SET decision_id=? WHERE pick_id=? AND decision_id IS NULL`, id, pick); err != nil {
		return moderation.Outcome{}, safeError("report resolution", err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE moderation_appeals ap JOIN moderation_decisions d ON d.decision_id=ap.decision_id SET ap.reviewed_by=? WHERE d.pick_id=? AND ap.reviewed_by IS NULL`, id, pick); err != nil {
		return moderation.Outcome{}, safeError("appeal resolution", err)
	}
	o, err := scanOutcome(tx.QueryRowContext(ctx, `SELECT `+pickOutcomeColumns+pickOutcomeJoin+` WHERE d.decision_id=?`, id))
	if err != nil {
		return o, err
	}
	if err = tx.Commit(); err != nil {
		return o, safeError("moderation decision", err)
	}
	return o, nil
}

// appealPick is a sender's request for another review of the latest hiding
// decision on their pick, once per decision, while it stays hidden.
func appealPick(ctx context.Context, tx *sql.Tx, who, decision, text string) error {
	var pick string
	err := tx.QueryRowContext(ctx, `SELECT d.pick_id FROM moderation_decisions d JOIN picks k ON k.pick_id=d.pick_id WHERE d.decision_id=? AND k.account_id=? AND d.action='hide'`, decision, who).Scan(&pick)
	if errors.Is(err, sql.ErrNoRows) {
		return moderation.ErrNotFound
	}
	if err != nil {
		return safeError("appeal write", err)
	}
	var hidden bool
	if err = tx.QueryRowContext(ctx, `SELECT hidden_at IS NOT NULL FROM picks WHERE pick_id=? FOR UPDATE`, pick).Scan(&hidden); err != nil {
		return safeError("appeal write", err)
	}
	var exists bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM moderation_appeals WHERE decision_id=?)`, decision).Scan(&exists); err != nil {
		return safeError("appeal retry", err)
	}
	if exists {
		return nil
	}
	var latest string
	if err = tx.QueryRowContext(ctx, `SELECT decision_id FROM moderation_decisions WHERE pick_id=? ORDER BY created_at DESC,decision_id DESC LIMIT 1`, pick).Scan(&latest); err != nil {
		return safeError("appeal write", err)
	}
	if !hidden || latest != decision {
		return moderation.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO moderation_appeals (decision_id,context) VALUES (?,?)`, decision, text); err != nil {
		return safeError("appeal write", err)
	}
	if _, err = tx.ExecContext(ctx, `UPDATE picks SET review_version=review_version+1 WHERE pick_id=?`, pick); err != nil {
		return safeError("appeal version", err)
	}
	if err = tx.Commit(); err != nil {
		return safeError("appeal write", err)
	}
	return nil
}
