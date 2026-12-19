package db_test

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// TON-194 migration 056: every existing project gets exactly one primary folder named after the
// last segment of its path (cloud projects, with no path, after the project), nothing else changes,
// and running it again adds nothing. Runs in a scratch schema with the projects/project_checkouts
// shape prod has (no project_folders yet).
func TestMigration056BackfillsOnePrimaryFolder(t *testing.T) {
	dsn := testdb.DSN(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Skipf("postgres unreachable: %v", err)
	}
	defer store.Close()
	conn, err := store.Pool().Acquire(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Release()
	schema := fmt.Sprintf("t194_%d", time.Now().UnixNano())
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
	}
	exec(`CREATE SCHEMA ` + schema)
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DROP SCHEMA `+schema+` CASCADE`)
	})
	exec(`SET search_path TO ` + schema)
	defer func() { _, _ = conn.Exec(context.Background(), `RESET search_path`) }()
	exec(`CREATE TABLE projects (id TEXT PRIMARY KEY, workspace_id TEXT NOT NULL, target_id TEXT, name TEXT NOT NULL,
		cwd TEXT NOT NULL DEFAULT '', repo_url TEXT NOT NULL DEFAULT '', created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW())`)
	exec(`CREATE TABLE project_checkouts (project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
		target_id TEXT NOT NULL, path TEXT NOT NULL, legacy BOOLEAN NOT NULL DEFAULT FALSE,
		created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(), updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
		PRIMARY KEY (project_id, target_id))`)
	exec(`INSERT INTO projects (id, workspace_id, target_id, name, cwd, repo_url, updated_at) VALUES
		('p1', 'w', 'local-target', 'Galaxia', '/Users/me/dev/galaxia', '', '2026-12-01T00:00:00Z'),
		('p2', 'w', 'dev-x', 'Web app', '~/dev/web/', 'https://github.com/a/web.git', '2026-12-01T00:00:00Z'),
		('p3', 'w', NULL, 'Cloud only', '', 'https://github.com/a/cloud.git', '2026-12-01T00:00:00Z'),
		('p4', 'w', 'local-target', 'Home', '~', '', '2026-12-01T00:00:00Z')`)
	exec(`INSERT INTO project_checkouts (project_id, target_id, path) VALUES ('p2', 'dev-y', '/home/me/web')`)

	sqlBytes, err := os.ReadFile("migrations/056_project_folders.sql")
	if err != nil {
		t.Fatal(err)
	}
	exec(string(sqlBytes))

	want := map[string]string{"p1": "galaxia", "p2": "web", "p3": "Cloud only", "p4": "Home"}
	rows, err := conn.Query(ctx, `SELECT project_id, id, name, is_primary, position FROM project_folders ORDER BY project_id`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for rows.Next() {
		var pid, id, name string
		var primary bool
		var pos int
		if err := rows.Scan(&pid, &id, &name, &primary, &pos); err != nil {
			t.Fatal(err)
		}
		if !primary || pos != 0 || id != "pf-"+pid {
			t.Fatalf("folder %s = id %s primary %v position %d", pid, id, primary, pos)
		}
		if _, dup := got[pid]; dup {
			t.Fatalf("two folders for %s", pid)
		}
		got[pid] = name
	}
	rows.Close()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("folders = %v, want %v", got, want)
	}
	// Nothing else changed: projects, checkouts, and no per-machine folder paths for primaries.
	var changed, checkouts, paths int
	_ = conn.QueryRow(ctx, `SELECT COUNT(*) FROM projects WHERE updated_at <> '2026-12-01T00:00:00Z'`).Scan(&changed)
	_ = conn.QueryRow(ctx, `SELECT COUNT(*) FROM project_checkouts`).Scan(&checkouts)
	_ = conn.QueryRow(ctx, `SELECT COUNT(*) FROM project_folder_paths`).Scan(&paths)
	if changed != 0 || checkouts != 1 || paths != 0 {
		t.Fatalf("changed=%d checkouts=%d paths=%d", changed, checkouts, paths)
	}
	// Idempotent, and the one-primary index holds.
	exec(string(sqlBytes))
	var n int
	_ = conn.QueryRow(ctx, `SELECT COUNT(*) FROM project_folders`).Scan(&n)
	if n != 4 {
		t.Fatalf("after re-run: %d folders", n)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO project_folders (id, project_id, name, is_primary) VALUES ('x', 'p1', 'x', TRUE)`); err == nil {
		t.Fatal("a second primary folder was accepted")
	}
	// Deleting a project removes its folders and their paths.
	exec(`INSERT INTO project_folders (id, project_id, position, name) VALUES ('e1', 'p2', 1, 'api')`)
	exec(`INSERT INTO project_folder_paths (folder_id, target_id, path) VALUES ('e1', 'dev-x', '~/dev/api')`)
	exec(`DELETE FROM projects WHERE id = 'p2'`)
	_ = conn.QueryRow(ctx, `SELECT COUNT(*) FROM project_folder_paths`).Scan(&paths)
	_ = conn.QueryRow(ctx, `SELECT COUNT(*) FROM project_folders WHERE project_id = 'p2'`).Scan(&n)
	if paths != 0 || n != 0 {
		t.Fatalf("cascade left paths=%d folders=%d", paths, n)
	}
}
