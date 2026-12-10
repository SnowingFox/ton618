package db

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (d *DB) CreateProject(ctx context.Context, p protocol.Project) (protocol.Project, error) {
	if p.ID == "" {
		p.ID = uuid.NewString()
	}
	if p.WorkspaceID == "" {
		p.WorkspaceID = DefaultWorkspaceID
	}
	if p.TargetID == "" {
		p.TargetID = DefaultLocalTargetID
	}
	now := time.Now().UTC()
	var defaultHarness string
	var createdAt, updatedAt time.Time

	err := d.pool.QueryRow(ctx, `
		INSERT INTO projects (
			id, workspace_id, target_id, name, slug, description, cwd,
			default_branch, default_harness, default_model_key, default_route_id,
			setup_script, instructions, color, archived, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $16)
		RETURNING id, workspace_id, target_id, name, slug, description, cwd,
			default_branch, default_harness, default_model_key, default_route_id,
			setup_script, instructions, color, archived, created_at, updated_at
	`, p.ID, p.WorkspaceID, p.TargetID, p.Name, p.Slug, p.Description, p.Cwd,
		p.DefaultBranch, string(p.DefaultHarness), p.DefaultModelKey, p.DefaultRouteID,
		p.SetupScript, p.Instructions, p.Color, p.Archived, now).Scan(
		&p.ID, &p.WorkspaceID, &p.TargetID, &p.Name, &p.Slug, &p.Description, &p.Cwd,
		&p.DefaultBranch, &defaultHarness, &p.DefaultModelKey, &p.DefaultRouteID,
		&p.SetupScript, &p.Instructions, &p.Color, &p.Archived, &createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.Project{}, fmt.Errorf("create project: %w", err)
	}
	p.DefaultHarness = protocol.HarnessID(defaultHarness)
	p.CreatedAt = formatTS(createdAt)
	p.UpdatedAt = formatTS(updatedAt)
	return p, nil
}

func (d *DB) GetProject(ctx context.Context, id string) (protocol.Project, error) {
	var p protocol.Project
	var defaultHarness string
	var createdAt, updatedAt time.Time

	err := d.pool.QueryRow(ctx, `
		SELECT id, workspace_id, target_id, name, slug, description, cwd,
			default_branch, default_harness, default_model_key, default_route_id,
			setup_script, instructions, color, archived, created_at, updated_at
		FROM projects WHERE id = $1
	`, id).Scan(
		&p.ID, &p.WorkspaceID, &p.TargetID, &p.Name, &p.Slug, &p.Description, &p.Cwd,
		&p.DefaultBranch, &defaultHarness, &p.DefaultModelKey, &p.DefaultRouteID,
		&p.SetupScript, &p.Instructions, &p.Color, &p.Archived, &createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.Project{}, mapNotFound(err)
	}
	p.DefaultHarness = protocol.HarnessID(defaultHarness)
	p.CreatedAt = formatTS(createdAt)
	p.UpdatedAt = formatTS(updatedAt)
	return p, nil
}

func (d *DB) ListProjects(ctx context.Context, workspaceID string, includeArchived bool) ([]protocol.Project, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, workspace_id, target_id, name, slug, description, cwd,
			default_branch, default_harness, default_model_key, default_route_id,
			setup_script, instructions, color, archived, created_at, updated_at
		FROM projects
		WHERE workspace_id = $1 AND ($2 OR archived = FALSE)
		ORDER BY updated_at DESC, created_at DESC
	`, workspaceID, includeArchived)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.Project, 0)
	for rows.Next() {
		var p protocol.Project
		var defaultHarness string
		var createdAt, updatedAt time.Time
		if err := rows.Scan(
			&p.ID, &p.WorkspaceID, &p.TargetID, &p.Name, &p.Slug, &p.Description, &p.Cwd,
			&p.DefaultBranch, &defaultHarness, &p.DefaultModelKey, &p.DefaultRouteID,
			&p.SetupScript, &p.Instructions, &p.Color, &p.Archived, &createdAt, &updatedAt,
		); err != nil {
			return nil, fmt.Errorf("scan project: %w", err)
		}
		p.DefaultHarness = protocol.HarnessID(defaultHarness)
		p.CreatedAt = formatTS(createdAt)
		p.UpdatedAt = formatTS(updatedAt)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (d *DB) UpdateProject(ctx context.Context, p protocol.Project) (protocol.Project, error) {
	now := time.Now().UTC()
	var defaultHarness string
	var createdAt, updatedAt time.Time

	err := d.pool.QueryRow(ctx, `
		UPDATE projects
		SET target_id = $2, name = $3, slug = $4, description = $5, cwd = $6,
			default_branch = $7, default_harness = $8, default_model_key = $9, default_route_id = $10,
			setup_script = $11, instructions = $12, color = $13, archived = $14, updated_at = $15
		WHERE id = $1
		RETURNING id, workspace_id, target_id, name, slug, description, cwd,
			default_branch, default_harness, default_model_key, default_route_id,
			setup_script, instructions, color, archived, created_at, updated_at
	`, p.ID, p.TargetID, p.Name, p.Slug, p.Description, p.Cwd,
		p.DefaultBranch, string(p.DefaultHarness), p.DefaultModelKey, p.DefaultRouteID,
		p.SetupScript, p.Instructions, p.Color, p.Archived, now).Scan(
		&p.ID, &p.WorkspaceID, &p.TargetID, &p.Name, &p.Slug, &p.Description, &p.Cwd,
		&p.DefaultBranch, &defaultHarness, &p.DefaultModelKey, &p.DefaultRouteID,
		&p.SetupScript, &p.Instructions, &p.Color, &p.Archived, &createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.Project{}, mapNotFound(err)
	}
	p.DefaultHarness = protocol.HarnessID(defaultHarness)
	p.CreatedAt = formatTS(createdAt)
	p.UpdatedAt = formatTS(updatedAt)
	return p, nil
}

func (d *DB) DeleteProject(ctx context.Context, id string) error {
	ct, err := d.pool.Exec(ctx, `DELETE FROM projects WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete project: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
