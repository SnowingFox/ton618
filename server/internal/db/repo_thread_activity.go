package db

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ActivityToolStep is one tool call of a turn, with bulky input fields (file contents, edit
// strings, streamed partial JSON) dropped in SQL.
type ActivityToolStep struct {
	ToolName string
	Status   string
	Input    map[string]any
	// Paths are the files of a multi-file change (Codex file_change), without their diffs.
	Paths []string
	// Partial is the head of the streamed input JSON while the call is still being written.
	Partial string
}

// ActivityPendingRow is an approval, question or plan block of a turn that waits on the owner.
type ActivityPendingRow struct {
	Kind      string
	ID        string
	ToolName  string
	Reason    string
	Title     string
	Overview  string
	Input     map[string]any
	Questions []string
}

// ThreadActivitySource is the raw data behind a thread's activity summary: the latest turn,
// the newest assistant text, the last tool steps, todo list, pending gates and running tasks of
// that turn. Every query is keyed by turn id or walks the (thread_id, seq) index backwards, and
// none reads tool outputs, so the cost does not grow with the thread's history.
type ThreadActivitySource struct {
	TurnCount int
	Turn      *protocol.TurnRecord
	LastText  string
	// Steps are the last tool calls of Turn (todo tools excluded), oldest first.
	Steps []ActivityToolStep
	// TodoInput is the input of the latest todo tool call of Turn (TodoWrite, update_plan, todowrite).
	TodoInput map[string]any
	Pending   []ActivityPendingRow
	Tasks     []protocol.ThreadActivityTask
}

// activityTodoTools are tool names whose input is the agent's todo list / plan.
const activityTodoToolsSQL = `('todowrite', 'todo_write', 'update_plan')`

// activityInputSQL is a tool call's input without the fields that carry file bodies or diffs.
const activityInputSQL = `COALESCE(payload->'input', '{}'::jsonb) - 'content' - 'new_string' - 'old_string' - 'edits' - 'changes' - '_partialInput' - 'todos' - 'plan'`

// GetThreadActivitySource loads what a thread is doing now. stepLimit caps the tool steps
// (default 5).
func (d *DB) GetThreadActivitySource(ctx context.Context, threadID string, stepLimit int) (ThreadActivitySource, error) {
	if stepLimit <= 0 {
		stepLimit = 5
	}
	var src ThreadActivitySource
	if err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM turns WHERE thread_id = $1`, threadID).Scan(&src.TurnCount); err != nil {
		return src, fmt.Errorf("count thread turns: %w", err)
	}

	var lastText *string
	err := d.pool.QueryRow(ctx, `
		SELECT left(payload->>'content', 4000)
		FROM thread_blocks
		WHERE thread_id = $1 AND kind = 'text' AND COALESCE(payload->>'content', '') <> ''
		ORDER BY seq DESC
		LIMIT 1
	`, threadID).Scan(&lastText)
	if err != nil && err != pgx.ErrNoRows {
		return src, fmt.Errorf("latest thread text: %w", err)
	}
	src.LastText = derefString(lastText)

	if src.TurnCount == 0 {
		return src, nil
	}
	turns, err := d.listTurnsTail(ctx, threadID, 1)
	if err != nil {
		return src, err
	}
	if len(turns) == 0 {
		return src, nil
	}
	turn := turns[0]
	src.Turn = &turn

	rows, err := d.pool.Query(ctx, `
		SELECT COALESCE(payload->>'toolName', ''), COALESCE(payload->>'status', ''), `+activityInputSQL+`,
			CASE WHEN jsonb_typeof(payload->'input'->'changes') = 'array'
				THEN jsonb_path_query_array(payload->'input'->'changes', '$[*].path') ELSE '[]'::jsonb END,
			COALESCE(left(payload->'input'->>'_partialInput', 400), '')
		FROM thread_blocks
		WHERE thread_id = $1 AND turn_id = $2 AND kind = 'tool_call'
			AND lower(COALESCE(payload->>'toolName', '')) NOT IN `+activityTodoToolsSQL+`
		ORDER BY seq DESC
		LIMIT $3
	`, threadID, turn.ID, stepLimit)
	if err != nil {
		return src, fmt.Errorf("list activity steps: %w", err)
	}
	for rows.Next() {
		var step ActivityToolStep
		var rawInput, rawPaths []byte
		if err := rows.Scan(&step.ToolName, &step.Status, &rawInput, &rawPaths, &step.Partial); err != nil {
			rows.Close()
			return src, fmt.Errorf("scan activity step: %w", err)
		}
		step.Input = decodeJSONObject(rawInput)
		_ = json.Unmarshal(rawPaths, &step.Paths)
		src.Steps = append(src.Steps, step)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return src, fmt.Errorf("iterate activity steps: %w", err)
	}
	for i, j := 0, len(src.Steps)-1; i < j; i, j = i+1, j-1 {
		src.Steps[i], src.Steps[j] = src.Steps[j], src.Steps[i]
	}

	var rawTodo []byte
	err = d.pool.QueryRow(ctx, `
		SELECT payload->'input'
		FROM thread_blocks
		WHERE thread_id = $1 AND turn_id = $2 AND kind = 'tool_call'
			AND lower(COALESCE(payload->>'toolName', '')) IN `+activityTodoToolsSQL+`
		ORDER BY seq DESC
		LIMIT 1
	`, threadID, turn.ID).Scan(&rawTodo)
	if err != nil && err != pgx.ErrNoRows {
		return src, fmt.Errorf("latest activity todo: %w", err)
	}
	src.TodoInput = decodeJSONObject(rawTodo)

	rows, err = d.pool.Query(ctx, `
		SELECT kind,
			COALESCE(payload->>'approvalId', payload->>'questionId', payload->>'planId', id),
			COALESCE(payload->>'toolName', ''), COALESCE(payload->>'reason', ''),
			COALESCE(payload->>'title', ''), left(COALESCE(payload->>'overview', ''), 600),
			`+activityInputSQL+`,
			COALESCE(payload->'questions', '[]'::jsonb)
		FROM thread_blocks
		WHERE thread_id = $1 AND turn_id = $2 AND kind IN ('approval', 'question', 'plan')
			AND COALESCE(payload->>'status', '') IN ('pending', 'proposed')
		ORDER BY seq ASC
		LIMIT 5
	`, threadID, turn.ID)
	if err != nil {
		return src, fmt.Errorf("list activity gates: %w", err)
	}
	for rows.Next() {
		var row ActivityPendingRow
		var rawInput, rawQuestions []byte
		if err := rows.Scan(&row.Kind, &row.ID, &row.ToolName, &row.Reason, &row.Title, &row.Overview, &rawInput, &rawQuestions); err != nil {
			rows.Close()
			return src, fmt.Errorf("scan activity gate: %w", err)
		}
		row.Input = decodeJSONObject(rawInput)
		var questions []struct {
			Prompt string `json:"prompt"`
		}
		if json.Unmarshal(rawQuestions, &questions) == nil {
			for _, q := range questions {
				row.Questions = append(row.Questions, q.Prompt)
			}
		}
		src.Pending = append(src.Pending, row)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return src, fmt.Errorf("iterate activity gates: %w", err)
	}

	rows, err = d.pool.Query(ctx, `
		SELECT COALESCE(payload->'task'->>'kind', ''), COALESCE(payload->'task'->>'title', ''),
			COALESCE(payload->'task'->>'status', payload->>'status', ''),
			COALESCE(payload->'task'->>'liveActivity', '')
		FROM thread_blocks
		WHERE thread_id = $1 AND turn_id = $2 AND kind = 'task'
			AND COALESCE(payload->'task'->>'status', payload->>'status', '') IN ('running', 'waiting')
		ORDER BY seq ASC
		LIMIT 5
	`, threadID, turn.ID)
	if err != nil {
		return src, fmt.Errorf("list activity tasks: %w", err)
	}
	for rows.Next() {
		var task protocol.ThreadActivityTask
		if err := rows.Scan(&task.Kind, &task.Title, &task.Status, &task.Activity); err != nil {
			rows.Close()
			return src, fmt.Errorf("scan activity task: %w", err)
		}
		src.Tasks = append(src.Tasks, task)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return src, fmt.Errorf("iterate activity tasks: %w", err)
	}
	return src, nil
}

func decodeJSONObject(raw []byte) map[string]any {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var out map[string]any
	if json.Unmarshal(raw, &out) != nil {
		return nil
	}
	return out
}

// ThreadNowDoing is the latest assistant text and tool call of a thread.
type ThreadNowDoing struct {
	Text     string
	TextSeq  int64
	ToolName string
	Input    map[string]any
	// Partial is the head of the streamed input JSON while the call is still being written.
	Partial string
	ToolSeq int64
	// ToolRunning is true while the newest tool call has not finished.
	ToolRunning bool
}

// ListThreadNowDoing returns, per thread id, its newest assistant text and newest tool call.
// Each lookup walks one thread's (thread_id, seq) index backwards and stops at the first hit.
func (d *DB) ListThreadNowDoing(ctx context.Context, threadIDs []string) (map[string]ThreadNowDoing, error) {
	out := make(map[string]ThreadNowDoing, len(threadIDs))
	if len(threadIDs) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT t.id, COALESCE(tx.content, ''), COALESCE(tx.seq, 0), COALESCE(tc.tool_name, ''), tc.input,
			COALESCE(tc.seq, 0), COALESCE(tc.status, ''), COALESCE(tc.partial, '')
		FROM unnest($1::text[]) AS t(id)
		LEFT JOIN LATERAL (
			SELECT left(payload->>'content', 400) AS content, seq
			FROM thread_blocks
			WHERE thread_id = t.id AND kind = 'text' AND COALESCE(payload->>'content', '') <> ''
			ORDER BY seq DESC
			LIMIT 1
		) tx ON TRUE
		LEFT JOIN LATERAL (
			SELECT COALESCE(payload->>'toolName', '') AS tool_name, `+activityInputSQL+` AS input,
				seq, COALESCE(payload->>'status', '') AS status,
				left(payload->'input'->>'_partialInput', 400) AS partial
			FROM thread_blocks
			WHERE thread_id = t.id AND kind = 'tool_call'
				AND lower(COALESCE(payload->>'toolName', '')) NOT IN `+activityTodoToolsSQL+`
			ORDER BY seq DESC
			LIMIT 1
		) tc ON TRUE
	`, threadIDs)
	if err != nil {
		return nil, fmt.Errorf("list thread now doing: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, toolStatus string
		var nd ThreadNowDoing
		var rawInput []byte
		if err := rows.Scan(&id, &nd.Text, &nd.TextSeq, &nd.ToolName, &rawInput, &nd.ToolSeq, &toolStatus, &nd.Partial); err != nil {
			return nil, fmt.Errorf("scan thread now doing: %w", err)
		}
		nd.Input = decodeJSONObject(rawInput)
		nd.ToolRunning = toolStatus == "running"
		out[id] = nd
	}
	return out, rows.Err()
}

// ListThreadsByIDs returns the threads with the given ids (any order; unknown ids are skipped).
func (d *DB) ListThreadsByIDs(ctx context.Context, ids []string) ([]protocol.Thread, error) {
	out := make([]protocol.Thread, 0, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `SELECT `+threadSelectCols+` FROM threads WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, fmt.Errorf("list threads by ids: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, fmt.Errorf("scan thread: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListThreadsOnBranch returns non-archived threads of workspaceID working on branch, newest
// activity first, excluding excludeID. With a projectID it matches threads of that project;
// without one, threads on the same target (a bare branch name says little across repos).
func (d *DB) ListThreadsOnBranch(ctx context.Context, workspaceID, projectID, targetID, branch, excludeID string, limit int) ([]protocol.Thread, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	if limit <= 0 || limit > 100 {
		limit = 20
	}
	out := make([]protocol.Thread, 0)
	if branch == "" {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT `+threadSelectCols+`
		FROM threads
		WHERE workspace_id = $1 AND archived = FALSE AND branch = $2 AND id <> $3 AND parent_thread_id IS NULL
			AND (CASE WHEN $4 <> '' THEN project_id = $4 ELSE target_id = $5 END)
		ORDER BY last_activity_at DESC
		LIMIT $6
	`, workspaceID, branch, excludeID, projectID, targetID, limit)
	if err != nil {
		return nil, fmt.Errorf("list threads on branch: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, fmt.Errorf("scan thread: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListAssignedIssueCodes returns, per thread id, the code of the open issue assigned to it
// (the most recently updated one when there are several).
func (d *DB) ListAssignedIssueCodes(ctx context.Context, workspaceID string, threadIDs []string) (map[string]string, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	out := make(map[string]string, len(threadIDs))
	if len(threadIDs) == 0 {
		return out, nil
	}
	args := []any{workspaceID, threadIDs}
	clause := issueViewerSQL(ctx, &args)
	rows, err := d.pool.Query(ctx, `
		SELECT DISTINCT ON (assigned_thread_id) assigned_thread_id, code
		FROM issues i
		WHERE workspace_id = $1 AND assigned_thread_id = ANY($2) AND `+clause+`
			AND status NOT IN ('done', 'cancelled')
		ORDER BY assigned_thread_id, updated_at DESC
	`, args...)
	if err != nil {
		return nil, fmt.Errorf("list assigned issue codes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var tid, code string
		if err := rows.Scan(&tid, &code); err != nil {
			return nil, fmt.Errorf("scan assigned issue code: %w", err)
		}
		out[tid] = code
	}
	return out, rows.Err()
}

// hydrateCrewGateIDs reads identities only, in one batch restricted to visible crew.
// Two approvals can replace each other in one turn without changing the linked issue.
func (d *DB) hydrateCrewGateIDs(ctx context.Context, crew []protocol.Thread) error {
	ids := make([]string, 0)
	byID := make(map[string]*protocol.Thread)
	for i := range crew {
		th := &crew[i]
		if isAwaitingOwnerThreadStatus(string(th.Status)) {
			ids = append(ids, th.ID)
			byID[th.ID] = th
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT thread_id, id, COALESCE(payload->>'approvalId', payload->>'questionId', payload->>'planId', '')
		FROM thread_blocks
		WHERE thread_id = ANY($1) AND kind IN ('approval', 'question', 'plan')
		  AND payload->>'status' IN ('pending', 'proposed')
		ORDER BY thread_id, seq, id
	`, ids)
	if err != nil {
		return fmt.Errorf("list crew gate IDs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var threadID, blockID, requestID string
		if err := rows.Scan(&threadID, &blockID, &requestID); err != nil {
			return fmt.Errorf("scan crew gate ID: %w", err)
		}
		th := byID[threadID]
		th.PendingGateIDs = append(th.PendingGateIDs, blockID+":"+requestID)
	}
	return rows.Err()
}
