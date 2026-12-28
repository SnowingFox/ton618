package db

import (
	"context"
	"fmt"
	"strings"
)

// UserDisplay is a workspace member's display name and avatar URL.
// It intentionally excludes email and other PII.
type UserDisplay struct {
	Name      string
	AvatarURL string
}

// LookupWorkspaceUserDisplays batch-loads display names and avatar URLs for userIDs
// that are active members of workspaceID. Users outside workspaceID (or removed from it)
// are never returned, and emails are never selected or used as fallbacks.
func (d *DB) LookupWorkspaceUserDisplays(ctx context.Context, workspaceID string, userIDs []string) (map[string]UserDisplay, error) {
	if workspaceID == "" || len(userIDs) == 0 {
		return nil, nil
	}
	unique := make([]string, 0, len(userIDs))
	seen := make(map[string]bool, len(userIDs))
	for _, id := range userIDs {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return nil, nil
	}

	rows, err := d.pool.Query(ctx, `
		SELECT u.id, u.name, u.avatar_url
		FROM workspace_members m
		INNER JOIN users u ON u.id = m.user_id
		WHERE m.workspace_id = $1 AND u.id = ANY($2)
	`, workspaceID, unique)
	if err != nil {
		return nil, fmt.Errorf("lookup workspace user displays: %w", err)
	}
	defer rows.Close()

	out := make(map[string]UserDisplay, len(unique))
	for rows.Next() {
		var id, name, avatarURL string
		if err := rows.Scan(&id, &name, &avatarURL); err != nil {
			return nil, fmt.Errorf("scan workspace user display: %w", err)
		}
		out[id] = UserDisplay{
			Name:      strings.TrimSpace(name),
			AvatarURL: strings.TrimSpace(avatarURL),
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate workspace user displays: %w", err)
	}
	return out, nil
}
