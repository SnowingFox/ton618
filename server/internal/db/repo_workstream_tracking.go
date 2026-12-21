package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

var ErrWorkstreamTracker = errors.New("the tracking issue must stay linked and assigned to its Workstream")

// CreateWorkstream commits the captain, runtime, tracking issue, assignment link
// and native issue events together, before a first turn can observe the thread.
func (d *DB) CreateWorkstream(ctx context.Context, th protocol.Thread, machineID string) (protocol.Thread, protocol.Issue, error) {
	if !protocol.IsWorkstream(th) {
		return protocol.Thread{}, protocol.Issue{}, errors.New("expected a workstream")
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return protocol.Thread{}, protocol.Issue{}, err
	}
	defer tx.Rollback(ctx)
	created, err := insertThreadTx(ctx, tx, th)
	if err != nil {
		return protocol.Thread{}, protocol.Issue{}, err
	}
	if machineID != "" {
		if _, err := tx.Exec(ctx, "UPDATE threads SET machine_id = $2 WHERE id = $1", created.ID, machineID); err != nil {
			return protocol.Thread{}, protocol.Issue{}, fmt.Errorf("bind workstream machine: %w", err)
		}
	}
	issue, err := insertWorkstreamIssueTx(ctx, tx, created)
	if err != nil {
		return protocol.Thread{}, protocol.Issue{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.Thread{}, protocol.Issue{}, err
	}
	return created, issue, nil
}

func insertWorkstreamIssueTx(ctx context.Context, tx pgx.Tx, created protocol.Thread) (protocol.Issue, error) {
	status := protocol.IssueStatusTodo
	if created.Status == protocol.ThreadStatusRunning || created.MessageCount > 0 || (created.BotConfig != nil && created.BotConfig.Workstream != nil && created.BotConfig.Workstream.Goal != "") {
		status = protocol.IssueStatusInProgress
	}
	issue, err := insertIssueTx(ctx, tx, protocol.Issue{
		WorkspaceID: created.WorkspaceID, ProjectID: created.ProjectID, Title: created.Title,
		WorkstreamID: created.ID, CaptainID: created.ID, AssignedThreadID: created.ID,
		Status: status, Labels: []string{"workstream"},
	})
	if err != nil {
		return protocol.Issue{}, err
	}
	if issue.WorkspaceID != created.WorkspaceID {
		return protocol.Issue{}, ErrNotFound
	}
	return issue, nil
}

// WorkstreamIssueCode also finds closed issues and is independent of the
// preamble's limit on recent open issues.
func (d *DB) WorkstreamIssueCode(ctx context.Context, workspaceID, id string) (string, error) {
	var code string
	err := d.pool.QueryRow(ctx, `SELECT i.code FROM issues i JOIN threads t ON t.id=i.workstream_id
        WHERE i.workspace_id=$1 AND i.workstream_id=$2 AND i.captain_id=$2
          AND (t.visibility <> 'private' OR t.created_by_user_id IS NOT NULL)`, workspaceID, id).Scan(&code)
	return code, mapNotFound(err)
}

// AttachWorkstreamTracking only looks up already-visible captain IDs. Never
// infer ownership from an editable label or an incidental crew link.
func (d *DB) AttachWorkstreamTracking(ctx context.Context, workspaceID string, cards []protocol.WorkstreamCard) error {
	if len(cards) == 0 {
		return nil
	}
	ids := make([]string, 0, len(cards))
	byID := make(map[string]*protocol.WorkstreamCard, len(cards))
	for i := range cards {
		ids = append(ids, cards[i].ID)
		byID[cards[i].ID] = &cards[i]
	}
	rows, err := d.pool.Query(ctx, `SELECT `+issueSelectCols+` FROM issues
        WHERE workspace_id=$1 AND workstream_id=ANY($2) AND captain_id=workstream_id`, workspaceID, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	issues := make([]protocol.Issue, 0, len(cards))
	for rows.Next() {
		iss, err := scanIssue(rows)
		if err != nil {
			return err
		}
		issues = append(issues, iss)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := d.hydrateIssues(ctx, issues); err != nil {
		return err
	}
	for _, iss := range issues {
		card := byID[iss.WorkstreamID]
		card.Issue = trackingIssueSummary(iss, card.Thread)
	}

	counts, err := d.pool.Query(ctx, `SELECT captain_id, COUNT(*) FROM outcomes
        WHERE workspace_id=$1 AND captain_id=ANY($2) AND status=ANY($3) GROUP BY captain_id`,
		workspaceID, ids, outcomeStatusStrings(protocol.OpenOutcomeStatuses))
	if err != nil {
		return err
	}
	defer counts.Close()
	for counts.Next() {
		var id string
		var count int
		if err := counts.Scan(&id, &count); err != nil {
			return err
		}
		byID[id].OutcomesCount = count
	}
	return counts.Err()
}

func trackingIssueSummary(iss protocol.Issue, th protocol.Thread) *protocol.WorkstreamTrackingIssue {
	summary := &protocol.WorkstreamTrackingIssue{
		ID: iss.ID, Code: iss.Code, Status: iss.Status, Priority: iss.Priority,
		NeedsYou: iss.NeedsYou, ActiveAsk: iss.ActiveAsk, UpdatedAt: iss.UpdatedAt, PRCount: iss.PRCount,
		CreatorUserID: th.CreatedByUserID,
	}
	// Native issues are assigned to threads. The responsible person is
	// the owner of the assigned team captain.
	if iss.AssignedThreadID == th.ID {
		summary.AssigneeUserID = th.CreatedByUserID
	}
	if iss.SubIssueCount > 0 {
		summary.SubIssueCounts = &protocol.WorkstreamSubIssueCounts{Done: iss.SubIssueDoneCount, Total: iss.SubIssueCount}
	}
	return summary
}

// MissingWorkstreamTrackers pages over the partial captain_kind index. Archived
// rooms stay out of the open backlog until restored.
func (d *DB) MissingWorkstreamTrackers(ctx context.Context, after string) ([]string, error) {
	rows, err := d.pool.Query(ctx, `
        SELECT t.id FROM threads t
        WHERE t.captain_kind='workstream' AND t.is_captain AND NOT t.archived AND t.id > $1
          AND (t.visibility <> 'private' OR t.created_by_user_id IS NOT NULL)
          AND NOT EXISTS (SELECT 1 FROM issues i WHERE i.workstream_id=t.id)
        ORDER BY t.id LIMIT 32`, after)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// BackfillWorkstreamIssue uses one short transaction per legacy room. Lock
// first, then check again in a fresh statement so another server completing
// the same job neither replaces user edits nor consumes a second issue code.
func (d *DB) BackfillWorkstreamIssue(ctx context.Context, id string) (*protocol.Issue, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	th, err := scanThread(tx.QueryRow(ctx, `SELECT `+threadSelectCols+` FROM threads
        WHERE id=$1 AND captain_kind='workstream' AND is_captain AND NOT archived
          AND (visibility <> 'private' OR created_by_user_id IS NOT NULL) FOR NO KEY UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var tracked bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM issues WHERE workstream_id=$1)`, id).Scan(&tracked); err != nil {
		return nil, err
	}
	if tracked {
		return nil, nil
	}
	if th.CreatedByUserID != "" {
		ctx = WithIssueActor(ctx, IssueActor{Kind: protocol.IssueActorUser, ID: th.CreatedByUserID})
	}
	issue, err := insertWorkstreamIssueTx(ctx, tx, th)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, err
	}
	return &issue, nil
}
