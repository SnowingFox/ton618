package db_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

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
		exec(`UPDATE threads SET last_activity_at = $2 WHERE id = $1`, th.ID, now.AddDate(0, 0, -days))
		return th.ID
	}
	idle := add("idle", 31)
	captain := add("captain", 40)
	exec(`UPDATE threads SET is_captain = TRUE WHERE id = $1`, captain)
	parent := add("parent of a side thread in use", 40)
	keep := map[string]string{"captain": captain, "parent": parent, "used lately": add("used lately", 29)}
	for name, set := range map[string]string{
		"pinned": "pinned = TRUE", "archived": "archived = TRUE", "running": "status = 'running'", "question": "status = 'awaiting_question'",
		"crew": "captain_id = '" + captain + "'", "chat": "integration_bot_id = '" + captain + "'",
	} {
		keep[name] = add(name, 40)
		exec(`UPDATE threads SET `+set+` WHERE id = $1`, keep[name])
	}
	side := add("side", 1)
	exec(`UPDATE threads SET parent_thread_id = $2 WHERE id = $1`, side, parent)
	keep["wake-up"] = add("wake-up", 40)
	exec(`INSERT INTO thread_wakeups (id, workspace_id, thread_id, fire_at) VALUES ('idle-wake', $1, $2, $3)`, db.DefaultWorkspaceID, keep["wake-up"], now.AddDate(0, 0, 9))
	keep["queued message"] = add("queued message", 40)
	exec(`INSERT INTO thread_queued_messages (id, thread_id, workspace_id, user_id) VALUES ('idle-queued', $2, $1, 'u')`, db.DefaultWorkspaceID, keep["queued message"])
	keep["automation"] = add("automation", 40)
	exec(`INSERT INTO automations (id, workspace_id, name, standing_thread_id) VALUES ('idle-auto', $1, 'a', $2)`, db.DefaultWorkspaceID, keep["automation"])
	t.Cleanup(func() { _, _ = d.Pool().Exec(context.Background(), `DELETE FROM automations WHERE id = 'idle-auto'`) })
	keep["sandbox"] = add("sandbox", 40)
	exec(`INSERT INTO cloud_sandboxes (id, request_id, workspace_id, thread_id, kind, state, service_id, provider_ref) VALUES ('sbx_idle', 'r', $1, $2, 'thread', 'paused', 'a', 'p-idle')`,
		db.DefaultWorkspaceID, keep["sandbox"])

	listed, err := d.ListIdleThreads(ctx, before, 1000)
	if err != nil || !slices.Contains(listed, idle) {
		t.Fatalf("the idle thread is not listed: %v, %v", listed, err)
	}
	for name, id := range keep {
		if name != "parent" && slices.Contains(listed, id) {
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
	gone, err := d.DeleteIdleThread(ctx, idle, before)
	if err != nil || !slices.Equal(gone.Threads, []string{idle}) {
		t.Fatalf("delete it: %v, %v", gone.Threads, err)
	}
	if _, err := d.GetThread(ctx, idle); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("it is still there: %v", err)
	}
}
