package db

import (
	"context"
	"fmt"
)

// ReplaceUserGitHubToken runs replace on a user's sealed GitHub token while holding its row, and
// stores what it returns (nil = keep the row). A refresh token works once, so two servers that
// share this database (a hot reload keeps the old one draining) must never spend it twice: the
// second one waits here and then sees the pair the first one stored. ErrNotFound when the user
// has no token.
func (d *DB) ReplaceUserGitHubToken(ctx context.Context, userID string, replace func(UserGitHubTokenRow) (*UserGitHubTokenRow, error)) error {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("replace user github token: %w", err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var cur UserGitHubTokenRow
	if err := tx.QueryRow(ctx, `
		SELECT user_id, github_id, github_login, access_token_enc, refresh_token_enc, expires_at, refresh_expires_at, updated_at
		FROM user_github_tokens WHERE user_id = $1 FOR UPDATE
	`, userID).Scan(&cur.UserID, &cur.GitHubID, &cur.GitHubLogin, &cur.AccessTokenEnc, &cur.RefreshTokenEnc,
		&cur.ExpiresAt, &cur.RefreshExpiresAt, &cur.UpdatedAt); err != nil {
		return mapNotFound(err)
	}
	cur.ExpiresAt, cur.RefreshExpiresAt = utcPtr(cur.ExpiresAt), utcPtr(cur.RefreshExpiresAt)
	next, err := replace(cur)
	if err != nil || next == nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE user_github_tokens SET access_token_enc = $2, refresh_token_enc = $3, expires_at = $4, refresh_expires_at = $5, updated_at = NOW()
		WHERE user_id = $1
	`, userID, next.AccessTokenEnc, next.RefreshTokenEnc, utcPtr(next.ExpiresAt), utcPtr(next.RefreshExpiresAt)); err != nil {
		return fmt.Errorf("replace user github token: %w", err)
	}
	return tx.Commit(ctx)
}
