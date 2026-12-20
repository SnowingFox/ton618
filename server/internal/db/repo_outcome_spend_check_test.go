package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestOpenOutcomesForSpendCheckLeanHydration verifies TON-282:
// OpenOutcomesForSpendCheck must NOT hydrate full readings (up to 20,000 rows) or full flow tasks,
// while still populating budget fields, latest reading (Current), all spend thread IDs
// (direct outcome_links, flow_steps.thread_id, and flow_steps.issue_id -> issues.assigned_thread_id),
// and pending budget requests.
func TestOpenOutcomesForSpendCheckLeanHydration(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	actorCtx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"})
	suffix := uuid.NewString()[:6]

	mkThread := func(title string, captain bool, captainID string) protocol.Thread {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID:     db.DefaultWorkspaceID,
			TargetID:        db.DefaultLocalTargetID,
			CreatedByUserID: db.DefaultUserID,
			Title:           title,
			Harness:         protocol.HarnessClaudeCode,
			IsCaptain:       captain,
			CaptainID:       captainID,
		})
		if err != nil {
			t.Fatalf("create thread %s: %v", title, err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		return th
	}

	cap1 := mkThread("SpendCheck Cap1 "+suffix, true, "")
	cap2 := mkThread("SpendCheck Cap2 "+suffix, true, "")
	capClosed := mkThread("SpendCheck CapClosed "+suffix, true, "")
	directCrew := mkThread("Direct Crew "+suffix, false, cap1.ID)
	flowCrew := mkThread("Flow Crew "+suffix, false, cap1.ID)
	issueCrew := mkThread("Issue Crew "+suffix, false, cap1.ID)

	iss, err := store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID:      db.DefaultWorkspaceID,
		Title:            "Outcome Step Issue " + suffix,
		CaptainID:        cap1.ID,
		AssignedThreadID: issueCrew.ID,
	})
	if err != nil {
		t.Fatalf("create issue: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })

	flow, err := store.CreateFlow(actorCtx, db.NewFlow{
		WorkspaceID: db.DefaultWorkspaceID,
		CaptainID:   cap1.ID,
		Title:       "Outcome Plan " + suffix,
		Steps: []db.FlowStepInput{
			{Key: "step-thread", Title: "Thread step", ThreadID: flowCrew.ID},
			{Key: "step-issue", Title: "Issue step", IssueID: iss.ID},
		},
	})
	if err != nil {
		t.Fatalf("create flow: %v", err)
	}

	base, target := 100.0, 20.0
	st1, err := store.CreateOutcome(actorCtx, db.NewOutcome{
		WorkspaceID: db.DefaultWorkspaceID, CaptainID: cap1.ID,
		Title: "Lean Check 1 " + suffix, Metric: "p90", Unit: "ms", Direction: "lower",
		Baseline: &base, Target: &target, Status: protocol.OutcomeScoping,
	})
	if err != nil {
		t.Fatalf("create outcome 1: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteOutcome(context.Background(), st1.Outcome.ID) })

	oneTime, rec, period := 100.0, 25.0, "monthly"
	running := protocol.OutcomeRunning
	fid := flow.ID
	if err := store.UpdateOutcome(actorCtx, st1.Outcome.ID, db.OutcomeUpdate{
		Status: &running, FlowID: &fid,
		BudgetOneTime: &oneTime, BudgetRecurring: &rec, BudgetPeriod: &period,
		BudgetApproved: true, Approved: true,
		Events: []db.OutcomeEventInput{{
			Kind: "budget_approved",
			Data: map[string]any{"oneTimeUsd": oneTime, "recurringUsd": rec, "recurringPeriod": period},
		}},
	}); err != nil {
		t.Fatalf("approve outcome 1: %v", err)
	}
	if err := store.LinkOutcome(ctx, st1.Outcome.ID, directCrew.ID, "", "started", false); err != nil {
		t.Fatalf("link direct crew: %v", err)
	}

	// Insert 30 readings with the latest being 18.5 (strictly newer than the baseline reading, meets target <= 20).
	t0 := time.Now().UTC().Add(-28 * time.Minute)
	for i := 0; i < 30; i++ {
		val := 50.0 - float64(i)
		if i == 29 {
			val = 18.5
		}
		if _, err := store.RecordOutcomeReading(actorCtx, st1.Outcome.ID, val, "r", "manual", t0.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("record reading %d: %v", i, err)
		}
	}

	// Pending auto budget request on outcome 1.
	req, err := store.CreateOutcomeRequest(actorCtx, st1.Outcome.ID, "budget", map[string]any{
		"oneTimeUsd": 50.0, "reason": "Budget used up", "auto": true,
	}, cap1.ID, "", nil)
	if err != nil {
		t.Fatalf("create pending budget request: %v", err)
	}

	// Outcome 2: scoping without approved budget -> must NOT appear in OpenOutcomesForSpendCheck.
	st2, err := store.CreateOutcome(actorCtx, db.NewOutcome{
		WorkspaceID: db.DefaultWorkspaceID, CaptainID: cap2.ID,
		Title: "Unapproved " + suffix, Metric: "errors", Status: protocol.OutcomeScoping,
	})
	if err != nil {
		t.Fatalf("create outcome 2: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteOutcome(context.Background(), st2.Outcome.ID) })

	// Outcome 3: approved then completed -> must NOT appear in OpenOutcomesForSpendCheck.
	st3, err := store.CreateOutcome(actorCtx, db.NewOutcome{
		WorkspaceID: db.DefaultWorkspaceID, CaptainID: capClosed.ID,
		Title: "Closed " + suffix, Metric: "bugs", Status: protocol.OutcomeScoping,
	})
	if err != nil {
		t.Fatalf("create outcome 3: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteOutcome(context.Background(), st3.Outcome.ID) })
	completed := protocol.OutcomeCompleted
	if err := store.UpdateOutcome(actorCtx, st3.Outcome.ID, db.OutcomeUpdate{
		Status: &completed, BudgetOneTime: &oneTime, BudgetApproved: true, Approved: true,
	}); err != nil {
		t.Fatalf("close outcome 3: %v", err)
	}

	list, err := store.OpenOutcomesForSpendCheck(ctx)
	if err != nil {
		t.Fatalf("OpenOutcomesForSpendCheck: %v", err)
	}

	var found *db.OutcomeState
	for i := range list {
		switch list[i].Outcome.ID {
		case st1.Outcome.ID:
			found = &list[i]
		case st2.Outcome.ID:
			t.Fatalf("unapproved scoping outcome %s returned by OpenOutcomesForSpendCheck", st2.Outcome.ID)
		case st3.Outcome.ID:
			t.Fatalf("completed outcome %s returned by OpenOutcomesForSpendCheck", st3.Outcome.ID)
		}
	}
	if found == nil {
		t.Fatalf("approved running outcome %s missing from OpenOutcomesForSpendCheck", st1.Outcome.ID)
	}

	// TON-282 core assertion: lean spend check MUST NOT hydrate readings or flow tasks!
	if len(found.Outcome.Readings) != 0 {
		t.Fatalf("TON-282: OpenOutcomesForSpendCheck hydrated %d readings (want 0)", len(found.Outcome.Readings))
	}
	if len(found.Outcome.Tasks) != 0 {
		t.Fatalf("TON-282: OpenOutcomesForSpendCheck hydrated %d flow tasks (want 0)", len(found.Outcome.Tasks))
	}

	// Yet Current (latest reading), budget fields, spend threads, and pending budget request MUST all be accurate!
	if found.Outcome.Current == nil || *found.Outcome.Current != 18.5 {
		t.Fatalf("Current = %v, want 18.5", found.Outcome.Current)
	}
	if found.Outcome.Budget.OneTimeUSD != 100 || found.Outcome.Budget.RecurringUSD != 25 || found.Outcome.Budget.RecurringPeriod != "monthly" || !found.Outcome.Budget.Approved {
		t.Fatalf("Budget = %+v", found.Outcome.Budget)
	}
	if found.Outcome.Budget.PendingRequest == nil || found.Outcome.Budget.PendingRequest.ID != req.ID || !found.Outcome.Budget.PendingRequest.Auto {
		t.Fatalf("PendingRequest = %+v, want ID=%s Auto=true", found.Outcome.Budget.PendingRequest, req.ID)
	}
	if found.SpendSince == nil || found.BudgetApprovedAt == nil {
		t.Fatalf("SpendSince=%v BudgetApprovedAt=%v", found.SpendSince, found.BudgetApprovedAt)
	}

	gotThreads := map[string]bool{}
	for _, tid := range store.OutcomeSpendThreads(ctx, found.Outcome) {
		gotThreads[tid] = true
	}
	for name, wantID := range map[string]string{
		"directCrew": directCrew.ID,
		"flowCrew":   flowCrew.ID,
		"issueCrew":  issueCrew.ID,
	} {
		if !gotThreads[wantID] {
			t.Errorf("OutcomeSpendThreads missing %s (%s); got %v", name, wantID, gotThreads)
		}
	}
	if gotThreads[cap1.ID] {
		t.Errorf("OutcomeSpendThreads must exclude captain %s", cap1.ID)
	}
}
