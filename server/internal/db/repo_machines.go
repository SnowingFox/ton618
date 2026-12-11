package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Machines (migration 011): logical machines, their provider instances and keep-awake leases.
// The lifecycle controller (internal/machines/lifecycle) is the only writer. Checkpoint rows
// live in repo_checkpoints.go.

const machineCols = `id, workspace_id, owner_user_id, COALESCE(project_id, ''), thread_id, environment_id, COALESCE(target_id, ''), name, provider,
	pool_node_id, size, image, state, state_reason, state_version, generation, desired_state, keep_awake_until,
	last_active_at, awake_since, slept_at, hibernated_at, reclaimed_at, last_checkpoint_id, prebuild_id, error,
	metadata, created_at, updated_at`

// errMachineNotFound matches both ErrNotFound (API 404 mapping) and machines.ErrMachineNotFound.
var errMachineNotFound = fmt.Errorf("%w: %w", ErrNotFound, machines.ErrMachineNotFound)

func machineUTCPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

func scanMachine(row pgx.Row) (machines.Machine, error) {
	var m machines.Machine
	var provider, state, desired string
	var rawMeta []byte
	if err := row.Scan(&m.ID, &m.WorkspaceID, &m.OwnerUserID, &m.ProjectID, &m.ThreadID, &m.EnvironmentID, &m.TargetID, &m.Name, &provider,
		&m.PoolNodeID, &m.Size, &m.Image, &state, &m.StateReason, &m.StateVersion, &m.Generation, &desired, &m.KeepAwakeUntil,
		&m.LastActiveAt, &m.AwakeSince, &m.SleptAt, &m.HibernatedAt, &m.ReclaimedAt, &m.LastCheckpointID, &m.PrebuildID, &m.Error,
		&rawMeta, &m.CreatedAt, &m.UpdatedAt); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return machines.Machine{}, errMachineNotFound
		}
		return machines.Machine{}, err
	}
	m.Provider, m.State, m.DesiredState = machines.ProviderID(provider), machines.State(state), machines.State(desired)
	m.NodeID = machines.NodeIDFor(m.ID)
	if len(rawMeta) > 0 {
		_ = json.Unmarshal(rawMeta, &m.Metadata)
	}
	if len(m.Metadata) == 0 {
		m.Metadata = nil
	}
	m.KeepAwakeUntil, m.AwakeSince, m.SleptAt = utcPtr(m.KeepAwakeUntil), utcPtr(m.AwakeSince), utcPtr(m.SleptAt)
	m.HibernatedAt, m.ReclaimedAt = utcPtr(m.HibernatedAt), utcPtr(m.ReclaimedAt)
	m.LastActiveAt, m.CreatedAt, m.UpdatedAt = m.LastActiveAt.UTC(), m.CreatedAt.UTC(), m.UpdatedAt.UTC()
	return m, nil
}

func collectMachines(rows pgx.Rows) ([]machines.Machine, error) {
	defer rows.Close()
	out := []machines.Machine{}
	for rows.Next() {
		m, err := scanMachine(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func metadataJSON(meta map[string]string) []byte {
	if meta == nil {
		meta = map[string]string{}
	}
	b, _ := json.Marshal(meta)
	return b
}

// CreateMachine inserts a machine. When tgt is set, its daemon node row (kind machine, offline
// until the daemon registers) and its execution target are created in the same transaction
// and the machine points at the target.
func (d *DB) CreateMachine(ctx context.Context, m machines.Machine, tgt *protocol.ExecutionTarget) (machines.Machine, error) {
	if strings.TrimSpace(m.ID) == "" {
		return machines.Machine{}, errors.New("create machine: id is required")
	}
	if m.WorkspaceID == "" {
		m.WorkspaceID = DefaultWorkspaceID
	}
	if m.Size == "" {
		m.Size = machines.DefaultSize
	}
	if m.State == "" {
		m.State = machines.StateProvisioning
	}
	if m.DesiredState == "" {
		m.DesiredState = machines.StateReady
	}
	now := time.Now().UTC()
	if m.LastActiveAt.IsZero() {
		m.LastActiveAt = now
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return machines.Machine{}, fmt.Errorf("create machine: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	if tgt != nil {
		if tgt.WorkspaceID == "" {
			tgt.WorkspaceID = m.WorkspaceID
		}
		if tgt.Status == "" {
			tgt.Status = protocol.TargetStatusOffline
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO nodes (id, workspace_id, name, hostname, os, arch, embedded, status, version, capabilities, kind,
				owner_user_id, last_seen_at, created_at, updated_at)
			VALUES ($1, $2, $3, '', 'linux', '', FALSE, 'offline', '', '["local","worktrees","machine"]'::jsonb, 'machine', $4, $5, $5, $5)
			ON CONFLICT (id) DO NOTHING
		`, tgt.NodeID, tgt.WorkspaceID, tgt.Name, m.OwnerUserID, now); err != nil {
			return machines.Machine{}, fmt.Errorf("create machine node: %w", err)
		}
		env := tgt.Env
		if env == nil {
			env = map[string]string{}
		}
		envJSON, _ := json.Marshal(env)
		if _, err := tx.Exec(ctx, `
			INSERT INTO execution_targets (id, workspace_id, node_id, name, kind, status, default_cwd, harnesses, env, error,
				is_default, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, '[]'::jsonb, $8, '', FALSE, $9, $9)
		`, tgt.ID, tgt.WorkspaceID, tgt.NodeID, tgt.Name, string(tgt.Kind), string(tgt.Status), tgt.DefaultCwd, envJSON, now); err != nil {
			return machines.Machine{}, fmt.Errorf("create machine target: %w", err)
		}
		m.TargetID = tgt.ID
	}

	out, err := scanMachine(tx.QueryRow(ctx, `
		INSERT INTO machines (id, workspace_id, owner_user_id, project_id, environment_id, target_id, name, provider,
			pool_node_id, size, image, state, state_reason, state_version, generation, desired_state, last_active_at,
			metadata, created_at, updated_at, thread_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, 0, $14, $15, $16, $17, $18, $18, $19)
		RETURNING `+machineCols,
		m.ID, m.WorkspaceID, m.OwnerUserID, nullableString(m.ProjectID), m.EnvironmentID, nullableString(m.TargetID), m.Name,
		string(m.Provider), m.PoolNodeID, m.Size, m.Image, string(m.State), m.StateReason, m.Generation, string(m.DesiredState),
		m.LastActiveAt, metadataJSON(m.Metadata), now, m.ThreadID))
	if err != nil {
		return machines.Machine{}, fmt.Errorf("create machine: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return machines.Machine{}, fmt.Errorf("create machine: %w", err)
	}
	return out, nil
}

// GetMachine returns a machine by id, deleted ones included.
func (d *DB) GetMachine(ctx context.Context, id string) (machines.Machine, error) {
	return scanMachine(d.pool.QueryRow(ctx, `SELECT `+machineCols+` FROM machines WHERE id = $1`, id))
}

// GetMachineByTarget returns the machine behind an execution target (deleted ones included, so
// callers can tell a deleted machine from a persistent devbox).
func (d *DB) GetMachineByTarget(ctx context.Context, targetID string) (machines.Machine, error) {
	if strings.TrimSpace(targetID) == "" {
		return machines.Machine{}, errMachineNotFound
	}
	return scanMachine(d.pool.QueryRow(ctx, `SELECT `+machineCols+` FROM machines WHERE target_id = $1 ORDER BY created_at DESC LIMIT 1`, targetID))
}

// GetMachineByThread returns the live (not deleted) sandbox of a thread.
func (d *DB) GetMachineByThread(ctx context.Context, threadID string) (machines.Machine, error) {
	if strings.TrimSpace(threadID) == "" {
		return machines.Machine{}, errMachineNotFound
	}
	return scanMachine(d.pool.QueryRow(ctx, `SELECT `+machineCols+` FROM machines
		WHERE thread_id = $1 AND deleted_at IS NULL AND state <> 'deleted'
		ORDER BY created_at DESC LIMIT 1`, threadID))
}

// SetMachineThread binds a machine to its thread (one live sandbox per thread).
func (d *DB) SetMachineThread(ctx context.Context, machineID, threadID string) error {
	ct, err := d.pool.Exec(ctx, `UPDATE machines SET thread_id = $2, updated_at = NOW() WHERE id = $1`, machineID, threadID)
	if err != nil {
		return fmt.Errorf("set machine thread: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return errMachineNotFound
	}
	return nil
}

// SharedMachineThread is a thread still pointing at a cloud machine another thread owns
// (left over from shared machines; see migration 022).
type SharedMachineThread struct {
	ThreadID    string
	WorkspaceID string
	ProjectID   string
	OwnerUserID string
	MachineID   string
	Size        string
	Provider    string
}

// ListThreadsOnForeignMachines lists threads whose target or machine_id belongs to a live machine
// bound to a different thread.
func (d *DB) ListThreadsOnForeignMachines(ctx context.Context) ([]SharedMachineThread, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT t.id, t.workspace_id, COALESCE(t.project_id, ''), COALESCE(t.created_by_user_id, ''), m.id, m.size, m.provider
		FROM threads t
		JOIN machines m ON (t.machine_id = m.id OR (m.target_id IS NOT NULL AND t.target_id = m.target_id))
		WHERE m.deleted_at IS NULL AND m.state <> 'deleted' AND m.thread_id <> '' AND m.thread_id <> t.id
			AND t.archived = FALSE
		ORDER BY t.created_at, t.id`)
	if err != nil {
		return nil, fmt.Errorf("list threads on foreign machines: %w", err)
	}
	defer rows.Close()
	var out []SharedMachineThread
	for rows.Next() {
		var r SharedMachineThread
		if err := rows.Scan(&r.ThreadID, &r.WorkspaceID, &r.ProjectID, &r.OwnerUserID, &r.MachineID, &r.Size, &r.Provider); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// ListMachines lists non-deleted machines in creation order. An empty workspaceID lists every
// workspace (the reconciler); projectID narrows to one project.
func (d *DB) ListMachines(ctx context.Context, workspaceID, projectID string) ([]machines.Machine, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+machineCols+` FROM machines
		WHERE deleted_at IS NULL AND state <> 'deleted'
			AND ($1 = '' OR workspace_id = $1) AND ($2 = '' OR project_id = $2)
		ORDER BY created_at, id`, workspaceID, projectID)
	if err != nil {
		return nil, fmt.Errorf("list machines: %w", err)
	}
	return collectMachines(rows)
}

// TransitionMachine applies mutate to the machine and writes it back only if its state_version
// is still expectVersion (compare-and-swap), bumping the version. A lost race returns
// machines.ErrStateConflict; re-read and decide again. mutate may change the lifecycle fields
// (state, reason, generation, timestamps, provider placement, error, metadata).
func (d *DB) TransitionMachine(ctx context.Context, id string, expectVersion int64, mutate func(*machines.Machine)) (machines.Machine, error) {
	cur, err := d.GetMachine(ctx, id)
	if err != nil {
		return machines.Machine{}, err
	}
	if cur.StateVersion != expectVersion {
		return cur, machines.ErrStateConflict
	}
	next := cur
	if mutate != nil {
		mutate(&next)
	}
	updatedAt := next.UpdatedAt
	if updatedAt.Equal(cur.UpdatedAt) || updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	out, err := scanMachine(d.pool.QueryRow(ctx, `
		UPDATE machines SET
			state = $3, state_reason = $4, state_version = state_version + 1, generation = $5, desired_state = $6,
			provider = $7, pool_node_id = $8, size = $9, image = $10, keep_awake_until = $11, last_active_at = $12,
			awake_since = $13, slept_at = $14, hibernated_at = $15, reclaimed_at = $16, last_checkpoint_id = $17,
			prebuild_id = $18, error = $19, metadata = $20, updated_at = $21,
			deleted_at = CASE WHEN $3 = 'deleted' THEN COALESCE(deleted_at, $21) ELSE deleted_at END
		WHERE id = $1 AND state_version = $2
		RETURNING `+machineCols,
		id, expectVersion, string(next.State), next.StateReason, next.Generation, string(next.DesiredState),
		string(next.Provider), next.PoolNodeID, next.Size, next.Image, next.KeepAwakeUntil, next.LastActiveAt,
		next.AwakeSince, next.SleptAt, next.HibernatedAt, next.ReclaimedAt, next.LastCheckpointID,
		next.PrebuildID, next.Error, metadataJSON(next.Metadata), updatedAt))
	if errors.Is(err, ErrNotFound) {
		return cur, machines.ErrStateConflict
	}
	if err != nil {
		return machines.Machine{}, fmt.Errorf("transition machine %s: %w", id, err)
	}
	return out, nil
}

// UpdateMachineFields updates non-lifecycle fields (no state_version bump). Metadata keys are
// merged; an empty value removes the key.
func (d *DB) UpdateMachineFields(ctx context.Context, id string, p machines.MachinePatch) (machines.Machine, error) {
	var set []string
	args := []any{id}
	add := func(col string, v any) {
		args = append(args, v)
		set = append(set, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if p.Name != nil {
		add("name", *p.Name)
	}
	if p.Size != nil {
		add("size", *p.Size)
	}
	if p.ClearKeepAwake {
		set = append(set, "keep_awake_until = NULL")
	} else if p.KeepAwakeUntil != nil {
		add("keep_awake_until", p.KeepAwakeUntil.UTC())
	}
	if p.LastActiveAt != nil {
		args = append(args, p.LastActiveAt.UTC())
		set = append(set, fmt.Sprintf("last_active_at = GREATEST(last_active_at, $%d)", len(args)))
	}
	if p.LastCheckpointID != nil {
		add("last_checkpoint_id", *p.LastCheckpointID)
	}
	if len(p.Metadata) > 0 {
		upserts, deletes := map[string]string{}, []string{}
		for k, v := range p.Metadata {
			if v == "" {
				deletes = append(deletes, k)
			} else {
				upserts[k] = v
			}
		}
		up, _ := json.Marshal(upserts)
		args = append(args, up, deletes)
		set = append(set, fmt.Sprintf("metadata = (metadata - $%d::text[]) || $%d::jsonb", len(args), len(args)-1))
	}
	if len(set) == 0 {
		return d.GetMachine(ctx, id)
	}
	set = append(set, "updated_at = NOW()")
	return scanMachine(d.pool.QueryRow(ctx, `UPDATE machines SET `+strings.Join(set, ", ")+` WHERE id = $1 RETURNING `+machineCols, args...))
}

// SoftDeleteMachine marks a machine deleted (the row stays for billing and telemetry joins).
func (d *DB) SoftDeleteMachine(ctx context.Context, id string) (machines.Machine, error) {
	return scanMachine(d.pool.QueryRow(ctx, `
		UPDATE machines SET state = 'deleted', desired_state = 'deleted', state_version = state_version + 1,
			awake_since = NULL, keep_awake_until = NULL, deleted_at = COALESCE(deleted_at, NOW()), updated_at = NOW()
		WHERE id = $1
		RETURNING `+machineCols, id))
}

// --- instances ---

const instanceCols = `id, machine_id, generation, provider, provider_ref, volume_ref, state, started_at, stopped_at, error, created_at`

func scanInstance(row pgx.Row) (machines.Instance, error) {
	var in machines.Instance
	var provider, state string
	if err := row.Scan(&in.ID, &in.MachineID, &in.Generation, &provider, &in.ProviderRef, &in.VolumeRef, &state,
		&in.StartedAt, &in.StoppedAt, &in.Error, &in.CreatedAt); err != nil {
		return machines.Instance{}, mapNotFound(err)
	}
	in.Provider, in.State = machines.ProviderID(provider), machines.InstanceState(state)
	in.StartedAt, in.StoppedAt, in.CreatedAt = utcPtr(in.StartedAt), utcPtr(in.StoppedAt), in.CreatedAt.UTC()
	return in, nil
}

// CreateInstance records the instance of a machine generation. It is idempotent per
// (machine, generation): a retry returns the existing row updated with inst's refs and state.
func (d *DB) CreateInstance(ctx context.Context, inst machines.Instance) (machines.Instance, error) {
	if inst.ID == "" {
		inst.ID = fmt.Sprintf("%s-g%d", inst.MachineID, inst.Generation)
	}
	if inst.State == "" {
		inst.State = machines.InstanceCreating
	}
	return scanInstance(d.pool.QueryRow(ctx, `
		INSERT INTO machine_instances (id, machine_id, generation, provider, provider_ref, volume_ref, state, started_at, stopped_at, error)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (machine_id, generation) DO UPDATE SET
			provider = EXCLUDED.provider,
			provider_ref = CASE WHEN EXCLUDED.provider_ref <> '' THEN EXCLUDED.provider_ref ELSE machine_instances.provider_ref END,
			volume_ref = CASE WHEN EXCLUDED.volume_ref <> '' THEN EXCLUDED.volume_ref ELSE machine_instances.volume_ref END,
			state = EXCLUDED.state, error = EXCLUDED.error, updated_at = NOW()
		RETURNING `+instanceCols,
		inst.ID, inst.MachineID, inst.Generation, string(inst.Provider), inst.ProviderRef, inst.VolumeRef, string(inst.State),
		inst.StartedAt, inst.StoppedAt, inst.Error))
}

// UpdateInstance writes an instance's refs, state, timestamps and error (by id).
func (d *DB) UpdateInstance(ctx context.Context, inst machines.Instance) (machines.Instance, error) {
	return scanInstance(d.pool.QueryRow(ctx, `
		UPDATE machine_instances SET provider_ref = $2, volume_ref = $3, state = $4, started_at = $5, stopped_at = $6, error = $7,
			destroyed_at = CASE WHEN $4 IN ('destroyed', 'missing') THEN COALESCE(destroyed_at, NOW()) ELSE NULL END,
			updated_at = NOW()
		WHERE id = $1
		RETURNING `+instanceCols,
		inst.ID, inst.ProviderRef, inst.VolumeRef, string(inst.State), inst.StartedAt, inst.StoppedAt, inst.Error))
}

// GetCurrentInstance returns the instance of the machine's highest generation (ErrNotFound when
// it never had one).
func (d *DB) GetCurrentInstance(ctx context.Context, machineID string) (machines.Instance, error) {
	return scanInstance(d.pool.QueryRow(ctx, `SELECT `+instanceCols+` FROM machine_instances WHERE machine_id = $1 ORDER BY generation DESC LIMIT 1`, machineID))
}

// GetInstanceByGeneration returns one generation's instance.
func (d *DB) GetInstanceByGeneration(ctx context.Context, machineID string, generation int64) (machines.Instance, error) {
	return scanInstance(d.pool.QueryRow(ctx, `SELECT `+instanceCols+` FROM machine_instances WHERE machine_id = $1 AND generation = $2`, machineID, generation))
}

// ListInstances lists a machine's instances, newest generation first (limit <= 0: 50).
func (d *DB) ListInstances(ctx context.Context, machineID string, limit int) ([]machines.Instance, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := d.pool.Query(ctx, `SELECT `+instanceCols+` FROM machine_instances WHERE machine_id = $1 ORDER BY generation DESC LIMIT $2`, machineID, limit)
	if err != nil {
		return nil, fmt.Errorf("list machine instances: %w", err)
	}
	defer rows.Close()
	out := []machines.Instance{}
	for rows.Next() {
		in, err := scanInstance(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, in)
	}
	return out, rows.Err()
}

// --- leases ---

const leaseCols = `id, machine_id, kind, holder, generation, expires_at, max_until, released_at, created_at`

func scanLease(row pgx.Row) (machines.Lease, error) {
	var l machines.Lease
	var kind string
	if err := row.Scan(&l.ID, &l.MachineID, &kind, &l.Holder, &l.Generation, &l.ExpiresAt, &l.MaxUntil, &l.ReleasedAt, &l.CreatedAt); err != nil {
		return machines.Lease{}, mapNotFound(err)
	}
	l.Kind = machines.LeaseKind(kind)
	l.ExpiresAt, l.CreatedAt = l.ExpiresAt.UTC(), l.CreatedAt.UTC()
	l.MaxUntil, l.ReleasedAt = utcPtr(l.MaxUntil), utcPtr(l.ReleasedAt)
	return l, nil
}

func collectLeases(rows pgx.Rows) ([]machines.Lease, error) {
	defer rows.Close()
	out := []machines.Lease{}
	for rows.Next() {
		l, err := scanLease(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// AcquireLease inserts a lease (ExpiresAt is capped at MaxUntil).
func (d *DB) AcquireLease(ctx context.Context, l machines.Lease) (machines.Lease, error) {
	if l.ID == "" {
		return machines.Lease{}, errors.New("acquire lease: id is required")
	}
	if l.MaxUntil != nil && l.ExpiresAt.After(*l.MaxUntil) {
		l.ExpiresAt = *l.MaxUntil
	}
	return scanLease(d.pool.QueryRow(ctx, `
		INSERT INTO machine_leases (id, machine_id, kind, holder, generation, expires_at, max_until)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		RETURNING `+leaseCols,
		l.ID, l.MachineID, string(l.Kind), l.Holder, l.Generation, l.ExpiresAt.UTC(), utcPtr(l.MaxUntil)))
}

// RenewLease extends a live lease to expiresAt (never beyond its max_until). A released or
// already expired lease returns machines.ErrLeaseGone.
func (d *DB) RenewLease(ctx context.Context, id string, expiresAt, now time.Time) (machines.Lease, error) {
	l, err := scanLease(d.pool.QueryRow(ctx, `
		UPDATE machine_leases SET expires_at = LEAST($2::timestamptz, COALESCE(max_until, $2::timestamptz)), updated_at = NOW()
		WHERE id = $1 AND released_at IS NULL AND expires_at > $3
		RETURNING `+leaseCols, id, expiresAt.UTC(), now.UTC()))
	if errors.Is(err, ErrNotFound) {
		return machines.Lease{}, machines.ErrLeaseGone
	}
	return l, err
}

// ReleaseLease releases a lease (idempotent).
func (d *DB) ReleaseLease(ctx context.Context, id string, now time.Time) error {
	if _, err := d.pool.Exec(ctx, `UPDATE machine_leases SET released_at = $2, updated_at = NOW() WHERE id = $1 AND released_at IS NULL`, id, now.UTC()); err != nil {
		return fmt.Errorf("release lease: %w", err)
	}
	return nil
}

// ReleaseMachineLeases releases a machine's unreleased leases of kind ("" = every kind).
func (d *DB) ReleaseMachineLeases(ctx context.Context, machineID string, kind machines.LeaseKind, now time.Time) (int64, error) {
	ct, err := d.pool.Exec(ctx, `UPDATE machine_leases SET released_at = $3, updated_at = NOW()
		WHERE machine_id = $1 AND released_at IS NULL AND ($2 = '' OR kind = $2)`, machineID, string(kind), now.UTC())
	if err != nil {
		return 0, fmt.Errorf("release machine leases: %w", err)
	}
	return ct.RowsAffected(), nil
}

// ActiveLeases returns a machine's leases that are unreleased and unexpired at now.
func (d *DB) ActiveLeases(ctx context.Context, machineID string, now time.Time) ([]machines.Lease, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+leaseCols+` FROM machine_leases
		WHERE machine_id = $1 AND released_at IS NULL AND expires_at > $2 ORDER BY created_at, id`, machineID, now.UTC())
	if err != nil {
		return nil, fmt.Errorf("active leases: %w", err)
	}
	return collectLeases(rows)
}

// ActiveLeasesFor returns the active leases of several machines, keyed by machine id.
func (d *DB) ActiveLeasesFor(ctx context.Context, machineIDs []string, now time.Time) (map[string][]machines.Lease, error) {
	out := map[string][]machines.Lease{}
	if len(machineIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT `+leaseCols+` FROM machine_leases
		WHERE machine_id = ANY($1) AND released_at IS NULL AND expires_at > $2 ORDER BY created_at, id`, machineIDs, now.UTC())
	if err != nil {
		return nil, fmt.Errorf("active leases: %w", err)
	}
	list, err := collectLeases(rows)
	if err != nil {
		return nil, err
	}
	for _, l := range list {
		out[l.MachineID] = append(out[l.MachineID], l)
	}
	return out, nil
}

// ExpireLeases closes leases that ran out without being released (a crashed holder) and moves
// each affected machine's last_active_at up to the expiry, so idle time counts from when the
// lease stopped holding it. An empty workspaceID covers every workspace.
func (d *DB) ExpireLeases(ctx context.Context, workspaceID string, now time.Time) ([]machines.Lease, error) {
	rows, err := d.pool.Query(ctx, `
		UPDATE machine_leases l SET released_at = l.expires_at, updated_at = NOW()
		WHERE l.released_at IS NULL AND l.expires_at <= $2
			AND ($1 = '' OR EXISTS (SELECT 1 FROM machines m WHERE m.id = l.machine_id AND m.workspace_id = $1))
		RETURNING `+leaseCols, workspaceID, now.UTC())
	if err != nil {
		return nil, fmt.Errorf("expire leases: %w", err)
	}
	expired, err := collectLeases(rows)
	if err != nil {
		return nil, err
	}
	latest := map[string]time.Time{}
	for _, l := range expired {
		if l.ExpiresAt.After(latest[l.MachineID]) {
			latest[l.MachineID] = l.ExpiresAt
		}
	}
	for id, t := range latest {
		if _, err := d.pool.Exec(ctx, `UPDATE machines SET last_active_at = GREATEST(last_active_at, $2) WHERE id = $1`, id, t); err != nil {
			return expired, fmt.Errorf("expire leases: %w", err)
		}
	}
	return expired, nil
}

// --- threads and targets ---

// ListThreadIDsForMachine returns the threads that run on a machine (threads.machine_id, or the
// machine's execution target), most recently active first.
func (d *DB) ListThreadIDsForMachine(ctx context.Context, machineID string) ([]string, error) {
	m, err := d.ListThreadIDsForMachines(ctx, []string{machineID})
	if err != nil {
		return nil, err
	}
	if ids := m[machineID]; ids != nil {
		return ids, nil
	}
	return []string{}, nil
}

// ListThreadIDsForMachines is ListThreadIDsForMachine for several machines.
func (d *DB) ListThreadIDsForMachines(ctx context.Context, machineIDs []string) (map[string][]string, error) {
	out := map[string][]string{}
	if len(machineIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT m.id, t.id FROM machines m
		JOIN threads t ON t.machine_id = m.id OR (m.target_id IS NOT NULL AND t.target_id = m.target_id)
		WHERE m.id = ANY($1)
		ORDER BY m.id, t.last_activity_at DESC, t.id`, machineIDs)
	if err != nil {
		return nil, fmt.Errorf("list machine threads: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var mid, tid string
		if err := rows.Scan(&mid, &tid); err != nil {
			return nil, err
		}
		out[mid] = append(out[mid], tid)
	}
	return out, rows.Err()
}

// SetThreadMachineID records the machine a thread was created on (threads.machine_id).
func (d *DB) SetThreadMachineID(ctx context.Context, threadID, machineID string) error {
	ct, err := d.pool.Exec(ctx, `UPDATE threads SET machine_id = $2 WHERE id = $1`, threadID, machineID)
	if err != nil {
		return fmt.Errorf("set thread machine: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// RemoveMachineTarget removes a deleted machine's execution target and daemon node row when
// nothing references the target. Threads and projects keep their target (foreign keys, and the
// transcript stays readable), so a referenced target is kept and marked offline instead; it
// reports whether the target was removed.
func (d *DB) RemoveMachineTarget(ctx context.Context, targetID, nodeID, reason string) (bool, error) {
	if strings.TrimSpace(targetID) == "" {
		return false, nil
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return false, fmt.Errorf("remove machine target: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	var inUse bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM threads WHERE target_id = $1) OR EXISTS (SELECT 1 FROM projects WHERE target_id = $1)`,
		targetID).Scan(&inUse); err != nil {
		return false, fmt.Errorf("remove machine target: %w", err)
	}
	if inUse {
		if _, err := tx.Exec(ctx, `UPDATE execution_targets SET status = 'offline', error = $2, updated_at = NOW() WHERE id = $1`, targetID, reason); err != nil {
			return false, fmt.Errorf("remove machine target: %w", err)
		}
		return false, tx.Commit(ctx)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM execution_targets WHERE id = $1`, targetID); err != nil {
		return false, fmt.Errorf("remove machine target: %w", err)
	}
	if strings.TrimSpace(nodeID) != "" {
		if _, err := tx.Exec(ctx, `DELETE FROM nodes WHERE id = $1 AND kind = 'machine' AND NOT EXISTS (SELECT 1 FROM execution_targets WHERE node_id = $1)`, nodeID); err != nil {
			return false, fmt.Errorf("remove machine node: %w", err)
		}
	}
	return true, tx.Commit(ctx)
}
