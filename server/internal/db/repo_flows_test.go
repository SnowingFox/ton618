package db_test

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestFlowsRepository(t *testing.T) {
	store := openIssuesTestStore(t)
	ctx := context.Background()
	suffix := uuid.NewString()[:6]

	mkThread := func(title string, captain bool, captainID string) protocol.Thread {
		t.Helper()
		th, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID,
			TargetID:    db.DefaultLocalTargetID,
			Title:       title,
			Harness:     protocol.HarnessClaudeCode,
			IsCaptain:   captain,
			CaptainID:   captainID,
		})
		if err != nil {
			t.Fatalf("CreateThread %s: %v", title, err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), th.ID) })
		return th
	}
	bot := mkThread("Flow Bot "+suffix, true, "")
	crew := mkThread("Flow Crew "+suffix, false, bot.ID)
	iss, err := store.CreateIssue(ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "Fix " + suffix, CaptainID: bot.ID})
	if err != nil {
		t.Fatalf("CreateIssue: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })
	// An issue assigned to its own crew thread, linked to a step without a thread (TON-151:
	// the step's hover names the crew from the issue's assignee).
	reviewer := mkThread("Flow Reviewer "+suffix, false, bot.ID)
	review, err := store.CreateIssue(ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "Review " + suffix, CaptainID: bot.ID, AssignedThreadID: reviewer.ID})
	if err != nil {
		t.Fatalf("CreateIssue (assigned): %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, review.ID) })

	botCtx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorBot, ID: bot.ID, Name: bot.Title})
	f, err := store.CreateFlow(botCtx, db.NewFlow{
		WorkspaceID: db.DefaultWorkspaceID,
		CaptainID:   bot.ID,
		Title:       "Safari login fix",
		RequestText: "修复 Safari 登录后丢失回跳地址",
		Steps: []db.FlowStepInput{
			{Key: "repro", Title: "Reproduce", HasAfter: true},
			{Key: "fix", Title: "Restore return URL", After: []string{"repro"}, HasAfter: true, IssueID: iss.ID, ThreadID: crew.ID},
			{Key: "cookies", Title: "Compare cookies", After: []string{"repro"}, HasAfter: true},
			{Key: "land", Title: "Review & land", After: []string{"fix", "cookies"}, HasAfter: true, IssueID: review.ID},
		},
	})
	if err != nil {
		t.Fatalf("CreateFlow: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteFlow(context.Background(), f.ID) })
	if f.Code == "" || f.State != protocol.FlowStateActive || len(f.Steps) != 4 {
		t.Fatalf("created flow = %+v", f)
	}
	byKey := func(fl protocol.Flow) map[string]protocol.FlowStep {
		m := map[string]protocol.FlowStep{}
		for _, s := range fl.Steps {
			m[s.Key] = s
		}
		return m
	}
	steps := byKey(f)
	if steps["repro"].Status != protocol.IssueStatusTodo || steps["repro"].Waiting || steps["fix"].Status != protocol.IssueStatusInProgress ||
		steps["land"].Status != protocol.IssueStatusTodo || !steps["land"].Waiting {
		t.Fatalf("derived statuses: repro=%s fix=%s land=%s", steps["repro"].Status, steps["fix"].Status, steps["land"].Status)
	}
	if steps["fix"].Issue == nil || steps["fix"].Issue.Code != iss.Code || steps["fix"].Thread == nil || steps["fix"].Thread.ID != crew.ID {
		t.Fatalf("fix links not hydrated: %+v", steps["fix"])
	}
	if steps["fix"].Issue.Assignee != nil {
		t.Fatalf("fix issue has no assignee, got %+v", steps["fix"].Issue.Assignee)
	}
	// The land step reaches its crew only through its issue's assignee.
	if a := steps["land"].Issue; a == nil || a.Assignee == nil || a.Assignee.ID != reviewer.ID || a.Assignee.Code != reviewer.Code || steps["land"].Thread != nil {
		t.Fatalf("land issue assignee not hydrated: %+v", steps["land"].Issue)
	}
	if steps["land"].Status != protocol.IssueStatusTodo {
		t.Fatalf("an assignee alone must not change the derived status: land=%s", steps["land"].Status)
	}
	if got := steps["land"].After; len(got) != 2 || got[0] != "cookies" || got[1] != "fix" {
		t.Fatalf("land.after = %v", got)
	}

	// Lookup by code, list by captain.
	if got, err := store.GetFlow(ctx, db.DefaultWorkspaceID, f.Code); err != nil || got.ID != f.ID {
		t.Fatalf("GetFlow by code: %v %v", got.ID, err)
	}
	list, err := store.ListFlows(ctx, db.FlowFilter{CaptainID: bot.ID, State: "active"})
	if err != nil || len(list) != 1 {
		t.Fatalf("ListFlows = %d, %v", len(list), err)
	}

	// Cycle rejected.
	cyc := []string{"land"}
	if err := store.UpdateFlowStep(botCtx, f.ID, "repro", db.StepPatch{}, &cyc, nil); !db.IsFlowValidationError(err) {
		t.Fatalf("cycle not rejected: %v", err)
	}

	// Insert between: private after repro, before land.
	if err := store.AddFlowStep(botCtx, f.ID, db.FlowStepInput{Key: "private", Title: "Private browsing", After: []string{"repro"}, HasAfter: true}, []string{"land"}); err != nil {
		t.Fatalf("AddFlowStep: %v", err)
	}
	// Mark repro done and block cookies.
	done, blocked, note := "done", "blocked", "waiting on CI"
	if err := store.UpdateFlowStep(botCtx, f.ID, "repro", db.StepPatch{Status: &done}, nil, nil); err != nil {
		t.Fatalf("repro done: %v", err)
	}
	if err := store.UpdateFlowStep(botCtx, f.ID, "cookies", db.StepPatch{Status: &blocked, Note: &note}, nil, nil); err != nil {
		t.Fatalf("cookies blocked: %v", err)
	}
	f, _ = store.GetFlow(ctx, db.DefaultWorkspaceID, f.ID)
	steps = byKey(f)
	if steps["private"].Status != protocol.IssueStatusTodo || steps["private"].Waiting || steps["cookies"].Status != protocol.IssueStatusNeedsYou ||
		steps["cookies"].Note != note {
		t.Fatalf("after edits: private=%s cookies=%s/%q", steps["private"].Status, steps["cookies"].Status, steps["cookies"].Note)
	}
	if got := steps["land"].After; len(got) != 3 {
		t.Fatalf("land.after after insert = %v", got)
	}

	// Removing a middle step reconnects its successors to its predecessors.
	if err := store.RemoveFlowStep(botCtx, f.ID, "private"); err != nil {
		t.Fatalf("RemoveFlowStep: %v", err)
	}
	f, _ = store.GetFlow(ctx, db.DefaultWorkspaceID, f.ID)
	if got := byKey(f)["land"].After; len(got) != 3 || got[0] != "cookies" || got[1] != "fix" || got[2] != "repro" {
		t.Fatalf("land.after after remove = %v", got)
	}

	// Apply is idempotent and prune drops missing steps.
	spec := []db.FlowStepInput{
		{Key: "repro"}, {Key: "fix"}, {Key: "land", After: []string{"fix"}, HasAfter: true},
	}
	for i := 0; i < 2; i++ {
		if err := store.ApplyFlowSpec(botCtx, f.ID, nil, nil, spec, true); err != nil {
			t.Fatalf("ApplyFlowSpec #%d: %v", i, err)
		}
	}
	f, _ = store.GetFlow(ctx, db.DefaultWorkspaceID, f.ID)
	if len(f.Steps) != 3 || byKey(f)["fix"].Thread == nil {
		t.Fatalf("after prune apply: %d steps, fix=%+v", len(f.Steps), byKey(f)["fix"])
	}

	// Issue done finishes the step even though no override was set.
	doneIss := iss
	doneIss.Status = protocol.IssueStatusDone
	if _, err := store.UpdateIssue(ctx, doneIss); err != nil {
		t.Fatalf("UpdateIssue: %v", err)
	}
	f, _ = store.GetFlow(ctx, db.DefaultWorkspaceID, f.ID)
	if byKey(f)["fix"].Status != protocol.IssueStatusDone || byKey(f)["land"].Status != protocol.IssueStatusTodo || byKey(f)["land"].Waiting {
		t.Fatalf("issue done: fix=%s land=%s", byKey(f)["fix"].Status, byKey(f)["land"].Status)
	}

	// Thread step lookup for the crew brief.
	refs, err := store.ListFlowStepsForThread(ctx, crew.ID)
	if err != nil || len(refs) != 1 || refs[0].StepKey != "fix" || len(refs[0].Next) != 1 || refs[0].Next[0] != "land" {
		t.Fatalf("ListFlowStepsForThread = %+v, %v", refs, err)
	}

	// Crew propose, the captain decides: accepting applies the proposal's spec.
	crewCtx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorThread, ID: crew.ID, Name: crew.Title})
	prop, err := store.CreateFlowProposal(crewCtx, f.ID, protocol.CreateFlowProposalRequest{
		Kind: "add", Summary: "Add a dark mode pass before land",
		Spec: &protocol.ApplyFlowSpecRequest{Steps: []protocol.FlowStepSpec{
			{Key: "dark", Title: "Dark mode pass", After: []string{"fix"}},
			{Key: "land", After: []string{"dark"}},
		}},
	})
	if err != nil || prop.State != protocol.FlowProposalPending || prop.Kind != "add_step" || prop.FromThreadCode != crew.Code {
		t.Fatalf("CreateFlowProposal = %+v, %v", prop, err)
	}
	f, _ = store.GetFlow(ctx, db.DefaultWorkspaceID, f.ID)
	if len(f.Proposals) != 1 || len(f.Steps) != 3 {
		t.Fatalf("pending proposal not listed or applied early: %d proposals, %d steps", len(f.Proposals), len(f.Steps))
	}
	if _, err := store.DecideFlowProposal(botCtx, f.ID, prop.ID, true); err != nil {
		t.Fatalf("accept: %v", err)
	}
	f, _ = store.GetFlow(ctx, db.DefaultWorkspaceID, f.ID)
	if len(f.Proposals) != 0 || len(f.Steps) != 4 || byKey(f)["land"].After[0] != "dark" {
		t.Fatalf("after accept: %d proposals, steps %v", len(f.Proposals), byKey(f)["land"].After)
	}
	if _, err := store.DecideFlowProposal(botCtx, f.ID, prop.ID, false); !db.IsFlowValidationError(err) {
		t.Fatalf("deciding twice should fail: %v", err)
	}

	// Close; events recorded with the bot as actor.
	st := "done"
	if err := store.UpdateFlow(botCtx, f.ID, nil, nil, &st); err != nil {
		t.Fatalf("UpdateFlow: %v", err)
	}
	evs, err := store.ListFlowEvents(ctx, f.ID)
	if err != nil || len(evs) < 8 {
		t.Fatalf("events = %d, %v", len(evs), err)
	}
	last := evs[len(evs)-1]
	if last.Kind != protocol.FlowEventStateChanged || last.To != "done" || last.ActorKind != protocol.IssueActorBot {
		t.Fatalf("last event = %+v", last)
	}
}
