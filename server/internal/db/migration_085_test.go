package db

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"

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

// TestMixedVersionKickoffClaimUniqueness verifies M2 across old (503d3e83) and new writers:
// a kickoff command (captain_id, kickoff_turn_id, kickoff_steer_id) can be claimed by at most one
// non-dismissed outcome regardless of writer order, with matching started_from_chat Activity.
func TestMixedVersionKickoffClaimUniqueness(t *testing.T) {
	ctx := context.Background()
	d, _ := openIsolatedMigrationDB(t)
	if err := d.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := d.SeedLocalDefaults(ctx); err != nil {
		t.Fatal(err)
	}

	// Simulate 503d3e83 LatestOutcomeKickoff (excludes 'proposed', so it can pick an already-proposed kickoff).
	oldLookupKickoff := func(captainID string) (*OutcomeKickoff, error) {
		var k OutcomeKickoff
		err := d.pool.QueryRow(ctx, `
			SELECT t.thread_id, t.id, '', t.started_at
			FROM turns t
			WHERE t.thread_id = $1 AND t.intent = $2
				AND NOT EXISTS (
					SELECT 1 FROM outcomes o WHERE o.captain_id = $1 AND o.kickoff_turn_id = t.id
						AND o.kickoff_steer_id = '' AND o.status NOT IN ('proposed', 'dismissed'))
			ORDER BY t.started_at DESC LIMIT 1`,
			captainID, string(protocol.TurnIntentOutcomeNew)).Scan(&k.ThreadID, &k.TurnID, &k.SteerID, &k.At)
		if err != nil {
			return nil, err
		}
		return &k, nil
	}

	// Simulate 503d3e83 CreateOutcome with an externally selected kickoff (repo_outcome_create.go:177-189).
	oldCreateProposal := func(captainID string, k *OutcomeKickoff) (string, error) {
		tx, err := d.pool.Begin(ctx)
		if err != nil {
			return "", err
		}
		defer func() { _ = tx.Rollback(ctx) }()
		code, num, err := nextOutcomeCode(ctx, tx, DefaultWorkspaceID)
		if err != nil {
			return "", err
		}
		id := uuid.NewString()
		if _, err := tx.Exec(ctx, `
			INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, metric, status)
			VALUES ($1, $2, $3, $4, $5, 'Old', 'Old metric', 'proposed')`,
			id, DefaultWorkspaceID, captainID, code, num); err != nil {
			return "", err
		}
		if k != nil && k.ThreadID != "" && k.TurnID != "" {
			if _, err := tx.Exec(ctx, `UPDATE outcomes SET kickoff_thread_id = $2, kickoff_turn_id = $3, kickoff_steer_id = $4 WHERE id = $1`,
				id, k.ThreadID, k.TurnID, k.SteerID); err != nil {
				return "", err
			}
			raw, _ := json.Marshal(map[string]any{"threadId": k.ThreadID, "turnId": k.TurnID, "steerId": k.SteerID})
			if _, err := tx.Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, actor_kind, actor_id,
				actor_name, summary, data, created_at) VALUES ($1,$2,$3,'started_from_chat','user','','','',$4,$5)`,
				uuid.NewString(), id, DefaultWorkspaceID, raw, k.At); err != nil {
				return "", err
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO outcome_requests (id, outcome_id, workspace_id, kind, state)
			VALUES ($1, $2, $3, 'approve', 'pending')`, uuid.NewString(), id, DefaultWorkspaceID); err != nil {
			return "", err
		}
		if err := tx.Commit(ctx); err != nil {
			return "", err
		}
		return id, nil
	}

	assertInvariants := func(t *testing.T, captainID string, wantClaimed int) {
		t.Helper()
		var totalClaims, distinctClaims int
		if err := d.pool.QueryRow(ctx, `
			SELECT COUNT(*), COUNT(DISTINCT (kickoff_turn_id, kickoff_steer_id))
			FROM outcomes
			WHERE captain_id = $1 AND kickoff_turn_id <> '' AND status <> 'dismissed'`, captainID).
			Scan(&totalClaims, &distinctClaims); err != nil {
			t.Fatal(err)
		}
		if totalClaims != distinctClaims || totalClaims != wantClaimed {
			t.Fatalf("M2 invariant broken: totalClaims=%d distinctClaims=%d want=%d", totalClaims, distinctClaims, wantClaimed)
		}
		// Every claimed non-dismissed outcome has exactly 1 matching started_from_chat event;
		// no unclaimed outcome has a started_from_chat event.
		var mismatched int
		if err := d.pool.QueryRow(ctx, `
			SELECT COUNT(*) FROM outcomes o
			WHERE o.captain_id = $1 AND o.status <> 'dismissed'
			  AND (
				(o.kickoff_turn_id <> '' AND (
					SELECT COUNT(*) FROM outcome_events e
					WHERE e.outcome_id = o.id AND e.kind = 'started_from_chat'
					  AND e.data->>'turnId' = o.kickoff_turn_id
					  AND COALESCE(e.data->>'steerId', '') = o.kickoff_steer_id
				) <> 1)
				OR (o.kickoff_turn_id = '' AND EXISTS (
					SELECT 1 FROM outcome_events e WHERE e.outcome_id = o.id AND e.kind = 'started_from_chat'
				))
			  )`, captainID).Scan(&mismatched); err != nil {
			t.Fatal(err)
		}
		if mismatched != 0 {
			t.Fatalf("M2: %d outcomes have mismatched started_from_chat Activity rows", mismatched)
		}
	}

	mkCaptainWithKickoffs := func(t *testing.T, n int) (string, []string) {
		t.Helper()
		capTh, err := d.CreateThread(ctx, protocol.Thread{
			WorkspaceID: DefaultWorkspaceID, TargetID: DefaultLocalTargetID, Title: "Cap-" + uuid.NewString()[:6],
			Harness: protocol.HarnessClaudeCode, IsCaptain: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		var kids []string
		for i := 0; i < n; i++ {
			tr, err := d.CreateTurn(ctx, protocol.TurnRecord{
				ThreadID: capTh.ID, UserID: DefaultUserID, UserMessage: "New outcome: goal",
				Intent: protocol.TurnIntentOutcomeNew, Status: protocol.TurnStatusCompleted,
			})
			if err != nil {
				t.Fatal(err)
			}
			kids = append(kids, tr.ID)
			time.Sleep(15 * time.Millisecond)
		}
		return capTh.ID, kids
	}

	t.Run("new_first_then_old_two_commands", func(t *testing.T) {
		capID, kids := mkCaptainWithKickoffs(t, 2)
		o1, err := d.CreateOutcome(ctx, NewOutcome{
			WorkspaceID: DefaultWorkspaceID, CaptainID: capID, Metric: "New 1", Direction: "lower",
			Status: protocol.OutcomeProposed, KickoffSource: &OutcomeKickoffSource{TurnID: kids[1]}, IdempotentKickoff: true,
		})
		if err != nil {
			t.Fatalf("new writer first: %v", err)
		}
		staleK, err := oldLookupKickoff(capID)
		if err != nil || staleK == nil {
			t.Fatalf("old lookup: %v %v", staleK, err)
		}
		oldID, err := oldCreateProposal(capID, staleK)
		if err != nil {
			t.Fatalf("M2: old writer with 2 commands must succeed cleanly without 500, got %v", err)
		}
		o2, err := d.GetOutcome(ctx, DefaultWorkspaceID, oldID)
		if err != nil {
			t.Fatal(err)
		}
		// Trigger must CLEAR colliding old claim (never re-assign to earlier unrelated command kids[0]!).
		if o1.Outcome.KickoffTurnID != kids[1] || o2.Outcome.KickoffTurnID != "" {
			t.Fatalf("M1/M2: expected (o1=%s, o2=''), got (%s, %s); kids[0]=%s must stay unclaimed", kids[1], o1.Outcome.KickoffTurnID, o2.Outcome.KickoffTurnID, kids[0])
		}
		assertInvariants(t, capID, 1)
	})

	t.Run("old_first_then_new_two_commands", func(t *testing.T) {
		capID, kids := mkCaptainWithKickoffs(t, 2)
		k, err := oldLookupKickoff(capID)
		if err != nil || k == nil {
			t.Fatalf("old lookup: %v %v", k, err)
		}
		if _, err := oldCreateProposal(capID, k); err != nil {
			t.Fatalf("old writer first: %v", err)
		}
		o2, err := d.CreateOutcome(ctx, NewOutcome{
			WorkspaceID: DefaultWorkspaceID, CaptainID: capID, Metric: "New 2", Direction: "lower",
			Status: protocol.OutcomeProposed, KickoffSource: &OutcomeKickoffSource{TurnID: kids[0]}, IdempotentKickoff: true,
		})
		if err != nil {
			t.Fatalf("new writer second: %v", err)
		}
		if o2.Outcome.KickoffTurnID != kids[0] {
			t.Fatalf("new writer on kids[0] got kickoff %q, want %q", o2.Outcome.KickoffTurnID, kids[0])
		}
		assertInvariants(t, capID, 2)
	})

	t.Run("new_first_then_old_one_command", func(t *testing.T) {
		capID, kids := mkCaptainWithKickoffs(t, 1)
		o1, err := d.CreateOutcome(ctx, NewOutcome{
			WorkspaceID: DefaultWorkspaceID, CaptainID: capID, Metric: "New 1", Direction: "lower",
			Status: protocol.OutcomeProposed, KickoffSource: &OutcomeKickoffSource{TurnID: kids[0]}, IdempotentKickoff: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		staleK, err := oldLookupKickoff(capID)
		if err != nil || staleK == nil {
			t.Fatalf("old lookup: %v %v", staleK, err)
		}
		oldID, err := oldCreateProposal(capID, staleK)
		if err != nil {
			t.Fatalf("M2: old writer with 1 command must succeed cleanly without 500, got %v", err)
		}
		o2, err := d.GetOutcome(ctx, DefaultWorkspaceID, oldID)
		if err != nil {
			t.Fatal(err)
		}
		if o1.Outcome.KickoffTurnID != kids[0] || o2.Outcome.KickoffTurnID != "" {
			t.Fatalf("M2: expected (o1=%s, o2=''), got (%s, %s)", kids[0], o1.Outcome.KickoffTurnID, o2.Outcome.KickoffTurnID)
		}
		assertInvariants(t, capID, 1)
	})

	t.Run("old_first_then_new_one_command", func(t *testing.T) {
		capID, kids := mkCaptainWithKickoffs(t, 1)
		k, err := oldLookupKickoff(capID)
		if err != nil || k == nil {
			t.Fatalf("old lookup: %v %v", k, err)
		}
		oldID, err := oldCreateProposal(capID, k)
		if err != nil {
			t.Fatal(err)
		}
		// New writer retrying the SAME command returns the existing outcome idempotently (created=false).
		o2, created, err := d.CreateOutcomeIdempotent(ctx, NewOutcome{
			WorkspaceID: DefaultWorkspaceID, CaptainID: capID, Metric: "New 2", Direction: "lower",
			Status: protocol.OutcomeProposed, KickoffSource: &OutcomeKickoffSource{TurnID: kids[0]}, IdempotentKickoff: true,
		})
		if err != nil {
			t.Fatal(err)
		}
		if created || o2.Outcome.ID != oldID {
			t.Fatalf("M2: idempotent retry on claimed kickoff must return oldID=%s with created=false, got id=%s created=%v", oldID, o2.Outcome.ID, created)
		}
		assertInvariants(t, capID, 1)
	})

	t.Run("dismiss_releases_kickoff_and_reopen_guard_blocks_duplicate", func(t *testing.T) {
		capID, kids := mkCaptainWithKickoffs(t, 1)
		o1, err := d.CreateOutcome(ctx, NewOutcome{
			WorkspaceID: DefaultWorkspaceID, CaptainID: capID, Metric: "First", Direction: "lower",
			Status: protocol.OutcomeProposed, KickoffSource: &OutcomeKickoffSource{TurnID: kids[0]}, IdempotentKickoff: true,
		})
		if err != nil || o1.Outcome.KickoffTurnID != kids[0] {
			t.Fatalf("first claim: %+v %v", o1.Outcome, err)
		}
		dismissed := protocol.OutcomeDismissed
		if _, err := d.DecideOutcomeTransition(ctx, DecideOutcomeTransitionInput{
			OutcomeID:       o1.Outcome.ID,
			AllowedStatuses: []protocol.OutcomeStatus{protocol.OutcomeProposed},
			RequestID:       o1.Outcome.PendingApproval.ID,
			RequestKinds:    []string{"approve", "track"},
			CancelKinds:     []string{"approve", "track", "budget"},
			Accept:          false,
			Update:          OutcomeUpdate{Status: &dismissed},
		}); err != nil {
			t.Fatal(err)
		}
		// Dismissed outcome released the kickoff; replacement proposal claims it cleanly.
		o2, err := d.CreateOutcome(ctx, NewOutcome{
			WorkspaceID: DefaultWorkspaceID, CaptainID: capID, Metric: "Replacement", Direction: "lower",
			Status: protocol.OutcomeProposed, KickoffSource: &OutcomeKickoffSource{TurnID: kids[0]}, IdempotentKickoff: true,
		})
		if err != nil || o2.Outcome.KickoffTurnID != kids[0] {
			t.Fatalf("replacement claim: %+v %v", o2.Outcome, err)
		}
		// Reopening o1 while o2 owns the kickoff must fail with ErrConflict (wrapping 23505).
		scoping := protocol.OutcomeScoping
		err = d.UpdateOutcome(ctx, o1.Outcome.ID, OutcomeUpdate{Status: &scoping})
		if !isUniqueViolation(err) || !errors.Is(err, ErrConflict) {
			t.Fatalf("reopening dismissed outcome with claimed kickoff must fail with ErrConflict+23505, got %v", err)
		}
		assertInvariants(t, capID, 1)
	})
}
