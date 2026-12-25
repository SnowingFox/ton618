package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// What copies of cloud disks may cost us in a day (TON-362). The save before an end is no copy, and none of this is about it.

// CloudCopyLimits bound the copies of one sandbox and of one service in the last 24 hours.
type CloudCopyLimits struct {
	Runs       int           // of a sandbox, also those that failed or were stopped
	Gap        time.Duration // from the end of one to the next, for a sandbox
	PerSandbox time.Duration
	PerService time.Duration
	// Longest is how long one copy may work, and Tail what the pause after it can take at most, also when its answer is lost.
	Longest, Tail time.Duration
}

// cloudCopyLeast is how long a copy has to be able to work: for less, no sandbox is started.
const cloudCopyLeast = time.Minute

// ErrCloudCopyLimit: a limit for copies is reached. Nothing has begun.
var ErrCloudCopyLimit = errors.New("the copies of this day are used up")

// cloudCopyDay: the run r counts for the last 24 hours.
const cloudCopyDay = `COALESCE(r.ended_at, r.began_at + make_interval(secs => r.seconds)) > clock_timestamp() - INTERVAL '24 hours'`

// cloudCopiesFree: the sandbox s may have another copy now, by its own limits. $%[1]d runs, $%[2]d gap, $%[3]d seconds that are
// left for a new one at most.
const cloudCopiesFree = `(SELECT COUNT(*) < $%[1]d AND COALESCE(SUM(r.seconds), 0) <= $%[3]d
	AND COALESCE(BOOL_AND(COALESCE(r.ended_at, r.began_at + make_interval(secs => r.seconds)) <= clock_timestamp() - make_interval(secs => $%[2]d)), TRUE)
	FROM cloud_copy_runs r WHERE r.sandbox_id = s.id AND ` + cloudCopyDay + `)`

// spent is how much of PerSandbox can be gone when a copy still makes sense.
func (l CloudCopyLimits) spent(of time.Duration) int64 {
	return int64((of - l.Tail - cloudCopyLeast) / time.Second)
}

// beginCloudCopyRun gives the copy that a wake is for its time, in the transaction of that wake. One transaction at a time counts
// for a service: the caller has its lock (lockCloudCopies), and that of the sandbox. working is how long the copy may work.
func beginCloudCopyRun(ctx context.Context, tx pgx.Tx, id, service string, l CloudCopyLimits) (working time.Duration, err error) {
	var free bool
	var mine, all int64
	if err := tx.QueryRow(ctx, `SELECT `+fmt.Sprintf(cloudCopiesFree, 2, 3, 4)+`,
			(SELECT COALESCE(SUM(r.seconds), 0) FROM cloud_copy_runs r WHERE r.sandbox_id = s.id AND `+cloudCopyDay+`),
			(SELECT COALESCE(SUM(r.seconds), 0) FROM cloud_copy_runs r WHERE r.service_id = $5 AND `+cloudCopyDay+`)
		FROM cloud_sandboxes s WHERE s.id = $1`, id, l.Runs, l.Gap.Seconds(), l.spent(l.PerSandbox), service).Scan(&free, &mine, &all); err != nil {
		return 0, err
	}
	takes := min(l.PerSandbox-time.Duration(mine)*time.Second, l.PerService-time.Duration(all)*time.Second, l.Longest+l.Tail)
	if !free || takes < l.Tail+cloudCopyLeast {
		return 0, ErrCloudCopyLimit
	}
	// The wake takes the claim op_seq + 1.
	_, err = tx.Exec(ctx, `INSERT INTO cloud_copy_runs (sandbox_id, op_seq, service_id, seconds) SELECT id, op_seq + 1, $2, $3 FROM cloud_sandboxes WHERE id = $1`, id, service, int64(takes/time.Second))
	return takes - l.Tail, err
}

func lockCloudCopies(ctx context.Context, tx pgx.Tx, service string) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:cloud_copies'), hashtext($1))`, service)
	return err
}

// EndCloudCopyRun notes what the copy under claim op took, once the provider has confirmed that the sandbox sleeps again. took 0: it
// never woke up, and the run is no run. Without such an answer the run stays open, and SettleCloudCopyRuns ends it.
func (d *DB) EndCloudCopyRun(ctx context.Context, id string, op int64, took time.Duration) error {
	var err error
	if seconds := int64((took + time.Second - 1) / time.Second); seconds <= 0 {
		_, err = d.pool.Exec(ctx, `DELETE FROM cloud_copy_runs WHERE sandbox_id = $1 AND op_seq = $2 AND ended_at IS NULL`, id, op)
	} else {
		_, err = d.pool.Exec(ctx, `WITH done AS (UPDATE cloud_copy_runs SET ended_at = clock_timestamp(), seconds = $3 WHERE sandbox_id = $1 AND op_seq = $2 AND ended_at IS NULL RETURNING sandbox_id, seconds)
			UPDATE cloud_sandboxes s SET copy_seconds = s.copy_seconds + done.seconds FROM done WHERE s.id = done.sandbox_id`, id, op, seconds)
	}
	if err != nil {
		return fmt.Errorf("note the time of a copy: %w", err)
	}
	return nil
}

// SettleCloudCopyRuns ends the runs that nobody has ended: their server is gone, or got no answer to the last pause. A run takes
// all the time it was given until something proves that it is over: its sandbox sleeps, its end is confirmed, somebody has taken
// it over, or that time has passed, because the provider's own timer ends it there. "killing" proves nothing, and a row that went
// with its workspace neither: the sandbox may still run. Then the run is what has passed since its start. It also forgets old runs.
func (d *DB) SettleCloudCopyRuns(ctx context.Context) error {
	if _, err := d.pool.Exec(ctx, `WITH done AS (UPDATE cloud_copy_runs r SET ended_at = LEAST(clock_timestamp(), r.began_at + make_interval(secs => r.seconds)), seconds = LEAST(r.seconds, CEIL(EXTRACT(EPOCH FROM clock_timestamp() - r.began_at)))
			WHERE r.ended_at IS NULL AND (r.began_at + make_interval(secs => r.seconds) <= clock_timestamp()
				OR EXISTS (SELECT 1 FROM cloud_sandboxes s WHERE s.id = r.sandbox_id AND (s.state IN ('paused', 'killed', 'failed') OR ABS(s.copy_op) <> r.op_seq)))
			RETURNING sandbox_id, seconds)
		UPDATE cloud_sandboxes s SET copy_seconds = s.copy_seconds + done.seconds FROM done WHERE s.id = done.sandbox_id`); err != nil {
		return fmt.Errorf("settle copies: %w", err)
	}
	if _, err := d.pool.Exec(ctx, `DELETE FROM cloud_copy_runs WHERE began_at < clock_timestamp() - INTERVAL '30 days'`); err != nil {
		return fmt.Errorf("forget old copies: %w", err)
	}
	return nil
}

// CloudCopyTime is what the copies of each service took in the last 24 hours, with those under way at their full time.
func (d *DB) CloudCopyTime(ctx context.Context) (map[string]time.Duration, error) {
	rows, err := d.pool.Query(ctx, `SELECT r.service_id, SUM(r.seconds) FROM cloud_copy_runs r WHERE `+cloudCopyDay+` GROUP BY 1`)
	if err != nil {
		return nil, fmt.Errorf("the time of copies: %w", err)
	}
	defer rows.Close()
	out := map[string]time.Duration{}
	for rows.Next() {
		var id string
		var seconds int64
		if err := rows.Scan(&id, &seconds); err != nil {
			return nil, fmt.Errorf("the time of copies: %w", err)
		}
		out[id] = time.Duration(seconds) * time.Second
	}
	return out, rows.Err()
}

// CloudCopiesUsedUp are the sandboxes at services that sleep and wait for a copy, and have used up their number or their time for
// the day. One that only waits for the gap is not among them.
func (d *DB) CloudCopiesUsedUp(ctx context.Context, services []string, l CloudCopyLimits) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT s.id FROM cloud_sandboxes s WHERE s.service_id = ANY($1) AND `+cloudCopyWanted+`
		AND NOT `+fmt.Sprintf(cloudCopiesFree, 2, 3, 4)+` ORDER BY s.id`, services, l.Runs, 0, l.spent(l.PerSandbox))
	if err != nil {
		return nil, fmt.Errorf("sandboxes without copies: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
