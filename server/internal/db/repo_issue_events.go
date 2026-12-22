package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// IssueActor identifies who made an issue change. It is stored on every issue_events row
// written by the issue repository methods; callers attach it with WithIssueActor.
type IssueActor struct {
	Kind protocol.IssueActorKind
	ID   string
	Name string
}

type issueActorCtxKey struct{}

// WithIssueActor returns ctx carrying actor for the issue events written under it.
func WithIssueActor(ctx context.Context, actor IssueActor) context.Context {
	return context.WithValue(ctx, issueActorCtxKey{}, actor)
}

// issueActorFromContext returns the actor attached by WithIssueActor, or the system actor.
func issueActorFromContext(ctx context.Context) IssueActor {
	if a, ok := ctx.Value(issueActorCtxKey{}).(IssueActor); ok && a.Kind != "" {
		return a
	}
	return IssueActor{Kind: protocol.IssueActorSystem}
}

// githubIssueActor attributes changes that come from a GitHub issue import or re-sync.
var githubIssueActor = IssueActor{Kind: protocol.IssueActorSystem, Name: "GitHub"}

// IsValidIssueEventKind reports whether k is a known issue timeline event kind. The column is
// plain TEXT, so this is the only validation.
func IsValidIssueEventKind(k protocol.IssueEventKind) bool {
	switch k {
	case protocol.IssueEventCreated, protocol.IssueEventStatusChanged, protocol.IssueEventPriorityChanged,
		protocol.IssueEventAssigneeChanged, protocol.IssueEventTitleChanged, protocol.IssueEventDescriptionEdited,
		protocol.IssueEventDueChanged, protocol.IssueEventLabelsChanged, protocol.IssueEventParentSet,
		protocol.IssueEventSubIssueAdded, protocol.IssueEventSubIssueRemoved, protocol.IssueEventLinked,
		protocol.IssueEventUnlinked, protocol.IssueEventCommented, protocol.IssueEventAsked, protocol.IssueEventAnswered,
		protocol.IssueEventSkipped:
		return true
	default:
		return false
	}
}

// IsValidIssueActorKind reports whether k is a known issue actor kind.
func IsValidIssueActorKind(k protocol.IssueActorKind) bool {
	switch k {
	case protocol.IssueActorUser, protocol.IssueActorThread, protocol.IssueActorBot, protocol.IssueActorSystem:
		return true
	default:
		return false
	}
}

// Issue event list filters (GET /api/issues/{id}/events?filter=).
const (
	IssueEventFilterAll      = "all"
	IssueEventFilterComments = "comments" // kind in commented | answered | skipped
	IssueEventFilterAgents   = "agents"   // actor_kind in thread | bot | system
)

// NormalizeIssueEventFilter canonicalizes a filter value ("" means all); ok is false for
// unknown values.
func NormalizeIssueEventFilter(raw string) (string, bool) {
	switch f := strings.ToLower(strings.TrimSpace(raw)); f {
	case "", IssueEventFilterAll:
		return IssueEventFilterAll, true
	case IssueEventFilterComments, IssueEventFilterAgents:
		return f, true
	default:
		return "", false
	}
}

// ParseIssueDueAt parses a due date: RFC3339 (any offset, stored as UTC) or a bare
// YYYY-MM-DD date, which means the start of that day in UTC. Empty input returns nil.
func ParseIssueDueAt(raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02"} {
		if t, err := time.Parse(layout, raw); err == nil {
			t = t.UTC()
			return &t, nil
		}
	}
	return nil, fmt.Errorf("invalid due date %q (use RFC3339 or YYYY-MM-DD)", raw)
}

// formatIssueDue renders a due time the way Issue.DueAt and due_changed events carry it.
func formatIssueDue(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// issueEventRec is one event to write. Actor overrides the writer's actor when set.
type issueEventRec struct {
	Kind      protocol.IssueEventKind
	From, To  string
	Data      map[string]any
	CommentID string
	Actor     *IssueActor
}

// issueEventWriter appends issue_events rows inside the transaction that made the change.
// Events of one write get microsecond-spaced timestamps so they read back in emit order.
type issueEventWriter struct {
	tx    pgx.Tx
	actor IssueActor
	now   time.Time
	seq   int
}

func newIssueEventWriter(tx pgx.Tx, actor IssueActor, now time.Time) *issueEventWriter {
	if actor.Kind == "" {
		actor.Kind = protocol.IssueActorSystem
	}
	return &issueEventWriter{tx: tx, actor: actor, now: now}
}

func (w *issueEventWriter) emit(ctx context.Context, issueID string, rec issueEventRec) error {
	if !IsValidIssueEventKind(rec.Kind) {
		return fmt.Errorf("invalid issue event kind %q", rec.Kind)
	}
	actor := w.actor
	if rec.Actor != nil {
		actor = *rec.Actor
	}
	if actor.Kind == "" {
		actor.Kind = protocol.IssueActorSystem
	}
	if !IsValidIssueActorKind(actor.Kind) {
		return fmt.Errorf("invalid issue actor kind %q", actor.Kind)
	}
	var data []byte
	if len(rec.Data) > 0 {
		var err error
		if data, err = json.Marshal(rec.Data); err != nil {
			return fmt.Errorf("marshal issue event data: %w", err)
		}
	}
	at := w.now.Add(time.Duration(w.seq) * time.Microsecond)
	w.seq++

	ct, err := w.tx.Exec(ctx, `
		INSERT INTO issue_events (
			id, issue_id, workspace_id, kind, actor_kind, actor_id, actor_name,
			from_value, to_value, data, comment_id, created_at
		)
		SELECT $1::text, i.id, i.workspace_id, $3::text, $4::text, $5::text, $6::text,
			$7::text, $8::text, $9::jsonb, $10::text, $11::timestamptz
		FROM issues i
		WHERE i.id = $2
	`, uuid.NewString(), issueID, string(rec.Kind), string(actor.Kind), strings.TrimSpace(actor.ID),
		strings.TrimSpace(actor.Name), rec.From, rec.To, data, nullableString(rec.CommentID), at)
	if err != nil {
		return fmt.Errorf("insert issue event: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return fmt.Errorf("insert issue event for %s: %w", issueID, ErrNotFound)
	}
	return nil
}

// threadRefTx returns a thread's code and title ("" when id is empty or unknown).
func threadRefTx(ctx context.Context, tx pgx.Tx, threadID string) (code, title string) {
	if strings.TrimSpace(threadID) == "" {
		return "", ""
	}
	_ = tx.QueryRow(ctx, `SELECT code, title FROM threads WHERE id = $1`, threadID).Scan(&code, &title)
	return code, title
}

// issueRefTx returns an issue's code and title ("" when id is empty or unknown).
func issueRefTx(ctx context.Context, tx pgx.Tx, issueID string) (code, title string) {
	if strings.TrimSpace(issueID) == "" {
		return "", ""
	}
	_ = tx.QueryRow(ctx, `SELECT code, title FROM issues WHERE id = $1`, issueID).Scan(&code, &title)
	return code, title
}

// putNonEmpty sets m[k] = v when v is not empty.
func putNonEmpty(m map[string]any, k, v string) {
	if v != "" {
		m[k] = v
	}
}

// emitAssigneeChangeTx writes assignee_changed (from/to thread ids). Data carries threadCode /
// threadTitle of the new assignee and fromThreadCode / fromThreadTitle of the previous one.
func emitAssigneeChangeTx(ctx context.Context, w *issueEventWriter, issueID, fromThreadID, toThreadID string) error {
	data := map[string]any{}
	if toThreadID != "" {
		code, title := threadRefTx(ctx, w.tx, toThreadID)
		putNonEmpty(data, "threadId", toThreadID)
		putNonEmpty(data, "threadCode", code)
		putNonEmpty(data, "threadTitle", title)
	}
	if fromThreadID != "" {
		code, title := threadRefTx(ctx, w.tx, fromThreadID)
		putNonEmpty(data, "fromThreadId", fromThreadID)
		putNonEmpty(data, "fromThreadCode", code)
		putNonEmpty(data, "fromThreadTitle", title)
	}
	return w.emit(ctx, issueID, issueEventRec{
		Kind: protocol.IssueEventAssigneeChanged,
		From: fromThreadID,
		To:   toThreadID,
		Data: data,
	})
}

// emitParentChangeTx writes parent_set on the child (from/to parent codes) and
// sub_issue_removed / sub_issue_added on the old and new parent.
func emitParentChangeTx(ctx context.Context, w *issueEventWriter, child protocol.Issue, fromParentID, toParentID string) error {
	fromCode, fromTitle := issueRefTx(ctx, w.tx, fromParentID)
	toCode, toTitle := issueRefTx(ctx, w.tx, toParentID)

	data := map[string]any{}
	putNonEmpty(data, "parentIssueId", toParentID)
	putNonEmpty(data, "parentCode", toCode)
	putNonEmpty(data, "parentTitle", toTitle)
	putNonEmpty(data, "fromParentIssueId", fromParentID)
	putNonEmpty(data, "fromParentCode", fromCode)
	putNonEmpty(data, "fromParentTitle", fromTitle)
	if err := w.emit(ctx, child.ID, issueEventRec{
		Kind: protocol.IssueEventParentSet,
		From: fromCode,
		To:   toCode,
		Data: data,
	}); err != nil {
		return err
	}

	subData := map[string]any{"subIssueId": child.ID, "subIssueCode": child.Code, "subIssueTitle": child.Title}
	if fromParentID != "" {
		if err := w.emit(ctx, fromParentID, issueEventRec{Kind: protocol.IssueEventSubIssueRemoved, Data: subData}); err != nil {
			return err
		}
	}
	if toParentID != "" {
		if err := w.emit(ctx, toParentID, issueEventRec{Kind: protocol.IssueEventSubIssueAdded, Data: subData}); err != nil {
			return err
		}
	}
	return nil
}

// emitIssueCreatedEventsTx writes the events of a newly created issue: created, then parent_set
// + sub_issue_added when it has a parent, then assignee_changed when it has an assignee.
func emitIssueCreatedEventsTx(ctx context.Context, w *issueEventWriter, created protocol.Issue) error {
	if err := w.emit(ctx, created.ID, issueEventRec{
		Kind: protocol.IssueEventCreated,
		Data: map[string]any{"code": created.Code, "title": created.Title},
	}); err != nil {
		return err
	}
	if created.ParentIssueID != "" {
		if err := emitParentChangeTx(ctx, w, created, "", created.ParentIssueID); err != nil {
			return err
		}
	}
	if created.AssignedThreadID != "" {
		if err := emitAssigneeChangeTx(ctx, w, created.ID, "", created.AssignedThreadID); err != nil {
			return err
		}
	}
	return nil
}

// diffIssueLabels returns labels present only in after (added) and only in before (removed).
func diffIssueLabels(before, after []string) (added, removed []string) {
	added, removed = []string{}, []string{}
	inBefore := make(map[string]bool, len(before))
	for _, l := range before {
		inBefore[l] = true
	}
	inAfter := make(map[string]bool, len(after))
	for _, l := range after {
		inAfter[l] = true
		if !inBefore[l] {
			added = append(added, l)
		}
	}
	for _, l := range before {
		if !inAfter[l] {
			removed = append(removed, l)
		}
	}
	return added, removed
}

// emitIssueUpdateEventsTx writes one event per changed field between before and after.
func emitIssueUpdateEventsTx(ctx context.Context, w *issueEventWriter, before, after protocol.Issue) error {
	type change struct {
		kind     protocol.IssueEventKind
		from, to string
	}
	var simple []change
	if before.Title != after.Title {
		simple = append(simple, change{protocol.IssueEventTitleChanged, before.Title, after.Title})
	}
	if before.Description != after.Description {
		simple = append(simple, change{kind: protocol.IssueEventDescriptionEdited})
	}
	if before.Status != after.Status {
		simple = append(simple, change{protocol.IssueEventStatusChanged, string(before.Status), string(after.Status)})
	}
	if before.Priority != after.Priority {
		simple = append(simple, change{protocol.IssueEventPriorityChanged, string(before.Priority), string(after.Priority)})
	}
	if before.DueAt != after.DueAt {
		simple = append(simple, change{protocol.IssueEventDueChanged, before.DueAt, after.DueAt})
	}
	for _, c := range simple {
		if err := w.emit(ctx, after.ID, issueEventRec{Kind: c.kind, From: c.from, To: c.to}); err != nil {
			return err
		}
	}

	if added, removed := diffIssueLabels(before.Labels, after.Labels); len(added) > 0 || len(removed) > 0 {
		if err := w.emit(ctx, after.ID, issueEventRec{
			Kind: protocol.IssueEventLabelsChanged,
			Data: map[string]any{"added": added, "removed": removed},
		}); err != nil {
			return err
		}
	}
	if before.AssignedThreadID != after.AssignedThreadID {
		if err := emitAssigneeChangeTx(ctx, w, after.ID, before.AssignedThreadID, after.AssignedThreadID); err != nil {
			return err
		}
	}
	if before.ParentIssueID != after.ParentIssueID {
		if err := emitParentChangeTx(ctx, w, after, before.ParentIssueID, after.ParentIssueID); err != nil {
			return err
		}
	}
	return nil
}

// issueLinkEventData is the display context of linked / unlinked events.
func issueLinkEventData(ctx context.Context, tx pgx.Tx, kind protocol.IssueLinkKind, threadID, repo string, prNumber int, prURL string) map[string]any {
	data := map[string]any{"kind": string(kind)}
	if kind == protocol.IssueLinkThread {
		code, title := threadRefTx(ctx, tx, threadID)
		putNonEmpty(data, "threadId", threadID)
		putNonEmpty(data, "threadCode", code)
		putNonEmpty(data, "threadTitle", title)
		return data
	}
	putNonEmpty(data, "prUrl", prURL)
	putNonEmpty(data, "repo", repo)
	if prNumber > 0 {
		data["prNumber"] = prNumber
	}
	return data
}

const maxIssueEvents = 1000

// ListIssueEvents returns the newest limit events of an issue (default 200, max 1000) in
// chronological order (oldest first). filter is all | comments | agents (see
// NormalizeIssueEventFilter). Events tied to a comment carry the current comment body in
// Data["body"].
func (d *DB) ListIssueEvents(ctx context.Context, issueID, filter string, limit int) ([]protocol.IssueEvent, error) {
	f, ok := NormalizeIssueEventFilter(filter)
	if !ok {
		return nil, fmt.Errorf("invalid issue event filter %q", filter)
	}
	if limit <= 0 {
		limit = 200
	}
	if limit > maxIssueEvents {
		limit = maxIssueEvents
	}
	cond := ""
	switch f {
	case IssueEventFilterComments:
		cond = " AND e.kind IN ('commented', 'answered', 'skipped')"
	case IssueEventFilterAgents:
		cond = " AND e.actor_kind IN ('thread', 'bot', 'system')"
	}

	rows, err := d.pool.Query(ctx, `
		SELECT id, issue_id, kind, actor_kind, actor_id, actor_name, from_value, to_value,
			data, comment_id, comment_body, created_at
		FROM (
			SELECT e.id, e.issue_id, e.kind, e.actor_kind, e.actor_id, e.actor_name,
				e.from_value, e.to_value, e.data, e.comment_id, c.body AS comment_body, e.created_at
			FROM issue_events e
			LEFT JOIN issue_comments c ON c.id = e.comment_id
			WHERE e.issue_id = $1`+cond+`
			ORDER BY e.created_at DESC, e.id DESC
			LIMIT $2
		) newest
		ORDER BY created_at ASC, id ASC
	`, strings.TrimSpace(issueID), limit)
	if err != nil {
		return nil, fmt.Errorf("list issue events: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.IssueEvent, 0)
	for rows.Next() {
		var ev protocol.IssueEvent
		var kind, actorKind string
		var rawData []byte
		var commentID, commentBody *string
		var createdAt time.Time
		if err := rows.Scan(&ev.ID, &ev.IssueID, &kind, &actorKind, &ev.ActorID, &ev.ActorName,
			&ev.From, &ev.To, &rawData, &commentID, &commentBody, &createdAt); err != nil {
			return nil, fmt.Errorf("scan issue event: %w", err)
		}
		ev.Kind = protocol.IssueEventKind(kind)
		ev.ActorKind = protocol.IssueActorKind(actorKind)
		ev.CommentID = derefString(commentID)
		if len(rawData) > 0 && string(rawData) != "null" {
			var data map[string]any
			if json.Unmarshal(rawData, &data) == nil && len(data) > 0 {
				ev.Data = data
			}
		}
		if commentBody != nil {
			if ev.Data == nil {
				ev.Data = map[string]any{}
			}
			ev.Data["body"] = *commentBody
		}
		ev.CreatedAt = formatTS(createdAt)
		out = append(out, ev)
	}
	return out, rows.Err()
}
