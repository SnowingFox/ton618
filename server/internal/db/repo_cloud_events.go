package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CloudEventRow is one lifecycle event to append.
type CloudEventRow struct {
	ID                int64
	SandboxID         string
	WorkspaceID       string
	Type              string
	FromState         string
	ToState           string
	Reason            string
	ActorKind         string
	ActorID           string
	TurnID            string
	ExecutionSeq      int
	RequestID         string
	ProviderRequestID string
	ServiceID         string
	Data              map[string]any
	At                time.Time

	// Joined on read.
	ActorName   string
	ServiceName string
}

func insertCloudEvent(ctx context.Context, q interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, e CloudEventRow) error {
	data := []byte("{}")
	if len(e.Data) > 0 {
		b, err := json.Marshal(e.Data)
		if err != nil {
			return fmt.Errorf("marshal event data: %w", err)
		}
		data = b
	}
	actor := e.ActorKind
	if actor == "" {
		actor = protocol.CloudActorSystem
	}
	at := e.At
	if at.IsZero() {
		at = time.Now()
	}
	_, err := q.Exec(ctx, `INSERT INTO cloud_sandbox_events (sandbox_id, workspace_id, type, from_state, to_state, reason,
		actor_kind, actor_id, turn_id, execution_seq, request_id, provider_request_id, service_id, data, at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)`,
		e.SandboxID, e.WorkspaceID, e.Type, e.FromState, e.ToState, e.Reason, actor, e.ActorID, e.TurnID,
		e.ExecutionSeq, e.RequestID, e.ProviderRequestID, e.ServiceID, data, at.UTC())
	if err != nil {
		return fmt.Errorf("insert cloud sandbox event: %w", err)
	}
	return nil
}

// AppendCloudSandboxEvent appends an event without touching the row (agent_connected,
// create_attempt_failed, turn_started, ...). RequestID/ServiceID default to the row's.
func (d *DB) AppendCloudSandboxEvent(ctx context.Context, e CloudEventRow) error {
	if e.WorkspaceID == "" || e.RequestID == "" || e.ServiceID == "" || e.ExecutionSeq == 0 {
		var ws, req, svc string
		var seq int
		if err := d.pool.QueryRow(ctx, `SELECT workspace_id, request_id, service_id, execution_seq FROM cloud_sandboxes WHERE id = $1`, e.SandboxID).Scan(&ws, &req, &svc, &seq); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if e.WorkspaceID == "" {
			e.WorkspaceID = ws
		}
		if e.RequestID == "" {
			e.RequestID = req
		}
		if e.ServiceID == "" {
			e.ServiceID = svc
		}
		if e.ExecutionSeq == 0 {
			e.ExecutionSeq = seq
		}
	}
	return insertCloudEvent(ctx, d.pool, e)
}

const cloudEventSelect = `SELECT e.id, e.sandbox_id, e.workspace_id, e.type, e.from_state, e.to_state, e.reason,
		e.actor_kind, e.actor_id, e.turn_id, e.execution_seq, e.request_id, e.provider_request_id, e.service_id, e.data, e.at,
		COALESCE(u.name, ''), COALESCE(cs.name, '')
		FROM cloud_sandbox_events e
		LEFT JOIN users u ON e.actor_kind = 'user' AND u.id = e.actor_id
		LEFT JOIN cloud_services cs ON cs.id = e.service_id AND e.service_id <> ''`

func (d *DB) cloudEvents(ctx context.Context, sql string, args ...any) ([]CloudEventRow, error) {
	rows, err := d.pool.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CloudEventRow
	for rows.Next() {
		var e CloudEventRow
		var data []byte
		if err := rows.Scan(&e.ID, &e.SandboxID, &e.WorkspaceID, &e.Type, &e.FromState, &e.ToState, &e.Reason,
			&e.ActorKind, &e.ActorID, &e.TurnID, &e.ExecutionSeq, &e.RequestID, &e.ProviderRequestID, &e.ServiceID, &data, &e.At,
			&e.ActorName, &e.ServiceName); err != nil {
			return nil, err
		}
		if len(data) > 2 {
			_ = json.Unmarshal(data, &e.Data)
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ListCloudSandboxEvents returns a sandbox's events oldest first, after cursor (event id).
func (d *DB) ListCloudSandboxEvents(ctx context.Context, sandboxID string, afterID int64, limit int) ([]CloudEventRow, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	return d.cloudEvents(ctx, cloudEventSelect+` WHERE e.sandbox_id = $1 AND e.id > $2 ORDER BY e.at, e.id LIMIT $3`, sandboxID, afterID, limit)
}

// NewestCloudSandboxEvents returns the newest events of a sandbox, oldest first: of all, or of those before the event with the
// id before (0 = of all). older: there are more before them.
func (d *DB) NewestCloudSandboxEvents(ctx context.Context, sandboxID string, before int64, limit int) (events []CloudEventRow, older bool, err error) {
	where, args := ` WHERE e.sandbox_id = $1`, []any{sandboxID, limit + 1}
	if before > 0 {
		where += ` AND (e.at, e.id) < (SELECT b.at, b.id FROM cloud_sandbox_events b WHERE b.id = $3 AND b.sandbox_id = $1)`
		args = append(args, before)
	}
	events, err = d.cloudEvents(ctx, cloudEventSelect+where+` ORDER BY e.at DESC, e.id DESC LIMIT $2`, args...)
	if older = len(events) > limit; older {
		events = events[:limit]
	}
	slices.Reverse(events)
	return events, older, err
}

// CloudSandboxTurnNumbers counts the turns of a sandbox from 1, in the order in which they first show up in its events.
func (d *DB) CloudSandboxTurnNumbers(ctx context.Context, sandboxID string) (map[string]int, error) {
	rows, err := d.pool.Query(ctx, `SELECT turn_id, row_number() OVER (ORDER BY min(at), min(id))
		FROM cloud_sandbox_events WHERE sandbox_id = $1 AND turn_id <> '' GROUP BY turn_id`, sandboxID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// DefaultCloudEventPruneBatch bounds rows updated per PruneCloudSandboxEventDataBatch statement
// so retention sweeps keep locks and WAL spikes small (TON-304).
const DefaultCloudEventPruneBatch = 1000

// PruneCloudSandboxEventDataBatch empties event data on up to limit rows older than before
// (rows stay, design §4.4), using idx_cloud_sandbox_events_prune_at.
func (d *DB) PruneCloudSandboxEventDataBatch(ctx context.Context, before time.Time, limit int) (int64, error) {
	if limit <= 0 {
		limit = DefaultCloudEventPruneBatch
	}
	tag, err := d.pool.Exec(ctx, `
		WITH batch AS (
			SELECT id FROM cloud_sandbox_events
			WHERE at < $1 AND data <> '{}'::jsonb
			ORDER BY at ASC
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)
		UPDATE cloud_sandbox_events e
		SET data = '{}'::jsonb
		FROM batch
		WHERE e.id = batch.id
	`, before.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// PruneCloudSandboxEventData empties event data older than before in bounded batches
// (rows stay, design §4.4) until no eligible rows remain.
func (d *DB) PruneCloudSandboxEventData(ctx context.Context, before time.Time) (int64, error) {
	var total int64
	for {
		n, err := d.PruneCloudSandboxEventDataBatch(ctx, before, DefaultCloudEventPruneBatch)
		total += n
		if err != nil || n < DefaultCloudEventPruneBatch {
			return total, err
		}
		if err := ctx.Err(); err != nil {
			return total, err
		}
	}
}
