package db

import (
	"context"
	"fmt"
	"time"
)

// ConversationIssueIDs lists, per conversation, the issues opened from it (newest first) with
// their code, status, and creation time.
func (d *DB) ConversationIssueIDs(ctx context.Context, conversationIDs []string) (map[string][]IssueRef, error) {
	out := make(map[string][]IssueRef, len(conversationIDs))
	if len(conversationIDs) == 0 {
		return out, nil
	}
	args := []any{conversationIDs}
	clause := issueViewerSQL(ctx, &args)
	rows, err := d.pool.Query(ctx, `
        SELECT origin_conversation_id, id, code, status, created_at FROM issues i
        WHERE origin_conversation_id = ANY($1) AND `+clause+`
        ORDER BY created_at DESC`, args...)
	if err != nil {
		return nil, fmt.Errorf("conversation issues: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var conv, id, code, status string
		var at time.Time
		if err := rows.Scan(&conv, &id, &code, &status, &at); err != nil {
			return nil, err
		}
		out[conv] = append(out[conv], IssueRef{ID: id, Code: code, Status: status, CreatedAt: at})
	}
	return out, rows.Err()
}

// IssueRef is an issue summary for conversation counts and PR matching.
type IssueRef struct {
	ID        string
	Code      string
	Status    string
	CreatedAt time.Time
}
