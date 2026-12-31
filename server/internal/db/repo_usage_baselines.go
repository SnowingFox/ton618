package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// GetUsageBaseline returns the harness and the last cumulative usage snapshot stored for a
// thread; snapshot is nil (and err nil) when the thread has none.
func (d *DB) GetUsageBaseline(ctx context.Context, threadID string) (string, *protocol.UsageSnapshot, error) {
	var harness, sessionID string
	var raw []byte
	err := d.pool.QueryRow(ctx, `
		SELECT harness, session_id, snapshot
		FROM harness_usage_baselines
		WHERE thread_id = $1
	`, threadID).Scan(&harness, &sessionID, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil, nil
	}
	if err != nil {
		return "", nil, fmt.Errorf("get usage baseline: %w", err)
	}
	var snap protocol.UsageSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return "", nil, fmt.Errorf("decode usage baseline: %w", err)
	}
	if strings.TrimSpace(snap.SessionID) == "" {
		snap.SessionID = sessionID
	}
	return harness, &snap, nil
}

// PutUsageBaseline stores (replaces) the thread's cumulative usage snapshot.
func (d *DB) PutUsageBaseline(ctx context.Context, threadID, harness, sessionID string, snapshot protocol.UsageSnapshot) error {
	if strings.TrimSpace(threadID) == "" || strings.TrimSpace(sessionID) == "" {
		return errors.New("usage baseline needs a thread id and a session id")
	}
	if snapshot.SessionID == "" {
		snapshot.SessionID = sessionID
	}
	raw, err := json.Marshal(snapshot)
	if err != nil {
		return fmt.Errorf("encode usage baseline: %w", err)
	}
	batch := &pgx.Batch{} // one transaction
	batch.Queue(`
		INSERT INTO harness_usage_baselines (thread_id, harness, session_id, snapshot, updated_at)
		VALUES ($1, $2, $3, $4, NOW())
		ON CONFLICT (thread_id) DO UPDATE
		SET harness = EXCLUDED.harness,
			session_id = EXCLUDED.session_id,
			snapshot = EXCLUDED.snapshot,
			updated_at = NOW()
	`, threadID, harness, sessionID, raw)
	batch.Queue(`INSERT INTO agent_sessions (thread_id, harness, usage) VALUES ($1, $2, $3) ON CONFLICT (thread_id, harness) DO UPDATE SET usage = EXCLUDED.usage`, threadID, harness, raw)
	if err := d.pool.SendBatch(ctx, batch).Close(); err != nil {
		return fmt.Errorf("put usage baseline: %w", err)
	}
	return nil
}
