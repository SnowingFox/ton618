package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ModelConnectionRow mirrors model_connections. SecretEnc is SecretBox-sealed.
type ModelConnectionRow struct {
	ID           string
	WorkspaceID  string
	UserID       string
	Provider     string
	Label        string
	AccountLabel string
	PlanType     string
	Status       string
	LastError    string
	SecretEnc    []byte
	ExpiresAt    *time.Time
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

const modelConnectionCols = `id, workspace_id, user_id, provider, label, account_label, plan_type, status, last_error, secret_enc, expires_at, created_at, updated_at`

func scanModelConnection(row pgx.Row) (ModelConnectionRow, error) {
	var r ModelConnectionRow
	err := row.Scan(&r.ID, &r.WorkspaceID, &r.UserID, &r.Provider, &r.Label, &r.AccountLabel, &r.PlanType, &r.Status, &r.LastError,
		&r.SecretEnc, &r.ExpiresAt, &r.CreatedAt, &r.UpdatedAt)
	return r, err
}

// ListModelConnections lists a user's connections, oldest first (the order a thread tries them).
// provider "" lists every provider.
func (d *DB) ListModelConnections(ctx context.Context, userID, provider string) ([]ModelConnectionRow, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+modelConnectionCols+` FROM model_connections
		WHERE user_id = $1 AND ($2 = '' OR provider = $2) ORDER BY created_at, id`, userID, provider)
	if err != nil {
		return nil, fmt.Errorf("list model connections: %w", err)
	}
	defer rows.Close()
	out := []ModelConnectionRow{}
	for rows.Next() {
		r, err := scanModelConnection(rows)
		if err != nil {
			return nil, fmt.Errorf("scan model connection: %w", err)
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetModelConnection returns one connection; ErrNotFound when missing.
func (d *DB) GetModelConnection(ctx context.Context, id string) (ModelConnectionRow, error) {
	r, err := scanModelConnection(d.pool.QueryRow(ctx, `SELECT `+modelConnectionCols+` FROM model_connections WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return ModelConnectionRow{}, ErrNotFound
	}
	if err != nil {
		return ModelConnectionRow{}, fmt.Errorf("get model connection: %w", err)
	}
	return r, nil
}

// UpsertModelConnection inserts or replaces a connection (by id).
func (d *DB) UpsertModelConnection(ctx context.Context, r ModelConnectionRow) error {
	if r.ID == "" || r.UserID == "" || r.Provider == "" || len(r.SecretEnc) == 0 {
		return errors.New("model connection needs an id, a user, a provider and a secret")
	}
	if r.Status == "" {
		r.Status = "connected"
	}
	_, err := d.pool.Exec(ctx, `
		INSERT INTO model_connections (`+modelConnectionCols+`)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, NOW(), NOW())
		ON CONFLICT (id) DO UPDATE SET
			label = EXCLUDED.label, account_label = EXCLUDED.account_label, plan_type = EXCLUDED.plan_type,
			status = EXCLUDED.status, last_error = EXCLUDED.last_error, secret_enc = EXCLUDED.secret_enc,
			expires_at = EXCLUDED.expires_at, updated_at = NOW()
	`, r.ID, r.WorkspaceID, r.UserID, r.Provider, r.Label, r.AccountLabel, r.PlanType, r.Status, r.LastError, r.SecretEnc, r.ExpiresAt)
	if err != nil {
		return fmt.Errorf("upsert model connection: %w", err)
	}
	return nil
}

// SetModelConnectionStatus records a connection's health (e.g. needs_reconnect after a failed refresh).
func (d *DB) SetModelConnectionStatus(ctx context.Context, id, status, lastError string) error {
	if _, err := d.pool.Exec(ctx, `UPDATE model_connections SET status = $2, last_error = $3, updated_at = NOW() WHERE id = $1`,
		id, status, lastError); err != nil {
		return fmt.Errorf("set model connection status: %w", err)
	}
	return nil
}

// DeleteModelConnection removes a user's connection; ErrNotFound when it isn't theirs.
func (d *DB) DeleteModelConnection(ctx context.Context, id, userID string) error {
	tag, err := d.pool.Exec(ctx, `DELETE FROM model_connections WHERE id = $1 AND user_id = $2`, id, userID)
	if err != nil {
		return fmt.Errorf("delete model connection: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
