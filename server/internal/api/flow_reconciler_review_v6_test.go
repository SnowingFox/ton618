package api

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-350 review v6 (TH-2783).

// mkReopenedDone builds a flow whose only steps are given, auto-closes it, then reopens it as
// actor (a person, the captain or ton618) and reconciles, so it is complete again.
func (fx *flowRecFixture) mkReopenedDone(title string, steps []db.FlowStepInput, actor context.Context) protocol.Flow {
	fx.t.Helper()
	f, err := fx.store.CreateFlow(fx.botCx, db.NewFlow{WorkspaceID: db.DefaultWorkspaceID, CaptainID: fx.bot.ID, Title: title + " " + fx.sfx, Steps: steps})
	if err != nil {
		fx.t.Fatal(err)
	}
	fx.t.Cleanup(func() { _ = fx.store.DeleteFlow(context.Background(), f.ID) })
	fx.srv.reconcileFlowsOnce(fx.ctx)
	if st, _ := fx.flowState(f.ID); st != protocol.FlowStateDone {
		fx.t.Fatalf("setup %s: finished flow = %s, want auto-closed", title, st)
	}
	active := "active"
	if err := fx.store.UpdateFlow(actor, f.ID, nil, nil, &active); err != nil {
		fx.t.Fatal(err)
	}
	fx.srv.reconcileFlowsOnce(fx.ctx)
	got, err := fx.store.GetFlow(fx.ctx, db.DefaultWorkspaceID, f.ID)
	if err != nil {
		fx.t.Fatal(err)
	}
	return got
}

// ageFlow moves every timestamp of the flow back, so idle and close windows have passed.
func (fx *flowRecFixture) ageFlow(id string, by time.Duration) {
	fx.t.Helper()
	for _, q := range []string{
		`UPDATE flow_steps SET updated_at = updated_at - $2::interval WHERE flow_id = $1`,
		`UPDATE flow_events SET created_at = created_at - $2::interval WHERE flow_id = $1`,
		`UPDATE issues SET updated_at = updated_at - $2::interval WHERE id IN (SELECT issue_id FROM flow_steps WHERE flow_id = $1)`,
		`UPDATE issue_events SET created_at = created_at - $2::interval WHERE issue_id IN (SELECT issue_id FROM flow_steps WHERE flow_id = $1)`,
	} {
		if _, err := fx.store.Pool().Exec(fx.ctx, q, id, by.String()); err != nil {
			fx.t.Fatal(err)
		}
	}
}

func (fx *flowRecFixture) withWaker() *fakeIdleWaker {
	fx.store.SetFlowIdleWindows(db.FlowIdleWindows{Idle: 12 * time.Hour, Quiet: 2 * time.Hour, Ready: time.Hour})
	fx.t.Cleanup(func() { fx.store.SetFlowIdleAfter(12 * time.Hour) })
	w := &fakeIdleWaker{busy: map[string]bool{}, capped: map[string]bool{}}
	fx.srv.flowIdleWaker = w
	return w
}

// v6 H1: a real step named "_close" never collides with the close reminder: a finished,
// person-reopened flow with such a step gets one close reminder and no panic; an unfinished
// "_close" step on a never-reopened flow gets its idle line and no false close instruction.
func TestCloseReminderNeverCollidesWithAStepKey(t *testing.T) {
	fx := newFlowRecFixture(t)
	waker := fx.withWaker()
	f := fx.mkReopenedDone("Close key", []db.FlowStepInput{{Key: "_close", Title: "Close the round", Status: "done"}}, fx.owner)
	if !f.AwaitingClose {
		t.Fatalf("setup: a person-reopened finished flow awaits close, got %+v", f.AwaitingClose)
	}
	fx.ageFlow(f.ID, 3*time.Hour)
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("the idle sweep panicked on a step named _close: %v", r)
			}
		}()
		fx.srv.SweepIdleFlowSteps(fx.ctx, time.Now())
	}()
	wakes := waker.wakesFor(fx.bot.ID)
	if len(wakes) != 1 || !strings.Contains(wakes[0], f.Code+": every step is finished") {
		t.Fatalf("close reminder = %q", wakes)
	}

	// Never reopened, an unfinished "_close" step: an idle line, never "every step is finished".
	g, err := fx.store.CreateFlow(fx.botCx, db.NewFlow{WorkspaceID: db.DefaultWorkspaceID, CaptainID: fx.bot.ID, Title: "Open close key " + fx.sfx,
		Steps: []db.FlowStepInput{{Key: "_close", Title: "Close the round", Status: "in_progress"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fx.store.DeleteFlow(context.Background(), g.ID) })
	fx.ageFlow(g.ID, 14*time.Hour)
	fx.srv.SweepIdleFlowSteps(fx.ctx, time.Now().Add(time.Minute))
	wakes = waker.wakesFor(fx.bot.ID)
	last := wakes[len(wakes)-1]
	if len(wakes) != 2 || !strings.Contains(last, g.Code+" _close: in progress") || strings.Contains(last, g.Code+": every step is finished") {
		t.Fatalf("unfinished _close step reminder = %q", last)
	}
}

// v6 H1: one bad flow never kills a worker loop: a panic inside a sweep is recovered and logged,
// and the loop keeps running.
func TestFlowWorkerLoopsRecoverPanics(t *testing.T) {
	fx := newFlowRecFixture(t)
	var calls atomic.Int32
	fx.srv.flowRec().lookup = func(ctx context.Context, issueID string) ([]string, error) {
		if calls.Add(1) == 1 {
			panic("bad flow")
		}
		return nil, nil
	}
	fx.srv.markFlowDirty("", "issue-x")
	ctx, cancel := context.WithCancel(fx.ctx)
	stopped := make(chan struct{})
	go func() { fx.srv.RunFlowReconciler(ctx); close(stopped) }()
	deadline := time.Now().Add(3 * time.Second)
	fx.srv.markFlowDirty("", "issue-y")
	for time.Now().Before(deadline) && calls.Load() < 2 {
		fx.srv.markFlowDirty("", "issue-y")
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("the reconciler did not stop")
	}
	if n := calls.Load(); n < 2 {
		t.Fatalf("the reconciler loop died after a panic (lookups = %d)", n)
	}
	// The idle sweep's ticker loop runs each pass behind the same guard.
	if !runGuarded("test", func() { panic("boom") }) {
		t.Fatal("runGuarded reports a recovered panic")
	}
}

// v6 M7: only a human reopen disables auto-close; a captain's reopen does not.
func TestCaptainReopenKeepsAutoClose(t *testing.T) {
	fx := newFlowRecFixture(t)
	f := fx.mkReopenedDone("Captain reopen", []db.FlowStepInput{{Key: "a", Title: "A", Status: "done"}}, fx.botCx)
	if f.AwaitingClose {
		t.Fatal("a captain's reopen is not a person's reopen (awaitingClose)")
	}
	if f.State != protocol.FlowStateDone {
		t.Fatalf("a captain-reopened finished flow auto-closes again, got %s", f.State)
	}
	p := fx.mkReopenedDone("Person reopen", []db.FlowStepInput{{Key: "a", Title: "A", Status: "done"}}, fx.owner)
	if p.State != protocol.FlowStateActive || !p.AwaitingClose {
		t.Fatalf("a person's reopen stays open, awaiting close: %s %v", p.State, p.AwaitingClose)
	}
}

// v6 M8: a close reminder is rechecked inside the claim: when the flow was closed, or got open
// work, after the sweep listed it, no "every step is finished" reminder goes out.
func TestCloseReminderRecheckedAtClaim(t *testing.T) {
	for _, change := range []string{"closed", "reopened work"} {
		t.Run(change, func(t *testing.T) {
			fx := newFlowRecFixture(t)
			waker := fx.withWaker()
			f := fx.mkReopenedDone("Recheck "+change, []db.FlowStepInput{{Key: "a", Title: "A", Status: "done"}}, fx.owner)
			fx.ageFlow(f.ID, 3*time.Hour)
			// The change lands between the sweep's list and its claim (the eligibility check).
			waker.beforeEligible = func() {
				switch change {
				case "closed":
					done := "done"
					_ = fx.store.UpdateFlow(fx.owner, f.ID, nil, nil, &done)
				default:
					st := "in_progress"
					_ = fx.store.UpdateFlowStep(fx.botCx, f.ID, "a", db.StepPatch{Status: &st}, nil, nil)
				}
			}
			fx.srv.SweepIdleFlowSteps(fx.ctx, time.Now())
			for _, w := range waker.wakesFor(fx.bot.ID) {
				if strings.Contains(w, f.Code+": every step is finished") {
					t.Fatalf("a stale close reminder went out after the flow %s: %q", change, w)
				}
			}
		})
	}
}

// v6 L3: cancellation during the last issue lookup keeps every already-due flow mark.
func TestReconcilerKeepsFlowMarksOnCancel(t *testing.T) {
	fx := newFlowRecFixture(t)
	r := fx.srv.flowRec()
	ctx, cancel := context.WithCancel(fx.ctx)
	r.lookup = func(lctx context.Context, issueID string) ([]string, error) {
		cancel() // shutdown arrives during the lookup
		return nil, lctx.Err()
	}
	fx.srv.markFlowDirty("flow-1", "")
	fx.srv.markFlowDirty("flow-2", "")
	fx.srv.markFlowDirty("", "issue-z")
	fx.srv.drainFlows(ctx)
	// v7 L7: check each flow's own mark and queue entry (isDirty is true while any issue waits).
	r.mu.Lock()
	queued := map[string]bool{}
	for _, id := range r.order {
		queued[id] = true
	}
	for _, id := range []string{"flow-1", "flow-2"} {
		if !r.flows[id] || !queued[id] {
			r.mu.Unlock()
			t.Fatalf("flow mark %s was dropped on shutdown (marked=%v queued=%v)", id, r.flows[id], queued[id])
		}
	}
	kept := r.issues["issue-z"]
	r.mu.Unlock()
	if !kept {
		t.Fatal("the issue mark was dropped on shutdown")
	}
}

// v6 L4: in a mixed reminder, the single-step instruction names that step's own flow and key.
func TestMixedReminderNamesTheIdleStep(t *testing.T) {
	now := time.Date(2026, 12, 22, 12, 0, 0, 0, time.UTC)
	closeFlow := protocol.Flow{Code: "FL-15", AwaitingClose: true}
	idleFlow := protocol.Flow{Code: "FL-16"}
	step := protocol.FlowStep{Key: "ship", Status: protocol.IssueStatusInProgress,
		Idle: &protocol.FlowStepIdle{Since: now.Add(-14 * time.Hour).Format(time.RFC3339Nano)}}
	msg, _ := formatFlowIdleWake([]idleNudge{{flow: closeFlow, close: true}, {flow: idleFlow, step: step}}, now)
	if !strings.Contains(msg, "`ton flows step set FL-16 ship --status <s> --note '...'`") {
		t.Fatalf("mixed reminder instruction:\n%s", msg)
	}
	if strings.Contains(msg, "step set FL-15") {
		t.Fatalf("the instruction names the close flow:\n%s", msg)
	}
}

// v6 L5: the reconciler keeps no state per resolved issue (only pending marks and retries).
func TestReconcilerKeepsNoResolvedIssueState(t *testing.T) {
	fx := newFlowRecFixture(t)
	r := fx.srv.flowRec()
	r.lookup = func(ctx context.Context, issueID string) ([]string, error) { return nil, nil }
	for i := 0; i < 500; i++ {
		fx.srv.markFlowDirty("", "issue-"+string(rune('a'+i%26))+time.Now().Format("150405.000000000"))
	}
	fx.srv.drainFlows(fx.ctx)
	if n := r.retainedIssueState(); n != 0 {
		t.Fatalf("the reconciler retains %d entries after resolving every issue", n)
	}
}
