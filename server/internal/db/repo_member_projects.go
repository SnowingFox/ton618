package db

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// ListMemberProjects returns the personal projects of the workspace's members other than exceptUserID,
// by person and name, with nothing from inside them (TON-408). Archived ones, and those of somebody who
// left the workspace, aren't in it.
func (d *DB) ListMemberProjects(ctx context.Context, workspaceID, exceptUserID string) ([]protocol.MemberProject, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT p.id, p.name, p.repo_url, u.id, COALESCE(NULLIF(u.name, ''), u.email), u.avatar_url, COALESCE(t.name, ''),
			GREATEST(p.updated_at, COALESCE((SELECT MAX(th.last_activity_at) FROM threads th WHERE th.project_id = p.id), p.updated_at))
		FROM projects p
		JOIN workspace_members m ON m.workspace_id = p.workspace_id AND m.user_id = p.only_user_id
		JOIN users u ON u.id = m.user_id
		LEFT JOIN execution_targets t ON t.id = p.target_id
		WHERE p.workspace_id = $1 AND p.only_user_id <> '' AND p.only_user_id <> $2 AND NOT p.archived
		ORDER BY 5, p.name, p.id`, workspaceID, exceptUserID)
	if err != nil {
		return nil, fmt.Errorf("list member projects: %w", err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (protocol.MemberProject, error) {
		var p protocol.MemberProject
		var used time.Time
		err := row.Scan(&p.ID, &p.Name, &p.RepoURL, &p.Person.UserID, &p.Person.Name, &p.Person.AvatarURL, &p.Machine, &used)
		p.RepoURL, p.LastUsedAt = target.SanitizeRemoteURL(p.RepoURL), formatTS(used)
		return p, err
	})
	if err != nil {
		return nil, fmt.Errorf("list member projects: %w", err)
	}
	return out, nil
}
