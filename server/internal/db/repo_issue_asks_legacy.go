package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// hydrateIssueAsks batch-loads pending structured asks for issues and synthesizes a legacy
// comment-backed ask for any needs_you issue that does not yet have a structured ask row.
func (d *DB) hydrateIssueAsks(ctx context.Context, issues []protocol.Issue, ids []string, idxByID map[string]int) error {
	rows, err := d.pool.Query(ctx, `
		SELECT `+issueAskSelectCols+`
		FROM issue_asks
		WHERE issue_id = ANY($1) AND status = 'pending'
	`, ids)
	if err != nil {
		return fmt.Errorf("batch load issue asks: %w", err)
	}
	for rows.Next() {
		ask, err := scanIssueAsk(rows)
		if err != nil {
			rows.Close()
			return fmt.Errorf("scan issue ask: %w", err)
		}
		if idx, ok := idxByID[ask.IssueID]; ok && !isClosedIssueStatus(issues[idx].Status) {
			cp := ask
			issues[idx].ActiveAsk = &cp
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterate issue asks: %w", err)
	}

	legacyIDs := make([]string, 0)
	for i := range issues {
		if issues[i].Status == protocol.IssueStatusNeedsYou && issues[i].ActiveAsk == nil {
			legacyIDs = append(legacyIDs, issues[i].ID)
		}
	}
	if len(legacyIDs) == 0 {
		return nil
	}

	// Prefer the latest captain (bot) comment, falling back to the latest crew (thread) comment.
	cRows, err := d.pool.Query(ctx, `
		SELECT DISTINCT ON (issue_id)
			issue_id, id, author_kind, author_id, author_name, body, created_at, updated_at
		FROM issue_comments
		WHERE issue_id = ANY($1) AND author_kind IN ('bot', 'thread')
		ORDER BY issue_id, (author_kind = 'bot') DESC, created_at DESC, id DESC
	`, legacyIDs)
	if err != nil {
		return fmt.Errorf("batch load legacy issue asks: %w", err)
	}
	for cRows.Next() {
		var issueID, commentID, authorKind, authorID, authorName, body string
		var createdAt, updatedAt time.Time
		if err := cRows.Scan(&issueID, &commentID, &authorKind, &authorID, &authorName, &body, &createdAt, &updatedAt); err != nil {
			cRows.Close()
			return fmt.Errorf("scan legacy issue ask comment: %w", err)
		}
		if idx, ok := idxByID[issueID]; ok {
			if ask, ok := synthesizeLegacyIssueAsk(issueID, authorKind, authorID, authorName, body, createdAt); ok {
				ask.ID = legacyAskID(issues[idx], commentID, updatedAt)
				issues[idx].ActiveAsk = &ask
			}
		}
	}
	cRows.Close()
	return cRows.Err()
}

// Include the issue revision so re-entering needs_you with the same comment
// cannot reuse a previously displayed question. A title-only request has no comment.
func legacyAskID(issue protocol.Issue, commentID string, updatedAt time.Time) string {
	id := "legacy:" + issue.UpdatedAt
	if commentID != "" {
		id += ":" + commentID + ":" + formatTS(updatedAt)
	}
	return id
}

// Caller holds the issue lock. Match hydrateIssueAsks' ordering and fail closed
// on query errors instead of mistaking a failed read for a title-only request.
func latestLegacyAskTx(ctx context.Context, tx pgx.Tx, issue protocol.Issue) (protocol.IssueAsk, error) {
	var commentID, authorKind, authorID, authorName, body string
	var createdAt, updatedAt time.Time
	err := tx.QueryRow(ctx, `
		SELECT id, author_kind, author_id, author_name, body, created_at, updated_at
		FROM issue_comments
		WHERE issue_id = $1 AND author_kind IN ('bot', 'thread')
		ORDER BY (author_kind = 'bot') DESC, created_at DESC, id DESC
		LIMIT 1
		FOR UPDATE
	`, issue.ID).Scan(&commentID, &authorKind, &authorID, &authorName, &body, &createdAt, &updatedAt)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return protocol.IssueAsk{}, fmt.Errorf("load legacy issue ask: %w", err)
	}
	if ask, ok := synthesizeLegacyIssueAsk(issue.ID, authorKind, authorID, authorName, body, createdAt); ok {
		ask.ID = legacyAskID(issue, commentID, updatedAt)
		return ask, nil
	}
	return protocol.IssueAsk{
		ID: legacyAskID(issue, "", time.Time{}), IssueID: issue.ID, Question: issue.Title, Legacy: true,
	}, nil
}

func synthesizeLegacyIssueAsk(issueID, authorKind, authorID, authorName, body string, createdAt time.Time) (protocol.IssueAsk, bool) {
	normalized := strings.TrimSpace(strings.ReplaceAll(body, "\r\n", "\n"))
	if normalized == "" {
		return protocol.IssueAsk{}, false
	}
	question := normalized
	ctxText := ""
	if idx := strings.Index(normalized, "\n\n"); idx >= 0 {
		question = strings.TrimSpace(normalized[:idx])
		ctxText = strings.TrimSpace(normalized[idx+2:])
	}
	question = strings.Join(strings.Fields(question), " ")
	if question == "" {
		return protocol.IssueAsk{}, false
	}
	return protocol.IssueAsk{
		IssueID:     issueID,
		Question:    question,
		Context:     ctxText,
		AllowOther:  true,
		Status:      protocol.IssueAskPending,
		AskedByKind: protocol.IssueActorKind(authorKind),
		AskedByID:   strings.TrimSpace(authorID),
		AskedByName: strings.TrimSpace(authorName),
		Legacy:      true,
		CreatedAt:   formatTS(createdAt),
	}, true
}
