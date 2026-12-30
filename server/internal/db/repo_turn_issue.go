package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The issue that a crew's turn is for (turns.crew_issue_id, TON-638). It is chosen once, in the transaction that creates the turn.
// NULL: nothing was recorded, as by a server before migration 155. Empty: the turn has none, and that is known.

// issueForTurn chooses the issue of a new crew turn. known: a retry from the queue already says that there is none.
func issueForTurn(ctx context.Context, q rowQuerier, turn protocol.TurnRecord, known bool) (*string, error) {
	if !known {
		if id, err := crewIssueAtStart(ctx, q, turn); err != nil || id != nil {
			return id, err
		}
	}
	return new(string), nil
}

func priorTurnIssue(ctx context.Context, q rowQuerier, threadID, turnID string) (*string, error) {
	var id *string
	err := q.QueryRow(ctx, `SELECT (SELECT crew_issue_id FROM turns WHERE thread_id = $1 AND id = $2)`, threadID, turnID).Scan(&id)
	return id, err
}

// maxCutsInARow bounds how far back a thread that went on after several restarts looks for the message it works on.
const maxCutsInARow = 20

// issueBeforeCut is what is recorded for the turn that a restart cut. Without a record it is chosen as for a new turn with the
// message of that one (src).
func issueBeforeCut(ctx context.Context, q rowQuerier, threadID string, src *protocol.MessageSource) (*string, *protocol.MessageSource, error) {
	for range maxCutsInARow {
		if src == nil || src.Kind != protocol.MessageSourceRestart {
			return nil, src, nil
		}
		var id *string
		var raw []byte
		err := q.QueryRow(ctx, `SELECT crew_issue_id, source FROM turns WHERE thread_id = $1 AND id = $2`, threadID, src.CutTurnID).Scan(&id, &raw)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, err
		}
		if id != nil {
			return id, nil, nil
		}
		src = nil
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &src); err != nil {
				return nil, nil, fmt.Errorf("source of the cut turn: %w", err)
			}
		}
	}
	return nil, nil, nil
}

// crewIssueAtStart: a dispatch, or a single comment or answer, names the issue. A stale reference or a batch of answers never
// means "pick another". A message that names none is about the only issue of the crew, or the only one that is still open.
func crewIssueAtStart(ctx context.Context, q rowQuerier, turn protocol.TurnRecord) (*string, error) {
	id, src, err := issueBeforeCut(ctx, q, turn.ThreadID, turn.Source)
	if err != nil || id != nil {
		return id, err
	}
	code, captain := "", ""
	if src != nil {
		switch src.Kind {
		case protocol.MessageSourceIssueComment:
			code = strings.TrimSpace(src.IssueCode)
			if code == "" || len(src.Items) != 0 {
				return nil, nil
			}
		case protocol.MessageSourceThread:
			if src.IssueCode != "" {
				if src.Relation != "captain" || src.ThreadID == "" {
					return nil, nil
				}
				code, captain = src.IssueCode, src.ThreadID
			}
		}
	}
	// It counts assignments, not issues that are only linked.
	var all, open []string
	if err := q.QueryRow(ctx, `
		SELECT COALESCE(array_agg(i.id), '{}'), COALESCE(array_agg(i.id) FILTER (WHERE i.status NOT IN ('done', 'cancelled')), '{}')
		FROM issues i JOIN threads t ON t.id = i.assigned_thread_id AND t.workspace_id = i.workspace_id
		WHERE t.id = $1 AND i.deleted_private_thread_id IS NULL AND ($2 = '' OR i.code = $2)
		  AND ($3 = '' OR t.captain_id = $3)`, turn.ThreadID, code, captain).Scan(&all, &open); err != nil {
		return nil, err
	}
	switch {
	case len(all) == 1:
		return &all[0], nil
	case len(open) == 1:
		return &open[0], nil
	}
	return nil, nil
}

// queuedRetryIssue reads the binding before the run leaves the queue. A
// person's messages can run together: a retry with no assignment, or retries
// that disagree, must still prevent a fresh selection at launch.
func queuedRetryIssue(ctx context.Context, tx pgx.Tx, threadID string, ids []string) (issueID *string, retry bool, err error) {
	var issues []string
	if err := tx.QueryRow(ctx, `
		SELECT ARRAY(SELECT DISTINCT retry_crew_issue_id FROM thread_queued_messages
			WHERE thread_id = $1 AND id = ANY($2) AND retry_crew_issue_id IS NOT NULL)
	`, threadID, ids).Scan(&issues); err != nil {
		return nil, false, fmt.Errorf("read queued retry issues: %w", err)
	}
	if len(issues) == 1 {
		return nullableString(issues[0]), true, nil
	}
	return nil, len(issues) > 0, nil
}

// CrewTurnIssue reads the live state of the same assignment, including after
// a server restart. A deleted, reassigned or inaccessible issue is missing.
// For a turn of an older server, which recorded nothing, it is chosen now.
func (d *DB) CrewTurnIssue(ctx context.Context, threadID, turnID string) (protocol.Issue, error) {
	id, err := priorTurnIssue(ctx, d.pool, threadID, turnID)
	if err == nil && id == nil {
		// A restart that cut the turn is no other source: issueBeforeCut reads that of the turn itself.
		id, err = crewIssueAtStart(ctx, d.pool, protocol.TurnRecord{ThreadID: threadID, Source: &protocol.MessageSource{Kind: protocol.MessageSourceRestart, CutTurnID: turnID}})
	}
	if err != nil {
		return protocol.Issue{}, fmt.Errorf("issue of the turn: %w", err)
	}
	if id == nil {
		return protocol.Issue{}, ErrNotFound
	}
	args := []any{threadID, turnID, *id}
	visible := issueViewerSQL(ctx, &args)
	issue, err := scanIssue(d.pool.QueryRow(ctx, `
		SELECT `+issueSelectColsAliased+`
		FROM turns u JOIN threads t ON t.id = u.thread_id
		JOIN issues i ON i.id = $3 AND i.workspace_id = t.workspace_id AND i.assigned_thread_id = t.id
		WHERE t.id = $1 AND u.id = $2 AND t.captain_id IS NOT NULL
		  AND (i.captain_id IS NULL OR i.captain_id = t.captain_id) AND `+visible, args...))
	return issue, mapNotFound(err)
}
