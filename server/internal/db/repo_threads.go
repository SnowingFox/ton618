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
	tx, err := d.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return protocol.Thread{}, fmt.Errorf("begin create thread tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	created, err := insertThreadTx(ctx, tx, t)
	if err != nil {
		return protocol.Thread{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return protocol.Thread{}, fmt.Errorf("commit create thread tx: %w", err)
	}
	return created, nil
}

func insertThreadTx(ctx context.Context, tx pgx.Tx, t protocol.Thread) (protocol.Thread, error) {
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
			AND ($14 OR visibility = 'workspace' OR (created_by_user_id IS NOT NULL AND $11 <> '' AND (created_by_user_id = $11 OR $11 = ANY(editor_user_ids))))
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if f.CaptainID != "" {
		if err := d.hydrateCrewGateIDs(ctx, out); err != nil {
			return nil, err
		}
	}
	return out, nil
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
// Drive and uploaded-attachment blob keys that belonged to it (and any cascade-deleted side or
// integration child threads) so callers can GC unreferenced blobs after commit (TON-276).
func (d *DB) DeleteThreadReturningDriveBlobs(ctx context.Context, id string) ([]string, error) {
	tx, err := d.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin delete thread tx: %w", err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()

	seen := map[string]struct{}{}
	var blobKeys []string
	addKey := func(k string) {
		k = strings.TrimSpace(k)
		if k == "" {
			return
		}
		if _, exists := seen[k]; exists {
			return
		}
		seen[k] = struct{}{}
		blobKeys = append(blobKeys, k)
	}

	rows, err := tx.Query(ctx, `
		WITH RECURSIVE doomed AS (
			SELECT id FROM threads WHERE id = $1
			UNION
			SELECT t.id
			FROM threads t
			JOIN doomed d ON t.parent_thread_id = d.id OR t.integration_bot_id = d.id
		)
		SELECT DISTINCT blob_key FROM (
			SELECT blob_key FROM drive_entry_versions WHERE captain_id IN (SELECT id FROM doomed) AND blob_key <> ''
			UNION
			SELECT blob_key FROM drive_entries WHERE captain_id IN (SELECT id FROM doomed) AND blob_key <> ''
		) keys
	`, id)
	if err != nil {
		return nil, fmt.Errorf("list captain drive blobs before delete: %w", err)
	}
	for rows.Next() {
		var k string
		if scanErr := rows.Scan(&k); scanErr != nil {
			rows.Close()
			return nil, fmt.Errorf("scan captain drive blob key: %w", scanErr)
		}
		addKey(k)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, fmt.Errorf("iterate captain drive blob keys: %w", err)
	}

	attRows, err := tx.Query(ctx, `
		WITH RECURSIVE doomed AS (
			SELECT id FROM threads WHERE id = $1
			UNION
			SELECT t.id
			FROM threads t
			JOIN doomed d ON t.parent_thread_id = d.id OR t.integration_bot_id = d.id
		)
		DELETE FROM uploaded_attachments
		WHERE thread_id IN (SELECT id FROM doomed)
		RETURNING blob_key
	`, id)
	if err != nil {
		return nil, fmt.Errorf("delete thread uploaded attachments: %w", err)
	}
	for attRows.Next() {
		var k string
		if scanErr := attRows.Scan(&k); scanErr != nil {
			attRows.Close()
			return nil, fmt.Errorf("scan deleted attachment blob key: %w", scanErr)
		}
		addKey(k)
	}
	err = attRows.Err()
	attRows.Close()
	if err != nil {
		return nil, fmt.Errorf("iterate deleted attachment blob keys: %w", err)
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
