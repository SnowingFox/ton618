package db

import (
	"context"
	"fmt"
	"strings"
)

// SetThreadUnread records userID's personal read state for threadID (TON-170): unread=true is
// "Mark as unread", unread=false clears it (opening the thread, "Mark as read").
func (d *DB) SetThreadUnread(ctx context.Context, threadID, userID string, unread bool) error {
	threadID = strings.TrimSpace(threadID)
	userID = strings.TrimSpace(userID)
	if threadID == "" || userID == "" {
		return nil
	}
	if !unread {
		// Nothing to clear is the common case (every thread open): skip the write.
		if _, err := d.pool.Exec(ctx, `
			UPDATE thread_reads SET marked_unread = FALSE, updated_at = NOW()
			WHERE thread_id = $1 AND user_id = $2 AND marked_unread
		`, threadID, userID); err != nil {
			return fmt.Errorf("mark thread read: %w", err)
		}
		return nil
	}
	if _, err := d.pool.Exec(ctx, `
		INSERT INTO thread_reads (thread_id, user_id, marked_unread, updated_at)
		VALUES ($1, $2, TRUE, NOW())
		ON CONFLICT (thread_id, user_id) DO UPDATE SET marked_unread = TRUE, updated_at = NOW()
	`, threadID, userID); err != nil {
		return fmt.Errorf("mark thread unread: %w", err)
	}
	return nil
}

// UnreadThreadIDs returns which of threadIDs userID has marked unread.
func (d *DB) UnreadThreadIDs(ctx context.Context, userID string, threadIDs []string) (map[string]bool, error) {
	out := map[string]bool{}
	userID = strings.TrimSpace(userID)
	if userID == "" || len(threadIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT thread_id FROM thread_reads
		WHERE user_id = $1 AND marked_unread AND thread_id = ANY($2)
	`, userID, threadIDs)
	if err != nil {
		return nil, fmt.Errorf("list unread threads: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan unread thread: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}
