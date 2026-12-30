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

// CreateTurn creates a turn. It returns ErrTurnsHeld while an operator holds new turns.
func (d *DB) CreateTurn(ctx context.Context, turn protocol.TurnRecord) (protocol.TurnRecord, error) {
	return d.createTurn(ctx, turn, nil, nil)
}

// StartThreadTurn creates a turn and marks its thread as running, all or nothing: a start that is
// refused leaves no trace. settings are the thread's settings and place when this start changes
// them (nil = unchanged). queuedIDs are the queued messages the turn is made of: they leave the queue
// here, so a crash leaves either them or the turn. Those are refused with ErrThreadBusy while another
// turn of the thread runs, and with ErrQueuedMessageGone when one was withdrawn or already sent. After
// ErrCommitUnknown ask StartedTurn.
func (d *DB) StartThreadTurn(ctx context.Context, turn protocol.TurnRecord, queuedIDs []string, settings *protocol.Thread) (protocol.TurnRecord, error) {
	return d.createTurn(ctx, turn, queuedIDs, func(ctx context.Context, tx pgx.Tx) error {
		return markThreadRunning(ctx, tx, turn.ThreadID, settings)
	})
}

func markThreadRunning(ctx context.Context, tx pgx.Tx, threadID string, s *protocol.Thread) error {
	var err error
	if s == nil {
		_, err = tx.Exec(ctx, `UPDATE threads SET status = 'running' WHERE id = $1`, threadID)
	} else {
		_, err = tx.Exec(ctx, `UPDATE threads SET status = 'running', project_id = $2, target_id = $3, cwd = $4, branch = $5, worktree_path = $6,
			harness = $7, model_key = $8, route_id = $9, effort = $10, fast_mode = $11, plan_mode = $12, permission_mode = $13,
			harness_session_id = $14, resume_session_at = $15 WHERE id = $1`,
			threadID, nullableString(s.ProjectID), s.TargetID, s.Cwd, s.Branch, s.WorktreePath,
			string(s.Harness), s.ModelKey, s.RouteID, string(s.Effort), s.FastMode, s.PlanMode, s.PermissionMode,
			s.HarnessSessionID, s.ResumeSessionAt)
	}
	if err != nil {
		return fmt.Errorf("update thread for new turn: %w", err)
	}
	return nil
}

func (d *DB) createTurn(ctx context.Context, turn protocol.TurnRecord, queuedIDs []string, start func(context.Context, pgx.Tx) error) (protocol.TurnRecord, error) {
	if turn.ID == "" {
		turn.ID = uuid.NewString()
	}
	if turn.Status == "" {
		turn.Status = protocol.TurnStatusQueued
	}
	if turn.Harness == "" {
		turn.Harness = protocol.HarnessClaudeCode
	}
	attachments := turn.Attachments
	if attachments == nil {
		attachments = []protocol.TurnAttachment{}
	}
	attJSON, err := json.Marshal(attachments)
	if err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("marshal attachments: %w", err)
	}
	var sourceJSON []byte
	if turn.Source != nil && turn.Source.Kind != "" {
		if sourceJSON, err = json.Marshal(turn.Source); err != nil {
			return protocol.TurnRecord{}, fmt.Errorf("marshal turn source: %w", err)
		}
	}
	var replyToJSON []byte
	if turn.ReplyTo != nil && turn.ReplyTo.TurnID != "" {
		if replyToJSON, err = json.Marshal(turn.ReplyTo); err != nil {
			return protocol.TurnRecord{}, fmt.Errorf("marshal turn reply_to: %w", err)
		}
	}

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("begin create turn tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := refuseWhileHeld(ctx, tx); err != nil {
		return protocol.TurnRecord{}, err
	}
	var issueID *string
	var added []protocol.ChatBlock
	if turn.Replaces != "" {
		// Read the binding before takeBackLastTurn removes its predecessor.
		if issueID, err = priorTurnIssue(ctx, tx, turn.ThreadID, turn.Replaces); err != nil {
			return protocol.TurnRecord{}, err
		}
		if added, err = takeBackLastTurn(ctx, tx, turn); err != nil {
			return protocol.TurnRecord{}, err
		}
	}
	var crew, queuedRetry bool
	if err := tx.QueryRow(ctx, `SELECT captain_id IS NOT NULL AND NOT is_captain FROM threads WHERE id = $1 FOR NO KEY UPDATE`, turn.ThreadID).Scan(&crew); err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("lock thread: %w", err)
	}
	if len(queuedIDs) > 0 {
		if err := refuseBusyThread(ctx, tx, turn.ThreadID); err != nil {
			return protocol.TurnRecord{}, err
		}
		if crew {
			if issueID, queuedRetry, err = queuedRetryIssue(ctx, tx, turn.ThreadID, queuedIDs); err != nil {
				return protocol.TurnRecord{}, err
			}
		}
		if err := takeQueuedMessages(ctx, tx, turn.ThreadID, turn.ID, queuedIDs); err != nil {
			return protocol.TurnRecord{}, err
		}
	} else {
		queuedIDs = []string{}
		if turn.Replaces == "" { // else the turn before it has settled them
			if err := settleTurnFacts(ctx, tx, turn); err != nil {
				return protocol.TurnRecord{}, err
			}
		}
	}
	if err := takeContinue(ctx, tx, turn); err != nil {
		return protocol.TurnRecord{}, err
	}
	if crew && turn.Replaces == "" && !queuedRetry {
		if issueID, err = crewIssueAtStart(ctx, tx, turn); err != nil {
			return protocol.TurnRecord{}, fmt.Errorf("identify turn issue: %w", err)
		}
	}
	if start != nil {
		if err := start(ctx, tx); err != nil {
			return protocol.TurnRecord{}, err
		}
	}

	now := time.Now().UTC()
	var turnIdx int
	if turn.TurnIndex > 0 {
		turnIdx = turn.TurnIndex
	} else {
		if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(turn_index), 0) + 1 FROM turns WHERE thread_id = $1`, turn.ThreadID).Scan(&turnIdx); err != nil {
			return protocol.TurnRecord{}, fmt.Errorf("next turn index: %w", err)
		}
	}

	var userID *string
	var rawAtt []byte
	var rawSource []byte
	var rawSetup []byte
	var rawReplyTo []byte
	var harness, effort, status string
	var startedAt time.Time
	var completedAt *time.Time

	err = tx.QueryRow(ctx, `
		INSERT INTO turns (
			id, thread_id, user_id, turn_index, user_message, attachments,
			harness, model_key, route_id, effort, fast_mode, plan_mode,
			status, error_code, error_message, started_at, completed_at, duration_ms,
			harness_user_message_id, harness_assistant_message_id, source, intent, reply_to,
			created_at, updated_at, queued_ids, caused_by, caused_via, caused_directly, on_credits, crew_issue_id
		)
		VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11, $12,
			$13, $14, $15, $16, NULL, NULL,
			$17, $18, $19, $20, $21,
			$16, $16, $22, $23, $24, $25, $26, $27
		)
		RETURNING id, thread_id, user_id, turn_index, user_message, attachments,
			harness, model_key, route_id, effort, fast_mode, plan_mode,
			status, error_code, error_message, started_at, completed_at, duration_ms,
			harness_user_message_id, harness_assistant_message_id, source, intent, sandbox_request_id, setup_status, reply_to, caused_by, caused_via, caused_directly
	`, turn.ID, turn.ThreadID, nullableString(turn.UserID), turnIdx, turn.UserMessage, attJSON,
		string(turn.Harness), turn.ModelKey, turn.RouteID, string(turn.Effort), turn.FastMode, turn.PlanMode,
		string(turn.Status), turn.ErrorCode, turn.ErrorMessage, now,
		turn.HarnessUserMessageID, turn.HarnessAssistantMessageID, sourceJSON, string(turn.Intent), replyToJSON, queuedIDs, strings.TrimSpace(turn.CausedBy), string(turn.CausedVia), turn.CausedDirectly, turn.OnCredits, issueID).Scan(
		&turn.ID, &turn.ThreadID, &userID, &turn.TurnIndex, &turn.UserMessage, &rawAtt,
		&harness, &turn.ModelKey, &turn.RouteID, &effort, &turn.FastMode, &turn.PlanMode,
		&status, &turn.ErrorCode, &turn.ErrorMessage, &startedAt, &completedAt, &turn.DurationMS,
		&turn.HarnessUserMessageID, &turn.HarnessAssistantMessageID, &rawSource, &turn.Intent, &turn.SandboxRequestID, &rawSetup, &rawReplyTo, &turn.CausedBy, &turn.CausedVia, &turn.CausedDirectly,
	)
	if err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("create turn: %w", err)
	}
	if err := keepAdded(ctx, tx, turn, added, now); err != nil {
		return protocol.TurnRecord{}, err
	}
	if err := keepPlaceTx(ctx, tx, turn); err != nil {
		return protocol.TurnRecord{}, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE threads
		SET last_turn_id = $2, message_count = message_count + 1, last_activity_at = $3, updated_at = $3
		WHERE id = $1
	`, turn.ThreadID, turn.ID, now); err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("update thread for new turn: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("commit create turn tx: %w: %w", ErrCommitUnknown, err)
	}

	return hydrateTurnReplyTo(rawReplyTo, hydrateTurnSetup(rawSetup, hydrateTurn(turn, userID, rawAtt, rawSource, harness, effort, status, startedAt, completedAt))), nil
}

func priorTurnIssue(ctx context.Context, tx pgx.Tx, threadID, turnID string) (*string, error) {
	var id *string
	err := tx.QueryRow(ctx, `SELECT (SELECT crew_issue_id FROM turns WHERE thread_id = $1 AND id = $2)`, threadID, turnID).Scan(&id)
	return id, err
}

// Choose once in the transaction that takes the queue and creates the turn.
// A dispatch or a single comment/answer narrows the candidates. A stale
// reference or a batch of answers never means "pick another".
func crewIssueAtStart(ctx context.Context, tx pgx.Tx, turn protocol.TurnRecord) (*string, error) {
	code, captain := "", ""
	if src := turn.Source; src != nil {
		switch src.Kind {
		case protocol.MessageSourceRestart:
			return priorTurnIssue(ctx, tx, turn.ThreadID, src.CutTurnID)
		case protocol.MessageSourceIssueComment:
			code = strings.TrimSpace(src.IssueCode)
			if code == "" || len(src.Items) != 0 {
				return nil, nil
			}
		case protocol.MessageSourceThread:
			if src.IssueCode != "" {
				if src.Relation != "captain" || src.ThreadID == "" {
					return nil, nil
				}
				code, captain = src.IssueCode, src.ThreadID
			}
		}
	}
	// Count assignments, not a page of issue links. Two rule out an implicit selection.
	rows, err := tx.Query(ctx, `
		SELECT i.id FROM issues i JOIN threads t ON t.id = i.assigned_thread_id AND t.workspace_id = i.workspace_id
		WHERE t.id = $1 AND i.deleted_private_thread_id IS NULL AND ($2 = '' OR i.code = $2)
		  AND ($3 = '' OR t.captain_id = $3)
		LIMIT 2`, turn.ThreadID, code, captain)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(ids) != 1 {
		return nil, err
	}
	return &ids[0], nil
}

// CrewTurnIssue reads the live state of the same assignment, including after
// a server restart. A deleted, reassigned or inaccessible issue is missing.
func (d *DB) CrewTurnIssue(ctx context.Context, threadID, turnID string) (protocol.Issue, error) {
	args := []any{threadID, turnID}
	visible := issueViewerSQL(ctx, &args)
	issue, err := scanIssue(d.pool.QueryRow(ctx, `
		SELECT `+issueSelectColsAliased+`
		FROM turns u JOIN threads t ON t.id = u.thread_id
		JOIN issues i ON i.id = u.crew_issue_id AND i.workspace_id = t.workspace_id AND i.assigned_thread_id = t.id
		WHERE t.id = $1 AND u.id = $2 AND t.captain_id IS NOT NULL
		  AND (i.captain_id IS NULL OR i.captain_id = t.captain_id) AND `+visible, args...))
	return issue, mapNotFound(err)
}

func (d *DB) GetTurn(ctx context.Context, id string) (protocol.TurnRecord, error) {
	var turn protocol.TurnRecord
	var userID *string
	var rawAtt []byte
	var rawSource []byte
	var rawSetup []byte
	var rawReplyTo []byte
	var harness, effort, status string
	var startedAt time.Time
	var completedAt *time.Time

	err := d.pool.QueryRow(ctx, `
		SELECT id, thread_id, user_id, turn_index, user_message, attachments,
			harness, model_key, route_id, effort, fast_mode, plan_mode,
			status, error_code, error_message, started_at, completed_at, duration_ms,
			harness_user_message_id, harness_assistant_message_id, source, intent, sandbox_request_id, setup_status, reply_to, caused_by, caused_via, caused_directly
		FROM turns WHERE id = $1
	`, id).Scan(
		&turn.ID, &turn.ThreadID, &userID, &turn.TurnIndex, &turn.UserMessage, &rawAtt,
		&harness, &turn.ModelKey, &turn.RouteID, &effort, &turn.FastMode, &turn.PlanMode,
		&status, &turn.ErrorCode, &turn.ErrorMessage, &startedAt, &completedAt, &turn.DurationMS,
		&turn.HarnessUserMessageID, &turn.HarnessAssistantMessageID, &rawSource, &turn.Intent, &turn.SandboxRequestID, &rawSetup, &rawReplyTo, &turn.CausedBy, &turn.CausedVia, &turn.CausedDirectly,
	)
	if err != nil {
		return protocol.TurnRecord{}, mapNotFound(err)
	}
	return hydrateTurnReplyTo(rawReplyTo, hydrateTurnSetup(rawSetup, hydrateTurn(turn, userID, rawAtt, rawSource, harness, effort, status, startedAt, completedAt))), nil
}

func (d *DB) ListTurns(ctx context.Context, threadID string) ([]protocol.TurnRecord, error) {
	return listTurns(ctx, d.pool, threadID)
}

func listTurns(ctx context.Context, q rowQuerier, threadID string) ([]protocol.TurnRecord, error) {
	rows, err := q.Query(ctx, `
		SELECT id, thread_id, user_id, turn_index, user_message, attachments,
			harness, model_key, route_id, effort, fast_mode, plan_mode,
			status, error_code, error_message, started_at, completed_at, duration_ms,
			harness_user_message_id, harness_assistant_message_id, source, intent, sandbox_request_id, setup_status, reply_to, caused_by, caused_via, caused_directly, blocks_through_seq
		FROM turns WHERE thread_id = $1 ORDER BY turn_index ASC, created_at ASC
	`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list turns: %w", err)
	}
	defer rows.Close()
	return scanTurnRows(rows)
}

func (d *DB) UpdateTurnStatus(ctx context.Context, turnID string, status protocol.TurnStatus, errCode, errMsg string, durationMS *int64) (protocol.TurnRecord, error) {
	return updateTurnStatus(ctx, d.pool, turnID, status, errCode, errMsg, durationMS)
}

func updateTurnStatus(ctx context.Context, q rowQuerier, turnID string, status protocol.TurnStatus, errCode, errMsg string, durationMS *int64) (protocol.TurnRecord, error) {
	now := time.Now().UTC()
	var completedAt *time.Time
	if status == protocol.TurnStatusCompleted || status == protocol.TurnStatusFailed || status == protocol.TurnStatusCancelled {
		completedAt = &now
	}

	var turn protocol.TurnRecord
	var userID *string
	var rawAtt []byte
	var rawSource []byte
	var rawSetup []byte
	var rawReplyTo []byte
	var harness, effort, st string
	var startedAt time.Time
	var dbCompletedAt *time.Time

	err := q.QueryRow(ctx, `
		UPDATE turns
		SET status = $2,
			error_code = $3,
			error_message = $4,
			completed_at = COALESCE($5, completed_at),
			duration_ms = COALESCE($6, duration_ms),
			updated_at = $7
		WHERE id = $1
		RETURNING id, thread_id, user_id, turn_index, user_message, attachments,
			harness, model_key, route_id, effort, fast_mode, plan_mode,
			status, error_code, error_message, started_at, completed_at, duration_ms,
			harness_user_message_id, harness_assistant_message_id, source, intent, sandbox_request_id, setup_status, reply_to, caused_by, caused_via, caused_directly
	`, turnID, string(status), errCode, errMsg, completedAt, durationMS, now).Scan(
		&turn.ID, &turn.ThreadID, &userID, &turn.TurnIndex, &turn.UserMessage, &rawAtt,
		&harness, &turn.ModelKey, &turn.RouteID, &effort, &turn.FastMode, &turn.PlanMode,
		&st, &turn.ErrorCode, &turn.ErrorMessage, &startedAt, &dbCompletedAt, &turn.DurationMS,
		&turn.HarnessUserMessageID, &turn.HarnessAssistantMessageID, &rawSource, &turn.Intent, &turn.SandboxRequestID, &rawSetup, &rawReplyTo, &turn.CausedBy, &turn.CausedVia, &turn.CausedDirectly,
	)
	if err != nil {
		return protocol.TurnRecord{}, mapNotFound(err)
	}
	return hydrateTurnReplyTo(rawReplyTo, hydrateTurnSetup(rawSetup, hydrateTurn(turn, userID, rawAtt, rawSource, harness, effort, st, startedAt, dbCompletedAt))), nil
}

// UpdateTurnHarnessIDs records the harness-native user/assistant message UUIDs (or turn IDs) for rewind & file restore.
func (d *DB) UpdateTurnHarnessIDs(ctx context.Context, turnID, userMsgID, assistantMsgID string) error {
	if userMsgID == "" && assistantMsgID == "" {
		return nil
	}
	now := time.Now().UTC()
	_, err := d.pool.Exec(ctx, `
		UPDATE turns
		SET harness_user_message_id = CASE WHEN $2 <> '' THEN $2 ELSE harness_user_message_id END,
			harness_assistant_message_id = CASE WHEN $3 <> '' THEN $3 ELSE harness_assistant_message_id END,
			updated_at = $4
		WHERE id = $1
	`, turnID, userMsgID, assistantMsgID, now)
	if err != nil {
		return fmt.Errorf("update turn harness ids: %w", err)
	}
	return nil
}

// hydrateTurnSetup attaches a cloud turn's persisted Setup environment block (TON-209).
func hydrateTurnSetup(raw []byte, turn protocol.TurnRecord) protocol.TurnRecord {
	if len(raw) > 0 && string(raw) != "null" {
		var st protocol.ThreadCheckoutStatus
		if json.Unmarshal(raw, &st) == nil && st.Phase != "" {
			turn.SetupStatus = &st
		}
	}
	return turn
}

// hydrateTurnReplyTo attaches a turn's structured reply reference when present (TON-316).
func hydrateTurnReplyTo(raw []byte, turn protocol.TurnRecord) protocol.TurnRecord {
	if len(raw) > 0 && string(raw) != "null" {
		var ref protocol.TurnReplyRef
		if json.Unmarshal(raw, &ref) == nil && ref.TurnID != "" {
			turn.ReplyTo = &ref
		}
	}
	return turn
}

func hydrateTurn(
	turn protocol.TurnRecord,
	userID *string,
	rawAtt []byte,
	rawSource []byte,
	harness, effort, status string,
	startedAt time.Time,
	completedAt *time.Time,
) protocol.TurnRecord {
	turn.UserID = derefString(userID)
	turn.Harness = protocol.HarnessID(harness)
	turn.Effort = protocol.EffortLevel(effort)
	turn.Status = protocol.TurnStatus(status)
	if len(rawAtt) > 0 {
		var atts []protocol.TurnAttachment
		if json.Unmarshal(rawAtt, &atts) == nil && len(atts) > 0 {
			turn.Attachments = atts
		}
	}
	turn.Source = nil
	if len(rawSource) > 0 && string(rawSource) != "null" {
		var src protocol.MessageSource
		if json.Unmarshal(rawSource, &src) == nil && src.Kind != "" {
			turn.Source = &src
		}
	}
	turn.StartedAt = formatTS(startedAt)
	turn.CompletedAt = formatOptionalTS(completedAt)
	return turn
}

// DeleteTurnsFrom removes turns (along with their blocks, events, and usage rows)
// from fromTurnIndex onward inside a single transaction and reconciles thread counters.
func (d *DB) DeleteTurnsFrom(ctx context.Context, threadID string, fromTurnIndex int) error {
	_, err := d.RewindTurnsFrom(ctx, threadID, fromTurnIndex, nil, nil)
	return err
}

// RewindTurnsFrom removes turns (and their blocks, events, tasks, and usage) from fromTurnIndex onward,
// reconciles thread counters, optionally updates harness_session_id / resume_session_at, and returns the removed turn IDs.
func (d *DB) RewindTurnsFrom(ctx context.Context, threadID string, fromTurnIndex int, nextSessionID, nextResumeAt *string) ([]string, error) {
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return nil, fmt.Errorf("begin rewind turns tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	removedIDs, err := rewindTurns(ctx, tx, threadID, fromTurnIndex, nextSessionID, nextResumeAt)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit rewind turns tx: %w", err)
	}
	return removedIDs, nil
}

func rewindTurns(ctx context.Context, tx pgx.Tx, threadID string, fromTurnIndex int, nextSessionID, nextResumeAt *string) ([]string, error) {
	var lockedID, curSessionID, curResumeAt string
	if err := tx.QueryRow(ctx, `SELECT id, harness_session_id, resume_session_at FROM threads WHERE id = $1 FOR UPDATE`, threadID).Scan(&lockedID, &curSessionID, &curResumeAt); err != nil {
		return nil, mapNotFound(err)
	}

	rows, err := tx.Query(ctx, `
		SELECT id FROM turns
		WHERE thread_id = $1 AND turn_index >= $2
		ORDER BY turn_index ASC, created_at ASC
	`, threadID, fromTurnIndex)
	if err != nil {
		return nil, fmt.Errorf("select turns to rewind: %w", err)
	}
	removedIDs := make([]string, 0)
	for rows.Next() {
		var tid string
		if err := rows.Scan(&tid); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan removed turn id: %w", err)
		}
		removedIDs = append(removedIDs, tid)
	}
	rows.Close()

	if _, err := tx.Exec(ctx, `
		DELETE FROM thread_blocks
		WHERE thread_id = $1
			AND turn_id IN (SELECT id FROM turns WHERE thread_id = $1 AND turn_index >= $2)
	`, threadID, fromTurnIndex); err != nil {
		return nil, fmt.Errorf("delete thread blocks from turn %d: %w", fromTurnIndex, err)
	}

	if _, err := tx.Exec(ctx, `
		DELETE FROM thread_events
		WHERE thread_id = $1
			AND turn_id IN (SELECT id FROM turns WHERE thread_id = $1 AND turn_index >= $2)
	`, threadID, fromTurnIndex); err != nil {
		return nil, fmt.Errorf("delete thread events from turn %d: %w", fromTurnIndex, err)
	}

	if _, err := tx.Exec(ctx, `
		DELETE FROM turn_usage
		WHERE thread_id = $1
			AND turn_id IN (SELECT id FROM turns WHERE thread_id = $1 AND turn_index >= $2)
	`, threadID, fromTurnIndex); err != nil {
		return nil, fmt.Errorf("delete turn usage from turn %d: %w", fromTurnIndex, err)
	}

	if _, err := tx.Exec(ctx, `
		DELETE FROM turns
		WHERE thread_id = $1 AND turn_index >= $2
	`, threadID, fromTurnIndex); err != nil {
		return nil, fmt.Errorf("delete turns from %d: %w", fromTurnIndex, err)
	}

	// Reconcile thread counters (message_count, last_turn_id, total_cost_usd, last_usage).
	// Keep threads.last_seq monotonically increasing so live WebSocket clients never see seq rollbacks.
	var msgCount int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM turns WHERE thread_id = $1`, threadID).Scan(&msgCount); err != nil {
		return nil, fmt.Errorf("count remaining turns: %w", err)
	}

	var lastTurnID string
	_ = tx.QueryRow(ctx, `
		SELECT id FROM turns
		WHERE thread_id = $1
		ORDER BY turn_index DESC, created_at DESC
		LIMIT 1
	`, threadID).Scan(&lastTurnID)

	var totalCost float64
	if err := tx.QueryRow(ctx, `SELECT COALESCE(SUM(cost_usd), 0) FROM turn_usage WHERE thread_id = $1`, threadID).Scan(&totalCost); err != nil {
		return nil, fmt.Errorf("sum remaining cost: %w", err)
	}

	var lastUsageBytes []byte
	var lu protocol.TurnUsage
	if err := tx.QueryRow(ctx, `
		SELECT id, turn_id, thread_id, provider, model_key,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
			reasoning_tokens, total_tokens, cost_usd, context_used_percent, context_used_tokens, context_window
		FROM turn_usage
		WHERE thread_id = $1
		ORDER BY created_at DESC
		LIMIT 1
	`, threadID).Scan(
		&lu.ID, &lu.TurnID, &lu.ThreadID, &lu.Provider, &lu.ModelKey,
		&lu.InputTokens, &lu.OutputTokens, &lu.CacheReadTokens, &lu.CacheWriteTokens,
		&lu.ReasoningTokens, &lu.TotalTokens, &lu.CostUSD, &lu.ContextUsedPercent, &lu.ContextUsedTokens, &lu.ContextWindow,
	); err == nil {
		lastUsageBytes, _ = json.Marshal(lu)
	}

	effSessionID := curSessionID
	if nextSessionID != nil {
		effSessionID = *nextSessionID
	}
	effResumeAt := curResumeAt
	if nextResumeAt != nil {
		effResumeAt = *nextResumeAt
	}

	now := time.Now().UTC()
	var lastUsageArg any
	if len(lastUsageBytes) > 0 {
		lastUsageArg = lastUsageBytes
	}
	if _, err := tx.Exec(ctx, `
		UPDATE threads
		SET message_count = $2,
			last_turn_id = $3,
			total_cost_usd = $4,
			last_usage = $5,
			harness_session_id = $6,
			resume_session_at = $7,
			status = 'idle',
			last_activity_at = $8,
			updated_at = $8
		WHERE id = $1
	`, threadID, msgCount, lastTurnID, totalCost, lastUsageArg, effSessionID, effResumeAt, now); err != nil {
		return nil, fmt.Errorf("reconcile thread after turn rewind: %w", err)
	}
	return removedIDs, nil
}

func turnIDsFromRecords(turns []protocol.TurnRecord) []string {
	ids := make([]string, len(turns))
	for i := range turns {
		ids[i] = turns[i].ID
	}
	return ids
}

func reverseTurns(turns []protocol.TurnRecord) {
	for i, j := 0, len(turns)-1; i < j; i, j = i+1, j-1 {
		turns[i], turns[j] = turns[j], turns[i]
	}
}

func scanTurnRows(rows pgx.Rows) ([]protocol.TurnRecord, error) {
	out := make([]protocol.TurnRecord, 0)
	for rows.Next() {
		var turn protocol.TurnRecord
		var userID *string
		var rawAtt []byte
		var rawSource []byte
		var rawSetup []byte
		var rawReplyTo []byte
		var harness, effort, status string
		var startedAt time.Time
		var completedAt *time.Time
		if err := rows.Scan(
			&turn.ID, &turn.ThreadID, &userID, &turn.TurnIndex, &turn.UserMessage, &rawAtt,
			&harness, &turn.ModelKey, &turn.RouteID, &effort, &turn.FastMode, &turn.PlanMode,
			&status, &turn.ErrorCode, &turn.ErrorMessage, &startedAt, &completedAt, &turn.DurationMS,
			&turn.HarnessUserMessageID, &turn.HarnessAssistantMessageID, &rawSource, &turn.Intent, &turn.SandboxRequestID, &rawSetup, &rawReplyTo, &turn.CausedBy, &turn.CausedVia, &turn.CausedDirectly, &turn.BlocksThroughSeq,
		); err != nil {
			return nil, fmt.Errorf("scan turn: %w", err)
		}
		out = append(out, hydrateTurnReplyTo(rawReplyTo, hydrateTurnSetup(rawSetup, hydrateTurn(turn, userID, rawAtt, rawSource, harness, effort, status, startedAt, completedAt))))
	}
	return out, rows.Err()
}

func listTurnsTail(ctx context.Context, q rowQuerier, threadID string, limit int) ([]protocol.TurnRecord, error) {
	rows, err := q.Query(ctx, `
		SELECT id, thread_id, user_id, turn_index, user_message, attachments,
			harness, model_key, route_id, effort, fast_mode, plan_mode,
			status, error_code, error_message, started_at, completed_at, duration_ms,
			harness_user_message_id, harness_assistant_message_id, source, intent, sandbox_request_id, setup_status, reply_to, caused_by, caused_via, caused_directly, blocks_through_seq
		FROM turns
		WHERE thread_id = $1
		ORDER BY turn_index DESC, created_at DESC
		LIMIT $2
	`, threadID, limit)
	if err != nil {
		return nil, fmt.Errorf("list turns tail: %w", err)
	}
	defer rows.Close()
	turns, err := scanTurnRows(rows)
	if err != nil {
		return nil, err
	}
	reverseTurns(turns)
	return turns, nil
}

func listTurnsBefore(ctx context.Context, q rowQuerier, threadID string, beforeTurnIndex, limit int) ([]protocol.TurnRecord, error) {
	rows, err := q.Query(ctx, `
		SELECT id, thread_id, user_id, turn_index, user_message, attachments,
			harness, model_key, route_id, effort, fast_mode, plan_mode,
			status, error_code, error_message, started_at, completed_at, duration_ms,
			harness_user_message_id, harness_assistant_message_id, source, intent, sandbox_request_id, setup_status, reply_to, caused_by, caused_via, caused_directly, blocks_through_seq
		FROM turns
		WHERE thread_id = $1 AND turn_index < $2
		ORDER BY turn_index DESC, created_at DESC
		LIMIT $3
	`, threadID, beforeTurnIndex, limit)
	if err != nil {
		return nil, fmt.Errorf("list turns before: %w", err)
	}
	defer rows.Close()
	turns, err := scanTurnRows(rows)
	if err != nil {
		return nil, err
	}
	reverseTurns(turns)
	return turns, nil
}
