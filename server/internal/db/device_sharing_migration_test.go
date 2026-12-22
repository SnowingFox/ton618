package db

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
)

// Replay the actual release files, even after migrations 076-082 land.
func TestDeviceSharingMigration(t *testing.T) {
	ctx := context.Background()
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	through78 := fstest.MapFS{}
	for _, entry := range entries {
		name := entry.Name()
		if name >= "079" || !strings.HasSuffix(name, ".sql") {
			continue
		}
		path := "migrations/" + name
		raw, err := migrationsFS.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		through78[path] = &fstest.MapFile{Data: raw}
	}
	for _, mode := range []string{"clean", "from075", "from078"} {
		t.Run(mode, func(t *testing.T) {
			d, _ := openIsolatedMigrationDB(t)
			files := fstest.MapFS{}
			for k, v := range through78 {
				if mode != "from078" && k >= "migrations/076" {
					continue // Exercise the direct 075 → 083 gap, including on clean installs.
				}
				files[k] = v
			}
			migrate := func() {
				t.Helper()
				if err := d.migrateFS(ctx, files, "migrations", DefaultMigrateOptions()); err != nil {
					t.Fatal(err)
				}
			}
			if mode != "clean" {
				migrate()
				if _, err := d.pool.Exec(ctx, `
 INSERT INTO workspaces(id,slug,name) VALUES ('old','old','Old');
 INSERT INTO nodes(id,workspace_id,name,kind,owner_user_id,access) VALUES
 ('mine','old','Mine','device','u','personal'),('ours','old','Ours','ssh','u','shared')`); err != nil {
					t.Fatal(err)
				}
			}
			// GetPairedDevice below also reads the column 090 adds (TON-367).
			for _, path := range []string{"migrations/083_device_sharing.sql", "migrations/090_device_reconnect.sql"} {
				raw, err := migrationsFS.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				files[path] = &fstest.MapFile{Data: raw}
			}
			migrate()
			migrate()
			if mode != "clean" {
				for id, access := range map[string]string{"mine": "personal", "ours": "shared"} {
					row, err := d.GetPairedDevice(ctx, id)
					if err != nil || row.Access != access || row.OwnerUserID != "u" || row.SharingVersion != 1 {
						t.Fatalf("upgrade %s: %+v %v", id, row, err)
					}
				}
			}
			var n int
			if err := d.pool.QueryRow(ctx, "SELECT count(*) FROM node_members").Scan(&n); err != nil || n != 0 {
				t.Fatalf("unexpected invites: %d %v", n, err)
			}
		})
	}
}
