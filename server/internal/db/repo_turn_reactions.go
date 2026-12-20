package db

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// DefaultReactionMessageKey is the message key used when a caller omits messageKey (also the
// migration default for pre-069 turn reactions).
const DefaultReactionMessageKey = "assistant"

type TurnReaction struct {
	TurnID     string `json:"turnId"`
	ThreadID   string `json:"threadId"`
	MessageKey string `json:"messageKey"`
	UserID     string `json:"userId"`
	UserName   string `json:"userName,omitempty"`
	Emoji      string `json:"emoji"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
}

const turnReactionSelect = `
	SELECT r.turn_id, r.thread_id, r.message_key, r.user_id,
		COALESCE(NULLIF(BTRIM(u.name), ''), u.email, ''),
		r.emoji, r.created_at, r.updated_at
	FROM turn_reactions r
	LEFT JOIN users u ON u.id = r.user_id`

func scanTurnReaction(row interface{ Scan(dest ...any) error }) (TurnReaction, error) {
	var out TurnReaction
	var created, updated time.Time
	if err := row.Scan(&out.TurnID, &out.ThreadID, &out.MessageKey, &out.UserID, &out.UserName, &out.Emoji, &created, &updated); err != nil {
		return TurnReaction{}, err
	}
	out.CreatedAt = formatTS(created)
	out.UpdatedAt = formatTS(updated)
	return out, nil
}

func normalizeReactionMessageKey(key string) string {
	key = strings.TrimSpace(key)
	if key == "" {
		return DefaultReactionMessageKey
	}
	return key
}

// ListTurnReactions lists reactions on turnID; when messageKey is non-empty, only that bubble's
// reactions are returned.
func (d *DB) ListTurnReactions(ctx context.Context, threadID, turnID, messageKey string) ([]TurnReaction, error) {
	var (
		query string
		args  []any
	)
	if mk := strings.TrimSpace(messageKey); mk != "" {
		query = turnReactionSelect + ` WHERE r.thread_id = $1 AND r.turn_id = $2 AND r.message_key = $3 ORDER BY r.created_at ASC, r.user_id ASC, r.emoji ASC`
		args = []any{strings.TrimSpace(threadID), strings.TrimSpace(turnID), mk}
	} else {
		query = turnReactionSelect + ` WHERE r.thread_id = $1 AND r.turn_id = $2 ORDER BY r.created_at ASC, r.user_id ASC, r.emoji ASC`
		args = []any{strings.TrimSpace(threadID), strings.TrimSpace(turnID)}
	}
	rows, err := d.pool.Query(ctx, query, args...)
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

// ToggleTurnReaction adds (turn_id, message_key, user_id, emoji) if absent or deletes it if present,
// returning true when the reaction is now active.
func (d *DB) ToggleTurnReaction(ctx context.Context, threadID, turnID, messageKey, userID, emoji string) (bool, error) {
	tid := strings.TrimSpace(threadID)
	turn := strings.TrimSpace(turnID)
	mk := normalizeReactionMessageKey(messageKey)
	uid := strings.TrimSpace(userID)
	em := strings.TrimSpace(emoji)
	ct, err := d.pool.Exec(ctx, `
		DELETE FROM turn_reactions
		WHERE thread_id = $1 AND turn_id = $2 AND message_key = $3 AND user_id = $4 AND emoji = $5`,
		tid, turn, mk, uid, em)
	if err != nil {
		return false, fmt.Errorf("delete turn reaction: %w", err)
	}
	if ct.RowsAffected() > 0 {
		return false, nil
	}
	now := time.Now().UTC()
	if _, err := d.pool.Exec(ctx, `
		INSERT INTO turn_reactions (turn_id, thread_id, message_key, user_id, emoji, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $6)
		ON CONFLICT (turn_id, message_key, user_id, emoji) DO UPDATE SET updated_at = EXCLUDED.updated_at`,
		turn, tid, mk, uid, em, now); err != nil {
		return false, fmt.Errorf("insert turn reaction: %w", err)
	}
	return true, nil
}

// SetTurnReaction replaces userID's reaction(s) on (turnID, messageKey) with emoji (or clears all when emoji is empty).
func (d *DB) SetTurnReaction(ctx context.Context, threadID, turnID, messageKey, userID, emoji string) error {
	tid := strings.TrimSpace(threadID)
	turn := strings.TrimSpace(turnID)
	mk := normalizeReactionMessageKey(messageKey)
	uid := strings.TrimSpace(userID)
	em := strings.TrimSpace(emoji)
	if _, err := d.pool.Exec(ctx, `
		DELETE FROM turn_reactions
		WHERE thread_id = $1 AND turn_id = $2 AND message_key = $3 AND user_id = $4`,
		tid, turn, mk, uid); err != nil {
		return fmt.Errorf("clear turn reactions: %w", err)
	}
	if em == "" {
		return nil
	}
	now := time.Now().UTC()
	if _, err := d.pool.Exec(ctx, `
		INSERT INTO turn_reactions (turn_id, thread_id, message_key, user_id, emoji, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $6)
		ON CONFLICT (turn_id, message_key, user_id, emoji) DO UPDATE SET updated_at = EXCLUDED.updated_at`,
		turn, tid, mk, uid, em, now); err != nil {
		return fmt.Errorf("insert turn reaction: %w", err)
	}
	return nil
}
