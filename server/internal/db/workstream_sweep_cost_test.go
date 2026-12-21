package db_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// TON-342 review v3 M6: a sweep over 4,096 unchanged rooms (plus closed and archived ones)
// costs only the paged reads, no per-room transactions. Reports the measured statement count.
func TestWorkstreamSweepCostForUnchangedRooms(t *testing.T) {
	base := openTestDB(t) // migrated schema + defaults
	ctx := context.Background()
	store, counter, err := db.OpenCounted(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)

	const rooms = 4096
	// An isolated workspace per run (unique ids, so -count=N works) removed with one cascading
	// delete whose error is checked: no fixture rows survive (review v4 L6).
	tag := fmt.Sprintf("ton342sweep%d", time.Now().UnixNano())
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := base.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO workspaces (id, slug, name) VALUES ($1, $1, 'Sweep cost')`, tag)
	exec(`INSERT INTO nodes (id, workspace_id, name) VALUES ($1 || '-node', $1, 'Sweep node')`, tag)
	exec(`INSERT INTO execution_targets (id, workspace_id, node_id, name, kind, status)
        VALUES ($1 || '-tgt', $1, $1 || '-node', 'Sweep target', 'local', 'online')`, tag)
	t.Cleanup(func() {
		if _, err := base.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, tag); err != nil {
			t.Errorf("cleanup sweep fixture: %v", err)
		}
		var left int
		_ = base.Pool().QueryRow(context.Background(), `SELECT
            (SELECT count(*) FROM issues WHERE workspace_id = $1) + (SELECT count(*) FROM threads WHERE workspace_id = $1)
          + (SELECT count(*) FROM issue_events WHERE workspace_id = $1)`, tag).Scan(&left)
		if left != 0 {
			t.Errorf("sweep fixture left %d rows behind", left)
		}
	})
	// Rooms: 3,072 idle todo, 512 done, 512 archived + cancelled by archive. One crew thread,
	// one child issue and one status event per room, plus unrelated issues with PR links.
	exec(`INSERT INTO threads (id, workspace_id, target_id, title, harness, status, is_captain, captain_kind, archived, created_at, updated_at, last_activity_at)
        SELECT $1 || '-' || lpad(g::text, 5, '0'), $1, $1 || '-tgt', 'Room ' || g, 'claude-code',
               CASE WHEN g > 3584 THEN 'archived' ELSE 'idle' END, TRUE, 'workstream', g > 3584, now(), now(), now()
        FROM generate_series(1, $2::int) g`, tag, rooms)
	exec(`INSERT INTO issues (id, workspace_id, code, number, title, status, workstream_id, captain_id, assigned_thread_id, labels)
        SELECT $1 || '-i-' || g, $1, 'SWP-' || g, g, 'Room ' || g,
               CASE WHEN g > 3584 THEN 'cancelled' WHEN g > 3072 THEN 'done' ELSE 'todo' END,
               $1 || '-' || lpad(g::text, 5, '0'), $1 || '-' || lpad(g::text, 5, '0'), $1 || '-' || lpad(g::text, 5, '0'), '["workstream"]'
        FROM generate_series(1, $2::int) g`, tag, rooms)
	exec(`INSERT INTO issue_events (id, issue_id, workspace_id, kind, actor_kind, from_value, to_value, data, created_at)
        SELECT $1 || '-e-' || g, $1 || '-i-' || g, $1, 'status_changed', 'bot',
               CASE WHEN g > 3584 THEN 'todo' ELSE '' END, CASE WHEN g > 3584 THEN 'cancelled' ELSE 'todo' END,
               CASE WHEN g > 3584 THEN '{"auto": true, "reason": "archived"}'::jsonb ELSE NULL END, now()
        FROM generate_series(1, $2::int) g`, tag, rooms)
	exec(`INSERT INTO threads (id, workspace_id, target_id, title, harness, status, captain_id, created_at, updated_at, last_activity_at)
        SELECT $1 || '-c-' || g, $1, $1 || '-tgt', 'crew', 'claude-code', 'idle', $1 || '-' || lpad(g::text, 5, '0'), now(), now(), now()
        FROM generate_series(1, $2::int) g`, tag, rooms)
	exec(`INSERT INTO issues (id, workspace_id, code, number, title, status, captain_id)
        SELECT $1 || '-k-' || g, $1, 'SWK-' || g, 10000 + g, 'child', 'in_progress', $1 || '-' || lpad(g::text, 5, '0')
        FROM generate_series(1, $2::int) g`, tag, rooms)
	exec(`INSERT INTO issues (id, workspace_id, code, number, title, status)
        SELECT $1 || '-u-' || g, $1, 'SWU-' || g, 20000 + g, 'unrelated', 'in_progress' FROM generate_series(1, 2000) g`, tag)
	exec(`INSERT INTO issue_links (id, issue_id, kind, pr_url, created_at)
        SELECT $1 || '-l-' || g || '-' || k, $1 || '-u-' || g, 'pr', 'https://github.com/acme/x/pull/' || g || '-' || k, now()
        FROM generate_series(1, 2000) g, generate_series(1, 3) k`, tag)
	exec(`ANALYZE threads`)
	exec(`ANALYZE issues`)
	exec(`ANALYZE issue_links`)
	exec(`ANALYZE issue_events`)

	sweep := func() (changed int, pages int, statements int64, took time.Duration) {
		before := counter.Count()
		start := time.Now()
		cursor := ""
		for {
			_, ids, next, err := store.WorkstreamSweepPage(ctx, cursor, 256)
			if err != nil {
				t.Fatal(err)
			}
			pages++
			changed += len(ids)
			if next == "" {
				break
			}
			cursor = next
		}
		return changed, pages, counter.Count() - before, time.Since(start)
	}
	for pass := 1; pass <= 2; pass++ {
		changed, pages, statements, took := sweep()
		t.Logf("sweep pass %d over %d unchanged rooms: %d statements (%d pages), %d changed, %s", pass, rooms, statements, pages, changed, took)
		if changed != 0 {
			t.Fatalf("unchanged rooms reported as changed: %d", changed)
		}
		if statements > int64(pages) {
			t.Fatalf("sweep sent %d statements for %d pages (per-room work)", statements, pages)
		}
	}
}
