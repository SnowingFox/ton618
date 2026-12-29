package db

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ModelHoldRow is an open credit hold of one Official request (billing_model_holds).
type ModelHoldRow struct {
	ID     string
	UserID string
	Micros int64
	// ToFloor: its turn began with credits, so it may hold what lies between zero and the floor.
	ToFloor   bool
	ExpiresAt time.Time
	CreatedAt time.Time
}

// GetModelHold reads hold id of the locked workspace. A zero now ignores expiry (settlement
// still finds a hold that outlived its TTL).
func (b *BillingTx) GetModelHold(ctx context.Context, id string, now time.Time) (ModelHoldRow, bool, error) {
	var h ModelHoldRow
	err := b.tx.QueryRow(ctx, `
		SELECT id, user_id, micros, to_floor, expires_at, created_at FROM billing_model_holds
		WHERE id = $1 AND workspace_id = $2 AND ($3::timestamptz IS NULL OR expires_at > $3)
	`, id, b.workspaceID, nullTime(now)).Scan(&h.ID, &h.UserID, &h.Micros, &h.ToFloor, &h.ExpiresAt, &h.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ModelHoldRow{}, false, nil
	}
	if err != nil {
		return ModelHoldRow{}, false, fmt.Errorf("get model hold: %w", err)
	}
	return h, true, nil
}

// OpenModelHoldMicros sums the locked workspace's unexpired holds, and those of userID among them.
func (b *BillingTx) OpenModelHoldMicros(ctx context.Context, userID string, now time.Time) (all, own int64, err error) {
	if err := b.tx.QueryRow(ctx, `
		SELECT COALESCE(SUM(micros), 0)::bigint, COALESCE(SUM(micros) FILTER (WHERE user_id = $3), 0)::bigint
		FROM billing_model_holds WHERE workspace_id = $1 AND expires_at > $2
	`, b.workspaceID, now.UTC(), userID).Scan(&all, &own); err != nil {
		return 0, 0, fmt.Errorf("sum model holds: %w", err)
	}
	return all, own, nil
}

// InsertModelHold adds a hold for the locked workspace.
func (b *BillingTx) InsertModelHold(ctx context.Context, h ModelHoldRow) error {
	if _, err := b.tx.Exec(ctx, `
		INSERT INTO billing_model_holds (id, workspace_id, user_id, micros, expires_at, created_at, to_floor)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
	`, h.ID, b.workspaceID, h.UserID, h.Micros, h.ExpiresAt.UTC(), h.CreatedAt.UTC(), h.ToFloor); err != nil {
		return fmt.Errorf("insert model hold: %w", err)
	}
	return nil
}

// UpdateModelHold sets a hold's amount and expiry.
func (b *BillingTx) UpdateModelHold(ctx context.Context, id string, micros int64, expires time.Time) error {
	if _, err := b.tx.Exec(ctx, `UPDATE billing_model_holds SET micros = $3, expires_at = $4 WHERE id = $1 AND workspace_id = $2`,
		id, b.workspaceID, micros, expires.UTC()); err != nil {
		return fmt.Errorf("update model hold: %w", err)
	}
	return nil
}

// DeleteModelHold removes a hold (settled or released). Unknown ids are not an error.
func (b *BillingTx) DeleteModelHold(ctx context.Context, id string) error {
	if _, err := b.tx.Exec(ctx, `DELETE FROM billing_model_holds WHERE id = $1 AND workspace_id = $2`, id, b.workspaceID); err != nil {
		return fmt.Errorf("delete model hold: %w", err)
	}
	return nil
}

func nullTime(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UTC()
}
