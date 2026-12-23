package db

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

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

type issueViewerKey struct{}

// WithIssueViewer scopes aggregate metadata loaded by the shared issue
// hydrator, including details, mutation responses and Workstream cards.
func WithIssueViewer(ctx context.Context, userID, threadID string) context.Context {
	return context.WithValue(ctx, issueViewerKey{}, IssueFilter{EnforceVisibility: true, ViewerUserID: userID, ViewerThreadID: threadID})
}

// appendIssueVisibilityCond restricts ListIssues rows to issues whose owning captain (or, when
// captain-less, whose assigned thread) is visible to ViewerUserID / ViewerThreadID, and whose project
// isn't somebody else's only (TON-369).
func appendIssueVisibilityCond(conds []string, addArg func(any) string, f IssueFilter) []string {
	conds = append(conds, "i.deleted_private_thread_id IS NULL",
		"(i.workstream_id IS NULL OR (i.captain_id = i.workstream_id AND i.assigned_thread_id = i.workstream_id))")
	if !f.EnforceVisibility {
		return conds
	}
	viewer := addArg(strings.TrimSpace(f.ViewerUserID))
	turnTh := addArg(strings.TrimSpace(f.ViewerThreadID))
	conds = append(conds, fmt.Sprintf(`(
		COALESCE(i.captain_id, i.assigned_thread_id) IS NULL OR EXISTS (
			SELECT 1 FROM threads t
			WHERE t.id = COALESCE(i.captain_id, i.assigned_thread_id) AND t.workspace_id = i.workspace_id
			  AND (t.visibility <> 'private' OR
				(COALESCE(t.created_by_user_id,'') <> '' AND (
					(%[1]s <> '' AND (t.created_by_user_id = %[1]s OR %[1]s = ANY(t.editor_user_ids))) OR
					(%[2]s <> '' AND (t.id = %[2]s OR i.assigned_thread_id = %[2]s))
				)) OR
				(t.created_by_user_id IS NULL AND t.workspace_id = 'default'
				 AND t.captain_kind <> 'workstream' AND %[1]s = 'local-owner'))
		))`, viewer, turnTh),
		"NOT EXISTS (SELECT 1 FROM projects op WHERE op.id = i.project_id AND op.only_user_id NOT IN ('', "+viewer+"))")
	return conds
}

// issueEditableCond is the rule of the API's canHumanEditIssue: the viewer writes the owning captain or
// the assigned thread (a side thread through its parent), or nobody owns the issue.
func issueEditableCond(viewer string) string {
	return fmt.Sprintf(`(COALESCE(i.captain_id, i.assigned_thread_id) IS NULL OR EXISTS (
		SELECT 1 FROM threads t JOIN threads w ON w.id = COALESCE(t.parent_thread_id, t.id)
		WHERE t.id IN (i.captain_id, i.assigned_thread_id) AND (
			COALESCE(w.created_by_user_id, '') = '' OR
			(%[1]s <> '' AND (w.created_by_user_id = %[1]s OR %[1]s = ANY(w.editor_user_ids))))
	))`, viewer)
}

// issueViewerSQL is used for embedded issue references. Filter them before
// aggregating counts or copying titles and activity into another resource.
func issueViewerSQL(ctx context.Context, args *[]any) string {
	viewer, _ := ctx.Value(issueViewerKey{}).(IssueFilter)
	conds := appendIssueVisibilityCond(nil, func(value any) string {
		*args = append(*args, value)
		return fmt.Sprintf("$%d", len(*args))
	}, viewer)
	return strings.Join(conds, " AND ")
}

func (d *DB) VisibleIssueIDs(ctx context.Context, ids []string) (map[string]bool, error) {
	visible := make(map[string]bool, len(ids))
	if len(ids) == 0 {
		return visible, nil
	}
	args := []any{ids}
	clause := issueViewerSQL(ctx, &args)
	rows, err := d.pool.Query(ctx, "SELECT i.id FROM issues i WHERE i.id=ANY($1) AND "+clause, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		visible[id] = true
	}
	return visible, rows.Err()
}
