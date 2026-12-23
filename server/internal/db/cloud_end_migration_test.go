package db

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// Sandboxes from before migration 100 (TON-362): all of them count as used, the live ones get a date from what is known for
// sure, and none of them can end without a permit.
func TestOldSandboxesGetADateAndAGuard(t *testing.T) {
	store, _ := openIsolatedMigrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	before := fstest.MapFS{}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") && e.Name() < "100_" {
			data, err := fs.ReadFile(migrationsFS, "migrations/"+e.Name())
			if err != nil {
				t.Fatal(err)
			}
			before["migrations/"+e.Name()] = &fstest.MapFile{Data: data}
		}
	}
	if err := store.migrateFS(ctx, before, "migrations", DefaultMigrateOptions()); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Pool().Exec(ctx, `INSERT INTO workspaces (id, slug, name) VALUES ('w1', 'w1', 'W1')`); err != nil {
		t.Fatal(err)
	}
	const day = "2026-12-20T10:00:00Z"
	for id, set := range map[string]string{
		"active":  `state = 'running', last_active_at = '` + day + `'`,
		"paused":  `state = 'paused', paused_at = '` + day + `'`,
		"refused": `state = 'paused', state_reason = 'not_pushed', last_active_at = '2026-12-19T10:00:00Z', paused_at = '` + day + `'`,
		"new":     `state = 'creating', created_at = '` + day + `'`,
		"ended":   `state = 'killed', last_active_at = '` + day + `'`,
	} {
		if _, err := store.Pool().Exec(ctx, `INSERT INTO cloud_sandboxes (id, workspace_id, thread_id, request_id, provider, provider_ref, state) VALUES ($1, 'w1', $1, $1, 'e2b', $1, 'requested')`, id); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET `+set+` WHERE id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		"active": "2026-12-27T10:00:00Z", "paused": "2026-12-27T10:00:00Z", "refused": "2026-12-26T10:00:00Z", "new": "2026-12-27T10:00:00Z", "ended": "",
	} {
		r, err := store.GetCloudSandbox(ctx, id)
		got := ""
		if r.KeepUntil != nil {
			got = r.KeepUntil.UTC().Format(time.RFC3339)
		}
		if err != nil || r.UseCount != 1 || got != want || (r.SaveFailedAt != nil) != (id == "refused") {
			t.Errorf("%s: used %d, date %q, failed save %v, %v; want one use and %q", id, r.UseCount, got, r.SaveFailedAt, err, want)
		}
		if id == "ended" {
			continue
		}
		if _, err := store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET state = 'killing' WHERE id = $1`, id); cloudGuardError(err) != ErrCloudNoPermit {
			t.Errorf("%s: an older server ended it: %v", id, err)
		}
	}
	var n int
	if err := store.Pool().QueryRow(ctx, `SELECT COUNT(*) FILTER (WHERE indexname = 'idx_cloud_sandboxes_thread_live_not_spare') - COUNT(*) FILTER (WHERE indexname = 'idx_cloud_sandboxes_thread_live')
		FROM pg_indexes WHERE schemaname = current_schema()`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("live index: %d, %v", n, err)
	}
}
