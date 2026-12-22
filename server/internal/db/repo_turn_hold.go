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

// ErrTurnsHeld: an operator holds new turns while an update is installed (TON-386). Nothing was
// created; the message can wait in the thread's queue.
var ErrTurnsHeld = errors.New("new turns are held while an update is installed")

// ErrQueuedMessageGone: a queued message was already sent or withdrawn, so no turn was created.
var ErrQueuedMessageGone = errors.New("the queued message was already sent or withdrawn")

// How a hold ended (turn_hold.ended_reason).
const (
	TurnHoldResumed = "resumed"
	TurnHoldExpired = "expired"
)

// TurnHold is the operator's hold on new turns, as the database sees it now.
type TurnHold struct {
	Active      bool
	StartedAt   *time.Time
	StartedBy   string
	HeldUntil   *time.Time
	EndedAt     *time.Time
	EndedReason string
}

const turnHoldCols = `COALESCE(held_until > clock_timestamp() AND ended_at IS NULL, FALSE), started_at, started_by, held_until, ended_at, ended_reason`

func scanTurnHold(row pgx.Row) (TurnHold, error) {
	var h TurnHold
	err := row.Scan(&h.Active, &h.StartedAt, &h.StartedBy, &h.HeldUntil, &h.EndedAt, &h.EndedReason)
	return h, err
}

func (d *DB) GetTurnHold(ctx context.Context) (TurnHold, error) {
	h, err := scanTurnHold(d.pool.QueryRow(ctx, `SELECT `+turnHoldCols+` FROM turn_hold WHERE id`))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return TurnHold{}, fmt.Errorf("read turn hold: %w", err)
	}
	return h, nil
}

// StartTurnHold holds new turns for d from now, or changes the end of a hold that is on. Every turn
// creation that began before it has committed when it returns, so none can appear afterwards.
// Messages that already wait for a running turn wait for the hold too.
func (d *DB) StartTurnHold(ctx context.Context, by string, length time.Duration) (TurnHold, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return TurnHold{}, fmt.Errorf("begin turn hold: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	h, err := scanTurnHold(tx.QueryRow(ctx, `
		UPDATE turn_hold SET
			started_at = CASE WHEN held_until > clock_timestamp() AND ended_at IS NULL THEN started_at ELSE clock_timestamp() END,
			started_by = CASE WHEN held_until > clock_timestamp() AND ended_at IS NULL THEN started_by ELSE $1 END,
			held_until = clock_timestamp() + make_interval(secs => $2),
			ended_at = NULL, ended_reason = ''
		WHERE id RETURNING `+turnHoldCols, by, length.Seconds()))
	if err != nil {
		return TurnHold{}, fmt.Errorf("start turn hold: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE thread_queued_messages SET held = TRUE WHERE NOT held AND start_error = ''`); err != nil {
		return TurnHold{}, fmt.Errorf("hold queued messages: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return TurnHold{}, fmt.Errorf("commit turn hold: %w", err)
	}
	return h, nil
}

// EndTurnHold ends the hold. ended is false when none was on.
func (d *DB) EndTurnHold(ctx context.Context) (h TurnHold, ended bool, err error) {
	return d.closeTurnHold(ctx, TurnHoldResumed, `held_until > clock_timestamp()`)
}

// ExpireTurnHold closes a hold whose time is over. ended is true for one caller only, across all
// servers: that one reports it.
func (d *DB) ExpireTurnHold(ctx context.Context) (h TurnHold, ended bool, err error) {
	return d.closeTurnHold(ctx, TurnHoldExpired, `held_until <= clock_timestamp()`)
}

func (d *DB) closeTurnHold(ctx context.Context, reason, when string) (TurnHold, bool, error) {
	h, err := scanTurnHold(d.pool.QueryRow(ctx, `
		UPDATE turn_hold SET ended_at = clock_timestamp(), ended_reason = $1
		WHERE id AND ended_at IS NULL AND `+when+` RETURNING `+turnHoldCols, reason))
	if errors.Is(err, pgx.ErrNoRows) {
		h, err = d.GetTurnHold(ctx)
		return h, false, err
	}
	if err != nil {
		return TurnHold{}, false, fmt.Errorf("end turn hold: %w", err)
	}
	return h, true, nil
}

// refuseWhileHeld is the first statement of every transaction that creates a turn. The shared lock
// makes StartTurnHold wait for it.
func refuseWhileHeld(ctx context.Context, tx pgx.Tx) error {
	h, err := scanTurnHold(tx.QueryRow(ctx, `SELECT `+turnHoldCols+` FROM turn_hold WHERE id FOR SHARE`))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read turn hold: %w", err)
	}
	if h.Active {
		return ErrTurnsHeld
	}
	return nil
}

// CreateQueuedTurn creates the turn of queued messages and takes them out of the queue in one
// transaction: a crash leaves either the messages or the turn, never both and never neither.
func (d *DB) CreateQueuedTurn(ctx context.Context, turn protocol.TurnRecord, queuedIDs []string) (protocol.TurnRecord, error) {
	return d.createTurn(ctx, turn, queuedIDs)
}

// takeQueuedMessages removes the messages turnID is made of. An automation run or a timer among them
// is linked to that turn here, so neither can fire a second time.
func takeQueuedMessages(ctx context.Context, tx pgx.Tx, threadID, turnID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	runs, wakeups, n, err := deleteQueued(ctx, tx, `thread_id = $1 AND id = ANY($2)`, threadID, ids)
	if err != nil {
		return err
	}
	if n != len(ids) {
		return ErrQueuedMessageGone
	}
	if len(runs) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE automation_runs SET status = 'running', reason = '', turn_id = $2, started_at = COALESCE(started_at, NOW())
			WHERE id = ANY($1) AND status = 'queued'`, runs, turnID); err != nil {
			return fmt.Errorf("link automation run: %w", err)
		}
	}
	if len(wakeups) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE thread_wakeups SET status = 'fired', turn_id = $2, error = '', fired_at = NOW() WHERE id = ANY($1)`, wakeups, turnID); err != nil {
			return fmt.Errorf("link wake-up: %w", err)
		}
	}
	return nil
}

// dropQueued removes messages that will not run, and ends what they stood for with reason.
func dropQueued(ctx context.Context, tx pgx.Tx, runStatus, reason, where string, args ...any) (int, error) {
	runs, wakeups, n, err := deleteQueued(ctx, tx, where, args...)
	if err != nil {
		return 0, err
	}
	if len(runs) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE automation_runs SET status = $2, reason = $3, finished_at = NOW() WHERE id = ANY($1) AND status = 'queued'`, runs, runStatus, reason); err != nil {
			return 0, fmt.Errorf("end automation run: %w", err)
		}
	}
	if len(wakeups) > 0 {
		if _, err := tx.Exec(ctx, `UPDATE thread_wakeups SET status = 'failed', error = $2, fired_at = NOW() WHERE id = ANY($1) AND turn_id IS NULL`, wakeups, reason); err != nil {
			return 0, fmt.Errorf("end wake-up: %w", err)
		}
	}
	return n, nil
}

func deleteQueued(ctx context.Context, tx pgx.Tx, where string, args ...any) (runs, wakeups []string, n int, err error) {
	rows, err := tx.Query(ctx, `DELETE FROM thread_queued_messages WHERE `+where+`
		RETURNING COALESCE(source->>'runId', ''), COALESCE(source->>'wakeupId', '')`, args...)
	if err != nil {
		return nil, nil, 0, fmt.Errorf("take queued messages: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var run, wakeup string
		if err := rows.Scan(&run, &wakeup); err != nil {
			return nil, nil, 0, fmt.Errorf("scan queued message: %w", err)
		}
		n++
		if run != "" {
			runs = append(runs, run)
		}
		if wakeup != "" {
			wakeups = append(wakeups, wakeup)
		}
	}
	return runs, wakeups, n, rows.Err()
}

// NextQueuedRun returns the messages of a thread that become its next turn, without taking them.
func (d *DB) NextQueuedRun(ctx context.Context, threadID string) ([]protocol.QueuedMessage, error) {
	list, err := d.ListThreadQueuedMessages(ctx, threadID)
	if err != nil {
		return nil, err
	}
	return QueuedRun(slices.DeleteFunc(list, func(q protocol.QueuedMessage) bool { return q.StartError != "" })), nil
}

// DropQueuedMessages removes messages that can never start.
func (d *DB) DropQueuedMessages(ctx context.Context, threadID string, ids []string, reason string) error {
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		_, err := dropQueued(ctx, tx, "failed", reason, `thread_id = $1 AND id = ANY($2)`, threadID, ids)
		return err
	})
}

// SetQueuedStartError keeps messages that could not start, with the reason, out of the way of the rest.
func (d *DB) SetQueuedStartError(ctx context.Context, threadID string, ids []string, reason string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE thread_queued_messages SET start_error = $3, held = FALSE WHERE thread_id = $1 AND id = ANY($2)`, threadID, ids, reason); err != nil {
		return fmt.Errorf("mark queued message: %w", err)
	}
	return nil
}

// ThreadMustWait reports whether a new turn on the thread has to be stored instead: turns are held,
// or messages from a hold still wait there and go first.
func (d *DB) ThreadMustWait(ctx context.Context, threadID string) (bool, error) {
	var wait bool
	err := d.pool.QueryRow(ctx, `SELECT COALESCE((SELECT held_until > clock_timestamp() AND ended_at IS NULL FROM turn_hold WHERE id), FALSE)
		OR EXISTS (SELECT 1 FROM thread_queued_messages WHERE thread_id = $1 AND held)`, threadID).Scan(&wait)
	if err != nil {
		return false, fmt.Errorf("read turn hold: %w", err)
	}
	return wait, nil
}

// TurnHoldCounts is what a hold waits for and what waits for it.
type TurnHoldCounts struct {
	RunningTurns int
	// AwaitingPerson: how many of them wait for an answer or an approval, so have no end of their own.
	AwaitingPerson  int
	WaitingMessages int
	WaitingThreads  int
}

func (d *DB) CountTurnHold(ctx context.Context) (TurnHoldCounts, error) {
	var n TurnHoldCounts
	err := d.pool.QueryRow(ctx, `SELECT
		(SELECT COUNT(*) FROM turns WHERE status IN ('queued', 'running')),
		(SELECT COUNT(*) FROM turns u JOIN threads t ON t.id = u.thread_id WHERE u.status IN ('queued', 'running') AND t.status LIKE 'awaiting%'),
		(SELECT COUNT(*) FROM thread_queued_messages q JOIN threads t ON t.id = q.thread_id WHERE q.held AND NOT t.archived),
		(SELECT COUNT(DISTINCT q.thread_id) FROM thread_queued_messages q JOIN threads t ON t.id = q.thread_id WHERE q.held AND NOT t.archived)`).
		Scan(&n.RunningTurns, &n.AwaitingPerson, &n.WaitingMessages, &n.WaitingThreads)
	if err != nil {
		return TurnHoldCounts{}, fmt.Errorf("count held turns: %w", err)
	}
	return n, nil
}
