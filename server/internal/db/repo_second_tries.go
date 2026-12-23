package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A connection can break while the database commits (Away). Whoever tries again can't see that commit yet, so
// a second try locks the thread's row first: the first try holds it until its commit is through or undone.
// Only then does it look for what the first one wrote (TON-374).
func lockThread(ctx context.Context, tx pgx.Tx, threadID string) error {
	_, err := tx.Exec(ctx, `SELECT 1 FROM threads WHERE id = $1 FOR NO KEY UPDATE`, threadID)
	return err
}

// AppendEventAt is AppendEvent for something that happened at that time.
func (d *DB) AppendEventAt(ctx context.Context, threadID, turnID, eventType string, payload any, at time.Time) (protocol.ThreadEventRecord, error) {
	return d.appendEvent(ctx, threadID, turnID, eventType, payload, at, nil)
}

// AppendEventAgain is AppendEventAt for an event that may be stored already, after afterSeq. It is stored once.
func (d *DB) AppendEventAgain(ctx context.Context, threadID, turnID, eventType string, payload any, at time.Time, afterSeq int64) (protocol.ThreadEventRecord, error) {
	return d.appendEvent(ctx, threadID, turnID, eventType, payload, at, func(tx pgx.Tx, rawPayload []byte, at time.Time) (protocol.ThreadEventRecord, bool, error) {
		if err := lockThread(ctx, tx, threadID); err != nil {
			return protocol.ThreadEventRecord{}, false, fmt.Errorf("lock the thread of an event: %w", err)
		}
		var seq int64
		var createdAt time.Time
		err := tx.QueryRow(ctx, `
			SELECT seq, created_at FROM thread_events
			WHERE thread_id = $1 AND seq > $2 AND turn_id IS NOT DISTINCT FROM $3 AND event_type = $4 AND created_at = $5 AND payload = $6::jsonb
			ORDER BY seq LIMIT 1`, threadID, afterSeq, nullableString(turnID), eventType, at, rawPayload).Scan(&seq, &createdAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return protocol.ThreadEventRecord{}, false, nil
		}
		if err != nil {
			return protocol.ThreadEventRecord{}, false, fmt.Errorf("look for an event: %w", err)
		}
		return decodeThreadEvent(seq, threadID, turnID, eventType, createdAt, rawPayload), true, nil
	})
}

// storedTurnUsage returns the usage row of the turn, if it has one, and what it cost.
func storedTurnUsage(ctx context.Context, tx pgx.Tx, u protocol.TurnUsage) (id string, cost float64, err error) {
	if err := lockThread(ctx, tx, u.ThreadID); err != nil {
		return "", 0, fmt.Errorf("lock the thread of a usage: %w", err)
	}
	err = tx.QueryRow(ctx, `SELECT id, cost_usd FROM turn_usage WHERE turn_id = $1 ORDER BY created_at DESC LIMIT 1`, u.TurnID).Scan(&id, &cost)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", 0, nil
	}
	return id, cost, err
}

// ErrCommitUnknown: the answer to a commit was lost, so what it wrote may be stored.
var ErrCommitUnknown = errors.New("it is not known whether this was stored")

// StartedTurn returns the turn of a StartThreadTurn that ended with ErrCommitUnknown, or ErrNotFound when it
// was not stored and never will be: whoever starts a turn holds the thread's row until the commit is decided.
func (d *DB) StartedTurn(ctx context.Context, threadID, turnID string) (protocol.TurnRecord, error) {
	if err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error { return lockThread(ctx, tx, threadID) }); err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("wait for the start of a turn: %w", err)
	}
	return d.GetTurn(ctx, turnID)
}
