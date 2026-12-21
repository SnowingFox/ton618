package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// statusViaAnswer marks a status_changed event that only restores from needs_you (an ask
// answer or an owner comment), so it never counts as a person's status choice (TON-342).
func statusViaAnswer() map[string]any { return map[string]any{"via": "answer"} }

// ErrWorkstreamSyncBusy: another writer holds the tracking issue. The sync is skipped and runs
// again on the next trigger (the caller coalesces), instead of queueing behind the lock.
var ErrWorkstreamSyncBusy = errors.New("workstream tracking issue is busy")

// IsWorkstreamSyncBusy reports whether err is ErrWorkstreamSyncBusy.
func IsWorkstreamSyncBusy(err error) bool { return errors.Is(err, ErrWorkstreamSyncBusy) }

// SyncWorkstreamIssueStatus recomputes a Workstream's tracking issue status from the room's
// current state (TON-342) and applies NextWorkstreamIssueStatus. It locks the tracker without
// waiting (ErrWorkstreamSyncBusy when held), then reads the room, crew and history in fresh
// statements, so the answer always reflects state at or after the lock. It returns the updated
// issue when the status changed, nil when nothing changed or id has no tracking issue.
func (d *DB) SyncWorkstreamIssueStatus(ctx context.Context, workstreamID string) (*protocol.Issue, error) {
	return d.syncWorkstreamIssueStatus(ctx, workstreamID, false)
}

// SyncWorkstreamIssueStatusWait is SyncWorkstreamIssueStatus that waits for the tracker lock
// (the boot pass, which must not skip a room).
func (d *DB) SyncWorkstreamIssueStatusWait(ctx context.Context, workstreamID string) (*protocol.Issue, error) {
	return d.syncWorkstreamIssueStatus(ctx, workstreamID, true)
}

func (d *DB) syncWorkstreamIssueStatus(ctx context.Context, workstreamID string, wait bool) (*protocol.Issue, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)

	lock := `SELECT id, status FROM issues
        WHERE workstream_id = $1 AND captain_id = $1 AND deleted_private_thread_id IS NULL
        FOR NO KEY UPDATE`
	if !wait {
		lock += ` NOWAIT`
	}
	var issueID, status string
	err = tx.QueryRow(ctx, lock, workstreamID).Scan(&issueID, &status)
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

// loadWorkstreamIssueFactsTx reads the room, its crew and the tracker history after the tracker
// lock is held. It returns the room's display name ("" when the room is not a Workstream).
func loadWorkstreamIssueFactsTx(ctx context.Context, tx pgx.Tx, workstreamID, issueID string, status protocol.IssueStatus) (WorkstreamIssueFacts, string, error) {
	f := WorkstreamIssueFacts{Status: status}
	var (
		title, code, threadStatus string
		archived, crewBusy        bool
		messageCount              int
		lastTurnID                *string
		lastTurnAt                *time.Time
	)
	err := tx.QueryRow(ctx, `
        SELECT t.title, t.code, t.status, t.archived, t.message_count, t.last_turn_id,
          (SELECT tr.created_at FROM turns tr WHERE tr.id = t.last_turn_id),
          EXISTS (SELECT 1 FROM threads c WHERE c.captain_id = t.id AND NOT c.archived
                  AND c.status IN ('running', 'awaiting_approval', 'awaiting_question', 'awaiting_plan'))
        FROM threads t WHERE t.id = $1 AND t.is_captain AND t.captain_kind = 'workstream'`, workstreamID).
		Scan(&title, &code, &threadStatus, &archived, &messageCount, &lastTurnID, &lastTurnAt, &crewBusy)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, "", nil
	}
	if err != nil {
		return f, "", fmt.Errorf("load workstream room state: %w", err)
	}
	roomBusy := threadStatus == string(protocol.ThreadStatusRunning) || isAwaitingOwnerThreadStatus(threadStatus)
	f.Archived = archived || threadStatus == string(protocol.ThreadStatusArchived)
	f.Busy = roomBusy || crewBusy
	f.Started = messageCount > 0 || (lastTurnID != nil && *lastTurnID != "") || f.Busy
	if err := loadWorkstreamStatusHistoryTx(ctx, tx, issueID, lastTurnAt, &f); err != nil {
		return f, "", err
	}
	if workstreamReviewDecides(f) {
		if err := tx.QueryRow(ctx, workstreamReviewCheckSQL, workstreamID, issueID).Scan(&f.HasReview); err != nil {
			return f, "", fmt.Errorf("load workstream review state: %w", err)
		}
	}
	name := title
	if name == "" {
		name = code
	}
	if name == "" {
		name = "Workstream"
	}
	return f, name, nil
}

// workstreamReviewCheckSQL probes PR links by issue id (idx_issue_links_issue_id) for the
// tracker and the room's open issues (idx_issues_captain_id): never a scan over every link.
const workstreamReviewCheckSQL = `
        SELECT EXISTS (SELECT 1 FROM issue_links l WHERE l.issue_id = $2 AND l.kind = 'pr')
            OR EXISTS (SELECT 1 FROM issues o
                       JOIN LATERAL (SELECT 1 FROM issue_links l WHERE l.issue_id = o.id AND l.kind = 'pr' LIMIT 1) pr ON TRUE
                       WHERE o.captain_id = $1 AND o.id <> $2 AND o.deleted_private_thread_id IS NULL
                         AND o.status NOT IN ('done', 'cancelled'))`

// loadWorkstreamStatusHistoryTx fills HeldTodo, HeldInProgress and ArchivedFrom from the
// tracker's status events (idx_issue_events_issue_created).
func loadWorkstreamStatusHistoryTx(ctx context.Context, tx pgx.Tx, issueID string, lastTurnAt *time.Time, f *WorkstreamIssueFacts) error {
	// The person's latest explicit choice: a user status change that is not an answer restore.
	var choice string
	var choiceAt time.Time
	err := tx.QueryRow(ctx, `
        SELECT to_value, created_at FROM issue_events
        WHERE issue_id = $1 AND kind = 'status_changed' AND actor_kind = 'user'
          AND COALESCE(data->>'via', '') <> 'answer'
        ORDER BY created_at DESC, id DESC LIMIT 1`, issueID).Scan(&choice, &choiceAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("load latest workstream status choice: %w", err)
	}
	switch protocol.IssueStatus(choice) {
	case protocol.IssueStatusTodo:
		f.HeldTodo = lastTurnAt == nil || !lastTurnAt.After(choiceAt)
	case protocol.IssueStatusInProgress:
		f.HeldInProgress = true
	}

	if f.Status != protocol.IssueStatusCancelled {
		return nil
	}
	var from string
	var data []byte
	err = tx.QueryRow(ctx, `
        SELECT from_value, COALESCE(data, '{}'::jsonb)::text FROM issue_events
        WHERE issue_id = $1 AND kind = 'status_changed'
        ORDER BY created_at DESC, id DESC LIMIT 1`, issueID).Scan(&from, &data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load latest workstream status change: %w", err)
	}
	if isArchiveStatusEvent(data) {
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

// IsWorkstreamRoom reports whether id is a Workstream captain (used to filter crew snapshots
// before scheduling a sync; callers cache the answer).
func (d *DB) IsWorkstreamRoom(ctx context.Context, id string) (bool, error) {
	var ok bool
	err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM threads WHERE id = $1 AND is_captain AND captain_kind = 'workstream')`, id).Scan(&ok)
	return ok, err
}

// ExplainWorkstreamReviewCheck returns the query plan of the PR check (tests guard the index use).
func (d *DB) ExplainWorkstreamReviewCheck(ctx context.Context, workstreamID, issueID string) (string, error) {
	rows, err := d.pool.Query(ctx, `EXPLAIN (ANALYZE, COSTS OFF) `+workstreamReviewCheckSQL, workstreamID, issueID)
	if err != nil {
		return "", err
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	out := ""
	for _, l := range lines {
		out += l + "\n"
	}
	return out, nil
}
