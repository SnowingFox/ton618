package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// statusViaAsk marks the status_changed events the ask lifecycle writes (entering needs_you
// when an ask is posted, leaving it when it is answered or an owner comment reopens it). They
// toggle needs_you only and never count as a person's status choice (TON-342).
func statusViaAsk() map[string]any { return map[string]any{"via": "ask"} }

// ErrWorkstreamSyncBusy: another writer held the tracking issue past the lock timeout. The
// reconciler marks the room dirty again and moves on.
var ErrWorkstreamSyncBusy = errors.New("workstream tracking issue is busy")

// IsWorkstreamSyncBusy reports whether err is ErrWorkstreamSyncBusy.
func IsWorkstreamSyncBusy(err error) bool { return errors.Is(err, ErrWorkstreamSyncBusy) }

// workstreamSyncLockTimeout bounds the wait for the tracker row lock.
const workstreamSyncLockTimeout = "2s"

// SyncWorkstreamIssueStatus recomputes a Workstream's tracking issue status (TON-342) in one
// transaction: lock the tracker row (short lock_timeout, ErrWorkstreamSyncBusy on timeout),
// read the room, crew, PR links and status history in ONE statement (a single snapshot, never
// split reads), apply NextWorkstreamIssueStatus and write at most once. It returns the updated
// issue when the status changed, nil when nothing changed or the id has no tracking issue.
func (d *DB) SyncWorkstreamIssueStatus(ctx context.Context, workstreamID string) (*protocol.Issue, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '"+workstreamSyncLockTimeout+"'"); err != nil {
		return nil, err
	}

	var issueID, status string
	err = tx.QueryRow(ctx, `SELECT id, status FROM issues
        WHERE workstream_id = $1 AND captain_id = $1 AND deleted_private_thread_id IS NULL
        FOR UPDATE`, workstreamID).Scan(&issueID, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "55P03" {
			return nil, ErrWorkstreamSyncBusy
		}
		return nil, fmt.Errorf("lock workstream tracking issue: %w", err)
	}

	facts, name, err := loadWorkstreamIssueFactsTx(ctx, tx, workstreamID, issueID, protocol.IssueStatus(status))
	if err != nil || name == "" {
		return nil, err // name is empty when the room is gone or no longer a Workstream
	}
	next, reason := NextWorkstreamIssueStatus(facts)
	if next == "" || next == facts.Status {
		return nil, nil
	}

	now := time.Now().UTC()
	updated, err := scanIssue(tx.QueryRow(ctx, `UPDATE issues SET status = $2, updated_at = $3
        WHERE id = $1 RETURNING `+issueSelectCols, issueID, string(next), now))
	if err != nil {
		return nil, fmt.Errorf("set workstream tracking issue status: %w", err)
	}
	if facts.Status == protocol.IssueStatusNeedsYou {
		if err := dismissPendingIssueAskTx(ctx, tx, issueID, now); err != nil {
			return nil, err
		}
	}
	w := newIssueEventWriter(tx, IssueActor{Kind: protocol.IssueActorBot, ID: workstreamID, Name: name}, now)
	if err := w.emit(ctx, issueID, issueEventRec{
		Kind: protocol.IssueEventStatusChanged, From: string(facts.Status), To: string(next),
		Data: map[string]any{"auto": true, "reason": reason},
	}); err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit workstream status sync: %w", err)
	}
	batch := []protocol.Issue{updated}
	if err := d.hydrateIssues(ctx, batch); err != nil {
		return nil, err
	}
	return &batch[0], nil
}

// workstreamFactsSQL reads every fact the rule needs in one statement, after the tracker lock:
// the room, whether any live crew is busy, whether a PR is linked (probing idx_issue_links_issue_id
// for the tracker and each open room issue via idx_issues_captain_id), the person's latest explicit
// status pick (ask-lifecycle and answer restores excluded) and the latest status change.
const workstreamFactsSQL = `
SELECT t.title, t.code, t.status, t.archived, t.message_count, COALESCE(t.last_turn_id, ''),
  (SELECT tr.created_at FROM turns tr WHERE tr.id = t.last_turn_id),
  EXISTS (SELECT 1 FROM threads c WHERE c.captain_id = t.id AND NOT c.archived
          AND c.status IN ('running', 'awaiting_approval', 'awaiting_question', 'awaiting_plan')),
  EXISTS (SELECT 1 FROM issue_links l WHERE l.issue_id = $2 AND l.kind = 'pr')
    OR EXISTS (SELECT 1 FROM issues o
               JOIN LATERAL (SELECT 1 FROM issue_links l WHERE l.issue_id = o.id AND l.kind = 'pr' LIMIT 1) pr ON TRUE
               WHERE o.captain_id = $1 AND o.id <> $2 AND o.deleted_private_thread_id IS NULL
                 AND o.status NOT IN ('done', 'cancelled')),
  pick.to_value, pick.created_at,
  last.from_value, COALESCE(last.data, '{}'::jsonb)::text
FROM threads t
LEFT JOIN LATERAL (
  SELECT e.to_value, e.created_at FROM issue_events e
  WHERE e.issue_id = $2 AND e.kind = 'status_changed' AND e.actor_kind = 'user'
    AND COALESCE(e.data->>'via', '') NOT IN ('ask', 'answer')
    AND e.to_value <> 'needs_you'
  ORDER BY e.created_at DESC, e.id DESC LIMIT 1) pick ON TRUE
LEFT JOIN LATERAL (
  SELECT e.from_value, e.data FROM issue_events e
  WHERE e.issue_id = $2 AND e.kind = 'status_changed'
  ORDER BY e.created_at DESC, e.id DESC LIMIT 1) last ON TRUE
WHERE t.id = $1 AND t.is_captain AND t.captain_kind = 'workstream'`

// loadWorkstreamIssueFactsTx evaluates workstreamFactsSQL inside the locked transaction. It
// returns the room's display name ("" when the room is not a Workstream).
func loadWorkstreamIssueFactsTx(ctx context.Context, tx pgx.Tx, workstreamID, issueID string, status protocol.IssueStatus) (WorkstreamIssueFacts, string, error) {
	f := WorkstreamIssueFacts{Status: status}
	var (
		title, code, threadStatus, lastTurnID string
		archived, crewBusy                    bool
		messageCount                          int
		lastTurnAt, pickAt                    *time.Time
		pick, lastFrom, lastData              *string
	)
	err := tx.QueryRow(ctx, workstreamFactsSQL, workstreamID, issueID).Scan(
		&title, &code, &threadStatus, &archived, &messageCount, &lastTurnID, &lastTurnAt,
		&crewBusy, &f.HasReview, &pick, &pickAt, &lastFrom, &lastData)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, "", nil
	}
	if err != nil {
		return f, "", fmt.Errorf("load workstream facts: %w", err)
	}
	roomBusy := threadStatus == string(protocol.ThreadStatusRunning) || isAwaitingOwnerThreadStatus(threadStatus)
	f.Archived = archived || threadStatus == string(protocol.ThreadStatusArchived)
	f.Busy = roomBusy || crewBusy
	f.Started = messageCount > 0 || lastTurnID != "" || f.Busy
	if pick != nil && pickAt != nil {
		switch protocol.IssueStatus(*pick) {
		case protocol.IssueStatusTodo:
			f.HeldTodo = lastTurnAt == nil || !lastTurnAt.After(*pickAt)
		case protocol.IssueStatusInProgress:
			f.HeldInProgress = true
		}
	}
	if f.Status == protocol.IssueStatusCancelled && lastFrom != nil && lastData != nil && isArchiveStatusEvent([]byte(*lastData)) {
		f.ArchivedFrom = protocol.IssueStatus(*lastFrom)
	}
	name := strings.TrimSpace(title)
	if name == "" {
		name = code
	}
	if name == "" {
		name = "Workstream"
	}
	return f, name, nil
}

// isArchiveStatusEvent reports whether a status_changed event's data marks the automatic
// archive move (so restore may undo it, and only it).
func isArchiveStatusEvent(data []byte) bool {
	var m struct {
		Auto   bool   `json:"auto"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(data, &m); err != nil {
		return false
	}
	return m.Auto && m.Reason == WorkstreamStatusReasonArchived
}

// WorkstreamIDsPage pages every Workstream id (archived included) for the reconciler sweep.
func (d *DB) WorkstreamIDsPage(ctx context.Context, after string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 64
	}
	rows, err := d.pool.Query(ctx, `
        SELECT t.id FROM threads t
        WHERE t.captain_kind = 'workstream' AND t.is_captain AND t.id > $1
        ORDER BY t.id LIMIT $2`, after, limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// ExplainWorkstreamFacts returns the query plan of the facts statement (tests guard the indexes).
func (d *DB) ExplainWorkstreamFacts(ctx context.Context, workstreamID, issueID string) (string, error) {
	rows, err := d.pool.Query(ctx, `EXPLAIN (ANALYZE, COSTS OFF) `+workstreamFactsSQL, workstreamID, issueID)
	if err != nil {
		return "", err
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	return strings.Join(lines, "\n"), nil
}
