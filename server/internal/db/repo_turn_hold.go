package db

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrTurnsHeld: an operator holds new turns while an update is installed (TON-386). Nothing was
// created; the message can wait in the thread's queue.
var ErrTurnsHeld = errors.New("new turns are held while an update is installed")

// ErrQueuedMessageGone: a queued message was already sent or withdrawn, so no turn was created.
var ErrQueuedMessageGone = errors.New("the queued message was already sent or withdrawn")

// ErrThreadBusy: another turn of the thread still runs, on this server or another one, so its queued
// messages stay in the queue.
var ErrThreadBusy = errors.New("another turn of this thread is still running")

// ErrTurnHoldInput: turn_hold_start refused what it was given (its length, no name).
var ErrTurnHoldInput = errors.New("invalid hold")

// How a hold ended (turn_hold.ended_reason).
const (
	TurnHoldResumed = "resumed"
	TurnHoldExpired = "expired"
)

// TurnHold is the hold on new turns, as the database sees it now. Its rules are the turn_hold_*
// functions of migration 096, which a deploy script calls too.
type TurnHold struct {
	Active      bool
	StartedAt   *time.Time
	StartedBy   string // a user id, or what a script calls itself
	Reason      string
	HeldUntil   *time.Time
	EndedAt     *time.Time
	EndedBy     string
	EndedReason string
}

// TurnHoldStatus is the hold with what it waits for and what waits for it.
type TurnHoldStatus struct {
	TurnHold
	// Ready: the server can be stopped. No turn runs, every crew update is stored, no sandbox starts.
	Ready bool
	// RunningTurns: a turn counts until its crew update is stored.
	RunningTurns int
	// AwaitingPerson: how many of them wait for an answer or an approval, so have no end of their own.
	AwaitingPerson int
	// UnsavedUpdates: crew updates that are only in the asked server's memory, because they can't be stored
	// now. Their turns count as running.
	UnsavedUpdates int
	// StartingSandboxes: provider calls under way that start or wake one.
	StartingSandboxes int
	WaitingMessages   int
	WaitingThreads    int
}

func (d *DB) GetTurnHold(ctx context.Context) (TurnHold, error) {
	var h TurnHold
	err := d.pool.QueryRow(ctx, `SELECT turn_hold_on(h), started_at, started_by, reason, held_until, ended_at, ended_by, ended_reason FROM turn_hold h WHERE id`).
		Scan(&h.Active, &h.StartedAt, &h.StartedBy, &h.Reason, &h.HeldUntil, &h.EndedAt, &h.EndedBy, &h.EndedReason)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return TurnHold{}, fmt.Errorf("read turn hold: %w", err)
	}
	return h, nil
}

// TurnHoldStatus reads the hold and its counts.
func (d *DB) TurnHoldStatus(ctx context.Context) (TurnHoldStatus, error) {
	return d.turnHoldStatus(ctx, `turn_hold_status`)
}

// StartTurnHold holds new turns for a number of minutes (0 = the default). A hold that is on stays as
// it is. No turn can appear on any server after it returned.
func (d *DB) StartTurnHold(ctx context.Context, by string, minutes int) (TurnHoldStatus, error) {
	return d.turnHoldStatus(ctx, `turn_hold_start($1, $2)`, by, holdMinutes(minutes))
}

// ChangeTurnHoldEnd is StartTurnHold that also moves the end of a hold that is on.
func (d *DB) ChangeTurnHoldEnd(ctx context.Context, by string, minutes int) (TurnHoldStatus, error) {
	return d.turnHoldStatus(ctx, `turn_hold_start($1, $2, change_end => TRUE)`, by, holdMinutes(minutes))
}

// EndTurnHold ends the hold. Without one it changes nothing.
func (d *DB) EndTurnHold(ctx context.Context, by string) (TurnHoldStatus, error) {
	return d.turnHoldStatus(ctx, `turn_hold_end($1)`, by)
}

// ExpireTurnHold closes a hold whose time is over.
func (d *DB) ExpireTurnHold(ctx context.Context) (TurnHoldStatus, error) {
	return d.turnHoldStatus(ctx, `turn_hold_expire()`)
}

func holdMinutes(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}

func (d *DB) turnHoldStatus(ctx context.Context, from string, args ...any) (TurnHoldStatus, error) {
	var s TurnHoldStatus
	err := d.pool.QueryRow(ctx, `SELECT active, ready, started_at, started_by, reason, held_until, ended_at, ended_by, ended_reason,
		running_turns, awaiting_person, starting_sandboxes, waiting_messages, waiting_threads FROM `+from, args...).
		Scan(&s.Active, &s.Ready, &s.StartedAt, &s.StartedBy, &s.Reason, &s.HeldUntil, &s.EndedAt, &s.EndedBy, &s.EndedReason,
			&s.RunningTurns, &s.AwaitingPerson, &s.StartingSandboxes, &s.WaitingMessages, &s.WaitingThreads)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "22023" {
		return TurnHoldStatus{}, fmt.Errorf("%w: %s", ErrTurnHoldInput, pgErr.Message)
	}
	if err != nil {
		return TurnHoldStatus{}, fmt.Errorf("turn hold: %w", err)
	}
	return s, nil
}

// TurnHoldChange is one entry of the hold's log.
type TurnHoldChange struct {
	At           time.Time
	Action       string // hold | change_end | resume | expired
	By           string // a user id, what a script calls itself, or "" (expired)
	Reason       string
	HeldUntil    *time.Time
	RunningTurns int
}

// TakeTurnHoldChanges returns the changes no server has reported yet, each to one caller.
func (d *DB) TakeTurnHoldChanges(ctx context.Context) ([]TurnHoldChange, error) {
	rows, err := d.pool.Query(ctx, `UPDATE turn_hold_log SET reported_at = clock_timestamp() WHERE reported_at IS NULL
		RETURNING at, action, by_whom, reason, held_until, running_turns`)
	if err != nil {
		return nil, fmt.Errorf("read turn hold log: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[TurnHoldChange])
	if err != nil {
		return nil, fmt.Errorf("read turn hold log: %w", err)
	}
	slices.SortFunc(out, func(a, b TurnHoldChange) int { return a.At.Compare(b.At) })
	return out, nil
}

// refuseWhileHeld is the first statement of every transaction that creates a turn, or starts or wakes a
// sandbox for anything but a turn. The shared lock makes turn_hold_start wait for it.
func refuseWhileHeld(ctx context.Context, tx pgx.Tx) error {
	var held bool
	err := tx.QueryRow(ctx, `SELECT turn_hold_on(h) FROM turn_hold h WHERE id FOR SHARE`).Scan(&held)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read turn hold: %w", err)
	}
	if held {
		return ErrTurnsHeld
	}
	return nil
}

// refuseBusyThread keeps a thread's queue to one turn at a time over all servers. The caller holds
// the thread's row. Only its latest turn can be running: an older row that says so was left behind.
func refuseBusyThread(ctx context.Context, tx pgx.Tx, threadID string) error {
	var running bool
	err := tx.QueryRow(ctx, `SELECT status IN ('queued', 'running') FROM turns WHERE thread_id = $1 ORDER BY turn_index DESC, created_at DESC LIMIT 1`, threadID).Scan(&running)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read latest turn: %w", err)
	}
	if running {
		return ErrThreadBusy
	}
	return nil
}

// takeQueuedMessages removes the messages turnID is made of. An automation run or a timer among them
// is linked to that turn here, so neither can fire a second time.
func takeQueuedMessages(ctx context.Context, tx pgx.Tx, threadID, turnID string, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	runs, wakeups, n, err := deleteQueued(ctx, tx, `thread_id = $1 AND id = ANY($2) AND after_cut = '' AND start_error = ''`, threadID, ids)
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
	return QueuedRun(slices.DeleteFunc(list, func(q protocol.QueuedMessage) bool { return q.StartError != "" || q.AfterCut != "" })), nil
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

// HoldQueuedMessages lets all waiting messages of a thread go before newer ones: the first may not start yet (TON-621).
func (d *DB) HoldQueuedMessages(ctx context.Context, threadID string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE thread_queued_messages SET held = TRUE WHERE thread_id = $1 AND NOT held AND start_error = '' AND after_cut = ''`, threadID); err != nil {
		return fmt.Errorf("hold queued messages: %w", err)
	}
	return nil
}

// ThreadMustWait reports whether a new turn on the thread has to be stored instead: turns are held,
// or messages from a hold still wait there and go first.
func (d *DB) ThreadMustWait(ctx context.Context, threadID string) (bool, error) {
	var wait bool
	err := d.pool.QueryRow(ctx, `SELECT COALESCE((SELECT turn_hold_on(h) FROM turn_hold h WHERE id), FALSE)
		OR EXISTS (SELECT 1 FROM thread_queued_messages WHERE thread_id = $1 AND held AND after_cut = '')`, threadID).Scan(&wait)
	if err != nil {
		return false, fmt.Errorf("read turn hold: %w", err)
	}
	return wait, nil
}

// FindQueuedMessage says what became of a message that was queued: it still waits, or the turn it is
// part of ("" = it was withdrawn or dropped).
func (d *DB) FindQueuedMessage(ctx context.Context, threadID, id string) (waiting bool, turnID string, err error) {
	err = d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM thread_queued_messages WHERE thread_id = $1 AND id = $2),
		COALESCE((SELECT id FROM turns WHERE thread_id = $1 AND queued_ids @> ARRAY[$2::text] LIMIT 1), '')`, threadID, id).Scan(&waiting, &turnID)
	if err != nil {
		return false, "", fmt.Errorf("find queued message: %w", err)
	}
	return waiting, turnID, nil
}

// ClaimQueueSweep reports whether the caller may start waiting threads now: one server per every.
func (d *DB) ClaimQueueSweep(ctx context.Context, every time.Duration) (bool, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE queue_sweep SET at = clock_timestamp() WHERE id AND at <= clock_timestamp() - make_interval(secs => $1)`, every.Seconds())
	if err != nil {
		return false, fmt.Errorf("claim queue sweep: %w", err)
	}
	return tag.RowsAffected() == 1, nil
}
