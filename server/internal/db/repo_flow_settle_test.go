package db_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// flowSettleFixture stands in for the server's flow reconciler (TON-350 review v4): writes only
// mark flows dirty (db.SetOnFlowDirty); reconcile() settles the marked flows the way the
// reconciler does. Helper writes and reads reconcile first, so tests read the settled state;
// tests that exercise the request path itself call the store directly.
type flowSettleFixture struct {
	t     *testing.T
	store *db.DB
	ctx   context.Context
	bot   protocol.Thread
	botCx context.Context
	sfx   string

	mu      sync.Mutex
	dirty   map[string]bool
	issues  map[string]bool
	settled map[string][]db.FlowSettleResult
}

func newFlowSettleFixture(t *testing.T) *flowSettleFixture {
	t.Helper()
	store := openIssuesTestStore(t)
	ctx := context.Background()
	fx := &flowSettleFixture{t: t, store: store, ctx: ctx, sfx: uuid.NewString()[:6],
		dirty: map[string]bool{}, issues: map[string]bool{}, settled: map[string][]db.FlowSettleResult{}}
	store.SetOnFlowDirty(func(flowID, issueID string) {
		fx.mu.Lock()
		defer fx.mu.Unlock()
		if flowID != "" {
			fx.dirty[flowID] = true
		}
		if issueID != "" {
			fx.issues[issueID] = true
		}
	})
	t.Cleanup(func() { store.SetOnFlowDirty(nil) })
	fx.bot = fx.thread("Settle Bot", true, "")
	fx.botCx = db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorBot, ID: fx.bot.ID, Name: fx.bot.Title})
	return fx
}

// reconcile settles every marked flow (issue marks resolved to their flows), like one reconciler
// drain; busy flows stay marked.
func (fx *flowSettleFixture) reconcile() {
	fx.t.Helper()
	fx.mu.Lock()
	issues := fx.issues
	fx.issues = map[string]bool{}
	fx.mu.Unlock()
	for id := range issues {
		ids, err := fx.store.FlowIDsForIssue(fx.ctx, id)
		if err != nil {
			fx.t.Fatal(err)
		}
		fx.mu.Lock()
		for _, f := range ids {
			fx.dirty[f] = true
		}
		fx.mu.Unlock()
	}
	fx.mu.Lock()
	flows := fx.dirty
	fx.dirty = map[string]bool{}
	fx.mu.Unlock()
	for id := range flows {
		res, err := fx.store.SettleFlow(fx.ctx, id)
		if errors.Is(err, db.ErrNotFound) {
			continue
		}
		if err != nil {
			fx.mu.Lock()
			fx.dirty[id] = true
			fx.mu.Unlock()
			continue
		}
		if res.Changed() {
			fx.mu.Lock()
			fx.settled[id] = append(fx.settled[id], res)
			fx.mu.Unlock()
		}
	}
}

func (fx *flowSettleFixture) marked(id string) bool {
	fx.mu.Lock()
	defer fx.mu.Unlock()
	return fx.dirty[id] || len(fx.issues) > 0
}

func (fx *flowSettleFixture) thread(title string, captain bool, captainID string) protocol.Thread {
	fx.t.Helper()
	th, err := fx.store.CreateThread(fx.ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: title + " " + fx.sfx,
		Harness: protocol.HarnessClaudeCode, IsCaptain: captain, CaptainID: captainID,
	})
	if err != nil {
		fx.t.Fatalf("CreateThread: %v", err)
	}
	fx.t.Cleanup(func() { _ = fx.store.DeleteThread(context.Background(), th.ID) })
	return th
}

func (fx *flowSettleFixture) issue(title string, status protocol.IssueStatus) protocol.Issue {
	fx.t.Helper()
	iss, err := fx.store.CreateIssue(fx.ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: title + " " + fx.sfx, CaptainID: fx.bot.ID, Status: status})
	if err != nil {
		fx.t.Fatalf("CreateIssue: %v", err)
	}
	fx.t.Cleanup(func() { _ = fx.store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })
	return iss
}

func (fx *flowSettleFixture) flow(title string, steps []db.FlowStepInput) protocol.Flow {
	fx.t.Helper()
	f, err := fx.store.CreateFlow(fx.botCx, db.NewFlow{WorkspaceID: db.DefaultWorkspaceID, CaptainID: fx.bot.ID, Title: title + " " + fx.sfx, Steps: steps})
	if err != nil {
		fx.t.Fatalf("CreateFlow: %v", err)
	}
	fx.t.Cleanup(func() { _ = fx.store.DeleteFlow(context.Background(), f.ID) })
	fx.reconcile()
	got, _ := fx.load(f.ID)
	return got
}

func (fx *flowSettleFixture) load(id string) (protocol.Flow, map[string]protocol.FlowStep) {
	fx.t.Helper()
	fx.reconcile()
	f, err := fx.store.GetFlow(fx.ctx, db.DefaultWorkspaceID, id)
	if err != nil {
		fx.t.Fatalf("GetFlow: %v", err)
	}
	steps := map[string]protocol.FlowStep{}
	for _, s := range f.Steps {
		steps[s.Key] = s
	}
	return f, steps
}

func (fx *flowSettleFixture) setIssue(id string, st protocol.IssueStatus) {
	fx.t.Helper()
	if _, err := fx.store.UpdateIssueFields(fx.botCx, db.DefaultWorkspaceID, id, db.IssuePatch{Status: &st}); err != nil {
		fx.t.Fatalf("UpdateIssueFields: %v", err)
	}
	fx.reconcile()
}

func (fx *flowSettleFixture) events(id string, kind protocol.FlowEventKind) []protocol.FlowEvent {
	fx.t.Helper()
	fx.reconcile()
	evs, err := fx.store.ListFlowEvents(fx.ctx, id)
	if err != nil {
		fx.t.Fatalf("ListFlowEvents: %v", err)
	}
	var out []protocol.FlowEvent
	for _, e := range evs {
		if e.Kind == kind {
			out = append(out, e)
		}
	}
	return out
}

// TON-350: when a linked issue closes, an open manual status on its step is dropped (the step
// follows the issue, with a step_unpinned event); a finished pin stays; the flow closes itself once
// every step is finished. Each change reaches the reconciler as a mark.
func TestSettleFlowDropsStalePinsAndAutoCloses(t *testing.T) {
	fx := newFlowSettleFixture(t)
	settled := fx.settled
	mu := &fx.mu

	ui := fx.issue("Device dialog", protocol.IssueStatusInProgress)
	ask := fx.issue("Approve card", protocol.IssueStatusInProgress)
	f := fx.flow("Owner UI round", []db.FlowStepInput{
		{Key: "device-ui", Title: "Device dialog", IssueID: ui.ID, Status: "in_progress"},
		{Key: "approve", Title: "Approve card", IssueID: ask.ID, Status: "needs_you", HasNote: true, Note: "waiting on the owner's look"},
		{Key: "review", Title: "Review & ship", After: []string{"device-ui", "approve"}, HasAfter: true},
	})

	fx.setIssue(ui.ID, protocol.IssueStatusDone)
	got, steps := fx.load(f.ID)
	if s := steps["device-ui"]; s.Override != "" || s.Status != protocol.IssueStatusDone {
		t.Fatalf("device-ui = %s (override %q), want done with no pin", s.Status, s.Override)
	}
	if s := steps["approve"]; s.Override != protocol.IssueStatusNeedsYou {
		t.Fatalf("approve's issue is still open: its pin stays, got %q", s.Override)
	}
	if got.State != protocol.FlowStateActive {
		t.Fatalf("flow closed early: %s", got.State)
	}
	if evs := fx.events(f.ID, protocol.FlowEventStepUnpinned); len(evs) != 1 || evs[0].StepKey != "device-ui" ||
		evs[0].From != "in_progress" || evs[0].To != ui.Code+" done" || evs[0].ActorKind != protocol.IssueActorSystem {
		t.Fatalf("step_unpinned events = %+v", evs)
	}

	// The second issue is cancelled: its needs_you pin goes too. The gate step is now ready.
	fx.setIssue(ask.ID, protocol.IssueStatusCancelled)
	got, steps = fx.load(f.ID)
	if s := steps["approve"]; s.Override != "" || s.Status != protocol.IssueStatusCancelled {
		t.Fatalf("approve = %s (override %q)", s.Status, s.Override)
	}
	if s := steps["review"]; !s.Ready || s.Status != protocol.IssueStatusTodo {
		t.Fatalf("review = %+v, want ready todo (never auto-completed)", s)
	}
	if got.State != protocol.FlowStateActive {
		t.Fatalf("an open gate step keeps the flow open: %s", got.State)
	}

	// The captain finishes the gate step: the flow closes itself.
	done := "done"
	if err := fx.store.UpdateFlowStep(fx.botCx, f.ID, "review", db.StepPatch{Status: &done}, nil, nil); err != nil {
		t.Fatalf("UpdateFlowStep: %v", err)
	}
	got, _ = fx.load(f.ID)
	if got.State != protocol.FlowStateDone || got.ClosedAt == "" {
		t.Fatalf("flow = %s (closed %q), want auto-closed", got.State, got.ClosedAt)
	}
	if evs := fx.events(f.ID, protocol.FlowEventAutoClosed); len(evs) != 1 || evs[0].ActorName != "ton618" {
		t.Fatalf("auto_closed events = %+v", evs)
	}
	mu.Lock()
	n := len(settled[f.ID])
	mu.Unlock()
	if n != 3 {
		t.Fatalf("settled callback calls = %d, want 3 (each issue close, then the closing step)", n)
	}

	// New work on an automatically closed flow reopens it.
	if err := fx.store.AddFlowStep(fx.botCx, f.ID, db.FlowStepInput{Key: "follow-up", Title: "Follow-up"}, nil); err != nil {
		t.Fatalf("AddFlowStep: %v", err)
	}
	if got, _ = fx.load(f.ID); got.State != protocol.FlowStateActive || got.ClosedAt != "" {
		t.Fatalf("flow = %s after new work, want reopened", got.State)
	}
}

// Guards: an open outcome's plan, a pending proposal and a person's own reopen keep a finished
// flow open; a flow a person closed is never reopened by ton618; the sweep's candidate list
// finds finished and stale-pinned flows only.
func TestSettleFlowGuards(t *testing.T) {
	fx := newFlowSettleFixture(t)
	finished := []db.FlowStepInput{{Key: "a", Title: "A", Status: "done"}, {Key: "b", Title: "B", Status: "cancelled"}}

	proposed := fx.flow("Has a proposal", []db.FlowStepInput{{Key: "a", Title: "A", Status: "in_progress"}})
	if _, err := fx.store.CreateFlowProposal(fx.botCx, proposed.ID, protocol.CreateFlowProposalRequest{Kind: "add_step", Summary: "one more step"}); err != nil {
		t.Fatalf("CreateFlowProposal: %v", err)
	}
	done := "done"
	if err := fx.store.UpdateFlowStep(fx.botCx, proposed.ID, "a", db.StepPatch{Status: &done}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := fx.load(proposed.ID); got.State != protocol.FlowStateActive {
		t.Fatalf("a pending proposal keeps the flow open: %s", got.State)
	}

	// An outcome's plan is drawn with open tasks, linked, then its tasks finish: it stays open
	// (the outcome closes, not the plan).
	plan := fx.flow("Outcome plan", []db.FlowStepInput{{Key: "a", Title: "A", Status: "in_progress"}})
	if _, err := fx.store.Pool().Exec(fx.ctx, `INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, metric, status, flow_id)
		VALUES ($1, $2, $3, $4, 9000, 'Goal', 'p90', 'running', $5)`, uuid.NewString(), db.DefaultWorkspaceID, fx.bot.ID, "OC-T"+fx.sfx, plan.ID); err != nil {
		t.Fatalf("insert outcome: %v", err)
	}
	if err := fx.store.UpdateFlowStep(fx.botCx, plan.ID, "a", db.StepPatch{Status: &done}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := fx.load(plan.ID); got.State != protocol.FlowStateActive {
		t.Fatalf("an open outcome's plan stays open: %s", got.State)
	}

	// A flow drawn already finished closes at once; a person reopens it: their reopen stands.
	mine := fx.flow("Reopened by hand", finished)
	if mine.State != protocol.FlowStateDone {
		t.Fatalf("a flow drawn finished is closed: %s", mine.State)
	}
	owner := db.WithIssueActor(fx.ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: "local-owner", Name: "Owner"})
	active := "active"
	if err := fx.store.UpdateFlow(owner, mine.ID, nil, nil, &active); err != nil {
		t.Fatal(err)
	}
	if res, err := fx.store.SettleFlow(fx.ctx, mine.ID); err != nil || res.Closed {
		t.Fatalf("a person's reopen stands: %+v %v", res, err)
	}

	// A flow a person closed with open work is never reopened by ton618.
	closedByHand := fx.flow("Closed by hand", []db.FlowStepInput{{Key: "a", Title: "A", Status: "in_progress"}})
	if err := fx.store.UpdateFlow(owner, closedByHand.ID, nil, nil, &done); err != nil {
		t.Fatal(err)
	}
	if res, err := fx.store.SettleFlow(fx.ctx, closedByHand.ID); err != nil || res.Reopened {
		t.Fatalf("a person's close stands: %+v %v", res, err)
	}

	// The sweep's candidates: a captain pin made stale behind ton618's back (an older writer that
	// closed the issue and recorded the close, but did not settle) is one; a bare status write
	// with no close event is not evidence of a close, so that pin stands (v2 M1). Flows a guard
	// keeps open, and a person's close, are never candidates.
	iss := fx.issue("Behind the back", protocol.IssueStatusInProgress)
	stale := fx.flow("Stale pin", []db.FlowStepInput{{Key: "x", Title: "X", IssueID: iss.ID, Status: "in_progress"}, {Key: "y", Title: "Y"}})
	if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE issues SET status = 'done' WHERE id = $1`, iss.ID); err != nil {
		t.Fatal(err)
	}
	if fx.candidate(stale.ID) {
		t.Error("a raw status write with no close event made the pin stale")
	}
	if _, err := fx.store.Pool().Exec(fx.ctx, `INSERT INTO issue_events (id, issue_id, workspace_id, kind, actor_kind, from_value, to_value, created_at)
		VALUES ($1, $2, $3, 'status_changed', 'user', 'in_progress', 'done', NOW() + interval '1 second')`,
		uuid.NewString(), iss.ID, db.DefaultWorkspaceID); err != nil {
		t.Fatal(err)
	}
	if !fx.candidate(stale.ID) {
		t.Error("candidates miss the stale pin")
	}
	for name, id := range map[string]string{"outcome plan": plan.ID, "proposal": proposed.ID, "reopened": mine.ID, "closed by hand": closedByHand.ID} {
		if fx.candidate(id) {
			t.Errorf("protected flow (%s) is a candidate", name)
		}
	}
	if res, err := fx.store.SettleFlow(fx.ctx, stale.ID); err != nil || len(res.Unpinned) != 1 || res.Closed {
		t.Fatalf("stale pin settle = %+v %v (y is still open)", res, err)
	}
}
