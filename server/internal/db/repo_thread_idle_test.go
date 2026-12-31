package db_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Only a thread that nobody used, kept or needs goes, and it is asked again right before (TON-610).
func TestIdleThreadsGoAndTheOthersStay(t *testing.T) {
	d := openTestDB(t)
	ctx := context.Background()
	now := time.Now().UTC()
	before := now.AddDate(0, 0, -30)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := d.Pool().Exec(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	add := func(title string, days int) string {
		t.Helper()
		th, err := d.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, Title: title, Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = d.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE thread_id = $1`, th.ID)
			_, _ = d.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1`, th.ID)
		})
		exec(`UPDATE threads SET last_activity_at = $2, updated_at = $2 WHERE id = $1`, th.ID, now.AddDate(0, 0, -days))
		return th.ID
	}
	idle := add("idle", 31)
	goes := map[string]string{"idle": idle}
	for name, set := range map[string]string{"archived": "status = 'archived'", "archived while idle": "status = 'idle'", "archived after an error": "status = 'error'"} {
		goes[name] = add(name, 40)
		exec(`UPDATE threads SET archived = TRUE, `+set+` WHERE id = $1`, goes[name])
	}
	note := func(id, thread string, read *time.Time) {
		t.Helper()
		exec(`INSERT INTO thread_notes (id, thread_id, workspace_id, message, read_at) VALUES ($1, $2, $3, 'm', $4)`, id, thread, db.DefaultWorkspaceID, read)
	}
	goes["read note"] = add("read note", 40)
	note("idle-note-read", goes["read note"], &now)
	changes := func(thread string, applied *time.Time) {
		t.Helper()
		exec(`INSERT INTO cloud_thread_sync (thread_id, workspace_id, mode, changeset_blob_key, changeset_applied_at) VALUES ($1, $2, 'folder', 'k', $3)`, thread, db.DefaultWorkspaceID, applied)
	}
	goes["changes taken over"] = add("changes taken over", 40)
	changes(goes["changes taken over"], &now)
	captain := add("captain", 40)
	exec(`UPDATE threads SET is_captain = TRUE WHERE id = $1`, captain)
	parent := add("parent of a side thread in use", 40)
	keep := map[string]string{"captain": captain, "parent": parent, "used lately": add("used lately", 29)}
	for name, set := range map[string]string{
		"pinned": "pinned = TRUE", "pinned and archived": "pinned = TRUE, archived = TRUE, status = 'archived'",
		"changed today": "updated_at = NOW()", "archived today": "archived = TRUE, status = 'archived', updated_at = NOW()",
		"archived captain": "is_captain = TRUE, archived = TRUE, status = 'archived'", "archived crew": "captain_id = '" + captain + "', archived = TRUE, status = 'archived'", "running": "status = 'running'", "question": "status = 'awaiting_question'",
		"crew": "captain_id = '" + captain + "'", "chat": "integration_bot_id = '" + captain + "'",
	} {
		keep[name] = add(name, 40)
		exec(`UPDATE threads SET `+set+` WHERE id = $1`, keep[name])
	}
	side := add("side", 1)
	exec(`UPDATE threads SET parent_thread_id = $2 WHERE id = $1`, side, parent)
	keep["unread note"] = add("unread note", 40)
	note("idle-note", keep["unread note"], nil)
	keep["side thread with an unread note"] = add("side thread with an unread note", 40)
	noted := add("its side thread", 40)
	exec(`UPDATE threads SET parent_thread_id = $2 WHERE id = $1`, noted, keep["side thread with an unread note"])
	note("idle-note-side", noted, nil)
	keep["changes not taken over"] = add("changes not taken over", 40)
	changes(keep["changes not taken over"], nil)
	keep["copy of the files"] = add("copy of the files", 40)
	exec(`INSERT INTO cloud_sandboxes (id, request_id, workspace_id, thread_id, kind, state, service_id) VALUES ('sbx_idle_copy', 'r2', $1, $2, 'thread', 'failed', 'a')`, db.DefaultWorkspaceID, keep["copy of the files"])
	exec(`INSERT INTO cloud_saves (id, workspace_id, sandbox_id, use_count, op_seq, number, state, bytes) VALUES ('sav_idle', $1, 'sbx_idle_copy', 1, 1, 1, 'kept', 1)`, db.DefaultWorkspaceID)
	exec(`INSERT INTO cloud_save_threads (save_id, thread_id) VALUES ('sav_idle', $1)`, keep["copy of the files"])
	keep["wake-up"] = add("wake-up", 40)
	exec(`INSERT INTO thread_wakeups (id, workspace_id, thread_id, fire_at) VALUES ('idle-wake', $1, $2, $3)`, db.DefaultWorkspaceID, keep["wake-up"], now.AddDate(0, 0, 9))
	keep["queued message"] = add("queued message", 40)
	exec(`INSERT INTO thread_queued_messages (id, thread_id, workspace_id, user_id) VALUES ('idle-queued', $2, $1, 'u')`, db.DefaultWorkspaceID, keep["queued message"])
	keep["automation"] = add("automation", 40)
	exec(`INSERT INTO automations (id, workspace_id, name, standing_thread_id) VALUES ('idle-auto', $1, 'a', $2)`, db.DefaultWorkspaceID, keep["automation"])
	t.Cleanup(func() { _, _ = d.Pool().Exec(context.Background(), `DELETE FROM automations WHERE id = 'idle-auto'`) })
	mark := func(thread string, unread bool) {
		t.Helper()
		exec(`INSERT INTO thread_reads (user_id, thread_id, marked_unread) VALUES ('idle-user', $1, $2)`, thread, unread)
	}
	keep["marked unread"] = add("marked unread", 40)
	mark(keep["marked unread"], true)
	goes["read again"] = add("read again", 40)
	mark(goes["read again"], false)
	issue := func(thread, status string) {
		t.Helper()
		exec(`INSERT INTO issues (id, workspace_id, code, number, title, status, assigned_thread_id) VALUES ('idle-' || $1, $2, 'IDLE-' || $1, (SELECT COALESCE(MAX(number), 0) + 1 FROM issues), 'i', $3, $1)`,
			thread, db.DefaultWorkspaceID, status)
		t.Cleanup(func() {
			_, _ = d.Pool().Exec(context.Background(), `DELETE FROM issues WHERE id = 'idle-' || $1`, thread)
		})
	}
	keep["open issue"] = add("open issue", 40)
	issue(keep["open issue"], "in_review")
	goes["closed issue"] = add("closed issue", 40)
	issue(goes["closed issue"], "done")
	keep["private with a closed issue"] = add("private with a closed issue", 40)
	exec(`UPDATE threads SET visibility = 'private' WHERE id = $1`, keep["private with a closed issue"])
	issue(keep["private with a closed issue"], "done")
	keep["step of a flow"] = add("step of a flow", 40)
	exec(`INSERT INTO flows (id, workspace_id, captain_id, code, number, title) VALUES ('idle-flow', $1, $2, 'IDLE-F', 61199, 'f')`, db.DefaultWorkspaceID, captain)
	exec(`INSERT INTO flow_steps (id, flow_id, key, title, position, thread_id) VALUES ('idle-step', 'idle-flow', 'k', 's', 1, $1)`, keep["step of a flow"])
	// It was a captain before. $1 is the thread, $2 the workspace.
	for name, q := range map[string]string{
		"a file":            `INSERT INTO drive_entries (id, workspace_id, captain_id, path, name) VALUES ('idle-' || $1, $2, $1, 'draft.txt', 'draft.txt')`,
		"a memory":          `INSERT INTO captain_memories (id, workspace_id, captain_id, text) VALUES ('idle-' || $1, $2, $1, 'keep it')`,
		"a plan":            `INSERT INTO flows (id, workspace_id, captain_id, code, number, title) VALUES ('idle-' || $1, $2, $1, 'IDLE-P', 61198, 'p')`,
		"a goal":            `INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, metric) VALUES ('idle-' || $1, $2, $1, 'IDLE-O', 61198, 'o', 'ms')`,
		"an automation":     `INSERT INTO automations (id, workspace_id, captain_id, name, enabled) VALUES ('idle-' || $1, $2, $1, 'a', FALSE)`,
		"a closed issue":    `INSERT INTO issues (id, workspace_id, captain_id, code, number, title, status) VALUES ('idle-' || $1, $2, $1, 'IDLE-C', 61198, 'i', 'done')`,
		"a bot":             `INSERT INTO connectors (id, workspace_id, kind, name, bot_id) VALUES ('idle-' || $1, $2, 'lark', 'b', $1)`,
		"an old chat":       `INSERT INTO external_conversations (id, external_key, archived_bot_id) SELECT 'idle-' || $1, $1 || $2, $1`,
		"a chat's thread":   `UPDATE threads SET integration_bot_id = $1 WHERE workspace_id = $2 AND title = 'thread of a chat'`,
		"a home":            `UPDATE threads SET bot_home = '/home/x' WHERE id = $1 AND workspace_id = $2`,
		"a home from Cloud": `UPDATE threads SET bot_home_snapshot = '{"soul":"s"}' WHERE id = $1 AND workspace_id = $2`,
	} {
		name = "former captain with " + name
		if name == "former captain with a chat's thread" {
			add("thread of a chat", 40)
		}
		keep[name] = add(name, 40)
		exec(q, keep[name], db.DefaultWorkspaceID)
	}
	t.Cleanup(func() { _, _ = d.Pool().Exec(context.Background(), `DELETE FROM issues WHERE code = 'IDLE-C'`) })
	page := func(thread, kind string, revoked *time.Time) {
		t.Helper()
		exec(`INSERT INTO sandbox_previews (id, workspace_id, thread_id, kind, revoked_at) VALUES ('idle-' || $1, $2, $1, $3, $4)`, thread, db.DefaultWorkspaceID, kind, revoked)
	}
	keep["published page"] = add("published page", 40)
	page(keep["published page"], "html", nil)
	goes["page taken back"] = add("page taken back", 40)
	page(goes["page taken back"], "html", &now)
	goes["port of a sandbox that is gone"] = add("port of a sandbox that is gone", 40)
	page(goes["port of a sandbox that is gone"], "port", nil)
	keep["sandbox"] = add("sandbox", 40)
	exec(`INSERT INTO cloud_sandboxes (id, request_id, workspace_id, thread_id, kind, state, service_id, provider_ref) VALUES ('sbx_idle', 'r', $1, $2, 'thread', 'paused', 'a', 'p-idle')`,
		db.DefaultWorkspaceID, keep["sandbox"])

	listed, err := d.ListIdleThreads(ctx, before, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for name, id := range goes {
		if !slices.Contains(listed, id) {
			t.Errorf("%s: not listed as idle", name)
		}
	}
	for name, id := range keep {
		if name != "parent" && name != "side thread with an unread note" && slices.Contains(listed, id) { // these show only under the lock
			t.Errorf("%s: listed as idle", name)
		}
		if _, err := d.DeleteIdleThread(ctx, id, before); !errors.Is(err, db.ErrThreadInUse) {
			t.Errorf("%s: %v, want ErrThreadInUse", name, err)
		}
		if _, err := d.GetThread(ctx, id); err != nil {
			t.Errorf("%s: it is gone: %v", name, err)
		}
	}

	// Somebody writes after the list was read.
	exec(`UPDATE threads SET last_activity_at = $2 WHERE id = $1`, idle, now)
	if _, err := d.DeleteIdleThread(ctx, idle, before); !errors.Is(err, db.ErrThreadInUse) {
		t.Fatalf("used since the list: %v", err)
	}
	exec(`UPDATE threads SET last_activity_at = $2 WHERE id = $1`, idle, now.AddDate(0, 0, -31))
	for name, id := range goes {
		if name == "idle" {
			continue
		}
		if _, err := d.DeleteIdleThread(ctx, id, before); err != nil {
			t.Errorf("%s: %v, want it gone", name, err)
		}
	}
	gone, err := d.DeleteIdleThread(ctx, idle, before)
	if err != nil || !slices.Equal(gone.Threads, []string{idle}) {
		t.Fatalf("delete it: %v, %v", gone.Threads, err)
	}
	if _, err := d.GetThread(ctx, idle); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("it is still there: %v", err)
	}
}

// Every table that points to a thread is in one of these lists. "stays": a thread with such a row is never deleted by itself, or
// not while the row still matters. The rest is what a deletion takes along or unlinks, with the reason why that is no loss. A new
// table fails here until somebody has decided about it: twice, one that held somebody's only copy was forgotten (TON-611).
func TestWhatADeletedThreadTakesAlong(t *testing.T) {
	d := openTestDB(t)
	const stays = ""
	decided := map[string]string{
		"threads.integration_bot_id": stays, "threads.parent_thread_id": "side threads are looked at themselves", "threads.origin_thread_id": "only a link",
		"drive_entries.captain_id": stays, "drive_entry_versions.captain_id": "versions of drive_entries", "captain_memories.captain_id": stays,
		"captain_memory_import_state.captain_id": "only a mark that something was read", "flows.captain_id": stays, "flows.request_thread_id": "only a link",
		"flow_steps.thread_id": stays, "outcomes.captain_id": stays, "outcome_links.thread_id": "only a link, what it cost is kept",
		"outcome_requests.thread_id": "only a link", "automations.captain_id": stays, "automations.standing_thread_id": stays,
		"automations.created_by_thread_id": "only a link", "automation_runs.thread_id": "only a link", "issues.captain_id": stays, "issues.workstream_id": stays,
		"issues.assigned_thread_id": stays, "issue_links.thread_id": "only a link", "connectors.bot_id": stays, "external_conversations.archived_bot_id": stays,
		"external_conversations.thread_id": stays, "external_conversations.legacy_thread_id": "only a link", "chat_bindings.thread_id": stays,
		"thread_queued_messages.thread_id": stays, "cloud_place_queue.thread_id": stays, "thread_notes.thread_id": stays, "thread_wakeups.thread_id": stays,
		"thread_wakeups.created_by_thread_id": "only a link", "thread_reads.thread_id": stays, "turns_to_continue.thread_id": stays,
		"sandbox_previews.thread_id": stays, "cloud_save_threads.thread_id": stays, "cloud_thread_sync.thread_id": stays,
		"cloud_sync_uploads.thread_id": "parts of an upload, cloud_thread_sync names the finished one", "cloud_folder_copies.thread_id": "only a link",
		"pull_requests.thread_id": "only a link", "pull_request_facts.thread_id": "read from the Git host again", "turn_usage.thread_id": "kept_turns has a copy",
		"turns.thread_id": "the conversation", "thread_blocks.thread_id": "the conversation", "thread_events.thread_id": "the conversation",
		"thread_btw.thread_id": "the conversation", "turn_reactions.thread_id": "the conversation", "turn_reactions.bot_id": "the conversation",
		"thread_context_summaries.thread_id": "made from the conversation", "thread_session_origins.thread_id": "of the agent's session", "agent_sessions.thread_id": "of the agent's session",
		"harness_usage_baselines.thread_id": "of the agent's session",
	}
	rows, err := d.Pool().Query(context.Background(), `SELECT c.conrelid::regclass::text || '.' || a.attname FROM pg_constraint c
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = ANY(c.conkey) WHERE c.contype = 'f' AND c.confrelid = 'threads'::regclass`)
	if err != nil {
		t.Fatal(err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil || len(found) == 0 {
		t.Fatalf("%d keys, %v", len(found), err)
	}
	for _, key := range found {
		if _, ok := decided[key]; !ok {
			t.Errorf("%s: may a thread with such a row be deleted after 30 days? Add it to quietThread, or here with the reason why not", key)
		}
		delete(decided, key)
	}
	for key := range decided {
		t.Errorf("%s points to no thread any more", key)
	}
}
