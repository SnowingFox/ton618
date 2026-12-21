package db

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func indexExists(t *testing.T, ctx context.Context, d *DB, name string) bool {
	t.Helper()
	var exists bool
	if err := d.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_indexes WHERE indexname = $1)`, name).Scan(&exists); err != nil {
		t.Fatalf("check pg_indexes %s: %v", name, err)
	}
	return exists
}

// TestMigration085MultipleOpenOutcomes verifies clean install and upgrade from the latest prior
// migration: idx_outcomes_one_open_per_captain is dropped concurrently and idempotently,
// per-outcome uniqueness constraints stay intact, and a single captain can own multiple open outcomes.
func TestMigration085MultipleOpenOutcomes(t *testing.T) {
	ctx := context.Background()
	entries, err := fs.ReadDir(migrationsFS, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	before085 := fstest.MapFS{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".sql") || name >= "085" {
			continue
		}
		path := "migrations/" + name
		raw, err := migrationsFS.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		before085[path] = &fstest.MapFile{Data: raw}
	}
	const mig085Path = "migrations/085_outcomes_multiple_open.sql"
	mig085Raw, err := migrationsFS.ReadFile(mig085Path)
	if err != nil {
		t.Fatal(err)
	}

	for _, mode := range []string{"clean", "upgrade"} {
		t.Run(mode, func(t *testing.T) {
			d, _ := openIsolatedMigrationDB(t)
			files := fstest.MapFS{}
			for k, v := range before085 {
				files[k] = v
			}
			migrate := func() {
				t.Helper()
				if err := d.migrateFS(ctx, files, "migrations", DefaultMigrateOptions()); err != nil {
					t.Fatal(err)
				}
			}

			var wsID, captainID string
			var firstOutcomeID string
			seedCaptainAndFirstOutcome := func() {
				t.Helper()
				if err := d.SeedLocalDefaults(ctx); err != nil {
					t.Fatal(err)
				}
				wsID = DefaultWorkspaceID
				capTh, err := d.CreateThread(ctx, protocol.Thread{
					WorkspaceID: wsID, TargetID: DefaultLocalTargetID, Title: "Captain",
					Harness: protocol.HarnessClaudeCode, IsCaptain: true,
				})
				if err != nil {
					t.Fatal(err)
				}
				captainID = capTh.ID
				st1, err := d.CreateOutcome(ctx, NewOutcome{
					WorkspaceID: wsID, CaptainID: captainID, Metric: "CI p90", Unit: "min", Direction: "lower", Status: protocol.OutcomeScoping,
				})
				if err != nil {
					t.Fatalf("create first open outcome: %v", err)
				}
				firstOutcomeID = st1.Outcome.ID
			}
			if mode == "upgrade" {
				migrate()
				if !indexExists(t, ctx, d, "idx_outcomes_one_open_per_captain") {
					t.Fatal("expected idx_outcomes_one_open_per_captain to exist before 085")
				}
				seedCaptainAndFirstOutcome()
				// Before 085, the partial unique index must still reject a second open outcome.
				if _, err := d.CreateOutcome(ctx, NewOutcome{
					WorkspaceID: wsID, CaptainID: captainID, Metric: "Flaky rate", Unit: "%", Direction: "lower", Status: protocol.OutcomeScoping,
				}); err == nil {
					t.Fatal("expected pre-085 unique index to reject second open outcome")
				}
			}

			files[mig085Path] = &fstest.MapFile{Data: mig085Raw}
			migrate()
			// Re-run to verify idempotency.
			migrate()

			if indexExists(t, ctx, d, "idx_outcomes_one_open_per_captain") {
				t.Fatal("idx_outcomes_one_open_per_captain must be dropped by 085")
			}
			for _, wantIdx := range []string{
				"idx_outcomes_captain_status",
				"idx_outcome_requests_one_pending",
				"idx_outcome_links_thread",
				"idx_outcome_links_issue",
			} {
				if !indexExists(t, ctx, d, wantIdx) {
					t.Fatalf("expected index %s to remain intact after 085", wantIdx)
				}
			}

			if mode == "clean" {
				seedCaptainAndFirstOutcome()
			}

			// Creating a second open outcome on the same captain succeeds after 085.
			st2, err := d.CreateOutcome(ctx, NewOutcome{
				WorkspaceID: wsID, CaptainID: captainID, Metric: "Flaky rate", Unit: "%", Direction: "lower", Status: protocol.OutcomeScoping,
			})
			if err != nil {
				t.Fatalf("create second open outcome post-085: %v", err)
			}

			openFull, err := d.ListOpenOutcomesForCaptain(ctx, captainID)
			if err != nil || len(openFull) != 2 {
				t.Fatalf("ListOpenOutcomesForCaptain = %d (%v), want 2", len(openFull), err)
			}
			openLean, err := d.ListOpenOutcomesForCaptainSpendCheck(ctx, captainID)
			if err != nil || len(openLean) != 2 {
				t.Fatalf("ListOpenOutcomesForCaptainSpendCheck = %d (%v), want 2", len(openLean), err)
			}

			// Per-outcome uniqueness that still matters:
			// 1. UNIQUE (workspace_id, code)
			if _, err := d.pool.Exec(ctx, `
				INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, metric, status)
				VALUES ('dup-code', $1, $2, $3, 999, 'Dup', 'Dup', 'scoping')`,
				wsID, captainID, st2.Outcome.Code); !isUniqueViolation(err) {
				t.Fatalf("expected unique violation on duplicate (workspace_id, code), got %v", err)
			}
			// 2. One pending budget request per outcome, while two outcomes on the same captain each hold one.
			if _, err := d.pool.Exec(ctx, `
				INSERT INTO outcome_requests (id, outcome_id, workspace_id, kind, state)
				VALUES ('rq-1a', $1, $3, 'budget', 'pending'), ('rq-2a', $2, $3, 'budget', 'pending')`,
				firstOutcomeID, st2.Outcome.ID, wsID); err != nil {
				t.Fatalf("pending budget request on each of two outcomes must succeed: %v", err)
			}
			if _, err := d.pool.Exec(ctx, `
				INSERT INTO outcome_requests (id, outcome_id, workspace_id, kind, state)
				VALUES ('rq-1b', $1, $2, 'budget', 'pending')`,
				firstOutcomeID, wsID); !isUniqueViolation(err) {
				t.Fatalf("expected unique violation on second pending budget request for same outcome, got %v", err)
			}
		})
	}
}
