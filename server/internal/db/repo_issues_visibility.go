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
// captain-less, whose assigned thread) is visible to ViewerUserID / ViewerThreadID.
func appendIssueVisibilityCond(conds []string, addArg func(any) string, f IssueFilter) []string {
	conds = append(conds, "i.deleted_private_thread_id IS NULL",
		"(i.workstream_id IS NULL OR (i.captain_id = i.workstream_id AND i.assigned_thread_id = i.workstream_id))")
	if !f.EnforceVisibility {
		return conds
	}
	viewer := addArg(strings.TrimSpace(f.ViewerUserID))
	turnTh := addArg(strings.TrimSpace(f.ViewerThreadID))
	conds = append(conds, fmt.Sprintf(
		`(i.captain_id IS NULL OR EXISTS (`+
			`SELECT 1 FROM threads cap WHERE cap.id = i.captain_id AND (`+
			`cap.visibility <> 'private' `+
			`OR COALESCE(cap.created_by_user_id, '') = '' `+
			`OR (%s <> '' AND (cap.created_by_user_id = %s OR %s = ANY(cap.editor_user_ids))) `+
			`OR (%s <> '' AND (cap.id = %s OR i.assigned_thread_id = %s))`+
			`)))`,
		viewer, viewer, viewer, turnTh, turnTh, turnTh,
	))
	conds = append(conds, fmt.Sprintf(
		`(i.captain_id IS NOT NULL OR i.assigned_thread_id IS NULL OR EXISTS (`+
			`SELECT 1 FROM threads ath WHERE ath.id = i.assigned_thread_id AND (`+
			`ath.visibility <> 'private' `+
			`OR COALESCE(ath.created_by_user_id, '') = '' `+
			`OR (%s <> '' AND (ath.created_by_user_id = %s OR %s = ANY(ath.editor_user_ids))) `+
			`OR (%s <> '' AND ath.id = %s)`+
			`)))`,
		viewer, viewer, viewer, turnTh, turnTh,
	))
	return conds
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
