package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func insertReadingTx(ctx context.Context, tx pgx.Tx, outcomeID string, value float64, note, source string, at time.Time, actor IssueActor) error {
	note = truncateUTF8(strings.TrimSpace(note), 2000)
	source = strings.TrimSpace(source)
	_, err := tx.Exec(ctx, `INSERT INTO outcome_measurements (id, outcome_id, value, note, source, measured_at,
		recorded_by_kind, recorded_by_id, recorded_by_name) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		uuid.NewString(), outcomeID, value, note, source, at, string(actor.Kind), actor.ID, actor.Name)
	if err != nil {
		return fmt.Errorf("insert outcome reading: %w", err)
	}
	return nil
}

func insertReadingWithEventTx(ctx context.Context, tx pgx.Tx, outcomeID, workspaceID string, value float64, note, source string, at time.Time, actor IssueActor) error {
	note = truncateUTF8(strings.TrimSpace(note), 2000)
	source = strings.TrimSpace(source)
	id := uuid.NewString()
	if _, err := tx.Exec(ctx, `INSERT INTO outcome_measurements (id, outcome_id, value, note, source, measured_at,
		recorded_by_kind, recorded_by_id, recorded_by_name) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		id, outcomeID, value, note, source, at, string(actor.Kind), actor.ID, actor.Name); err != nil {
		return fmt.Errorf("insert outcome reading: %w", err)
	}
	raw, _ := json.Marshal(map[string]any{"value": value, "readingId": id})
	evAt := at
	if evAt.After(time.Now()) {
		evAt = time.Now()
	}
	if _, err := tx.Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, actor_kind, actor_id,
		actor_name, summary, data, created_at) VALUES ($1,$2,$3,'reading',$4,$5,$6,$7,$8,$9)`,
		uuid.NewString(), outcomeID, workspaceID, string(actor.Kind), actor.ID, actor.Name, note, raw, evAt); err != nil {
		return fmt.Errorf("insert outcome reading event: %w", err)
	}
	return nil
}

// resolveBaselineAndEvalTargetTx runs inside a transaction holding a FOR UPDATE lock on outcomes.
// It resolves the effective current value (latest reading if one exists, otherwise inserts the
// baseline reading when baseline != nil) and evaluates whether the target is already met.
func resolveBaselineAndEvalTargetTx(
	ctx context.Context,
	tx pgx.Tx,
	outcomeID, workspaceID, direction string,
	baseline, target *float64,
	proof string,
	actor IssueActor,
) (met bool, err error) {
	var latest float64
	err = tx.QueryRow(ctx, `SELECT value FROM outcome_measurements
		WHERE outcome_id = $1 ORDER BY measured_at DESC, created_at DESC LIMIT 1`, outcomeID).Scan(&latest)
	var effectiveCurrent *float64
	switch {
	case err == nil:
		effectiveCurrent = &latest
	case errors.Is(err, pgx.ErrNoRows):
		if baseline != nil {
			baseNote := firstNonEmptyOutcomeStr(proof, "baseline")
			if err := insertReadingWithEventTx(ctx, tx, outcomeID, workspaceID, *baseline, baseNote, "baseline", time.Now().UTC(), actor); err != nil {
				return false, err
			}
			v := *baseline
			effectiveCurrent = &v
		}
	default:
		return false, err
	}
	return protocol.OutcomeTargetMet(direction, target, effectiveCurrent), nil
}

// RecordOutcomeReading appends a reading (and its event).
func (d *DB) RecordOutcomeReading(ctx context.Context, outcomeID string, value float64, note, source string, at time.Time) (protocol.OutcomeReading, error) {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return protocol.OutcomeReading{}, outcomeInvalid("value must be a number")
	}
	note = truncateUTF8(strings.TrimSpace(note), 2000)
	source = strings.TrimSpace(source)
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.OutcomeReading{}, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var ws string
	var count int
	if err := tx.QueryRow(ctx, `SELECT o.workspace_id, (SELECT COUNT(*) FROM outcome_measurements m WHERE m.outcome_id = o.id)
		FROM outcomes o WHERE o.id = $1 FOR UPDATE`, outcomeID).Scan(&ws, &count); err != nil {
		return protocol.OutcomeReading{}, mapNotFound(err)
	}
	if count >= MaxOutcomeReadings {
		return protocol.OutcomeReading{}, outcomeInvalid("this outcome has %d readings; edit or delete old ones first", count)
	}
	actor := issueActorFromContext(ctx)
	id := uuid.NewString()
	if _, err := tx.Exec(ctx, `INSERT INTO outcome_measurements (id, outcome_id, value, note, source, measured_at,
		recorded_by_kind, recorded_by_id, recorded_by_name) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		id, outcomeID, value, note, source, at, string(actor.Kind), actor.ID, actor.Name); err != nil {
		return protocol.OutcomeReading{}, fmt.Errorf("insert outcome reading: %w", err)
	}
	// The activity row sits at the time it was measured (a backfilled history reads in order).
	raw, _ := json.Marshal(map[string]any{"value": value, "readingId": id})
	evAt := at
	if evAt.After(time.Now()) {
		evAt = time.Now()
	}
	if _, err := tx.Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, actor_kind, actor_id,
		actor_name, summary, data, created_at) VALUES ($1,$2,$3,'reading',$4,$5,$6,$7,$8,$9)`,
		uuid.NewString(), outcomeID, ws, string(actor.Kind), actor.ID, actor.Name, note, raw, evAt); err != nil {
		return protocol.OutcomeReading{}, fmt.Errorf("insert outcome event: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE outcomes SET updated_at = NOW() WHERE id = $1`, outcomeID); err != nil {
		return protocol.OutcomeReading{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.OutcomeReading{}, err
	}
	return protocol.OutcomeReading{ID: id, Value: value, Note: note, Source: source,
		MeasuredAt: formatTS(at), RecordedByName: actor.Name}, nil
}

// EditOutcomeReading changes or deletes a reading.
func (d *DB) EditOutcomeReading(ctx context.Context, outcomeID, readingID string, value *float64, note *string, at *time.Time, del bool) error {
	if del {
		tag, err := d.pool.Exec(ctx, `DELETE FROM outcome_measurements WHERE id = $1 AND outcome_id = $2`, readingID, outcomeID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return nil
	}
	if value != nil && (math.IsNaN(*value) || math.IsInf(*value, 0)) {
		return outcomeInvalid("value must be a number")
	}
	if note != nil {
		trimmed := truncateUTF8(strings.TrimSpace(*note), 2000)
		note = &trimmed
	}
	tag, err := d.pool.Exec(ctx, `UPDATE outcome_measurements SET value = COALESCE($3, value), note = COALESCE($4, note),
		measured_at = COALESCE($5, measured_at) WHERE id = $1 AND outcome_id = $2`, readingID, outcomeID, value, note, at)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListOutcomeReadings returns every reading, oldest first (optionally since a time).
func (d *DB) ListOutcomeReadings(ctx context.Context, outcomeID string) ([]protocol.OutcomeReading, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, value, note, source, measured_at, recorded_by_name FROM outcome_measurements
		WHERE outcome_id = $1 ORDER BY measured_at ASC, created_at ASC`, outcomeID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.OutcomeReading{}
	for rows.Next() {
		var r protocol.OutcomeReading
		var at time.Time
		if err := rows.Scan(&r.ID, &r.Value, &r.Note, &r.Source, &at, &r.RecordedByName); err != nil {
			return nil, err
		}
		r.MeasuredAt = formatTS(at)
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListOutcomeEvents returns the activity, oldest first.
func (d *DB) ListOutcomeEvents(ctx context.Context, outcomeID string) ([]protocol.OutcomeEvent, error) {
	// The newest MaxOutcomeEvents, returned oldest first (a long-running hourly outcome has far
	// more; the oldest fall off, never the newest).
	rows, err := d.pool.Query(ctx, `SELECT id, kind, actor_kind, actor_id, actor_name, summary, data, created_at FROM (
		SELECT * FROM outcome_events WHERE outcome_id = $1 ORDER BY created_at DESC, id DESC LIMIT $2) e
		ORDER BY created_at ASC, id ASC`, outcomeID, MaxOutcomeEvents)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []protocol.OutcomeEvent{}
	for rows.Next() {
		var ev protocol.OutcomeEvent
		var actorKind string
		var data []byte
		var at time.Time
		if err := rows.Scan(&ev.ID, &ev.Kind, &actorKind, &ev.ActorID, &ev.ActorName, &ev.Summary, &data, &at); err != nil {
			return nil, err
		}
		ev.OutcomeID = outcomeID
		ev.ActorKind = protocol.IssueActorKind(actorKind)
		ev.CreatedAt = formatTS(at)
		if len(data) > 0 {
			_ = json.Unmarshal(data, &ev.Data)
		}
		// Events that point at a conversation carry it in data (started_from_chat, crew_started).
		ev.ThreadID, _ = ev.Data["threadId"].(string)
		ev.TurnID, _ = ev.Data["turnId"].(string)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// LinkOutcome links a thread or issue (via started|linked). Unlink removes it, with what the outcome has kept of the thread's cost.
func (d *DB) LinkOutcome(ctx context.Context, outcomeID, threadID, issueID, via string, unlink bool) error {
	if threadID == "" && issueID == "" {
		return outcomeInvalid("link a thread or an issue")
	}
	if via == "" {
		via = "linked"
	}
	if unlink {
		return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
			// First, so that what is being kept of this thread right now is there (keep_thread_usage).
			if err := lockThread(ctx, tx, threadID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `DELETE FROM outcome_links WHERE outcome_id = $1 AND
				(($2 <> '' AND thread_id = $2) OR ($3 <> '' AND issue_id = $3))`, outcomeID, threadID, issueID); err != nil {
				return err
			}
			// A thread that the plan names too still works for the outcome.
			_, err := tx.Exec(ctx, `DELETE FROM outcome_kept_usage WHERE outcome_id = $1 AND thread_id = $2
				AND NOT EXISTS (SELECT 1 FROM outcomes_of_thread($2) w WHERE w.outcome_id = $1)`, outcomeID, threadID)
			return err
		})
	}
	kind := "thread"
	if issueID != "" {
		kind = "issue"
	}
	_, err := d.pool.Exec(ctx, `INSERT INTO outcome_links (outcome_id, kind, thread_id, issue_id, via)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT DO NOTHING`, outcomeID, kind, nullableString(threadID), nullableString(issueID), via)
	return err
}

// SetOutcomeTaskMeta upserts each task's effect and cost estimate.
func (d *DB) SetOutcomeTaskMeta(ctx context.Context, outcomeID string, tasks []protocol.OutcomeTask, prune bool) error {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	keys := make([]string, 0, len(tasks))
	for _, t := range tasks {
		if err := validAmount(t.CostUSD); err != nil {
			return err
		}
		keys = append(keys, t.Key)
		if _, err := tx.Exec(ctx, `INSERT INTO outcome_tasks (outcome_id, step_key, effect, cost_usd) VALUES ($1,$2,$3,$4)
			ON CONFLICT (outcome_id, step_key) DO UPDATE SET effect = EXCLUDED.effect, cost_usd = EXCLUDED.cost_usd`,
			outcomeID, t.Key, strings.TrimSpace(t.Effect), t.CostUSD); err != nil {
			return err
		}
	}
	if prune {
		if _, err := tx.Exec(ctx, `DELETE FROM outcome_tasks WHERE outcome_id = $1 AND NOT (step_key = ANY($2))`, outcomeID, keys); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// OutcomesForThread returns every non-closed outcome a non-captain thread works for: ones it is
// linked to via outcome_links, or whose plan flow has a step on the thread or on an issue assigned
// to the thread. Empty slice when none.
func (d *DB) OutcomesForThread(ctx context.Context, threadID string) ([]string, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT o.id FROM outcomes o
		WHERE o.status NOT IN ('completed', 'stopped', 'dismissed')
			AND o.captain_id <> $1
			AND (
				EXISTS (SELECT 1 FROM outcome_links l WHERE l.outcome_id = o.id AND l.thread_id = $1)
				OR (o.flow_id IS NOT NULL AND EXISTS (
					SELECT 1 FROM flow_steps s WHERE s.flow_id = o.flow_id AND s.thread_id = $1
				))
				OR (o.flow_id IS NOT NULL AND EXISTS (
					SELECT 1 FROM flow_steps s JOIN issues i ON i.id = s.issue_id
					WHERE s.flow_id = o.flow_id AND i.assigned_thread_id = $1
				))
			)
		ORDER BY o.updated_at DESC`, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// FlowHasIssue reports whether any step of flowID is linked to issueID.
func (d *DB) FlowHasIssue(ctx context.Context, flowID, issueID string) (bool, error) {
	if strings.TrimSpace(flowID) == "" || strings.TrimSpace(issueID) == "" {
		return false, nil
	}
	var exists bool
	err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM flow_steps WHERE flow_id = $1 AND issue_id = $2)`,
		flowID, issueID).Scan(&exists)
	return exists, err
}

// OutcomeSpendThreads lists the threads whose turns count against the outcome: linked threads,
// the plan's step threads and issue assignees. The captain's own chat is not crew work.
func (d *DB) OutcomeSpendThreads(ctx context.Context, o protocol.Outcome) []string {
	seen := map[string]bool{}
	var ids []string
	for _, l := range o.Links {
		if l.Kind == "thread" && l.ID != "" && l.ID != o.CaptainID && !seen[l.ID] {
			seen[l.ID] = true
			ids = append(ids, l.ID)
		}
	}
	sort.Strings(ids)
	return ids
}

// OutcomeUsageRow is one turn_usage row since a time with its exact timestamp (no hour truncation).
type OutcomeUsageRow struct {
	ThreadID string
	ModelKey string
	// At is the exact timestamp u.created_at when the usage was recorded (TON-288).
	At       time.Time
	Counters protocol.UsageCounters
	CostUSD  float64
}

// OutcomeUsageSince reads turn_usage rows of the threads since `from` with exact timestamps and
// resolved model keys so zero-cost rows can be priced accurately and bucketed against exact
// cycle boundaries without hour truncation (TON-288). With them comes what the outcome has kept of work that is gone or no longer
// belongs to it (outcome_kept_usage).
func (d *DB) OutcomeUsageSince(ctx context.Context, outcomeID string, ids []string, from time.Time) ([]OutcomeUsageRow, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT u.thread_id,
			COALESCE(NULLIF(TRIM(t.model_key), ''), NULLIF(TRIM(u.model_key), ''), NULLIF(TRIM(th.model_key), ''), ''),
			u.created_at,
			u.input_tokens, u.output_tokens,
			u.cache_read_tokens, u.cache_write_tokens,
			u.cost_usd
		FROM turn_usage u
		JOIN turns t ON t.id = u.turn_id
		JOIN threads th ON th.id = u.thread_id
		WHERE u.thread_id = ANY($1) AND u.created_at >= $2
		UNION ALL
		SELECT k.thread_id, k.model_key, k.created_at, k.input_tokens, k.output_tokens, k.cache_read_tokens, k.cache_write_tokens, k.cost_usd
		FROM outcome_kept_usage k
		WHERE k.outcome_id = $3 AND k.created_at >= $2
			AND NOT EXISTS (SELECT 1 FROM turn_usage u WHERE u.id = k.usage_id AND u.thread_id = ANY($1))
		ORDER BY 3 ASC`, ids, from, outcomeID)
	if err != nil {
		return nil, fmt.Errorf("outcome usage: %w", err)
	}
	defer rows.Close()
	var out []OutcomeUsageRow
	for rows.Next() {
		var r OutcomeUsageRow
		if err := rows.Scan(&r.ThreadID, &r.ModelKey, &r.At, &r.Counters.Input, &r.Counters.Output,
			&r.Counters.CacheRead, &r.Counters.CacheWrite, &r.CostUSD); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
