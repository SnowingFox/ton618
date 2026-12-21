package api

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// TON-350 review v4 (TH-2784). Request paths never settle flows: they mark them dirty and return;
// one reconciler settles. The reopen rule reads durable history, not a marker written at the
// right moment.

type flowRecFixture struct {
	t     *testing.T
	store *db.DB
	srv   *Server
	ctx   context.Context
	bot   protocol.Thread
	botCx context.Context
	owner context.Context
	sfx   string
}

func newFlowRecFixture(t *testing.T) *flowRecFixture {
	t.Helper()
	store := openAPITestDB(t)
	cfg := config.Load()
	cfg.AuthMode = "local"
	srv := NewServer(Dependencies{Config: cfg, DB: store, RealtimeHub: realtime.NewHub(store)})
	ctx := context.Background()
	fx := &flowRecFixture{t: t, store: store, srv: srv, ctx: ctx, sfx: uuid.NewString()[:6]}
	bot, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
		Title: "Rec bot " + fx.sfx, Harness: protocol.HarnessClaudeCode, IsCaptain: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })
	fx.bot = bot
	fx.botCx = db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorBot, ID: bot.ID, Name: bot.Title})
	fx.owner = db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"})
	return fx
}

func (fx *flowRecFixture) flowState(id string) (protocol.FlowState, protocol.IssueStatus) {
	fx.t.Helper()
	f, err := fx.store.GetFlow(fx.ctx, db.DefaultWorkspaceID, id)
	if err != nil {
		fx.t.Fatal(err)
	}
	return f.State, f.Steps[0].Status
}

func (fx *flowRecFixture) setIssue(ctx context.Context, id string, st protocol.IssueStatus) error {
	_, err := fx.store.UpdateIssueFields(ctx, db.DefaultWorkspaceID, id, db.IssuePatch{Status: &st})
	return err
}

// v4 M3: work that reopens and finishes while its flow is locked, all before any reconcile,
// still counts as progress after the owner's reopen: the next reconcile closes the flow.
func TestReconcileSeesWorkThatFinishedBeforeTheSweep(t *testing.T) {
	fx := newFlowRecFixture(t)
	iss, err := fx.store.CreateIssue(fx.ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "Finish fast " + fx.sfx,
		CaptainID: fx.bot.ID, Status: protocol.IssueStatusDone})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fx.store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })
	f, err := fx.store.CreateFlow(fx.botCx, db.NewFlow{WorkspaceID: db.DefaultWorkspaceID, CaptainID: fx.bot.ID, Title: "Fast " + fx.sfx,
		Steps: []db.FlowStepInput{{Key: "a", Title: "A", IssueID: iss.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fx.store.DeleteFlow(context.Background(), f.ID) })
	fx.srv.reconcileFlowsOnce(fx.ctx)
	if st, _ := fx.flowState(f.ID); st != protocol.FlowStateDone {
		t.Fatalf("setup: finished flow = %s, want auto-closed", st)
	}
	active := "active"
	if err := fx.store.UpdateFlow(fx.owner, f.ID, nil, nil, &active); err != nil {
		t.Fatal(err)
	}
	// The flow row is held while the issue reopens, then finishes; no reconcile runs between.
	tx, err := fx.store.Pool().Begin(fx.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(fx.ctx, `SELECT 1 FROM flows WHERE id = $1 FOR UPDATE`, f.ID); err != nil {
		t.Fatal(err)
	}
	if err := fx.setIssue(fx.botCx, iss.ID, protocol.IssueStatusInProgress); err != nil {
		t.Fatal(err)
	}
	_ = tx.Rollback(fx.ctx)
	if err := fx.setIssue(fx.botCx, iss.ID, protocol.IssueStatusDone); err != nil {
		t.Fatal(err)
	}
	fx.srv.reconcileFlowsOnce(fx.ctx)
	// v5 rule: after a person's reopen the reconciler never closes it, even once the work that
	// reopened and finished between reconciles is all done; it awaits a person's close.
	if st, step := fx.flowState(f.ID); st != protocol.FlowStateActive || step != protocol.IssueStatusDone {
		t.Fatalf("after the owner's reopen: flow = %s / %s, want open with the step done", st, step)
	}
}

// v4 M6: a committed issue write returns its result even when the flow (or anything the flow
// broadcast reads) is slow: no flow work, read or broadcast happens in the request.
func TestCommittedWriteDoesNoFlowWorkInRequest(t *testing.T) {
	fx := newFlowRecFixture(t)
	iss, err := fx.store.CreateIssue(fx.ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "Slow edges " + fx.sfx,
		CaptainID: fx.bot.ID, Status: protocol.IssueStatusInProgress})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fx.store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })
	f, err := fx.store.CreateFlow(fx.botCx, db.NewFlow{WorkspaceID: db.DefaultWorkspaceID, CaptainID: fx.bot.ID, Title: "Slow " + fx.sfx,
		Steps: []db.FlowStepInput{{Key: "a", Title: "A", IssueID: iss.ID, Status: "in_progress"}}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fx.store.DeleteFlow(context.Background(), f.ID) })

	// Hold flow_edges (every flow read touches it) so any flow read or broadcast would stall.
	tx, err := fx.store.Pool().Begin(fx.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release := func() { once.Do(func() { _ = tx.Rollback(context.Background()) }) }
	defer release()
	if _, err := tx.Exec(fx.ctx, `LOCK TABLE flow_edges IN ACCESS EXCLUSIVE MODE`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(fx.botCx, 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	if err := fx.setIssue(ctx, iss.ID, protocol.IssueStatusDone); err != nil {
		t.Fatalf("a committed write returned an error while flow reads were blocked: %v", err)
	}
	if took := time.Since(start); took > 200*time.Millisecond {
		t.Fatalf("the write waited %v on flow work", took)
	}
	release()
	if !fx.srv.flowRec().isDirty(f.ID) {
		t.Fatal("the issue change marked its flow dirty for the reconciler")
	}
	fx.srv.reconcileFlowsOnce(fx.ctx)
	if st, step := fx.flowState(f.ID); st != protocol.FlowStateDone || step != protocol.IssueStatusDone {
		t.Fatalf("after the reconciler: flow = %s / %s, want the stale pin dropped and the flow closed", st, step)
	}
}

// The reconciler loop: its boot sweep settles work that finished while no server ran, a mark from a
// write wakes it, a busy flow is retried after its lock clears, and cancel stops it.
func TestFlowReconcilerLoop(t *testing.T) {
	fx := newFlowRecFixture(t)
	mk := func(title string, status protocol.IssueStatus) (protocol.Issue, protocol.Flow) {
		t.Helper()
		iss, err := fx.store.CreateIssue(fx.ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: title + " " + fx.sfx,
			CaptainID: fx.bot.ID, Status: status})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = fx.store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })
		f, err := fx.store.CreateFlow(fx.botCx, db.NewFlow{WorkspaceID: db.DefaultWorkspaceID, CaptainID: fx.bot.ID, Title: title + " " + fx.sfx,
			Steps: []db.FlowStepInput{{Key: "a", Title: "A", IssueID: iss.ID, Status: "in_progress"}}})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = fx.store.DeleteFlow(context.Background(), f.ID) })
		return iss, f
	}
	// Finished while no reconciler ran (a raw write with its close event): the boot sweep finds it.
	bootIss, boot := mk("Boot", protocol.IssueStatusInProgress)
	if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE issues SET status = 'done' WHERE id = $1`, bootIss.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.Pool().Exec(fx.ctx, `INSERT INTO issue_events (id, issue_id, workspace_id, kind, actor_kind, from_value, to_value, created_at)
		VALUES ($1, $2, $3, 'status_changed', 'user', 'in_progress', 'done', NOW() + interval '1 second')`, uuid.NewString(), bootIss.ID, db.DefaultWorkspaceID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(fx.ctx)
	stopped := make(chan struct{})
	go func() { fx.srv.RunFlowReconciler(ctx); close(stopped) }()
	waitState := func(id string, want protocol.FlowState) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if st, _ := fx.flowState(id); st == want {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		st, _ := fx.flowState(id)
		t.Fatalf("flow %s = %s, want %s", id, st, want)
	}
	waitState(boot.ID, protocol.FlowStateDone)

	// A write marks its flow; the reconciler wakes and settles it.
	liveIss, live := mk("Live", protocol.IssueStatusInProgress)
	if err := fx.setIssue(fx.botCx, liveIss.ID, protocol.IssueStatusDone); err != nil {
		t.Fatal(err)
	}
	waitState(live.ID, protocol.FlowStateDone)

	// A busy flow is retried once its lock clears.
	busyIss, busy := mk("Busy", protocol.IssueStatusInProgress)
	tx, err := fx.store.Pool().Begin(fx.ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(fx.ctx, `SELECT 1 FROM flows WHERE id = $1 FOR UPDATE`, busy.ID); err != nil {
		t.Fatal(err)
	}
	if err := fx.setIssue(fx.botCx, busyIss.ID, protocol.IssueStatusDone); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond) // past the 1s lock_timeout: the attempt gave up and re-marked
	if st, _ := fx.flowState(busy.ID); st != protocol.FlowStateActive {
		t.Fatalf("busy flow settled through its lock: %s", st)
	}
	_ = tx.Rollback(fx.ctx)
	waitState(busy.ID, protocol.FlowStateDone)

	cancel()
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("the reconciler did not stop on cancel")
	}
}
