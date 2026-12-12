package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// IssueFilter configures ListIssues filtering.
type IssueFilter struct {
	WorkspaceID string
	ProjectID   string
	CaptainID   string
	// Status is a canonical status or "open" (needs_you | todo | in_progress | in_review).
	// needs_you also matches open issues whose assigned thread waits on the owner
	// (awaiting approval, a question or a plan decision), mirroring Issue.NeedsYou.
	Status           string
	ParentIssueID    string
	RootOnly         bool
	AssignedThreadID string
	// AssigneeBotID matches issues assigned to the bot itself, or owned by the bot
	// (captain_id) with no assignee yet.
	AssigneeBotID  string
	LinkedThreadID string
	// MentionTokens match issues whose description or any comment contains "@<token>"
	// (case-insensitive, not followed by a letter, digit, '_' or '-'); typically a thread's
	// title and code.
	MentionTokens []string
	Query         string
	Limit         int
	Offset        int
}

const issueSelectCols = `id, workspace_id, project_id, captain_id, code, number,
	title, description, status, priority, parent_issue_id, assigned_thread_id,
	labels, github_issue_url, github_issue_number, due_at, created_at, updated_at`

const issueSelectColsAliased = `i.id, i.workspace_id, i.project_id, i.captain_id, i.code, i.number,
	i.title, i.description, i.status, i.priority, i.parent_issue_id, i.assigned_thread_id,
	i.labels, i.github_issue_url, i.github_issue_number, i.due_at, i.created_at, i.updated_at`

// awaitingOwnerThreadStatuses are the thread statuses in which an assigned crew thread waits
// on the owner, which makes its open issue read as needing you.
const awaitingOwnerThreadStatusesSQL = `('awaiting_approval', 'awaiting_question', 'awaiting_plan')`

func isAwaitingOwnerThreadStatus(status string) bool {
	switch protocol.ThreadStatus(status) {
	case protocol.ThreadStatusAwaitingApproval, protocol.ThreadStatusAwaitingQuestion, protocol.ThreadStatusAwaitingPlan:
		return true
	default:
		return false
	}
}

func isClosedIssueStatus(s protocol.IssueStatus) bool {
	return s == protocol.IssueStatusDone || s == protocol.IssueStatusCancelled
}

func scanIssue(row pgx.Row) (protocol.Issue, error) {
	var iss protocol.Issue
	var projectID, captainID, parentIssueID, assignedThreadID *string
	var status, priority string
	var rawLabels []byte
	var dueAt *time.Time
	var createdAt, updatedAt time.Time

	err := row.Scan(
		&iss.ID, &iss.WorkspaceID, &projectID, &captainID, &iss.Code, &iss.Number,
		&iss.Title, &iss.Description, &status, &priority, &parentIssueID, &assignedThreadID,
		&rawLabels, &iss.GitHubIssueURL, &iss.GitHubIssueNumber, &dueAt, &createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.Issue{}, err
	}
	iss.DueAt = formatIssueDue(dueAt)
	iss.ProjectID = derefString(projectID)
	iss.CaptainID = derefString(captainID)
	iss.ParentIssueID = derefString(parentIssueID)
	iss.AssignedThreadID = derefString(assignedThreadID)
	iss.Status = protocol.IssueStatus(status)
	iss.Priority = protocol.IssuePriority(priority)
	if len(rawLabels) > 0 && string(rawLabels) != "null" {
		var labels []string
		if json.Unmarshal(rawLabels, &labels) == nil && len(labels) > 0 {
			iss.Labels = labels
		}
	}
	iss.CreatedAt = formatTS(createdAt)
	iss.UpdatedAt = formatTS(updatedAt)
	return iss, nil
}

func scanIssueLink(row pgx.Row) (protocol.IssueLink, error) {
	var link protocol.IssueLink
	var kind string
	var threadID *string
	var createdAt time.Time

	err := row.Scan(
		&link.ID, &link.IssueID, &kind, &threadID,
		&link.ThreadCode, &link.ThreadTitle, &link.ThreadStatus,
		&link.Repo, &link.PRNumber, &link.PRURL, &createdAt,
	)
	if err != nil {
		return protocol.IssueLink{}, err
	}
	link.Kind = protocol.IssueLinkKind(kind)
	link.ThreadID = derefString(threadID)
	link.CreatedAt = formatTS(createdAt)
	return link, nil
}

func scanIssueComment(row pgx.Row) (protocol.IssueComment, error) {
	var c protocol.IssueComment
	var createdAt, updatedAt time.Time
	err := row.Scan(
		&c.ID, &c.IssueID, &c.AuthorKind, &c.AuthorID, &c.AuthorName, &c.Body, &createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.IssueComment{}, err
	}
	c.CreatedAt = formatTS(createdAt)
	c.UpdatedAt = formatTS(updatedAt)
	return c, nil
}

func normalizeIssueLabels(labels []string) []string {
	if len(labels) == 0 {
		return []string{}
	}
	seen := make(map[string]bool, len(labels))
	out := make([]string, 0, len(labels))
	for _, raw := range labels {
		lbl := strings.TrimSpace(raw)
		if lbl == "" || seen[lbl] {
			continue
		}
		seen[lbl] = true
		out = append(out, lbl)
	}
	return out
}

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
	if err := tx.QueryRow(ctx, `
		SELECT next_issue_number
		FROM workspaces
		WHERE id = $1
		FOR UPDATE
	`, workspaceID).Scan(&nextNum); err != nil {
		return "", "", 0, mapNotFound(err)
	}
	if nextNum < 1 {
		nextNum = 1
	}

	const fallbackPrefix = "ISS"
	for {
		cand := fmt.Sprintf("%s-%d", fallbackPrefix, nextNum)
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
// (or workspace fallback prefix "ISS") and inserts the issue. When AssignedThreadID is set, a
// thread link row is also upserted inside the same transaction. DueAt accepts RFC3339 or
// YYYY-MM-DD (see ParseIssueDueAt). The transaction also writes the created event, parent_set /
// sub_issue_added for a parent and assignee_changed for an assignee, attributed to the actor
// from WithIssueActor.
func (d *DB) CreateIssue(ctx context.Context, issue protocol.Issue) (protocol.Issue, error) {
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

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.Issue{}, fmt.Errorf("begin create issue tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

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
			labels, github_issue_url, github_issue_number, due_at, created_at, updated_at
		)
		VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11, $12,
			$13, $14, $15, $17, $16, $16
		)
		RETURNING `+issueSelectCols+`
	`, issue.ID, issue.WorkspaceID, nullableString(issue.ProjectID), nullableString(issue.CaptainID),
		issue.Code, issue.Number, issue.Title, issue.Description, string(issue.Status), string(issue.Priority),
		nullableString(issue.ParentIssueID), nullableString(issue.AssignedThreadID),
		labelsJSON, strings.TrimSpace(issue.GitHubIssueURL), issue.GitHubIssueNumber, now, dueAt))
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

	if err := tx.Commit(ctx); err != nil {
		return protocol.Issue{}, fmt.Errorf("commit create issue tx: %w", err)
	}

	batch := []protocol.Issue{created}
	if err := d.hydrateIssues(ctx, batch); err != nil {
		return protocol.Issue{}, err
	}
	return batch[0], nil
}

// GetIssue fetches a single issue by UUID or case-insensitive short code within workspaceID,
// hydrating its links and direct sub-issue counts.
func (d *DB) GetIssue(ctx context.Context, workspaceID, idOrCode string) (protocol.Issue, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	idOrCode = strings.TrimSpace(idOrCode)
	if idOrCode == "" {
		return protocol.Issue{}, ErrNotFound
	}

	iss, err := scanIssue(d.pool.QueryRow(ctx, `
		SELECT `+issueSelectCols+`
		FROM issues
		WHERE workspace_id = $1 AND (id = $2 OR UPPER(code) = UPPER($2))
		ORDER BY (id = $2) DESC
		LIMIT 1
	`, workspaceID, idOrCode))
	if err != nil {
		return protocol.Issue{}, mapNotFound(err)
	}

	batch := []protocol.Issue{iss}
	if err := d.hydrateIssues(ctx, batch); err != nil {
		return protocol.Issue{}, err
	}
	return batch[0], nil
}

// GetIssueDetail fetches an issue together with its links, comments, direct sub-issues and
// activity timeline (newest 200 events, oldest first).
func (d *DB) GetIssueDetail(ctx context.Context, workspaceID, idOrCode string) (protocol.IssueDetail, error) {
	iss, err := d.GetIssue(ctx, workspaceID, idOrCode)
	if err != nil {
		return protocol.IssueDetail{}, err
	}

	links := iss.Links
	if links == nil {
		links = make([]protocol.IssueLink, 0)
	}

	comments, err := d.listIssueComments(ctx, iss.ID)
	if err != nil {
		return protocol.IssueDetail{}, err
	}

	subIssues, err := d.listDirectSubIssues(ctx, iss.WorkspaceID, iss.ID)
	if err != nil {
		return protocol.IssueDetail{}, err
	}

	events, err := d.ListIssueEvents(ctx, iss.ID, IssueEventFilterAll, 200)
	if err != nil {
		return protocol.IssueDetail{}, err
	}

	return protocol.IssueDetail{
		Issue:     iss,
		Links:     links,
		Comments:  comments,
		SubIssues: subIssues,
		Events:    events,
	}, nil
}

func (d *DB) listIssueComments(ctx context.Context, issueID string) ([]protocol.IssueComment, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, issue_id, author_kind, author_id, author_name, body, created_at, updated_at
		FROM issue_comments
		WHERE issue_id = $1
		ORDER BY created_at ASC, id ASC
	`, issueID)
	if err != nil {
		return nil, fmt.Errorf("list issue comments: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.IssueComment, 0)
	for rows.Next() {
		c, err := scanIssueComment(rows)
		if err != nil {
			return nil, fmt.Errorf("scan issue comment: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d *DB) listDirectSubIssues(ctx context.Context, workspaceID, parentIssueID string) ([]protocol.Issue, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT `+issueSelectColsAliased+`
		FROM issues i
		WHERE i.workspace_id = $1 AND i.parent_issue_id = $2
		ORDER BY i.created_at ASC, i.number ASC, i.id ASC
		LIMIT 500
	`, workspaceID, parentIssueID)
	if err != nil {
		return nil, fmt.Errorf("list sub-issues: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.Issue, 0)
	for rows.Next() {
		iss, err := scanIssue(rows)
		if err != nil {
			return nil, fmt.Errorf("scan sub-issue: %w", err)
		}
		out = append(out, iss)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := d.hydrateIssues(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// ListIssues queries issues matching f and batch-hydrates Links and SubIssueCount/SubIssueDoneCount
// without N+1 queries.
func (d *DB) ListIssues(ctx context.Context, f IssueFilter) ([]protocol.Issue, error) {
	if f.WorkspaceID == "" {
		f.WorkspaceID = DefaultWorkspaceID
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	conds := []string{"i.workspace_id = $1"}
	args := []any{f.WorkspaceID}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if pid := strings.TrimSpace(f.ProjectID); pid != "" {
		conds = append(conds, "i.project_id = "+addArg(pid))
	}
	if cid := strings.TrimSpace(f.CaptainID); cid != "" {
		conds = append(conds, "i.captain_id = "+addArg(cid))
	}
	if st := strings.ToLower(strings.TrimSpace(f.Status)); st != "" {
		switch norm := protocol.NormalizeIssueStatus(st); {
		case st == "open":
			conds = append(conds, "i.status IN ('needs_you', 'todo', 'in_progress', 'in_review')")
		case norm == protocol.IssueStatusNeedsYou:
			conds = append(conds, "(i.status = 'needs_you' OR (i.status NOT IN ('done', 'cancelled') AND EXISTS ("+
				"SELECT 1 FROM threads ath WHERE ath.id = i.assigned_thread_id AND ath.status IN "+awaitingOwnerThreadStatusesSQL+")))")
		default:
			conds = append(conds, "i.status = "+addArg(string(norm)))
		}
	}
	if parentID := strings.TrimSpace(f.ParentIssueID); parentID != "" {
		conds = append(conds, "i.parent_issue_id = "+addArg(parentID))
	}
	if f.RootOnly {
		conds = append(conds, "i.parent_issue_id IS NULL")
	}
	if atid := strings.TrimSpace(f.AssignedThreadID); atid != "" {
		conds = append(conds, "i.assigned_thread_id = "+addArg(atid))
	}
	if botID := strings.TrimSpace(f.AssigneeBotID); botID != "" {
		p := addArg(botID)
		conds = append(conds, fmt.Sprintf("(i.assigned_thread_id = %s OR (i.captain_id = %s AND i.assigned_thread_id IS NULL))", p, p))
	}
	if re := issueMentionRegex(f.MentionTokens); re != "" {
		p := addArg(re)
		conds = append(conds, fmt.Sprintf(
			"(i.description ~* %s OR EXISTS (SELECT 1 FROM issue_comments ic WHERE ic.issue_id = i.id AND ic.body ~* %s))",
			p, p,
		))
	}
	if ltid := strings.TrimSpace(f.LinkedThreadID); ltid != "" {
		p := addArg(ltid)
		conds = append(conds, fmt.Sprintf(
			"(i.assigned_thread_id = %s OR EXISTS (SELECT 1 FROM issue_links il WHERE il.issue_id = i.id AND il.thread_id = %s))",
			p, p,
		))
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		p := addArg(q)
		conds = append(conds, fmt.Sprintf(
			"(i.code ILIKE '%%' || %s || '%%' OR i.title ILIKE '%%' || %s || '%%' OR i.description ILIKE '%%' || %s || '%%')",
			p, p, p,
		))
	}

	limitP := addArg(limit)
	offsetP := addArg(offset)
	query := "SELECT " + issueSelectColsAliased +
		" FROM issues i WHERE " + strings.Join(conds, " AND ") +
		" ORDER BY i.created_at DESC, i.number DESC, i.id ASC" +
		" LIMIT " + limitP + " OFFSET " + offsetP

	rows, err := d.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list issues: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.Issue, 0)
	for rows.Next() {
		iss, err := scanIssue(rows)
		if err != nil {
			return nil, fmt.Errorf("scan issue: %w", err)
		}
		out = append(out, iss)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := d.hydrateIssues(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// issueMentionRegex builds a case-insensitive Postgres regex matching "@<token>" for any of
// tokens, where the token is not followed by a letter, digit, '_' or '-' (so @TH-1 does not
// match @TH-12). Returns "" when no token is usable.
func issueMentionRegex(tokens []string) string {
	alts := make([]string, 0, len(tokens))
	seen := make(map[string]bool, len(tokens))
	for _, tok := range tokens {
		tok = strings.TrimSpace(tok)
		key := strings.ToLower(tok)
		if tok == "" || seen[key] {
			continue
		}
		seen[key] = true
		alts = append(alts, regexp.QuoteMeta(tok))
	}
	if len(alts) == 0 {
		return ""
	}
	return "@(" + strings.Join(alts, "|") + ")($|[^[:alnum:]_-])"
}

// hydrateIssues batch-loads links (joined with threads), direct sub-issue totals/done counts,
// PRCount and the derived NeedsYou flag.
func (d *DB) hydrateIssues(ctx context.Context, issues []protocol.Issue) error {
	if len(issues) == 0 {
		return nil
	}
	ids := make([]string, len(issues))
	idxByID := make(map[string]int, len(issues))
	for i := range issues {
		ids[i] = issues[i].ID
		idxByID[issues[i].ID] = i
	}

	linkRows, err := d.pool.Query(ctx, `
		SELECT il.id, il.issue_id, il.kind, il.thread_id,
			COALESCE(t.code, ''), COALESCE(t.title, ''), COALESCE(t.status, ''),
			il.repo, il.pr_number, il.pr_url, il.created_at
		FROM issue_links il
		LEFT JOIN threads t ON t.id = il.thread_id
		WHERE il.issue_id = ANY($1)
		ORDER BY il.created_at ASC, il.id ASC
	`, ids)
	if err != nil {
		return fmt.Errorf("batch load issue links: %w", err)
	}
	for linkRows.Next() {
		link, err := scanIssueLink(linkRows)
		if err != nil {
			linkRows.Close()
			return fmt.Errorf("scan issue link: %w", err)
		}
		if idx, ok := idxByID[link.IssueID]; ok {
			issues[idx].Links = append(issues[idx].Links, link)
		}
	}
	linkRows.Close()
	if err := linkRows.Err(); err != nil {
		return fmt.Errorf("iterate issue links: %w", err)
	}

	subRows, err := d.pool.Query(ctx, `
		SELECT parent_issue_id,
			COUNT(*)::int,
			COUNT(*) FILTER (WHERE status = 'done')::int
		FROM issues
		WHERE parent_issue_id = ANY($1)
		GROUP BY parent_issue_id
	`, ids)
	if err != nil {
		return fmt.Errorf("batch load sub-issue counts: %w", err)
	}
	for subRows.Next() {
		var parentID string
		var totalCount, doneCount int
		if err := subRows.Scan(&parentID, &totalCount, &doneCount); err != nil {
			subRows.Close()
			return fmt.Errorf("scan sub-issue counts: %w", err)
		}
		if idx, ok := idxByID[parentID]; ok {
			issues[idx].SubIssueCount = totalCount
			issues[idx].SubIssueDoneCount = doneCount
		}
	}
	subRows.Close()
	if err := subRows.Err(); err != nil {
		return fmt.Errorf("iterate sub-issue counts: %w", err)
	}

	assigned := make([]string, 0, len(issues))
	for i := range issues {
		iss := &issues[i]
		iss.PRCount = 0
		for _, l := range iss.Links {
			if l.Kind == protocol.IssueLinkPR {
				iss.PRCount++
			}
		}
		iss.NeedsYou = iss.Status == protocol.IssueStatusNeedsYou
		if !iss.NeedsYou && iss.AssignedThreadID != "" && !isClosedIssueStatus(iss.Status) {
			assigned = append(assigned, iss.AssignedThreadID)
		}
	}
	if len(assigned) == 0 {
		return nil
	}
	statusRows, err := d.pool.Query(ctx, `SELECT id, status FROM threads WHERE id = ANY($1)`, assigned)
	if err != nil {
		return fmt.Errorf("batch load assigned thread status: %w", err)
	}
	awaiting := make(map[string]bool)
	for statusRows.Next() {
		var id, status string
		if err := statusRows.Scan(&id, &status); err != nil {
			statusRows.Close()
			return fmt.Errorf("scan assigned thread status: %w", err)
		}
		if isAwaitingOwnerThreadStatus(status) {
			awaiting[id] = true
		}
	}
	statusRows.Close()
	if err := statusRows.Err(); err != nil {
		return fmt.Errorf("iterate assigned thread status: %w", err)
	}
	for i := range issues {
		iss := &issues[i]
		if !iss.NeedsYou && !isClosedIssueStatus(iss.Status) && awaiting[iss.AssignedThreadID] {
			iss.NeedsYou = true
		}
	}
	return nil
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
			WHERE workspace_id = $1 AND (id = $2 OR UPPER(code) = UPPER($2))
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
			WHERE id = $1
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

	if err := upsertAssignedThreadLinkTx(ctx, tx, updated.ID, updated.AssignedThreadID, now); err != nil {
		return protocol.Issue{}, err
	}
	if err := emitIssueUpdateEventsTx(ctx, newIssueEventWriter(tx, issueActorFromContext(ctx), now), before, updated); err != nil {
		return protocol.Issue{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.Issue{}, fmt.Errorf("commit update issue tx: %w", err)
	}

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
	ct, err := d.pool.Exec(ctx, `
		DELETE FROM issues
		WHERE workspace_id = $1 AND (id = $2 OR UPPER(code) = UPPER($2))
	`, workspaceID, idOrCode)
	if err != nil {
		return fmt.Errorf("delete issue: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// AddIssueLink attaches a thread or pull request link to an issue (idempotent on duplicate target).
// A new link writes a linked event (actor from WithIssueActor); re-adding an existing one does not.
func (d *DB) AddIssueLink(ctx context.Context, link protocol.IssueLink) (protocol.IssueLink, error) {
	if link.ID == "" {
		link.ID = uuid.NewString()
	}
	link.IssueID = strings.TrimSpace(link.IssueID)
	if link.IssueID == "" {
		return protocol.IssueLink{}, errors.New("issue id is required")
	}
	link.ThreadID = strings.TrimSpace(link.ThreadID)
	link.Repo = strings.TrimSpace(link.Repo)
	link.PRURL = strings.TrimSpace(link.PRURL)

	now := time.Now().UTC()
	var savedID string
	var inserted bool

	switch link.Kind {
	case protocol.IssueLinkThread:
		if link.ThreadID == "" {
			return protocol.IssueLink{}, errors.New("threadId is required for thread link")
		}
	case protocol.IssueLinkPR:
		if link.PRURL == "" {
			return protocol.IssueLink{}, errors.New("prUrl is required for pr link")
		}
	default:
		return protocol.IssueLink{}, fmt.Errorf("invalid issue link kind %q", link.Kind)
	}

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.IssueLink{}, fmt.Errorf("begin add issue link tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// (xmax = 0) is true for a freshly inserted row and false when ON CONFLICT updated one.
	if link.Kind == protocol.IssueLinkThread {
		if err := tx.QueryRow(ctx, `
			INSERT INTO issue_links (id, issue_id, kind, thread_id, repo, pr_number, pr_url, created_at)
			VALUES ($1, $2, 'thread', $3, '', 0, '', $4)
			ON CONFLICT (issue_id, thread_id) WHERE thread_id IS NOT NULL
			DO UPDATE SET kind = EXCLUDED.kind
			RETURNING id, (xmax = 0)
		`, link.ID, link.IssueID, link.ThreadID, now).Scan(&savedID, &inserted); err != nil {
			return protocol.IssueLink{}, fmt.Errorf("add thread issue link: %w", err)
		}
	} else {
		if err := tx.QueryRow(ctx, `
			INSERT INTO issue_links (id, issue_id, kind, thread_id, repo, pr_number, pr_url, created_at)
			VALUES ($1, $2, 'pr', NULL, $3, $4, $5, $6)
			ON CONFLICT (issue_id, pr_url) WHERE pr_url <> ''
			DO UPDATE SET
				repo = CASE WHEN EXCLUDED.repo <> '' THEN EXCLUDED.repo ELSE issue_links.repo END,
				pr_number = CASE WHEN EXCLUDED.pr_number > 0 THEN EXCLUDED.pr_number ELSE issue_links.pr_number END
			RETURNING id, (xmax = 0)
		`, link.ID, link.IssueID, link.Repo, link.PRNumber, link.PRURL, now).Scan(&savedID, &inserted); err != nil {
			return protocol.IssueLink{}, fmt.Errorf("add pr issue link: %w", err)
		}
	}

	if inserted {
		w := newIssueEventWriter(tx, issueActorFromContext(ctx), now)
		if err := w.emit(ctx, link.IssueID, issueEventRec{
			Kind: protocol.IssueEventLinked,
			Data: issueLinkEventData(ctx, tx, link.Kind, link.ThreadID, link.Repo, link.PRNumber, link.PRURL),
		}); err != nil {
			return protocol.IssueLink{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.IssueLink{}, fmt.Errorf("commit add issue link tx: %w", err)
	}

	hydrated, err := scanIssueLink(d.pool.QueryRow(ctx, `
		SELECT il.id, il.issue_id, il.kind, il.thread_id,
			COALESCE(t.code, ''), COALESCE(t.title, ''), COALESCE(t.status, ''),
			il.repo, il.pr_number, il.pr_url, il.created_at
		FROM issue_links il
		LEFT JOIN threads t ON t.id = il.thread_id
		WHERE il.id = $1
	`, savedID))
	if err != nil {
		return protocol.IssueLink{}, mapNotFound(err)
	}
	return hydrated, nil
}

// RemoveIssueLink removes a link row from an issue and writes an unlinked event (actor from
// WithIssueActor) in the same transaction.
func (d *DB) RemoveIssueLink(ctx context.Context, issueID, linkID string) error {
	issueID = strings.TrimSpace(issueID)
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin remove issue link tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var kind, repo, prURL string
	var threadID *string
	var prNumber int
	if err := tx.QueryRow(ctx, `
		DELETE FROM issue_links
		WHERE issue_id = $1 AND id = $2
		RETURNING kind, thread_id, repo, pr_number, pr_url
	`, issueID, strings.TrimSpace(linkID)).Scan(&kind, &threadID, &repo, &prNumber, &prURL); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("remove issue link: %w", err)
	}

	w := newIssueEventWriter(tx, issueActorFromContext(ctx), time.Now().UTC())
	if err := w.emit(ctx, issueID, issueEventRec{
		Kind: protocol.IssueEventUnlinked,
		Data: issueLinkEventData(ctx, tx, protocol.IssueLinkKind(kind), derefString(threadID), repo, prNumber, prURL),
	}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit remove issue link tx: %w", err)
	}
	return nil
}

// AddIssueComment appends a comment to an issue and writes a commented event attributed to the
// comment's author in the same transaction. A comment by the owner (author kind user) on an
// issue in needs_you answers it: the status goes back to in_progress when the issue has an
// assignee, else todo, with a status_changed event attributed to the commenter.
func (d *DB) AddIssueComment(ctx context.Context, comment protocol.IssueComment) (protocol.IssueComment, error) {
	if comment.ID == "" {
		comment.ID = uuid.NewString()
	}
	comment.IssueID = strings.TrimSpace(comment.IssueID)
	if comment.IssueID == "" {
		return protocol.IssueComment{}, errors.New("issue id is required")
	}
	if strings.TrimSpace(comment.Body) == "" {
		return protocol.IssueComment{}, errors.New("comment body is required")
	}
	comment.AuthorKind = strings.ToLower(strings.TrimSpace(comment.AuthorKind))
	if comment.AuthorKind == "" {
		comment.AuthorKind = "user"
	}
	switch comment.AuthorKind {
	case "user", "thread", "bot":
	default:
		return protocol.IssueComment{}, fmt.Errorf("invalid comment author kind %q", comment.AuthorKind)
	}

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.IssueComment{}, fmt.Errorf("begin add issue comment tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// An owner comment locks the issue row first, so two concurrent owner comments on a
	// needs_you issue reopen it once (the second re-reads the already reopened status).
	var reopenFrom, reopenTo protocol.IssueStatus
	if comment.AuthorKind == string(protocol.IssueActorUser) {
		var status string
		var assigned *string
		if err := tx.QueryRow(ctx, `SELECT status, assigned_thread_id FROM issues WHERE id = $1 FOR NO KEY UPDATE`,
			comment.IssueID).Scan(&status, &assigned); err != nil {
			return protocol.IssueComment{}, mapNotFound(err)
		}
		if protocol.IssueStatus(status) == protocol.IssueStatusNeedsYou {
			reopenFrom, reopenTo = protocol.IssueStatusNeedsYou, protocol.IssueStatusTodo
			if strings.TrimSpace(derefString(assigned)) != "" {
				reopenTo = protocol.IssueStatusInProgress
			}
		}
	}

	now := time.Now().UTC()
	created, err := scanIssueComment(tx.QueryRow(ctx, `
		INSERT INTO issue_comments (id, issue_id, author_kind, author_id, author_name, body, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
		RETURNING id, issue_id, author_kind, author_id, author_name, body, created_at, updated_at
	`, comment.ID, comment.IssueID, comment.AuthorKind, strings.TrimSpace(comment.AuthorID),
		strings.TrimSpace(comment.AuthorName), comment.Body, now))
	if err != nil {
		return protocol.IssueComment{}, fmt.Errorf("add issue comment: %w", err)
	}

	author := IssueActor{Kind: protocol.IssueActorKind(created.AuthorKind), ID: created.AuthorID, Name: created.AuthorName}
	w := newIssueEventWriter(tx, author, now)
	if err := w.emit(ctx, created.IssueID, issueEventRec{
		Kind:      protocol.IssueEventCommented,
		CommentID: created.ID,
	}); err != nil {
		return protocol.IssueComment{}, err
	}
	if reopenTo != "" {
		if _, err := tx.Exec(ctx, `UPDATE issues SET status = $2, updated_at = $3 WHERE id = $1`,
			created.IssueID, string(reopenTo), now); err != nil {
			return protocol.IssueComment{}, fmt.Errorf("reopen needs_you issue: %w", err)
		}
		if err := w.emit(ctx, created.IssueID, issueEventRec{
			Kind: protocol.IssueEventStatusChanged,
			From: string(reopenFrom),
			To:   string(reopenTo),
		}); err != nil {
			return protocol.IssueComment{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.IssueComment{}, fmt.Errorf("commit add issue comment tx: %w", err)
	}
	return created, nil
}

// ListIssuesForThread returns all issues assigned to or linked to threadID inside workspaceID.
func (d *DB) ListIssuesForThread(ctx context.Context, workspaceID, threadID string) ([]protocol.Issue, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	threadID = strings.TrimSpace(threadID)
	if threadID == "" {
		return []protocol.Issue{}, nil
	}
	return d.ListIssues(ctx, IssueFilter{
		WorkspaceID:    workspaceID,
		LinkedThreadID: threadID,
		Limit:          200,
	})
}

// UpsertGitHubIssue creates or updates a native issue keyed by (workspace_id, github_issue_url).
// Events are attributed to the system actor (name "GitHub"): created for a new issue, one event
// per changed field on re-import.
func (d *DB) UpsertGitHubIssue(ctx context.Context, issue protocol.Issue) (protocol.Issue, error) {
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
	existing, lookupErr := scanIssue(tx.QueryRow(ctx, `
		SELECT `+issueSelectCols+`
		FROM issues
		WHERE workspace_id = $1 AND github_issue_url = $2
		FOR UPDATE
	`, issue.WorkspaceID, issue.GitHubIssueURL))

	var saved protocol.Issue
	if lookupErr == nil {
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
			DO UPDATE SET
				title = EXCLUDED.title,
				description = EXCLUDED.description,
				status = EXCLUDED.status,
				labels = EXCLUDED.labels,
				github_issue_number = CASE
					WHEN EXCLUDED.github_issue_number > 0 THEN EXCLUDED.github_issue_number
					ELSE issues.github_issue_number
				END,
				updated_at = EXCLUDED.updated_at
			RETURNING `+issueSelectCols+`
		`, issue.ID, wsID, nullableString(issue.ProjectID), nullableString(issue.CaptainID),
			code, num, issue.Title, issue.Description, explicitStatus, explicitPriority,
			nullableString(issue.ParentIssueID), nullableString(issue.AssignedThreadID),
			labelsJSON, issue.GitHubIssueURL, issue.GitHubIssueNumber, now))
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
	switch {
	case lookupErr == nil:
		err = emitIssueUpdateEventsTx(ctx, w, existing, saved)
	case saved.ID == issue.ID:
		// Inserted (not the ON CONFLICT path of a concurrent import).
		err = emitIssueCreatedEventsTx(ctx, w, saved)
	}
	if err != nil {
		return protocol.Issue{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.Issue{}, fmt.Errorf("commit upsert github issue tx: %w", err)
	}

	batch := []protocol.Issue{saved}
	if err := d.hydrateIssues(ctx, batch); err != nil {
		return protocol.Issue{}, err
	}
	return batch[0], nil
}

// BotLinkedPR is a pull request linked (issue_links kind=pr) to an issue of a bot.
type BotLinkedPR struct {
	IssueCode string
	PRURL     string
	Repo      string // owner/repo
	PRNumber  int
}

// ListBotLinkedPRs returns the PR links of issues the bot owns (captain_id) or that are
// assigned to the bot or one of its crew threads (archived crew included), ordered by issue
// code then PR URL.
func (d *DB) ListBotLinkedPRs(ctx context.Context, workspaceID, botID string) ([]BotLinkedPR, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	botID = strings.TrimSpace(botID)
	out := make([]BotLinkedPR, 0)
	if botID == "" {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT DISTINCT i.code, il.pr_url, il.repo, il.pr_number
		FROM issue_links il
		JOIN issues i ON i.id = il.issue_id
		WHERE i.workspace_id = $1
			AND il.kind = 'pr'
			AND il.pr_url <> ''
			AND (
				i.captain_id = $2
				OR i.assigned_thread_id = $2
				OR i.assigned_thread_id IN (SELECT id FROM threads WHERE captain_id = $2)
			)
		ORDER BY i.code, il.pr_url
	`, workspaceID, botID)
	if err != nil {
		return nil, fmt.Errorf("list bot linked prs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var pr BotLinkedPR
		if err := rows.Scan(&pr.IssueCode, &pr.PRURL, &pr.Repo, &pr.PRNumber); err != nil {
			return nil, fmt.Errorf("scan bot linked pr: %w", err)
		}
		out = append(out, pr)
	}
	return out, rows.Err()
}
