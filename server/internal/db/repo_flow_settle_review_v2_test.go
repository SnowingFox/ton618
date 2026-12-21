package db_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-350 review v2 (TH-2784): decide from event data only, never from timestamps that ordinary
// edits move.

// v2 M1: an issue created already Done has no close event. A captain pin set later is fresh; an
// issue title edit (which moves updated_at) must not make it look stale.
func TestSettleKeepsPinOnIssueCreatedDone(t *testing.T) {
	fx := newFlowSettleFixture(t)
	iss := fx.issue("Born done", protocol.IssueStatusDone)
	f := fx.flow("Born done", []db.FlowStepInput{{Key: "a", Title: "A", IssueID: iss.ID}, {Key: "b", Title: "B", Status: "in_progress"}})
	fx.setStep(fx.botCx, f.ID, "a", db.StepPatch{Status: strp("needs_you")})
	title := "Born done (fixed title)"
	if _, err := fx.store.UpdateIssueFields(fx.botCx, db.DefaultWorkspaceID, iss.ID, db.IssuePatch{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if fx.candidate(f.ID) {
		t.Fatal("a fresh pin on an issue created done is not a candidate")
	}
	if res, err := fx.store.SettleFlow(fx.ctx, f.ID); err != nil || len(res.Unpinned) != 0 {
		t.Fatalf("settle dropped a fresh pin: %+v %v", res, err)
	}
	if _, steps := fx.load(f.ID); steps["a"].Override != protocol.IssueStatusNeedsYou || steps["a"].Status != protocol.IssueStatusNeedsYou {
		t.Fatalf("a = %s / %s, want needs_you kept", steps["a"].Override, steps["a"].Status)
	}
	// A captain pin drawn while the issue was open, then the issue created-done case's twin: a
	// pin older than the issue's creation (the issue was born done afterwards) is stale.
	born := fx.issue("Born done later", protocol.IssueStatusInProgress)
	g := fx.flow("Old pin", []db.FlowStepInput{{Key: "a", Title: "A", IssueID: born.ID, Status: "in_progress"}, {Key: "b", Title: "B", Status: "in_progress"}})
	fx.setIssue(born.ID, protocol.IssueStatusDone)
	if _, steps := fx.load(g.ID); steps["a"].Override != "" {
		t.Fatalf("an old captain pin is still dropped when the issue closes: %q", steps["a"].Override)
	}
}

// v2 M3: a person pinned the step done and reopened the flow; closing the linked issue changes
// nothing the step shows (still done), so it is no progress and the reopen stands. A step that
// really moves (reopened, then finished) still counts.
func TestSettleReopenIgnoresMaskedIssueChanges(t *testing.T) {
	fx := newFlowSettleFixture(t)
	iss := fx.issue("Masked", protocol.IssueStatusInProgress)
	f := fx.flow("Masked", []db.FlowStepInput{{Key: "a", Title: "A", IssueID: iss.ID}})
	fx.setStep(fx.person(), f.ID, "a", db.StepPatch{Status: strp("done")})
	if got, _ := fx.load(f.ID); got.State != protocol.FlowStateDone {
		t.Fatalf("setup: %s", got.State)
	}
	fx.setState(fx.person(), f.ID, "active")
	fx.setStep(fx.person(), f.ID, "a", db.StepPatch{Note: strp("keep it open for now")})
	fx.setIssue(iss.ID, protocol.IssueStatusDone)
	if got, _ := fx.load(f.ID); got.State != protocol.FlowStateActive {
		t.Fatalf("an issue change hidden by a done pin undid the owner's reopen: %s", got.State)
	}
	if fx.candidate(f.ID) {
		t.Fatal("a reopened flow with no step progress is not a candidate")
	}
	// Real progress after a reopen: an unpinned step whose issue reopens then closes again.
	open := fx.issue("Real progress", protocol.IssueStatusDone)
	g := fx.flow("Real progress", []db.FlowStepInput{{Key: "a", Title: "A", IssueID: open.ID}})
	if got, _ := fx.load(g.ID); got.State != protocol.FlowStateDone {
		t.Fatalf("setup 2: %s", got.State)
	}
	fx.setState(fx.person(), g.ID, "active")
	fx.setIssue(open.ID, protocol.IssueStatusInProgress)
	fx.setIssue(open.ID, protocol.IssueStatusDone)
	if got, _ := fx.load(g.ID); got.State != protocol.FlowStateActive || !got.AwaitingClose {
		t.Fatalf("v5 rule: a person-reopened flow is never auto-closed: %s awaitingClose=%v", got.State, got.AwaitingClose)
	}
}

// v2 M6: settling after a committed write never returns an error to the caller, even with a
// short deadline and several locked flows; the skipped flows go to the sweep.
func TestCommittedIssueWriteIgnoresSettleContention(t *testing.T) {
	fx := newFlowSettleFixture(t)
	iss := fx.issue("Contended", protocol.IssueStatusInProgress)
	var flows []string
	for i := 0; i < 3; i++ {
		f := fx.flow(fmt.Sprintf("Contended %d", i), []db.FlowStepInput{{Key: "a", Title: "A", IssueID: iss.ID, Status: "in_progress"}})
		flows = append(flows, f.ID)
	}
	tx, err := fx.store.Pool().Begin(fx.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release := func() { once.Do(func() { _ = tx.Rollback(context.Background()) }) }
	defer release()
	if _, err := tx.Exec(fx.ctx, `SELECT 1 FROM flows WHERE id = ANY($1) FOR UPDATE`, flows); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(fx.botCx, 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	done := protocol.IssueStatusDone
	got, err := fx.store.UpdateIssueFields(ctx, db.DefaultWorkspaceID, iss.ID, db.IssuePatch{Status: &done})
	if err != nil {
		t.Fatalf("a committed write returned the settle's error: %v", err)
	}
	if got.Status != protocol.IssueStatusDone {
		t.Fatalf("returned status = %s", got.Status)
	}
	if took := time.Since(start); took > 300*time.Millisecond {
		t.Fatalf("the write waited %v on locked flows", took)
	}
	release()
	for _, id := range flows {
		if !fx.candidate(id) {
			t.Fatalf("skipped flow %s is a sweep candidate", id)
		}
	}
}

// v2 L1: the captain's own finished turn never makes a step's crew "quiet".
func TestQuietIgnoresCaptainTurns(t *testing.T) {
	fx := newFlowSettleFixture(t)
	fx.store.SetFlowIdleWindows(db.FlowIdleWindows{Idle: 12 * time.Hour, Quiet: 2 * time.Hour, Ready: time.Hour})
	t.Cleanup(func() { fx.store.SetFlowIdleAfter(12 * time.Hour) })
	crew := fx.thread("Fresh crew", false, fx.bot.ID)
	iss, err := fx.store.CreateIssue(fx.ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "Captain's " + fx.sfx,
		CaptainID: fx.bot.ID, AssignedThreadID: fx.bot.ID, Status: protocol.IssueStatusInProgress})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fx.store.DeleteIssue(context.Background(), db.DefaultWorkspaceID, iss.ID) })
	f := fx.flow("Captain turn", []db.FlowStepInput{{Key: "a", Title: "A", ThreadID: crew.ID, IssueID: iss.ID}})
	if _, err := fx.store.CreateTurn(fx.ctx, protocol.TurnRecord{ID: uuid.NewString(), ThreadID: fx.bot.ID, UserMessage: "go",
		Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted}); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-3 * time.Hour)
	for _, q := range []string{
		`UPDATE flow_steps SET updated_at = $2 WHERE flow_id = $1`,
		`UPDATE issues SET updated_at = $2 WHERE id = (SELECT issue_id FROM flow_steps WHERE flow_id = $1)`,
		`UPDATE issue_events SET created_at = $2 WHERE issue_id = (SELECT issue_id FROM flow_steps WHERE flow_id = $1)`,
	} {
		if _, err := fx.store.Pool().Exec(fx.ctx, q, f.ID, old); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE threads SET status = 'idle', last_activity_at = $2 WHERE id = $1`, crew.ID, old); err != nil {
		t.Fatal(err)
	}
	if _, steps := fx.load(f.ID); steps["a"].Idle != nil && steps["a"].Idle.Quiet {
		t.Fatalf("the captain's turn made a crew that never ran quiet: %+v", steps["a"].Idle)
	}
}

// v2 L2: a nudge row an older binary wrote (empty marker) may have failed: unknown delivery is
// never shown as "the captain has been asked". It still spends the window.
func TestLegacyNudgeIsNotShownAsDelivered(t *testing.T) {
	fx := newFlowSettleFixture(t)
	fx.store.SetFlowIdleAfter(12 * time.Hour)
	f := fx.flow("Legacy nudge", []db.FlowStepInput{{Key: "a", Title: "A", Status: "in_progress"}})
	old := time.Now().Add(-14 * time.Hour)
	if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE flow_steps SET updated_at = $2 WHERE flow_id = $1`, f.ID, old); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.Pool().Exec(fx.ctx, `INSERT INTO flow_events (id, flow_id, workspace_id, kind, actor_kind, step_key, from_value, to_value)
		VALUES ($1, $2, $3, 'step_idle', 'system', 'a', '', '')`, uuid.NewString(), f.ID, db.DefaultWorkspaceID); err != nil {
		t.Fatal(err)
	}
	_, steps := fx.load(f.ID)
	if s := steps["a"]; s.Idle == nil || s.Idle.Nudged {
		t.Fatalf("legacy nudge shown as delivered: %+v", s.Idle)
	}
	since := old.Truncate(time.Microsecond)
	if got, err := fx.store.ClaimFlowIdleNudges(fx.ctx, f.ID, []db.FlowIdleClaim{{Key: "a", Since: since}}, time.Time{}, time.Now(), 12*time.Hour); err != nil || len(got) != 0 {
		t.Fatalf("a legacy nudge still spends the window: claimed %v %v", got, err)
	}
}
