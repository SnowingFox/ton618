package db

import (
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

// appendIssueVisibilityCond restricts ListIssues rows to issues whose owning captain (or, when
// captain-less, whose assigned thread) is visible to ViewerUserID / ViewerThreadID.
func appendIssueVisibilityCond(conds []string, addArg func(any) string, f IssueFilter) []string {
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
