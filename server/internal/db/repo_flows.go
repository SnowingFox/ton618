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

// MaxFlowSteps bounds one flow's size: a flow is a readable plan, not a task database.
const MaxFlowSteps = 40

// FlowValidationError is a bad flow write (unknown step, cycle, bad status). Handlers map it to
// 400 so the CLI can print the message as-is.
type FlowValidationError struct{ Msg string }

func (e *FlowValidationError) Error() string { return e.Msg }

func flowInvalid(format string, args ...any) error {
	return &FlowValidationError{Msg: fmt.Sprintf(format, args...)}
}

// IsFlowValidationError reports whether err is a FlowValidationError.
func IsFlowValidationError(err error) bool {
	var v *FlowValidationError
	return errors.As(err, &v)
}

// FlowFilter configures ListFlows.
type FlowFilter struct {
	WorkspaceID string
	CaptainID   string
	// State: active | done | cancelled | finished (done or cancelled) | all ("" = all).
	State string
	// ThreadID matches flows with a step linked to that thread.
	ThreadID string
	// IssueID matches flows with a step linked to that issue.
	IssueID string
	// IDs restricts to these flows (an outcome's plan).
	IDs []string
	// EnforceVisibility filters out flows whose captain is private to another user (TON-255).
	EnforceVisibility bool
	ViewerUserID      string
	ViewerThreadID    string
	Limit             int
}

// FlowStepInput is a resolved step spec (issue/thread are ids; "-" clears on apply).
type FlowStepInput struct {
	Key      string
	Title    string
	After    []string
	HasAfter bool
	Status   string
	HasNote  bool
	Note     string
	IssueID  string
	ThreadID string
}

// NewFlow is what CreateFlow stores.
type NewFlow struct {
	WorkspaceID      string
	CaptainID        string
	Title            string
	Summary          string
	RequestText      string
	RequestThreadID  string
	RequestTurnID    string
	RequestTurnIndex int
	RequestAt        *time.Time
	Steps            []FlowStepInput
}

const flowSelectCols = `f.id, f.workspace_id, f.captain_id, f.code, f.number, f.title, f.summary,
	f.request_text, f.request_thread_id, f.request_turn_id, f.request_turn_index, f.request_at,
	f.state, f.created_by_kind, f.created_by_id, f.created_by_name, f.created_at, f.updated_at, f.closed_at,
	COALESCE(rt.code, ''), COALESCE(rt.title, ''), (rt.integration_bot_id IS NOT NULL),
	COALESCE((SELECT o.code FROM outcomes o WHERE o.flow_id = f.id ORDER BY o.created_at DESC LIMIT 1), '')`

const flowFromJoin = `FROM flows f LEFT JOIN threads rt ON rt.id = f.request_thread_id`

func scanFlow(row pgx.Row) (protocol.Flow, error) {
	var f protocol.Flow
	var reqThreadID *string
	var reqAt, closedAt *time.Time
	var createdAt, updatedAt time.Time
	var state, createdByKind string
	err := row.Scan(&f.ID, &f.WorkspaceID, &f.CaptainID, &f.Code, &f.Number, &f.Title, &f.Summary,
		&f.Request.Text, &reqThreadID, &f.Request.TurnID, &f.Request.TurnIndex, &reqAt,
		&state, &createdByKind, &f.CreatedByID, &f.CreatedByName, &createdAt, &updatedAt, &closedAt,
		&f.Request.ThreadCode, &f.Request.ThreadTitle, &f.Request.Integration, &f.OutcomeCode)
	if err != nil {
		return protocol.Flow{}, err
	}
	f.Request.ThreadID = derefString(reqThreadID)
	if reqAt != nil {
		f.Request.At = formatTS(*reqAt)
	}
	if !f.Request.Integration {
		f.Request.ThreadTitle = ""
	}
	f.State = protocol.FlowState(state)
	f.CreatedByKind = protocol.IssueActorKind(createdByKind)
	f.CreatedAt = formatTS(createdAt)
	f.UpdatedAt = formatTS(updatedAt)
	f.LastActivityAt = f.UpdatedAt
	if closedAt != nil {
		f.ClosedAt = formatTS(*closedAt)
	}
	f.Steps = []protocol.FlowStep{}
	return f, nil
}

// ListFlows returns flows newest-activity first, hydrated with steps and derived status.
func (d *DB) ListFlows(ctx context.Context, filter FlowFilter) ([]protocol.Flow, error) {
	if filter.WorkspaceID == "" {
		filter.WorkspaceID = DefaultWorkspaceID
	}
	args := []any{filter.WorkspaceID}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	conds := []string{"f.workspace_id = $1"}
	if c := strings.TrimSpace(filter.CaptainID); c != "" {
		conds = append(conds, "f.captain_id = "+addArg(c))
	}
	switch st := strings.ToLower(strings.TrimSpace(filter.State)); st {
	case "", "all":
	case "finished", "closed":
		conds = append(conds, "f.state IN ('done', 'cancelled')")
	default:
		norm := protocol.NormalizeFlowState(st)
		if !protocol.IsValidFlowState(norm) {
			return nil, flowInvalid("invalid flow state %q (active, done, cancelled, finished, all)", filter.State)
		}
		conds = append(conds, "f.state = "+addArg(string(norm)))
	}
	if t := strings.TrimSpace(filter.ThreadID); t != "" {
		conds = append(conds, "EXISTS (SELECT 1 FROM flow_steps s WHERE s.flow_id = f.id AND s.thread_id = "+addArg(t)+")")
	}
	if i := strings.TrimSpace(filter.IssueID); i != "" {
		conds = append(conds, "EXISTS (SELECT 1 FROM flow_steps s WHERE s.flow_id = f.id AND s.issue_id = "+addArg(i)+")")
	}
	if len(filter.IDs) > 0 {
		conds = append(conds, "f.id = ANY("+addArg(filter.IDs)+")")
	}
	if filter.EnforceVisibility {
		viewer := addArg(strings.TrimSpace(filter.ViewerUserID))
		turnTh := addArg(strings.TrimSpace(filter.ViewerThreadID))
		conds = append(conds, fmt.Sprintf(
			`EXISTS (SELECT 1 FROM threads cap WHERE cap.id = f.captain_id AND (`+
				`cap.visibility <> 'private' `+
				`OR COALESCE(cap.created_by_user_id, '') = '' `+
				`OR (%s <> '' AND (cap.created_by_user_id = %s OR %s = ANY(cap.editor_user_ids))) `+
				`OR (%s <> '' AND cap.id = %s)))`,
			viewer, viewer, viewer, turnTh, turnTh,
		))
	}
	limit := filter.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	rows, err := d.pool.Query(ctx, `SELECT `+flowSelectCols+` `+flowFromJoin+`
		WHERE `+strings.Join(conds, " AND ")+`
		ORDER BY GREATEST(
			f.updated_at,
			COALESCE((SELECT MAX(t.last_activity_at) FROM flow_steps s JOIN threads t ON t.id = s.thread_id WHERE s.flow_id = f.id), f.updated_at),
			COALESCE((SELECT MAX(i.updated_at) FROM flow_steps s JOIN issues i ON i.id = s.issue_id WHERE s.flow_id = f.id), f.updated_at)
		) DESC, f.number DESC
		LIMIT `+addArg(limit), args...)
	if err != nil {
		return nil, fmt.Errorf("list flows: %w", err)
	}
	var out []protocol.Flow
	for rows.Next() {
		f, err := scanFlow(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan flow: %w", err)
		}
		out = append(out, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate flows: %w", err)
	}
	if err := d.hydrateFlows(ctx, out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []protocol.Flow{}
	}
	return out, nil
}

// CountFlows returns the exact number of flows matching workspace, captain and state.
func (d *DB) CountFlows(ctx context.Context, workspaceID, captainID, state string) (int, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	args := []any{workspaceID}
	addArg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	conds := []string{"workspace_id = $1"}
	if c := strings.TrimSpace(captainID); c != "" {
		conds = append(conds, "captain_id = "+addArg(c))
	}
	switch st := strings.ToLower(strings.TrimSpace(state)); st {
	case "", "all":
	case "finished", "closed":
		conds = append(conds, "state IN ('done', 'cancelled')")
	default:
		norm := protocol.NormalizeFlowState(st)
		if !protocol.IsValidFlowState(norm) {
			return 0, flowInvalid("invalid flow state %q (active, done, cancelled, finished, all)", state)
		}
		conds = append(conds, "state = "+addArg(string(norm)))
	}
	var n int
	if err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM flows WHERE `+strings.Join(conds, " AND "), args...).Scan(&n); err != nil {
		return 0, fmt.Errorf("count flows: %w", err)
	}
	return n, nil
}

// GetFlow loads one flow by id or code (FL-n), hydrated.
func (d *DB) GetFlow(ctx context.Context, workspaceID, idOrCode string) (protocol.Flow, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	idOrCode = strings.TrimSpace(idOrCode)
	if idOrCode == "" {
		return protocol.Flow{}, ErrNotFound
	}
	f, err := scanFlow(d.pool.QueryRow(ctx, `SELECT `+flowSelectCols+` `+flowFromJoin+`
		WHERE f.workspace_id = $1 AND (f.id = $2 OR UPPER(f.code) = UPPER($2))
		ORDER BY (f.id = $2) DESC LIMIT 1`, workspaceID, idOrCode))
	if err != nil {
		return protocol.Flow{}, mapNotFound(err)
	}
	batch := []protocol.Flow{f}
	if err := d.hydrateFlows(ctx, batch); err != nil {
		return protocol.Flow{}, err
	}
	return batch[0], nil
}

// CreateFlow allocates the next FL-n code and inserts the flow with its steps and edges.
func (d *DB) CreateFlow(ctx context.Context, in NewFlow) (protocol.Flow, error) {
	if in.WorkspaceID == "" {
		in.WorkspaceID = DefaultWorkspaceID
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return protocol.Flow{}, flowInvalid("flow title is required")
	}
	if strings.TrimSpace(in.CaptainID) == "" {
		return protocol.Flow{}, flowInvalid("flow captain is required")
	}
	if len(in.Steps) > MaxFlowSteps {
		return protocol.Flow{}, flowInvalid("a flow has at most %d steps", MaxFlowSteps)
	}
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.Flow{}, fmt.Errorf("begin create flow tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var num int
	if err := tx.QueryRow(ctx, `
		UPDATE workspaces SET next_flow_number = next_flow_number + 1
		WHERE id = $1 RETURNING next_flow_number - 1`, in.WorkspaceID).Scan(&num); err != nil {
		return protocol.Flow{}, mapNotFound(err)
	}
	code := fmt.Sprintf("FL-%d", num)
	for {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM flows WHERE workspace_id = $1 AND code = $2)`,
			in.WorkspaceID, code).Scan(&exists); err != nil {
			return protocol.Flow{}, fmt.Errorf("check flow code: %w", err)
		}
		if !exists {
			break
		}
		num++
		code = fmt.Sprintf("FL-%d", num)
		if _, err := tx.Exec(ctx, `UPDATE workspaces SET next_flow_number = $2 WHERE id = $1`, in.WorkspaceID, num+1); err != nil {
			return protocol.Flow{}, fmt.Errorf("advance flow counter: %w", err)
		}
	}

	actor := issueActorFromContext(ctx)
	now := time.Now().UTC()
	id := uuid.NewString()
	reqTurnIndex := in.RequestTurnIndex
	if strings.TrimSpace(in.RequestTurnID) == "" {
		reqTurnIndex = -1
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO flows (id, workspace_id, captain_id, code, number, title, summary,
			request_text, request_thread_id, request_turn_id, request_turn_index, request_at,
			state, created_by_kind, created_by_id, created_by_name, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, 'active', $13, $14, $15, $16, $16)`,
		id, in.WorkspaceID, in.CaptainID, code, num, title, strings.TrimSpace(in.Summary),
		strings.TrimSpace(in.RequestText), nullableString(in.RequestThreadID), strings.TrimSpace(in.RequestTurnID),
		reqTurnIndex, in.RequestAt, string(actor.Kind), actor.ID, actor.Name, now); err != nil {
		return protocol.Flow{}, fmt.Errorf("insert flow: %w", err)
	}
	w := &flowEventWriter{tx: tx, flowID: id, workspaceID: in.WorkspaceID, actor: actor, now: now}
	if err := w.emit(ctx, protocol.FlowEventCreated, "", "", title); err != nil {
		return protocol.Flow{}, err
	}
	if err := applyFlowStepsTx(ctx, tx, w, id, in.Steps, false, true); err != nil {
		return protocol.Flow{}, err
	}
	if err := d.commitAndMarkFlow(ctx, tx, id); err != nil {
		return protocol.Flow{}, fmt.Errorf("commit create flow: %w", err)
	}
	return d.GetFlow(ctx, in.WorkspaceID, id)
}

func (d *DB) beginFlowWrite(ctx context.Context, flowID string) (pgx.Tx, *flowEventWriter, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, nil, fmt.Errorf("begin flow tx: %w", err)
	}
	var wsID string
	if err := tx.QueryRow(ctx, `SELECT workspace_id FROM flows WHERE id = $1 FOR UPDATE`, flowID).Scan(&wsID); err != nil {
		_ = tx.Rollback(ctx)
		return nil, nil, mapNotFound(err)
	}
	w := &flowEventWriter{tx: tx, flowID: flowID, workspaceID: wsID, actor: issueActorFromContext(ctx), now: time.Now().UTC()}
	return tx, w, nil
}

// ApplyFlowSpec upserts steps by key (and with prune removes the rest), optionally renaming the
// flow or replacing its summary, in one transaction.
func (d *DB) ApplyFlowSpec(ctx context.Context, flowID string, title, summary *string, steps []FlowStepInput, prune bool) error {
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := updateFlowFieldsTx(ctx, tx, w, title, summary, nil); err != nil {
		return err
	}
	if err := applyFlowStepsTx(ctx, tx, w, flowID, steps, prune, false); err != nil {
		return err
	}
	return d.commitAndMarkFlow(ctx, tx, flowID)
}

// UpdateFlow changes a flow's title, summary or state.
func (d *DB) UpdateFlow(ctx context.Context, flowID string, title, summary, state *string) error {
	tx, w, err := d.beginFlowWrite(ctx, flowID)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	var before string
	if err := tx.QueryRow(ctx, `SELECT state FROM flows WHERE id = $1`, flowID).Scan(&before); err != nil {
		return mapNotFound(err)
	}
	if err := updateFlowFieldsTx(ctx, tx, w, title, summary, state); err != nil {
		return err
	}
	if state != nil && before != string(protocol.FlowStateActive) &&
		protocol.NormalizeFlowState(*state) == protocol.FlowStateActive && w.actor.Kind != protocol.IssueActorSystem {
		if err := recordReopenedWithOpenWorkTx(ctx, tx, w, flowID); err != nil {
			return err
		}
	}
	// A state change (reopen, close) may make the flow settle-able: mark it for the reconciler.
	return d.commitAndMarkFlow(ctx, tx, flowID)
}

func updateFlowFieldsTx(ctx context.Context, tx pgx.Tx, w *flowEventWriter, title, summary, state *string) error {
	var curTitle, curSummary, curState string
	if err := tx.QueryRow(ctx, `SELECT title, summary, state FROM flows WHERE id = $1`, w.flowID).
		Scan(&curTitle, &curSummary, &curState); err != nil {
		return mapNotFound(err)
	}
	sets := []string{}
	args := []any{w.flowID}
	add := func(col string, v any) {
		args = append(args, v)
		sets = append(sets, fmt.Sprintf("%s = $%d", col, len(args)))
	}
	if title != nil {
		t := strings.TrimSpace(*title)
		if t == "" {
			return flowInvalid("flow title cannot be empty")
		}
		if t != curTitle {
			add("title", t)
			if err := w.emit(ctx, protocol.FlowEventRenamed, "", curTitle, t); err != nil {
				return err
			}
		}
	}
	if summary != nil {
		s := strings.TrimSpace(*summary)
		if s != curSummary {
			add("summary", s)
			if s != "" {
				if err := w.emit(ctx, protocol.FlowEventSummary, "", "", s); err != nil {
					return err
				}
			}
		}
	}
	if state != nil {
		st := protocol.NormalizeFlowState(*state)
		if !protocol.IsValidFlowState(st) {
			return flowInvalid("invalid flow state %q (active, done, cancelled)", *state)
		}
		if string(st) != curState {
			add("state", string(st))
			if st == protocol.FlowStateActive {
				sets = append(sets, "closed_at = NULL")
			} else {
				sets = append(sets, "closed_at = NOW()")
			}
			if err := w.emit(ctx, protocol.FlowEventStateChanged, "", curState, string(st)); err != nil {
				return err
			}
		}
	}
	sets = append(sets, "updated_at = NOW()")
	_, err := tx.Exec(ctx, `UPDATE flows SET `+strings.Join(sets, ", ")+` WHERE id = $1`, args...)
	return err
}

// DeleteFlow removes a flow and everything under it.
func (d *DB) DeleteFlow(ctx context.Context, flowID string) error {
	ct, err := d.pool.Exec(ctx, `DELETE FROM flows WHERE id = $1`, flowID)
	if err != nil {
		return fmt.Errorf("delete flow: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
