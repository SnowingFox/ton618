package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// SyncWorkstreamIssueStatus recomputes a Workstream's tracking issue status from the room's
// current state (TON-342) and applies NextWorkstreamIssueStatus. It is idempotent: it locks
// the issue row and reads fresh facts, so concurrent triggers converge on the same answer.
// It returns the updated issue when the status changed, nil when nothing changed or id is
// not a Workstream with a tracking issue.
func (d *DB) SyncWorkstreamIssueStatus(ctx context.Context, workstreamID string) (*protocol.Issue, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	var (
		issueID, title, code, status, threadStatus string
		archived                                   bool
		messageCount                               int
		lastTurnID                                 *string
	)
	err = tx.QueryRow(ctx, `
        SELECT i.id, i.status, t.title, t.code, t.status, t.archived, t.message_count, t.last_turn_id
        FROM issues i JOIN threads t ON t.id = i.workstream_id
        WHERE i.workstream_id = $1 AND i.captain_id = $1 AND i.deleted_private_thread_id IS NULL
          AND t.is_captain AND t.captain_kind = 'workstream'
        FOR NO KEY UPDATE OF i`, workstreamID).
		Scan(&issueID, &status, &title, &code, &threadStatus, &archived, &messageCount, &lastTurnID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("lock workstream tracking issue: %w", err)
	}

	facts := WorkstreamIssueFacts{
		Status:   protocol.IssueStatus(status),
		Archived: archived || threadStatus == string(protocol.ThreadStatusArchived),
		Started: messageCount > 0 || (lastTurnID != nil && *lastTurnID != "") ||
			threadStatus == string(protocol.ThreadStatusRunning) || isAwaitingOwnerThreadStatus(threadStatus),
	}
	if err := loadWorkstreamIssueFactsTx(ctx, tx, workstreamID, issueID, threadStatus, &facts); err != nil {
		return nil, err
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
	name := title
	if name == "" {
		name = code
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

// loadWorkstreamIssueFactsTx fills Busy, HasReview, HeldTodo, HeldInProgress and ArchivedFrom.
func loadWorkstreamIssueFactsTx(ctx context.Context, tx pgx.Tx, workstreamID, issueID, threadStatus string, f *WorkstreamIssueFacts) error {
	err := tx.QueryRow(ctx, `
        SELECT
          EXISTS (SELECT 1 FROM threads c WHERE c.captain_id = $1 AND NOT c.archived
                  AND c.status IN ('running', 'awaiting_approval', 'awaiting_question', 'awaiting_plan')),
          EXISTS (SELECT 1 FROM issue_links l WHERE l.kind = 'pr' AND (l.issue_id = $2 OR l.issue_id IN (
                  SELECT o.id FROM issues o WHERE o.captain_id = $1 AND o.id <> $2
                    AND o.status NOT IN ('done', 'cancelled') AND o.deleted_private_thread_id IS NULL)))`,
		workstreamID, issueID).Scan(&f.Busy, &f.HasReview)
	if err != nil {
		return fmt.Errorf("load workstream crew and review state: %w", err)
	}
	if threadStatus == string(protocol.ThreadStatusRunning) || isAwaitingOwnerThreadStatus(threadStatus) {
		f.Busy = true
	}
	f.Started = f.Started || f.Busy // live crew means the room has started work

	var actorKind, from, to string
	var data []byte
	var turnSince bool
	err = tx.QueryRow(ctx, `
        SELECT e.actor_kind, e.from_value, e.to_value, COALESCE(e.data, '{}'::jsonb)::text,
          EXISTS (SELECT 1 FROM threads t JOIN turns tr ON tr.id = t.last_turn_id
                  WHERE t.id = $2 AND tr.created_at > e.created_at)
        FROM issue_events e WHERE e.issue_id = $1 AND e.kind = 'status_changed'
        ORDER BY e.created_at DESC, e.id DESC LIMIT 1`, issueID, workstreamID).Scan(&actorKind, &from, &to, &data, &turnSince)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load latest workstream status change: %w", err)
	}
	// Answering an ask restores from needs_you as the answering person: not a choice to hold.
	chosen := actorKind == string(protocol.IssueActorUser) && from != string(protocol.IssueStatusNeedsYou)
	f.HeldTodo = chosen && to == string(protocol.IssueStatusTodo) && !turnSince
	f.HeldInProgress = chosen && to == string(protocol.IssueStatusInProgress)
	if to == string(protocol.IssueStatusCancelled) && f.Status == protocol.IssueStatusCancelled &&
		isArchiveStatusEvent(data) {
		f.ArchivedFrom = protocol.IssueStatus(from)
	}
	return nil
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

// WorkstreamIDsPage pages every Workstream id (archived included) for the boot status pass.
func (d *DB) WorkstreamIDsPage(ctx context.Context, after string, limit int) ([]string, error) {
	if limit <= 0 {
		limit = 32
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
