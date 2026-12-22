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
// when an ask is posted, leaving it when it is answered or skipped or an owner comment reopens it). They
// toggle needs_you only and never count as a person's status choice (TON-342).
func statusViaAsk() map[string]any { return map[string]any{"via": "ask"} }

// statusViaClosedAsk also says whose question was answered or skipped, so a question another agent
// posted meanwhile stays usable for its own request (see legacyAskSourceSQL).
func statusViaClosedAsk(ask protocol.IssueAsk) map[string]any {
	data := statusViaAsk()
	if ask.AskedByID != "" {
		data["askedByKind"], data["askedById"] = string(ask.AskedByKind), ask.AskedByID
	}
	return data
}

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
	d.markIssueFlowsDirty(issueID, facts.Status, next) // TON-350: archive/restore marks its flows for the reconciler
	batch := []protocol.Issue{updated}
	if err := d.hydrateIssues(ctx, batch); err != nil {
		return nil, err
	}
	return &batch[0], nil
}

// workstreamFactsCols reads every fact the rule needs for room t and its tracker i in one
// statement: the room, whether any live crew is busy, whether any crew has ever run a turn
// (durable, so a crew turn that started and finished between two reads still counts) and
// whether a crew turn started after the person's latest pick, whether a PR is linked (probing
// idx_issue_links_issue_id for the tracker and each open room issue via idx_issues_captain_id),
// the person's latest explicit status pick (ask-lifecycle events excluded) and the latest
// status change. The same columns serve the locked per-room read and the set-based sweep.
const workstreamFactsCols = `
  t.id, i.id, i.status, t.title, t.code, t.status, t.archived, t.message_count, COALESCE(t.last_turn_id, ''),
  (SELECT tr.created_at FROM turns tr WHERE tr.id = t.last_turn_id),
  EXISTS (SELECT 1 FROM threads c WHERE c.captain_id = t.id AND NOT c.archived
          AND c.status IN ('running', 'awaiting_approval', 'awaiting_question', 'awaiting_plan')),
  EXISTS (SELECT 1 FROM threads c WHERE c.captain_id = t.id
          AND (c.message_count > 0 OR COALESCE(c.last_turn_id, '') <> '')),
  pick.created_at IS NOT NULL AND EXISTS (SELECT 1 FROM threads c JOIN turns tr ON tr.id = c.last_turn_id
          WHERE c.captain_id = t.id AND tr.created_at > pick.created_at),
  EXISTS (SELECT 1 FROM issue_links l WHERE l.issue_id = i.id AND l.kind = 'pr')
    OR EXISTS (SELECT 1 FROM issues o
               JOIN LATERAL (SELECT 1 FROM issue_links l WHERE l.issue_id = o.id AND l.kind = 'pr' LIMIT 1) pr ON TRUE
               WHERE o.captain_id = t.id AND o.id <> i.id AND o.deleted_private_thread_id IS NULL
                 AND o.status NOT IN ('done', 'cancelled')),
  pick.to_value, pick.created_at,
  last.from_value, COALESCE(last.data, '{}'::jsonb)::text`

const workstreamFactsJoins = `
LEFT JOIN LATERAL (
  SELECT e.to_value, e.created_at FROM issue_events e
  WHERE e.issue_id = i.id AND e.kind = 'status_changed' AND e.actor_kind = 'user'
    AND COALESCE(e.data->>'via', '') NOT IN ('ask', 'answer')
    AND e.to_value <> 'needs_you'
  ORDER BY e.created_at DESC, e.id DESC LIMIT 1) pick ON TRUE
LEFT JOIN LATERAL (
  SELECT e.from_value, e.data FROM issue_events e
  WHERE e.issue_id = i.id AND e.kind = 'status_changed'
  ORDER BY e.created_at DESC, e.id DESC LIMIT 1) last ON TRUE`

// workstreamFactsSQL is the locked per-room read ($1 room, $2 tracker).
const workstreamFactsSQL = `SELECT ` + workstreamFactsCols + `
FROM threads t JOIN issues i ON i.id = $2` + workstreamFactsJoins + `
WHERE t.id = $1 AND t.is_captain AND t.captain_kind = 'workstream'`

// workstreamSweepSQL is the set-based, read-only sweep: one page of rooms with their tracker
// facts ($1 cursor, $2 page size). No locks; rooms whose desired status differs are then synced.
const workstreamSweepSQL = `SELECT ` + workstreamFactsCols + `
FROM threads t
JOIN issues i ON i.workstream_id = t.id AND i.captain_id = t.id AND i.deleted_private_thread_id IS NULL` + workstreamFactsJoins + `
WHERE t.captain_kind = 'workstream' AND t.is_captain AND t.id > $1
ORDER BY t.id LIMIT $2`

// workstreamFactsRow is one scanned facts row.
type workstreamFactsRow struct {
	roomID, issueID, name string
	facts                 WorkstreamIssueFacts
}

func scanWorkstreamFacts(row pgx.Row) (workstreamFactsRow, error) {
	var (
		out                               workstreamFactsRow
		status, title, code, threadStatus string
		lastTurnID                        string
		archived, crewBusy, hasReview     bool
		crewWorked, crewTurnSincePick     bool
		messageCount                      int
		lastTurnAt, pickAt                *time.Time
		pick, lastFrom, lastData          *string
	)
	if err := row.Scan(&out.roomID, &out.issueID, &status, &title, &code, &threadStatus, &archived, &messageCount,
		&lastTurnID, &lastTurnAt, &crewBusy, &crewWorked, &crewTurnSincePick, &hasReview, &pick, &pickAt, &lastFrom, &lastData); err != nil {
		return out, err
	}
	f := WorkstreamIssueFacts{Status: protocol.IssueStatus(status), HasReview: hasReview}
	roomBusy := threadStatus == string(protocol.ThreadStatusRunning) || isAwaitingOwnerThreadStatus(threadStatus)
	f.Archived = archived || threadStatus == string(protocol.ThreadStatusArchived)
	f.Busy = roomBusy || crewBusy
	// Work has started once the room or any crew has run a turn (durable rows), or is live now.
	f.Started = messageCount > 0 || lastTurnID != "" || crewWorked || f.Busy
	if pick != nil && pickAt != nil {
		switch protocol.IssueStatus(*pick) {
		case protocol.IssueStatusTodo:
			// A person's Todo holds until a room or crew turn starts after it.
			f.HeldTodo = (lastTurnAt == nil || !lastTurnAt.After(*pickAt)) && !crewTurnSincePick
		case protocol.IssueStatusInProgress:
			f.HeldInProgress = true
		}
	}
	if f.Status == protocol.IssueStatusCancelled && lastFrom != nil && lastData != nil && isArchiveStatusEvent([]byte(*lastData)) {
		f.ArchivedFrom = protocol.IssueStatus(*lastFrom)
	}
	out.facts = f
	out.name = strings.TrimSpace(title)
	if out.name == "" {
		out.name = code
	}
	if out.name == "" {
		out.name = "Workstream"
	}
	return out, nil
}

// loadWorkstreamIssueFactsTx evaluates workstreamFactsSQL inside the locked transaction. It
// returns the room's display name ("" when the room is not a Workstream).
func loadWorkstreamIssueFactsTx(ctx context.Context, tx pgx.Tx, workstreamID, issueID string, _ protocol.IssueStatus) (WorkstreamIssueFacts, string, error) {
	row, err := scanWorkstreamFacts(tx.QueryRow(ctx, workstreamFactsSQL, workstreamID, issueID))
	if errors.Is(err, pgx.ErrNoRows) {
		return WorkstreamIssueFacts{}, "", nil
	}
	if err != nil {
		return WorkstreamIssueFacts{}, "", fmt.Errorf("load workstream facts: %w", err)
	}
	return row.facts, row.name, nil
}

// WorkstreamSweepPage reads one page of rooms with their tracker facts in ONE read-only
// statement. It returns every room id it read (the caller's room index), the ids whose desired
// status differs from the stored one (only those need a locked sync), and the cursor for the
// next page ("" when the inventory is done).
func (d *DB) WorkstreamSweepPage(ctx context.Context, after string, limit int) (rooms, changed []string, next string, err error) {
	if limit <= 0 {
		limit = 256
	}
	rows, err := d.pool.Query(ctx, workstreamSweepSQL, after, limit)
	if err != nil {
		return nil, nil, "", err
	}
	defer rows.Close()
	for rows.Next() {
		r, err := scanWorkstreamFacts(rows)
		if err != nil {
			return nil, nil, "", err
		}
		rooms = append(rooms, r.roomID)
		if want, _ := NextWorkstreamIssueStatus(r.facts); want != "" && want != r.facts.Status {
			changed = append(changed, r.roomID)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, nil, "", err
	}
	if len(rooms) == limit {
		next = rooms[len(rooms)-1]
	}
	return rooms, changed, next, nil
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

// ExplainWorkstreamFacts returns the query plan of the facts statement (tests guard the indexes).
func (d *DB) ExplainWorkstreamFacts(ctx context.Context, workstreamID, issueID string) (string, error) {
	rows, err := d.pool.Query(ctx, `EXPLAIN (ANALYZE, COSTS OFF) `+workstreamFactsSQL, workstreamID, issueID) // per-room read
	if err != nil {
		return "", err
	}
	lines, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	return strings.Join(lines, "\n"), nil
}
