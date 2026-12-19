package db

import (
	"context"
	"fmt"
	"strings"
	"time"
)

type TurnReaction struct {
	TurnID    string `json:"turnId"`
	ThreadID  string `json:"threadId"`
	UserID    string `json:"userId"`
	Emoji     string `json:"emoji"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

const turnReactionColumns = `turn_id, thread_id, user_id, emoji, created_at, updated_at`

func scanTurnReaction(row interface{ Scan(dest ...any) error }) (TurnReaction, error) {
	var out TurnReaction
	var created, updated time.Time
	if err := row.Scan(&out.TurnID, &out.ThreadID, &out.UserID, &out.Emoji, &created, &updated); err != nil {
		return TurnReaction{}, err
	}
	out.CreatedAt = formatTS(created)
	out.UpdatedAt = formatTS(updated)
	return out, nil
}

func (d *DB) ListTurnReactions(ctx context.Context, threadID, turnID string) ([]TurnReaction, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+turnReactionColumns+` FROM turn_reactions WHERE thread_id = $1 AND turn_id = $2 ORDER BY created_at ASC, user_id ASC`, strings.TrimSpace(threadID), strings.TrimSpace(turnID))
	if err != nil {
		return nil, fmt.Errorf("list turn reactions: %w", err)
	}
	defer rows.Close()
	out := make([]TurnReaction, 0)
	for rows.Next() {
		r, scanErr := scanTurnReaction(rows)
		if scanErr != nil {
			return nil, fmt.Errorf("scan turn reaction: %w", scanErr)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) UpsertTurnReaction(ctx context.Context, threadID, turnID, userID, emoji string) (TurnReaction, error) {
	now := time.Now().UTC()
	row := d.pool.QueryRow(ctx, `
		INSERT INTO turn_reactions (turn_id, thread_id, user_id, emoji, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $5)
		ON CONFLICT (turn_id, user_id) DO UPDATE SET emoji = EXCLUDED.emoji, updated_at = EXCLUDED.updated_at
		RETURNING `+turnReactionColumns,
		strings.TrimSpace(turnID), strings.TrimSpace(threadID), strings.TrimSpace(userID), strings.TrimSpace(emoji), now)
	out, err := scanTurnReaction(row)
	if err != nil {
		return TurnReaction{}, fmt.Errorf("upsert turn reaction: %w", err)
	}
	return out, nil
}

func (d *DB) DeleteTurnReaction(ctx context.Context, threadID, turnID, userID string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM turn_reactions WHERE thread_id = $1 AND turn_id = $2 AND user_id = $3`, strings.TrimSpace(threadID), strings.TrimSpace(turnID), strings.TrimSpace(userID))
	if err != nil {
		return fmt.Errorf("delete turn reaction: %w", err)
	}
	return nil
}
