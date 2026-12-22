package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// UserIDsWithGitHubAccount lists the users who connected a GitHub account, by its numeric id.
func (d *DB) UserIDsWithGitHubAccount(ctx context.Context, githubID int64) ([]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT user_id FROM user_github_tokens WHERE github_id = $1 ORDER BY user_id`, githubID)
	if err != nil {
		return nil, fmt.Errorf("list users of a github account: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
