package api

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-350 review v7 (TH-2784).

// v7 M8: the close reminder's window comes from the flow's latest status event, re-read under the
// claim's lock. Status work landing between the sweep's list and its claim (a step reopened and
// done again, a linked issue reopened and done again) means no reminder now and exactly one once
// the ready window has passed again. A note edit is not activity: exactly one reminder, ever.
func TestCloseReminderWindowFollowsLatestActivity(t *testing.T) {
	cases := []struct {
		name   string
		change func(fx *flowRecFixture, f protocol.Flow, issueID string)
		// noteOnly: not activity (captain, v7): the window stands, so the reminder may go out at
		// once, but never twice.
		noteOnly bool
	}{
		{"step reopened and done", func(fx *flowRecFixture, f protocol.Flow, _ string) {
			for _, st := range []string{"in_progress", "done"} {
				v := st
				if err := fx.store.UpdateFlowStep(fx.botCx, f.ID, "a", db.StepPatch{Status: &v}, nil, nil); err != nil {
					fx.t.Fatal(err)
				}
			}
		}, false},
		{"note edit", func(fx *flowRecFixture, f protocol.Flow, _ string) {
			n := "checked once more"
			if err := fx.store.UpdateFlowStep(fx.owner, f.ID, "a", db.StepPatch{Note: &n}, nil, nil); err != nil {
				fx.t.Fatal(err)
			}
		}, true},
		{"issue reopened and done", func(fx *flowRecFixture, _ protocol.Flow, issueID string) {
			for _, st := range []protocol.IssueStatus{protocol.IssueStatusInProgress, protocol.IssueStatusDone} {
				if err := fx.setIssue(fx.botCx, issueID, st); err != nil {
					fx.t.Fatal(err)
				}
			}
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fx := newFlowRecFixture(t)
			waker := fx.withWaker()
			iss, err := fx.store.CreateIssue(fx.ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "Window " + fx.sfx,
				CaptainID: fx.bot.ID, Status: protocol.IssueStatusDone})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = fx.store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })
			f := fx.mkReopenedDone("Window "+c.name, []db.FlowStepInput{{Key: "a", Title: "A", IssueID: iss.ID}}, fx.owner)
			if !f.AwaitingClose {
				t.Fatal("setup: awaiting close")
			}
			fx.ageFlow(f.ID, 3*time.Hour)
			// The change lands between the sweep's list and its claim.
			waker.beforeEligible = func() { c.change(fx, f, iss.ID) }
			now := time.Now()
			fx.srv.SweepIdleFlowSteps(fx.ctx, now)
			if c.noteOnly {
				fx.srv.SweepIdleFlowSteps(fx.ctx, now.Add(30*time.Minute))
				fx.srv.SweepIdleFlowSteps(fx.ctx, now.Add(61*time.Minute))
				if n := countCloseReminders(waker, fx.bot.ID, f.Code); n != 1 {
					t.Fatalf("a note edit is not activity: close reminders = %d, want exactly 1", n)
				}
				return
			}
			if n := countCloseReminders(waker, fx.bot.ID, f.Code); n != 0 {
				t.Fatalf("a close reminder went out right after new activity (%d)", n)
			}
			fx.srv.reconcileFlowsOnce(fx.ctx)
			// Still inside the new window: nothing.
			fx.srv.SweepIdleFlowSteps(fx.ctx, now.Add(30*time.Minute))
			if n := countCloseReminders(waker, fx.bot.ID, f.Code); n != 0 {
				t.Fatalf("a close reminder before the new window passed (%d)", n)
			}
			// Past the new window: exactly one.
			fx.srv.SweepIdleFlowSteps(fx.ctx, now.Add(61*time.Minute))
			fx.srv.SweepIdleFlowSteps(fx.ctx, now.Add(62*time.Minute))
			if n := countCloseReminders(waker, fx.bot.ID, f.Code); n != 1 {
				t.Fatalf("close reminders after the new window = %d, want exactly 1", n)
			}
		})
	}
}

func countCloseReminders(w *fakeIdleWaker, captainID, code string) int {
	n := 0
	for _, msg := range w.wakesFor(captainID) {
		if strings.Contains(msg, code+": every step is finished") {
			n++
		}
	}
	return n
}

// v7 L6 / v8 L6a: a panic stays with its item: the item that panicked backs off, every other mark
// of the batch is still handled in the same pass. No replacement marks are sent.
func TestReconcilerPanicKeepsUnattemptedMarks(t *testing.T) {
	fx := newFlowRecFixture(t)
	r := fx.srv.flowRec()
	var mu sync.Mutex
	var attempted []string
	r.lookup = func(ctx context.Context, issueID string) ([]string, error) {
		mu.Lock()
		attempted = append(attempted, issueID)
		first := len(attempted) == 1
		mu.Unlock()
		if first {
			panic("bad issue")
		}
		return nil, nil
	}
	for _, id := range []string{"issue-1", "issue-2", "issue-3"} {
		fx.srv.markFlowDirty("", id)
	}
	// v8: each item recovers its own panic, so the drain itself returns normally.
	if runGuarded("test drain", func() { fx.srv.drainFlows(fx.ctx) }) {
		t.Fatal("a panicking issue escaped its per-item guard")
	}
	mu.Lock()
	failed := attempted[0]
	seen := map[string]bool{}
	for _, id := range attempted {
		seen[id] = true
	}
	mu.Unlock()
	r.mu.Lock()
	defer r.mu.Unlock()
	// v8: the panic stays with its item; every other mark of the batch is still handled in the
	// same pass (resolved), and only the item that panicked stays queued with a retry delay.
	for _, id := range []string{"issue-1", "issue-2", "issue-3"} {
		if !seen[id] {
			t.Fatalf("issue %s was never attempted after another one panicked (attempted %v)", id, attempted)
		}
		if id != failed && r.issues[id] {
			t.Fatalf("healthy issue %s is still pending (it should have been resolved)", id)
		}
	}
	if !r.issues[failed] {
		t.Fatalf("the issue that panicked (%s) was dropped", failed)
	}
	if _, ok := r.issueRetry[failed]; !ok {
		t.Fatalf("the issue that panicked (%s) got no retry delay", failed)
	}

	// The same for the flow batch: a panic settling one flow keeps the others.
	r.mu.Unlock()
	r.lookup = func(ctx context.Context, issueID string) ([]string, error) { return nil, nil }
	r.mu.Lock()
	r.issues = map[string]bool{}
	r.issueRetry = map[string]time.Time{}
	r.mu.Unlock()
	r.mu.Lock()
	r.settleHook = func(id string) {
		if id == "flow-a" {
			panic("bad flow")
		}
	}
	r.mu.Unlock()
	for _, id := range []string{"flow-a", "flow-b", "flow-c"} {
		fx.srv.markFlowDirty(id, "")
	}
	if runGuarded("test drain", func() { fx.srv.drainFlows(fx.ctx) }) {
		t.Fatal("a panicking flow escaped its per-item guard")
	}
	r.mu.Lock()
	// flow-b and flow-c are settled in the same pass (they do not exist: nothing to retry);
	// only flow-a, which panicked, stays marked with a retry delay.
	if !r.flows["flow-a"] {
		t.Fatal("the flow that panicked was dropped")
	}
	if _, ok := r.retry["flow-a"]; !ok {
		t.Fatal("the flow that panicked got no retry delay")
	}
	for _, id := range []string{"flow-b", "flow-c"} {
		if r.flows[id] {
			t.Fatalf("healthy flow %s was held back by another flow's panic", id)
		}
	}
}
