package db

import (
	"context"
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
			issue_id, author_kind, author_id, author_name, body, created_at
		FROM issue_comments
		WHERE issue_id = ANY($1) AND author_kind IN ('bot', 'thread')
		ORDER BY issue_id, (author_kind = 'bot') DESC, created_at DESC, id DESC
	`, legacyIDs)
	if err != nil {
		return fmt.Errorf("batch load legacy issue asks: %w", err)
	}
	for cRows.Next() {
		var issueID, authorKind, authorID, authorName, body string
		var createdAt time.Time
		if err := cRows.Scan(&issueID, &authorKind, &authorID, &authorName, &body, &createdAt); err != nil {
			cRows.Close()
			return fmt.Errorf("scan legacy issue ask comment: %w", err)
		}
		if idx, ok := idxByID[issueID]; ok {
			if ask, ok := synthesizeLegacyIssueAsk(issueID, authorKind, authorID, authorName, body, createdAt); ok {
				issues[idx].ActiveAsk = &ask
			}
		}
	}
	cRows.Close()
	return cRows.Err()
}

func latestLegacyAskTx(ctx context.Context, tx pgx.Tx, issueID string) (protocol.IssueAsk, bool) {
	var authorKind, authorID, authorName, body string
	var createdAt time.Time
	err := tx.QueryRow(ctx, `
		SELECT author_kind, author_id, author_name, body, created_at
		FROM issue_comments
		WHERE issue_id = $1 AND author_kind IN ('bot', 'thread')
		ORDER BY (author_kind = 'bot') DESC, created_at DESC, id DESC
		LIMIT 1
	`, issueID).Scan(&authorKind, &authorID, &authorName, &body, &createdAt)
	if err != nil {
		return protocol.IssueAsk{}, false
	}
	return synthesizeLegacyIssueAsk(issueID, authorKind, authorID, authorName, body, createdAt)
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
