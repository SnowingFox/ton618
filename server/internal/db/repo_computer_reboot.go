package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ServerStart is what a server that starts knows.
type ServerStart struct {
	BootID string // which start of its computer this is, "" = not known
	GoOn   bool   // cut threads go on by themselves (the operator's choice)
}

// ReconcileAtStart ends the turns that no server runs any more, all but those of excludeThreadIDs, which older servers
// still drain. When the server's computer was restarted since its last server, no agent there is left. So their threads
// go on like after a planned stop, although nobody could write that down (TON-514).
func (d *DB) ReconcileAtStart(ctx context.Context, excludeThreadIDs []string, start ServerStart) (ReconcileStats, error) {
	scope := reconcileScopeAll
	if len(excludeThreadIDs) > 0 {
		scope = reconcileScopeExclude
	}
	return d.reconcileOrphanedActiveState(ctx, scope, excludeThreadIDs, nil, &start)
}

// endedByReboot returns the turns whose agents a restart of the server's own computer has ended, and lets their threads
// go on. It comes before the end of those turns is stored. Like goOnAs it leaves out a turn that a chat waits for, one
// that somebody stopped, and one whose agent had not begun. What was last worked on more than a day ago waits too.
func endedByReboot(ctx context.Context, tx pgx.Tx, excludeThreadIDs []string, start ServerStart) (ended []string, err error) {
	var last string
	err = tx.QueryRow(ctx, `UPDATE nodes n SET boot_id = $2 FROM (SELECT id, boot_id FROM nodes WHERE id = $1 FOR UPDATE) old WHERE n.id = old.id RETURNING old.boot_id`,
		DefaultLocalNodeID, start.BootID).Scan(&last)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("note the start of the computer: %w", err)
	}
	if last == "" || start.BootID == "" || last == start.BootID {
		return nil, nil // an agent may still live
	}
	// A Stop holds the thread's row as well: it is either seen here, or takes away afterwards what is written here.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM threads WHERE id IN (SELECT thread_id FROM turns WHERE status IN ('queued', 'running')) AND id <> ALL($1) ORDER BY id FOR NO KEY UPDATE`,
		append([]string{}, excludeThreadIDs...)); err != nil {
		return nil, fmt.Errorf("lock the threads before the restart: %w", err)
	}
	type cutTurn struct {
		ID, UserID, TargetID string
		Worked               bool
	}
	rows, err := tx.Query(ctx, `
		SELECT u.id, COALESCE(u.user_id, CASE WHEN u.caused_by IN ('', t.created_by_user_id) THEN t.created_by_user_id END, ''), g.id,
			EXISTS (SELECT 1 FROM thread_blocks b WHERE b.turn_id = u.id AND b.updated_at > clock_timestamp() - INTERVAL '1 day'
				AND (b.kind IN ('text', 'thinking', 'task', 'plan') OR (b.kind = 'tool_call' AND COALESCE(b.payload->>'toolName', '') <> ALL($3))))
			AND NOT EXISTS (SELECT 1 FROM thread_blocks b WHERE b.turn_id = u.id AND b.kind = 'steer'
				AND (b.payload->'source'->>'kind' = 'connector' OR COALESCE(b.payload->'source'->>'conversationId', '') <> ''))
		FROM turns u JOIN threads t ON t.id = u.thread_id JOIN execution_targets g ON g.id = t.target_id AND g.kind = 'local' AND g.node_id = $1
		WHERE u.status IN ('queued', 'running') AND u.thread_id <> ALL($2)`,
		DefaultLocalNodeID, append([]string{}, excludeThreadIDs...), []string{protocol.CarryoverToolName, protocol.RuntimeCLIToolName})
	if err != nil {
		return nil, fmt.Errorf("list the turns before the restart: %w", err)
	}
	cut, err := pgx.CollectRows(rows, pgx.RowToStructByPos[cutTurn])
	if err != nil {
		return nil, fmt.Errorf("list the turns before the restart: %w", err)
	}
	for _, u := range cut {
		ended = append(ended, u.ID)
		if start.GoOn && u.Worked {
			if err := letGoOn(ctx, tx, u.ID, GoOn{UserID: u.UserID, TargetID: u.TargetID}); err != nil {
				return nil, err
			}
		}
	}
	return ended, nil
}

// markOrphaned is markCut for turns whose server is gone. ended: their agents are gone too, but nobody saw how far they
// came. So the next agent there is told about the cut in any case.
func markOrphaned(ctx context.Context, tx pgx.Tx, turnIDs, ended []string) error {
	alive := slices.DeleteFunc(slices.Clone(turnIDs), func(id string) bool { return slices.Contains(ended, id) })
	if err := markCut(ctx, tx, alive, false); err != nil || len(ended) == 0 {
		return err
	}
	if err := markCut(ctx, tx, ended, true); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE threads SET warn_after_cut = TRUE WHERE id IN (SELECT thread_id FROM turns WHERE id = ANY($1))`, ended); err != nil {
		return fmt.Errorf("warn after a restart: %w", err)
	}
	return nil
}

// CutCrewTurn is a crew turn that was cut and whose thread did not go on.
type CutCrewTurn struct {
	TurnID, ThreadID string
	TurnIndex        int
}

// CutCrewLeft returns the crew turns that were cut at least age ago, and in whose thread nothing has run since, waits to
// go on by itself, or will start. Those that need no word any more are forgotten.
func (d *DB) CutCrewLeft(ctx context.Context, age time.Duration) ([]CutCrewTurn, error) {
	if _, err := d.pool.Exec(ctx, `DELETE FROM cut_crew_turns c USING turns u, threads t WHERE u.id = c.turn_id AND t.id = u.thread_id
		AND (t.archived OR t.last_turn_id IS DISTINCT FROM u.id)`); err != nil {
		return nil, fmt.Errorf("forget cut crew turns: %w", err)
	}
	rows, err := d.pool.Query(ctx, `
		SELECT u.id, t.id, u.turn_index FROM cut_crew_turns c JOIN turns u ON u.id = c.turn_id JOIN threads t ON t.id = u.thread_id
		WHERE c.cut_at <= clock_timestamp() - make_interval(secs => $1) AND NOT t.archived AND t.last_turn_id = u.id AND u.status NOT IN ('queued', 'running')
			AND NOT EXISTS (SELECT 1 FROM turns_to_continue g WHERE g.turn_id = u.id AND g.until > clock_timestamp())
			AND NOT EXISTS (SELECT 1 FROM thread_queued_messages q WHERE q.thread_id = t.id AND q.start_error = '' AND q.after_cut = '')
			AND NOT EXISTS (SELECT 1 FROM cloud_place_queue w WHERE w.turn_id = u.id)
		ORDER BY c.cut_at, t.id`, age.Seconds())
	if err != nil {
		return nil, fmt.Errorf("list cut crew turns: %w", err)
	}
	left, err := pgx.CollectRows(rows, pgx.RowToStructByPos[CutCrewTurn])
	if err != nil {
		return nil, fmt.Errorf("list cut crew turns: %w", err)
	}
	return left, nil
}

// CutCrewTold: the update about this cut turn is stored, or nobody wants one.
func (d *DB) CutCrewTold(ctx context.Context, turnID string) error {
	if _, err := d.pool.Exec(ctx, `DELETE FROM cut_crew_turns WHERE turn_id = $1`, turnID); err != nil {
		return fmt.Errorf("forget a cut crew turn: %w", err)
	}
	return nil
}
