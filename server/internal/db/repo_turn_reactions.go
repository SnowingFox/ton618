package db

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// DefaultReactionMessageKey is the message key used when a caller omits messageKey (also the
// migration default for pre-069 turn reactions).
const DefaultReactionMessageKey = "assistant"

type TurnReaction = protocol.TurnReaction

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

// ListTurnReactionsForTurns batch-loads all reactions for turnIDs within threadID in a single
// indexed query (idx_turn_reactions_thread), avoiding per-turn N+1 fetches in chat threads (TON-296).
func (d *DB) ListTurnReactionsForTurns(ctx context.Context, threadID string, turnIDs []string) ([]TurnReaction, error) {
	tid := strings.TrimSpace(threadID)
	if tid == "" || len(turnIDs) == 0 {
		return []TurnReaction{}, nil
	}
	rows, err := d.pool.Query(ctx,
		turnReactionSelect+` WHERE r.thread_id = $1 AND r.turn_id = ANY($2) ORDER BY r.created_at ASC, r.user_id ASC, r.emoji ASC`,
		tid, turnIDs,
	)
	if err != nil {
		return nil, fmt.Errorf("list turn reactions for turns: %w", err)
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

// ToggleTurnReaction atomically adds (turn_id, message_key, user_id, emoji) if absent or removes it
// if present inside a transaction serialized by a per-message advisory lock, so concurrent toggles
// (double-click, multi-tab, retries) always produce the exact parity while keeping human and
// assistant message keys independent.
func (d *DB) ToggleTurnReaction(ctx context.Context, threadID, turnID, messageKey, userID, emoji string) (bool, error) {
	tid := strings.TrimSpace(threadID)
	turn := strings.TrimSpace(turnID)
	mk := normalizeReactionMessageKey(messageKey)
	uid := strings.TrimSpace(userID)
	em := strings.TrimSpace(emoji)

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, fmt.Errorf("begin toggle turn reaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	lockA := "turn_reaction:" + turn + ":" + mk
	lockB := uid + ":" + em
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), hashtext($2))`, lockA, lockB); err != nil {
		return false, fmt.Errorf("lock turn reaction: %w", err)
	}

	ct, err := tx.Exec(ctx, `
		DELETE FROM turn_reactions
		WHERE thread_id = $1 AND turn_id = $2 AND message_key = $3 AND user_id = $4 AND emoji = $5`,
		tid, turn, mk, uid, em)
	if err != nil {
		return false, fmt.Errorf("delete turn reaction: %w", err)
	}
	active := false
	if ct.RowsAffected() == 0 {
		now := time.Now().UTC()
		if _, err := tx.Exec(ctx, `
			INSERT INTO turn_reactions (turn_id, thread_id, message_key, user_id, emoji, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $6)`,
			turn, tid, mk, uid, em, now); err != nil {
			return false, fmt.Errorf("insert turn reaction: %w", err)
		}
		active = true
	}
	if err := tx.Commit(ctx); err != nil {
		return false, fmt.Errorf("commit toggle turn reaction: %w", err)
	}
	return active, nil
}

// SetTurnReaction replaces userID's reaction(s) on (turnID, messageKey) with emoji (or clears all when emoji is empty).
func (d *DB) SetTurnReaction(ctx context.Context, threadID, turnID, messageKey, userID, emoji string) error {
	tid := strings.TrimSpace(threadID)
	turn := strings.TrimSpace(turnID)
	mk := normalizeReactionMessageKey(messageKey)
	uid := strings.TrimSpace(userID)
	em := strings.TrimSpace(emoji)

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin set turn reaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := tx.Exec(ctx, `
		DELETE FROM turn_reactions
		WHERE thread_id = $1 AND turn_id = $2 AND message_key = $3 AND user_id = $4`,
		tid, turn, mk, uid); err != nil {
		return fmt.Errorf("clear turn reactions: %w", err)
	}
	if em != "" {
		now := time.Now().UTC()
		if _, err := tx.Exec(ctx, `
			INSERT INTO turn_reactions (turn_id, thread_id, message_key, user_id, emoji, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $6)
			ON CONFLICT (turn_id, message_key, user_id, emoji) DO UPDATE SET updated_at = EXCLUDED.updated_at`,
			turn, tid, mk, uid, em, now); err != nil {
			return fmt.Errorf("insert turn reaction: %w", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit set turn reaction: %w", err)
	}
	return nil
}
