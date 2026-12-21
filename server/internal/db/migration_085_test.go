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
// migration across 085_outcomes_preserve_pending_proposals.sql + 086_outcomes_multiple_open.sql:
// the pending-proposal guard trigger protects sibling proposals from legacy 7d06c3fe writers,
// idx_outcomes_one_open_per_captain is dropped concurrently and idempotently, per-outcome
// uniqueness constraints stay intact, and a single captain can own multiple open outcomes.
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
	const mig085Path = "migrations/085_outcomes_preserve_pending_proposals.sql"
	mig085Raw, err := migrationsFS.ReadFile(mig085Path)
	if err != nil {
		t.Fatal(err)
	}
	const mig086Path = "migrations/086_outcomes_multiple_open.sql"
	mig086Raw, err := migrationsFS.ReadFile(mig086Path)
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
			files[mig086Path] = &fstest.MapFile{Data: mig086Raw}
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

			// M1 mixed-writer / rollback safety: two new pending proposals must survive a delayed
			// old-binary (7d06c3fe) proposal that runs its legacy supersede UPDATEs before inserting.
			p1, err := d.CreateOutcome(ctx, NewOutcome{
				WorkspaceID: wsID, CaptainID: captainID, Metric: "New proposal 1", Direction: "lower", Status: protocol.OutcomeProposed,
			})
			if err != nil {
				t.Fatalf("create p1: %v", err)
			}
			p2, err := d.CreateOutcome(ctx, NewOutcome{
				WorkspaceID: wsID, CaptainID: captainID, Metric: "New proposal 2", Direction: "lower", Status: protocol.OutcomeProposed,
			})
			if err != nil {
				t.Fatalf("create p2: %v", err)
			}
			// Simulate 7d06c3fe repo_outcome_create.go:135-142 + insert inside one transaction.
			txOld, err := d.pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = txOld.Rollback(ctx) }()
			if _, err := txOld.Exec(ctx, `UPDATE outcomes SET status = 'dismissed', closed_at = NOW(), updated_at = NOW()
				WHERE captain_id = $1 AND status = 'proposed'`, captainID); err != nil {
				t.Fatalf("old writer supersede outcomes: %v", err)
			}
			if _, err := txOld.Exec(ctx, `UPDATE outcome_requests SET state = 'declined', decided_at = NOW(), decided_by_name = 'superseded'
				WHERE state = 'pending' AND outcome_id IN (SELECT id FROM outcomes WHERE captain_id = $1 AND status = 'dismissed')`, captainID); err != nil {
				t.Fatalf("old writer supersede requests: %v", err)
			}
			if _, err := txOld.Exec(ctx, `INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, metric, status)
				VALUES ('old-prop', $1, $2, 'OC-9999', 9999, 'Old proposal', 'Old proposal', 'proposed')`, wsID, captainID); err != nil {
				t.Fatalf("old writer insert outcome: %v", err)
			}
			if _, err := txOld.Exec(ctx, `INSERT INTO outcome_requests (id, outcome_id, workspace_id, kind, state)
				VALUES ('old-prop-req', 'old-prop', $1, 'approve', 'pending')`, wsID); err != nil {
				t.Fatalf("old writer insert request: %v", err)
			}
			if err := txOld.Commit(ctx); err != nil {
				t.Fatalf("old writer commit: %v", err)
			}

			for _, pid := range []string{p1.Outcome.ID, p2.Outcome.ID} {
				got, err := d.GetOutcome(ctx, wsID, pid)
				if err != nil {
					t.Fatalf("reload proposal %s: %v", pid, err)
				}
				if got.Outcome.Status != protocol.OutcomeProposed || got.Outcome.PendingApproval == nil {
					t.Fatalf("M1: old writer dismissed new proposal %s: status=%s pendingApproval=%+v", pid, got.Outcome.Status, got.Outcome.PendingApproval)
				}
			}

			// Legitimate owner Dismiss (declines pending request first inside DecideOutcomeTransition) MUST still work.
			dismissed := protocol.OutcomeDismissed
			if _, err := d.DecideOutcomeTransition(ctx, DecideOutcomeTransitionInput{
				OutcomeID:       p1.Outcome.ID,
				AllowedStatuses: []protocol.OutcomeStatus{protocol.OutcomeProposed},
				RequestID:       p1.Outcome.PendingApproval.ID,
				RequestKinds:    []string{"approve", "track"},
				CancelKinds:     []string{"approve", "track", "budget"},
				Accept:          false,
				Update:          OutcomeUpdate{Status: &dismissed},
			}); err != nil {
				t.Fatalf("legitimate owner dismiss failed: %v", err)
			}
			afterDismiss, err := d.GetOutcome(ctx, wsID, p1.Outcome.ID)
			if err != nil || afterDismiss.Outcome.Status != protocol.OutcomeDismissed || afterDismiss.Outcome.PendingApproval != nil {
				t.Fatalf("owner dismiss did not transition p1: status=%s pending=%+v err=%v", afterDismiss.Outcome.Status, afterDismiss.Outcome.PendingApproval, err)
			}
		})
	}
}
