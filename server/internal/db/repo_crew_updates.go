package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrCrewUpdateGone: an update in the message was delivered already, by another server for example.
var ErrCrewUpdateGone = errors.New("the crew update was already delivered")

// CrewUpdate is how a crew turn ended, for its captain (table crew_updates).
type CrewUpdate struct {
	TurnID    string
	TurnIndex int    // updates about one crew thread are ordered by it
	BotID     string // the thread it is for
	ThreadID  string // the crew thread it is about
	Status    string
	Summary   string
}

// PutCrewUpdate stores the update of a turn, once per turn: saving it again changes nothing. pending is
// false when there is nothing to deliver: its captain has it already or has a newer one, or the turn is
// gone.
func (d *DB) PutCrewUpdate(ctx context.Context, u CrewUpdate) (pending bool, err error) {
	if _, err := d.pool.Exec(ctx, `INSERT INTO crew_updates (turn_id, turn_index, bot_id, thread_id, status, summary, settled_at)
		SELECT id, $2, $3, $4, $5, $6, CASE WHEN EXISTS (
			SELECT 1 FROM crew_updates n WHERE n.bot_id = $3 AND n.thread_id = $4 AND n.turn_index > $2) THEN clock_timestamp() END
		FROM turns WHERE id = $1 ON CONFLICT (turn_id) DO NOTHING`,
		u.TurnID, u.TurnIndex, u.BotID, u.ThreadID, u.Status, u.Summary); err != nil {
		return false, fmt.Errorf("store crew update: %w", err)
	}
	left, err := d.CrewUpdatesLeft(ctx, []string{u.TurnID})
	return len(left) == 1, err
}

// CrewUpdatesLeft returns those of the turns whose update nobody has delivered yet.
func (d *DB) CrewUpdatesLeft(ctx context.Context, turnIDs []string) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT turn_id FROM crew_updates WHERE turn_id = ANY($1) AND settled_at IS NULL`, turnIDs)
	if err != nil {
		return nil, fmt.Errorf("read crew updates: %w", err)
	}
	left, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("read crew updates: %w", err)
	}
	return left, nil
}

// settleUpdates settles the updates of $1 and those of older turns of the same crew threads: the newest one
// says it all. It returns how many of $1 were still pending.
const settleUpdates = `WITH mine AS (UPDATE crew_updates SET settled_at = clock_timestamp()
		WHERE turn_id = ANY($1) AND settled_at IS NULL RETURNING bot_id, thread_id, turn_index),
	older AS (UPDATE crew_updates o SET settled_at = clock_timestamp() FROM mine m
		WHERE o.bot_id = m.bot_id AND o.thread_id = m.thread_id AND o.turn_index < m.turn_index AND o.settled_at IS NULL)
	SELECT COUNT(*) FROM mine`

// SettleCrewUpdates settles updates that their captain has from a running turn, or will never get.
func (d *DB) SettleCrewUpdates(ctx context.Context, turnIDs []string) error {
	var n int
	if err := d.pool.QueryRow(ctx, settleUpdates, turnIDs).Scan(&n); err != nil {
		return fmt.Errorf("settle crew updates: %w", err)
	}
	return nil
}

// settleCrewUpdates settles the updates a message delivers, in the transaction that stores it or
// creates its turn. When one of them is settled already, nothing happens: ErrCrewUpdateGone.
func settleCrewUpdates(ctx context.Context, tx pgx.Tx, src *protocol.MessageSource) error {
	if src == nil {
		return nil
	}
	var ids []string
	for _, item := range src.Items {
		if item.UpdateID != "" {
			ids = append(ids, item.UpdateID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	if src.Kind == protocol.MessageSourcePullRequest {
		return settlePullFacts(ctx, tx, ids)
	}
	var n int
	if err := tx.QueryRow(ctx, settleUpdates, ids).Scan(&n); err != nil {
		return fmt.Errorf("settle crew updates: %w", err)
	}
	if n != len(ids) {
		return ErrCrewUpdateGone
	}
	return nil
}

// TakeLeftCrewUpdates hands over updates no server has delivered for age: the one that had them
// stopped, or could not. Each goes to one caller. After giveUp all rows go.
func (d *DB) TakeLeftCrewUpdates(ctx context.Context, age, giveUp time.Duration) ([]CrewUpdate, error) {
	if _, err := d.pool.Exec(ctx, `DELETE FROM crew_updates WHERE created_at < clock_timestamp() - make_interval(secs => $1)`, giveUp.Seconds()); err != nil {
		return nil, fmt.Errorf("remove old crew updates: %w", err)
	}
	rows, err := d.pool.Query(ctx, `UPDATE crew_updates SET taken_at = clock_timestamp()
		WHERE settled_at IS NULL AND taken_at < clock_timestamp() - make_interval(secs => $1)
		RETURNING turn_id, turn_index, bot_id, thread_id, status, summary`, age.Seconds())
	if err != nil {
		return nil, fmt.Errorf("take crew updates: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[CrewUpdate])
	if err != nil {
		return nil, fmt.Errorf("take crew updates: %w", err)
	}
	return out, nil
}

// SetThreadStatusAfter sets a thread's status after turnID, unless a later turn has started there.
func (d *DB) SetThreadStatusAfter(ctx context.Context, threadID, turnID string, status protocol.ThreadStatus) error {
	if _, err := d.pool.Exec(ctx, `UPDATE threads SET status = $3, updated_at = NOW() WHERE id = $1 AND last_turn_id = $2`, threadID, turnID, string(status)); err != nil {
		return fmt.Errorf("set thread status: %w", err)
	}
	return nil
}
