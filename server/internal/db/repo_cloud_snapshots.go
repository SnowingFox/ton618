package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ---------------------------------------------------------------------------
// Snapshots: one row per (workspace, repo, branch), shared across projects on that repo
// ---------------------------------------------------------------------------

// CloudSnapshotRow is a git-keyed snapshot row.
type CloudSnapshotRow struct {
	ID               string
	WorkspaceID      string
	Repo             string
	Branch           string
	IsDefaultBranch  bool
	Provider         string
	ServiceID        string
	Size             string
	SnapshotRef      string
	Image            string // the project's own base image that it was built from ("" = the service's)
	SnapshotAt       *time.Time
	SnapshotBytes    int64
	LastUsedAt       *time.Time
	SourceCommit     string
	OtherRepoCommits map[string]string
	InputsHash       string
	Status           string
	Trigger          string
	PendingTrigger   string
	BuildProjectID   string
	BuildSandboxID   string
	BuildStartedAt   *time.Time
	BuildFinishedAt  *time.Time
	BuildLog         string
	Error            string
	PendingDeletes   []CloudSnapshotDelete
	CreatedAt        time.Time
	UpdatedAt        time.Time
	// BuildSteps / BuildRequestID: the last (or running) build's steps and its sandbox's request
	// id (TON-209, migration 061).
	BuildSteps     []protocol.CheckoutStep
	BuildRequestID string
	// BuildUserID: whose Git access the build clones with (TON-371, migration 093).
	BuildUserID string
	// BuildCause is who is confirmed to have caused the build, and how they were signed in (TON-614, migration 143). It is never
	// Directly.
	BuildCause protocol.Cause

	ServiceName string // joined
}

const cloudSnapshotCols = `c.id, c.workspace_id, c.repo, c.branch, c.is_default_branch, c.provider, c.service_id, c.size,
	c.snapshot_ref, c.snapshot_at, c.snapshot_bytes, c.last_used_at, c.source_commit, c.other_repo_commits, c.inputs_hash,
	c.status, c.trigger, c.pending_trigger, c.build_project_id, c.build_sandbox_id, c.build_started_at, c.build_finished_at,
	c.build_log, c.error, c.pending_deletes, c.created_at, c.updated_at, c.build_steps, c.build_request_id, c.build_user_id, c.build_caused_by, c.build_caused_via, c.image, COALESCE(cs.name, '')`

const cloudSnapshotFrom = ` FROM cloud_snapshots c LEFT JOIN cloud_services cs ON cs.id = c.service_id AND c.service_id <> ''`

func scanCloudSnapshot(row pgx.Row) (CloudSnapshotRow, error) {
	var c CloudSnapshotRow
	var pend, other, steps []byte
	if err := row.Scan(&c.ID, &c.WorkspaceID, &c.Repo, &c.Branch, &c.IsDefaultBranch, &c.Provider, &c.ServiceID, &c.Size,
		&c.SnapshotRef, &c.SnapshotAt, &c.SnapshotBytes, &c.LastUsedAt, &c.SourceCommit, &other, &c.InputsHash,
		&c.Status, &c.Trigger, &c.PendingTrigger, &c.BuildProjectID, &c.BuildSandboxID, &c.BuildStartedAt, &c.BuildFinishedAt,
		&c.BuildLog, &c.Error, &pend, &c.CreatedAt, &c.UpdatedAt, &steps, &c.BuildRequestID, &c.BuildUserID, &c.BuildCause.By, &c.BuildCause.Via, &c.Image, &c.ServiceName); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return c, ErrNotFound
		}
		return c, err
	}
	if len(pend) > 0 {
		_ = json.Unmarshal(pend, &c.PendingDeletes)
	}
	if len(other) > 2 {
		_ = json.Unmarshal(other, &c.OtherRepoCommits)
	}
	if len(steps) > 2 {
		_ = json.Unmarshal(steps, &c.BuildSteps)
	}
	return c, nil
}

func (d *DB) querySnapshots(ctx context.Context, where string, args ...any) ([]CloudSnapshotRow, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+cloudSnapshotCols+cloudSnapshotFrom+` WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CloudSnapshotRow
	for rows.Next() {
		c, err := scanCloudSnapshot(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// GetCloudSnapshot returns one snapshot by id.
func (d *DB) GetCloudSnapshot(ctx context.Context, id string) (CloudSnapshotRow, error) {
	return scanCloudSnapshot(d.pool.QueryRow(ctx, `SELECT `+cloudSnapshotCols+cloudSnapshotFrom+` WHERE c.id = $1`, id))
}

// GetCloudSnapshotByKey returns the snapshot for (workspace, repo, branch), or ErrNotFound.
func (d *DB) GetCloudSnapshotByKey(ctx context.Context, workspaceID, repo, branch string) (CloudSnapshotRow, error) {
	return scanCloudSnapshot(d.pool.QueryRow(ctx, `SELECT `+cloudSnapshotCols+cloudSnapshotFrom+`
		WHERE c.workspace_id = $1 AND c.repo = $2 AND c.branch = $3`, workspaceID, repo, branch))
}

// ListCloudSnapshotsForRepo returns a repo's snapshots, default branch first, then by branch.
func (d *DB) ListCloudSnapshotsForRepo(ctx context.Context, workspaceID, repo string) ([]CloudSnapshotRow, error) {
	return d.querySnapshots(ctx, `c.workspace_id = $1 AND c.repo = $2 ORDER BY c.is_default_branch DESC, c.branch`, workspaceID, repo)
}

// ListCloudSnapshotsWithPendingDeletes returns rows that still owe provider deletes.
func (d *DB) ListCloudSnapshotsWithPendingDeletes(ctx context.Context) ([]CloudSnapshotRow, error) {
	return d.querySnapshots(ctx, `jsonb_array_length(c.pending_deletes) > 0`)
}

// ListBuildingCloudSnapshots returns rows in queued or building.
func (d *DB) ListBuildingCloudSnapshots(ctx context.Context) ([]CloudSnapshotRow, error) {
	return d.querySnapshots(ctx, `c.status IN ('queued','building')`)
}

// ListExpiredCloudSnapshots returns snapshots unused since before cutoff (last_used_at, else
// snapshot_at, else created_at) that are not building, and those of a branch from before TON-614: nothing starts from them.
func (d *DB) ListExpiredCloudSnapshots(ctx context.Context, cutoff time.Time) ([]CloudSnapshotRow, error) {
	return d.querySnapshots(ctx, `c.status NOT IN ('queued','building')
		AND (NOT c.is_default_branch OR COALESCE(c.last_used_at, c.snapshot_at, c.created_at) < $1)`, cutoff.UTC())
}

// EnsureCloudSnapshot returns the row for a key, creating it (status none) when missing.
func (d *DB) EnsureCloudSnapshot(ctx context.Context, id, workspaceID, repo, branch string, isDefault bool) (CloudSnapshotRow, error) {
	return d.EnsureProjectCloudSnapshot(ctx, id, workspaceID, "", repo, branch, isDefault)
}

// EnsureProjectCloudSnapshot fences asynchronous planning against project deletion and repo
// changes. FOR SHARE holds the requesting project's URL stable until the snapshot row exists;
// a later project mutation will see the row. Projectless callers only supply the git key.
func (d *DB) EnsureProjectCloudSnapshot(ctx context.Context, id, workspaceID, projectID, repo, branch string, isDefault bool) (CloudSnapshotRow, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return CloudSnapshotRow{}, err
	}
	defer tx.Rollback(ctx)
	if projectID != "" {
		var remote string
		if err := tx.QueryRow(ctx, `SELECT repo_url FROM projects WHERE workspace_id = $1 AND id = $2 FOR SHARE`, workspaceID, projectID).Scan(&remote); err != nil {
			return CloudSnapshotRow{}, mapNotFound(err)
		}
		if protocol.NormalizeRepoRemote(remote) != repo {
			return CloudSnapshotRow{}, ErrNotFound
		}
	}
	if err := lockSnapshotRepo(ctx, tx, workspaceID, repo); err != nil {
		return CloudSnapshotRow{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO cloud_snapshots (id, workspace_id, repo, branch, is_default_branch)
		VALUES ($1, $2, $3, $4, $5) ON CONFLICT (workspace_id, repo, branch) DO UPDATE SET is_default_branch = EXCLUDED.is_default_branch
		WHERE cloud_snapshots.is_default_branch <> EXCLUDED.is_default_branch`, id, workspaceID, repo, branch, isDefault)
	if err != nil {
		return CloudSnapshotRow{}, fmt.Errorf("ensure cloud snapshot: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return CloudSnapshotRow{}, err
	}
	return d.GetCloudSnapshotByKey(ctx, workspaceID, repo, branch)
}

// QueueCloudSnapshotBuild marks a snapshot queued for trigger. While queued it only updates the
// trigger; while building it records pending_trigger (newest wins) and returns queued=false. userID is
// whose Git access the build clones with, and cause who is confirmed to have caused it; a build that follows a running one
// keeps the newest.
func (d *DB) QueueCloudSnapshotBuild(ctx context.Context, snapshotID, projectID, trigger, userID string, cause protocol.Cause) (row CloudSnapshotRow, queued bool, err error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return CloudSnapshotRow{}, false, err
	}
	defer tx.Rollback(ctx)
	cause = cause.Checked()
	var status string
	if err := tx.QueryRow(ctx, `SELECT status FROM cloud_snapshots WHERE id = $1 FOR UPDATE`, snapshotID).Scan(&status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CloudSnapshotRow{}, false, ErrNotFound
		}
		return CloudSnapshotRow{}, false, err
	}
	switch status {
	case string(protocol.CloudSnapshotBuilding):
		_, err = tx.Exec(ctx, `UPDATE cloud_snapshots SET pending_trigger = $2, build_user_id = $3, build_caused_by = $4, build_caused_via = $5, updated_at = NOW() WHERE id = $1`, snapshotID, trigger, userID, cause.By, string(cause.Via))
	case string(protocol.CloudSnapshotQueued):
		_, err = tx.Exec(ctx, `UPDATE cloud_snapshots SET trigger = $2, build_project_id = $3, build_user_id = $4, build_caused_by = $5, build_caused_via = $6, updated_at = NOW() WHERE id = $1`, snapshotID, trigger, projectID, userID, cause.By, string(cause.Via))
	default:
		queued = true
		_, err = tx.Exec(ctx, `UPDATE cloud_snapshots SET status = 'queued', trigger = $2, pending_trigger = '', build_project_id = $3,
			build_user_id = $4, build_caused_by = $5, build_caused_via = $6, error = '', updated_at = NOW() WHERE id = $1`, snapshotID, trigger, projectID, userID, cause.By, string(cause.Via))
	}
	if err != nil {
		return CloudSnapshotRow{}, false, err
	}
	if err := tx.Commit(ctx); err != nil {
		return CloudSnapshotRow{}, false, err
	}
	row, err = d.GetCloudSnapshot(ctx, snapshotID)
	return row, queued, err
}

// StartCloudSnapshotBuild moves queued → building (CAS on status). false = someone else did.
func (d *DB) StartCloudSnapshotBuild(ctx context.Context, snapshotID, buildSandboxID string, at time.Time) (bool, error) {
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET status = 'building', build_sandbox_id = $2,
		build_started_at = $3, build_finished_at = NULL, build_log = '', error = '', build_steps = '[]'::jsonb,
		build_request_id = '', updated_at = NOW()
		WHERE id = $1 AND status = 'queued'`, snapshotID, buildSandboxID, at.UTC())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// RequeueCloudSnapshotBuild puts a claimed build that could not start yet back in the queue.
func (d *DB) RequeueCloudSnapshotBuild(ctx context.Context, snapshotID string) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET status = 'queued', build_sandbox_id = '', build_started_at = NULL,
		build_steps = '[]'::jsonb, build_request_id = '', updated_at = NOW() WHERE id = $1 AND status = 'building'`, snapshotID)
	return err
}

// SetCloudSnapshotBuildSandbox records the build sandbox once it exists.
func (d *DB) SetCloudSnapshotBuildSandbox(ctx context.Context, snapshotID, sandboxID string) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET build_sandbox_id = $2, updated_at = NOW() WHERE id = $1`, snapshotID, sandboxID)
	return err
}

// SetCloudSnapshotBuildSteps stores the running build's steps and its sandbox's request id.
func (d *DB) SetCloudSnapshotBuildSteps(ctx context.Context, snapshotID string, steps []protocol.CheckoutStep, requestID string) error {
	if steps == nil {
		steps = []protocol.CheckoutStep{}
	}
	raw, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	_, err = d.pool.Exec(ctx, `UPDATE cloud_snapshots SET build_steps = $2, build_request_id = $3 WHERE id = $1`, snapshotID, raw, requestID)
	return err
}

// GetCloudSnapshotByBuildRequest returns the snapshot whose last build ran in the sandbox with
// requestID (a prebuild sandbox's detail shows that build's steps).
func (d *DB) GetCloudSnapshotByBuildRequest(ctx context.Context, requestID string) (CloudSnapshotRow, error) {
	if strings.TrimSpace(requestID) == "" {
		return CloudSnapshotRow{}, ErrNotFound
	}
	return scanCloudSnapshot(d.pool.QueryRow(ctx, `SELECT `+cloudSnapshotCols+cloudSnapshotFrom+` WHERE c.build_request_id = $1 LIMIT 1`, requestID))
}

// GetCloudSnapshotBuiltIn returns the snapshot that is being built in a sandbox now, or ErrNotFound: the build is over then.
func (d *DB) GetCloudSnapshotBuiltIn(ctx context.Context, sandboxID string) (CloudSnapshotRow, error) {
	return scanCloudSnapshot(d.pool.QueryRow(ctx, `SELECT `+cloudSnapshotCols+cloudSnapshotFrom+` WHERE c.build_sandbox_id = $1 AND $1 <> '' AND c.status = 'building'`, sandboxID))
}

// UpdateCloudSnapshotLog stores the running build log (tail-capped by the caller).
func (d *DB) UpdateCloudSnapshotLog(ctx context.Context, snapshotID, log string) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET build_log = $2 WHERE id = $1`, snapshotID, log)
	return err
}

// CloudSnapshotResult finishes a build.
type CloudSnapshotResult struct {
	OK               bool
	Provider         string
	ServiceID        string
	Size             string
	SnapshotRef      string
	Image            string
	SnapshotAt       time.Time
	Bytes            int64
	SourceCommit     string
	OtherRepoCommits map[string]string
	InputsHash       string
	Log              string
	Error            string
	FinishedAt       time.Time
}

// FinishCloudSnapshotBuild records a build's end. On success the new ref replaces the old one,
// which (when different) is queued in pending_deletes; last_used_at restarts from now so a fresh
// snapshot doesn't expire at once. On failure the previous snapshot stays. Returns the pending
// trigger that arrived during the build (already re-queued) or "".
func (d *DB) FinishCloudSnapshotBuild(ctx context.Context, snapshotID string, r CloudSnapshotResult) (pending string, err error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return "", err
	}
	defer tx.Rollback(ctx)
	var oldRef, oldService, pendingTrigger string
	var pendRaw []byte
	if err := tx.QueryRow(ctx, `SELECT snapshot_ref, service_id, pending_trigger, pending_deletes FROM cloud_snapshots
		WHERE id = $1 FOR UPDATE`, snapshotID).Scan(&oldRef, &oldService, &pendingTrigger, &pendRaw); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", err
	}
	var pend []CloudSnapshotDelete
	_ = json.Unmarshal(pendRaw, &pend)
	settled := pend[:0]
	for _, p := range pend { // what this build made: kept when it worked, else deleted now
		if p.NotBefore != nil && r.OK && p.ServiceID == r.ServiceID && canonicalSnapshotRef(p.Ref) == canonicalSnapshotRef(r.SnapshotRef) {
			continue
		}
		p.NotBefore = nil
		settled = append(settled, p)
	}
	pend = settled
	status := string(protocol.CloudSnapshotFailed)
	if r.OK {
		status = string(protocol.CloudSnapshotReady)
		r.SnapshotRef = strings.TrimSpace(r.SnapshotRef)
		if old := strings.TrimSpace(oldRef); old != "" && !(canonicalSnapshotRef(old) == canonicalSnapshotRef(r.SnapshotRef) && oldService == r.ServiceID) {
			pend = append(pend, CloudSnapshotDelete{ServiceID: oldService, Ref: old})
		}
	}
	pendJSON := marshalDeletes(pend)
	next := status
	if pendingTrigger != "" {
		next = string(protocol.CloudSnapshotQueued)
	}
	if r.OK {
		other, _ := json.Marshal(r.OtherRepoCommits)
		if r.OtherRepoCommits == nil {
			other = []byte("{}")
		}
		// A provider may return a previously used ref. Cancel any old queued delete.
		if _, err := tx.Exec(ctx, `DELETE FROM cloud_snapshot_deletes WHERE service_id = $1 AND `+sqlCanonicalSnapshotRef("ref")+` = `+sqlCanonicalSnapshotRef("$2"), r.ServiceID, r.SnapshotRef); err != nil {
			return "", err
		}
		_, err = tx.Exec(ctx, `UPDATE cloud_snapshots SET status = $2, provider = $3, service_id = $4, size = $5,
			snapshot_ref = $6, snapshot_at = $7, snapshot_bytes = $8, source_commit = $9, other_repo_commits = $10, inputs_hash = $11,
			build_log = $12, error = '', build_finished_at = $13, pending_deletes = $14, build_sandbox_id = '', last_used_at = $13,
			trigger = CASE WHEN $15 <> '' THEN $15 ELSE trigger END, pending_trigger = '', image = $16, updated_at = NOW()
			WHERE id = $1`,
			snapshotID, next, r.Provider, r.ServiceID, r.Size, r.SnapshotRef, r.SnapshotAt.UTC(), r.Bytes, r.SourceCommit,
			other, r.InputsHash, r.Log, r.FinishedAt.UTC(), pendJSON, pendingTrigger, r.Image)
	} else {
		// A failed build keeps a usable previous snapshot: status reflects the last build, the ref stays.
		_, err = tx.Exec(ctx, `UPDATE cloud_snapshots SET status = $2, build_log = $3, error = $4,
			build_finished_at = $5, build_sandbox_id = '', pending_deletes = $7,
			trigger = CASE WHEN $6 <> '' THEN $6 ELSE trigger END, pending_trigger = '', updated_at = NOW()
			WHERE id = $1`, snapshotID, next, r.Log, r.Error, r.FinishedAt.UTC(), pendingTrigger, pendJSON)
	}
	if err != nil {
		return "", err
	}
	return pendingTrigger, tx.Commit(ctx)
}

// TouchCloudSnapshot records that a sandbox started from the snapshot (expiry clock).
func (d *DB) TouchCloudSnapshot(ctx context.Context, snapshotID string, at time.Time) error {
	_, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET last_used_at = $2 WHERE id = $1`, snapshotID, at.UTC())
	return err
}

// MarkCloudSnapshotMissing records that the service no longer has the snapshot ref: it is
// cleared (nothing to delete) and status becomes missing unless a build is under way. marked is false when a build has
// replaced it meanwhile: then a deleted old one says nothing about the new one.
func (d *DB) MarkCloudSnapshotMissing(ctx context.Context, snapshotID, ref, reason string) (marked bool, err error) {
	tag, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET snapshot_ref = '', snapshot_bytes = 0, error = $2,
		status = CASE WHEN status IN ('queued','building') THEN status ELSE 'missing' END, updated_at = NOW()
		WHERE id = $1 AND snapshot_ref = $3`, snapshotID, reason, ref)
	return err == nil && tag.RowsAffected() == 1, err
}

// FailStaleCloudSnapshotBuilds marks builds left in building by a dead process as failed
// (keeping the previous snapshot). Returns how many.
func (d *DB) FailStaleCloudSnapshotBuilds(ctx context.Context, olderThan time.Time) (int64, error) {
	rows, err := d.querySnapshots(ctx, `c.status = 'building' AND c.build_started_at < $1`, olderThan.UTC())
	if err != nil {
		return 0, err
	}
	var n int64
	for _, r := range rows {
		// The step that was running fails with the interruption; steps that never ran go (TON-209:
		// a failed build must not show a live step forever).
		steps := make([]protocol.CheckoutStep, 0, len(r.BuildSteps))
		for _, st := range r.BuildSteps {
			switch st.Status {
			case protocol.CheckoutStepPending:
				continue
			case protocol.CheckoutStepRunning:
				st.Status, st.Detail = protocol.CheckoutStepError, "interrupted: the server restarted"
			}
			steps = append(steps, st)
		}
		raw, _ := json.Marshal(steps)
		tag, err := d.pool.Exec(ctx, `UPDATE cloud_snapshots SET status = 'failed', error = 'build interrupted (server restarted)',
			build_finished_at = NOW(), build_sandbox_id = '', build_steps = $2, updated_at = NOW() WHERE id = $1 AND status = 'building'`, r.ID, raw)
		if err != nil {
			return n, err
		}
		n += tag.RowsAffected()
	}
	return n, nil
}
