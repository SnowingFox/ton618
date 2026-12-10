package db

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (d *DB) CreateTarget(ctx context.Context, t protocol.ExecutionTarget) (protocol.ExecutionTarget, error) {
	if t.ID == "" {
		t.ID = uuid.NewString()
	}
	if t.WorkspaceID == "" {
		t.WorkspaceID = DefaultWorkspaceID
	}
	if t.NodeID == "" {
		t.NodeID = DefaultLocalNodeID
	}
	if t.Status == "" {
		t.Status = protocol.TargetStatusUnknown
	}
	if t.Harnesses == nil {
		t.Harnesses = []protocol.HarnessProbeInfo{}
	}
	if t.Env == nil {
		t.Env = map[string]string{}
	}

	var sshJSON, dockerJSON []byte
	var err error
	if t.SSH != nil {
		sshJSON, err = json.Marshal(t.SSH)
		if err != nil {
			return protocol.ExecutionTarget{}, fmt.Errorf("marshal ssh config: %w", err)
		}
	}
	if t.Docker != nil {
		dockerJSON, err = json.Marshal(t.Docker)
		if err != nil {
			return protocol.ExecutionTarget{}, fmt.Errorf("marshal docker config: %w", err)
		}
	}
	harnessesJSON, err := json.Marshal(t.Harnesses)
	if err != nil {
		return protocol.ExecutionTarget{}, fmt.Errorf("marshal target harnesses: %w", err)
	}
	envJSON, err := json.Marshal(t.Env)
	if err != nil {
		return protocol.ExecutionTarget{}, fmt.Errorf("marshal target env: %w", err)
	}

	now := time.Now().UTC()
	var kind, status string
	var rawSSH, rawDocker, rawHarnesses, rawEnv []byte
	var lastProbedAt *time.Time
	var createdAt, updatedAt time.Time

	err = d.pool.QueryRow(ctx, `
		INSERT INTO execution_targets (
			id, workspace_id, node_id, name, kind, status, default_cwd,
			ssh_config, docker_config, harnesses, env, error, is_default,
			last_probed_at, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, NULL, $14, $14)
		RETURNING id, workspace_id, node_id, name, kind, status, default_cwd,
			ssh_config, docker_config, harnesses, env, error, is_default,
			last_probed_at, created_at, updated_at,
			COALESCE((SELECT m.id FROM machines m WHERE m.target_id = execution_targets.id AND m.deleted_at IS NULL LIMIT 1), '')
	`, t.ID, t.WorkspaceID, t.NodeID, t.Name, string(t.Kind), string(t.Status), t.DefaultCwd,
		sshJSON, dockerJSON, harnessesJSON, envJSON, t.Error, t.IsDefault, now).Scan(
		&t.ID, &t.WorkspaceID, &t.NodeID, &t.Name, &kind, &status, &t.DefaultCwd,
		&rawSSH, &rawDocker, &rawHarnesses, &rawEnv, &t.Error, &t.IsDefault,
		&lastProbedAt, &createdAt, &updatedAt, &t.MachineID,
	)
	if err != nil {
		return protocol.ExecutionTarget{}, fmt.Errorf("create target: %w", err)
	}
	return hydrateTarget(t, kind, status, rawSSH, rawDocker, rawHarnesses, rawEnv, lastProbedAt, createdAt, updatedAt), nil
}

func (d *DB) GetTarget(ctx context.Context, id string) (protocol.ExecutionTarget, error) {
	var t protocol.ExecutionTarget
	var kind, status string
	var rawSSH, rawDocker, rawHarnesses, rawEnv []byte
	var lastProbedAt *time.Time
	var createdAt, updatedAt time.Time

	err := d.pool.QueryRow(ctx, `
		SELECT id, workspace_id, node_id, name, kind, status, default_cwd,
			ssh_config, docker_config, harnesses, env, error, is_default,
			last_probed_at, created_at, updated_at,
			COALESCE((SELECT m.id FROM machines m WHERE m.target_id = execution_targets.id AND m.deleted_at IS NULL LIMIT 1), '')
		FROM execution_targets WHERE id = $1
	`, id).Scan(
		&t.ID, &t.WorkspaceID, &t.NodeID, &t.Name, &kind, &status, &t.DefaultCwd,
		&rawSSH, &rawDocker, &rawHarnesses, &rawEnv, &t.Error, &t.IsDefault,
		&lastProbedAt, &createdAt, &updatedAt, &t.MachineID,
	)
	if err != nil {
		return protocol.ExecutionTarget{}, mapNotFound(err)
	}
	return hydrateTarget(t, kind, status, rawSSH, rawDocker, rawHarnesses, rawEnv, lastProbedAt, createdAt, updatedAt), nil
}

func (d *DB) ListTargets(ctx context.Context, workspaceID string) ([]protocol.ExecutionTarget, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, workspace_id, node_id, name, kind, status, default_cwd,
			ssh_config, docker_config, harnesses, env, error, is_default,
			last_probed_at, created_at, updated_at,
			COALESCE((SELECT m.id FROM machines m WHERE m.target_id = execution_targets.id AND m.deleted_at IS NULL LIMIT 1), '')
		FROM execution_targets WHERE workspace_id = $1 ORDER BY is_default DESC, created_at ASC
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list targets: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.ExecutionTarget, 0)
	for rows.Next() {
		var t protocol.ExecutionTarget
		var kind, status string
		var rawSSH, rawDocker, rawHarnesses, rawEnv []byte
		var lastProbedAt *time.Time
		var createdAt, updatedAt time.Time
		if err := rows.Scan(
			&t.ID, &t.WorkspaceID, &t.NodeID, &t.Name, &kind, &status, &t.DefaultCwd,
			&rawSSH, &rawDocker, &rawHarnesses, &rawEnv, &t.Error, &t.IsDefault,
			&lastProbedAt, &createdAt, &updatedAt, &t.MachineID,
		); err != nil {
			return nil, fmt.Errorf("scan target: %w", err)
		}
		out = append(out, hydrateTarget(t, kind, status, rawSSH, rawDocker, rawHarnesses, rawEnv, lastProbedAt, createdAt, updatedAt))
	}
	return out, rows.Err()
}

func (d *DB) UpdateTarget(ctx context.Context, t protocol.ExecutionTarget) (protocol.ExecutionTarget, error) {
	var sshJSON, dockerJSON []byte
	var err error
	if t.SSH != nil {
		sshJSON, err = json.Marshal(t.SSH)
		if err != nil {
			return protocol.ExecutionTarget{}, fmt.Errorf("marshal ssh config: %w", err)
		}
	}
	if t.Docker != nil {
		dockerJSON, err = json.Marshal(t.Docker)
		if err != nil {
			return protocol.ExecutionTarget{}, fmt.Errorf("marshal docker config: %w", err)
		}
	}
	env := t.Env
	if env == nil {
		env = map[string]string{}
	}
	envJSON, err := json.Marshal(env)
	if err != nil {
		return protocol.ExecutionTarget{}, fmt.Errorf("marshal target env: %w", err)
	}

	now := time.Now().UTC()
	var kind, status string
	var rawSSH, rawDocker, rawHarnesses, rawEnv []byte
	var lastProbedAt *time.Time
	var createdAt, updatedAt time.Time

	err = d.pool.QueryRow(ctx, `
		UPDATE execution_targets
		SET name = $2, node_id = $3, kind = $4, status = $5, default_cwd = $6,
			ssh_config = $7, docker_config = $8, env = $9, error = $10, is_default = $11, updated_at = $12
		WHERE id = $1
		RETURNING id, workspace_id, node_id, name, kind, status, default_cwd,
			ssh_config, docker_config, harnesses, env, error, is_default,
			last_probed_at, created_at, updated_at,
			COALESCE((SELECT m.id FROM machines m WHERE m.target_id = execution_targets.id AND m.deleted_at IS NULL LIMIT 1), '')
	`, t.ID, t.Name, t.NodeID, string(t.Kind), string(t.Status), t.DefaultCwd,
		sshJSON, dockerJSON, envJSON, t.Error, t.IsDefault, now).Scan(
		&t.ID, &t.WorkspaceID, &t.NodeID, &t.Name, &kind, &status, &t.DefaultCwd,
		&rawSSH, &rawDocker, &rawHarnesses, &rawEnv, &t.Error, &t.IsDefault,
		&lastProbedAt, &createdAt, &updatedAt, &t.MachineID,
	)
	if err != nil {
		return protocol.ExecutionTarget{}, mapNotFound(err)
	}
	return hydrateTarget(t, kind, status, rawSSH, rawDocker, rawHarnesses, rawEnv, lastProbedAt, createdAt, updatedAt), nil
}

// UpdateTargetProbe updates the cached target status, probe error, harness probes, and last_probed_at timestamp.
func (d *DB) UpdateTargetProbe(ctx context.Context, id string, status protocol.TargetStatus, probeErr string, harnesses []protocol.HarnessProbeInfo) (protocol.ExecutionTarget, error) {
	if harnesses == nil {
		harnesses = []protocol.HarnessProbeInfo{}
	}
	harnessesJSON, err := json.Marshal(harnesses)
	if err != nil {
		return protocol.ExecutionTarget{}, fmt.Errorf("marshal probe harnesses: %w", err)
	}

	now := time.Now().UTC()
	var t protocol.ExecutionTarget
	var kind, st string
	var rawSSH, rawDocker, rawHarnesses, rawEnv []byte
	var lastProbedAt *time.Time
	var createdAt, updatedAt time.Time

	err = d.pool.QueryRow(ctx, `
		UPDATE execution_targets
		SET status = $2, error = $3, harnesses = $4, last_probed_at = $5, updated_at = $5
		WHERE id = $1
		RETURNING id, workspace_id, node_id, name, kind, status, default_cwd,
			ssh_config, docker_config, harnesses, env, error, is_default,
			last_probed_at, created_at, updated_at,
			COALESCE((SELECT m.id FROM machines m WHERE m.target_id = execution_targets.id AND m.deleted_at IS NULL LIMIT 1), '')
	`, id, string(status), probeErr, harnessesJSON, now).Scan(
		&t.ID, &t.WorkspaceID, &t.NodeID, &t.Name, &kind, &st, &t.DefaultCwd,
		&rawSSH, &rawDocker, &rawHarnesses, &rawEnv, &t.Error, &t.IsDefault,
		&lastProbedAt, &createdAt, &updatedAt, &t.MachineID,
	)
	if err != nil {
		return protocol.ExecutionTarget{}, mapNotFound(err)
	}
	return hydrateTarget(t, kind, st, rawSSH, rawDocker, rawHarnesses, rawEnv, lastProbedAt, createdAt, updatedAt), nil
}

func (d *DB) DeleteTarget(ctx context.Context, id string) error {
	ct, err := d.pool.Exec(ctx, `DELETE FROM execution_targets WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete target: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func hydrateTarget(
	t protocol.ExecutionTarget,
	kind, status string,
	rawSSH, rawDocker, rawHarnesses, rawEnv []byte,
	lastProbedAt *time.Time,
	createdAt, updatedAt time.Time,
) protocol.ExecutionTarget {
	t.Kind = protocol.TargetKind(kind)
	t.Status = protocol.TargetStatus(status)
	if len(rawSSH) > 0 && string(rawSSH) != "null" {
		var s protocol.SSHTargetConfig
		if json.Unmarshal(rawSSH, &s) == nil {
			t.SSH = &s
		}
	}
	if len(rawDocker) > 0 && string(rawDocker) != "null" {
		var dc protocol.DockerTargetConfig
		if json.Unmarshal(rawDocker, &dc) == nil {
			t.Docker = &dc
		}
	}
	t.Harnesses = []protocol.HarnessProbeInfo{}
	if len(rawHarnesses) > 0 {
		_ = json.Unmarshal(rawHarnesses, &t.Harnesses)
	}
	if len(rawEnv) > 0 {
		envMap := map[string]string{}
		if json.Unmarshal(rawEnv, &envMap) == nil && len(envMap) > 0 {
			t.Env = envMap
		}
	}
	t.LastProbedAt = formatOptionalTS(lastProbedAt)
	t.CreatedAt = formatTS(createdAt)
	t.UpdatedAt = formatTS(updatedAt)
	return t
}
