package db

import (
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

// UpsertGitHubIssue creates or updates a native issue keyed by (workspace_id, github_issue_url).
// Events are attributed to the system actor (name "GitHub"): created for a new issue, one event
// per changed field on re-import.
func (d *DB) UpsertGitHubIssue(ctx context.Context, issue protocol.Issue) (protocol.Issue, error) {
	return d.ImportGitHubIssue(ctx, issue, nil)
}

// ImportGitHubIssue checks an existing match under lock. Authorization of
// the requested destination never grants access to a prior import.
func (d *DB) ImportGitHubIssue(ctx context.Context, issue protocol.Issue, mayUpdate func(protocol.Issue) bool) (protocol.Issue, error) {
	issue.GitHubIssueURL = strings.TrimSpace(issue.GitHubIssueURL)
	if issue.GitHubIssueURL == "" {
		return protocol.Issue{}, errors.New("github issue url is required")
	}
	if issue.WorkspaceID == "" {
		issue.WorkspaceID = DefaultWorkspaceID
	}

	var explicitStatus string
	if strings.TrimSpace(string(issue.Status)) != "" {
		norm := protocol.NormalizeIssueStatus(string(issue.Status))
		if !protocol.IsValidIssueStatus(norm) {
			return protocol.Issue{}, fmt.Errorf("invalid issue status %q", issue.Status)
		}
		explicitStatus = string(norm)
	}
	var explicitPriority string
	if strings.TrimSpace(string(issue.Priority)) != "" {
		norm := protocol.NormalizeIssuePriority(string(issue.Priority))
		if !protocol.IsValidIssuePriority(norm) {
			return protocol.Issue{}, fmt.Errorf("invalid issue priority %q", issue.Priority)
		}
		explicitPriority = string(norm)
	}

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.Issue{}, fmt.Errorf("begin upsert github issue tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now().UTC()
	args := []any{issue.WorkspaceID, issue.GitHubIssueURL}
	visible := issueViewerSQL(ctx, &args)
	existing, lookupErr := scanIssue(tx.QueryRow(ctx, `
		SELECT `+issueSelectColsAliased+`
		FROM issues i
		WHERE i.workspace_id = $1 AND i.github_issue_url = $2 AND `+visible+`
		FOR UPDATE OF i
	`, args...))

	var saved protocol.Issue
	if lookupErr == nil {
		if existing.WorkstreamID != "" || (mayUpdate != nil && !mayUpdate(existing)) {
			return protocol.Issue{}, ErrNotFound
		}
		if mayUpdate != nil {
			// The upstream open/closed state seeds new imports only.
			explicitStatus = ""
		}
		nextTitle := strings.TrimSpace(issue.Title)
		if nextTitle == "" {
			nextTitle = existing.Title
		}
		nextStatus := string(existing.Status)
		if explicitStatus != "" {
			nextStatus = explicitStatus
		}
		nextPriority := string(existing.Priority)
		if explicitPriority != "" {
			nextPriority = explicitPriority
		}
		nextProjectID := existing.ProjectID
		if strings.TrimSpace(issue.ProjectID) != "" {
			nextProjectID = strings.TrimSpace(issue.ProjectID)
		}
		nextCaptainID := existing.CaptainID
		if strings.TrimSpace(issue.CaptainID) != "" {
			nextCaptainID = strings.TrimSpace(issue.CaptainID)
		}
		nextAssigned := existing.AssignedThreadID
		if strings.TrimSpace(issue.AssignedThreadID) != "" {
			nextAssigned = strings.TrimSpace(issue.AssignedThreadID)
		}
		nextGHNum := existing.GitHubIssueNumber
		if issue.GitHubIssueNumber > 0 {
			nextGHNum = issue.GitHubIssueNumber
		}
		nextLabels := existing.Labels
		if issue.Labels != nil {
			nextLabels = normalizeIssueLabels(issue.Labels)
		} else if nextLabels == nil {
			nextLabels = []string{}
		}
		labelsJSON, err := json.Marshal(nextLabels)
		if err != nil {
			return protocol.Issue{}, fmt.Errorf("marshal issue labels: %w", err)
		}

		saved, err = scanIssue(tx.QueryRow(ctx, `
			UPDATE issues
			SET project_id = $2,
				captain_id = $3,
				title = $4,
				description = $5,
				status = $6,
				priority = $7,
				assigned_thread_id = $8,
				labels = $9,
				github_issue_number = $10,
				updated_at = $11
			WHERE id = $1
			RETURNING `+issueSelectCols+`
		`, existing.ID, nullableString(nextProjectID), nullableString(nextCaptainID),
			nextTitle, issue.Description, nextStatus, nextPriority,
			nullableString(nextAssigned), labelsJSON, nextGHNum, now))
		if err != nil {
			return protocol.Issue{}, fmt.Errorf("update github issue: %w", err)
		}
	} else if errors.Is(lookupErr, pgx.ErrNoRows) {
		if issue.ID == "" {
			issue.ID = uuid.NewString()
		}
		issue.Title = strings.TrimSpace(issue.Title)
		if issue.Title == "" {
			return protocol.Issue{}, errors.New("issue title is required")
		}
		if explicitStatus == "" {
			explicitStatus = string(protocol.IssueStatusTodo)
		}
		if explicitPriority == "" {
			explicitPriority = string(protocol.IssuePriorityNormal)
		}
		labelsJSON, err := json.Marshal(normalizeIssueLabels(issue.Labels))
		if err != nil {
			return protocol.Issue{}, fmt.Errorf("marshal issue labels: %w", err)
		}

		wsID, code, num, err := allocateIssueCodeTx(ctx, tx, issue.WorkspaceID, issue.ProjectID, now)
		if err != nil {
			return protocol.Issue{}, err
		}

		saved, err = scanIssue(tx.QueryRow(ctx, `
			INSERT INTO issues (
				id, workspace_id, project_id, captain_id, code, number,
				title, description, status, priority, parent_issue_id, assigned_thread_id,
				labels, github_issue_url, github_issue_number, created_at, updated_at
			)
			VALUES (
				$1, $2, $3, $4, $5, $6,
				$7, $8, $9, $10, $11, $12,
				$13, $14, $15, $16, $16
			)
			ON CONFLICT (workspace_id, github_issue_url) WHERE github_issue_url <> ''
			DO NOTHING
			RETURNING `+issueSelectCols+`
		`, issue.ID, wsID, nullableString(issue.ProjectID), nullableString(issue.CaptainID),
			code, num, issue.Title, issue.Description, explicitStatus, explicitPriority,
			nullableString(issue.ParentIssueID), nullableString(issue.AssignedThreadID),
			labelsJSON, issue.GitHubIssueURL, issue.GitHubIssueNumber, now))
		// The unique URL may be held by an invisible issue, a deleted room
		// or a concurrent insert. Never update an unverified conflict.
		if errors.Is(err, pgx.ErrNoRows) {
			return protocol.Issue{}, ErrNotFound
		}
		if err != nil {
			return protocol.Issue{}, fmt.Errorf("insert github issue: %w", err)
		}
	} else {
		return protocol.Issue{}, fmt.Errorf("lookup github issue: %w", lookupErr)
	}

	if err := upsertAssignedThreadLinkTx(ctx, tx, saved.ID, saved.AssignedThreadID, now); err != nil {
		return protocol.Issue{}, err
	}

	w := newIssueEventWriter(tx, githubIssueActor, now)
	if lookupErr == nil {
		err = emitIssueUpdateEventsTx(ctx, w, existing, saved)
	} else {
		err = emitIssueCreatedEventsTx(ctx, w, saved)
	}
	if err != nil {
		return protocol.Issue{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.Issue{}, fmt.Errorf("commit upsert github issue tx: %w", err)
	}
	if lookupErr == nil {
		d.settleFlowsAfterIssueStatus(ctx, saved.ID, existing.Status, saved.Status)
	}

	batch := []protocol.Issue{saved}
	if err := d.hydrateIssues(ctx, batch); err != nil {
		return protocol.Issue{}, err
	}
	return batch[0], nil
}
