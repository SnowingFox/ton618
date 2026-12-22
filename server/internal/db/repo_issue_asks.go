package db

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	maxIssueAskQuestionRunes = 500
	maxIssueAskContextRunes  = 2000
	maxIssueAskOptions       = 4
	maxIssueAskOptionLabel   = 200
	maxIssueAskOptionDesc    = 300
	maxIssueAskForRunes      = 120
	maxIssueAskAnswerRunes   = 4000
)

var (
	// ErrNoPendingAsk is returned when answering an issue that has neither a pending ask
	// nor a needs_you status.
	ErrNoPendingAsk = errors.New("issue has no pending ask")
	// ErrAskConflict is returned when the caller's askId no longer matches the pending ask.
	ErrAskConflict = errors.New("issue ask is no longer pending")
)

type issueAskValidationError struct{ msg string }

func (e issueAskValidationError) Error() string { return e.msg }

// IsIssueAskValidationError reports whether err is a client input validation error on an issue ask.
func IsIssueAskValidationError(err error) bool {
	var v issueAskValidationError
	return errors.As(err, &v)
}

// CreateIssueAskInput configures CreateIssueAsk.
type CreateIssueAskInput struct {
	Question   string
	Context    string
	Options    []protocol.IssueAskOption
	AllowOther *bool
	For        string
}

// AnswerIssueAskInput configures AnswerIssueAsk: an Answer, or Skipped to give up on the ask.
type AnswerIssueAskInput struct {
	AskID   string
	Answer  string
	Skipped bool
	// Submission is the claimed submission this belongs to ("" for a single answer).
	Submission string
}

// AnswerIssueAskResult returns the updated issue alongside the resolved ask metadata.
type AnswerIssueAskResult struct {
	Issue protocol.Issue
	Ask   protocol.IssueAsk
}

const issueAskSelectCols = `id, issue_id, question, context, options, allow_other, for_target,
	status, previous_status, asked_by_kind, asked_by_id, asked_by_name,
	answer, answered_by_id, answered_by_name, answered_at, created_at, updated_at`

func scanIssueAsk(row pgx.Row) (protocol.IssueAsk, error) {
	var ask protocol.IssueAsk
	var rawOpts []byte
	var status, prevStatus, askedByKind string
	var answeredAt *time.Time
	var createdAt, updatedAt time.Time

	err := row.Scan(
		&ask.ID, &ask.IssueID, &ask.Question, &ask.Context, &rawOpts, &ask.AllowOther, &ask.For,
		&status, &prevStatus, &askedByKind, &ask.AskedByID, &ask.AskedByName,
		&ask.Answer, &ask.AnsweredByID, &ask.AnsweredByName, &answeredAt, &createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.IssueAsk{}, err
	}
	ask.Status = protocol.IssueAskStatus(status)
	ask.PreviousStatus = protocol.IssueStatus(prevStatus)
	ask.AskedByKind = protocol.IssueActorKind(askedByKind)
	if len(rawOpts) > 0 && string(rawOpts) != "null" {
		var opts []protocol.IssueAskOption
		if json.Unmarshal(rawOpts, &opts) == nil && len(opts) > 0 {
			ask.Options = opts
		}
	}
	if answeredAt != nil && !answeredAt.IsZero() {
		ask.AnsweredAt = formatTS(*answeredAt)
	}
	ask.CreatedAt = formatTS(createdAt)
	ask.UpdatedAt = formatTS(updatedAt)
	return ask, nil
}

func normalizeIssueAskInput(in CreateIssueAskInput) (question, ctxText, forTarget string, opts []protocol.IssueAskOption, allowOther bool, err error) {
	question = strings.TrimSpace(in.Question)
	if question == "" {
		return "", "", "", nil, false, issueAskValidationError{"question is required"}
	}
	if utf8.RuneCountInString(question) > maxIssueAskQuestionRunes {
		return "", "", "", nil, false, issueAskValidationError{fmt.Sprintf("question must be at most %d characters", maxIssueAskQuestionRunes)}
	}
	ctxText = strings.TrimSpace(in.Context)
	if utf8.RuneCountInString(ctxText) > maxIssueAskContextRunes {
		return "", "", "", nil, false, issueAskValidationError{fmt.Sprintf("context must be at most %d characters", maxIssueAskContextRunes)}
	}
	forTarget = strings.TrimSpace(in.For)
	if utf8.RuneCountInString(forTarget) > maxIssueAskForRunes {
		return "", "", "", nil, false, issueAskValidationError{fmt.Sprintf("for must be at most %d characters", maxIssueAskForRunes)}
	}
	if len(in.Options) > maxIssueAskOptions {
		return "", "", "", nil, false, issueAskValidationError{fmt.Sprintf("at most %d options are allowed", maxIssueAskOptions)}
	}
	opts = make([]protocol.IssueAskOption, 0, len(in.Options))
	seen := make(map[string]bool, len(in.Options))
	for _, raw := range in.Options {
		lbl := strings.TrimSpace(raw.Label)
		if lbl == "" {
			return "", "", "", nil, false, issueAskValidationError{"option label cannot be empty"}
		}
		if utf8.RuneCountInString(lbl) > maxIssueAskOptionLabel {
			return "", "", "", nil, false, issueAskValidationError{fmt.Sprintf("option label must be at most %d characters", maxIssueAskOptionLabel)}
		}
		key := strings.ToLower(lbl)
		if seen[key] {
			return "", "", "", nil, false, issueAskValidationError{fmt.Sprintf("duplicate option %q", lbl)}
		}
		seen[key] = true
		desc := strings.TrimSpace(raw.Description)
		if utf8.RuneCountInString(desc) > maxIssueAskOptionDesc {
			return "", "", "", nil, false, issueAskValidationError{fmt.Sprintf("option description must be at most %d characters", maxIssueAskOptionDesc)}
		}
		opts = append(opts, protocol.IssueAskOption{Label: lbl, Description: desc})
	}
	allowOther = true
	if in.AllowOther != nil {
		allowOther = *in.AllowOther
	}
	if !allowOther && len(opts) == 0 {
		return "", "", "", nil, false, issueAskValidationError{"allowOther cannot be false when no options are provided"}
	}
	return question, ctxText, forTarget, opts, allowOther, nil
}

// resolvePreviousStatusTx determines what status the issue should return to after needs_you clears.
func resolvePreviousStatusTx(ctx context.Context, tx pgx.Tx, iss protocol.Issue, pendingPrev protocol.IssueStatus) protocol.IssueStatus {
	if isRestorableStatus(pendingPrev) {
		return pendingPrev
	}
	if isRestorableStatus(iss.Status) {
		return iss.Status
	}
	var fromVal string
	err := tx.QueryRow(ctx, `
		SELECT from_value
		FROM issue_events
		WHERE issue_id = $1 AND kind = 'status_changed' AND to_value = 'needs_you' AND from_value <> '' AND from_value <> 'needs_you'
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, iss.ID).Scan(&fromVal)
	if err == nil {
		cand := protocol.NormalizeIssueStatus(fromVal)
		if isRestorableStatus(cand) {
			return cand
		}
	}
	if strings.TrimSpace(iss.AssignedThreadID) != "" {
		return protocol.IssueStatusInProgress
	}
	return protocol.IssueStatusTodo
}

func isRestorableStatus(s protocol.IssueStatus) bool {
	return s != "" && s != protocol.IssueStatusNeedsYou && protocol.IsValidIssueStatus(s)
}

// CreateIssueAsk creates a structured pending "Needs you" ask on an issue, superseding any
// existing pending ask while preserving its previous_status, sets the issue to needs_you, and
// appends timeline events attributed to the actor from WithIssueActor.
func (d *DB) CreateIssueAsk(ctx context.Context, workspaceID, idOrCode string, in CreateIssueAskInput) (protocol.Issue, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	idOrCode = strings.TrimSpace(idOrCode)
	if idOrCode == "" {
		return protocol.Issue{}, ErrNotFound
	}
	question, ctxText, forTarget, opts, allowOther, err := normalizeIssueAskInput(in)
	if err != nil {
		return protocol.Issue{}, err
	}
	optsJSON, err := json.Marshal(opts)
	if err != nil {
		return protocol.Issue{}, fmt.Errorf("marshal ask options: %w", err)
	}

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.Issue{}, fmt.Errorf("begin create issue ask tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	before, err := scanIssue(tx.QueryRow(ctx, `
		SELECT `+issueSelectCols+`
		FROM issues
		WHERE workspace_id = $1 AND deleted_private_thread_id IS NULL AND (id = $2 OR UPPER(code) = UPPER($2))
		ORDER BY (id = $2) DESC
		LIMIT 1
		FOR UPDATE
	`, workspaceID, idOrCode))
	if err != nil {
		return protocol.Issue{}, mapNotFound(err)
	}

	var existingPrev string
	_ = tx.QueryRow(ctx, `
		SELECT previous_status
		FROM issue_asks
		WHERE issue_id = $1 AND status = 'pending'
		LIMIT 1
		FOR UPDATE
	`, before.ID).Scan(&existingPrev)

	prevStatus := resolvePreviousStatusTx(ctx, tx, before, protocol.IssueStatus(existingPrev))
	now := time.Now().UTC()

	if _, err := tx.Exec(ctx, `
		UPDATE issue_asks
		SET status = 'superseded', updated_at = $2
		WHERE issue_id = $1 AND status = 'pending'
	`, before.ID, now); err != nil {
		return protocol.Issue{}, fmt.Errorf("supersede pending issue ask: %w", err)
	}

	actor := issueActorFromContext(ctx)
	if actor.Kind == "" {
		actor.Kind = protocol.IssueActorSystem
	}
	askID := uuid.NewString()
	if _, err := tx.Exec(ctx, `
		INSERT INTO issue_asks (
			id, issue_id, workspace_id, question, context, options, allow_other, for_target,
			status, previous_status, asked_by_kind, asked_by_id, asked_by_name,
			created_at, updated_at
		)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 'pending', $9, $10, $11, $12, $13, $13)
	`, askID, before.ID, before.WorkspaceID, question, ctxText, optsJSON, allowOther, forTarget,
		string(prevStatus), string(actor.Kind), strings.TrimSpace(actor.ID), strings.TrimSpace(actor.Name), now); err != nil {
		return protocol.Issue{}, fmt.Errorf("insert issue ask: %w", err)
	}

	updated, err := scanIssue(tx.QueryRow(ctx, `
		UPDATE issues
		SET status = 'needs_you', updated_at = $2
		WHERE id = $1
		RETURNING `+issueSelectCols+`
	`, before.ID, now))
	if err != nil {
		return protocol.Issue{}, fmt.Errorf("set issue needs_you: %w", err)
	}

	w := newIssueEventWriter(tx, actor, now)
	if before.Status != protocol.IssueStatusNeedsYou {
		if err := w.emit(ctx, updated.ID, issueEventRec{
			Kind: protocol.IssueEventStatusChanged,
			From: string(before.Status),
			To:   string(protocol.IssueStatusNeedsYou),
			Data: statusViaAsk(), // TON-342: the ask toggles needs_you; not a status choice
		}); err != nil {
			return protocol.Issue{}, err
		}
	}
	evData := map[string]any{"askId": askID, "question": question}
	putNonEmpty(evData, "context", ctxText)
	putNonEmpty(evData, "for", forTarget)
	if len(opts) > 0 {
		labels := make([]string, len(opts))
		for i, o := range opts {
			labels[i] = o.Label
		}
		evData["options"] = labels
	}
	if err := w.emit(ctx, updated.ID, issueEventRec{
		Kind: protocol.IssueEventAsked,
		Data: evData,
	}); err != nil {
		return protocol.Issue{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.Issue{}, fmt.Errorf("commit create issue ask tx: %w", err)
	}

	batch := []protocol.Issue{updated}
	if err := d.hydrateIssues(ctx, batch); err != nil {
		return protocol.Issue{}, err
	}
	return batch[0], nil
}

// AnswerIssueAsk records the human answer to an issue's pending ask (or legacy needs_you
// issue), clears needs_you back to the saved previous status, and emits answered +
// status_changed events attributed to the actor from WithIssueActor. A skip (TON-358) resolves
// the ask the same way, under the same lock, as dismissed with a skipped event: of a skip and an
// answer racing on one ask, the first commit wins and the other gets ErrNoPendingAsk.
func (d *DB) AnswerIssueAsk(ctx context.Context, workspaceID, idOrCode string, in AnswerIssueAskInput) (AnswerIssueAskResult, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	idOrCode = strings.TrimSpace(idOrCode)
	if idOrCode == "" {
		return AnswerIssueAskResult{}, ErrNotFound
	}
	answer := strings.TrimSpace(in.Answer)
	if in.Skipped && answer != "" {
		return AnswerIssueAskResult{}, issueAskValidationError{"send an answer or skipped, not both"}
	}
	if !in.Skipped && answer == "" {
		return AnswerIssueAskResult{}, issueAskValidationError{"answer is required"}
	}
	if utf8.RuneCountInString(answer) > maxIssueAskAnswerRunes {
		return AnswerIssueAskResult{}, issueAskValidationError{fmt.Sprintf("answer must be at most %d characters", maxIssueAskAnswerRunes)}
	}

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return AnswerIssueAskResult{}, fmt.Errorf("begin answer issue ask tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	before, err := scanIssue(tx.QueryRow(ctx, `
		SELECT `+issueSelectCols+`
		FROM issues
		WHERE workspace_id = $1 AND deleted_private_thread_id IS NULL AND (id = $2 OR UPPER(code) = UPPER($2))
		ORDER BY (id = $2) DESC
		LIMIT 1
		FOR UPDATE
	`, workspaceID, idOrCode))
	if err != nil {
		return AnswerIssueAskResult{}, mapNotFound(err)
	}

	pending, pendErr := scanIssueAsk(tx.QueryRow(ctx, `
		SELECT `+issueAskSelectCols+`
		FROM issue_asks
		WHERE issue_id = $1 AND status = 'pending'
		LIMIT 1
		FOR UPDATE
	`, before.ID))
	hasPending := pendErr == nil
	if pendErr != nil && !errors.Is(pendErr, pgx.ErrNoRows) {
		return AnswerIssueAskResult{}, fmt.Errorf("load pending issue ask: %w", pendErr)
	}

	if !hasPending {
		if before.Status != protocol.IssueStatusNeedsYou {
			return AnswerIssueAskResult{}, ErrNoPendingAsk
		}
		pending, err = latestLegacyAskTx(ctx, tx, before)
		if err != nil {
			return AnswerIssueAskResult{}, err
		}
	}
	// Never let an omitted ID act as a wildcard, including on older clients.
	// Both this check and the write happen under the issue lock used by CreateIssueAsk.
	if want := strings.TrimSpace(in.AskID); want == "" || want != pending.ID {
		return AnswerIssueAskResult{}, ErrAskConflict
	}

	now := time.Now().UTC()
	actor := issueActorFromContext(ctx)
	resolvedAsk := pending
	var restoredStatus protocol.IssueStatus

	if hasPending && in.Skipped {
		if err := dismissPendingIssueAskTx(ctx, tx, before.ID, now); err != nil {
			return AnswerIssueAskResult{}, err
		}
		restoredStatus = resolvePreviousStatusTx(ctx, tx, before, pending.PreviousStatus)
	} else if hasPending {
		if _, err := tx.Exec(ctx, `
			UPDATE issue_asks
			SET status = 'answered',
				answer = $2,
				answered_by_id = $3,
				answered_by_name = $4,
				answered_at = $5,
				updated_at = $5
			WHERE id = $1
		`, pending.ID, answer, strings.TrimSpace(actor.ID), strings.TrimSpace(actor.Name), now); err != nil {
			return AnswerIssueAskResult{}, fmt.Errorf("mark issue ask answered: %w", err)
		}
		restoredStatus = resolvePreviousStatusTx(ctx, tx, before, pending.PreviousStatus)
	} else {
		restoredStatus = resolvePreviousStatusTx(ctx, tx, before, "")
	}
	resolvedAsk.UpdatedAt = formatTS(now)
	eventKind, evData := protocol.IssueEventSkipped, map[string]any{}
	if in.Skipped {
		resolvedAsk.Status = protocol.IssueAskDismissed
	} else {
		resolvedAsk.Status = protocol.IssueAskAnswered
		resolvedAsk.Answer = answer
		resolvedAsk.AnsweredByID = strings.TrimSpace(actor.ID)
		resolvedAsk.AnsweredByName = strings.TrimSpace(actor.Name)
		resolvedAsk.AnsweredAt = formatTS(now)
		eventKind, evData = protocol.IssueEventAnswered, map[string]any{"answer": answer}
	}

	updated := before
	if before.Status != restoredStatus {
		updated, err = scanIssue(tx.QueryRow(ctx, `
			UPDATE issues
			SET status = $2, updated_at = $3
			WHERE id = $1
			RETURNING `+issueSelectCols+`
		`, before.ID, string(restoredStatus), now))
		if err != nil {
			return AnswerIssueAskResult{}, fmt.Errorf("restore issue status after answer: %w", err)
		}
	}

	w := newIssueEventWriter(tx, actor, now)
	putNonEmpty(evData, "askId", resolvedAsk.ID)
	putNonEmpty(evData, "question", resolvedAsk.Question)
	if err := w.emit(ctx, updated.ID, issueEventRec{
		Kind: eventKind,
		Data: evData,
	}); err != nil {
		return AnswerIssueAskResult{}, err
	}
	if before.Status != restoredStatus {
		if err := w.emit(ctx, updated.ID, issueEventRec{
			Kind: protocol.IssueEventStatusChanged,
			From: string(before.Status),
			To:   string(restoredStatus),
			Data: statusViaAsk(), // TON-342: a restore, not a person's status choice
		}); err != nil {
			return AnswerIssueAskResult{}, err
		}
	}

	if in.Submission != "" {
		if err := addSubmissionAskTx(ctx, tx, in.Submission, resolvedAsk); err != nil {
			return AnswerIssueAskResult{}, err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return AnswerIssueAskResult{}, fmt.Errorf("commit answer issue ask tx: %w", err)
	}
	d.markIssueFlowsDirty(updated.ID, before.Status, updated.Status)

	batch := []protocol.Issue{updated}
	if err := d.hydrateIssues(ctx, batch); err != nil {
		return AnswerIssueAskResult{}, err
	}
	return AnswerIssueAskResult{Issue: batch[0], Ask: resolvedAsk}, nil
}

// dismissPendingIssueAskTx closes any pending ask when a person skips it or the issue's status
// leaves needs_you via PATCH.
func dismissPendingIssueAskTx(ctx context.Context, tx pgx.Tx, issueID string, now time.Time) error {
	_, err := tx.Exec(ctx, `
		UPDATE issue_asks
		SET status = 'dismissed', updated_at = $2
		WHERE issue_id = $1 AND status = 'pending'
	`, issueID, now)
	if err != nil {
		return fmt.Errorf("dismiss pending issue ask: %w", err)
	}
	return nil
}

type issueCommentCanReopenCtxKey struct{}

// WithIssueCommentCanReopen controls whether AddIssueComment may reopen a legacy needs_you
// issue (one without a structured issue_asks row). Direct DB callers default to true; HTTP
// handlers set this from the caller's edit authorization so read-only viewers cannot clear
// needs_you via a generic comment.
func WithIssueCommentCanReopen(ctx context.Context, allow bool) context.Context {
	return context.WithValue(ctx, issueCommentCanReopenCtxKey{}, allow)
}

func issueCommentCanReopen(ctx context.Context) bool {
	if allow, ok := ctx.Value(issueCommentCanReopenCtxKey{}).(bool); ok {
		return allow
	}
	return true
}

// reopenNeedsYouOnUserCommentTx handles a human comment posted on an issue:
//   - If the caller lacks edit permission (WithIssueCommentCanReopen(ctx, false)), it never
//     changes status or resolves any ask.
//   - If the issue has a pending structured ask in issue_asks, generic comments leave the ask
//     and needs_you status untouched (structured asks must be answered via POST /answer).
//   - Only a legacy needs_you issue (no pending structured ask) posted by an editor reopens to
//     its prior status (or in_progress/todo).
func reopenNeedsYouOnUserCommentTx(ctx context.Context, tx pgx.Tx, issueID string) (protocol.IssueStatus, protocol.IssueStatus, string, error) {
	if !issueCommentCanReopen(ctx) {
		return "", "", "", nil
	}
	var status string
	var assigned *string
	if err := tx.QueryRow(ctx, `SELECT status, assigned_thread_id FROM issues WHERE id = $1 FOR NO KEY UPDATE`,
		issueID).Scan(&status, &assigned); err != nil {
		return "", "", "", mapNotFound(err)
	}
	if protocol.IssueStatus(status) != protocol.IssueStatusNeedsYou {
		return "", "", "", nil
	}
	var hasPending bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM issue_asks WHERE issue_id = $1 AND status = 'pending')
	`, issueID).Scan(&hasPending); err != nil {
		return "", "", "", fmt.Errorf("check pending issue ask on comment: %w", err)
	}
	if hasPending {
		// Structured asks must be answered explicitly through POST /api/issues/{id}/answer.
		return "", "", "", nil
	}
	iss := protocol.Issue{ID: issueID, Status: protocol.IssueStatusNeedsYou, AssignedThreadID: derefString(assigned)}
	reopenTo := resolvePreviousStatusTx(ctx, tx, iss, "")
	return protocol.IssueStatusNeedsYou, reopenTo, "", nil
}

func finishReopenNeedsYouOnUserCommentTx(ctx context.Context, tx pgx.Tx, w *issueEventWriter, issueID, _ string, _ string, _ IssueActor, reopenFrom, reopenTo protocol.IssueStatus, now time.Time) error {
	if reopenTo == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE issues SET status = $2, updated_at = $3 WHERE id = $1`,
		issueID, string(reopenTo), now); err != nil {
		return fmt.Errorf("reopen needs_you issue: %w", err)
	}
	return w.emit(ctx, issueID, issueEventRec{
		Kind: protocol.IssueEventStatusChanged,
		From: string(reopenFrom),
		To:   string(reopenTo),
		Data: statusViaAsk(),
	})
}
