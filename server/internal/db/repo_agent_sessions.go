package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// AgentSession is the session of one agent in a thread (table agent_sessions).
type AgentSession struct {
	protocol.SessionOrigin
	// LastTurnIndex is where LastTurnID stands in the thread.
	LastTurnIndex int
	Usage         *protocol.UsageSnapshot // nil = not known
	CopyKey       string                  // "" = no copy
}

// putAgentSession notes the session together with the thread's newest one.
const putAgentSession = `INSERT INTO agent_sessions (thread_id, harness, session_id, target_id, cwd, config_dir, last_turn_id)
	VALUES ($1, $2, $3, $4, $5, $6, $7)
	ON CONFLICT (thread_id, harness) DO UPDATE SET session_id = EXCLUDED.session_id, target_id = EXCLUDED.target_id, cwd = EXCLUDED.cwd,
		config_dir = EXCLUDED.config_dir, last_turn_id = EXCLUDED.last_turn_id, updated_at = clock_timestamp()`

// AgentSession returns the harness's session in the thread, or nil: it has none, or the turn it ends with was taken back.
func (d *DB) AgentSession(ctx context.Context, threadID string, harness protocol.HarnessID) (*AgentSession, error) {
	s := AgentSession{SessionOrigin: protocol.SessionOrigin{Harness: harness}}
	var usage []byte
	err := d.pool.QueryRow(ctx, `SELECT s.session_id, s.target_id, s.cwd, s.config_dir, s.last_turn_id, s.usage, s.copy_key, u.turn_index
		FROM agent_sessions s JOIN turns u ON u.id = s.last_turn_id AND u.thread_id = s.thread_id
		WHERE s.thread_id = $1 AND s.harness = $2 AND s.session_id <> ''`, threadID, string(harness)).
		Scan(&s.SessionID, &s.TargetID, &s.Cwd, &s.ConfigDir, &s.LastTurnID, &usage, &s.CopyKey, &s.LastTurnIndex)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read an agent's session: %w", err)
	}
	if len(usage) > 0 {
		if err := json.Unmarshal(usage, &s.Usage); err != nil {
			return nil, fmt.Errorf("read what a session has used: %w", err)
		}
	}
	return &s, nil
}

// SessionCopied: a copy of the session's file is stored under key. ErrNotFound: the thread is gone, and nobody deletes the copy.
func (d *DB) SessionCopied(ctx context.Context, threadID string, harness protocol.HarnessID, key string) error {
	tag, err := d.pool.Exec(ctx, `UPDATE agent_sessions SET copy_key = $3 WHERE thread_id = $1 AND harness = $2`, threadID, string(harness), key)
	if err != nil {
		return fmt.Errorf("note the copy of a session: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
