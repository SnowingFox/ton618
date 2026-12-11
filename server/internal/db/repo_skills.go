package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const skillColumns = `id, workspace_id, owner_user_id, scope, name, description, source, content, files, enabled, created_at, updated_at`

func scanSkill(row pgx.Row) (protocol.WorkspaceSkill, error) {
	var s protocol.WorkspaceSkill
	var rawFiles []byte
	var createdAt, updatedAt time.Time
	err := row.Scan(
		&s.ID, &s.WorkspaceID, &s.OwnerUserID, &s.Scope, &s.Name, &s.Description,
		&s.Source, &s.Content, &rawFiles, &s.Enabled, &createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.WorkspaceSkill{}, mapNotFound(err)
	}
	if len(rawFiles) > 0 {
		files := map[string]string{}
		if json.Unmarshal(rawFiles, &files) == nil && len(files) > 0 {
			s.Files = files
		}
	}
	s.CreatedAt = formatTS(createdAt)
	s.UpdatedAt = formatTS(updatedAt)
	return s, nil
}

// UpsertWorkspaceSkill inserts or updates a skill by (workspace_id, scope, owner_user_id, name).
func (d *DB) UpsertWorkspaceSkill(ctx context.Context, s protocol.WorkspaceSkill) (protocol.WorkspaceSkill, error) {
	if s.ID == "" {
		s.ID = uuid.NewString()
	}
	if s.WorkspaceID == "" {
		s.WorkspaceID = DefaultWorkspaceID
	}
	if s.Scope != "personal" {
		s.Scope = "workspace"
		s.OwnerUserID = ""
	}
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" {
		return protocol.WorkspaceSkill{}, fmt.Errorf("skill name is required")
	}
	if s.Source == "" {
		s.Source = "manual"
	}
	files := s.Files
	if files == nil {
		files = map[string]string{}
	}
	filesJSON, err := json.Marshal(files)
	if err != nil {
		return protocol.WorkspaceSkill{}, fmt.Errorf("marshal skill files: %w", err)
	}
	now := time.Now().UTC()
	out, err := scanSkill(d.pool.QueryRow(ctx, `
		INSERT INTO workspace_skills (id, workspace_id, owner_user_id, scope, name, description, source, content, files, enabled, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $11)
		ON CONFLICT (workspace_id, scope, owner_user_id, name) DO UPDATE SET
			description = EXCLUDED.description,
			source = EXCLUDED.source,
			content = EXCLUDED.content,
			files = EXCLUDED.files,
			enabled = EXCLUDED.enabled,
			updated_at = EXCLUDED.updated_at
		RETURNING `+skillColumns,
		s.ID, s.WorkspaceID, s.OwnerUserID, s.Scope, s.Name, s.Description, s.Source, s.Content, filesJSON, s.Enabled, now,
	))
	if err != nil {
		return protocol.WorkspaceSkill{}, fmt.Errorf("upsert workspace skill: %w", err)
	}
	return out, nil
}

func (d *DB) GetWorkspaceSkill(ctx context.Context, id string) (protocol.WorkspaceSkill, error) {
	return scanSkill(d.pool.QueryRow(ctx, `SELECT `+skillColumns+` FROM workspace_skills WHERE id = $1`, id))
}

func (d *DB) ListWorkspaceSkillsForUser(ctx context.Context, workspaceID, userID string) ([]protocol.WorkspaceSkill, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+skillColumns+`
		FROM workspace_skills
		WHERE workspace_id = $1
			AND (scope = 'workspace' OR ($2 <> '' AND scope = 'personal' AND owner_user_id = $2))
		ORDER BY scope DESC, name ASC
	`, workspaceID, userID)
	if err != nil {
		return nil, fmt.Errorf("list workspace skills: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.WorkspaceSkill, 0)
	for rows.Next() {
		s, err := scanSkill(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) UpdateWorkspaceSkill(ctx context.Context, id string, enabled *bool, scope *string, description *string, content *string) (protocol.WorkspaceSkill, error) {
	return scanSkill(d.pool.QueryRow(ctx, `
		UPDATE workspace_skills SET
			enabled = COALESCE($2, enabled),
			scope = COALESCE($3, scope),
			description = COALESCE($4, description),
			content = COALESCE($5, content),
			updated_at = NOW()
		WHERE id = $1
		RETURNING `+skillColumns, id, enabled, scope, description, content))
}

func (d *DB) DeleteWorkspaceSkill(ctx context.Context, id string) error {
	ct, err := d.pool.Exec(ctx, `DELETE FROM workspace_skills WHERE id = $1`, id)
	if err != nil {
		return fmt.Errorf("delete workspace skill: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
