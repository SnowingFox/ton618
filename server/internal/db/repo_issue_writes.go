package db

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func allocateIssueCodeTx(ctx context.Context, tx pgx.Tx, workspaceID, projectID string, now time.Time) (string, string, int, error) {
	projectID = strings.TrimSpace(projectID)
	if projectID != "" {
		var projWorkspaceID, projName, prefix string
		var nextNum int
		if err := tx.QueryRow(ctx, `
			SELECT workspace_id, name, issue_prefix, next_issue_number
			FROM projects
			WHERE id = $1
			FOR UPDATE
		`, projectID).Scan(&projWorkspaceID, &projName, &prefix, &nextNum); err != nil {
			return "", "", 0, mapNotFound(err)
		}
		if projWorkspaceID != "" {
			workspaceID = projWorkspaceID
		}
		if nextNum < 1 {
			nextNum = 1
		}
		prefix = strings.TrimSpace(prefix)
		if prefix == "" {
			used, err := listUsedIssuePrefixesTx(ctx, tx, workspaceID)
			if err != nil {
				return "", "", 0, err
			}
			prefix = dedupeIssuePrefix(DeriveIssuePrefix(projName), used)
		}

		for {
			cand := fmt.Sprintf("%s-%d", prefix, nextNum)
			var exists bool
			if err := tx.QueryRow(ctx, `
				SELECT EXISTS (SELECT 1 FROM issues WHERE workspace_id = $1 AND code = $2)
			`, workspaceID, cand).Scan(&exists); err != nil {
				return "", "", 0, fmt.Errorf("check issue code collision: %w", err)
			}
			if !exists {
				if _, err := tx.Exec(ctx, `
					UPDATE projects
					SET issue_prefix = $2, next_issue_number = $3, updated_at = $4
					WHERE id = $1
				`, projectID, prefix, nextNum+1, now); err != nil {
					return "", "", 0, fmt.Errorf("advance project issue counter: %w", err)
				}
				return workspaceID, cand, nextNum, nil
			}
			nextNum++
		}
	}

	var nextNum int
	var ownPrefix string
	if err := tx.QueryRow(ctx, `
		SELECT next_issue_number, issue_prefix
		FROM workspaces
		WHERE id = $1
		FOR UPDATE
	`, workspaceID).Scan(&nextNum, &ownPrefix); err != nil {
		return "", "", 0, mapNotFound(err)
	}
	if nextNum < 1 {
		nextNum = 1
	}

	prefix := cmp.Or(ownPrefix, DefaultIssuePrefix)
	for {
		cand := fmt.Sprintf("%s-%d", prefix, nextNum)
		var exists bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM issues WHERE workspace_id = $1 AND code = $2)
		`, workspaceID, cand).Scan(&exists); err != nil {
			return "", "", 0, fmt.Errorf("check issue code collision: %w", err)
		}
		if !exists {
			if _, err := tx.Exec(ctx, `
				UPDATE workspaces
				SET next_issue_number = $2, updated_at = $3
				WHERE id = $1
			`, workspaceID, nextNum+1, now); err != nil {
				return "", "", 0, fmt.Errorf("advance workspace issue counter: %w", err)
			}
			return workspaceID, cand, nextNum, nil
		}
		nextNum++
	}
}

// upsertAssignedThreadLinkTx makes sure the assignee has a thread link. It writes no linked
// event: the assignee_changed event that accompanies a new assignee already implies the link.
func upsertAssignedThreadLinkTx(ctx context.Context, tx pgx.Tx, issueID, threadID string, now time.Time) error {
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return nil
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO issue_links (id, issue_id, kind, thread_id, repo, pr_number, pr_url, created_at)
		VALUES ($1, $2, 'thread', $3, '', 0, '', $4)
		ON CONFLICT (issue_id, thread_id) WHERE thread_id IS NOT NULL DO NOTHING
	`, uuid.NewString(), issueID, threadID, now)
	if err != nil {
		return fmt.Errorf("upsert assigned thread issue link: %w", err)
	}
	return nil
}

// CreateIssue atomically allocates the next sequential issue number/code for the target project
// (or that of the workspace) and inserts the issue. When AssignedThreadID is set, a
// thread link row is also upserted inside the same transaction. DueAt accepts RFC3339 or
// YYYY-MM-DD (see ParseIssueDueAt). The transaction also writes the created event, parent_set /
// sub_issue_added for a parent and assignee_changed for an assignee, attributed to the actor
// from WithIssueActor.
func (d *DB) CreateIssue(ctx context.Context, issue protocol.Issue) (protocol.Issue, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.Issue{}, fmt.Errorf("begin create issue tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	issue.WorkstreamID = "" // Only CreateWorkstream can create a primary tracker.
	created, err := insertIssueTx(ctx, tx, issue)
	if err != nil {
		return protocol.Issue{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.Issue{}, fmt.Errorf("commit create issue tx: %w", err)
	}

	batch := []protocol.Issue{created}
	if err := d.hydrateIssues(ctx, batch); err != nil {
		return protocol.Issue{}, err
	}
	return batch[0], nil
}

func insertIssueTx(ctx context.Context, tx pgx.Tx, issue protocol.Issue) (protocol.Issue, error) {
	if issue.ID == "" {
		issue.ID = uuid.NewString()
	}
	if issue.WorkspaceID == "" {
		issue.WorkspaceID = DefaultWorkspaceID
	}
	issue.Title = strings.TrimSpace(issue.Title)
	if issue.Title == "" {
		return protocol.Issue{}, errors.New("issue title is required")
	}

	if issue.Status == "" {
		issue.Status = protocol.IssueStatusTodo
	} else {
		issue.Status = protocol.NormalizeIssueStatus(string(issue.Status))
		if !protocol.IsValidIssueStatus(issue.Status) {
			return protocol.Issue{}, fmt.Errorf("invalid issue status %q", issue.Status)
		}
	}
	if issue.Priority == "" {
		issue.Priority = protocol.IssuePriorityNormal
	} else {
		issue.Priority = protocol.NormalizeIssuePriority(string(issue.Priority))
		if !protocol.IsValidIssuePriority(issue.Priority) {
			return protocol.Issue{}, fmt.Errorf("invalid issue priority %q", issue.Priority)
		}
	}

	dueAt, err := ParseIssueDueAt(issue.DueAt)
	if err != nil {
		return protocol.Issue{}, err
	}

	labels := normalizeIssueLabels(issue.Labels)
	labelsJSON, err := json.Marshal(labels)
	if err != nil {
		return protocol.Issue{}, fmt.Errorf("marshal issue labels: %w", err)
	}

	now := time.Now().UTC()
	wsID, code, num, err := allocateIssueCodeTx(ctx, tx, issue.WorkspaceID, issue.ProjectID, now)
	if err != nil {
		return protocol.Issue{}, err
	}
	issue.WorkspaceID = wsID
	issue.Code = code
	issue.Number = num

	created, err := scanIssue(tx.QueryRow(ctx, `
		INSERT INTO issues (
			id, workspace_id, project_id, captain_id, code, number,
			title, description, status, priority, parent_issue_id, assigned_thread_id,
			labels, github_issue_url, github_issue_number, due_at, created_at, updated_at, workstream_id
		)
		VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11, $12,
			$13, $14, $15, $17, $16, $16, $18
		)
		RETURNING `+issueSelectCols+`
	`, issue.ID, issue.WorkspaceID, nullableString(issue.ProjectID), nullableString(issue.CaptainID),
		issue.Code, issue.Number, issue.Title, issue.Description, string(issue.Status), string(issue.Priority),
		nullableString(issue.ParentIssueID), nullableString(issue.AssignedThreadID),
		labelsJSON, strings.TrimSpace(issue.GitHubIssueURL), issue.GitHubIssueNumber, now, dueAt, nullableString(issue.WorkstreamID)))
	if err != nil {
		if isUniqueViolation(err) {
			return protocol.Issue{}, fmt.Errorf("create issue conflict: %w", ErrConflict)
		}
		return protocol.Issue{}, fmt.Errorf("create issue: %w", err)
	}

	if err := upsertAssignedThreadLinkTx(ctx, tx, created.ID, created.AssignedThreadID, now); err != nil {
		return protocol.Issue{}, err
	}
	if err := emitIssueCreatedEventsTx(ctx, newIssueEventWriter(tx, issueActorFromContext(ctx), now), created); err != nil {
		return protocol.Issue{}, err
	}

	return created, nil
}

// IssuePatch is a partial issue update: nil fields keep the stored value. String fields set to
// "" clear the value (parent, assignee, captain, due date); Title cannot be cleared. DueAt is
// RFC3339 or YYYY-MM-DD.
type IssuePatch struct {
	Title            *string
	Description      *string
	Status           *protocol.IssueStatus
	Priority         *protocol.IssuePriority
	ParentIssueID    *string
	AssignedThreadID *string
	CaptainID        *string
	Labels           *[]string
	DueAt            *string
}

// IsEmpty reports whether the patch changes nothing.
func (p IssuePatch) IsEmpty() bool {
	return p.Title == nil && p.Description == nil && p.Status == nil && p.Priority == nil &&
		p.ParentIssueID == nil && p.AssignedThreadID == nil && p.CaptainID == nil && p.Labels == nil && p.DueAt == nil
}

// applyTo returns cur with the patch's set fields applied.
func (p IssuePatch) applyTo(cur protocol.Issue) protocol.Issue {
	next := cur
	if p.Title != nil {
		next.Title = *p.Title
	}
	if p.Description != nil {
		next.Description = *p.Description
	}
	if p.Status != nil {
		next.Status = *p.Status
	}
	if p.Priority != nil {
		next.Priority = *p.Priority
	}
	if p.ParentIssueID != nil {
		next.ParentIssueID = strings.TrimSpace(*p.ParentIssueID)
	}
	if p.AssignedThreadID != nil {
		next.AssignedThreadID = strings.TrimSpace(*p.AssignedThreadID)
	}
	if p.CaptainID != nil {
		next.CaptainID = strings.TrimSpace(*p.CaptainID)
	}
	if p.Labels != nil {
		next.Labels = append([]string(nil), (*p.Labels)...)
	}
	if p.DueAt != nil {
		next.DueAt = *p.DueAt
	}
	return next
}

// UpdateIssueFields applies only the patch's set fields to the issue (UUID or short code within
// workspaceID). The row is locked FOR UPDATE and the patch is applied onto the locked row, so
// concurrent patches of different fields never clobber each other and the event log records only
// real changes (actor from WithIssueActor).
func (d *DB) UpdateIssueFields(ctx context.Context, workspaceID, idOrCode string, patch IssuePatch) (protocol.Issue, error) {
	return d.UpdateIssueWith(ctx, workspaceID, idOrCode, func(protocol.Issue) IssuePatch { return patch })
}

// UpdateIssueWith is UpdateIssueFields with the patch computed from the locked current row, for
// conditional changes such as "set the captain only when it has none".
func (d *DB) UpdateIssueWith(ctx context.Context, workspaceID, idOrCode string, patchFor func(cur protocol.Issue) IssuePatch) (protocol.Issue, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	idOrCode = strings.TrimSpace(idOrCode)
	if idOrCode == "" {
		return protocol.Issue{}, ErrNotFound
	}
	return d.updateIssueLocked(ctx, func(tx pgx.Tx) (protocol.Issue, error) {
		return scanIssue(tx.QueryRow(ctx, `
			SELECT `+issueSelectCols+`
			FROM issues
			WHERE workspace_id = $1 AND deleted_private_thread_id IS NULL AND (id = $2 OR UPPER(code) = UPPER($2))
			ORDER BY (id = $2) DESC
			LIMIT 1
			FOR UPDATE
		`, workspaceID, idOrCode))
	}, func(cur protocol.Issue) protocol.Issue {
		return patchFor(cur).applyTo(cur)
	})
}

// UpdateIssue updates an existing issue and ensures any AssignedThreadID is reflected in issue_links.
// issue carries the full desired state (DueAt as RFC3339 or YYYY-MM-DD, "" clears it), so callers
// that read the issue before calling it can overwrite concurrent changes; request handlers use
// UpdateIssueFields instead. Inside the same transaction it locks the current row, diffs it and
// writes one event per changed field (parent changes also write sub_issue_added /
// sub_issue_removed on the parents), attributed to the actor from WithIssueActor.
func (d *DB) UpdateIssue(ctx context.Context, issue protocol.Issue) (protocol.Issue, error) {
	if strings.TrimSpace(issue.ID) == "" {
		return protocol.Issue{}, ErrNotFound
	}
	return d.updateIssueLocked(ctx, func(tx pgx.Tx) (protocol.Issue, error) {
		return scanIssue(tx.QueryRow(ctx, `
			SELECT `+issueSelectCols+`
			FROM issues
			WHERE id = $1 AND deleted_private_thread_id IS NULL
			FOR UPDATE
		`, issue.ID))
	}, func(protocol.Issue) protocol.Issue {
		return issue
	})
}

// updateIssueLocked is the shared update core: inside one transaction it locks the current row
// (lock), computes the next full state from it (next), validates and normalizes that state,
// writes it, upserts the assignee's thread link and writes one event per changed field.
func (d *DB) updateIssueLocked(ctx context.Context, lock func(pgx.Tx) (protocol.Issue, error), next func(cur protocol.Issue) protocol.Issue) (protocol.Issue, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.Issue{}, fmt.Errorf("begin update issue tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	before, err := lock(tx)
	if err != nil {
		return protocol.Issue{}, mapNotFound(err)
	}
	issue := next(before)
	issue.ID = before.ID
	if before.WorkstreamID != "" {
		if issue.CaptainID != before.WorkstreamID || issue.AssignedThreadID != before.WorkstreamID {
			return protocol.Issue{}, ErrWorkstreamTracker
		}
		issue.Labels = append(issue.Labels, "workstream") // normalizeIssueLabels deduplicates the reserved label.
	}

	issue.Title = strings.TrimSpace(issue.Title)
	if issue.Title == "" {
		return protocol.Issue{}, errors.New("issue title is required")
	}
	if strings.TrimSpace(issue.ParentIssueID) != "" && strings.TrimSpace(issue.ParentIssueID) == issue.ID {
		return protocol.Issue{}, errors.New("issue cannot be its own parent")
	}
	if issue.Status == "" {
		issue.Status = protocol.IssueStatusTodo
	} else {
		issue.Status = protocol.NormalizeIssueStatus(string(issue.Status))
		if !protocol.IsValidIssueStatus(issue.Status) {
			return protocol.Issue{}, fmt.Errorf("invalid issue status %q", issue.Status)
		}
	}
	if issue.Priority == "" {
		issue.Priority = protocol.IssuePriorityNormal
	} else {
		issue.Priority = protocol.NormalizeIssuePriority(string(issue.Priority))
		if !protocol.IsValidIssuePriority(issue.Priority) {
			return protocol.Issue{}, fmt.Errorf("invalid issue priority %q", issue.Priority)
		}
	}
	dueAt, err := ParseIssueDueAt(issue.DueAt)
	if err != nil {
		return protocol.Issue{}, err
	}
	labelsJSON, err := json.Marshal(normalizeIssueLabels(issue.Labels))
	if err != nil {
		return protocol.Issue{}, fmt.Errorf("marshal issue labels: %w", err)
	}

	now := time.Now().UTC()
	updated, err := scanIssue(tx.QueryRow(ctx, `
		UPDATE issues
		SET project_id = $2,
			captain_id = $3,
			title = $4,
			description = $5,
			status = $6,
			priority = $7,
			parent_issue_id = $8,
			assigned_thread_id = $9,
			labels = $10,
			github_issue_url = $11,
			github_issue_number = $12,
			due_at = $14,
			updated_at = $13
		WHERE id = $1
		RETURNING `+issueSelectCols+`
	`, issue.ID, nullableString(issue.ProjectID), nullableString(issue.CaptainID),
		issue.Title, issue.Description, string(issue.Status), string(issue.Priority),
		nullableString(issue.ParentIssueID), nullableString(issue.AssignedThreadID),
		labelsJSON, strings.TrimSpace(issue.GitHubIssueURL), issue.GitHubIssueNumber, now, dueAt))
	if err != nil {
		if isUniqueViolation(err) {
			return protocol.Issue{}, fmt.Errorf("update issue conflict: %w", ErrConflict)
		}
		return protocol.Issue{}, mapNotFound(err)
	}

	if before.Status == protocol.IssueStatusNeedsYou && updated.Status != protocol.IssueStatusNeedsYou {
		if err := dismissPendingIssueAskTx(ctx, tx, updated.ID, now); err != nil {
			return protocol.Issue{}, err
		}
	}
	if err := upsertAssignedThreadLinkTx(ctx, tx, updated.ID, updated.AssignedThreadID, now); err != nil {
		return protocol.Issue{}, err
	}
	if err := emitIssueUpdateEventsTx(ctx, newIssueEventWriter(tx, issueActorFromContext(ctx), now), before, updated); err != nil {
		return protocol.Issue{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.Issue{}, fmt.Errorf("commit update issue tx: %w", err)
	}
	d.markIssueFlowsDirty(updated.ID, before.Status, updated.Status)

	batch := []protocol.Issue{updated}
	if err := d.hydrateIssues(ctx, batch); err != nil {
		return protocol.Issue{}, err
	}
	return batch[0], nil
}

// DeleteIssue removes an issue by UUID or short code within workspaceID.
func (d *DB) DeleteIssue(ctx context.Context, workspaceID, idOrCode string) error {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	idOrCode = strings.TrimSpace(idOrCode)
	if idOrCode == "" {
		return ErrNotFound
	}
	var primary bool
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		// Plans before the issue, as whoever changes a plan does.
		var id string
		if err := tx.QueryRow(ctx, `SELECT id FROM issues WHERE workspace_id = $1 AND deleted_private_thread_id IS NULL AND (id = $2 OR UPPER(code) = UPPER($2))
			ORDER BY (id = $2) DESC LIMIT 1`, workspaceID, idOrCode).Scan(&id); err != nil {
			return err
		}
		if err := lockWorkOf(ctx, tx, id, `SELECT NULL::text WHERE FALSE`, `SELECT id FROM issues WHERE id = $1`); err != nil {
			return err
		}
		return tx.QueryRow(ctx, `
        WITH target AS (
            SELECT id, workstream_id FROM issues
            WHERE workspace_id = $1 AND deleted_private_thread_id IS NULL AND (id = $2 OR UPPER(code) = UPPER($2))
            ORDER BY (id = $2) DESC LIMIT 1
        ), removed AS (
            DELETE FROM issues USING target
            WHERE issues.id = target.id AND target.workstream_id IS NULL
        )
        SELECT workstream_id IS NOT NULL FROM target
    `, workspaceID, id).Scan(&primary)
	})
	if err != nil {
		return mapNotFound(err)
	}
	if primary {
		return ErrWorkstreamTracker
	}
	return nil
}
