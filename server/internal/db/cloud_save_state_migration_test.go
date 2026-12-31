package db

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

// Sandboxes that wait for their person when this version starts (migration 156): what their text says is known as fields from then on, and
// nobody's 72 hours begin again, are forgotten, or begin without a look.
func TestSandboxesThatWaitNowKeepTheirWarning(t *testing.T) {
	store, _ := openIsolatedMigrationDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	before := fstest.MapFS{}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".sql") && e.Name() < "156_" {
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
	texts := map[string][2]string{ // the text, and what is known
		"all":     {"Everything was pushed when ton618 last looked. Only you can push there", CloudPushedAll},
		"not":     {"Work in it isn't pushed. Only you can push there", CloudPushedNot},
		"unknown": {"ton618 can't tell whether everything in it is pushed. Only you can push there", CloudPushedUnknown},
		"left":    {"Everything but .env was pushed when ton618 last looked. Only you can push there", CloudPushedUnknown},
	}
	for id, text := range texts {
		for _, seen := range []string{"", "-seen"} {
			if _, err := store.Pool().Exec(ctx, `INSERT INTO cloud_sandboxes (id, workspace_id, thread_id, request_id, provider, provider_ref, state) VALUES ($1, 'w1', $1, $1, 'e2b', $1, 'requested')`, id+seen); err != nil {
				t.Fatal(err)
			}
			if _, err := store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET state = 'paused', use_count = 1, state_reason = 'waits_for_person', error = $2, save_outcome = 'waits', save_use = 1, save_failed_at = NOW() WHERE id = $1`, id+seen, text[0]); err != nil {
				t.Fatal(err)
			}
			if seen != "" {
				if _, err := store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET warned_at = '2026-12-29T10:00:00Z' WHERE id = $1`, id+seen); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	for id, text := range texts {
		for _, seen := range []string{"", "-seen"} {
			r, err := store.GetCloudSandbox(ctx, id+seen)
			if err != nil {
				t.Fatal(err)
			}
			if r.SaveState.Pushed != text[1] || len(r.SaveState.Files) != 0 || r.Error != text[0] || r.SaveFailure != 1 {
				t.Errorf("%s: %+v, %q, failure %d", id+seen, r.SaveState, r.Error, r.SaveFailure)
			}
			if at := r.WarnedAt; (at != nil) != (seen != "") || at != nil && at.UTC().Format(time.RFC3339) != "2026-12-29T10:00:00Z" {
				t.Errorf("%s: warned %v", id+seen, at)
			}
		}
	}
}
