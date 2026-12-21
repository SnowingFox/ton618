package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Panel list filters (TON-338): the thread right panel's Issues tab pages each status group
// from the server and runs search and filters here, so counts, paging and matches cover every
// issue the viewer may see instead of a client-side slice.

// IssueGroupOrder is the panel's status group order. A derived needs-you (open issue whose
// assigned thread waits on the owner) lists under needs_you, mirroring Issue.NeedsYou.
var IssueGroupOrder = []protocol.IssueStatus{
	protocol.IssueStatusNeedsYou,
	protocol.IssueStatusInProgress,
	protocol.IssueStatusTodo,
	protocol.IssueStatusInReview,
	protocol.IssueStatusDone,
	protocol.IssueStatusCancelled,
}

// issueGroupSQL is the status group of row i: the stored status, lifted to needs_you while an
// open issue's assigned thread is awaiting the owner.
const issueGroupSQL = `CASE
	WHEN i.status NOT IN ('done', 'cancelled', 'needs_you') AND EXISTS (
		SELECT 1 FROM threads ath WHERE ath.id = i.assigned_thread_id AND ath.status IN ` + awaitingOwnerThreadStatusesSQL + `
	) THEN 'needs_you'
	ELSE i.status
END`

// appendIssuePanelConds adds the panel filters of f: one status group, priorities, labels and a
// panel search that also matches labels and the pending ask's question (like the panel row).
func appendIssuePanelConds(conds []string, addArg func(any) string, f IssueFilter) []string {
	if g := strings.TrimSpace(f.Group); g != "" {
		conds = append(conds, "("+issueGroupSQL+") = "+addArg(g))
	}
	if len(f.Priorities) > 0 {
		// Legacy none/medium read as normal (normalizeIssuePriority on the client).
		conds = append(conds, "(CASE WHEN i.priority IN ('none', 'medium') THEN 'normal' ELSE i.priority END) = ANY("+addArg(f.Priorities)+")")
	}
	if len(f.Labels) > 0 {
		conds = append(conds, "EXISTS (SELECT 1 FROM jsonb_array_elements_text(i.labels) l WHERE l = ANY("+addArg(f.Labels)+"))")
	}
	if f.PanelRoots {
		conds = append(conds, `(i.parent_issue_id IS NULL OR NOT EXISTS (
			SELECT 1 FROM issues pi WHERE pi.id = i.parent_issue_id AND pi.workspace_id = i.workspace_id
			  AND pi.captain_id IS NOT DISTINCT FROM i.captain_id AND pi.project_id IS NOT DISTINCT FROM i.project_id))`)
	}
	if len(f.Groups) > 0 {
		conds = append(conds, "("+issueGroupSQL+") = ANY("+addArg(f.Groups)+")")
	}
	if q := strings.TrimSpace(f.PanelQuery); q != "" {
		// Literal substring search (like the panel's old client filter): LIKE metacharacters in
		// the term are escaped, so "90%" or "stage_2" never act as wildcards.
		p := addArg(likeContains(q))
		conds = append(conds, fmt.Sprintf(`(i.code ILIKE %[1]s ESCAPE '\' OR i.title ILIKE %[1]s ESCAPE '\'
			OR EXISTS (SELECT 1 FROM jsonb_array_elements_text(i.labels) l WHERE l ILIKE %[1]s ESCAPE '\')
			OR EXISTS (SELECT 1 FROM issue_asks ia WHERE ia.issue_id = i.id AND ia.status = 'pending'
				AND i.status NOT IN ('done', 'cancelled') AND ia.question ILIKE %[1]s ESCAPE '\'))`, p))
	}
	if f.After != nil {
		conds = append(conds, issueAfterCursorSQL(addArg, *f.After))
	}
	return conds
}

// IssueGroupCount is the number of issues in one panel status group.
type IssueGroupCount struct {
	Status protocol.IssueStatus `json:"status"`
	Count  int                  `json:"count"`
}

// CountIssuesByGroup counts the issues matching f per panel status group in one query, with the
// same filters and visibility rules as ListIssues (Group, Limit and Offset are ignored).
func (d *DB) CountIssuesByGroup(ctx context.Context, f IssueFilter) ([]IssueGroupCount, error) {
	f.Group = ""
	conds, args, err := d.issueFilterConds(ctx, f)
	if err != nil {
		return nil, err
	}
	rows, err := d.pool.Query(ctx, "SELECT ("+issueGroupSQL+") AS grp, COUNT(*)::int FROM issues i WHERE "+
		strings.Join(conds, " AND ")+" GROUP BY grp", args...)
	if err != nil {
		return nil, fmt.Errorf("count issues by group: %w", err)
	}
	defer rows.Close()
	byStatus := make(map[string]int)
	for rows.Next() {
		var grp string
		var n int
		if err := rows.Scan(&grp, &n); err != nil {
			return nil, fmt.Errorf("scan issue group count: %w", err)
		}
		byStatus[grp] = n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	out := make([]IssueGroupCount, 0, len(IssueGroupOrder))
	for _, st := range IssueGroupOrder {
		if n := byStatus[string(st)]; n > 0 {
			out = append(out, IssueGroupCount{Status: st, Count: n})
		}
	}
	return out, nil
}

// IssueWindowLimit clamps a per-group window to 0..500 rows.
func IssueWindowLimit(n int) int {
	return min(max(n, 0), 500)
}

// ListIssueGroupWindows returns the first limits[group] rows of each listed status group, in list
// order (created_at DESC, number DESC, id ASC), with the filters and visibility of ListIssues, in
// one query. Group offsets therefore line up with GET /api/issues?group=<status>&offset=N.
func (d *DB) ListIssueGroupWindows(ctx context.Context, f IssueFilter, limits map[protocol.IssueStatus]int) ([]protocol.Issue, error) {
	f.Group = ""
	groups := make([]string, 0, len(limits))
	lims := make([]int32, 0, len(limits))
	for _, st := range IssueGroupOrder {
		if n := IssueWindowLimit(limits[st]); n > 0 {
			groups = append(groups, string(st))
			lims = append(lims, int32(n))
		}
	}
	out := make([]protocol.Issue, 0)
	if len(groups) == 0 {
		return out, nil
	}
	conds, args, err := d.issueFilterConds(ctx, f)
	if err != nil {
		return nil, err
	}
	args = append(args, groups, lims)
	gp, lp := fmt.Sprintf("$%d", len(args)-1), fmt.Sprintf("$%d", len(args))
	query := "SELECT " + issueSelectColsAliased + ` FROM (
		SELECT g.*, ROW_NUMBER() OVER (PARTITION BY g.grp ORDER BY g.created_at DESC, g.number DESC, g.id ASC) AS rn
		FROM (SELECT i.*, (` + issueGroupSQL + `) AS grp FROM issues i WHERE ` + strings.Join(conds, " AND ") + `) g
	) i JOIN unnest(` + gp + `::text[], ` + lp + `::int[]) AS w(grp, lim) ON w.grp = i.grp
	WHERE i.rn <= w.lim
	ORDER BY i.created_at DESC, i.number DESC, i.id ASC`
	rows, err := d.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list issue group windows: %w", err)
	}
	defer rows.Close()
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

// ListIssueLabels returns the distinct labels of the issues matching f (filter options for the
// panel), sorted, at most 200.
func (d *DB) ListIssueLabels(ctx context.Context, f IssueFilter) ([]string, error) {
	conds, args, err := d.issueFilterConds(ctx, f)
	if err != nil {
		return nil, err
	}
	rows, err := d.pool.Query(ctx, "SELECT DISTINCT l FROM issues i CROSS JOIN LATERAL jsonb_array_elements_text(i.labels) AS l WHERE "+
		strings.Join(conds, " AND ")+" ORDER BY l LIMIT 200", args...)
	if err != nil {
		return nil, fmt.Errorf("list issue labels: %w", err)
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var l string
		if err := rows.Scan(&l); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// IssueGroupOf is the panel status group of a hydrated issue (NeedsYou covers the derived case).
func IssueGroupOf(iss protocol.Issue) protocol.IssueStatus {
	if iss.NeedsYou && iss.Status != protocol.IssueStatusDone && iss.Status != protocol.IssueStatusCancelled {
		return protocol.IssueStatusNeedsYou
	}
	return iss.Status
}
