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
			setup_script, instructions, color, archived, sort_order, created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15,
			-- New projects append after every existing one (stable, never activity-based).
			CASE WHEN $17::int > 0 THEN $17::int
				ELSE COALESCE((SELECT MAX(sort_order) FROM projects WHERE workspace_id = $2), 0) + 1 END,
			$16, $16)
		RETURNING id, workspace_id, target_id, name, slug, description, cwd,
			default_branch, default_harness, default_model_key, default_route_id,
			setup_script, instructions, color, archived, sort_order, created_at, updated_at
	`, p.ID, p.WorkspaceID, p.TargetID, p.Name, p.Slug, p.Description, p.Cwd,
		p.DefaultBranch, string(p.DefaultHarness), p.DefaultModelKey, p.DefaultRouteID,
		p.SetupScript, p.Instructions, p.Color, p.Archived, now, p.SortOrder).Scan(
		&p.ID, &p.WorkspaceID, &p.TargetID, &p.Name, &p.Slug, &p.Description, &p.Cwd,
		&p.DefaultBranch, &defaultHarness, &p.DefaultModelKey, &p.DefaultRouteID,
		&p.SetupScript, &p.Instructions, &p.Color, &p.Archived, &p.SortOrder, &createdAt, &updatedAt,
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
			setup_script, instructions, color, archived, sort_order, created_at, updated_at
		FROM projects WHERE id = $1
	`, id).Scan(
		&p.ID, &p.WorkspaceID, &p.TargetID, &p.Name, &p.Slug, &p.Description, &p.Cwd,
		&p.DefaultBranch, &defaultHarness, &p.DefaultModelKey, &p.DefaultRouteID,
		&p.SetupScript, &p.Instructions, &p.Color, &p.Archived, &p.SortOrder, &createdAt, &updatedAt,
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
			setup_script, instructions, color, archived, sort_order, created_at, updated_at
		FROM projects
		WHERE workspace_id = $1 AND ($2 OR archived = FALSE)
		ORDER BY (sort_order <= 0) ASC, sort_order ASC, created_at ASC, id ASC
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
			&p.SetupScript, &p.Instructions, &p.Color, &p.Archived, &p.SortOrder, &createdAt, &updatedAt,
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
			setup_script = $11, instructions = $12, color = $13, archived = $14, updated_at = $15,
			sort_order = $16
		WHERE id = $1
		RETURNING id, workspace_id, target_id, name, slug, description, cwd,
			default_branch, default_harness, default_model_key, default_route_id,
			setup_script, instructions, color, archived, sort_order, created_at, updated_at
	`, p.ID, p.TargetID, p.Name, p.Slug, p.Description, p.Cwd,
		p.DefaultBranch, string(p.DefaultHarness), p.DefaultModelKey, p.DefaultRouteID,
		p.SetupScript, p.Instructions, p.Color, p.Archived, now, p.SortOrder).Scan(
		&p.ID, &p.WorkspaceID, &p.TargetID, &p.Name, &p.Slug, &p.Description, &p.Cwd,
		&p.DefaultBranch, &defaultHarness, &p.DefaultModelKey, &p.DefaultRouteID,
		&p.SetupScript, &p.Instructions, &p.Color, &p.Archived, &p.SortOrder, &createdAt, &updatedAt,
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

// ReorderProjects assigns sort_order 1..n to projectIDs in the given order (one transaction).
// Projects of the workspace not listed keep their relative order after the listed ones.
func (d *DB) ReorderProjects(ctx context.Context, workspaceID string, projectIDs []string) error {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin reorder projects: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	rows, err := tx.Query(ctx, `
		SELECT id FROM projects WHERE workspace_id = $1
		ORDER BY (sort_order <= 0) ASC, sort_order ASC, created_at ASC, id ASC
	`, workspaceID)
	if err != nil {
		return fmt.Errorf("list projects for reorder: %w", err)
	}
	existing := make([]string, 0, 16)
	known := make(map[string]bool)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return fmt.Errorf("scan project id: %w", err)
		}
		existing = append(existing, id)
		known[id] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}

	ordered := make([]string, 0, len(existing))
	placed := make(map[string]bool, len(existing))
	for _, id := range projectIDs {
		if known[id] && !placed[id] {
			ordered = append(ordered, id)
			placed[id] = true
		}
	}
	for _, id := range existing {
		if !placed[id] {
			ordered = append(ordered, id)
		}
	}
	for i, id := range ordered {
		if _, err := tx.Exec(ctx, `UPDATE projects SET sort_order = $2 WHERE id = $1`, id, i+1); err != nil {
			return fmt.Errorf("set project sort order: %w", err)
		}
	}
	return tx.Commit(ctx)
}
