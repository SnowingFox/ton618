package db_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-350 review v3 (TH-2784).

// v3 M3: after a person reopens a flow, only a change in what a step shows counts as progress.
// Pin housekeeping (dropping a pin the display already ignored, pinning or clearing a pin with the
// same shown status) never re-closes it; real progress (shown open, then finished) still does.
func TestSettleReopenHeldThroughPinHousekeeping(t *testing.T) {
	fx := newFlowSettleFixture(t)
	open := func(name string, f protocol.Flow) {
		t.Helper()
		if got, _ := fx.load(f.ID); got.State != protocol.FlowStateActive {
			t.Fatalf("%s: flow = %s, want the owner's reopen to stand", name, got.State)
		}
		if fx.candidate(f.ID) {
			t.Fatalf("%s: a held reopen is not a sweep candidate", name)
		}
		if res, err := fx.store.SettleFlow(fx.ctx, f.ID); err != nil || res.Closed {
			t.Fatalf("%s: settle = %+v %v", name, res, err)
		}
	}

	// A stale captain pin the display already ignored at the reopen is cleaned up afterwards.
	iss := fx.issue("Deferred cleanup", protocol.IssueStatusInProgress)
	a := fx.flow("Deferred cleanup", []db.FlowStepInput{{Key: "a", Title: "A", IssueID: iss.ID, Status: "needs_you"}})
	fx.setState(fx.person(), a.ID, "done")
	fx.setIssue(iss.ID, protocol.IssueStatusDone)
	fx.setState(fx.person(), a.ID, "active")
	open("deferred cleanup", a)

	// Pinning an already-done step to done.
	born := fx.issue("Same status pin", protocol.IssueStatusDone)
	b := fx.flow("Same status pin", []db.FlowStepInput{{Key: "a", Title: "A", IssueID: born.ID}})
	fx.setState(fx.person(), b.ID, "active")
	fx.setStep(fx.botCx, b.ID, "a", db.StepPatch{Status: strp("done")})
	open("done -> done pin", b)

	// Clearing a done pin with auto while the issue is done.
	cleared := fx.issue("Clear pin", protocol.IssueStatusInProgress)
	c := fx.flow("Clear pin", []db.FlowStepInput{{Key: "a", Title: "A", IssueID: cleared.ID, Status: "done"}})
	fx.setState(fx.person(), c.ID, "active")
	fx.setIssue(cleared.ID, protocol.IssueStatusDone)
	fx.setStep(fx.botCx, c.ID, "a", db.StepPatch{Status: strp("auto")})
	open("clear done pin", c)

	// A todo issue under a released crew (shown done) closes: still done.
	crew := fx.thread("Released crew", false, fx.bot.ID)
	gone, err := fx.store.GetThread(fx.ctx, crew.ID)
	if err != nil {
		t.Fatal(err)
	}
	gone.Archived, gone.Status = true, protocol.ThreadStatusArchived
	if _, err := fx.store.UpdateThread(fx.ctx, gone); err != nil {
		t.Fatal(err)
	}
	todo := fx.issue("Released todo", protocol.IssueStatusTodo)
	d := fx.flow("Released todo", []db.FlowStepInput{{Key: "a", Title: "A", IssueID: todo.ID, ThreadID: crew.ID}})
	if got, _ := fx.load(d.ID); got.State != protocol.FlowStateDone {
		t.Fatalf("setup: released crew + todo issue reads done, flow = %s", got.State)
	}
	fx.setState(fx.person(), d.ID, "active")
	fx.setIssue(todo.ID, protocol.IssueStatusDone)
	open("released crew, issue closed", d)

	// Real progress after the reopen: a step shown open, then finished, closes the flow again.
	e := fx.flow("Real progress", []db.FlowStepInput{{Key: "a", Title: "A", Status: "done"}})
	fx.setState(fx.person(), e.ID, "active")
	fx.setStep(fx.botCx, e.ID, "a", db.StepPatch{Status: strp("in_progress")})
	if got, _ := fx.load(e.ID); got.State != protocol.FlowStateActive {
		t.Fatalf("open work: %s", got.State)
	}
	fx.setStep(fx.botCx, e.ID, "a", db.StepPatch{Status: strp("done")})
	if got, _ := fx.load(e.ID); got.State != protocol.FlowStateDone {
		t.Fatalf("shown open then finished after the reopen: flow = %s, want closed", got.State)
	}
	// The bookkeeping that remembers it is not part of the flow's timeline.
	for _, ev := range fx.events(e.ID, "open_work") {
		t.Fatalf("internal marker listed in the timeline: %+v", ev)
	}
}

// v3 M6: a committed write never waits on step rows someone else holds (a crew delete updates
// the linked steps through ON DELETE SET NULL) and never returns the settle's error.
func TestCommittedWriteSkipsLockedStepRows(t *testing.T) {
	fx := newFlowSettleFixture(t)
	crew := fx.thread("Crew being deleted", false, fx.bot.ID)
	iss := fx.issue("Step rows locked", protocol.IssueStatusInProgress)
	var flows []string
	for i := 0; i < 3; i++ {
		f := fx.flow(fmt.Sprintf("Step lock %d", i), []db.FlowStepInput{
			{Key: "a", Title: "A", IssueID: iss.ID, ThreadID: crew.ID, Status: "in_progress"},
			{Key: "b", Title: "B", Status: "in_progress"},
		})
		flows = append(flows, f.ID)
	}
	tx, err := fx.store.Pool().Begin(fx.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release := func() { once.Do(func() { _ = tx.Rollback(context.Background()) }) }
	defer release()
	if _, err := tx.Exec(fx.ctx, `DELETE FROM threads WHERE id = $1`, crew.ID); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(fx.botCx, 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	done := protocol.IssueStatusDone
	got, err := fx.store.UpdateIssueFields(ctx, db.DefaultWorkspaceID, iss.ID, db.IssuePatch{Status: &done})
	if err != nil {
		t.Fatalf("a committed write returned an error while step rows were locked: %v", err)
	}
	if got.Status != protocol.IssueStatusDone {
		t.Fatalf("returned status = %s", got.Status)
	}
	if took := time.Since(start); took > 200*time.Millisecond {
		t.Fatalf("the write waited %v on locked step rows", took)
	}
	// A step write on the same flow: its follow-up settle skips the locked row too.
	start = time.Now()
	sctx, scancel := context.WithTimeout(fx.botCx, 200*time.Millisecond)
	defer scancel()
	if err := fx.store.UpdateFlowStep(sctx, flows[0], "b", db.StepPatch{Note: strp("still going")}, nil, nil); err != nil {
		t.Fatalf("step write: %v", err)
	}
	if took := time.Since(start); took > 200*time.Millisecond {
		t.Fatalf("the step write waited %v on a locked step row", took)
	}
	release()
	for _, id := range flows {
		if !fx.candidate(id) {
			t.Fatalf("skipped flow %s is a sweep candidate", id)
		}
		if res, err := fx.store.SettleFlow(fx.ctx, id); err != nil || len(res.Unpinned) != 1 {
			t.Fatalf("catch-up settle %s = %+v %v", id, res, err)
		}
	}
}
