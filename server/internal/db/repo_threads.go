package db

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ThreadFilter configures ListThreads filtering.
type ThreadFilter struct {
	WorkspaceID string
	// ViewerUserID is who the list is for: private threads are returned only when they created
	// them. Empty means nobody in particular, so no private threads (TON-134, tenancy T12).
	ViewerUserID string
	// AllVisibility returns private threads of every user too. Only for server bookkeeping that
	// never shows the result to a person or an agent (git watching, archiving a bot's crew).
	AllVisibility   bool
	ProjectID       string
	TargetID        string
	Status          protocol.ThreadStatus
	Query           string
	IncludeArchived bool
	IsCaptain       *bool
	CaptainID       string
	// IntegrationBotID lists that captain's integration threads; OriginThreadID lists the threads
	// a thread started (its crew, for an integration thread).
	IntegrationBotID string
	OriginThreadID   string
	// ParticipantUserID keeps only threads this user created or may edit (TON-161: "My threads",
	// the sidebar). It never widens visibility: the viewer clause above still applies.
	ParticipantUserID string
	// ParticipantIncludeUnowned also counts threads with no creator (local mode: legacy rows
	// that belong to the local owner).
	ParticipantIncludeUnowned bool
	// ParticipantCreatorOnly narrows ParticipantUserID to threads that user created (the
	// sidebar); editors of someone else's thread see it on the Threads page only.
	ParticipantCreatorOnly bool
	// ArchivedOnly returns archived threads only (the Threads page's Archived tab).
	ArchivedOnly bool
	// ParentThreadID lists that thread's side threads (TON-163). Without it, side threads are
	// left out: they live in their parent's side panel, not in thread lists.
	ParentThreadID string
	// Automations filters threads an automation run started (TON-168): "" includes them (every
	// internal caller), "hidden" leaves them out (the sidebar and Threads page default),
	// "shown" includes them, "only" lists only them. AutomationID lists one automation's runs.
	Automations  string
	AutomationID string
	Limit        int
	Offset       int
}

const threadSelectCols = `id, code, workspace_id, project_id, target_id, created_by_user_id, visibility,
	cwd, branch, worktree_path, title, title_source, harness, model_key, route_id,
	effort, fast_mode, plan_mode, permission_mode, status, harness_session_id, resume_session_at, last_turn_id,
	last_seq, last_usage, total_cost_usd, message_count, pinned, archived,
	is_captain, captain_id, captain_description, captain_avatar, bot_home, bot_config,
	last_activity_at, created_at, updated_at,
	COALESCE((SELECT c.is_captain FROM threads c WHERE c.id = threads.captain_id), FALSE) AS crew_of_captain,
	integration_bot_id, origin_thread_id, checkout_status, editor_user_ids, parent_thread_id, automation_id, captain_kind,
	(SELECT json_build_object('id', w.id, 'fireAt', w.fire_at, 'source', w.source, 'metric', w.metric,
		'automationId', COALESCE(w.automation_id, ''), 'automationName', COALESCE(a.name, ''))
		FROM thread_wakeups w LEFT JOIN automations a ON a.id = w.automation_id
		WHERE w.thread_id = threads.id AND w.status = 'pending' ORDER BY w.fire_at LIMIT 1) AS waiting`

func scanThread(row pgx.Row) (protocol.Thread, error) {
	var t protocol.Thread
	var projectID, createdBy, captainID, integrationBotID, originThreadID, parentThreadID, automationID *string
	var harness, effort, status string
	var rawLastUsage, rawAvatar, rawBotConfig, rawCheckout, rawWaiting []byte
	var lastActivityAt, createdAt, updatedAt time.Time

	err := row.Scan(
		&t.ID, &t.Code, &t.WorkspaceID, &projectID, &t.TargetID, &createdBy, &t.Visibility,
		&t.Cwd, &t.Branch, &t.WorktreePath, &t.Title, &t.TitleSource, &harness, &t.ModelKey, &t.RouteID,
		&effort, &t.FastMode, &t.PlanMode, &t.PermissionMode, &status, &t.HarnessSessionID, &t.ResumeSessionAt, &t.LastTurnID,
		&t.LastSeq, &rawLastUsage, &t.TotalCostUSD, &t.MessageCount, &t.Pinned, &t.Archived,
		&t.IsCaptain, &captainID, &t.CaptainDescription, &rawAvatar, &t.BotHome, &rawBotConfig,
		&lastActivityAt, &createdAt, &updatedAt, &t.CrewOfCaptain,
		&integrationBotID, &originThreadID, &rawCheckout, &t.EditorUserIDs, &parentThreadID, &automationID, &t.CaptainKind, &rawWaiting,
	)
	if err != nil {
		return protocol.Thread{}, err
	}
	t.IntegrationBotID = derefString(integrationBotID)
	t.OriginThreadID = derefString(originThreadID)
	t.ParentThreadID = derefString(parentThreadID)
	t.AutomationID = derefString(automationID)
	t.Waiting = decodeThreadWaiting(rawWaiting)
	if len(rawCheckout) > 0 && string(rawCheckout) != "null" {
		var cs protocol.ThreadCheckoutStatus
		if json.Unmarshal(rawCheckout, &cs) == nil && cs.Phase != "" {
			t.CheckoutStatus = &cs
		}
	}
	return hydrateThread(t, projectID, createdBy, captainID, harness, effort, status, rawLastUsage, rawAvatar, rawBotConfig, lastActivityAt, createdAt, updatedAt), nil
}

func (d *DB) CreateThread(ctx context.Context, t protocol.Thread) (protocol.Thread, error) {
	if t.ID == "" {
		t.ID = uuid.NewString()
	}
	if t.WorkspaceID == "" {
		t.WorkspaceID = DefaultWorkspaceID
	}
	if t.TargetID == "" {
		t.TargetID = DefaultLocalTargetID
	}
	if t.Title == "" {
		if t.IsCaptain {
			t.Title = "New Captain"
		} else {
			t.Title = "New Thread"
		}
		if t.TitleSource == "" {
			t.TitleSource = "default"
		}
	} else if t.TitleSource == "" {
		if t.Title == "New Thread" || t.Title == "New Captain" {
			t.TitleSource = "default"
		} else {
			t.TitleSource = "user"
		}
	}
	if t.Harness == "" {
		t.Harness = protocol.HarnessClaudeCode
	}
	if t.Effort == "" {
		t.Effort = protocol.EffortHigh
	}
	if t.PermissionMode == "" {
		t.PermissionMode = "bypassPermissions"
	}
	if t.Status == "" {
		t.Status = protocol.ThreadStatusIdle
	}
	if t.Visibility != "private" {
		t.Visibility = "workspace"
	}

	var avatarJSON []byte
	if t.CaptainAvatar != nil {
		var err error
		avatarJSON, err = json.Marshal(t.CaptainAvatar)
		if err != nil {
			return protocol.Thread{}, fmt.Errorf("marshal captain avatar: %w", err)
		}
	}
	var botConfigJSON []byte
	if t.BotConfig != nil {
		var err error
		botConfigJSON, err = json.Marshal(t.BotConfig)
		if err != nil {
			return protocol.Thread{}, fmt.Errorf("marshal bot config: %w", err)
		}
	}

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.Thread{}, fmt.Errorf("begin create thread tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	t.Code = strings.TrimSpace(t.Code)
	if t.Code == "" {
		var threadNum int
		if err := tx.QueryRow(ctx, `
			UPDATE workspaces
			SET next_thread_number = next_thread_number + 1
			WHERE id = $1
			RETURNING next_thread_number - 1
		`, t.WorkspaceID).Scan(&threadNum); err != nil {
			return protocol.Thread{}, fmt.Errorf("allocate thread code: %w", err)
		}
		t.Code = fmt.Sprintf("TH-%d", threadNum)
	}

	now := time.Now().UTC()
	created, err := scanThread(tx.QueryRow(ctx, `
		INSERT INTO threads (
			id, code, workspace_id, project_id, target_id, created_by_user_id, visibility,
			cwd, branch, worktree_path, title, title_source, harness, model_key, route_id,
			effort, fast_mode, plan_mode, permission_mode, status, harness_session_id, resume_session_at, last_turn_id,
			last_seq, last_usage, total_cost_usd, message_count, pinned, archived,
			is_captain, captain_id, captain_description, captain_avatar, bot_home, bot_config,
			last_activity_at, created_at, updated_at, integration_bot_id, origin_thread_id, editor_user_ids,
			parent_thread_id, automation_id, automation_run, captain_kind
		)
		VALUES (
			$1, $2, $3, $4, $5, $6, $31,
			$7, $8, $9, $10, $11, $12, $13, $14,
			$15, $16, $17, $18, $19, $20, $21, '',
			0, NULL, 0, 0, $22, $23,
			$24, $25, $26, $27, $28, $29,
			$30, $30, $30, $32, $33, $34,
			$35, $36, $37, $38
		)
		RETURNING `+threadSelectCols+`
	`, t.ID, t.Code, t.WorkspaceID, nullableString(t.ProjectID), t.TargetID, nullableString(t.CreatedByUserID),
		t.Cwd, t.Branch, t.WorktreePath, t.Title, t.TitleSource, string(t.Harness), t.ModelKey, t.RouteID,
		string(t.Effort), t.FastMode, t.PlanMode, t.PermissionMode, string(t.Status), t.HarnessSessionID, t.ResumeSessionAt,
		t.Pinned, t.Archived,
		t.IsCaptain, nullableString(t.CaptainID), t.CaptainDescription, avatarJSON, t.BotHome, botConfigJSON,
		now, t.Visibility, nullableString(t.IntegrationBotID), nullableString(t.OriginThreadID),
		NormalizeEditorUserIDs(t.EditorUserIDs, t.CreatedByUserID), nullableString(t.ParentThreadID), nullableString(t.AutomationID), strings.TrimSpace(t.AutomationID) != "",
		normalizeCaptainKind(t.IsCaptain, t.CaptainKind)))
	if err != nil {
		return protocol.Thread{}, fmt.Errorf("create thread: %w", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.Thread{}, fmt.Errorf("commit create thread tx: %w", err)
	}
	return created, nil
}

func (d *DB) GetThread(ctx context.Context, id string) (protocol.Thread, error) {
	t, err := scanThread(d.pool.QueryRow(ctx, `
		SELECT `+threadSelectCols+`
		FROM threads WHERE id = $1
	`, id))
	if err != nil {
		return protocol.Thread{}, mapNotFound(err)
	}
	return t, nil
}

// GetThreadByIDOrCode resolves a thread either by its UUID or by its workspace-scoped short code (e.g. TH-12).
func (d *DB) GetThreadByIDOrCode(ctx context.Context, workspaceID, ref string) (protocol.Thread, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return protocol.Thread{}, ErrNotFound
	}
	t, err := scanThread(d.pool.QueryRow(ctx, `
		SELECT `+threadSelectCols+`
		FROM threads
		WHERE workspace_id = $1 AND (id = $2 OR (code <> '' AND UPPER(code) = UPPER($2)))
		ORDER BY (id = $2) DESC
		LIMIT 1
	`, workspaceID, ref))
	if err != nil {
		return protocol.Thread{}, mapNotFound(err)
	}
	return t, nil
}

func (d *DB) ListThreads(ctx context.Context, f ThreadFilter) ([]protocol.Thread, error) {
	if f.WorkspaceID == "" {
		f.WorkspaceID = DefaultWorkspaceID
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	offset := f.Offset
	if offset < 0 {
		offset = 0
	}

	rows, err := d.pool.Query(ctx, `
		SELECT `+threadSelectCols+`
		FROM threads
		WHERE workspace_id = $1
			AND ($14 OR visibility = 'workspace' OR ($11 <> '' AND (created_by_user_id = $11 OR $11 = ANY(editor_user_ids))))
			AND ($2 = '' OR project_id = $2)
			AND ($3 = '' OR target_id = $3)
			AND ($4 = '' OR status = $4)
			AND ($5 = '' OR title ILIKE '%' || $5 || '%' OR code ILIKE '%' || $5 || '%')
			AND ($6 OR $17 OR archived = FALSE)
			AND (NOT $17 OR archived = TRUE)
			AND ($7::boolean IS NULL OR is_captain = $7)
			AND ($8 = '' OR captain_id = $8)
			AND ($12 = '' OR integration_bot_id = $12)
			AND ($13 = '' OR origin_thread_id = $13)
			AND ($15 = '' OR created_by_user_id = $15 OR (NOT $18 AND $15 = ANY(editor_user_ids)) OR ($16 AND COALESCE(created_by_user_id, '') = ''))
			AND (CASE WHEN $19 = '' THEN parent_thread_id IS NULL ELSE parent_thread_id = $19 END)
			AND (CASE
				WHEN $21 <> '' THEN automation_id = $21
				WHEN $20 = 'only' THEN automation_run
				WHEN $20 = 'hidden' THEN NOT automation_run
				ELSE TRUE END)
		ORDER BY pinned DESC, last_activity_at DESC
		LIMIT $9 OFFSET $10
	`, f.WorkspaceID, f.ProjectID, f.TargetID, string(f.Status), f.Query, f.IncludeArchived, f.IsCaptain, f.CaptainID, limit, offset, f.ViewerUserID,
		f.IntegrationBotID, f.OriginThreadID, f.AllVisibility, strings.TrimSpace(f.ParticipantUserID), f.ParticipantIncludeUnowned, f.ArchivedOnly, f.ParticipantCreatorOnly,
		strings.TrimSpace(f.ParentThreadID), strings.TrimSpace(f.Automations), strings.TrimSpace(f.AutomationID))
	if err != nil {
		return nil, fmt.Errorf("list threads: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.Thread, 0)
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, fmt.Errorf("scan thread: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ListThreadIDsInDir returns ids of non-archived threads on targetID whose effective working
// directory (worktree_path when set, else cwd) is dir or lies inside it. No row cap: callers
// use it for safety checks (worktree in use) where missing a thread would be a bug.
func (d *DB) ListThreadIDsInDir(ctx context.Context, workspaceID, targetID, dir string) ([]string, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	dir = strings.TrimRight(strings.TrimSpace(dir), "/")
	if dir == "" || strings.TrimSpace(targetID) == "" {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id FROM (
			SELECT id, rtrim(CASE WHEN btrim(worktree_path) <> '' THEN btrim(worktree_path) ELSE btrim(cwd) END, '/') AS eff
			FROM threads
			WHERE workspace_id = $1 AND target_id = $2 AND archived = FALSE
		) t
		WHERE eff = $3 OR left(eff, length($3) + 1) = $3 || '/'
		ORDER BY id
	`, workspaceID, targetID, dir)
	if err != nil {
		return nil, fmt.Errorf("list threads in dir: %w", err)
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan thread id: %w", err)
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

func (d *DB) UpdateThread(ctx context.Context, t protocol.Thread) (protocol.Thread, error) {
	if t.PermissionMode == "" {
		t.PermissionMode = "bypassPermissions"
	}
	if t.TitleSource == "" {
		t.TitleSource = "default"
	}
	if t.Visibility != "private" {
		t.Visibility = "workspace"
	}
	var avatarJSON []byte
	if t.CaptainAvatar != nil {
		var err error
		avatarJSON, err = json.Marshal(t.CaptainAvatar)
		if err != nil {
			return protocol.Thread{}, fmt.Errorf("marshal captain avatar: %w", err)
		}
	}
	var botConfigJSON []byte
	if t.BotConfig != nil {
		var err error
		botConfigJSON, err = json.Marshal(t.BotConfig)
		if err != nil {
			return protocol.Thread{}, fmt.Errorf("marshal bot config: %w", err)
		}
	}
	now := time.Now().UTC()
	updated, err := scanThread(d.pool.QueryRow(ctx, `
		UPDATE threads
		SET project_id = $2, target_id = $3, cwd = $4, branch = $5, worktree_path = $6,
			title = $7, title_source = $8, harness = $9, model_key = $10, route_id = $11, effort = $12,
			fast_mode = $13, plan_mode = $14, permission_mode = $15, status = $16, harness_session_id = $17,
			resume_session_at = $18, pinned = $19, archived = $20,
			is_captain = $21, captain_id = $22, captain_description = $23, captain_avatar = $24,
			bot_config = $25,
			code = CASE WHEN $26 <> '' THEN $26 ELSE code END,
			visibility = $28,
			updated_at = $27
		WHERE id = $1
		RETURNING `+threadSelectCols+`
	`, t.ID, nullableString(t.ProjectID), t.TargetID, t.Cwd, t.Branch, t.WorktreePath,
		t.Title, t.TitleSource, string(t.Harness), t.ModelKey, t.RouteID, string(t.Effort),
		t.FastMode, t.PlanMode, t.PermissionMode, string(t.Status), t.HarnessSessionID,
		t.ResumeSessionAt, t.Pinned, t.Archived,
		t.IsCaptain, nullableString(t.CaptainID), t.CaptainDescription, avatarJSON,
		botConfigJSON, strings.TrimSpace(t.Code), now, t.Visibility))
	if err != nil {
		return protocol.Thread{}, mapNotFound(err)
	}
	return updated, nil
}

// SetThreadEditors replaces the users with edit access to thread id (TON-116). It touches only
// editor_user_ids, so a concurrent UpdateThread of other columns cannot undo it.
func (d *DB) SetThreadEditors(ctx context.Context, id string, editorUserIDs []string) (protocol.Thread, error) {
	t, err := scanThread(d.pool.QueryRow(ctx, `
		UPDATE threads SET editor_user_ids = $2, updated_at = $3
		WHERE id = $1
		RETURNING `+threadSelectCols, id, NormalizeEditorUserIDs(editorUserIDs, ""), time.Now().UTC()))
	if err != nil {
		return protocol.Thread{}, mapNotFound(err)
	}
	return t, nil
}

// CountSideThreads counts parentID's side threads (TON-163).
func (d *DB) CountSideThreads(ctx context.Context, parentID string) (int, error) {
	var n int
	if err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM threads WHERE parent_thread_id = $1`, parentID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count side threads: %w", err)
	}
	return n, nil
}

// GetThreadMachineID is the machine a thread was created on (threads.machine_id), "" if none.
func (d *DB) GetThreadMachineID(ctx context.Context, threadID string) (string, error) {
	var mid string
	if err := d.pool.QueryRow(ctx, `SELECT machine_id FROM threads WHERE id = $1`, threadID).Scan(&mid); err != nil {
		return "", mapNotFound(err)
	}
	return mid, nil
}

// SyncSideThreadSharing gives parent's side threads (TON-163) the parent's sharing: its
// visibility, and edit access for the parent's creator and editors. Access checks already follow
// the parent; this keeps the stored columns (realtime audiences, lists) in step after a change.
func (d *DB) SyncSideThreadSharing(ctx context.Context, parent protocol.Thread) error {
	rows, err := d.pool.Query(ctx, `SELECT id, COALESCE(created_by_user_id, '') FROM threads WHERE parent_thread_id = $1`, parent.ID)
	if err != nil {
		return fmt.Errorf("list side threads: %w", err)
	}
	type side struct{ id, creator string }
	var sides []side
	for rows.Next() {
		var sd side
		if err := rows.Scan(&sd.id, &sd.creator); err != nil {
			rows.Close()
			return fmt.Errorf("scan side thread: %w", err)
		}
		sides = append(sides, sd)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	visibility := parent.Visibility
	if visibility != "private" {
		visibility = "workspace"
	}
	for _, sd := range sides {
		editors := NormalizeEditorUserIDs(append([]string{parent.CreatedByUserID}, parent.EditorUserIDs...), sd.creator)
		if _, err := d.pool.Exec(ctx, `UPDATE threads SET visibility = $2, editor_user_ids = $3, updated_at = $4 WHERE id = $1`,
			sd.id, visibility, editors, time.Now().UTC()); err != nil {
			return fmt.Errorf("sync side thread sharing: %w", err)
		}
	}
	return nil
}

// SyncSideThreadRuntime keeps parent's side threads on the parent's runtime after the parent
// moves between Cloud and a device (TON-217): target, machine, cwd, branch, worktree, and clears
// target-local harness sessions that lived on the old runtime.
func (d *DB) SyncSideThreadRuntime(ctx context.Context, parent protocol.Thread, machineID string) ([]protocol.Thread, error) {
	now := time.Now().UTC()
	branch := parent.Branch
	if !IsCloudTargetID(parent.TargetID) && strings.TrimSpace(parent.WorktreePath) == "" {
		branch = ""
	}
	rows, err := d.pool.Query(ctx, `
		UPDATE threads
		SET target_id = $2,
		    machine_id = $3,
		    cwd = $4,
		    branch = $5,
		    worktree_path = $6,
		    harness_session_id = '',
		    resume_session_at = '',
		    updated_at = $7
		WHERE parent_thread_id = $1 AND workspace_id = $8
		RETURNING `+threadSelectCols,
		parent.ID, parent.TargetID, machineID, parent.Cwd, branch, parent.WorktreePath, now, parent.WorkspaceID)
	if err != nil {
		return nil, fmt.Errorf("sync side thread runtime: %w", err)
	}
	defer rows.Close()
	var out []protocol.Thread
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, fmt.Errorf("scan synced side thread: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// NormalizeEditorUserIDs trims, dedupes and sorts editor ids, dropping empties and the creator
// (who always has edit access). Never nil: the column is NOT NULL.
func NormalizeEditorUserIDs(ids []string, creatorUserID string) []string {
	creatorUserID = strings.TrimSpace(creatorUserID)
	out := make([]string, 0, len(ids))
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || id == creatorUserID || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// UpdateThreadSessionID atomically updates only harness_session_id (and optionally clears resume_session_at)
// without touching thread status or other concurrently updated columns.
func (d *DB) UpdateThreadSessionID(ctx context.Context, threadID, sessionID string, clearResumeAt bool) error {
	now := time.Now().UTC()
	var err error
	if clearResumeAt {
		_, err = d.pool.Exec(ctx, `
			UPDATE threads
			SET harness_session_id = $2, resume_session_at = '', updated_at = $3
			WHERE id = $1
		`, threadID, sessionID, now)
	} else {
		_, err = d.pool.Exec(ctx, `
			UPDATE threads
			SET harness_session_id = $2, updated_at = $3
			WHERE id = $1
		`, threadID, sessionID, now)
	}
	if err != nil {
		return fmt.Errorf("update thread session id: %w", err)
	}
	return nil
}

// UpdateThreadTitleAuto atomically sets an auto-generated title ONLY if title_source is still 'default'.
// Returns (thread, true, nil) if updated, or (zero, false, nil) if the user already renamed the thread.
func (d *DB) UpdateThreadTitleAuto(ctx context.Context, threadID, title string) (protocol.Thread, bool, error) {
	now := time.Now().UTC()
	t, err := scanThread(d.pool.QueryRow(ctx, `
		UPDATE threads
		SET title = $2, title_source = 'auto', updated_at = $3
		WHERE id = $1 AND title_source = 'default'
		RETURNING `+threadSelectCols+`
	`, threadID, title, now))
	if err != nil {
		if err == pgx.ErrNoRows {
			return protocol.Thread{}, false, nil
		}
		return protocol.Thread{}, false, fmt.Errorf("update thread auto title: %w", err)
	}
	return t, true, nil
}

// SetThreadCaptain assigns or clears captain_id on a thread and returns the updated thread.
func (d *DB) SetThreadCaptain(ctx context.Context, threadID, captainID string) (protocol.Thread, error) {
	now := time.Now().UTC()
	t, err := scanThread(d.pool.QueryRow(ctx, `
		UPDATE threads
		SET captain_id = $2, updated_at = $3
		WHERE id = $1
		RETURNING `+threadSelectCols+`
	`, threadID, nullableString(captainID), now))
	if err != nil {
		return protocol.Thread{}, mapNotFound(err)
	}
	return t, nil
}

// CountActiveCrew counts a bot's crew threads that are working or waiting on the owner
// (running or awaiting_*); idle, error and archived crew do not count.
func (d *DB) CountActiveCrew(ctx context.Context, workspaceID, botID, excludeThreadID string) (int, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	var n int
	if err := d.pool.QueryRow(ctx, `
		SELECT COUNT(*) FROM threads
		WHERE workspace_id = $1 AND captain_id = $2 AND archived = FALSE AND id <> $3
			AND status IN ('running', 'awaiting_approval', 'awaiting_question', 'awaiting_plan')
	`, workspaceID, botID, excludeThreadID).Scan(&n); err != nil {
		return 0, fmt.Errorf("count active crew: %w", err)
	}
	return n, nil
}

// ArchiveCrew archives every non-archived crew thread of a bot (captain_id is kept, so the
// crew stay the bot's and out of the owner's own thread list) and returns the archived threads.
func (d *DB) ArchiveCrew(ctx context.Context, workspaceID, botID string) ([]protocol.Thread, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		UPDATE threads
		SET archived = TRUE, status = 'archived', updated_at = $3
		WHERE workspace_id = $1 AND captain_id = $2 AND archived = FALSE
		RETURNING `+threadSelectCols, workspaceID, botID, time.Now().UTC())
	if err != nil {
		return nil, fmt.Errorf("archive crew: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.Thread, 0)
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, fmt.Errorf("scan archived crew: %w", err)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// SetThreadBotHome records a bot's home folder (absolute path on its target) without touching
// other columns, so it never races a concurrent UpdateThread.
func (d *DB) SetThreadBotHome(ctx context.Context, threadID, home string) error {
	ct, err := d.pool.Exec(ctx, `UPDATE threads SET bot_home = $2, updated_at = $3 WHERE id = $1`, threadID, home, time.Now().UTC())
	if err != nil {
		return fmt.Errorf("set thread bot home: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ActiveTaskBlockRow pairs a persisted running/waiting task block with its last update timestamp.
type ActiveTaskBlockRow struct {
	Block     protocol.ChatBlock
	UpdatedAt time.Time
}

// ListActiveTaskBlocksForWorkspace returns running/waiting task blocks and their updated_at timestamps.
func (d *DB) ListActiveTaskBlocksForWorkspace(ctx context.Context, workspaceID string) ([]ActiveTaskBlockRow, error) {
	return d.listActiveTaskBlocks(ctx, workspaceID, "", true)
}

// ListActiveTaskBlocksForViewer returns running/waiting task blocks visible to viewerUserID:
// never tasks inside other users' private threads, and with no viewer none in private threads.
func (d *DB) ListActiveTaskBlocksForViewer(ctx context.Context, workspaceID, viewerUserID string) ([]ActiveTaskBlockRow, error) {
	return d.listActiveTaskBlocks(ctx, workspaceID, viewerUserID, false)
}

func (d *DB) listActiveTaskBlocks(ctx context.Context, workspaceID, viewerUserID string, all bool) ([]ActiveTaskBlockRow, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT tb.id, tb.thread_id, tb.turn_id, tb.kind, tb.seq, tb.payload, tb.created_at, tb.updated_at
		FROM thread_blocks tb
		INNER JOIN threads t ON t.id = tb.thread_id
		WHERE t.workspace_id = $1
			AND ($3 OR t.visibility = 'workspace' OR ($2 <> '' AND (t.created_by_user_id = $2 OR $2 = ANY(t.editor_user_ids))))
			AND t.archived = FALSE
			AND tb.kind = 'task'
			AND COALESCE(tb.payload->'task'->>'status', tb.payload->>'status', '') IN ('running', 'waiting')
		ORDER BY tb.updated_at DESC
		LIMIT 200
	`, workspaceID, viewerUserID, all)
	if err != nil {
		return nil, fmt.Errorf("list active task blocks for workspace: %w", err)
	}
	defer rows.Close()

	out := make([]ActiveTaskBlockRow, 0)
	for rows.Next() {
		var id, tid, kind string
		var turnID *string
		var seq int64
		var raw []byte
		var createdAt, updatedAt time.Time
		if err := rows.Scan(&id, &tid, &turnID, &kind, &seq, &raw, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan workspace task block: %w", err)
		}
		blk := decodeChatBlock(id, tid, derefString(turnID), kind, seq, raw, createdAt, updatedAt)
		if blk.Task != nil {
			out = append(out, ActiveTaskBlockRow{Block: blk, UpdatedAt: updatedAt})
		}
	}
	return out, rows.Err()
}

// ListActiveTasksForWorkspace returns all running/waiting background task blocks across non-archived threads.
func (d *DB) ListActiveTasksForWorkspace(ctx context.Context, workspaceID string) ([]protocol.BackgroundTask, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT tb.payload
		FROM thread_blocks tb
		INNER JOIN threads t ON t.id = tb.thread_id
		WHERE t.workspace_id = $1
			AND t.archived = FALSE
			AND tb.kind = 'task'
			AND COALESCE(tb.payload->'task'->>'status', tb.payload->>'status', '') IN ('running', 'waiting')
		ORDER BY tb.updated_at DESC
		LIMIT 200
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list active tasks for workspace: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.BackgroundTask, 0)
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("scan workspace task: %w", err)
		}
		var b protocol.ChatBlock
		if json.Unmarshal(raw, &b) == nil && b.Task != nil {
			out = append(out, *b.Task)
		}
	}
	return out, rows.Err()
}

// ListLatestThreadPreviews returns a map of threadID -> most recent assistant text/plan/error snippet.
func (d *DB) ListLatestThreadPreviews(ctx context.Context, workspaceID string) (map[string]string, error) {
	if workspaceID == "" {
		workspaceID = DefaultWorkspaceID
	}
	rows, err := d.pool.Query(ctx, `
		SELECT DISTINCT ON (tb.thread_id)
			tb.thread_id,
			COALESCE(
				NULLIF(tb.payload->>'content', ''),
				NULLIF(tb.payload->>'overview', ''),
				NULLIF(tb.payload->>'message', ''),
				''
			) AS snippet
		FROM thread_blocks tb
		INNER JOIN threads t ON t.id = tb.thread_id
		WHERE t.workspace_id = $1
			AND t.archived = FALSE
			AND tb.kind IN ('text', 'plan', 'error')
		ORDER BY tb.thread_id, tb.seq DESC, tb.updated_at DESC
	`, workspaceID)
	if err != nil {
		return nil, fmt.Errorf("list latest thread previews: %w", err)
	}
	defer rows.Close()

	out := make(map[string]string)
	for rows.Next() {
		var tid, snippet string
		if err := rows.Scan(&tid, &snippet); err != nil {
			return nil, fmt.Errorf("scan thread preview: %w", err)
		}
		if snippet != "" {
			out[tid] = snippet
		}
	}
	return out, rows.Err()
}

// ReconcileStats reports counts of stale active rows cleaned up on server startup.
type ReconcileStats struct {
	TurnsCancelled   int64
	ThreadsReset     int64
	TasksStopped     int64
	ToolCallsStopped int64
}

type reconcileScope int

const (
	reconcileScopeAll reconcileScope = iota
	reconcileScopeInclude
	reconcileScopeExclude
)

// ReconcileOrphanedActiveState cleans up turns, threads, and blocks left in active states
// after an unclean server shutdown/restart when no live harness processes exist in memory.
func (d *DB) ReconcileOrphanedActiveState(ctx context.Context) (ReconcileStats, error) {
	return d.reconcileOrphanedActiveState(ctx, reconcileScopeAll, nil)
}

// ReconcileOrphanedActiveStateForThreads reconciles orphaned active state for the specified
// thread IDs, or across all threads when threadIDs is empty (used at server boot).
func (d *DB) ReconcileOrphanedActiveStateForThreads(ctx context.Context, threadIDs []string) (ReconcileStats, error) {
	if len(threadIDs) == 0 {
		return d.reconcileOrphanedActiveState(ctx, reconcileScopeAll, nil)
	}
	return d.reconcileOrphanedActiveState(ctx, reconcileScopeInclude, threadIDs)
}

// ReconcileOrphanedActiveStateExcluding reconciles orphaned active state for all threads
// EXCEPT those in excludeThreadIDs (used at boot during hot reload so turns still draining
// in sibling server processes remain active untouched).
func (d *DB) ReconcileOrphanedActiveStateExcluding(ctx context.Context, excludeThreadIDs []string) (ReconcileStats, error) {
	if len(excludeThreadIDs) == 0 {
		return d.reconcileOrphanedActiveState(ctx, reconcileScopeAll, nil)
	}
	return d.reconcileOrphanedActiveState(ctx, reconcileScopeExclude, excludeThreadIDs)
}

func (d *DB) reconcileOrphanedActiveState(ctx context.Context, scope reconcileScope, threadIDs []string) (ReconcileStats, error) {
	var stats ReconcileStats
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)
	scoped := scope != reconcileScopeAll && len(threadIDs) > 0
	filterClause := func(col string, paramIndex int) string {
		if !scoped {
			return ""
		}
		if scope == reconcileScopeExclude {
			return fmt.Sprintf(" AND NOT (%s = ANY($%d))", col, paramIndex)
		}
		return fmt.Sprintf(" AND %s = ANY($%d)", col, paramIndex)
	}

	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return stats, fmt.Errorf("begin reconcile tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Identify threads blocked on pending approvals/questions before resetting them so we can record an error note.
	type awaitingThread struct {
		id         string
		status     string
		lastTurnID string
		lastSeq    int64
	}
	var awaiting []awaitingThread
	var rows pgx.Rows
	var qErr error
	awaitSQL := `
		SELECT id, status, last_turn_id, last_seq
		FROM threads
		WHERE status IN ('awaiting_approval', 'awaiting_question')` + filterClause("id", 1)
	if scoped {
		rows, qErr = tx.Query(ctx, awaitSQL, threadIDs)
	} else {
		rows, qErr = tx.Query(ctx, awaitSQL)
	}
	if qErr == nil {
		for rows.Next() {
			var aw awaitingThread
			if rows.Scan(&aw.id, &aw.status, &aw.lastTurnID, &aw.lastSeq) == nil {
				awaiting = append(awaiting, aw)
			}
		}
		rows.Close()
	}

	var ct pgconn.CommandTag
	turnsSQL := `
		UPDATE turns
		SET status = 'cancelled',
			error_code = COALESCE(NULLIF(error_code, ''), 'server_restarted'),
			error_message = COALESCE(NULLIF(error_message, ''), 'Interrupted by a server update. Send a message or Retry to continue.'),
			completed_at = COALESCE(completed_at, $1)
		WHERE status IN ('running', 'queued')` + filterClause("thread_id", 2)
	if scoped {
		ct, err = tx.Exec(ctx, turnsSQL, now, threadIDs)
	} else {
		ct, err = tx.Exec(ctx, turnsSQL, now)
	}
	if err != nil {
		return stats, fmt.Errorf("reconcile running turns: %w", err)
	}
	stats.TurnsCancelled = ct.RowsAffected()

	threadsSQL := `
		UPDATE threads
		SET status = 'idle',
			updated_at = $1
		WHERE status IN ('running', 'awaiting_approval', 'awaiting_question', 'awaiting_plan')` + filterClause("id", 2)
	if scoped {
		ct, err = tx.Exec(ctx, threadsSQL, now, threadIDs)
	} else {
		ct, err = tx.Exec(ctx, threadsSQL, now)
	}
	if err != nil {
		return stats, fmt.Errorf("reconcile active threads: %w", err)
	}
	stats.ThreadsReset = ct.RowsAffected()

	// Append an error note block for threads whose pending approval/question cannot survive a server restart.
	for _, aw := range awaiting {
		noteMsg := "Pending approval was cancelled because the server restarted."
		if aw.status == string(protocol.ThreadStatusAwaitingQuestion) {
			noteMsg = "Pending question was cancelled because the server restarted."
		}
		nextSeq := aw.lastSeq + 1
		_, _ = tx.Exec(ctx, `UPDATE threads SET last_seq = $2, updated_at = $3 WHERE id = $1`, aw.id, nextSeq, now)
		errBlk := protocol.ChatBlock{
			ID:        "error-restart-" + uuid.NewString(),
			ThreadID:  aw.id,
			TurnID:    aw.lastTurnID,
			Kind:      protocol.BlockKindError,
			Seq:       nextSeq,
			Code:      "server_restarted",
			Message:   noteMsg,
			CreatedAt: nowStr,
			UpdatedAt: nowStr,
		}
		if payload, mErr := json.Marshal(errBlk); mErr == nil {
			_, _ = tx.Exec(ctx, `
				INSERT INTO thread_blocks (id, thread_id, turn_id, kind, seq, payload, created_at, updated_at)
				VALUES ($1, $2, $3, 'error', $4, $5, $6, $6)
			`, errBlk.ID, aw.id, nullableString(aw.lastTurnID), nextSeq, payload, now)
		}
	}

	taskSQL := `
		UPDATE thread_blocks
		SET payload = jsonb_set(
				jsonb_set(
					jsonb_set(
						jsonb_set(
							CASE
								WHEN payload ? 'task' THEN
									jsonb_set(
										jsonb_set(
											jsonb_set(payload, '{task,status}', '"stopped"'::jsonb, true),
											'{task,completedAt}', to_jsonb($2::text), true
										),
										'{task,liveActivity}', '""'::jsonb, true
									)
								ELSE payload
							END,
							'{status}', '"stopped"'::jsonb, true
						),
						'{completedAt}', to_jsonb($2::text), true
					),
					'{updatedAt}', to_jsonb($2::text), true
				),
				'{liveActivity}', '""'::jsonb, true
			),
			updated_at = $1
		WHERE kind = 'task'
			AND COALESCE(payload->'task'->>'status', payload->>'status', '') IN ('running', 'waiting')` + filterClause("thread_id", 3)
	if scoped {
		ct, err = tx.Exec(ctx, taskSQL, now, nowStr, threadIDs)
	} else {
		ct, err = tx.Exec(ctx, taskSQL, now, nowStr)
	}
	if err != nil {
		return stats, fmt.Errorf("reconcile running tasks: %w", err)
	}
	stats.TasksStopped = ct.RowsAffected()

	toolSQL := `
		UPDATE thread_blocks
		SET payload = jsonb_set(
				jsonb_set(
					jsonb_set(payload, '{status}', '"cancelled"'::jsonb, true),
					'{completedAt}', to_jsonb($2::text), true
				),
				'{updatedAt}', to_jsonb($2::text), true
			),
			updated_at = $1
		WHERE kind = 'tool_call'
			AND payload->>'status' = 'running'` + filterClause("thread_id", 3)
	if scoped {
		ct, err = tx.Exec(ctx, toolSQL, now, nowStr, threadIDs)
	} else {
		ct, err = tx.Exec(ctx, toolSQL, now, nowStr)
	}
	if err != nil {
		return stats, fmt.Errorf("reconcile running tool calls: %w", err)
	}
	stats.ToolCallsStopped = ct.RowsAffected()

	approvalSQL := `
		UPDATE thread_blocks
		SET payload = jsonb_set(jsonb_set(payload, '{status}', '"expired"'::jsonb, true), '{updatedAt}', to_jsonb($2::text), true),
			updated_at = $1
		WHERE kind = 'approval' AND payload->>'status' = 'pending'` + filterClause("thread_id", 3)
	if scoped {
		_, err = tx.Exec(ctx, approvalSQL, now, nowStr, threadIDs)
	} else {
		_, err = tx.Exec(ctx, approvalSQL, now, nowStr)
	}
	if err != nil {
		return stats, fmt.Errorf("reconcile pending approvals: %w", err)
	}

	questionSQL := `
		UPDATE thread_blocks
		SET payload = jsonb_set(jsonb_set(payload, '{status}', '"skipped"'::jsonb, true), '{updatedAt}', to_jsonb($2::text), true),
			updated_at = $1
		WHERE kind = 'question' AND payload->>'status' = 'pending'` + filterClause("thread_id", 3)
	if scoped {
		_, err = tx.Exec(ctx, questionSQL, now, nowStr, threadIDs)
	} else {
		_, err = tx.Exec(ctx, questionSQL, now, nowStr)
	}
	if err != nil {
		return stats, fmt.Errorf("reconcile pending questions: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return stats, fmt.Errorf("commit reconcile tx: %w", err)
	}
	return stats, nil
}

func (d *DB) UpdateThreadStatus(ctx context.Context, threadID string, status protocol.ThreadStatus) error {
	now := time.Now().UTC()
	ct, err := d.pool.Exec(ctx, `
		UPDATE threads SET status = $2, last_activity_at = $3, updated_at = $3 WHERE id = $1
	`, threadID, string(status), now)
	if err != nil {
		return fmt.Errorf("update thread status: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) DeleteThread(ctx context.Context, id string) error {
	_, err := d.DeleteThreadReturningDriveBlobs(ctx, id)
	return err
}

// DeleteThreadReturningDriveBlobs deletes thread id in a transaction and returns the distinct
// Drive blob keys that belonged to it before ON DELETE CASCADE removes its drive_entries and
// drive_entry_versions rows, so callers can GC unreferenced blobs after commit.
func (d *DB) DeleteThreadReturningDriveBlobs(ctx context.Context, id string) ([]string, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin delete thread tx: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	rows, err := tx.Query(ctx, `
		SELECT DISTINCT blob_key FROM (
			SELECT blob_key FROM drive_entry_versions WHERE captain_id = $1 AND blob_key <> ''
			UNION
			SELECT blob_key FROM drive_entries WHERE captain_id = $1 AND blob_key <> ''
		) keys
	`, id)
	if err != nil {
		return nil, fmt.Errorf("list captain drive blobs before delete: %w", err)
	}
	var blobKeys []string
	for rows.Next() {
		var k string
		if scanErr := rows.Scan(&k); scanErr != nil {
			rows.Close()
			return nil, fmt.Errorf("scan captain drive blob key: %w", scanErr)
		}
		blobKeys = append(blobKeys, k)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate captain drive blob keys: %w", err)
	}

	ct, err := tx.Exec(ctx, `DELETE FROM threads WHERE id = $1`, id)
	if err != nil {
		return nil, fmt.Errorf("delete thread: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return nil, ErrNotFound
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit delete thread tx: %w", err)
	}
	return blobKeys, nil
}

func hydrateThread(
	t protocol.Thread,
	projectID, createdBy, captainID *string,
	harness, effort, status string,
	rawLastUsage, rawAvatar, rawBotConfig []byte,
	lastActivityAt, createdAt, updatedAt time.Time,
) protocol.Thread {
	t.ProjectID = derefString(projectID)
	t.CreatedByUserID = derefString(createdBy)
	t.CaptainID = derefString(captainID)
	t.Harness = protocol.HarnessID(harness)
	t.Effort = protocol.EffortLevel(effort)
	t.Status = protocol.ThreadStatus(status)
	if IsCloudTargetID(t.TargetID) {
		t.RunOn = "cloud" // TON-203: the thread runs in a cloud sandbox
	}
	if t.PermissionMode == "" {
		t.PermissionMode = "bypassPermissions"
	}
	if t.TitleSource == "" {
		t.TitleSource = "default"
	}
	if t.Visibility == "" {
		t.Visibility = "workspace"
	}
	if len(rawLastUsage) > 0 && string(rawLastUsage) != "null" {
		var u protocol.TurnUsage
		if json.Unmarshal(rawLastUsage, &u) == nil {
			t.LastUsage = &u
		}
	}
	if len(rawAvatar) > 0 && string(rawAvatar) != "null" {
		var av protocol.CaptainAvatar
		if json.Unmarshal(rawAvatar, &av) == nil {
			t.CaptainAvatar = &av
		}
	}
	if len(rawBotConfig) > 0 && string(rawBotConfig) != "null" {
		var bc protocol.BotConfig
		if json.Unmarshal(rawBotConfig, &bc) == nil {
			t.BotConfig = &bc
		}
	}
	t.LastActivityAt = formatTS(lastActivityAt)
	t.CreatedAt = formatTS(createdAt)
	t.UpdatedAt = formatTS(updatedAt)
	return t
}

// --- Turns ---

func (d *DB) CreateTurn(ctx context.Context, turn protocol.TurnRecord) (protocol.TurnRecord, error) {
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

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("begin create turn tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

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
	var harness, effort, status string
	var startedAt time.Time
	var completedAt *time.Time

	err = tx.QueryRow(ctx, `
		INSERT INTO turns (
			id, thread_id, user_id, turn_index, user_message, attachments,
			harness, model_key, route_id, effort, fast_mode, plan_mode,
			status, error_code, error_message, started_at, completed_at, duration_ms,
			harness_user_message_id, harness_assistant_message_id, source, intent,
			created_at, updated_at
		)
		VALUES (
			$1, $2, $3, $4, $5, $6,
			$7, $8, $9, $10, $11, $12,
			$13, $14, $15, $16, NULL, NULL,
			$17, $18, $19, $20,
			$16, $16
		)
		RETURNING id, thread_id, user_id, turn_index, user_message, attachments,
			harness, model_key, route_id, effort, fast_mode, plan_mode,
			status, error_code, error_message, started_at, completed_at, duration_ms,
			harness_user_message_id, harness_assistant_message_id, source, intent, sandbox_request_id, setup_status
	`, turn.ID, turn.ThreadID, nullableString(turn.UserID), turnIdx, turn.UserMessage, attJSON,
		string(turn.Harness), turn.ModelKey, turn.RouteID, string(turn.Effort), turn.FastMode, turn.PlanMode,
		string(turn.Status), turn.ErrorCode, turn.ErrorMessage, now,
		turn.HarnessUserMessageID, turn.HarnessAssistantMessageID, sourceJSON, string(turn.Intent)).Scan(
		&turn.ID, &turn.ThreadID, &userID, &turn.TurnIndex, &turn.UserMessage, &rawAtt,
		&harness, &turn.ModelKey, &turn.RouteID, &effort, &turn.FastMode, &turn.PlanMode,
		&status, &turn.ErrorCode, &turn.ErrorMessage, &startedAt, &completedAt, &turn.DurationMS,
		&turn.HarnessUserMessageID, &turn.HarnessAssistantMessageID, &rawSource, &turn.Intent, &turn.SandboxRequestID, &rawSetup,
	)
	if err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("create turn: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		UPDATE threads
		SET last_turn_id = $2, message_count = message_count + 1, last_activity_at = $3, updated_at = $3
		WHERE id = $1
	`, turn.ThreadID, turn.ID, now); err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("update thread for new turn: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("commit create turn tx: %w", err)
	}

	return hydrateTurnSetup(rawSetup, hydrateTurn(turn, userID, rawAtt, rawSource, harness, effort, status, startedAt, completedAt)), nil
}

func (d *DB) GetTurn(ctx context.Context, id string) (protocol.TurnRecord, error) {
	var turn protocol.TurnRecord
	var userID *string
	var rawAtt []byte
	var rawSource []byte
	var rawSetup []byte
	var harness, effort, status string
	var startedAt time.Time
	var completedAt *time.Time

	err := d.pool.QueryRow(ctx, `
		SELECT id, thread_id, user_id, turn_index, user_message, attachments,
			harness, model_key, route_id, effort, fast_mode, plan_mode,
			status, error_code, error_message, started_at, completed_at, duration_ms,
			harness_user_message_id, harness_assistant_message_id, source, intent, sandbox_request_id, setup_status
		FROM turns WHERE id = $1
	`, id).Scan(
		&turn.ID, &turn.ThreadID, &userID, &turn.TurnIndex, &turn.UserMessage, &rawAtt,
		&harness, &turn.ModelKey, &turn.RouteID, &effort, &turn.FastMode, &turn.PlanMode,
		&status, &turn.ErrorCode, &turn.ErrorMessage, &startedAt, &completedAt, &turn.DurationMS,
		&turn.HarnessUserMessageID, &turn.HarnessAssistantMessageID, &rawSource, &turn.Intent, &turn.SandboxRequestID, &rawSetup,
	)
	if err != nil {
		return protocol.TurnRecord{}, mapNotFound(err)
	}
	return hydrateTurnSetup(rawSetup, hydrateTurn(turn, userID, rawAtt, rawSource, harness, effort, status, startedAt, completedAt)), nil
}

func (d *DB) ListTurns(ctx context.Context, threadID string) ([]protocol.TurnRecord, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, thread_id, user_id, turn_index, user_message, attachments,
			harness, model_key, route_id, effort, fast_mode, plan_mode,
			status, error_code, error_message, started_at, completed_at, duration_ms,
			harness_user_message_id, harness_assistant_message_id, source, intent, sandbox_request_id, setup_status
		FROM turns WHERE thread_id = $1 ORDER BY turn_index ASC, created_at ASC
	`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list turns: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.TurnRecord, 0)
	for rows.Next() {
		var turn protocol.TurnRecord
		var userID *string
		var rawAtt []byte
		var rawSource []byte
		var rawSetup []byte
		var harness, effort, status string
		var startedAt time.Time
		var completedAt *time.Time
		if err := rows.Scan(
			&turn.ID, &turn.ThreadID, &userID, &turn.TurnIndex, &turn.UserMessage, &rawAtt,
			&harness, &turn.ModelKey, &turn.RouteID, &effort, &turn.FastMode, &turn.PlanMode,
			&status, &turn.ErrorCode, &turn.ErrorMessage, &startedAt, &completedAt, &turn.DurationMS,
			&turn.HarnessUserMessageID, &turn.HarnessAssistantMessageID, &rawSource, &turn.Intent, &turn.SandboxRequestID, &rawSetup,
		); err != nil {
			return nil, fmt.Errorf("scan turn: %w", err)
		}
		out = append(out, hydrateTurnSetup(rawSetup, hydrateTurn(turn, userID, rawAtt, rawSource, harness, effort, status, startedAt, completedAt)))
	}
	return out, rows.Err()
}

func (d *DB) UpdateTurnStatus(ctx context.Context, turnID string, status protocol.TurnStatus, errCode, errMsg string, durationMS *int64) (protocol.TurnRecord, error) {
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
	var harness, effort, st string
	var startedAt time.Time
	var dbCompletedAt *time.Time

	err := d.pool.QueryRow(ctx, `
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
			harness_user_message_id, harness_assistant_message_id, source, intent, sandbox_request_id, setup_status
	`, turnID, string(status), errCode, errMsg, completedAt, durationMS, now).Scan(
		&turn.ID, &turn.ThreadID, &userID, &turn.TurnIndex, &turn.UserMessage, &rawAtt,
		&harness, &turn.ModelKey, &turn.RouteID, &effort, &turn.FastMode, &turn.PlanMode,
		&st, &turn.ErrorCode, &turn.ErrorMessage, &startedAt, &dbCompletedAt, &turn.DurationMS,
		&turn.HarnessUserMessageID, &turn.HarnessAssistantMessageID, &rawSource, &turn.Intent, &turn.SandboxRequestID, &rawSetup,
	)
	if err != nil {
		return protocol.TurnRecord{}, mapNotFound(err)
	}
	return hydrateTurnSetup(rawSetup, hydrateTurn(turn, userID, rawAtt, rawSource, harness, effort, st, startedAt, dbCompletedAt)), nil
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

// --- Atomic Thread Events ---

// AppendEvent atomically increments threads.last_seq inside a PostgreSQL transaction
// and inserts the event into thread_events with UNIQUE (thread_id, seq).
func (d *DB) AppendEvent(ctx context.Context, threadID, turnID, eventType string, payload any) (protocol.ThreadEventRecord, error) {
	var rawPayload []byte
	switch v := payload.(type) {
	case nil:
		rawPayload = []byte(`{}`)
	case json.RawMessage:
		if len(v) == 0 {
			rawPayload = []byte(`{}`)
		} else {
			rawPayload = v
		}
	case []byte:
		if len(v) == 0 {
			rawPayload = []byte(`{}`)
		} else {
			rawPayload = v
		}
	default:
		var err error
		rawPayload, err = json.Marshal(v)
		if err != nil {
			return protocol.ThreadEventRecord{}, fmt.Errorf("marshal event payload: %w", err)
		}
	}

	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.ThreadEventRecord{}, fmt.Errorf("begin append event tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	now := time.Now().UTC()
	var seq int64
	err = tx.QueryRow(ctx, `
		UPDATE threads
		SET last_seq = last_seq + 1, last_activity_at = $2, updated_at = $2
		WHERE id = $1
		RETURNING last_seq
	`, threadID, now).Scan(&seq)
	if err != nil {
		return protocol.ThreadEventRecord{}, mapNotFound(err)
	}

	var createdAt time.Time
	err = tx.QueryRow(ctx, `
		INSERT INTO thread_events (thread_id, turn_id, seq, event_type, payload, created_at)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING created_at
	`, threadID, nullableString(turnID), seq, eventType, rawPayload, now).Scan(&createdAt)
	if err != nil {
		return protocol.ThreadEventRecord{}, fmt.Errorf("insert thread event: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return protocol.ThreadEventRecord{}, fmt.Errorf("commit append event tx: %w", err)
	}

	return decodeThreadEvent(seq, threadID, turnID, eventType, createdAt, rawPayload), nil
}

// ListEventsAfterSeq returns ordered thread events strictly after afterSeq.
func (d *DB) ListEventsAfterSeq(ctx context.Context, threadID string, afterSeq int64, limit int) ([]protocol.ThreadEventRecord, error) {
	if limit <= 0 || limit > 2000 {
		limit = 500
	}
	rows, err := d.pool.Query(ctx, `
		SELECT seq, thread_id, turn_id, event_type, payload, created_at
		FROM thread_events
		WHERE thread_id = $1 AND seq > $2
		ORDER BY seq ASC
		LIMIT $3
	`, threadID, afterSeq, limit)
	if err != nil {
		return nil, fmt.Errorf("list events after seq: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.ThreadEventRecord, 0)
	for rows.Next() {
		var seq int64
		var tid, eventType string
		var turnID *string
		var rawPayload []byte
		var createdAt time.Time
		if err := rows.Scan(&seq, &tid, &turnID, &eventType, &rawPayload, &createdAt); err != nil {
			return nil, fmt.Errorf("scan thread event: %w", err)
		}
		out = append(out, decodeThreadEvent(seq, tid, derefString(turnID), eventType, createdAt, rawPayload))
	}
	return out, rows.Err()
}

func decodeThreadEvent(seq int64, threadID, turnID, eventType string, createdAt time.Time, rawPayload []byte) protocol.ThreadEventRecord {
	var ev protocol.StreamEvent
	_ = json.Unmarshal(rawPayload, &ev)
	if ev.Type == "" {
		ev.Type = eventType
	}
	if ev.TurnID == "" && turnID != "" {
		ev.TurnID = turnID
	}
	protocol.StampToolEvent(&ev)
	return protocol.ThreadEventRecord{
		ThreadID: threadID,
		TurnID:   turnID,
		Seq:      seq,
		Type:     eventType,
		TS:       formatTS(createdAt),
		Event:    ev,
		Raw:      json.RawMessage(append([]byte(nil), rawPayload...)),
	}
}

// --- Thread Blocks ---

func (d *DB) UpsertBlock(ctx context.Context, b protocol.ChatBlock) (protocol.ChatBlock, error) {
	if b.ID == "" {
		b.ID = uuid.NewString()
	}
	now := time.Now().UTC()
	if b.CreatedAt == "" {
		b.CreatedAt = formatTS(now)
	}
	b.UpdatedAt = formatTS(now)

	payloadJSON, err := json.Marshal(b)
	if err != nil {
		return protocol.ChatBlock{}, fmt.Errorf("marshal chat block: %w", err)
	}

	var threadID string
	var turnID *string
	var kind string
	var seq int64
	var rawPayload []byte
	var createdAt, updatedAt time.Time

	err = d.pool.QueryRow(ctx, `
		INSERT INTO thread_blocks (id, thread_id, turn_id, kind, seq, payload, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $7)
		ON CONFLICT (id) DO UPDATE SET
			turn_id = COALESCE(EXCLUDED.turn_id, thread_blocks.turn_id),
			kind = EXCLUDED.kind,
			seq = CASE WHEN EXCLUDED.seq > 0 THEN EXCLUDED.seq ELSE thread_blocks.seq END,
			payload = EXCLUDED.payload,
			updated_at = EXCLUDED.updated_at
		RETURNING thread_id, turn_id, kind, seq, payload, created_at, updated_at
	`, b.ID, b.ThreadID, nullableString(b.TurnID), string(b.Kind), b.Seq, payloadJSON, now).Scan(
		&threadID, &turnID, &kind, &seq, &rawPayload, &createdAt, &updatedAt,
	)
	if err != nil {
		return protocol.ChatBlock{}, fmt.Errorf("upsert block: %w", err)
	}
	return decodeChatBlock(b.ID, threadID, derefString(turnID), kind, seq, rawPayload, createdAt, updatedAt), nil
}

func (d *DB) ListBlocks(ctx context.Context, threadID string) ([]protocol.ChatBlock, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, thread_id, turn_id, kind, seq, payload, created_at, updated_at
		FROM thread_blocks
		WHERE thread_id = $1
		ORDER BY seq ASC, created_at ASC
	`, threadID)
	if err != nil {
		return nil, fmt.Errorf("list blocks: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.ChatBlock, 0)
	for rows.Next() {
		var id, tid, kind string
		var turnID *string
		var seq int64
		var rawPayload []byte
		var createdAt, updatedAt time.Time
		if err := rows.Scan(&id, &tid, &turnID, &kind, &seq, &rawPayload, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan block: %w", err)
		}
		out = append(out, decodeChatBlock(id, tid, derefString(turnID), kind, seq, rawPayload, createdAt, updatedAt))
	}
	return out, rows.Err()
}

func decodeChatBlock(id, threadID, turnID, kind string, seq int64, rawPayload []byte, createdAt, updatedAt time.Time) protocol.ChatBlock {
	var b protocol.ChatBlock
	_ = json.Unmarshal(rawPayload, &b)
	b.ID = id
	b.ThreadID = threadID
	if turnID != "" {
		b.TurnID = turnID
	}
	b.Kind = protocol.BlockKind(kind)
	b.Seq = seq
	b.CreatedAt = formatTS(createdAt)
	b.UpdatedAt = formatTS(updatedAt)
	protocol.StampToolBlock(&b)
	return b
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

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit rewind turns tx: %w", err)
	}
	return removedIDs, nil
}

// ThreadDetailOptions configures windowed turn loading and inline attachment compaction.
type ThreadDetailOptions struct {
	LimitTurns         int
	CompactAttachments bool
	// IncludeTasks fills the top-level Tasks list. It repeats the task carried by every
	// task block (often the bulk of a large window), so callers that read blocks skip it.
	IncludeTasks bool
}

const (
	inlineAttachmentCompactThreshold = 4096
	defaultHistoryPageLimit          = 12
	maxHistoryPageLimit              = 50
)

// GetThreadDetail hydrates a thread alongside all its turns (with attached usage & steers) and blocks.
func (d *DB) GetThreadDetail(ctx context.Context, threadID string) (protocol.ThreadDetail, error) {
	return d.GetThreadDetailWindow(ctx, threadID, ThreadDetailOptions{IncludeTasks: true})
}

// GetThreadDetailWindow hydrates a thread with optional tail-window turn paging and
// lazy image attachment compaction while keeping full-thread usage totals and latestSeq intact.
func (d *DB) GetThreadDetailWindow(ctx context.Context, threadID string, opts ThreadDetailOptions) (protocol.ThreadDetail, error) {
	thread, err := d.GetThread(ctx, threadID)
	if err != nil {
		return protocol.ThreadDetail{}, err
	}

	var (
		turns       []protocol.TurnRecord
		usages      []protocol.TurnUsage
		steerEvents []turnSteerEvent
		blocks      []protocol.ChatBlock
		totalTurns  int
		hasMore     bool
		usageTotals *protocol.ThreadUsageSummary
		latestSeq   int64
	)

	if opts.LimitTurns > 0 {
		if err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM turns WHERE thread_id = $1`, threadID).Scan(&totalTurns); err != nil {
			return protocol.ThreadDetail{}, fmt.Errorf("count thread turns: %w", err)
		}
		turns, err = d.listTurnsTail(ctx, threadID, opts.LimitTurns)
		if err != nil {
			return protocol.ThreadDetail{}, err
		}
		turnIDs := turnIDsFromRecords(turns)
		usages, err = d.listTurnUsageForTurns(ctx, threadID, turnIDs)
		if err != nil {
			return protocol.ThreadDetail{}, err
		}
		steerEvents, _ = d.listTurnSteerEventsForTurns(ctx, threadID, turnIDs)
		blocks, err = d.listBlocksForTurns(ctx, threadID, turnIDs, true)
		if err != nil {
			return protocol.ThreadDetail{}, err
		}
		hasMore = totalTurns > len(turns)
		summary, sErr := d.getThreadUsageSummary(ctx, threadID, thread, totalTurns)
		if sErr != nil {
			return protocol.ThreadDetail{}, sErr
		}
		usageTotals = summary
		latestSeq, err = d.getThreadLatestSeq(ctx, threadID, thread.LastSeq)
		if err != nil {
			return protocol.ThreadDetail{}, err
		}
	} else {
		turns, err = d.ListTurns(ctx, threadID)
		if err != nil {
			return protocol.ThreadDetail{}, err
		}
		totalTurns = len(turns)
		usages, err = d.ListTurnUsage(ctx, threadID)
		if err != nil {
			return protocol.ThreadDetail{}, err
		}
		steerEvents, _ = d.listTurnSteerEvents(ctx, threadID)
		blocks, err = d.ListBlocks(ctx, threadID)
		if err != nil {
			return protocol.ThreadDetail{}, err
		}
		latestSeq = thread.LastSeq
		for _, b := range blocks {
			if b.Seq > latestSeq {
				latestSeq = b.Seq
			}
		}
	}

	attachTurnUsageAndSteers(turns, usages, steerEvents)
	blocks = synthesizeSteerBlocks(threadID, blocks, steerEvents)
	if opts.CompactAttachments {
		compactInlineAttachments(threadID, turns, blocks)
	}

	var tasks []protocol.BackgroundTask
	if opts.IncludeTasks {
		for _, b := range blocks {
			if b.Kind == protocol.BlockKindTask && b.Task != nil {
				tasks = append(tasks, *b.Task)
			}
		}
	}
	btwEntries, _ := d.ListBtwEntries(ctx, threadID)

	oldestTurnIndex := 0
	if len(turns) > 0 {
		oldestTurnIndex = turns[0].TurnIndex
	}

	return protocol.ThreadDetail{
		Thread:          thread,
		Turns:           turns,
		Blocks:          blocks,
		Tasks:           tasks,
		BtwEntries:      btwEntries,
		LatestSeq:       latestSeq,
		TotalTurns:      totalTurns,
		HasMoreTurns:    hasMore,
		OldestTurnIndex: oldestTurnIndex,
		UsageTotals:     usageTotals,
	}, nil
}

// ListThreadHistoryPage returns an older slice of turns (turn_index < beforeTurnIndex)
// and their blocks in chronological ascending order for top-scroll backfill.
func (d *DB) ListThreadHistoryPage(ctx context.Context, threadID string, beforeTurnIndex, limit int, compactAttachments bool) (protocol.ThreadHistoryPage, error) {
	if limit <= 0 {
		limit = defaultHistoryPageLimit
	} else if limit > maxHistoryPageLimit {
		limit = maxHistoryPageLimit
	}

	var totalTurns int
	if err := d.pool.QueryRow(ctx, `SELECT COUNT(*) FROM turns WHERE thread_id = $1`, threadID).Scan(&totalTurns); err != nil {
		return protocol.ThreadHistoryPage{}, fmt.Errorf("count thread turns: %w", err)
	}

	turns, err := d.listTurnsBefore(ctx, threadID, beforeTurnIndex, limit)
	if err != nil {
		return protocol.ThreadHistoryPage{}, err
	}
	if len(turns) == 0 {
		return protocol.ThreadHistoryPage{
			Turns:           []protocol.TurnRecord{},
			Blocks:          []protocol.ChatBlock{},
			TotalTurns:      totalTurns,
			HasMoreTurns:    false,
			OldestTurnIndex: 0,
		}, nil
	}

	turnIDs := turnIDsFromRecords(turns)
	usages, err := d.listTurnUsageForTurns(ctx, threadID, turnIDs)
	if err != nil {
		return protocol.ThreadHistoryPage{}, err
	}
	steerEvents, _ := d.listTurnSteerEventsForTurns(ctx, threadID, turnIDs)
	blocks, err := d.listBlocksForTurns(ctx, threadID, turnIDs, false)
	if err != nil {
		return protocol.ThreadHistoryPage{}, err
	}

	attachTurnUsageAndSteers(turns, usages, steerEvents)
	blocks = synthesizeSteerBlocks(threadID, blocks, steerEvents)
	if compactAttachments {
		compactInlineAttachments(threadID, turns, blocks)
	}

	oldestTurnIndex := turns[0].TurnIndex
	var hasMore bool
	if err := d.pool.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM turns WHERE thread_id = $1 AND turn_index < $2)
	`, threadID, oldestTurnIndex).Scan(&hasMore); err != nil {
		return protocol.ThreadHistoryPage{}, fmt.Errorf("check more thread turns: %w", err)
	}

	return protocol.ThreadHistoryPage{
		Turns:           turns,
		Blocks:          blocks,
		TotalTurns:      totalTurns,
		HasMoreTurns:    hasMore,
		OldestTurnIndex: oldestTurnIndex,
	}, nil
}

// GetThreadAttachmentDataURL retrieves the original inline data URL and MIME type for a single
// attachment stored on a turn or steer block within threadID.
func (d *DB) GetThreadAttachmentDataURL(ctx context.Context, threadID, attachmentID string) (string, string, error) {
	if strings.TrimSpace(threadID) == "" || strings.TrimSpace(attachmentID) == "" {
		return "", "", ErrNotFound
	}

	var dataURL, mediaType string
	err := d.pool.QueryRow(ctx, `
		SELECT COALESCE(elem->>'dataUrl', ''), COALESCE(elem->>'mimeType', '')
		FROM turns t,
		     jsonb_array_elements(CASE WHEN jsonb_typeof(t.attachments) = 'array' THEN t.attachments ELSE '[]'::jsonb END) AS elem
		WHERE t.thread_id = $1
		  AND elem->>'id' = $2
		  AND COALESCE(elem->>'dataUrl', '') <> ''
		LIMIT 1
	`, threadID, attachmentID).Scan(&dataURL, &mediaType)
	if err == nil {
		return dataURL, mediaType, nil
	}
	if err != pgx.ErrNoRows {
		return "", "", fmt.Errorf("query turn attachment: %w", err)
	}

	err = d.pool.QueryRow(ctx, `
		SELECT COALESCE(elem->>'dataUrl', ''), COALESCE(elem->>'mimeType', '')
		FROM thread_blocks tb,
		     jsonb_array_elements(CASE WHEN jsonb_typeof(tb.payload->'attachments') = 'array' THEN tb.payload->'attachments' ELSE '[]'::jsonb END) AS elem
		WHERE tb.thread_id = $1
		  AND tb.kind = 'steer'
		  AND elem->>'id' = $2
		  AND COALESCE(elem->>'dataUrl', '') <> ''
		LIMIT 1
	`, threadID, attachmentID).Scan(&dataURL, &mediaType)
	if err == nil {
		return dataURL, mediaType, nil
	}
	if err != pgx.ErrNoRows {
		return "", "", fmt.Errorf("query steer block attachment: %w", err)
	}

	err = d.pool.QueryRow(ctx, `
		SELECT COALESCE(elem->>'dataUrl', ''), COALESCE(elem->>'mimeType', '')
		FROM thread_events te,
		     jsonb_array_elements(CASE WHEN jsonb_typeof(te.payload->'attachments') = 'array' THEN te.payload->'attachments' ELSE '[]'::jsonb END) AS elem
		WHERE te.thread_id = $1
		  AND te.event_type = 'turn_steered'
		  AND elem->>'id' = $2
		  AND COALESCE(elem->>'dataUrl', '') <> ''
		LIMIT 1
	`, threadID, attachmentID).Scan(&dataURL, &mediaType)
	if err == nil {
		return dataURL, mediaType, nil
	}
	return "", "", mapNotFound(err)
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
		var harness, effort, status string
		var startedAt time.Time
		var completedAt *time.Time
		if err := rows.Scan(
			&turn.ID, &turn.ThreadID, &userID, &turn.TurnIndex, &turn.UserMessage, &rawAtt,
			&harness, &turn.ModelKey, &turn.RouteID, &effort, &turn.FastMode, &turn.PlanMode,
			&status, &turn.ErrorCode, &turn.ErrorMessage, &startedAt, &completedAt, &turn.DurationMS,
			&turn.HarnessUserMessageID, &turn.HarnessAssistantMessageID, &rawSource, &turn.Intent, &turn.SandboxRequestID, &rawSetup,
		); err != nil {
			return nil, fmt.Errorf("scan turn: %w", err)
		}
		out = append(out, hydrateTurnSetup(rawSetup, hydrateTurn(turn, userID, rawAtt, rawSource, harness, effort, status, startedAt, completedAt)))
	}
	return out, rows.Err()
}

func (d *DB) listTurnsTail(ctx context.Context, threadID string, limit int) ([]protocol.TurnRecord, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, thread_id, user_id, turn_index, user_message, attachments,
			harness, model_key, route_id, effort, fast_mode, plan_mode,
			status, error_code, error_message, started_at, completed_at, duration_ms,
			harness_user_message_id, harness_assistant_message_id, source, intent, sandbox_request_id, setup_status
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

func (d *DB) listTurnsBefore(ctx context.Context, threadID string, beforeTurnIndex, limit int) ([]protocol.TurnRecord, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, thread_id, user_id, turn_index, user_message, attachments,
			harness, model_key, route_id, effort, fast_mode, plan_mode,
			status, error_code, error_message, started_at, completed_at, duration_ms,
			harness_user_message_id, harness_assistant_message_id, source, intent, sandbox_request_id, setup_status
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

func (d *DB) listTurnUsageForTurns(ctx context.Context, threadID string, turnIDs []string) ([]protocol.TurnUsage, error) {
	if len(turnIDs) == 0 {
		return []protocol.TurnUsage{}, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, turn_id, thread_id, provider, model_key,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
			reasoning_tokens, total_tokens, cost_usd, context_used_percent, context_used_tokens, context_window
		FROM turn_usage
		WHERE thread_id = $1 AND turn_id = ANY($2)
		ORDER BY created_at ASC
	`, threadID, turnIDs)
	if err != nil {
		return nil, fmt.Errorf("list turn usage for turns: %w", err)
	}
	defer rows.Close()
	out := make([]protocol.TurnUsage, 0, len(turnIDs))
	for rows.Next() {
		var u protocol.TurnUsage
		if err := rows.Scan(
			&u.ID, &u.TurnID, &u.ThreadID, &u.Provider, &u.ModelKey,
			&u.InputTokens, &u.OutputTokens, &u.CacheReadTokens, &u.CacheWriteTokens,
			&u.ReasoningTokens, &u.TotalTokens, &u.CostUSD, &u.ContextUsedPercent, &u.ContextUsedTokens, &u.ContextWindow,
		); err != nil {
			return nil, fmt.Errorf("scan turn usage: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (d *DB) listBlocksForTurns(ctx context.Context, threadID string, turnIDs []string, includeOrphans bool) ([]protocol.ChatBlock, error) {
	if len(turnIDs) == 0 && !includeOrphans {
		return []protocol.ChatBlock{}, nil
	}
	var (
		rows pgx.Rows
		err  error
	)
	if includeOrphans {
		if len(turnIDs) == 0 {
			rows, err = d.pool.Query(ctx, `
				SELECT id, thread_id, turn_id, kind, seq, payload, created_at, updated_at
				FROM thread_blocks
				WHERE thread_id = $1 AND turn_id IS NULL
				ORDER BY seq ASC, created_at ASC
			`, threadID)
		} else {
			rows, err = d.pool.Query(ctx, `
				SELECT id, thread_id, turn_id, kind, seq, payload, created_at, updated_at
				FROM thread_blocks
				WHERE thread_id = $1 AND (turn_id = ANY($2) OR turn_id IS NULL)
				ORDER BY seq ASC, created_at ASC
			`, threadID, turnIDs)
		}
	} else {
		rows, err = d.pool.Query(ctx, `
			SELECT id, thread_id, turn_id, kind, seq, payload, created_at, updated_at
			FROM thread_blocks
			WHERE thread_id = $1 AND turn_id = ANY($2)
			ORDER BY seq ASC, created_at ASC
		`, threadID, turnIDs)
	}
	if err != nil {
		return nil, fmt.Errorf("list blocks for turns: %w", err)
	}
	defer rows.Close()

	out := make([]protocol.ChatBlock, 0)
	for rows.Next() {
		var id, tid, kind string
		var turnID *string
		var seq int64
		var rawPayload []byte
		var createdAt, updatedAt time.Time
		if err := rows.Scan(&id, &tid, &turnID, &kind, &seq, &rawPayload, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan block: %w", err)
		}
		out = append(out, decodeChatBlock(id, tid, derefString(turnID), kind, seq, rawPayload, createdAt, updatedAt))
	}
	return out, rows.Err()
}

func (d *DB) getThreadLatestSeq(ctx context.Context, threadID string, threadLastSeq int64) (int64, error) {
	var latest int64
	err := d.pool.QueryRow(ctx, `
		SELECT GREATEST(
			$2::bigint,
			COALESCE((SELECT seq FROM thread_blocks WHERE thread_id = $1 ORDER BY seq DESC LIMIT 1), 0),
			COALESCE((SELECT seq FROM thread_events WHERE thread_id = $1 ORDER BY seq DESC LIMIT 1), 0)
		)
	`, threadID, threadLastSeq).Scan(&latest)
	if err != nil {
		return 0, fmt.Errorf("get thread latest seq: %w", err)
	}
	return latest, nil
}

func (d *DB) getThreadUsageSummary(ctx context.Context, threadID string, thread protocol.Thread, totalTurns int) (*protocol.ThreadUsageSummary, error) {
	fallbackModel := strings.TrimSpace(thread.ModelKey)
	rows, err := d.pool.Query(ctx, `
		SELECT
			COALESCE(NULLIF(TRIM(t.model_key), ''), NULLIF(TRIM(u.model_key), ''), $2) AS model_key,
			COALESCE(MAX(NULLIF(TRIM(t.route_id), '')), '') AS route_id,
			COUNT(u.id) AS usage_turns,
			COALESCE(SUM(u.input_tokens), 0) AS input_tokens,
			COALESCE(SUM(u.output_tokens), 0) AS output_tokens,
			COALESCE(SUM(u.cache_read_tokens), 0) AS cache_read_tokens,
			COALESCE(SUM(u.cache_write_tokens), 0) AS cache_write_tokens,
			COALESCE(SUM(u.reasoning_tokens), 0) AS reasoning_tokens,
			COALESCE(SUM(
				CASE
					WHEN u.total_tokens > 0 THEN u.total_tokens
					ELSE u.input_tokens + u.output_tokens + u.cache_read_tokens + u.cache_write_tokens
				END
			), 0) AS total_tokens,
			COALESCE(SUM(u.cost_usd), 0) AS cost_usd
		FROM turns t
		LEFT JOIN turn_usage u ON u.turn_id = t.id
		WHERE t.thread_id = $1 AND u.id IS NOT NULL
		GROUP BY COALESCE(NULLIF(TRIM(t.model_key), ''), NULLIF(TRIM(u.model_key), ''), $2)
		ORDER BY total_tokens DESC, cost_usd DESC, model_key ASC
	`, threadID, fallbackModel)
	if err != nil {
		return nil, fmt.Errorf("summarize thread usage: %w", err)
	}
	defer rows.Close()

	summary := &protocol.ThreadUsageSummary{
		TurnCount: totalTurns,
	}
	turnsWithUsage := 0
	for rows.Next() {
		var (
			modelKey, routeID                                 string
			usageTurns                                        int
			inTok, outTok, cacheRead, cacheWrite, reason, tot int64
			costUSD                                           float64
		)
		if err := rows.Scan(
			&modelKey, &routeID, &usageTurns,
			&inTok, &outTok, &cacheRead, &cacheWrite, &reason, &tot, &costUSD,
		); err != nil {
			return nil, fmt.Errorf("scan thread usage summary: %w", err)
		}
		turnsWithUsage += usageTurns
		summary.InputTokens += int(inTok)
		summary.OutputTokens += int(outTok)
		summary.CacheReadTokens += int(cacheRead)
		summary.CacheWriteTokens += int(cacheWrite)
		summary.ReasoningTokens += int(reason)
		summary.TotalTokens += int(tot)
		summary.TotalCostUSD += costUSD
		if modelKey != "" {
			summary.ByModel = append(summary.ByModel, protocol.ThreadModelUsageSummary{
				ModelKey:    modelKey,
				RouteID:     routeID,
				TotalTokens: int(tot),
				CostUSD:     costUSD,
				TurnCount:   usageTurns,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if turnsWithUsage == 0 && thread.LastUsage != nil {
		lu := thread.LastUsage
		tot := lu.TotalTokens
		if tot <= 0 {
			tot = lu.InputTokens + lu.OutputTokens + lu.CacheReadTokens + lu.CacheWriteTokens
		}
		summary.InputTokens = int(lu.InputTokens)
		summary.OutputTokens = int(lu.OutputTokens)
		summary.CacheReadTokens = int(lu.CacheReadTokens)
		summary.CacheWriteTokens = int(lu.CacheWriteTokens)
		summary.ReasoningTokens = int(lu.ReasoningTokens)
		summary.TotalTokens = int(tot)
		summary.TotalCostUSD = lu.CostUSD
		if fallbackModel != "" && (summary.TotalTokens > 0 || summary.TotalCostUSD > 0 || thread.TotalCostUSD > 0) {
			tc := totalTurns
			if tc <= 0 {
				tc = 1
			}
			cost := summary.TotalCostUSD
			if thread.TotalCostUSD > cost {
				cost = thread.TotalCostUSD
			}
			summary.ByModel = []protocol.ThreadModelUsageSummary{{
				ModelKey:    fallbackModel,
				RouteID:     strings.TrimSpace(thread.RouteID),
				TotalTokens: summary.TotalTokens,
				CostUSD:     cost,
				TurnCount:   tc,
			}}
		}
	}
	if thread.TotalCostUSD > summary.TotalCostUSD {
		summary.TotalCostUSD = thread.TotalCostUSD
	}
	return summary, nil
}

// UsagePriceFunc prices aggregated token counters of modelKey at a list price (USD), ok=false
// when the model is unpriced.
type UsagePriceFunc func(modelKey string, c protocol.UsageCounters) (float64, bool)

// ThreadUsageSummaries aggregates turn_usage across every turn of each thread in ids,
// grouped by model, including turns of archived threads. Rows whose recorded cost is zero
// (harnesses that report tokens but no cost, e.g. Codex) are priced with price when given.
// WorkedMs sums the finished turns' durations and RunningSince is the running turn's start.
// Threads with none of these are absent from the map.
func (d *DB) ThreadUsageSummaries(ctx context.Context, ids []string, price UsagePriceFunc) (map[string]*protocol.ThreadUsageSummary, error) {
	out := make(map[string]*protocol.ThreadUsageSummary, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT
			u.thread_id,
			COALESCE(NULLIF(TRIM(t.model_key), ''), NULLIF(TRIM(u.model_key), ''), NULLIF(TRIM(th.model_key), ''), '') AS model_key,
			COALESCE(MAX(NULLIF(TRIM(t.route_id), '')), '') AS route_id,
			COUNT(u.id) AS usage_turns,
			COALESCE(SUM(u.input_tokens), 0),
			COALESCE(SUM(u.output_tokens), 0),
			COALESCE(SUM(u.cache_read_tokens), 0),
			COALESCE(SUM(u.cache_write_tokens), 0),
			COALESCE(SUM(u.reasoning_tokens), 0),
			COALESCE(SUM(CASE WHEN u.total_tokens > 0 THEN u.total_tokens
				ELSE u.input_tokens + u.output_tokens + u.cache_read_tokens + u.cache_write_tokens END), 0),
			COALESCE(SUM(u.cost_usd), 0)
		FROM turn_usage u
		JOIN turns t ON t.id = u.turn_id
		JOIN threads th ON th.id = u.thread_id
		WHERE u.thread_id = ANY($1)
		GROUP BY 1, 2
		ORDER BY 1, 10 DESC, 11 DESC, 2 ASC
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("summarize crew usage: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var threadID, modelKey, routeID string
		var turns int
		var inTok, outTok, cacheRead, cacheWrite, reasoning, total int64
		var cost float64
		if err := rows.Scan(&threadID, &modelKey, &routeID, &turns,
			&inTok, &outTok, &cacheRead, &cacheWrite, &reasoning, &total, &cost); err != nil {
			return nil, fmt.Errorf("scan crew usage summary: %w", err)
		}
		if cost == 0 && modelKey != "" && price != nil {
			if priced, ok := price(modelKey, protocol.UsageCounters{
				Input: inTok, Output: outTok, CacheRead: cacheRead, CacheWrite: cacheWrite,
			}); ok {
				cost = priced
			}
		}
		sum := out[threadID]
		if sum == nil {
			sum = &protocol.ThreadUsageSummary{}
			out[threadID] = sum
		}
		sum.InputTokens += int(inTok)
		sum.OutputTokens += int(outTok)
		sum.CacheReadTokens += int(cacheRead)
		sum.CacheWriteTokens += int(cacheWrite)
		sum.ReasoningTokens += int(reasoning)
		sum.TotalTokens += int(total)
		sum.TotalCostUSD += cost
		sum.TurnCount += turns
		if modelKey != "" {
			sum.ByModel = append(sum.ByModel, protocol.ThreadModelUsageSummary{
				ModelKey:    modelKey,
				RouteID:     routeID,
				TotalTokens: int(total),
				CostUSD:     cost,
				TurnCount:   turns,
			})
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()

	// Time worked: the finished turns' recorded durations (a cancelled turn without one counts
	// from its start to completion), plus when the running turn started so clients can tick it.
	// Threads that worked but logged no usage still get a summary.
	worked, err := d.pool.Query(ctx, `
		SELECT thread_id,
			COALESCE(SUM(COALESCE(duration_ms,
				CASE WHEN completed_at IS NOT NULL
					THEN (EXTRACT(EPOCH FROM (completed_at - started_at)) * 1000)::BIGINT END))
				FILTER (WHERE status IN ('completed', 'failed', 'cancelled')), 0),
			MAX(started_at) FILTER (WHERE status = 'running')
		FROM turns
		WHERE thread_id = ANY($1)
		GROUP BY thread_id
	`, ids)
	if err != nil {
		return nil, fmt.Errorf("summarize crew time worked: %w", err)
	}
	defer worked.Close()
	for worked.Next() {
		var threadID string
		var ms int64
		var runningSince *time.Time
		if err := worked.Scan(&threadID, &ms, &runningSince); err != nil {
			return nil, fmt.Errorf("scan crew time worked: %w", err)
		}
		if ms <= 0 && runningSince == nil {
			continue
		}
		sum := out[threadID]
		if sum == nil {
			sum = &protocol.ThreadUsageSummary{}
			out[threadID] = sum
		}
		if ms > 0 {
			sum.WorkedMs = ms
		}
		if runningSince != nil {
			sum.RunningSince = runningSince.UTC().Format(time.RFC3339Nano)
		}
	}
	if err := worked.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func attachTurnUsageAndSteers(turns []protocol.TurnRecord, usages []protocol.TurnUsage, steerEvents []turnSteerEvent) {
	usageByTurn := make(map[string]*protocol.TurnUsage, len(usages))
	for i := range usages {
		u := usages[i]
		usageByTurn[u.TurnID] = &u
	}
	steersByTurn := make(map[string][]string)
	for _, se := range steerEvents {
		steersByTurn[se.turnID] = append(steersByTurn[se.turnID], se.text)
	}
	for i := range turns {
		if u, ok := usageByTurn[turns[i].ID]; ok {
			turns[i].Usage = u
		}
		if steers, ok := steersByTurn[turns[i].ID]; ok && len(steers) > 0 {
			turns[i].Steers = steers
		}
	}
}

func synthesizeSteerBlocks(threadID string, blocks []protocol.ChatBlock, steerEvents []turnSteerEvent) []protocol.ChatBlock {
	// Synthesize chronological steer blocks for legacy turns where turn_steered
	// was logged in thread_events before normalizer persisted BlockKindSteer rows.
	if len(steerEvents) == 0 {
		return blocks
	}
	existingSteerSeq := make(map[int64]bool)
	existingSteerID := make(map[string]bool)
	for _, b := range blocks {
		if b.Kind == protocol.BlockKindSteer {
			existingSteerSeq[b.Seq] = true
			if b.SteerID != "" {
				existingSteerID[b.SteerID] = true
			}
		}
	}
	added := false
	for _, se := range steerEvents {
		if existingSteerSeq[se.seq] || (se.steerID != "" && existingSteerID[se.steerID]) {
			continue
		}
		id := fmt.Sprintf("steer-%s-%d", se.turnID, se.seq)
		if se.steerID != "" {
			id = "steer-" + se.steerID
		}
		blocks = append(blocks, protocol.ChatBlock{
			ID:          id,
			ThreadID:    threadID,
			TurnID:      se.turnID,
			Kind:        protocol.BlockKindSteer,
			Seq:         se.seq,
			SteerID:     se.steerID,
			Text:        se.text,
			SteerText:   se.text,
			Attachments: se.attachments,
			Source:      se.source,
			CreatedAt:   se.createdAt,
			UpdatedAt:   se.createdAt,
		})
		added = true
	}
	if added {
		sort.SliceStable(blocks, func(i, j int) bool {
			return blocks[i].Seq < blocks[j].Seq
		})
	}
	return blocks
}

func compactAttachmentList(threadID string, atts []protocol.TurnAttachment) {
	escapedThread := url.PathEscape(threadID)
	for i := range atts {
		if atts[i].ID == "" {
			continue
		}
		if atts[i].BlobID != "" {
			if atts[i].Kind == "image" && (atts[i].DataURL == "" || strings.HasPrefix(atts[i].DataURL, "data:")) {
				atts[i].DataURL = fmt.Sprintf("/api/threads/%s/attachments/%s", escapedThread, url.PathEscape(atts[i].ID))
			} else if atts[i].Kind != "image" && strings.HasPrefix(atts[i].DataURL, "data:") {
				atts[i].DataURL = ""
			}
			continue
		}
		if !strings.HasPrefix(atts[i].DataURL, "data:") ||
			len(atts[i].DataURL) <= inlineAttachmentCompactThreshold {
			continue
		}
		if atts[i].Kind == "image" {
			atts[i].DataURL = fmt.Sprintf("/api/threads/%s/attachments/%s", escapedThread, url.PathEscape(atts[i].ID))
		} else {
			// Non-image binary blobs (e.g. QuickTime videos attached as kind="file") are never
			// rendered as <img> thumbnails in the transcript; strip the multi-MB base64 dataUrl.
			atts[i].DataURL = ""
		}
	}
}

func compactInlineAttachments(threadID string, turns []protocol.TurnRecord, blocks []protocol.ChatBlock) {
	for i := range turns {
		if len(turns[i].Attachments) > 0 {
			compactAttachmentList(threadID, turns[i].Attachments)
		}
	}
	for i := range blocks {
		if blocks[i].Kind == protocol.BlockKindSteer && len(blocks[i].Attachments) > 0 {
			compactAttachmentList(threadID, blocks[i].Attachments)
		}
	}
}

func (d *DB) CreateBtwEntry(ctx context.Context, entry protocol.BtwAnswer) (protocol.BtwAnswer, error) {
	if strings.TrimSpace(entry.ID) == "" {
		entry.ID = uuid.NewString()
	}
	createdAt := time.Now().UTC()
	if entry.CreatedAt != "" {
		if parsed, err := time.Parse(time.RFC3339Nano, entry.CreatedAt); err == nil {
			createdAt = parsed.UTC()
		}
	}
	var durMS *int64
	var outCreated time.Time
	err := d.pool.QueryRow(ctx, `
		INSERT INTO thread_btw (id, thread_id, question, answer, model, duration_ms, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)
		ON CONFLICT (id) DO UPDATE
		SET question = EXCLUDED.question,
		    answer = EXCLUDED.answer,
		    model = EXCLUDED.model,
		    duration_ms = EXCLUDED.duration_ms
		RETURNING id, thread_id, question, answer, model, duration_ms, created_at
	`, entry.ID, entry.ThreadID, entry.Question, entry.Answer, entry.Model, entry.DurationMS, createdAt).Scan(
		&entry.ID, &entry.ThreadID, &entry.Question, &entry.Answer, &entry.Model, &durMS, &outCreated,
	)
	if err != nil {
		return protocol.BtwAnswer{}, fmt.Errorf("create btw entry: %w", err)
	}
	entry.DurationMS = durMS
	entry.CreatedAt = outCreated.UTC().Format(time.RFC3339Nano)
	return entry, nil
}

func (d *DB) ListBtwEntries(ctx context.Context, threadID string) ([]protocol.BtwAnswer, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT id, thread_id, question, answer, model, duration_ms, created_at
		FROM thread_btw
		WHERE thread_id = $1
		ORDER BY created_at ASC
	`, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []protocol.BtwAnswer
	for rows.Next() {
		var item protocol.BtwAnswer
		var durMS *int64
		var createdAt time.Time
		if err := rows.Scan(&item.ID, &item.ThreadID, &item.Question, &item.Answer, &item.Model, &durMS, &createdAt); err != nil {
			return nil, err
		}
		item.DurationMS = durMS
		item.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
		out = append(out, item)
	}
	return out, rows.Err()
}

func (d *DB) DeleteBtwEntry(ctx context.Context, threadID, btwID string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM thread_btw WHERE thread_id = $1 AND id = $2`, threadID, btwID)
	return err
}

func (d *DB) ClearBtwEntries(ctx context.Context, threadID string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM thread_btw WHERE thread_id = $1`, threadID)
	return err
}

type turnSteerEvent struct {
	seq         int64
	turnID      string
	steerID     string
	text        string
	attachments []protocol.TurnAttachment
	source      *protocol.MessageSource
	createdAt   string
}

func (d *DB) listTurnSteerEvents(ctx context.Context, threadID string) ([]turnSteerEvent, error) {
	rows, err := d.pool.Query(ctx, `
		SELECT seq, turn_id, payload, created_at
		FROM thread_events
		WHERE thread_id = $1 AND event_type = 'turn_steered' AND turn_id IS NOT NULL
		ORDER BY seq ASC
	`, threadID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTurnSteerEvents(rows)
}

func (d *DB) listTurnSteerEventsForTurns(ctx context.Context, threadID string, turnIDs []string) ([]turnSteerEvent, error) {
	if len(turnIDs) == 0 {
		return nil, nil
	}
	rows, err := d.pool.Query(ctx, `
		SELECT seq, turn_id, payload, created_at
		FROM thread_events
		WHERE thread_id = $1 AND event_type = 'turn_steered' AND turn_id = ANY($2)
		ORDER BY seq ASC
	`, threadID, turnIDs)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanTurnSteerEvents(rows)
}

func scanTurnSteerEvents(rows pgx.Rows) ([]turnSteerEvent, error) {
	var out []turnSteerEvent
	for rows.Next() {
		var seq int64
		var turnID string
		var rawPayload []byte
		var createdAt time.Time
		if err := rows.Scan(&seq, &turnID, &rawPayload, &createdAt); err != nil {
			return nil, err
		}
		var ev struct {
			SteerID     string                    `json:"steerId"`
			Text        string                    `json:"text"`
			SteerText   string                    `json:"steerText"`
			Attachments []protocol.TurnAttachment `json:"attachments"`
			Source      *protocol.MessageSource   `json:"source"`
		}
		if json.Unmarshal(rawPayload, &ev) == nil {
			txt := strings.TrimSpace(ev.SteerText)
			if txt == "" {
				txt = strings.TrimSpace(ev.Text)
			}
			if txt != "" || len(ev.Attachments) > 0 {
				out = append(out, turnSteerEvent{
					seq:         seq,
					turnID:      turnID,
					steerID:     strings.TrimSpace(ev.SteerID),
					text:        txt,
					attachments: ev.Attachments,
					source:      ev.Source,
					createdAt:   createdAt.UTC().Format(time.RFC3339Nano),
				})
			}
		}
	}
	return out, rows.Err()
}
