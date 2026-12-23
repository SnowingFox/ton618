package db

import (
	"context"
	"fmt"
)

// A save says what was in the sandbox at that moment. Programs go on after a wake, and an app writes when somebody uses
// its preview. Neither is a use, so the date stays, but the stored result says nothing about it (TON-451).

// cloudLookAgain sets the result of a save back, so that another save looks before the end. The warning stays: when that
// save finds the same reason, it still counts, and another reason needs its own.
const cloudLookAgain = `save_outcome = CASE WHEN save_outcome IN ('saved', 'refused') THEN '' ELSE save_outcome END`

// LookAtCloudWorkAgain is cloudLookAgain for one sandbox that somebody is about to change without a use. A save that runs
// now loses its result too: its reservation moves.
func (d *DB) LookAtCloudWorkAgain(ctx context.Context, id string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET `+cloudLookAgain+`,
			save_until = CASE WHEN save_until > clock_timestamp() THEN save_until + INTERVAL '1 microsecond' ELSE save_until END,
			state_version = state_version + 1, updated_at = NOW()
		WHERE id = $1 AND (save_outcome IN ('saved', 'refused') OR save_until > clock_timestamp()) AND state NOT IN ('killing', 'killed', 'failed')`, id); err != nil {
		return fmt.Errorf("look at cloud work again: %w", err)
	}
	return nil
}

// LookAgainAfterOlderServers does the same for sandboxes that a server before TON-451 left with an old result: something
// woke them after the save, or somebody else than ton618 paused them. It runs at every start. The few that this version
// may leave that way get one more save.
func (d *DB) LookAgainAfterOlderServers(ctx context.Context) (int64, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes s SET `+cloudLookAgain+`, state_version = state_version + 1, updated_at = NOW()
		WHERE s.state IN ('running', 'paused', 'pausing', 'resuming') AND s.use_count > 0 AND s.save_outcome IN ('saved', 'refused') AND EXISTS (
			SELECT 1 FROM cloud_sandbox_events e WHERE e.sandbox_id = s.id AND e.at > COALESCE(s.save_until, '-infinity')
				AND (e.type = 'resuming' OR (e.type = 'paused' AND e.actor_kind IN ('user', 'provider'))))`)
	if err != nil {
		return 0, fmt.Errorf("look at cloud work again after older servers: %w", err)
	}
	return tag.RowsAffected(), nil
}
