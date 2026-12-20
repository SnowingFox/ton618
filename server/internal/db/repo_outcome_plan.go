package db

import (
	"context"
	"errors"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// GetOutcomeForFlow returns the code and status of the outcome whose task plan is flowID
// (outcomes.flow_id). found is false when flowID is not an outcome's plan flow.
func (d *DB) GetOutcomeForFlow(ctx context.Context, flowID string) (code string, status protocol.OutcomeStatus, found bool, err error) {
	flowID = strings.TrimSpace(flowID)
	if flowID == "" {
		return "", "", false, nil
	}
	var rawStatus string
	err = d.pool.QueryRow(ctx, `
		SELECT code, status
		FROM outcomes
		WHERE flow_id = $1
		ORDER BY created_at DESC
		LIMIT 1
	`, flowID).Scan(&code, &rawStatus)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", false, nil
	}
	if err != nil {
		return "", "", false, err
	}
	return code, protocol.OutcomeStatus(rawStatus), true, nil
}
