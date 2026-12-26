package db

import (
	"context"
	"fmt"
)

// A save says what was in the sandbox at that moment. Programs go on after a wake, and an app writes when somebody uses
// its preview. Neither is a use, so the date stays, but the stored result says nothing about it (TON-451).

// cloudResultCounts: this result could permit the end. A refusal does so only when a save repeated it after the 72 hours
// of its warning. An earlier one is looked at again anyway (cloudRefusalOld).
const cloudResultCounts = `(save_outcome IN ('saved', 'waits') OR (save_outcome = 'refused' AND COALESCE(save_until >= warned_at + INTERVAL '72 hours', FALSE)))`

// cloudLookAgain sets the result of a save back, so that another save looks before the end, and takes the reservation from
// a save that runs now, so its result won't count. The warning stays: when the next save finds the same reason, it still
// counts, and another reason needs its own. Once there was a last save, the next one waits as after a failed one
// (sandbox.lastSaveWait), or a pause that never works would wake the sandbox again and again.
const cloudLookAgain = `save_outcome = CASE WHEN ` + cloudResultCounts + ` THEN '' ELSE save_outcome END,
	save_until = CASE WHEN ` + cloudResultCounts + ` AND save_tries > 3 THEN clock_timestamp() + CASE save_tries WHEN 4 THEN INTERVAL '15 minutes' WHEN 5 THEN INTERVAL '1 hour' WHEN 6 THEN INTERVAL '4 hours' ELSE INTERVAL '1 day' END
		WHEN ` + cloudSaveRuns + ` THEN save_until + INTERVAL '1 microsecond' ELSE save_until END`

// cloudSaveRuns: a save has its reservation (CloudSaveTime). A longer one is the wait for the next last save.
const cloudSaveRuns = `(save_until > clock_timestamp() AND save_until <= clock_timestamp() + INTERVAL '3 minutes')`

// LookAtCloudWorkAgain is cloudLookAgain for one sandbox that somebody is about to change without a use, or has changed.
func (d *DB) LookAtCloudWorkAgain(ctx context.Context, id string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET `+cloudLookAgain+`, state_version = state_version + 1, updated_at = NOW()
		WHERE id = $1 AND (`+cloudResultCounts+` OR `+cloudSaveRuns+`) AND state NOT IN ('killing', 'killed', 'failed')`, id); err != nil {
		return fmt.Errorf("look at cloud work again: %w", err)
	}
	return nil
}

// LookAgainAfterOlderServers does the same for sandboxes that a server before TON-451, or one that died, left with an old
// result. Only one that ton618 paused right after its save, and that slept since, keeps it. It runs at every start.
func (d *DB) LookAgainAfterOlderServers(ctx context.Context) (int64, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes s SET `+cloudLookAgain+`, state_version = state_version + 1, updated_at = NOW()
		WHERE s.state IN ('running', 'paused', 'pausing', 'resuming') AND s.use_count > 0 AND `+cloudResultCounts+` AND (s.state <> 'paused'
			OR NOT EXISTS (SELECT 1 FROM cloud_sandbox_events e WHERE e.sandbox_id = s.id AND e.type = 'paused' AND e.at BETWEEN s.save_until AND s.save_until + INTERVAL '2 minutes')
			OR EXISTS (SELECT 1 FROM cloud_sandbox_events e WHERE e.sandbox_id = s.id AND e.at > s.save_until AND (e.type IN ('resuming', 'resumed', 'pause_refused')
				OR (e.type = 'paused' AND (e.actor_kind IN ('user', 'provider') OR e.reason = 'max_run' OR (e.actor_kind = 'system' AND e.reason IN ('idle', 'kept')))))))`)
	if err != nil {
		return 0, fmt.Errorf("look at cloud work again after older servers: %w", err)
	}
	return tag.RowsAffected(), nil
}
