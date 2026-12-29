package db

import (
	"context"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// SetOwnProfile stores the name and picture a person chose in Settings (TON-622). They stay when the person signs in
// again. nil leaves one as it is; an empty picture takes it away.
func (d *DB) SetOwnProfile(ctx context.Context, userID string, name, avatarURL *string) (protocol.User, error) {
	return scanUser(d.pool.QueryRow(ctx, `
		UPDATE users SET
			name = COALESCE($2, name), name_is_own = name_is_own OR $2::text IS NOT NULL,
			avatar_url = COALESCE($3, avatar_url), avatar_is_own = avatar_is_own OR $3::text IS NOT NULL,
			updated_at = NOW()
		WHERE id = $1
		RETURNING `+userColumns, userID, name, avatarURL))
}

// SyncUserProfile takes over what a sign-in says about a person, except what they chose themselves.
func (d *DB) SyncUserProfile(ctx context.Context, userID string, name, avatarURL *string) (protocol.User, error) {
	return scanUser(d.pool.QueryRow(ctx, `
		UPDATE users SET
			name = CASE WHEN name_is_own THEN name ELSE COALESCE(NULLIF($2, ''), name) END,
			avatar_url = CASE WHEN avatar_is_own THEN avatar_url ELSE COALESCE($3, avatar_url) END,
			updated_at = NOW()
		WHERE id = $1
		RETURNING `+userColumns, userID, name, avatarURL))
}
