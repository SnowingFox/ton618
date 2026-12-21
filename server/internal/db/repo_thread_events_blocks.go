package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// --- Atomic Thread Events ---

// AppendEvent atomically increments threads.last_seq inside a PostgreSQL transaction
// and inserts the event into thread_events with UNIQUE (thread_id, seq).
func (d *DB) AppendEvent(ctx context.Context, threadID, turnID, eventType string, payload any) (protocol.ThreadEventRecord, error) {
	var rawPayload []byte
	switch v := payload.(type) {
	case nil:
		rawPayload = []byte(`{}`)
	case json.RawMessage:
		if len(v) == 0 {
			rawPayload = []byte(`{}`)
		} else {
			rawPayload = v
		}
	case []byte:
		if len(v) == 0 {
			rawPayload = []byte(`{}`)
		} else {
			rawPayload = v
		}
	default:
		var err error
		rawPayload, err = json.Marshal(v)
		if err != nil {
			return protocol.ThreadEventRecord{}, fmt.Errorf("marshal event payload: %w", err)
		}
	}

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.ThreadEventRecord{}, fmt.Errorf("begin append event tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now().UTC()
	var seq int64
	err = tx.QueryRow(ctx, `
		UPDATE threads
		SET last_seq = last_seq + 1, last_activity_at = $2, updated_at = $2
		WHERE id = $1
		RETURNING last_seq
	`, threadID, now).Scan(&seq)
	if err != nil {
		return protocol.ThreadEventRecord{}, mapNotFound(err)
	}

	var createdAt time.Time
	err = tx.QueryRow(ctx, `
		INSERT INTO thread_events (thread_id, turn_id, seq, event_type, payload, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING created_at
	`, threadID, nullableString(turnID), seq, eventType, rawPayload, now).Scan(&createdAt)
	if err != nil {
		return protocol.ThreadEventRecord{}, fmt.Errorf("insert thread event: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.ThreadEventRecord{}, fmt.Errorf("commit append event tx: %w", err)
	}

	return decodeThreadEvent(seq, threadID, turnID, eventType, createdAt, rawPayload), nil
}

// ListEventsAfterSeq returns ordered thread events strictly after afterSeq.
func (d *DB) ListEventsAfterSeq(ctx context.Context, threadID string, afterSeq int64, limit int) ([]protocol.ThreadEventRecord, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	rows, err := d.pool.Query(ctx, `
		SELECT seq, thread_id, turn_id, event_type, payload, created_at
		FROM thread_events
		WHERE thread_id = $1 AND seq > $2
		ORDER BY seq ASC
		LIMIT $3
	`, threadID, afterSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("list events after seq: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.ThreadEventRecord, 0)
	for rows.Next() {
		var seq int64
		var tid, eventType string
		var turnID *string
		var rawPayload []byte
		var createdAt time.Time
		if err := rows.Scan(&seq, &tid, &turnID, &eventType, &rawPayload, &createdAt); err != nil {
			return nil, fmt.Errorf("scan thread event: %w", err)
		}
		out = append(out, decodeThreadEvent(seq, tid, derefString(turnID), eventType, createdAt, rawPayload))
	}
	return out, rows.Err()
}

func decodeThreadEvent(seq int64, threadID, turnID, eventType string, createdAt time.Time, rawPayload []byte) protocol.ThreadEventRecord {
	var ev protocol.StreamEvent
	_ = json.Unmarshal(rawPayload, &ev)
	if ev.Type == "" {
		ev.Type = eventType
	}
	if ev.TurnID == "" && turnID != "" {
		ev.TurnID = turnID
	}
	protocol.StampToolEvent(&ev)
	return protocol.ThreadEventRecord{
		ThreadID: threadID,
		TurnID:   turnID,
		Seq:      seq,
		Type:     eventType,
		TS:       formatTS(createdAt),
		Event:    ev,
		Raw:      json.RawMessage(append([]byte(nil), rawPayload...)),
	}
}

// --- Thread Blocks ---

func (d *DB) UpsertBlock(ctx context.Context, b protocol.ChatBlock) (protocol.ChatBlock, error) {
	if b.ID == "" {
		b.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	if b.CreatedAt == "" {
		b.CreatedAt = formatTS(now)
	}
	b.UpdatedAt = formatTS(now)

	payloadJSON, err := json.Marshal(b)
	if err != nil {
		return protocol.ChatBlock{}, fmt.Errorf("marshal chat block: %w", err)
	}

	var threadID string
	var turnID *string
	var kind string
	var seq int64
	var rawPayload []byte
	var createdAt, updatedAt time.Time

	err = d.pool.QueryRow(ctx, `
		INSERT INTO thread_blocks (id, thread_id, turn_id, kind, seq, payload, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
		ON CONFLICT (id) DO UPDATE SET
			turn_id = COALESCE(EXCLUDED.turn_id, thread_blocks.turn_id),
			kind = EXCLUDED.kind,
			seq = CASE WHEN EXCLUDED.seq > 0 THEN EXCLUDED.seq ELSE thread_blocks.seq END,
			payload = EXCLUDED.payload,
			updated_at = EXCLUDED.updated_at
		RETURNING thread_id, turn_id, kind, seq, payload, created_at, updated_at
	`, b.ID, b.ThreadID, nullableString(b.TurnID), string(b.Kind), b.Seq, payloadJSON, now).Scan(
		&threadID, &turnID, &kind, &seq, &rawPayload, &createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.ChatBlock{}, fmt.Errorf("upsert block: %w", err)
	}
	return decodeChatBlock(b.ID, threadID, derefString(turnID), kind, seq, rawPayload, createdAt, updatedAt), nil
}

func (d *DB) ListBlocks(ctx context.Context, threadID string) ([]protocol.ChatBlock, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, thread_id, turn_id, kind, seq, payload, created_at, updated_at
		FROM thread_blocks
		WHERE thread_id = $1
		ORDER BY seq ASC, created_at ASC
	`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list blocks: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.ChatBlock, 0)
	for rows.Next() {
		var id, tid, kind string
		var turnID *string
		var seq int64
		var rawPayload []byte
		var createdAt, updatedAt time.Time
		if err := rows.Scan(&id, &tid, &turnID, &kind, &seq, &rawPayload, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan block: %w", err)
		}
		out = append(out, decodeChatBlock(id, tid, derefString(turnID), kind, seq, rawPayload, createdAt, updatedAt))
	}
	return out, rows.Err()
}

// ListBlocksForTurn returns persisted chat blocks belonging to a single turn in threadID.
func (d *DB) ListBlocksForTurn(ctx context.Context, threadID, turnID string) ([]protocol.ChatBlock, error) {
	if strings.TrimSpace(threadID) == "" || strings.TrimSpace(turnID) == "" {
		return nil, nil
	}
	return d.listBlocksForTurns(ctx, threadID, []string{turnID}, false)
}

func (d *DB) listBlocksForTurns(ctx context.Context, threadID string, turnIDs []string, includeOrphans bool) ([]protocol.ChatBlock, error) {
	if len(turnIDs) == 0 && !includeOrphans {
		return []protocol.ChatBlock{}, nil
	}
	var (
		rows pgx.Rows
		err  error
	)
	if includeOrphans {
		if len(turnIDs) == 0 {
			rows, err = d.pool.Query(ctx, `
				SELECT id, thread_id, turn_id, kind, seq, payload, created_at, updated_at
				FROM thread_blocks
				WHERE thread_id = $1 AND turn_id IS NULL
				ORDER BY seq ASC, created_at ASC
			`, threadID)
		} else {
			rows, err = d.pool.Query(ctx, `
				SELECT id, thread_id, turn_id, kind, seq, payload, created_at, updated_at
				FROM thread_blocks
				WHERE thread_id = $1 AND (turn_id = ANY($2) OR turn_id IS NULL)
				ORDER BY seq ASC, created_at ASC
			`, threadID, turnIDs)
		}
	} else {
		rows, err = d.pool.Query(ctx, `
			SELECT id, thread_id, turn_id, kind, seq, payload, created_at, updated_at
			FROM thread_blocks
			WHERE thread_id = $1 AND turn_id = ANY($2)
			ORDER BY seq ASC, created_at ASC
		`, threadID, turnIDs)
	}
	if err != nil {
		return nil, fmt.Errorf("list blocks for turns: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.ChatBlock, 0)
	for rows.Next() {
		var id, tid, kind string
		var turnID *string
		var seq int64
		var rawPayload []byte
		var createdAt, updatedAt time.Time
		if err := rows.Scan(&id, &tid, &turnID, &kind, &seq, &rawPayload, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan block: %w", err)
		}
		out = append(out, decodeChatBlock(id, tid, derefString(turnID), kind, seq, rawPayload, createdAt, updatedAt))
	}
	return out, rows.Err()
}

func decodeChatBlock(id, threadID, turnID, kind string, seq int64, rawPayload []byte, createdAt, updatedAt time.Time) protocol.ChatBlock {
	var b protocol.ChatBlock
	_ = json.Unmarshal(rawPayload, &b)
	b.ID = id
	b.ThreadID = threadID
	if turnID != "" {
		b.TurnID = turnID
	}
	b.Kind = protocol.BlockKind(kind)
	b.Seq = seq
	b.CreatedAt = formatTS(createdAt)
	b.UpdatedAt = formatTS(updatedAt)
	protocol.StampToolBlock(&b)
	return b
}

func (d *DB) getThreadLatestSeq(ctx context.Context, threadID string, threadLastSeq int64) (int64, error) {
	var latest int64
	err := d.pool.QueryRow(ctx, `
		SELECT GREATEST(
			$2::bigint,
			COALESCE((SELECT seq FROM thread_blocks WHERE thread_id = $1 ORDER BY seq DESC LIMIT 1), 0),
			COALESCE((SELECT seq FROM thread_events WHERE thread_id = $1 ORDER BY seq DESC LIMIT 1), 0)
		)
	`, threadID, threadLastSeq).Scan(&latest)
	if err != nil {
		return 0, fmt.Errorf("get thread latest seq: %w", err)
	}
	return latest, nil
}

// ActiveTaskBlockRow pairs a persisted running/waiting task block with its last update timestamp.
type ActiveTaskBlockRow struct {
	Block     protocol.ChatBlock
	UpdatedAt time.Time
}

// ListActiveTaskBlocksForWorkspace returns running/waiting task blocks and their updated_at timestamps.
func (d *DB) ListActiveTaskBlocksForWorkspace(ctx context.Context, workspaceID string) ([]ActiveTaskBlockRow, error) {
	return d.listActiveTaskBlocks(ctx, workspaceID, "", true)
}

// ListActiveTaskBlocksForViewer returns running/waiting task blocks visible to viewerUserID:
// never tasks inside other users' private threads, and with no viewer none in private threads.
func (d *DB) ListActiveTaskBlocksForViewer(ctx context.Context, workspaceID, viewerUserID string) ([]ActiveTaskBlockRow, error) {
	return d.listActiveTaskBlocks(ctx, workspaceID, viewerUserID, false)
}

func (d *DB) listActiveTaskBlocks(ctx context.Context, workspaceID, viewerUserID string, all bool) ([]ActiveTaskBlockRow, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT tb.id, tb.thread_id, tb.turn_id, tb.kind, tb.seq, tb.payload, tb.created_at, tb.updated_at
		FROM thread_blocks tb
		INNER JOIN threads t ON t.id = tb.thread_id
		WHERE t.workspace_id = $1
			AND ($3 OR t.visibility = 'workspace' OR ($2 <> '' AND (t.created_by_user_id = $2 OR $2 = ANY(t.editor_user_ids))))
			AND t.archived = FALSE
			AND tb.kind = 'task'
			AND COALESCE(tb.payload->'task'->>'status', tb.payload->>'status', '') IN ('running', 'waiting')
		ORDER BY tb.updated_at DESC
		LIMIT 200
	`, workspaceID, viewerUserID, all)
	if err != nil {
		return nil, fmt.Errorf("list active task blocks for workspace: %w", err)
	}
	defer rows.Close()

	out := make([]ActiveTaskBlockRow, 0)
	for rows.Next() {
		var id, tid, kind string
		var turnID *string
		var seq int64
		var raw []byte
		var createdAt, updatedAt time.Time
		if err := rows.Scan(&id, &tid, &turnID, &kind, &seq, &raw, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan workspace task block: %w", err)
		}
		blk := decodeChatBlock(id, tid, derefString(turnID), kind, seq, raw, createdAt, updatedAt)
		if blk.Task != nil {
			out = append(out, ActiveTaskBlockRow{Block: blk, UpdatedAt: updatedAt})
		}
	}
	return out, rows.Err()
}

// ListActiveTasksForWorkspace returns all running/waiting background task blocks across non-archived threads.
func (d *DB) ListActiveTasksForWorkspace(ctx context.Context, workspaceID string) ([]protocol.BackgroundTask, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT tb.payload
		FROM thread_blocks tb
		INNER JOIN threads t ON t.id = tb.thread_id
		WHERE t.workspace_id = $1
			AND t.archived = FALSE
			AND tb.kind = 'task'
			AND COALESCE(tb.payload->'task'->>'status', tb.payload->>'status', '') IN ('running', 'waiting')
		ORDER BY tb.updated_at DESC
		LIMIT 200
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list active tasks for workspace: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.BackgroundTask, 0)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("scan workspace task: %w", err)
		}
		var b protocol.ChatBlock
		if json.Unmarshal(raw, &b) == nil && b.Task != nil {
			out = append(out, *b.Task)
		}
	}
	return out, rows.Err()
}

// ListLatestThreadPreviews returns a map of threadID -> most recent assistant text/plan/error snippet.
func (d *DB) ListLatestThreadPreviews(ctx context.Context, workspaceID string) (map[string]string, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT DISTINCT ON (tb.thread_id)
			tb.thread_id,
			COALESCE(
				NULLIF(tb.payload->>'content', ''),
				NULLIF(tb.payload->>'overview', ''),
				NULLIF(tb.payload->>'message', ''),
				''
			) AS snippet
		FROM thread_blocks tb
		INNER JOIN threads t ON t.id = tb.thread_id
		WHERE t.workspace_id = $1
			AND t.archived = FALSE
			AND tb.kind IN ('text', 'plan', 'error')
		ORDER BY tb.thread_id, tb.seq DESC, tb.updated_at DESC
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list latest thread previews: %w", err)
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var tid, snippet string
		if err := rows.Scan(&tid, &snippet); err != nil {
			return nil, fmt.Errorf("scan thread preview: %w", err)
		}
		if snippet != "" {
			out[tid] = snippet
		}
	}
	return out, rows.Err()
}

// --- /btw Side Questions ---

func (d *DB) CreateBtwEntry(ctx context.Context, entry protocol.BtwAnswer) (protocol.BtwAnswer, error) {
	if strings.TrimSpace(entry.ID) == "" {
		entry.ID = uuid.NewString()
	}
	createdAt := time.Now().UTC()
	if entry.CreatedAt != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, entry.CreatedAt); err == nil {
			createdAt = parsed.UTC()
		}
	}
	var durMS *int64
	var outCreated time.Time
	err := d.pool.QueryRow(ctx, `
		INSERT INTO thread_btw (id, thread_id, question, answer, model, duration_ms, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (id) DO UPDATE
		SET question = EXCLUDED.question,
		    answer = EXCLUDED.answer,
		    model = EXCLUDED.model,
		    duration_ms = EXCLUDED.duration_ms
		RETURNING id, thread_id, question, answer, model, duration_ms, created_at
	`, entry.ID, entry.ThreadID, entry.Question, entry.Answer, entry.Model, entry.DurationMS, createdAt).Scan(
		&entry.ID, &entry.ThreadID, &entry.Question, &entry.Answer, &entry.Model, &durMS, &outCreated,
	)
	if err != nil {
		return protocol.BtwAnswer{}, fmt.Errorf("create btw entry: %w", err)
	}
	entry.DurationMS = durMS
	entry.CreatedAt = outCreated.UTC().Format(time.RFC3339Nano)
	return entry, nil
}

func (d *DB) ListBtwEntries(ctx context.Context, threadID string) ([]protocol.BtwAnswer, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, thread_id, question, answer, model, duration_ms, created_at
		FROM thread_btw
		WHERE thread_id = $1
		ORDER BY created_at ASC
	`, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []protocol.BtwAnswer
	for rows.Next() {
		var item protocol.BtwAnswer
		var durMS *int64
		var createdAt time.Time
		if err := rows.Scan(&item.ID, &item.ThreadID, &item.Question, &item.Answer, &item.Model, &durMS, &createdAt); err != nil {
			return nil, err
		}
		item.DurationMS = durMS
		item.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (d *DB) DeleteBtwEntry(ctx context.Context, threadID, btwID string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM thread_btw WHERE thread_id = $1 AND id = $2`, threadID, btwID)
	return err
}

func (d *DB) ClearBtwEntries(ctx context.Context, threadID string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM thread_btw WHERE thread_id = $1`, threadID)
	return err
}
