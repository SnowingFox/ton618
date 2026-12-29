package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrTooManyRequests: this person has asked often enough for now.
var ErrTooManyRequests = errors.New("too many requests")

// EnterpriseRequest is what somebody wrote to ask about Enterprise. The names are those of today, "" when they are gone.
type EnterpriseRequest struct {
	ID            string    `json:"id"`
	CreatedAt     time.Time `json:"createdAt"`
	WorkspaceID   string    `json:"workspaceId"`
	WorkspaceName string    `json:"workspaceName"`
	UserID        string    `json:"userId"`
	UserName      string    `json:"userName"`
	UserEmail     string    `json:"userEmail"`
	Company       string    `json:"company"`
	Size          string    `json:"size"`
	Message       string    `json:"message"`
}

const enterpriseRequestSQL = `SELECT r.id, r.created_at, r.workspace_id, COALESCE(w.name, ''), r.user_id, COALESCE(u.name, ''), COALESCE(u.email, ''), r.company, r.size, r.message
	FROM enterprise_requests r LEFT JOIN workspaces w ON w.id = r.workspace_id LEFT JOIN users u ON u.id = r.user_id `

// AddEnterpriseRequest stores r unless its person has sent most of them within the last day (ErrTooManyRequests).
func (d *DB) AddEnterpriseRequest(ctx context.Context, r EnterpriseRequest, most int) (EnterpriseRequest, error) {
	var out EnterpriseRequest
	err := pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('ton618:enterprise_requests'), hashtext($1))`, r.UserID); err != nil {
			return fmt.Errorf("lock enterprise requests: %w", err)
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM enterprise_requests WHERE user_id = $1 AND created_at > NOW() - INTERVAL '1 day'`, r.UserID).Scan(&n); err != nil {
			return fmt.Errorf("count enterprise requests: %w", err)
		}
		if n >= most {
			return ErrTooManyRequests
		}
		if _, err := tx.Exec(ctx, `INSERT INTO enterprise_requests (id, workspace_id, user_id, company, size, message) VALUES ($1, $2, $3, $4, $5, $6)`,
			r.ID, r.WorkspaceID, r.UserID, r.Company, r.Size, r.Message); err != nil {
			return fmt.Errorf("store enterprise request: %w", err)
		}
		rows, err := tx.Query(ctx, enterpriseRequestSQL+`WHERE r.id = $1`, r.ID)
		if err == nil {
			out, err = pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[EnterpriseRequest])
		}
		return err
	})
	return out, err
}

// ListEnterpriseRequests is the newest first.
func (d *DB) ListEnterpriseRequests(ctx context.Context, limit int) ([]EnterpriseRequest, error) {
	rows, err := d.pool.Query(ctx, enterpriseRequestSQL+`ORDER BY r.created_at DESC, r.id LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list enterprise requests: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[EnterpriseRequest])
}
