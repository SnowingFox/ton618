package db

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// SetOnProvider tells the store which addresses are on the server's code provider (TON-534). A project with another address, or
// with none, is a folder on one computer (Project.LocalFolder). Without it only a missing address makes one.
func (d *DB) SetOnProvider(on func(repoURL string) bool) { d.onProvider.Store(&on) }

func (d *DB) isLocalFolder(repoURL string) bool {
	repoURL = strings.TrimSpace(repoURL)
	if on := d.onProvider.Load(); on != nil {
		return !(*on)(repoURL)
	}
	return repoURL == ""
}

// leaveRemovedComputer takes the projects off a computer that is being removed. A folder on it goes nowhere else
// (protocol.Project.PlaceProblem), every other project goes to fallbackID.
func (d *DB) leaveRemovedComputer(ctx context.Context, tx pgx.Tx, id, fallbackID string) error {
	rows, err := tx.Query(ctx, `SELECT id, repo_url FROM projects WHERE target_id = $1 FOR UPDATE`, id)
	if err != nil {
		return fmt.Errorf("projects of the removed target: %w", err)
	}
	folders := []string{}
	var projectID, repoURL string
	if _, err := pgx.ForEachRow(rows, []any{&projectID, &repoURL}, func() error {
		if d.isLocalFolder(repoURL) {
			folders = append(folders, projectID)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("projects of the removed target: %w", err)
	}
	if _, err := tx.Exec(ctx, `UPDATE projects SET target_id = CASE WHEN id = ANY($3) THEN NULL ELSE $1 END, updated_at = NOW()
		WHERE target_id = $2`, fallbackID, id, folders); err != nil {
		return fmt.Errorf("reassign projects from deleted target: %w", err)
	}
	return nil
}
