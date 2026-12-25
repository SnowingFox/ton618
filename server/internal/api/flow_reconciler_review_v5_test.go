package api

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-350 review v5 (TH-2784).

// v5 M3 (new product rule): once a person reopens a flow, automation never closes it again. When
// every step is finished the captain gets a nudge ("all steps finished; close it?") instead. Flows
// a person never reopened keep auto-close.
func TestPersonReopenedFlowStaysOpenAndNudges(t *testing.T) {
	fx := newFlowRecFixture(t)
	fx.store.SetFlowIdleWindows(db.FlowIdleWindows{Idle: 12 * time.Hour, Quiet: 2 * time.Hour, Ready: time.Hour})
	t.Cleanup(func() { fx.store.SetFlowIdleAfter(12 * time.Hour) })
	waker := &fakeIdleWaker{busy: map[string]bool{}, capped: map[string]bool{}}
	fx.srv.flowIdleWaker = waker

	iss, err := fx.store.CreateIssue(fx.ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "Reopened " + fx.sfx,
		CaptainID: fx.bot.ID, Status: protocol.IssueStatusDone})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fx.store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })
	f, err := fx.store.CreateFlow(fx.botCx, db.NewFlow{WorkspaceID: db.DefaultWorkspaceID, CaptainID: fx.bot.ID, Title: "Reopened " + fx.sfx,
		Steps: []db.FlowStepInput{{Key: "a", Title: "A", IssueID: iss.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fx.store.DeleteFlow(context.Background(), f.ID) })
	fx.srv.reconcileFlowsOnce(fx.ctx)
	if st, _ := fx.flowState(f.ID); st != protocol.FlowStateDone {
		t.Fatalf("setup: a never-reopened finished flow auto-closes, got %s", st)
	}
	active := "active"
	if err := fx.store.UpdateFlow(fx.owner, f.ID, nil, nil, &active); err != nil {
		t.Fatal(err)
	}
	// Real work after the reopen, then everything finished again.
	if err := fx.setIssue(fx.botCx, iss.ID, protocol.IssueStatusInProgress); err != nil {
		t.Fatal(err)
	}
	fx.srv.reconcileFlowsOnce(fx.ctx)
	if err := fx.setIssue(fx.botCx, iss.ID, protocol.IssueStatusDone); err != nil {
		t.Fatal(err)
	}
	fx.srv.reconcileFlowsOnce(fx.ctx)
	if st, _ := fx.flowState(f.ID); st != protocol.FlowStateActive {
		t.Fatalf("a person-reopened flow was auto-closed: %s", st)
	}
	got, err := fx.store.GetFlow(fx.ctx, db.DefaultWorkspaceID, f.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Complete || !got.AwaitingClose {
		t.Fatalf("complete=%v awaitingClose=%v, want both: all finished, waiting for a person to close", got.Complete, got.AwaitingClose)
	}
	// The captain is nudged after the ready window, once.
	if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE flow_steps SET updated_at = NOW() - interval '2 hours' WHERE flow_id = $1`, f.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE issues SET updated_at = NOW() - interval '2 hours' WHERE id = $1`, iss.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE issue_events SET created_at = created_at - interval '2 hours' WHERE issue_id = $1`, iss.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE flow_events SET created_at = created_at - interval '2 hours' WHERE flow_id = $1`, f.ID); err != nil {
		t.Fatal(err)
	}
	fx.srv.SweepIdleFlowSteps(fx.ctx, time.Now())
	wakes := waker.wakesFor(fx.bot.ID)
	if len(wakes) != 1 || !strings.Contains(wakes[0], f.Code+": every step is finished") || !strings.Contains(wakes[0], "ton flows close "+f.Code) {
		t.Fatalf("close nudge = %q", wakes)
	}
	fx.srv.SweepIdleFlowSteps(fx.ctx, time.Now().Add(time.Minute))
	if n := len(waker.wakesFor(fx.bot.ID)); n != 1 {
		t.Fatalf("close nudge repeated (%d wakes)", n)
	}
	// Only a person (or the captain's explicit close) closes it.
	done := "done"
	if err := fx.store.UpdateFlow(fx.botCx, f.ID, nil, nil, &done); err != nil {
		t.Fatal(err)
	}
	if st, _ := fx.flowState(f.ID); st != protocol.FlowStateDone {
		t.Fatalf("the captain's explicit close: %s", st)
	}
}

// v5 M6: the reconciler never waits while holding the flow row. With a crew delete holding a
// step row, a person's title-only edit on the same flow returns fast while the reconciler works.
func TestTitleEditNotBlockedByReconcilerOnLockedStep(t *testing.T) {
	fx := newFlowRecFixture(t)
	crew, err := fx.store.CreateThread(fx.ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Crew deleted " + fx.sfx, Harness: protocol.HarnessClaudeCode, CaptainID: fx.bot.ID})
	if err != nil {
		t.Fatal(err)
	}
	iss, err := fx.store.CreateIssue(fx.ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "Held step " + fx.sfx,
		CaptainID: fx.bot.ID, Status: protocol.IssueStatusInProgress})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fx.store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })
	f, err := fx.store.CreateFlow(fx.botCx, db.NewFlow{WorkspaceID: db.DefaultWorkspaceID, CaptainID: fx.bot.ID, Title: "Held " + fx.sfx,
		Steps: []db.FlowStepInput{{Key: "a", Title: "A", IssueID: iss.ID, ThreadID: crew.ID, Status: "in_progress"},
			{Key: "b", Title: "B", Status: "in_progress"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fx.store.DeleteFlow(context.Background(), f.ID) })
	if err := fx.setIssue(fx.botCx, iss.ID, protocol.IssueStatusDone); err != nil {
		t.Fatal(err)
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
	// The reconciler ends while the delete still holds the step, and never waits for it.
	recDone := make(chan struct{})
	go func() { fx.srv.reconcileFlowsOnce(fx.ctx); close(recDone) }()
	for working := true; working; {
		var waiting int
		if err := fx.store.Pool().QueryRow(fx.ctx, `SELECT count(*) FROM pg_locks l JOIN pg_stat_activity a USING (pid)
			WHERE NOT l.granted AND a.datname = current_database()`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			t.Fatal("the reconciler waits for a row that somebody else holds")
		}
		select {
		case <-recDone:
			working = false
		case <-time.After(5 * time.Millisecond):
		}
	}
	// So a person's edit goes through, also while the step is held.
	ctx, cancel := context.WithTimeout(fx.owner, 30*time.Second)
	defer cancel()
	title := "Held (renamed) " + fx.sfx
	if err := fx.store.UpdateFlow(ctx, f.ID, &title, nil, nil); err != nil {
		t.Fatalf("a title edit was blocked by the reconciler: %v", err)
	}
	release()
	if !fx.srv.flowRec().isDirty(f.ID) {
		t.Fatal("the skipped flow stays marked for a retry")
	}
}

// v5 L3: a failed issue lookup keeps every issue mark of the batch (the failed one backs off),
// and unrelated due flows still drain.
func TestReconcilerKeepsIssueMarksOnLookupFailure(t *testing.T) {
	fx := newFlowRecFixture(t)
	r := fx.srv.flowRec()
	var mu sync.Mutex
	failed := ""
	resolved := map[string]bool{}
	r.lookup = func(ctx context.Context, issueID string) ([]string, error) {
		mu.Lock()
		defer mu.Unlock()
		if failed == "" {
			failed = issueID
			return nil, errors.New("lookup timed out")
		}
		resolved[issueID] = true
		return nil, nil
	}
	for _, id := range []string{"issue-a", "issue-b", "issue-c"} {
		fx.srv.markFlowDirty("", id)
	}
	fx.srv.markFlowDirty("flow-gone", "")
	fx.srv.drainFlows(fx.ctx)
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.issues[failed] {
		t.Fatalf("the failed lookup's mark (%s) was dropped", failed)
	}
	if _, ok := r.issueRetry[failed]; !ok {
		t.Fatalf("the failed lookup (%s) got no retry delay", failed)
	}
	for _, id := range []string{"issue-a", "issue-b", "issue-c"} {
		if id != failed && r.issues[id] {
			continue // kept for later, fine
		}
		if id != failed && !r.issues[id] && !resolved[id] {
			t.Fatalf("issue mark %s was lost (neither kept nor resolved)", id)
		}
	}
	if r.flows["flow-gone"] {
		t.Fatal("an unrelated due flow did not drain")
	}
}
