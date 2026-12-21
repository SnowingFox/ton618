package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// GetProjectCheckoutPath returns where projectID is recorded as checked out on targetID and
// whether that is a kept pre-workbench (legacy) location. ErrNotFound when nothing is recorded.
func (d *DB) GetProjectCheckoutPath(ctx context.Context, projectID, targetID string) (string, bool, error) {
	var path string
	var legacy bool
	err := d.pool.QueryRow(ctx, `
		SELECT path, legacy FROM project_checkouts WHERE project_id = $1 AND target_id = $2
	`, projectID, targetID).Scan(&path, &legacy)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", false, ErrNotFound
		}
		return "", false, err
	}
	return path, legacy, nil
}

// PutProjectCheckoutPath records (or replaces) the checkout of a project on a target.
func (d *DB) PutProjectCheckoutPath(ctx context.Context, projectID, targetID, path string, legacy bool) error {
	if strings.TrimSpace(projectID) == "" || strings.TrimSpace(targetID) == "" || strings.TrimSpace(path) == "" {
		return errors.New("project checkout needs a project, a target and a path")
	}
	_, err := d.pool.Exec(ctx, `
		INSERT INTO project_checkouts (project_id, target_id, path, legacy)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (project_id, target_id)
		DO UPDATE SET path = EXCLUDED.path, legacy = EXCLUDED.legacy, updated_at = NOW()
	`, projectID, targetID, path, legacy)
	if err != nil {
		return fmt.Errorf("put project checkout: %w", err)
	}
	return nil
}

// DeleteProjectCheckout forgets a recorded checkout (its directory went away on the target).
func (d *DB) DeleteProjectCheckout(ctx context.Context, projectID, targetID string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM project_checkouts WHERE project_id = $1 AND target_id = $2`, projectID, targetID)
	return err
}

// SetThreadCheckoutStatus stores the thread's last checkout phase (nil clears it) without
// touching updated_at, so live progress never reorders thread lists.
func (d *DB) SetThreadCheckoutStatus(ctx context.Context, threadID string, st *protocol.ThreadCheckoutStatus) error {
	var raw []byte
	if st != nil {
		b, err := json.Marshal(st)
		if err != nil {
			return fmt.Errorf("marshal checkout status: %w", err)
		}
		raw = b
	}
	tag, err := d.pool.Exec(ctx, `UPDATE threads SET checkout_status = $2 WHERE id = $1`, threadID, raw)
	if err != nil {
		return fmt.Errorf("set thread checkout status: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ClearThreadCheckoutFailure clears the thread's checkout status only when it still is expected
// (the failure the caller saw), in one conditional write: a status written meanwhile, such as a
// newer failure, is kept. cleared reports whether a row changed (TON-346).
func (d *DB) ClearThreadCheckoutFailure(ctx context.Context, threadID string, expected protocol.ThreadCheckoutStatus) (bool, error) {
	raw, err := json.Marshal(expected)
	if err != nil {
		return false, fmt.Errorf("marshal checkout status: %w", err)
	}
	tag, err := d.pool.Exec(ctx, `UPDATE threads SET checkout_status = NULL
		WHERE id = $1 AND checkout_status = $2::jsonb AND checkout_status->>'phase' = 'error'`, threadID, raw)
	if err != nil {
		return false, fmt.Errorf("clear thread checkout failure: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// ProjectCheckoutRow is one recorded checkout (project_checkouts).
type ProjectCheckoutRow struct {
	ProjectID string
	TargetID  string
	Path      string
	Legacy    bool
	UpdatedAt time.Time
}

// ListProjectCheckouts returns the recorded checkouts of the given projects in one query,
// oldest first per project (stable display order).
func (d *DB) ListProjectCheckouts(ctx context.Context, projectIDs []string) ([]ProjectCheckoutRow, error) {
	if len(projectIDs) == 0 {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT project_id, target_id, path, legacy, updated_at
		FROM project_checkouts
		WHERE project_id = ANY($1)
		ORDER BY project_id, created_at ASC, target_id ASC
	`, projectIDs)
	if err != nil {
		return nil, fmt.Errorf("list project checkouts: %w", err)
	}
	defer rows.Close()
	out := make([]ProjectCheckoutRow, 0)
	for rows.Next() {
		var r ProjectCheckoutRow
		if err := rows.Scan(&r.ProjectID, &r.TargetID, &r.Path, &r.Legacy, &r.UpdatedAt); err != nil {
			return nil, fmt.Errorf("scan project checkout: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
