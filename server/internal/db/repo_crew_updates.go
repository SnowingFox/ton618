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

// CrewUpdate is a crew update its captain's thread does not have yet (table crew_updates).
type CrewUpdate struct {
	ID       string
	Seq      int64  // the order of updates, over all servers
	BotID    string // the thread it is for
	ThreadID string // the crew thread it is about
	Status   string
	Summary  string
}

// PutCrewUpdate stores an update and returns its Seq.
func (d *DB) PutCrewUpdate(ctx context.Context, u CrewUpdate) (seq int64, err error) {
	if err := d.pool.QueryRow(ctx, `INSERT INTO crew_updates (id, bot_id, thread_id, status, summary) VALUES ($1, $2, $3, $4, $5) RETURNING seq`,
		u.ID, u.BotID, u.ThreadID, u.Status, u.Summary).Scan(&seq); err != nil {
		return 0, fmt.Errorf("store crew update: %w", err)
	}
	return seq, nil
}

// CrewUpdatesLeft returns those of ids that nobody has delivered yet.
func (d *DB) CrewUpdatesLeft(ctx context.Context, ids []string) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT id FROM crew_updates WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, fmt.Errorf("read crew updates: %w", err)
	}
	left, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, fmt.Errorf("read crew updates: %w", err)
	}
	return left, nil
}

// deleteCrewUpdates removes updates, and the older ones about the same crew threads: the newest one says
// it all. It returns how many of $1 were still there.
const deleteCrewUpdates = `WITH mine AS (DELETE FROM crew_updates WHERE id = ANY($1) RETURNING bot_id, thread_id, seq),
	older AS (DELETE FROM crew_updates o USING mine m WHERE o.bot_id = m.bot_id AND o.thread_id = m.thread_id AND o.seq < m.seq)
	SELECT COUNT(*) FROM mine`

// DropCrewUpdates removes updates that their captain has from a running turn, or will never get.
func (d *DB) DropCrewUpdates(ctx context.Context, ids []string) error {
	var n int
	if err := d.pool.QueryRow(ctx, deleteCrewUpdates, ids).Scan(&n); err != nil {
		return fmt.Errorf("drop crew updates: %w", err)
	}
	return nil
}

// settleCrewUpdates removes the updates a message delivers, in the transaction that stores it or
// creates its turn. When one of them is gone already, nothing happens: ErrCrewUpdateGone.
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
	var n int
	if err := tx.QueryRow(ctx, deleteCrewUpdates, ids).Scan(&n); err != nil {
		return fmt.Errorf("settle crew updates: %w", err)
	}
	if n != len(ids) {
		return ErrCrewUpdateGone
	}
	return nil
}

// TakeLeftCrewUpdates hands over updates no server has delivered for age: the one that had them
// stopped, or could not. Each goes to one caller. After giveUp nobody wants them: they are removed.
func (d *DB) TakeLeftCrewUpdates(ctx context.Context, age, giveUp time.Duration) ([]CrewUpdate, error) {
	if _, err := d.pool.Exec(ctx, `DELETE FROM crew_updates WHERE created_at < clock_timestamp() - make_interval(secs => $1)`, giveUp.Seconds()); err != nil {
		return nil, fmt.Errorf("remove old crew updates: %w", err)
	}
	rows, err := d.pool.Query(ctx, `UPDATE crew_updates SET taken_at = clock_timestamp() WHERE taken_at < clock_timestamp() - make_interval(secs => $1)
		RETURNING id, seq, bot_id, thread_id, status, summary`, age.Seconds())
	if err != nil {
		return nil, fmt.Errorf("take crew updates: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[CrewUpdate])
	if err != nil {
		return nil, fmt.Errorf("take crew updates: %w", err)
	}
	return out, nil
}
