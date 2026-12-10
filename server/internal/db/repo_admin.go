package db

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

// Admin reads over the machines (011) and billing (014) tables for /api/admin. W2/W5 own the
// write paths; these are plain SQL views so the admin API works before their services exist.

// DisplayStatusFor derives the Capy-like display status of a machine: awake machines split
// into active (an unexpired lease holds it) and idle.
func DisplayStatusFor(state machines.State, hasActiveLease bool) string {
	switch state {
	case machines.StateProvisioning, machines.StateBooting:
		return "starting"
	case machines.StateReady:
		if hasActiveLease {
			return "active"
		}
		return "idle"
	case machines.StateCheckpointing, machines.StateStopping:
		return "saving"
	case machines.StateSleeping:
		return "sleeping"
	case machines.StateHibernated:
		return "hibernated"
	case machines.StateReclaimed:
		return "reclaimed"
	case machines.StateWaking:
		return "waking"
	case machines.StateError:
		return "error"
	case machines.StateDeleting, machines.StateDeleted:
		return "deleting"
	}
	return string(state)
}

// AdminMachineCounts counts a workspace's non-deleted machines by display status and sums the
// memory of awake ones (machines.Size.MemoryGB); capGB is the plan's memory cap.
func (d *DB) AdminMachineCounts(ctx context.Context, workspaceID string) (byStatus map[string]int, total, awakeMemGB, capGB int, err error) {
	byStatus = map[string]int{}
	rows, err := d.pool.Query(ctx, `
		SELECT m.state, m.size,
			EXISTS (SELECT 1 FROM machine_leases l WHERE l.machine_id = m.id AND l.released_at IS NULL AND l.expires_at > NOW()),
			count(*)
		FROM machines m
		WHERE m.workspace_id = $1 AND m.deleted_at IS NULL AND m.state <> 'deleted'
		GROUP BY 1, 2, 3
	`, workspaceID)
	if err != nil {
		return byStatus, 0, 0, 0, fmt.Errorf("count machines: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var state, size string
		var leased bool
		var n int
		if err := rows.Scan(&state, &size, &leased, &n); err != nil {
			return byStatus, 0, 0, 0, err
		}
		st := machines.State(state)
		byStatus[DisplayStatusFor(st, leased)] += n
		total += n
		if st.Awake() {
			if sz, ok := machines.SizeByID(size); ok {
				awakeMemGB += sz.MemoryGB * n
			}
		}
	}
	if err := rows.Err(); err != nil {
		return byStatus, 0, 0, 0, err
	}
	err = d.pool.QueryRow(ctx, `
		SELECT COALESCE((SELECT p.memory_cap_gb FROM billing_accounts a JOIN billing_plans p ON p.id = a.plan_id WHERE a.workspace_id = $1), 0)
	`, workspaceID).Scan(&capGB)
	if err != nil {
		return byStatus, total, awakeMemGB, 0, fmt.Errorf("read memory cap: %w", err)
	}
	return byStatus, total, awakeMemGB, capGB, nil
}

// AdminBillingTotals sums the billing ledger in [from, to): machine-minutes and machine cost
// (machine_time entries) and model cost (model_usage entries). Debits are stored negative;
// totals are reported as positive spend.
func (d *DB) AdminBillingTotals(ctx context.Context, workspaceID string, from, to time.Time) (machineMinutes, machineMicros, modelMicros int64, err error) {
	err = d.pool.QueryRow(ctx, `
		SELECT
			COALESCE(sum(machine_minutes) FILTER (WHERE entry_type = 'machine_time'), 0)::bigint,
			COALESCE(-sum(amount_micros) FILTER (WHERE entry_type = 'machine_time'), 0)::bigint,
			COALESCE(-sum(amount_micros) FILTER (WHERE entry_type = 'model_usage'), 0)::bigint
		FROM billing_ledger
		WHERE workspace_id = $1 AND created_at >= $2 AND created_at < $3
	`, workspaceID, from, to).Scan(&machineMinutes, &machineMicros, &modelMicros)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("sum billing ledger: %w", err)
	}
	return machineMinutes, machineMicros, modelMicros, nil
}

// AdminMachineNames maps machine ids to names (deleted machines included).
func (d *DB) AdminMachineNames(ctx context.Context, workspaceID string, ids []string) (map[string]string, error) {
	out := make(map[string]string, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT id, name FROM machines WHERE id = ANY($1) AND ($2 = '' OR workspace_id = $2)`, ids, workspaceID)
	if err != nil {
		return out, fmt.Errorf("machine names: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			return out, err
		}
		out[id] = name
	}
	return out, rows.Err()
}

// MachineIDForTarget returns the managed machine behind a target ("" for persistent devboxes).
func (d *DB) MachineIDForTarget(ctx context.Context, targetID string) (string, error) {
	var id string
	err := d.pool.QueryRow(ctx, `SELECT id FROM machines WHERE target_id = $1 AND deleted_at IS NULL LIMIT 1`, targetID).Scan(&id)
	if err != nil {
		if mapNotFound(err) == ErrNotFound {
			return "", nil
		}
		return "", err
	}
	return id, nil
}

// TargetKind returns a target's kind (local|ssh|docker), "" when unknown.
func (d *DB) TargetKind(ctx context.Context, targetID string) (string, error) {
	var kind string
	err := d.pool.QueryRow(ctx, `SELECT kind FROM execution_targets WHERE id = $1`, targetID).Scan(&kind)
	if err != nil {
		if mapNotFound(err) == ErrNotFound {
			return "", nil
		}
		return "", err
	}
	return kind, nil
}

// TurnCostMicros returns the harness-reported cost of a turn in micro-USD (turn_usage), false
// when none was recorded.
func (d *DB) TurnCostMicros(ctx context.Context, turnID string) (int64, bool, error) {
	var micros *int64
	err := d.pool.QueryRow(ctx, `SELECT round(sum(cost_usd) * 1000000)::bigint FROM turn_usage WHERE turn_id = $1`, turnID).Scan(&micros)
	if err != nil {
		return 0, false, err
	}
	if micros == nil {
		return 0, false, nil
	}
	return *micros, true, nil
}

// AdminMachine is one row of GET /api/admin/machines (the list shape of MachineDetail).
type AdminMachine struct {
	machines.Machine
	DisplayStatus   string           `json:"displayStatus"`
	ActiveLeases    []machines.Lease `json:"activeLeases"`
	SleepsInSeconds *int64           `json:"sleepsInSeconds"`
	HibernatesAt    *time.Time       `json:"hibernatesAt,omitempty"`
	ReclaimsAt      *time.Time       `json:"reclaimsAt,omitempty"`
	ThreadIDs       []string         `json:"threadIds,omitempty"`
	LatestMetrics   any              `json:"latestMetrics,omitempty"`
}

// ListAdminMachines lists a workspace's non-deleted machines with their active leases and
// display status, newest first. policy computes sleepsInSeconds / hibernatesAt / reclaimsAt.
func (d *DB) ListAdminMachines(ctx context.Context, workspaceID string, policy machines.Policy) ([]AdminMachine, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, workspace_id, owner_user_id, COALESCE(project_id, ''), environment_id, COALESCE(target_id, ''), name, provider,
			pool_node_id, size, image, state, state_reason, state_version, generation, desired_state, keep_awake_until,
			last_active_at, awake_since, slept_at, hibernated_at, reclaimed_at, last_checkpoint_id, prebuild_id, error,
			metadata, created_at, updated_at
		FROM machines
		WHERE workspace_id = $1 AND deleted_at IS NULL AND state <> 'deleted'
		ORDER BY created_at DESC, id DESC
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list machines: %w", err)
	}
	var out []AdminMachine
	var ids []string
	for rows.Next() {
		var m machines.Machine
		var provider, state, desired string
		var rawMeta []byte
		if err := rows.Scan(&m.ID, &m.WorkspaceID, &m.OwnerUserID, &m.ProjectID, &m.EnvironmentID, &m.TargetID, &m.Name, &provider,
			&m.PoolNodeID, &m.Size, &m.Image, &state, &m.StateReason, &m.StateVersion, &m.Generation, &desired, &m.KeepAwakeUntil,
			&m.LastActiveAt, &m.AwakeSince, &m.SleptAt, &m.HibernatedAt, &m.ReclaimedAt, &m.LastCheckpointID, &m.PrebuildID, &m.Error,
			&rawMeta, &m.CreatedAt, &m.UpdatedAt); err != nil {
			rows.Close()
			return nil, err
		}
		m.Provider, m.State, m.DesiredState = machines.ProviderID(provider), machines.State(state), machines.State(desired)
		m.NodeID = machines.NodeIDFor(m.ID)
		if len(rawMeta) > 0 {
			_ = json.Unmarshal(rawMeta, &m.Metadata)
		}
		if len(m.Metadata) == 0 {
			m.Metadata = nil
		}
		out = append(out, AdminMachine{Machine: m, ActiveLeases: []machines.Lease{}})
		ids = append(ids, m.ID)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return []AdminMachine{}, nil
	}

	idx := make(map[string]int, len(out))
	for i, m := range out {
		idx[m.ID] = i
	}
	lrows, err := d.pool.Query(ctx, `
		SELECT id, machine_id, kind, holder, generation, expires_at, max_until, created_at
		FROM machine_leases
		WHERE machine_id = ANY($1) AND released_at IS NULL AND expires_at > NOW()
		ORDER BY created_at
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("list machine leases: %w", err)
	}
	for lrows.Next() {
		var l machines.Lease
		var kind string
		if err := lrows.Scan(&l.ID, &l.MachineID, &kind, &l.Holder, &l.Generation, &l.ExpiresAt, &l.MaxUntil, &l.CreatedAt); err != nil {
			lrows.Close()
			return nil, err
		}
		l.Kind = machines.LeaseKind(kind)
		if i, ok := idx[l.MachineID]; ok {
			out[i].ActiveLeases = append(out[i].ActiveLeases, l)
		}
	}
	lrows.Close()
	if err := lrows.Err(); err != nil {
		return nil, err
	}

	trows, err := d.pool.Query(ctx, `
		SELECT m.id, t.id FROM machines m JOIN threads t ON t.target_id = m.target_id
		WHERE m.id = ANY($1) ORDER BY t.last_activity_at DESC
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("list machine threads: %w", err)
	}
	for trows.Next() {
		var mid, tid string
		if err := trows.Scan(&mid, &tid); err != nil {
			trows.Close()
			return nil, err
		}
		if i, ok := idx[mid]; ok {
			out[i].ThreadIDs = append(out[i].ThreadIDs, tid)
		}
	}
	trows.Close()
	if err := trows.Err(); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	for i := range out {
		m := &out[i]
		m.DisplayStatus = DisplayStatusFor(m.State, len(m.ActiveLeases) > 0)
		if m.DisplayStatus == "idle" {
			secs := int64(m.LastActiveAt.Add(policy.IdleSleepAfter).Sub(now).Seconds())
			if secs < 0 {
				secs = 0
			}
			m.SleepsInSeconds = &secs
		}
		if m.SleptAt != nil && m.State.Asleep() {
			if m.State == machines.StateSleeping {
				h := m.SleptAt.Add(policy.HibernateAfter)
				m.HibernatesAt = &h
			}
			if m.State != machines.StateReclaimed {
				r := m.SleptAt.Add(policy.ReclaimAfter)
				m.ReclaimsAt = &r
			}
		}
	}
	return out, nil
}
