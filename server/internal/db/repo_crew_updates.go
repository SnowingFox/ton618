package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrCrewUpdateGone: another server delivered the update.
var ErrCrewUpdateGone = errors.New("the crew update was already delivered")

// CrewUpdate is a crew update its captain's thread does not have yet (table crew_updates).
type CrewUpdate struct {
	ID       string
	BotID    string // the thread it is for
	ThreadID string // the crew thread it is about
	Status   string
	Summary  string
}

func (d *DB) PutCrewUpdate(ctx context.Context, u CrewUpdate) error {
	if _, err := d.pool.Exec(ctx, `INSERT INTO crew_updates (id, bot_id, thread_id, status, summary) VALUES ($1, $2, $3, $4, $5)`,
		u.ID, u.BotID, u.ThreadID, u.Status, u.Summary); err != nil {
		return fmt.Errorf("store crew update: %w", err)
	}
	return nil
}

// DropCrewUpdates removes updates their captain has, or will never get.
func (d *DB) DropCrewUpdates(ctx context.Context, ids []string) error {
	if _, err := d.pool.Exec(ctx, `DELETE FROM crew_updates WHERE id = ANY($1)`, ids); err != nil {
		return fmt.Errorf("drop crew updates: %w", err)
	}
	return nil
}

// settleCrewUpdates removes the updates a message delivers, in the transaction that stores it or
// creates its turn, so each arrives once.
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
	tag, err := tx.Exec(ctx, `DELETE FROM crew_updates WHERE id = ANY($1)`, ids)
	if err != nil {
		return fmt.Errorf("settle crew updates: %w", err)
	}
	if tag.RowsAffected() == 0 {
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
		RETURNING id, bot_id, thread_id, status, summary`, age.Seconds())
	if err != nil {
		return nil, fmt.Errorf("take crew updates: %w", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[CrewUpdate])
	if err != nil {
		return nil, fmt.Errorf("take crew updates: %w", err)
	}
	return out, nil
}
