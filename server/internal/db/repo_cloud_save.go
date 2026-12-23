package db

import (
	"context"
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
	CloudSaveRefused  CloudSaveOutcome = "refused"  // something is not saved, because of the work itself
	CloudSavePushed   CloudSaveOutcome = "pushed"   // only commits were pushed, at the end of a turn: no save of the work
)

// CloudSaveTries is how many regular saves the work of one use gets. One last save before the end comes on top.
const CloudSaveTries = 3

// BeginCloudSave reserves a save of the work of use, for the time it takes. Only one runs at a time, for all
// servers. last: the save before the end, which may begin until it has a result. ok is false when there is
// none left, when another one runs, or when the sandbox changed since version (< 0 = any) or was used.
func (d *DB) BeginCloudSave(ctx context.Context, id string, version, use int64, last bool, takes time.Duration) (r CloudSandboxRow, ok bool, err error) {
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET
			save_tries = CASE WHEN save_use = use_count THEN save_tries ELSE 0 END + CASE WHEN $3::boolean THEN 0 ELSE 1 END,
			save_outcome = '', save_use = use_count, save_until = clock_timestamp() + make_interval(secs => $4::float8),
			state_version = state_version + 1, updated_at = NOW()
		WHERE id = $1 AND use_count = $2 AND state = 'running' AND ($6::bigint < 0 OR state_version = $6) AND (save_use <> use_count OR (
			NOT COALESCE(save_until > clock_timestamp(), FALSE)
			AND CASE WHEN $3::boolean THEN save_outcome = '' ELSE save_outcome <> 'refused' AND save_tries < $5 END))`,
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
	Why      string        // for the person, when something is not saved or nothing proves that it is
	LeftOut  bool          // the save itself worked, and Why is what it left out: no reason for an alarm
	Complete bool          // nothing is left that exists only in the sandbox
	Wait     time.Duration // before the next try
}

// FinishCloudSave records r. It is the only place that writes how a save ended, and only a full save, which looked at
// everything, may bring a result other than "no result" (sandbox.saveOnce). A failure counts whatever happened since. Everything else counts only while nobody has used the
// sandbox since: an old result says nothing about new work. Once the end is permitted, no result changes anything.
func (d *DB) FinishCloudSave(ctx context.Context, id string, r CloudSaveResult) (CloudSandboxRow, error) {
	reason := "" // of a failure
	if r.Outcome == CloudSaveNoResult || r.Outcome == CloudSaveRefused {
		if reason = protocol.CloudStateNotPushed; r.LeftOut {
			reason = protocol.CloudStateLeftOut
		}
	}
	settles, note := r.Complete || r.Outcome == CloudSaveUnproven, "" // what failed before works now
	if r.Outcome == CloudSaveUnproven {
		note = protocol.CloudStateUnproven
	}
	_, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET
			save_failed_at = CASE WHEN $4 <> '' THEN COALESCE(save_failed_at, clock_timestamp()) WHEN $5::boolean AND use_count = $2 THEN NULL ELSE save_failed_at END,
			state_reason   = CASE WHEN $4 <> '' THEN $4 WHEN $5::boolean AND use_count = $2 THEN $8 ELSE state_reason END,
			error          = CASE WHEN $4 <> '' OR ($5::boolean AND use_count = $2) THEN $6 ELSE error END,
			saved_at       = CASE WHEN $4 <> '' THEN saved_at ELSE clock_timestamp() END,
			save_tries     = CASE WHEN use_count = $2 AND ($3 IN ('saved', 'unproven') OR save_use <> $2) THEN 0 ELSE save_tries END,
			save_outcome   = CASE WHEN use_count = $2 AND $3 <> 'pushed' THEN $3 WHEN use_count = $2 AND save_use <> $2 THEN '' ELSE save_outcome END,
			save_until     = CASE WHEN use_count = $2 THEN clock_timestamp() + make_interval(secs => $7::float8) ELSE save_until END,
			save_use       = CASE WHEN use_count = $2 THEN $2 ELSE save_use END,
			state_version = state_version + 1, updated_at = NOW()
		WHERE id = $1 AND state NOT IN ('killing', 'killed', 'failed')`,
		id, r.Use, string(r.Outcome), reason, settles, r.Why, r.Wait.Seconds(), note)
	if err != nil {
		return CloudSandboxRow{}, fmt.Errorf("finish cloud save: %w", err)
	}
	return d.GetCloudSandbox(ctx, id)
}

// DelayCloudSave postpones the last save, which could not even begin. That is no failed save: the date stays, and
// without a result nothing ends at it.
func (d *DB) DelayCloudSave(ctx context.Context, id string, use int64, wait time.Duration) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_sandboxes SET save_tries = CASE WHEN save_use = use_count THEN save_tries ELSE 0 END,
			save_outcome = CASE WHEN save_use = use_count THEN save_outcome ELSE '' END, save_use = use_count,
			save_until = clock_timestamp() + make_interval(secs => $3::float8), state_version = state_version + 1, updated_at = NOW()
		WHERE id = $1 AND use_count = $2 AND state NOT IN ('killed', 'failed')`, id, use, wait.Seconds())
	if err != nil {
		return fmt.Errorf("delay cloud save: %w", err)
	}
	return nil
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
