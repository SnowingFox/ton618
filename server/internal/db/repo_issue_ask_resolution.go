package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// IssueAskResolution is how a question was closed: who answered or skipped it, with which words.
type IssueAskResolution struct {
	Answer  string
	Skipped bool
	ByID    string
	ByName  string
}

// IssueAskResolutionOf reads how the exact question askID was closed, or found=false when nobody
// answered or skipped it (it was replaced or withdrawn, or is still open). It covers questions from
// comments too: they have no issue_asks row, only the event.
func (d *DB) IssueAskResolutionOf(ctx context.Context, issueID, askID string) (res IssueAskResolution, found bool, err error) {
	var kind string
	err = d.pool.QueryRow(ctx, `
		SELECT kind, COALESCE(data->>'answer', ''), actor_id, actor_name
		FROM issue_events
		WHERE issue_id = $1 AND kind IN ('answered', 'skipped') AND data->>'askId' = $2
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, issueID, askID).Scan(&kind, &res.Answer, &res.ByID, &res.ByName)
	if errors.Is(err, pgx.ErrNoRows) {
		return IssueAskResolution{}, false, nil
	}
	if err != nil {
		return IssueAskResolution{}, false, fmt.Errorf("load issue ask resolution: %w", err)
	}
	res.Skipped = protocol.IssueEventKind(kind) == protocol.IssueEventSkipped
	return res, true, nil
}
