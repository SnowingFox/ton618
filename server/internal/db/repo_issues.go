package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// IssueFilter configures ListIssues filtering.
type IssueFilter struct {
	OwnedWorkstreams bool
	WorkspaceID      string
	ProjectID        string
	CaptainID        string
	// Status is a canonical status or "open" (needs_you | todo | in_progress | in_review).
	// needs_you also matches open issues whose assigned thread waits on the owner
	// (awaiting approval, a question or a plan decision), mirroring Issue.NeedsYou.
	Status string
	// OpenRequests keeps issues that ask a person themselves (status needs_you, never derived). With
	// CaptainID it adds the requests on its crew's issues that have no captain (TON-387).
	OpenRequests bool
	// EditableByViewer keeps issues ViewerUserID may edit, so a limit counts only those. The API
	// checks every row again with its own rule (canHumanEditIssue).
	EditableByViewer bool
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
	// Panel filters (TON-338, repo_issues_panel.go): Group is one status group (needs_you includes
	// a derived needs-you), Groups any of several, Priorities and Labels match any listed value,
	// PanelQuery searches code, title, labels and the pending ask's question.
	Group  string
	Groups []string
	// After continues the list after this row (keyset paging, repo_issues_cursor.go).
	After *IssueCursor
	// PanelRoots keeps issues whose parent is outside the same captain/project (or absent), the
	// way the panel lists roots: a sub-issue of another captain's issue still shows.
	PanelRoots bool
	Priorities []string
	Labels     []string
	PanelQuery string
	// EnforceVisibility filters out issues owned by a private captain or assigned to a private
	// thread the viewer cannot access (TON-261).
	EnforceVisibility bool
	ViewerUserID      string
	ViewerThreadID    string
	Limit             int
	Offset            int
	// LimitExact reads exactly Limit rows (a paged read's lookahead row may exceed the 500 cap by one).
	LimitExact bool
}

const issueSelectCols = `id, workspace_id, project_id, captain_id, code, number,
	title, description, status, priority, parent_issue_id, assigned_thread_id,
	labels, github_issue_url, github_issue_number, due_at, created_at, updated_at, COALESCE(workstream_id, ''),
	COALESCE((SELECT p.only_user_id FROM projects p WHERE p.id = issues.project_id), '')`

const issueSelectColsAliased = `i.id, i.workspace_id, i.project_id, i.captain_id, i.code, i.number,
	i.title, i.description, i.status, i.priority, i.parent_issue_id, i.assigned_thread_id,
	i.labels, i.github_issue_url, i.github_issue_number, i.due_at, i.created_at, i.updated_at, COALESCE(i.workstream_id, ''),
	COALESCE((SELECT p.only_user_id FROM projects p WHERE p.id = i.project_id), '')`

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
		&rawLabels, &iss.GitHubIssueURL, &iss.GitHubIssueNumber, &dueAt, &createdAt, &updatedAt, &iss.WorkstreamID, &iss.ProjectOnlyUserID,
	)
	if err != nil {
		var state interface{ SQLState() string }
		if errors.As(err, &state) {
			switch state.SQLState() {
			case "PT409":
				return protocol.Issue{}, ErrConflict
			case "PT404":
				return protocol.Issue{}, ErrNotFound
			}
		}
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
		WHERE workspace_id = $1 AND deleted_private_thread_id IS NULL AND (id = $2 OR UPPER(code) = UPPER($2))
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

func (d *DB) listDirectSubIssues(ctx context.Context, workspaceID, parentIssueID string) ([]protocol.Issue, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT `+issueSelectColsAliased+`
		FROM issues i
		WHERE i.workspace_id = $1 AND i.parent_issue_id = $2 AND i.deleted_private_thread_id IS NULL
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

// IssueListLimit is the page size ListIssues reads for a requested limit: 200 when unset or
// out of range, at most 500.
func IssueListLimit(requested int) int {
	if requested <= 0 || requested > 500 {
		return 200
	}
	return requested
}

// ListIssues queries issues matching f and batch-hydrates Links and SubIssueCount/SubIssueDoneCount
// without N+1 queries.
func (d *DB) ListIssues(ctx context.Context, f IssueFilter) ([]protocol.Issue, error) {
	if f.WorkspaceID == "" {
		f.WorkspaceID = DefaultWorkspaceID
	}
	limit := IssueListLimit(f.Limit)
	if f.LimitExact && f.Limit > 0 {
		limit = f.Limit // a paged read's lookahead row (limit+1) past the 500-row page cap
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}
	conds, args, err := d.issueFilterConds(ctx, f)
	if err != nil {
		return nil, err
	}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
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

// issueFilterConds builds the WHERE conditions (and their args) for f, shared by ListIssues and
// CountIssuesByGroup so a count always matches the rows a list would return.
func (d *DB) issueFilterConds(ctx context.Context, f IssueFilter) ([]string, []any, error) {
	if f.WorkspaceID == "" {
		f.WorkspaceID = DefaultWorkspaceID
	}
	conds := []string{"i.workspace_id = $1"}
	args := []any{f.WorkspaceID}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}

	if f.OwnedWorkstreams {
		// Use the exact same active thread window as the fleet, before
		// applying issue pagination. Recent unrelated issues cannot evict a room.
		threads, err := d.ListThreads(ctx, ThreadFilter{WorkspaceID: f.WorkspaceID, ViewerUserID: f.ViewerUserID, Limit: 500})
		if err != nil {
			return nil, nil, err
		}
		ids := make([]string, 0)
		for _, th := range threads {
			if protocol.IsWorkstream(th) && f.ViewerUserID != "" && th.CreatedByUserID == f.ViewerUserID {
				ids = append(ids, th.ID)
			}
		}
		conds = append(conds, "i.workstream_id = ANY("+addArg(ids)+")")
	}
	if pid := strings.TrimSpace(f.ProjectID); pid != "" {
		conds = append(conds, "i.project_id = "+addArg(pid))
	}
	if cid := strings.TrimSpace(f.CaptainID); cid != "" {
		arg := addArg(cid)
		owned := "i.captain_id = " + arg
		if f.OpenRequests {
			owned = "(" + owned + " OR (i.captain_id IS NULL AND i.assigned_thread_id IN (SELECT id FROM threads WHERE captain_id = " + arg + ")))"
		}
		conds = append(conds, owned)
	}
	if f.OpenRequests {
		conds = append(conds, "i.status = 'needs_you'")
	}
	if f.EditableByViewer {
		conds = append(conds, issueEditableCond(addArg(strings.TrimSpace(f.ViewerUserID))))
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
	conds = appendIssuePanelConds(conds, addArg, f)
	conds = appendIssueVisibilityCond(conds, addArg, f)
	return conds, args, nil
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

	// A private child may have a public parent. Count it only for viewers
	// who can see that child, including when the child is a Workstream.
	args := []any{ids}
	clause := issueViewerSQL(ctx, &args)
	subRows, err := d.pool.Query(ctx, `
        SELECT i.parent_issue_id, COUNT(*)::int, COUNT(*) FILTER (WHERE i.status = 'done')::int
        FROM issues i WHERE i.parent_issue_id = ANY($1) AND `+clause+` GROUP BY i.parent_issue_id`, args...)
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

	if ctx.Value(issueViewerKey{}) != nil {
		var parents []string
		for _, iss := range issues {
			if iss.ParentIssueID != "" {
				parents = append(parents, iss.ParentIssueID)
			}
		}
		visible, err := d.VisibleIssueIDs(ctx, parents)
		if err != nil {
			return err
		}
		for i := range issues {
			if !visible[issues[i].ParentIssueID] {
				issues[i].ParentIssueID = ""
			}
		}
	}

	if err := d.hydrateIssueAsks(ctx, issues, ids, idxByID); err != nil {
		return err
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
