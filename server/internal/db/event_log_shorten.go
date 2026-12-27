package db

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// eventLogLockID: one server at a time shortens the logs of a database, also while an old one still drains.
const eventLogLockID int64 = 618000562

// ShortenedLogs is what one round took out of the event log. Kept counts turns that stay because their blocks differ.
type ShortenedLogs struct {
	Turns, Kept int
	Pieces      int64
	Unfinished  bool // out of time, or a turn was locked: the next round goes on
}

// ShortenEventLogs takes the pieces of answers out of the log of every turn that ended before that time and whose blocks hold
// the same (TON-562). It works at most a third of the time, waits while the database is busy, and stops when its time is over.
// ran is false when another server is at it.
func (d *DB) ShortenEventLogs(ctx context.Context, before time.Time, atMost time.Duration) (out ShortenedLogs, ran bool, err error) {
	ran, lockErr := d.asOnlyServer(ctx, eventLogLockID, func(ctx context.Context) {
		var threads [][2]string
		if threads, err = d.ThreadsWithEndedTurns(ctx, before); err != nil {
			return
		}
		until := time.Now().Add(atMost)
	thread:
		for _, th := range threads {
			var turns []loggedTurn
			if turns, err = d.turnsToShorten(ctx, th[0], before); err != nil {
				return
			}
			for _, turn := range turns {
				for d.busy() && time.Now().Before(until) {
					if err = sleepContext(ctx, time.Second); err != nil {
						return
					}
				}
				if time.Now().After(until) {
					out.Unfinished = true
					return
				}
				began := time.Now()
				pieces, turnErr := d.shortenTurn(ctx, th[0], turn, before)
				switch {
				case ctx.Err() != nil:
					err = ctx.Err()
					return
				case turnErr != nil: // Such as a lock that somebody holds. Later turns wait too: the mark must not pass this one.
					log.Printf("event log: turn %s: %s", turn.id, errkind.Of(turnErr))
					out.Unfinished = true
					continue thread
				case pieces == 0:
					out.Kept++
				default:
					out.Turns, out.Pieces = out.Turns+1, out.Pieces+pieces
				}
				if err = sleepContext(ctx, max(10*time.Millisecond, 2*time.Since(began))); err != nil { // at most a third of the time
					return
				}
			}
		}
	})
	if err == nil {
		err = lockErr
	}
	return out, ran, err
}

// busy: more than half of the server's database connections are in use.
func (d *DB) busy() bool {
	stat := d.pool.Stat()
	return 2*stat.AcquiredConns() > stat.MaxConns()
}

// loggedTurn is a turn and where its pieces lie in the log.
type loggedTurn struct {
	id       string
	from, to int64
}

// turnsToShorten finds the ended turns whose pieces come after everything that was taken out before. It reads the log only up
// to the first block of a turn that ended later.
func (d *DB) turnsToShorten(ctx context.Context, threadID string, before time.Time) ([]loggedTurn, error) {
	var from, to int64
	if err := d.pool.QueryRow(ctx, `
		SELECT events_shortened_through + 1, COALESCE((
			SELECT MIN(b.seq) FROM thread_blocks b JOIN turns u ON u.id = b.turn_id
			WHERE b.thread_id = $1 AND b.seq > 0 AND NOT (u.status IN ('completed', 'failed', 'cancelled') AND COALESCE(u.completed_at < $2, FALSE))
		), last_seq + 1) FROM threads WHERE id = $1`, threadID, before).Scan(&from, &to); err != nil {
		return nil, mapNotFound(err)
	}
	// With the numbers in it, PostgreSQL sees how little of the log this is.
	rows, err := d.pool.Query(ctx, `
		SELECT e.turn_id, MIN(e.seq), MAX(e.seq) FROM thread_events e
		WHERE e.thread_id = $1 AND e.seq >= $3 AND e.seq < $4 AND e.event_type IN ('text_delta', 'thinking_delta', 'tool_call_delta')
			AND e.turn_id IN (SELECT id FROM turns WHERE thread_id = $1 AND status IN ('completed', 'failed', 'cancelled') AND completed_at < $2)
		GROUP BY e.turn_id ORDER BY 2`, threadID, before, from, to)
	if err != nil {
		return nil, fmt.Errorf("look for turns in the event log: %w", err)
	}
	turns, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (t loggedTurn, err error) { return t, row.Scan(&t.id, &t.from, &t.to) })
	if err != nil {
		return nil, fmt.Errorf("look for turns in the event log: %w", err)
	}
	return turns, nil
}

// shortenTurn compares the turn with its blocks once more, now that nobody can change them, and takes exactly the pieces out
// that it compared. All of it happens or nothing. It returns 0 when the pieces have to stay.
func (d *DB) shortenTurn(ctx context.Context, threadID string, where loggedTurn, before time.Time) (pieces int64, err error) {
	err = pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		// Whoever writes to the thread meanwhile isn't kept waiting: these locks only stop a rewind, the end of the thread, and
		// a repair of this turn. Those lock in the same order.
		if _, err := tx.Exec(ctx, `SET LOCAL lock_timeout = '500ms'`); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `SELECT 1 FROM threads WHERE id = $1 FOR KEY SHARE`, threadID); err != nil {
			return err
		}
		turn := protocol.TurnRecord{ID: where.id, ThreadID: threadID}
		var completedAt *time.Time
		if err := tx.QueryRow(ctx, `SELECT status, error_code, completed_at, blocks_through_seq FROM turns WHERE id = $1 AND thread_id = $2 FOR NO KEY UPDATE`, turn.ID, threadID).
			Scan(&turn.Status, &turn.ErrorCode, &completedAt, &turn.BlocksThroughSeq); err != nil {
			return mapNotFound(err)
		}
		turn.CompletedAt = formatOptionalTS(completedAt)
		if !endedBefore(turn, before) {
			return nil
		}
		check := newTurnCheck(turn)
		if err := readTurnEvents(ctx, tx, threadID, where.from, where.to, map[string]*turnCheck{turn.ID: check}); err != nil {
			return err
		}
		blocks, err := listBlocksForTurns(ctx, tx, threadID, []string{turn.ID}, false)
		if err != nil {
			return err
		}
		inputs, err := storedInputs(ctx, tx, threadID, turn.ID)
		if err != nil {
			return err
		}
		stored := make(map[string]protocol.ChatBlock, len(blocks))
		for _, b := range blocks {
			stored[b.ID] = b
		}
		if len(check.pieces) == 0 || check.differs(stored, inputs) != "" {
			return nil
		}
		gone, err := tx.Exec(ctx, `DELETE FROM thread_events WHERE thread_id = $1 AND turn_id = $2 AND seq = ANY($3)`, threadID, turn.ID, check.pieces)
		if err != nil {
			return err
		}
		if gone.RowsAffected() != int64(len(check.pieces)) {
			return fmt.Errorf("%d of %d pieces", gone.RowsAffected(), len(check.pieces))
		}
		// Nobody may put the turn together from its events again, and a page that has seen less loads the chat again.
		if _, err := tx.Exec(ctx, `UPDATE turns SET blocks_through_seq = $2 WHERE id = $1`, turn.ID, blocksComplete); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE threads SET events_shortened_through = GREATEST(events_shortened_through, $2) WHERE id = $1`, threadID, check.pieces[len(check.pieces)-1]); err != nil {
			return err
		}
		pieces = gone.RowsAffected()
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("shorten the log of a turn: %w", err)
	}
	return pieces, nil
}
