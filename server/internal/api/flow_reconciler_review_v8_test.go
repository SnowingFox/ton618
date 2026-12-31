package api

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-350 review v8 (TH-2783).

// v8 L6a: an issue whose lookup panics every time backs off exponentially and never holds up
// healthy work: in the real loop a completed unrelated flow settles on the first drain, and the
// bad issue is attempted with growing gaps (not on every pass).
func TestPersistentPanicNeverStarvesHealthyFlows(t *testing.T) {
	fx := newFlowRecFixture(t)
	r := fx.srv.flowRec()
	f, err := fx.store.CreateFlow(fx.botCx, db.NewFlow{WorkspaceID: db.DefaultWorkspaceID, CaptainID: fx.bot.ID, Title: "Healthy " + fx.sfx,
		Steps: []db.FlowStepInput{{Key: "a", Title: "A", Status: "done"}}}) // completed, and nothing to do with the bad issue
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fx.store.DeleteFlow(context.Background(), f.ID) })
	type attempt struct {
		at   time.Time
		flow protocol.FlowState // of the healthy flow at that moment
	}
	attempts := make(chan attempt, 16)
	r.lookup = func(ctx context.Context, issueID string) ([]string, error) {
		if issueID == "bad-issue" {
			now, _ := fx.store.GetFlow(ctx, db.DefaultWorkspaceID, f.ID)
			attempts <- attempt{time.Now(), now.State}
			panic("lookup always panics for this issue")
		}
		return fx.store.FlowIDsForIssue(ctx, issueID)
	}
	fx.srv.markFlowDirty("", "bad-issue")
	fx.srv.markFlowDirty(f.ID, "")

	ctx, cancel := context.WithCancel(fx.ctx)
	stopped := make(chan struct{})
	go func() { fx.srv.RunFlowReconciler(ctx); close(stopped) }()
	var got []attempt
	for len(got) < 3 {
		select {
		case a := <-attempts:
			got = append(got, a)
		case <-time.After(30 * time.Second):
			t.Fatalf("the bad issue was tried %d times, want it to go on", len(got))
		}
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(30 * time.Second):
		t.Fatal("the reconciler did not stop")
	}
	if got[1].flow != protocol.FlowStateDone {
		t.Fatalf("the healthy flow is %s when the panicking issue is tried again, want it settled in the first drain", got[1].flow)
	}
	// A busy computer makes a pause longer, never shorter.
	for i, least := range []time.Duration{flowRetryAfterBusy, 2 * flowRetryAfterBusy} {
		if gap := got[i+1].at.Sub(got[i].at); gap < least {
			t.Fatalf("attempt %d came after %v, want at least %v", i+2, gap, least)
		}
	}
	r.mu.Lock()
	streak := r.issueStreak["bad-issue"]
	r.mu.Unlock()
	if streak < 2 {
		t.Fatalf("the bad issue's backoff streak = %d, want it to grow", streak)
	}
}
