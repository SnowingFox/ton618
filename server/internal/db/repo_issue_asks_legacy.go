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

	sources, err := loadLegacyAskSources(ctx, d.pool, legacyIDs)
	if err != nil {
		return err
	}
	for id, src := range sources {
		if idx, ok := idxByID[id]; ok {
			if ask, ok := src.commentAsk(issues[idx]); ok {
				issues[idx].ActiveAsk = &ask
			}
		}
	}
	return nil
}

// legacyAskSourceSQL finds what a needs_you issue without an ask row is asking ($1 issue ids): who
// made the current request, and the agent comment that words it. The requester's own newest comment
// wins, else the newest from any agent. A comment that belonged to an earlier request never counts
// (TON-361): all comments up to the moment the last request closed are used up, except the
// requester's own question posted while a different agent's request was the open one.
const legacyAskSourceSQL = `
	SELECT i.id, COALESCE(req.actor_kind, ''), COALESCE(req.actor_id, ''), COALESCE(req.actor_name, ''),
		COALESCE(c.id, ''), COALESCE(c.author_kind, ''), COALESCE(c.author_id, ''), COALESCE(c.author_name, ''),
		COALESCE(c.body, ''), COALESCE(c.created_at, 'epoch'), COALESCE(c.updated_at, 'epoch')
	FROM unnest($1::text[]) AS i(id)
	LEFT JOIN LATERAL (
		SELECT e.actor_kind, e.actor_id, e.actor_name
		FROM issue_events e
		WHERE e.issue_id = i.id AND (e.kind = 'created' OR (e.kind = 'status_changed' AND e.to_value = 'needs_you'))
		ORDER BY e.created_at DESC, e.id DESC
		LIMIT 1
	) req ON TRUE
	LEFT JOIN LATERAL (
		SELECT e.created_at AS at, e.data->>'askedByKind' AS asker_kind, e.data->>'askedById' AS asker_id
		FROM issue_events e
		WHERE e.issue_id = i.id AND e.kind = 'status_changed' AND e.from_value = 'needs_you'
		ORDER BY e.created_at DESC, e.id DESC
		LIMIT 1
	) closed ON TRUE
	LEFT JOIN LATERAL (
		SELECT max(e.created_at) AS at
		FROM issue_events e
		WHERE e.issue_id = i.id AND e.created_at < closed.at
			AND (e.kind IN ('created', 'asked') OR (e.kind = 'status_changed' AND e.to_value = 'needs_you'))
	) opened ON TRUE
	LEFT JOIN LATERAL (
		SELECT m.id, m.author_kind, m.author_id, m.author_name, m.body, m.created_at, m.updated_at
		FROM issue_comments m
		WHERE m.issue_id = i.id AND m.author_kind IN ('bot', 'thread')
			AND (closed.at IS NULL OR m.created_at > closed.at
				OR (m.created_at > opened.at
					AND (m.author_kind, m.author_id) = (req.actor_kind, req.actor_id)
					AND (m.author_kind, m.author_id) <> (closed.asker_kind, closed.asker_id)))
		ORDER BY COALESCE((m.author_kind, m.author_id) = (req.actor_kind, req.actor_id), FALSE) DESC,
			m.created_at DESC, m.id DESC
		LIMIT 1
	) c ON TRUE`

type legacyAskSource struct {
	requester            IssueActor
	commentID            string
	author               IssueActor
	body                 string
	createdAt, updatedAt time.Time
}

type rowsQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func loadLegacyAskSources(ctx context.Context, q rowsQuerier, issueIDs []string) (map[string]legacyAskSource, error) {
	rows, err := q.Query(ctx, legacyAskSourceSQL, issueIDs)
	if err != nil {
		return nil, fmt.Errorf("load legacy issue asks: %w", err)
	}
	defer rows.Close()
	out := make(map[string]legacyAskSource, len(issueIDs))
	for rows.Next() {
		var id, requesterKind, authorKind string
		var src legacyAskSource
		if err := rows.Scan(&id, &requesterKind, &src.requester.ID, &src.requester.Name,
			&src.commentID, &authorKind, &src.author.ID, &src.author.Name, &src.body, &src.createdAt, &src.updatedAt); err != nil {
			return nil, fmt.Errorf("scan legacy issue ask: %w", err)
		}
		src.requester.Kind, src.author.Kind = protocol.IssueActorKind(requesterKind), protocol.IssueActorKind(authorKind)
		out[id] = src
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate legacy issue asks: %w", err)
	}
	return out, nil
}

// commentAsk is the request in the words of its comment; false when nobody commented.
func (src legacyAskSource) commentAsk(issue protocol.Issue) (protocol.IssueAsk, bool) {
	ask, ok := synthesizeLegacyIssueAsk(issue.ID, string(src.author.Kind), src.author.ID, src.author.Name, src.body, src.createdAt)
	if ok {
		ask.ID = legacyAskID(issue, src.commentID, src.updatedAt)
	}
	return ask, ok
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

// latestLegacyAskTx reads the request hydrateIssueAsks shows. The caller holds the issue lock, and
// a failed read is an error, never a title-only request. Without a comment the issue title is the
// question, and the agent that set needs_you is the one to tell.
func latestLegacyAskTx(ctx context.Context, tx pgx.Tx, issue protocol.Issue) (protocol.IssueAsk, error) {
	sources, err := loadLegacyAskSources(ctx, tx, []string{issue.ID})
	if err != nil {
		return protocol.IssueAsk{}, err
	}
	src := sources[issue.ID]
	if ask, ok := src.commentAsk(issue); ok {
		return ask, nil
	}
	ask := protocol.IssueAsk{
		ID: legacyAskID(issue, "", time.Time{}), IssueID: issue.ID, Question: issue.Title, Legacy: true,
	}
	if by := src.requester; by.Kind == protocol.IssueActorBot || by.Kind == protocol.IssueActorThread {
		ask.AskedByKind, ask.AskedByID, ask.AskedByName = by.Kind, by.ID, by.Name
	}
	return ask, nil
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
