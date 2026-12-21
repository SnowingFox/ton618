package db_test

import (
	"context"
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
	tag := "ton342sweep"
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := base.Pool().Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	// Rooms: 3,072 idle todo, 512 done, 512 archived + cancelled by archive. One crew thread,
	// one child issue and one status event per room, plus unrelated issues with PR links.
	exec(`INSERT INTO threads (id, workspace_id, target_id, title, harness, status, is_captain, captain_kind, archived, created_at, updated_at, last_activity_at)
        SELECT $1 || '-' || lpad(g::text, 5, '0'), 'default', 'local-target', 'Room ' || g, 'claude-code',
               CASE WHEN g > 3584 THEN 'archived' ELSE 'idle' END, TRUE, 'workstream', g > 3584, now(), now(), now()
        FROM generate_series(1, $2::int) g`, tag, rooms)
	exec(`INSERT INTO issues (id, workspace_id, code, number, title, status, workstream_id, captain_id, assigned_thread_id, labels)
        SELECT $1 || '-i-' || g, 'default', 'SWP-' || g, 300000 + g, 'Room ' || g,
               CASE WHEN g > 3584 THEN 'cancelled' WHEN g > 3072 THEN 'done' ELSE 'todo' END,
               $1 || '-' || lpad(g::text, 5, '0'), $1 || '-' || lpad(g::text, 5, '0'), $1 || '-' || lpad(g::text, 5, '0'), '["workstream"]'
        FROM generate_series(1, $2::int) g`, tag, rooms)
	exec(`INSERT INTO issue_events (id, issue_id, workspace_id, kind, actor_kind, from_value, to_value, data, created_at)
        SELECT $1 || '-e-' || g, $1 || '-i-' || g, 'default', 'status_changed', 'bot',
               CASE WHEN g > 3584 THEN 'todo' ELSE '' END, CASE WHEN g > 3584 THEN 'cancelled' ELSE 'todo' END,
               CASE WHEN g > 3584 THEN '{"auto": true, "reason": "archived"}'::jsonb ELSE NULL END, now()
        FROM generate_series(1, $2::int) g`, tag, rooms)
	exec(`INSERT INTO threads (id, workspace_id, target_id, title, harness, status, captain_id, created_at, updated_at, last_activity_at)
        SELECT $1 || '-c-' || g, 'default', 'local-target', 'crew', 'claude-code', 'idle', $1 || '-' || lpad(g::text, 5, '0'), now(), now(), now()
        FROM generate_series(1, $2::int) g`, tag, rooms)
	exec(`INSERT INTO issues (id, workspace_id, code, number, title, status, captain_id)
        SELECT $1 || '-k-' || g, 'default', 'SWK-' || g, 400000 + g, 'child', 'in_progress', $1 || '-' || lpad(g::text, 5, '0')
        FROM generate_series(1, $2::int) g`, tag, rooms)
	exec(`INSERT INTO issues (id, workspace_id, code, number, title, status)
        SELECT $1 || '-u-' || g, 'default', 'SWU-' || g, 500000 + g, 'unrelated', 'in_progress' FROM generate_series(1, 2000) g`, tag)
	exec(`INSERT INTO issue_links (id, issue_id, kind, pr_url, created_at)
        SELECT $1 || '-l-' || g || '-' || k, $1 || '-u-' || g, 'pr', 'https://github.com/acme/x/pull/' || g || '-' || k, now()
        FROM generate_series(1, 2000) g, generate_series(1, 3) k`, tag)
	t.Cleanup(func() {
		bg := context.Background()
		_, _ = base.Pool().Exec(bg, `DELETE FROM issues WHERE id LIKE $1`, tag+"-%")
		_, _ = base.Pool().Exec(bg, `DELETE FROM threads WHERE id LIKE $1`, tag+"-c-%")
		_, _ = base.Pool().Exec(bg, `DELETE FROM threads WHERE id LIKE $1`, tag+"-%")
	})
	exec(`ANALYZE threads`)
	exec(`ANALYZE issues`)
	exec(`ANALYZE issue_links`)
	exec(`ANALYZE issue_events`)

	sweep := func() (changed int, pages int, statements int64, took time.Duration) {
		before := counter.Count()
		start := time.Now()
		cursor := ""
		for {
			ids, next, err := store.WorkstreamSweepPage(ctx, cursor, 256)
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
