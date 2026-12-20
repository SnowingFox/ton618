package automations_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestNotifyFailureNeverWakesCaptainAsRevokedRunAsUser verifies TON-291 across BOTH delivery-time
// CheckRunAs failure and mid-run revocation before finalizeRuns:
//  1. When CheckRunAs fails during Launch/deliverRun, the automation is disabled and notifyFailure
//     MUST NOT call hooks.Send as the removed/revoked RunAsUserID.
//  2. When a run launches while RunAsUserID is valid, fails mid-run, and RunAsUserID is removed or
//     revoked BEFORE finalizeRuns (Tick), notifyFailure MUST NOT call hooks.Send as the revoked user.
func TestNotifyFailureNeverWakesCaptainAsRevokedRunAsUser(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()

	var revoked atomic.Bool
	crew, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     db.DefaultWorkspaceID,
		TargetID:        db.DefaultLocalTargetID,
		Title:           "Notify Crew",
		CaptainID:       f.captain.ID,
		CreatedByUserID: db.DefaultUserID,
		Harness:         protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatalf("create crew: %v", err)
	}
	t.Cleanup(func() { _ = f.store.DeleteThread(context.Background(), crew.ID) })

	f.svc.SetHooks(automations.Hooks{
		Send: f.send.send,
		CreateRunThread: func(_ context.Context, _ db.AutomationRecord, _ string) (protocol.Thread, error) {
			return crew, nil
		},
		CheckRunAs: func(_ context.Context, _ db.AutomationRecord) error {
			if revoked.Load() {
				return errors.New("Its run-as person is no longer in the workspace")
			}
			return nil
		},
	})

	// 1. Revoked BEFORE Launch: CheckRunAs fails -> automation disabled, ZERO Send calls.
	revoked.Store(true)
	a1 := f.automation(t, db.AutomationRow{
		ThreadMode:      string(protocol.AutomationThreadNew),
		NotifyOnFailure: true,
	}, db.AutomationTriggerRow{Kind: "manual"})
	run1, err := f.svc.Launch(ctx, a1, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil {
		t.Fatalf("Launch a1: %v", err)
	}
	if run1.Status != string(protocol.AutomationRunFailed) {
		t.Fatalf("run1 status = %s, want failed", run1.Status)
	}
	if f.send.count() != 0 {
		t.Fatalf("TON-291: CheckRunAs failure sent %d notifyFailure turn(s)", f.send.count())
	}
	after1, err := f.store.GetAutomationAnyWorkspace(ctx, a1.ID)
	if err != nil || after1.Enabled {
		t.Fatalf("expected a1 disabled, got enabled=%v err=%v", after1.Enabled, err)
	}

	// 2. Valid at Launch, then turn fails, and user is revoked BEFORE finalizeRuns (Tick):
	// finalizeRuns MUST NOT wake the captain via notifyFailure as the revoked RunAsUserID!
	revoked.Store(false)
	a2 := f.automation(t, db.AutomationRow{
		ThreadMode:      string(protocol.AutomationThreadNew),
		NotifyOnFailure: true,
	}, db.AutomationTriggerRow{Kind: "manual"})
	run2, err := f.svc.Launch(ctx, a2, automations.LaunchInput{TriggerKind: "schedule"})
	if err != nil {
		t.Fatalf("Launch a2: %v", err)
	}
	if run2.Status != string(protocol.AutomationRunRunning) || run2.TurnID == "" {
		t.Fatalf("run2 = %+v, want running with turnID", run2)
	}
	if f.send.count() != 1 {
		t.Fatalf("expected 1 run send, got %d", f.send.count())
	}

	// Persist the failed turn matching run2.TurnID so FinalizeFinishedAutomationRuns marks run2 failed.
	if _, err := f.store.Pool().Exec(ctx, `
		INSERT INTO turns (id, thread_id, turn_index, user_message, harness, status, error_message, started_at, completed_at)
		VALUES ($1, $2, 1, 'run', 'claude_code', 'failed', 'harness crashed', NOW(), NOW())
	`, run2.TurnID, crew.ID); err != nil {
		t.Fatalf("insert failed turn: %v", err)
	}

	// Revoke RunAsUserID BEFORE Tick finalizes the run!
	revoked.Store(true)
	f.svc.Tick(ctx)

	if f.send.count() != 1 {
		t.Fatalf("TON-291: finalizeRuns woke captain as revoked run_as_user_id! send count = %d, want 1", f.send.count())
	}
	after2, err := f.store.GetAutomationAnyWorkspace(ctx, a2.ID)
	if err != nil || after2.Enabled {
		t.Fatalf("expected a2 disabled after revoked notifyFailure check, got enabled=%v err=%v", after2.Enabled, err)
	}
}
