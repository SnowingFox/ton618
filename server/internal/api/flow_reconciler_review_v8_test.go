package api

import (
	"context"
	"sync"
	"sync/atomic"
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
	var mu sync.Mutex
	var badAt []time.Time
	var other atomic.Int32
	r.lookup = func(ctx context.Context, issueID string) ([]string, error) {
		if issueID == "bad-issue" {
			mu.Lock()
			badAt = append(badAt, time.Now())
			mu.Unlock()
			panic("lookup always panics for this issue")
		}
		other.Add(1)
		return fx.store.FlowIDsForIssue(ctx, issueID)
	}
	// A completed flow unrelated to the bad issue, marked alongside it.
	f, err := fx.store.CreateFlow(fx.botCx, db.NewFlow{WorkspaceID: db.DefaultWorkspaceID, CaptainID: fx.bot.ID, Title: "Healthy " + fx.sfx,
		Steps: []db.FlowStepInput{{Key: "a", Title: "A", Status: "done"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fx.store.DeleteFlow(context.Background(), f.ID) })
	fx.srv.markFlowDirty("", "bad-issue")
	fx.srv.markFlowDirty(f.ID, "")

	ctx, cancel := context.WithCancel(fx.ctx)
	stopped := make(chan struct{})
	start := time.Now()
	go func() { fx.srv.RunFlowReconciler(ctx); close(stopped) }()
	deadline := time.Now().Add(1500 * time.Millisecond)
	for time.Now().Before(deadline) {
		if st, _ := fx.flowState(f.ID); st == protocol.FlowStateDone {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	settledAfter := time.Since(start)
	st, _ := fx.flowState(f.ID)
	// Let the loop run on to watch the bad issue's backoff.
	time.Sleep(3500 * time.Millisecond)
	cancel()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the reconciler did not stop")
	}
	if st != protocol.FlowStateDone {
		t.Fatalf("a healthy completed flow was starved by a panicking issue: %s after %v", st, settledAfter)
	}
	if settledAfter > 900*time.Millisecond {
		t.Fatalf("the healthy flow settled only after %v (want the first drain)", settledAfter)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(badAt) < 2 || len(badAt) > 4 {
		t.Fatalf("bad issue attempts in ~5s = %d, want a few with exponential gaps", len(badAt))
	}
	for i := 2; i < len(badAt); i++ {
		if gap, prev := badAt[i].Sub(badAt[i-1]), badAt[i-1].Sub(badAt[i-2]); gap < prev+prev/2 {
			t.Fatalf("backoff did not grow: gaps %v then %v", prev, gap)
		}
	}
	r.mu.Lock()
	streak := r.issueStreak["bad-issue"]
	r.mu.Unlock()
	if streak < 2 {
		t.Fatalf("the bad issue's backoff streak = %d, want it to grow", streak)
	}
}
