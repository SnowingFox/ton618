package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// GetThreadContextSummary returns the thread's stored compaction summary, or nil when it has none.
func (d *DB) GetThreadContextSummary(ctx context.Context, threadID string) (*protocol.ThreadContextSummary, error) {
	var s protocol.ThreadContextSummary
	var created time.Time
	err := d.pool.QueryRow(ctx, `
		SELECT thread_id, through_turn_index, through_turn_id, summary, model, source_tokens, created_at
		FROM thread_context_summaries WHERE thread_id = $1
	`, threadID).Scan(&s.ThreadID, &s.ThroughTurnIndex, &s.ThroughTurnID, &s.Summary, &s.Model, &s.SourceTokens, &created)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get thread context summary: %w", err)
	}
	s.CreatedAt = formatTS(created)
	return &s, nil
}

// PutThreadContextSummary stores (replaces) the thread's compaction summary.
func (d *DB) PutThreadContextSummary(ctx context.Context, s protocol.ThreadContextSummary) error {
	if strings.TrimSpace(s.ThreadID) == "" || strings.TrimSpace(s.ThroughTurnID) == "" || s.ThroughTurnIndex <= 0 {
		return errors.New("context summary needs a thread, a turn id and a turn index")
	}
	if _, err := d.pool.Exec(ctx, `
		INSERT INTO thread_context_summaries (thread_id, through_turn_index, through_turn_id, summary, model, source_tokens, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, NOW(), NOW())
		ON CONFLICT (thread_id) DO UPDATE
		SET through_turn_index = EXCLUDED.through_turn_index,
			through_turn_id = EXCLUDED.through_turn_id,
			summary = EXCLUDED.summary,
			model = EXCLUDED.model,
			source_tokens = EXCLUDED.source_tokens,
			updated_at = NOW()
	`, s.ThreadID, s.ThroughTurnIndex, s.ThroughTurnID, s.Summary, s.Model, s.SourceTokens); err != nil {
		return fmt.Errorf("put thread context summary: %w", err)
	}
	return nil
}

// GetThreadSessionOrigin returns where the thread's latest native session lives, or nil.
func (d *DB) GetThreadSessionOrigin(ctx context.Context, threadID string) (*protocol.SessionOrigin, error) {
	var o protocol.SessionOrigin
	var harness string
	err := d.pool.QueryRow(ctx, `
		SELECT harness, session_id, target_id, cwd, config_dir, last_turn_id
		FROM thread_session_origins WHERE thread_id = $1
	`, threadID).Scan(&harness, &o.SessionID, &o.TargetID, &o.Cwd, &o.ConfigDir, &o.LastTurnID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get thread session origin: %w", err)
	}
	o.Harness = protocol.HarnessID(harness)
	return &o, nil
}

// PutThreadSessionOrigin stores (replaces) where the thread's latest native session lives.
func (d *DB) PutThreadSessionOrigin(ctx context.Context, threadID string, o protocol.SessionOrigin) error {
	if strings.TrimSpace(threadID) == "" || strings.TrimSpace(o.SessionID) == "" || strings.TrimSpace(o.TargetID) == "" {
		return errors.New("session origin needs a thread, a session and a target")
	}
	args := []any{threadID, string(o.Harness), o.SessionID, o.TargetID, o.Cwd, o.ConfigDir, o.LastTurnID}
	batch := &pgx.Batch{} // one transaction
	batch.Queue(`
		INSERT INTO thread_session_origins (thread_id, harness, session_id, target_id, cwd, config_dir, last_turn_id, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, NOW())
		ON CONFLICT (thread_id) DO UPDATE
		SET harness = EXCLUDED.harness,
			session_id = EXCLUDED.session_id,
			target_id = EXCLUDED.target_id,
			cwd = EXCLUDED.cwd,
			config_dir = EXCLUDED.config_dir,
			last_turn_id = EXCLUDED.last_turn_id,
			updated_at = NOW()
	`, args...)
	batch.Queue(putAgentSession, args...)
	if err := d.pool.SendBatch(ctx, batch).Close(); err != nil {
		return fmt.Errorf("put thread session origin: %w", err)
	}
	return nil
}
