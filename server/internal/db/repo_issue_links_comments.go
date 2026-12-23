package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func scanIssueLink(row pgx.Row) (protocol.IssueLink, error) {
	var link protocol.IssueLink
	var kind string
	var threadID *string
	var createdAt time.Time

	err := row.Scan(
		&link.ID, &link.IssueID, &kind, &threadID,
		&link.ThreadCode, &link.ThreadTitle, &link.ThreadStatus,
		&link.Repo, &link.PRNumber, &link.PRURL, &createdAt,
	)
	if err != nil {
		return protocol.IssueLink{}, err
	}
	link.Kind = protocol.IssueLinkKind(kind)
	link.ThreadID = derefString(threadID)
	link.CreatedAt = formatTS(createdAt)
	return link, nil
}

func scanIssueComment(row pgx.Row) (protocol.IssueComment, error) {
	var c protocol.IssueComment
	var createdAt, updatedAt time.Time
	err := row.Scan(
		&c.ID, &c.IssueID, &c.AuthorKind, &c.AuthorID, &c.AuthorName, &c.Body, &createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.IssueComment{}, err
	}
	c.CreatedAt = formatTS(createdAt)
	c.UpdatedAt = formatTS(updatedAt)
	return c, nil
}

func (d *DB) listIssueComments(ctx context.Context, issueID string) ([]protocol.IssueComment, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, issue_id, author_kind, author_id, author_name, body, created_at, updated_at
		FROM issue_comments
		WHERE issue_id = $1
		ORDER BY created_at ASC, id ASC
	`, issueID)
	if err != nil {
		return nil, fmt.Errorf("list issue comments: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.IssueComment, 0)
	for rows.Next() {
		c, err := scanIssueComment(rows)
		if err != nil {
			return nil, fmt.Errorf("scan issue comment: %w", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// AddIssueLink attaches a thread or pull request link to an issue (idempotent on duplicate target).
// A new link writes a linked event (actor from WithIssueActor); re-adding an existing one does not.
func (d *DB) AddIssueLink(ctx context.Context, link protocol.IssueLink) (protocol.IssueLink, error) {
	if link.ID == "" {
		link.ID = uuid.NewString()
	}
	link.IssueID = strings.TrimSpace(link.IssueID)
	if link.IssueID == "" {
		return protocol.IssueLink{}, errors.New("issue id is required")
	}
	link.ThreadID = strings.TrimSpace(link.ThreadID)
	link.Repo = strings.TrimSpace(link.Repo)
	link.PRURL = strings.TrimSpace(link.PRURL)

	now := time.Now().UTC()
	var savedID string
	var inserted bool

	switch link.Kind {
	case protocol.IssueLinkThread:
		if link.ThreadID == "" {
			return protocol.IssueLink{}, errors.New("threadId is required for thread link")
		}
	case protocol.IssueLinkPR:
		if link.PRURL == "" {
			return protocol.IssueLink{}, errors.New("prUrl is required for pr link")
		}
	default:
		return protocol.IssueLink{}, fmt.Errorf("invalid issue link kind %q", link.Kind)
	}

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.IssueLink{}, fmt.Errorf("begin add issue link tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// (xmax = 0) is true for a freshly inserted row and false when ON CONFLICT updated one.
	if link.Kind == protocol.IssueLinkThread {
		if err := tx.QueryRow(ctx, `
			INSERT INTO issue_links (id, issue_id, kind, thread_id, repo, pr_number, pr_url, created_at)
			VALUES ($1, $2, 'thread', $3, '', 0, '', $4)
			ON CONFLICT (issue_id, thread_id) WHERE thread_id IS NOT NULL
			DO UPDATE SET kind = EXCLUDED.kind
			RETURNING id, (xmax = 0)
		`, link.ID, link.IssueID, link.ThreadID, now).Scan(&savedID, &inserted); err != nil {
			return protocol.IssueLink{}, fmt.Errorf("add thread issue link: %w", err)
		}
	} else {
		if err := tx.QueryRow(ctx, `
			INSERT INTO issue_links (id, issue_id, kind, thread_id, repo, pr_number, pr_url, created_at)
			VALUES ($1, $2, 'pr', NULL, $3, $4, $5, $6)
			ON CONFLICT (issue_id, pr_url) WHERE pr_url <> ''
			DO UPDATE SET
				repo = CASE WHEN EXCLUDED.repo <> '' THEN EXCLUDED.repo ELSE issue_links.repo END,
				pr_number = CASE WHEN EXCLUDED.pr_number > 0 THEN EXCLUDED.pr_number ELSE issue_links.pr_number END
			RETURNING id, (xmax = 0)
		`, link.ID, link.IssueID, link.Repo, link.PRNumber, link.PRURL, now).Scan(&savedID, &inserted); err != nil {
			return protocol.IssueLink{}, fmt.Errorf("add pr issue link: %w", err)
		}
	}

	if inserted {
		w := newIssueEventWriter(tx, issueActorFromContext(ctx), now)
		if err := w.emit(ctx, link.IssueID, issueEventRec{
			Kind: protocol.IssueEventLinked,
			Data: issueLinkEventData(ctx, tx, link.Kind, link.ThreadID, link.Repo, link.PRNumber, link.PRURL),
		}); err != nil {
			return protocol.IssueLink{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.IssueLink{}, fmt.Errorf("commit add issue link tx: %w", err)
	}

	hydrated, err := scanIssueLink(d.pool.QueryRow(ctx, `
		SELECT il.id, il.issue_id, il.kind, il.thread_id,
			COALESCE(t.code, ''), COALESCE(t.title, ''), COALESCE(t.status, ''),
			il.repo, il.pr_number, il.pr_url, il.created_at
		FROM issue_links il
		LEFT JOIN threads t ON t.id = il.thread_id
		WHERE il.id = $1
	`, savedID))
	if err != nil {
		return protocol.IssueLink{}, mapNotFound(err)
	}
	return hydrated, nil
}

// RemoveIssueLink removes a link row from an issue and writes an unlinked event (actor from
// WithIssueActor) in the same transaction.
func (d *DB) RemoveIssueLink(ctx context.Context, issueID, linkID string) error {
	issueID = strings.TrimSpace(issueID)
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin remove issue link tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var kind, repo, prURL string
	var threadID *string
	var prNumber int
	if err := tx.QueryRow(ctx, `
		DELETE FROM issue_links
		WHERE issue_id = $1 AND id = $2
		RETURNING kind, thread_id, repo, pr_number, pr_url
	`, issueID, strings.TrimSpace(linkID)).Scan(&kind, &threadID, &repo, &prNumber, &prURL); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("remove issue link: %w", err)
	}

	if threadID != nil {
		var primary bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM issues WHERE id=$1 AND workstream_id=$2)", issueID, *threadID).Scan(&primary); err != nil {
			return err
		}
		if primary {
			return ErrWorkstreamTracker
		}
	}
	w := newIssueEventWriter(tx, issueActorFromContext(ctx), time.Now().UTC())
	if err := w.emit(ctx, issueID, issueEventRec{
		Kind: protocol.IssueEventUnlinked,
		Data: issueLinkEventData(ctx, tx, protocol.IssueLinkKind(kind), derefString(threadID), repo, prNumber, prURL),
	}); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit remove issue link tx: %w", err)
	}
	return nil
}

// AddIssueComment appends a comment to an issue and writes a commented event attributed to the
// comment's author in the same transaction. A comment by the owner (author kind user) on an
// issue in needs_you answers it: the status goes back to in_progress when the issue has an
// assignee, else todo, with a status_changed event attributed to the commenter.
func (d *DB) AddIssueComment(ctx context.Context, comment protocol.IssueComment) (protocol.IssueComment, error) {
	if comment.ID == "" {
		comment.ID = uuid.NewString()
	}
	comment.IssueID = strings.TrimSpace(comment.IssueID)
	if comment.IssueID == "" {
		return protocol.IssueComment{}, errors.New("issue id is required")
	}
	if strings.TrimSpace(comment.Body) == "" {
		return protocol.IssueComment{}, errors.New("comment body is required")
	}
	comment.AuthorKind = strings.ToLower(strings.TrimSpace(comment.AuthorKind))
	if comment.AuthorKind == "" {
		comment.AuthorKind = "user"
	}
	switch comment.AuthorKind {
	case "user", "thread", "bot":
	default:
		return protocol.IssueComment{}, fmt.Errorf("invalid comment author kind %q", comment.AuthorKind)
	}

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.IssueComment{}, fmt.Errorf("begin add issue comment tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// An owner comment locks the issue row first, so two concurrent owner comments on a
	// needs_you issue reopen it once (the second re-reads the already reopened status).
	var reopenFrom, reopenTo protocol.IssueStatus
	var pendingAskID string
	if comment.AuthorKind == string(protocol.IssueActorUser) {
		var rErr error
		reopenFrom, reopenTo, pendingAskID, rErr = reopenNeedsYouOnUserCommentTx(ctx, tx, comment.IssueID)
		if rErr != nil {
			return protocol.IssueComment{}, rErr
		}
	}

	now := time.Now().UTC()
	created, err := scanIssueComment(tx.QueryRow(ctx, `
		INSERT INTO issue_comments (id, issue_id, author_kind, author_id, author_name, body, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
		RETURNING id, issue_id, author_kind, author_id, author_name, body, created_at, updated_at
	`, comment.ID, comment.IssueID, comment.AuthorKind, strings.TrimSpace(comment.AuthorID),
		strings.TrimSpace(comment.AuthorName), comment.Body, now))
	if err != nil {
		return protocol.IssueComment{}, fmt.Errorf("add issue comment: %w", err)
	}

	author := IssueActor{Kind: protocol.IssueActorKind(created.AuthorKind), ID: created.AuthorID, Name: created.AuthorName}
	w := newIssueEventWriter(tx, author, now)
	if err := w.emit(ctx, created.IssueID, issueEventRec{
		Kind:      protocol.IssueEventCommented,
		CommentID: created.ID,
	}); err != nil {
		return protocol.IssueComment{}, err
	}
	if err := finishReopenNeedsYouOnUserCommentTx(ctx, tx, w, created.IssueID, pendingAskID, created.Body, author, reopenFrom, reopenTo, now); err != nil {
		return protocol.IssueComment{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.IssueComment{}, fmt.Errorf("commit add issue comment tx: %w", err)
	}
	return created, nil
}

// BotLinkedPR is a pull request linked (issue_links kind=pr) to an issue of a bot.
type BotLinkedPR struct {
	IssueCode string
	PRURL     string
	Repo      string // owner/repo
	PRNumber  int
}

// ListBotLinkedPRs returns the PR links of issues the bot owns (captain_id) or that are
// assigned to the bot or one of its crew threads (archived crew included), ordered by issue
// code then PR URL.
func (d *DB) ListBotLinkedPRs(ctx context.Context, workspaceID, botID string) ([]BotLinkedPR, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	botID = strings.TrimSpace(botID)
	out := make([]BotLinkedPR, 0)
	if botID == "" {
		return out, nil
	}
	args := []any{workspaceID, botID}
	visible := issueViewerSQL(ctx, &args)
	rows, err := d.pool.Query(ctx, `
		SELECT DISTINCT i.code, il.pr_url, il.repo, il.pr_number
		FROM issue_links il
		JOIN issues i ON i.id = il.issue_id
		WHERE i.workspace_id = $1
			AND il.kind = 'pr'
			AND il.pr_url <> ''
			AND (
				i.captain_id = $2
				OR i.assigned_thread_id = $2
				OR i.assigned_thread_id IN (SELECT id FROM threads WHERE captain_id = $2)
			)
			AND `+visible+`
		ORDER BY i.code, il.pr_url
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("list bot linked prs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var pr BotLinkedPR
		if err := rows.Scan(&pr.IssueCode, &pr.PRURL, &pr.Repo, &pr.PRNumber); err != nil {
			return nil, fmt.Errorf("scan bot linked pr: %w", err)
		}
		out = append(out, pr)
	}
	return out, rows.Err()
}
