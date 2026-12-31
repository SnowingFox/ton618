package db

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CloudSaveOutcome is how a save of a sandbox's work ended (cloud_sandboxes.save_outcome, TON-362).
type CloudSaveOutcome string

const (
	CloudSaveNoResult CloudSaveOutcome = ""         // it failed, could not run, or nobody knows: it may be tried again
	CloudSaveSaved    CloudSaveOutcome = "saved"    // there is a proof that everything is saved
	CloudSaveUnproven CloudSaveOutcome = "unproven" // it worked, but nothing proves that this is everything
	CloudSaveRefused  CloudSaveOutcome = "refused"  // something is not saved, and no other try changes that by itself
	CloudSaveWaits    CloudSaveOutcome = "waits"    // only the person can push it: no failure, and no other try changes that
	CloudSavePushed   CloudSaveOutcome = "pushed"   // only commits were pushed, at the end of a turn: no save of the work
)

// CloudSaveTries is how many regular saves the work of one use gets. save_tries counts on above it with the last saves
// before the end.
const CloudSaveTries = 3

// CloudSaveTime is how long a save keeps others out. The wait before the next last save is always longer, and only
// another last save has to respect it.
const CloudSaveTime = 3 * time.Minute

// BeginCloudSave reserves a save of the work of use, for the time it takes. Only one runs at a time, for all
// servers. last: the save before the end, which may begin until it has a result, and again when that was an old refusal.
// ok is false when there is none left, when another one runs, or when the sandbox changed since version (< 0 = any) or was used.
func (d *DB) BeginCloudSave(ctx context.Context, id string, version, use int64, last bool, takes time.Duration) (r CloudSandboxRow, ok bool, err error) {
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes s SET
			save_tries = GREATEST(CASE WHEN save_use = use_count THEN save_tries ELSE 0 END, CASE WHEN $3::boolean THEN $5 ELSE 0 END) + 1,
			save_outcome = '', save_use = use_count, save_until = clock_timestamp() + make_interval(secs => $4::float8),
			state_version = state_version + 1, updated_at = NOW()
		WHERE id = $1 AND use_count = $2 AND state = 'running' AND ($6::bigint < 0 OR state_version = $6) AND (save_use <> use_count OR (
			NOT COALESCE(save_until > clock_timestamp() AND ($3::boolean OR save_until <= clock_timestamp() + make_interval(secs => $4::float8)), FALSE)
			AND CASE WHEN $3::boolean THEN save_outcome = '' OR `+cloudRefusalOld+` ELSE save_outcome NOT IN ('refused', 'waits') AND (save_tries < $5 OR save_failed_at IS NULL) END))`,
		id, use, last, takes.Seconds(), CloudSaveTries, version)
	if err != nil {
		return r, false, fmt.Errorf("begin cloud save: %w", err)
	}
	r, err = d.GetCloudSandbox(ctx, id)
	return r, tag.RowsAffected() > 0, err
}

// CloudSaveResult is what came out of a save or push of the work of use Use.
type CloudSaveResult struct {
	Use      int64
	Outcome  CloudSaveOutcome
	Why      string         // for the person, when something is not saved or nothing proves that it is
	State    CloudSaveState // what is known about the work, with a Why
	Waits    bool           // Why is that only the person can push it: no alarm. Always so for CloudSaveWaits
	LeftOut  bool           // the save itself worked, and Why is what it left out: no reason for an alarm
	Complete bool           // nothing is left that exists only in the sandbox
	Pulls    []int          // of a full save: CloudSandboxRow.SavedPulls
	Wait     time.Duration  // before the next try
	// Of a full save. Until is CloudSandboxRow.SaveUntil of its BeginCloudSave. When that has moved, the work may have
	// changed during the save: it counts as a try without a result, and Again is the wait before the next one.
	Until *time.Time
	Again time.Duration
	Last  bool // a last save: it stays counted also when it worked, because it may have woken the sandbox
	Tried bool // no save began, but a person was told why: it counts as a try, and the wait for the next last save stays
}

// What CloudSaveState.Pushed says. "" = nothing is known, as after a server that didn't note it.
const (
	CloudPushedAll     = "all" // everything, as far as the checkout knows, except Files
	CloudPushedNot     = "not"
	CloudPushedUnknown = "unknown"
)

// CloudSaveState is what a save knows about work that it could not save, for the page to put into words (cloud_sandboxes.save_state).
type CloudSaveState struct {
	Error  string   `json:"error"` // the row's error that it belongs to
	Pushed string   `json:"pushed,omitempty"`
	Files  []string `json:"files,omitempty"`  // files that are never saved, at most protocol.MaxCloudFileNames
	Count  int      `json:"count,omitempty"`  // of all of them
	Reason string   `json:"reason,omitempty"` // why the work can't be saved
}

// Shortened has as many names as anybody gets, and the number of all.
func (s CloudSaveState) Shortened() CloudSaveState {
	s.Count = max(s.Count, len(s.Files))
	s.Files = s.Files[:min(len(s.Files), protocol.MaxCloudFileNames)]
	return s
}

// cloudSaveState is the state that belongs to the row's error, and {} without one.
const cloudSaveState = `CASE WHEN s.error <> '' AND s.save_state->>'error' = s.error THEN s.save_state ELSE '{}'::jsonb END`

// FinishCloudSave records r. It is the only place that writes how a save ended, and only a full save, which looked at
// everything, may bring a result other than "no result" (sandbox.saveOnce). A failure counts whatever happened since. Everything else counts only while nobody has used the
// sandbox since: an old result says nothing about new work. Once the end is permitted, no result changes anything.
func (d *DB) FinishCloudSave(ctx context.Context, id string, r CloudSaveResult) (CloudSandboxRow, error) {
	reason := "" // of a failure
	if r.Outcome == CloudSaveNoResult || r.Outcome == CloudSaveRefused || r.Outcome == CloudSaveWaits {
		switch reason = protocol.CloudStateNotPushed; {
		case r.LeftOut:
			reason = protocol.CloudStateLeftOut
		case r.Waits || r.Outcome == CloudSaveWaits:
			reason = protocol.CloudStateWaits
		}
	}
	settles, note := r.Complete || r.Outcome == CloudSaveUnproven, "" // what failed before works now
	if r.Outcome == CloudSaveUnproven {
		note = protocol.CloudStateUnproven
	}
	r.State = r.State.Shortened()
	r.State.Error = r.Why
	state, err := json.Marshal(r.State)
	if err != nil {
		return CloudSandboxRow{}, fmt.Errorf("finish cloud save: %w", err)
	}
	const late = `(use_count = $2 AND $9::timestamptz IS NOT NULL AND save_until IS DISTINCT FROM $9)`
	_, err = d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET
			save_state     = CASE WHEN $4 <> '' THEN $14::jsonb ELSE save_state END,
			save_failed_at = CASE WHEN $4 <> '' THEN COALESCE(save_failed_at, clock_timestamp()) WHEN $5::boolean AND use_count = $2 AND NOT `+late+` THEN NULL ELSE save_failed_at END,
			state_reason   = CASE WHEN $4 <> '' THEN $4 WHEN $5::boolean AND use_count = $2 AND NOT `+late+` THEN $8 ELSE state_reason END,
			error          = CASE WHEN $4 <> '' OR ($5::boolean AND use_count = $2 AND NOT `+late+`) THEN $6 ELSE error END,
			saved_at       = CASE WHEN $4 <> '' THEN saved_at ELSE clock_timestamp() END,
			save_tries     = CASE WHEN use_count = $2 AND $12::boolean THEN GREATEST(CASE WHEN save_use = $2 THEN save_tries ELSE 0 END, 1) WHEN use_count = $2 AND (($3 IN ('saved', 'unproven') AND NOT $10::boolean AND NOT `+late+`) OR save_use <> $2) THEN 0 ELSE save_tries END,
			save_outcome   = CASE WHEN use_count = $2 AND $3 <> 'pushed' THEN CASE WHEN `+late+` THEN '' ELSE $3 END WHEN use_count = $2 AND save_use <> $2 THEN '' ELSE save_outcome END,
			save_until     = CASE WHEN use_count = $2 AND $12::boolean AND save_use = $2 AND save_until > clock_timestamp() THEN save_until WHEN use_count = $2 THEN clock_timestamp() + make_interval(secs => CASE WHEN `+late+` THEN $11::float8 ELSE $7::float8 END) ELSE save_until END,
			saved_pulls    = CASE WHEN use_count = $2 AND $3 <> 'pushed' THEN COALESCE($13::int[], '{}') ELSE saved_pulls END,
			save_use       = CASE WHEN use_count = $2 THEN $2 ELSE save_use END,
			state_version = state_version + 1, updated_at = NOW()
		WHERE id = $1 AND state NOT IN ('killing', 'killed', 'failed') AND (use_count = $2 OR NOT $12::boolean)`,
		id, r.Use, string(r.Outcome), reason, settles, r.Why, r.Wait.Seconds(), note, r.Until, r.Last, r.Again.Seconds(), r.Tried, r.Pulls, string(state))
	if err != nil {
		return CloudSandboxRow{}, fmt.Errorf("finish cloud save: %w", err)
	}
	return d.GetCloudSandbox(ctx, id)
}

// SaveMayWork sets back that a save waits for its person: the Git host lets ton618 push by now, so the usual last save looks.
// The date and the warning stay.
func (d *DB) SaveMayWork(ctx context.Context, id string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET save_outcome = '', state_version = state_version + 1, updated_at = NOW()
		WHERE id = $1 AND save_outcome = 'waits' AND state NOT IN ('killing', 'killed', 'failed')`, id); err != nil {
		return fmt.Errorf("a cloud save may work now: %w", err)
	}
	return nil
}

// CloudWorkLeft records that a push at the end of the turn of use left something open, when the last save had found everything
// pushed. The problem, its number and its warning stay: the next save says what it is.
func (d *DB) CloudWorkLeft(ctx context.Context, id string, use int64, pushed string) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET save_state = jsonb_set(save_state, '{pushed}', to_jsonb($3::text)), state_version = state_version + 1, updated_at = NOW()
		WHERE id = $1 AND use_count = $2 AND error <> '' AND save_state->>'error' = error AND save_state->>'pushed' = 'all' AND state NOT IN ('killing', 'killed', 'failed')`, id, use, pushed)
	if err != nil {
		return fmt.Errorf("note that work is left in a sandbox: %w", err)
	}
	return nil
}

// DelayCloudSave postpones the last save, which could not even begin. That is no failed save: the date stays, and
// without a result nothing ends at it. woke: the sandbox was woken for it, so it counts as one.
func (d *DB) DelayCloudSave(ctx context.Context, id string, use int64, wait time.Duration, woke bool) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET
			save_tries = CASE WHEN $4::boolean THEN GREATEST(CASE WHEN save_use = use_count THEN save_tries ELSE 0 END, $5) + 1
				WHEN save_use = use_count THEN save_tries ELSE 0 END,
			save_outcome = '', save_use = use_count,
			save_until = clock_timestamp() + make_interval(secs => $3::float8), state_version = state_version + 1, updated_at = NOW()
		WHERE id = $1 AND use_count = $2 AND state NOT IN ('killing', 'killed', 'failed')`, id, use, wait.Seconds(), woke, CloudSaveTries)
	if err != nil {
		return fmt.Errorf("delay cloud save: %w", err)
	}
	return nil
}

// CloudFailedSaveDays is on how many different days a save of the last use's work failed for exactly this reason.
func (d *DB) CloudFailedSaveDays(ctx context.Context, id, why string) (days int, err error) {
	err = d.pool.QueryRow(ctx, `SELECT COUNT(DISTINCT (e.at AT TIME ZONE 'UTC')::date) FROM cloud_sandbox_events e JOIN cloud_sandboxes s ON s.id = e.sandbox_id
		WHERE e.sandbox_id = $1 AND e.type = $2 AND e.at >= s.last_used_at AND e.data->>'error' = $3`, id, protocol.CloudEventWIPFailed, why).Scan(&days)
	if err != nil {
		return 0, fmt.Errorf("count the days of a failed cloud save: %w", err)
	}
	return days, nil
}

// CloudWarnTime is how long before its date a person is warned about files that a save left out, and how long after a
// warning the disk stays at least. Before that a quiet line names the files.
const CloudWarnTime = 72 * time.Hour

// CloudPersonWarned records that the person was warned, for the first time, about the unsaved work they saw. It is false
// when that no longer holds: it is settled, something ran since, or it was only a quiet line.
func (d *DB) CloudPersonWarned(ctx context.Context, seen CloudDiskUse) (bool, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes s SET warned_at = COALESCE(warned_at, clock_timestamp()), state_version = state_version + 1, updated_at = NOW()
		WHERE id = $1 AND use_count = $2 AND $3 > 0 AND `+cloudSaveFailure+` = $3 AND state NOT IN ('killing', 'killed', 'failed')
			AND (state_reason <> $4 OR `+cloudDate+` <= clock_timestamp() + make_interval(secs => $5::float8))`,
		seen.ID, seen.Use, seen.Failure, protocol.CloudStateLeftOut, CloudWarnTime.Seconds())
	if err != nil {
		return false, fmt.Errorf("record cloud warning: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}
