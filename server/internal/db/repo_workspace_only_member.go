package db

import "context"

// WorkspaceHasOnlyMember reports whether userID is the workspace's one member and nobody else is on
// the way in: an open email invitation or a usable invite link counts as a second person.
func (d *DB) WorkspaceHasOnlyMember(ctx context.Context, workspaceID, userID string) (bool, error) {
	var alone bool
	err := d.pool.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM workspace_members WHERE workspace_id = $1 AND user_id = $2)
			AND NOT EXISTS (SELECT 1 FROM workspace_members WHERE workspace_id = $1 AND user_id <> $2)
			AND NOT EXISTS (
				SELECT 1 FROM workspace_invitations
				WHERE workspace_id = $1 AND accepted_at IS NULL AND revoked_at IS NULL AND expires_at > NOW())
			AND NOT EXISTS (
				SELECT 1 FROM workspace_invite_links
				WHERE workspace_id = $1 AND revoked_at IS NULL AND expires_at > NOW()
					AND (max_uses IS NULL OR use_count < max_uses))`,
		workspaceID, userID).Scan(&alone)
	return alone, err
}
