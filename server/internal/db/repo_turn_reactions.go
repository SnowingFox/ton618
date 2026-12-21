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

// TurnReactionActor identifies who placed a reaction: a human user (Kind="user", UserID) or a
// captain/bot thread (Kind="bot", BotID) (TON-317).
type TurnReactionActor struct {
	Kind   string
	UserID string
	BotID  string
}

func (a TurnReactionActor) id() string {
	if a.Kind == protocol.ReactionActorBot {
		return a.BotID
	}
	return a.UserID
}

func normalizeReactionActor(actor TurnReactionActor) (TurnReactionActor, error) {
	kind := strings.TrimSpace(actor.Kind)
	if kind == "" {
		kind = protocol.ReactionActorUser
	}
	switch kind {
	case protocol.ReactionActorUser:
		uid := strings.TrimSpace(actor.UserID)
		if uid == "" {
			return TurnReactionActor{}, fmt.Errorf("reaction user_id is required")
		}
		return TurnReactionActor{Kind: protocol.ReactionActorUser, UserID: uid}, nil
	case protocol.ReactionActorBot:
		bid := strings.TrimSpace(actor.BotID)
		if bid == "" {
			return TurnReactionActor{}, fmt.Errorf("reaction bot_id is required")
		}
		return TurnReactionActor{Kind: protocol.ReactionActorBot, BotID: bid}, nil
	default:
		return TurnReactionActor{}, fmt.Errorf("invalid reaction actor kind %q", kind)
	}
}

const turnReactionSelect = `
	SELECT r.turn_id, r.thread_id, r.message_key,
		COALESCE(NULLIF(BTRIM(r.actor_kind), ''), 'user'),
		COALESCE(r.user_id, ''),
		COALESCE(r.bot_id, ''),
		CASE
			WHEN r.actor_kind = 'bot' THEN COALESCE(NULLIF(BTRIM(b.title), ''), NULLIF(BTRIM(b.code), ''), '')
			ELSE COALESCE(NULLIF(BTRIM(u.name), ''), u.email, '')
		END,
		r.emoji, r.created_at, r.updated_at
	FROM turn_reactions r
	LEFT JOIN users u ON u.id = r.user_id
	LEFT JOIN threads b ON b.id = r.bot_id`

const turnReactionOrderBy = ` ORDER BY r.created_at ASC, r.actor_kind ASC, COALESCE(r.user_id, r.bot_id, '') ASC, r.emoji ASC`

func scanTurnReaction(row interface{ Scan(dest ...any) error }) (TurnReaction, error) {
	var out TurnReaction
	var created, updated time.Time
	if err := row.Scan(
		&out.TurnID, &out.ThreadID, &out.MessageKey,
		&out.ActorKind, &out.UserID, &out.BotID, &out.UserName,
		&out.Emoji, &created, &updated,
	); err != nil {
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
		query = turnReactionSelect + ` WHERE r.thread_id = $1 AND r.turn_id = $2 AND r.message_key = $3` + turnReactionOrderBy
		args = []any{strings.TrimSpace(threadID), strings.TrimSpace(turnID), mk}
	} else {
		query = turnReactionSelect + ` WHERE r.thread_id = $1 AND r.turn_id = $2` + turnReactionOrderBy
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
		turnReactionSelect+` WHERE r.thread_id = $1 AND r.turn_id = ANY($2)`+turnReactionOrderBy,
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

// ToggleTurnReaction atomically toggles a human user's reaction on (turn_id, message_key).
func (d *DB) ToggleTurnReaction(ctx context.Context, threadID, turnID, messageKey, userID, emoji string) (bool, error) {
	return d.ToggleTurnReactionByActor(ctx, threadID, turnID, messageKey, TurnReactionActor{
		Kind:   protocol.ReactionActorUser,
		UserID: userID,
	}, emoji)
}

// ToggleTurnReactionByActor atomically adds (turn_id, message_key, actor, emoji) if absent or
// removes it if present inside a transaction serialized by a per-message advisory lock, so
// concurrent toggles always produce exact parity while keeping user, bot, and message keys isolated.
func (d *DB) ToggleTurnReactionByActor(ctx context.Context, threadID, turnID, messageKey string, actor TurnReactionActor, emoji string) (bool, error) {
	normActor, err := normalizeReactionActor(actor)
	if err != nil {
		return false, err
	}
	tid := strings.TrimSpace(threadID)
	turn := strings.TrimSpace(turnID)
	mk := normalizeReactionMessageKey(messageKey)
	em := strings.TrimSpace(emoji)

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, fmt.Errorf("begin toggle turn reaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	lockA := "turn_reaction:" + turn + ":" + mk
	lockB := normActor.Kind + ":" + normActor.id() + ":" + em
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), hashtext($2))`, lockA, lockB); err != nil {
		return false, fmt.Errorf("lock turn reaction: %w", err)
	}

	var rowsAffected int64
	if normActor.Kind == protocol.ReactionActorBot {
		ct, execErr := tx.Exec(ctx, `
			DELETE FROM turn_reactions
			WHERE thread_id = $1 AND turn_id = $2 AND message_key = $3 AND actor_kind = 'bot' AND bot_id = $4 AND emoji = $5`,
			tid, turn, mk, normActor.BotID, em)
		if execErr != nil {
			return false, fmt.Errorf("delete bot turn reaction: %w", execErr)
		}
		rowsAffected = ct.RowsAffected()
	} else {
		ct, execErr := tx.Exec(ctx, `
			DELETE FROM turn_reactions
			WHERE thread_id = $1 AND turn_id = $2 AND message_key = $3 AND actor_kind = 'user' AND user_id = $4 AND emoji = $5`,
			tid, turn, mk, normActor.UserID, em)
		if execErr != nil {
			return false, fmt.Errorf("delete turn reaction: %w", execErr)
		}
		rowsAffected = ct.RowsAffected()
	}

	active := false
	if rowsAffected == 0 {
		now := time.Now().UTC()
		if normActor.Kind == protocol.ReactionActorBot {
			if _, err := tx.Exec(ctx, `
				INSERT INTO turn_reactions (turn_id, thread_id, message_key, actor_kind, user_id, bot_id, emoji, created_at, updated_at)
				VALUES ($1, $2, $3, 'bot', NULL, $4, $5, $6, $6)`,
				turn, tid, mk, normActor.BotID, em, now); err != nil {
				return false, fmt.Errorf("insert bot turn reaction: %w", err)
			}
		} else {
			if _, err := tx.Exec(ctx, `
				INSERT INTO turn_reactions (turn_id, thread_id, message_key, actor_kind, user_id, bot_id, emoji, created_at, updated_at)
				VALUES ($1, $2, $3, 'user', $4, NULL, $5, $6, $6)`,
				turn, tid, mk, normActor.UserID, em, now); err != nil {
				return false, fmt.Errorf("insert turn reaction: %w", err)
			}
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
	return d.SetTurnReactionByActor(ctx, threadID, turnID, messageKey, TurnReactionActor{
		Kind:   protocol.ReactionActorUser,
		UserID: userID,
	}, emoji)
}

// SetTurnReactionByActor replaces actor's reaction(s) on (turnID, messageKey) with emoji (or clears all when emoji is empty).
func (d *DB) SetTurnReactionByActor(ctx context.Context, threadID, turnID, messageKey string, actor TurnReactionActor, emoji string) error {
	normActor, err := normalizeReactionActor(actor)
	if err != nil {
		return err
	}
	tid := strings.TrimSpace(threadID)
	turn := strings.TrimSpace(turnID)
	mk := normalizeReactionMessageKey(messageKey)
	em := strings.TrimSpace(emoji)

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin set turn reaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	lockA := "turn_reaction:" + turn + ":" + mk
	lockB := normActor.Kind + ":" + normActor.id()
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext($1), hashtext($2))`, lockA, lockB); err != nil {
		return fmt.Errorf("lock set turn reaction: %w", err)
	}

	if normActor.Kind == protocol.ReactionActorBot {
		if _, err := tx.Exec(ctx, `
			DELETE FROM turn_reactions
			WHERE thread_id = $1 AND turn_id = $2 AND message_key = $3 AND actor_kind = 'bot' AND bot_id = $4`,
			tid, turn, mk, normActor.BotID); err != nil {
			return fmt.Errorf("clear bot turn reactions: %w", err)
		}
		if em != "" {
			now := time.Now().UTC()
			if _, err := tx.Exec(ctx, `
				INSERT INTO turn_reactions (turn_id, thread_id, message_key, actor_kind, user_id, bot_id, emoji, created_at, updated_at)
				VALUES ($1, $2, $3, 'bot', NULL, $4, $5, $6, $6)
				ON CONFLICT (turn_id, message_key, bot_id, emoji) WHERE bot_id IS NOT NULL DO UPDATE SET updated_at = EXCLUDED.updated_at`,
				turn, tid, mk, normActor.BotID, em, now); err != nil {
				return fmt.Errorf("insert bot turn reaction: %w", err)
			}
		}
	} else {
		if _, err := tx.Exec(ctx, `
			DELETE FROM turn_reactions
			WHERE thread_id = $1 AND turn_id = $2 AND message_key = $3 AND actor_kind = 'user' AND user_id = $4`,
			tid, turn, mk, normActor.UserID); err != nil {
			return fmt.Errorf("clear turn reactions: %w", err)
		}
		if em != "" {
			now := time.Now().UTC()
			if _, err := tx.Exec(ctx, `
				INSERT INTO turn_reactions (turn_id, thread_id, message_key, actor_kind, user_id, bot_id, emoji, created_at, updated_at)
				VALUES ($1, $2, $3, 'user', $4, NULL, $5, $6, $6)
				ON CONFLICT (turn_id, message_key, user_id, emoji) DO UPDATE SET updated_at = EXCLUDED.updated_at`,
				turn, tid, mk, normActor.UserID, em, now); err != nil {
				return fmt.Errorf("insert turn reaction: %w", err)
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit set turn reaction: %w", err)
	}
	return nil
}
