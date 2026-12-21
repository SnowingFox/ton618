package db_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-350 review (TH-2784): automation stays conservative. It may only drop a pin that the
// captain or crew set before the linked issue closed, auto-close a flow whose steps are all
// finished with no live work, and nudge. Anything a person did wins.

func (fx *flowSettleFixture) person() context.Context {
	return db.WithIssueActor(fx.ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: db.DefaultUserID, Name: "Owner"})
}

func (fx *flowSettleFixture) setStep(actor context.Context, flowID, key string, p db.StepPatch) {
	fx.t.Helper()
	if err := fx.store.UpdateFlowStep(actor, flowID, key, p, nil, nil); err != nil {
		fx.t.Fatalf("UpdateFlowStep %s: %v", key, err)
	}
	fx.reconcile()
}

func (fx *flowSettleFixture) setState(actor context.Context, flowID, state string) {
	fx.t.Helper()
	if err := fx.store.UpdateFlow(actor, flowID, nil, nil, &state); err != nil {
		fx.t.Fatalf("UpdateFlow: %v", err)
	}
	fx.reconcile()
}

func strp(s string) *string { return &s }

// M1: a pin a person set is never dropped, even when the issue closed long before; a captain pin
// set after the issue closed is a fresh decision and stays too. Only a captain/crew pin older
// than the close goes.
func TestSettleNeverDropsAPersonsPin(t *testing.T) {
	fx := newFlowSettleFixture(t)
	iss := fx.issue("Owner hold", protocol.IssueStatusInProgress)
	other := fx.issue("Captain later", protocol.IssueStatusInProgress)
	f := fx.flow("Holds", []db.FlowStepInput{
		{Key: "held", Title: "Held by owner", IssueID: iss.ID},
		{Key: "later", Title: "Pinned after close", IssueID: other.ID},
		{Key: "open", Title: "Open", Status: "in_progress"},
	})
	fx.setIssue(iss.ID, protocol.IssueStatusDone)
	fx.setIssue(other.ID, protocol.IssueStatusDone)

	// The owner pins needs_you on a step whose issue is already done.
	fx.setStep(fx.person(), f.ID, "held", db.StepPatch{Status: strp("needs_you"), Note: strp("I want to review the copy")})
	// The captain pins in_review after the close: a fresh choice, not a stale one.
	fx.setStep(fx.botCx, f.ID, "later", db.StepPatch{Status: strp("in_review")})
	if res, err := fx.store.SettleFlow(fx.ctx, f.ID); err != nil || len(res.Unpinned) != 0 {
		t.Fatalf("settle dropped a fresh pin: %+v %v", res, err)
	}
	got, steps := fx.load(f.ID)
	if s := steps["held"]; s.Override != protocol.IssueStatusNeedsYou || s.Status != protocol.IssueStatusNeedsYou {
		t.Fatalf("owner pin = %s / %s, want needs_you shown and kept", s.Override, s.Status)
	}
	if s := steps["later"]; s.Override != protocol.IssueStatusInReview || s.Status != protocol.IssueStatusInReview {
		t.Fatalf("captain pin after close = %s / %s, want in_review shown and kept", s.Override, s.Status)
	}
	if got.Complete || got.State != protocol.FlowStateActive {
		t.Fatalf("flow = %s complete=%v", got.State, got.Complete)
	}
	// Closing the open step leaves the flow open: the owner's hold is unfinished work.
	fx.setStep(fx.botCx, f.ID, "open", db.StepPatch{Status: strp("done")})
	if got, _ = fx.load(f.ID); got.State != protocol.FlowStateActive {
		t.Fatalf("flow closed over an owner hold: %s", got.State)
	}
	if evs := fx.events(f.ID, protocol.FlowEventStepUnpinned); len(evs) != 0 {
		t.Fatalf("step_unpinned = %+v", evs)
	}
}

// M2: a crew that runs or waits on the owner (approval, question) is live work: its step is not
// done because its issue closed, and the flow stays open. An idle crew does not block.
func TestSettleKeepsLiveCrewOpen(t *testing.T) {
	fx := newFlowSettleFixture(t)
	for _, status := range []protocol.ThreadStatus{protocol.ThreadStatusRunning, protocol.ThreadStatusAwaitingApproval} {
		crew := fx.thread("Crew "+string(status), false, fx.bot.ID)
		iss := fx.issue("Live "+string(status), protocol.IssueStatusInProgress)
		f := fx.flow("Live "+string(status), []db.FlowStepInput{{Key: "work", Title: "Work", IssueID: iss.ID, ThreadID: crew.ID}})
		if err := fx.store.UpdateThreadStatus(fx.ctx, crew.ID, status); err != nil {
			t.Fatal(err)
		}
		fx.setIssue(iss.ID, protocol.IssueStatusDone)
		got, steps := fx.load(f.ID)
		if got.State != protocol.FlowStateActive || got.Complete {
			t.Fatalf("%s crew: flow = %s complete=%v, want open", status, got.State, got.Complete)
		}
		if s := steps["work"]; s.Status == protocol.IssueStatusDone {
			t.Fatalf("%s crew: step shows done while the crew is live", status)
		}
	}
	// A step the captain already marked done while its crew still runs: the flow stays open.
	runner := fx.thread("Crew still running", false, fx.bot.ID)
	early := fx.flow("Marked done early", []db.FlowStepInput{{Key: "work", Title: "Work", ThreadID: runner.ID}, {Key: "b", Title: "B", Status: "in_progress"}})
	if err := fx.store.UpdateThreadStatus(fx.ctx, runner.ID, protocol.ThreadStatusRunning); err != nil {
		t.Fatal(err)
	}
	fx.setStep(fx.botCx, early.ID, "work", db.StepPatch{Status: strp("done")})
	fx.setStep(fx.botCx, early.ID, "b", db.StepPatch{Status: strp("done")})
	if got, _ := fx.load(early.ID); got.State != protocol.FlowStateActive {
		t.Fatalf("a running crew under a done step: flow = %s, want open", got.State)
	}
	if fx.candidate(early.ID) {
		t.Fatal("a flow with live work is not a sweep candidate")
	}
	// An idle crew with a done issue: finished, the flow closes.
	idle := fx.thread("Crew idle", false, fx.bot.ID)
	iss := fx.issue("Idle crew", protocol.IssueStatusInProgress)
	f := fx.flow("Idle crew", []db.FlowStepInput{{Key: "work", Title: "Work", IssueID: iss.ID, ThreadID: idle.ID}})
	fx.setIssue(iss.ID, protocol.IssueStatusDone)
	if got, _ := fx.load(f.ID); got.State != protocol.FlowStateDone {
		t.Fatalf("idle crew + done issue: flow = %s, want closed", got.State)
	}
	// A pending issue ask on a step's issue is an open decision too.
	asked := fx.issue("Asked", protocol.IssueStatusInProgress)
	g := fx.flow("Asked", []db.FlowStepInput{{Key: "a", Title: "A", IssueID: asked.ID}, {Key: "b", Title: "B", Status: "in_progress"}})
	if _, err := fx.store.CreateIssueAsk(fx.botCx, db.DefaultWorkspaceID, asked.ID, db.CreateIssueAskInput{Question: "Ship?"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE issues SET status = 'done' WHERE id = $1`, asked.ID); err != nil {
		t.Fatal(err)
	}
	fx.setStep(fx.botCx, g.ID, "b", db.StepPatch{Status: strp("done")})
	if got, _ := fx.load(g.ID); got.State != protocol.FlowStateActive {
		t.Fatalf("pending ask: flow = %s, want open", got.State)
	}
}

// M3: after a person reopens a finished flow, title and note edits never re-close it; only a step
// that changes status after the reopen (and leaves everything finished) does.
func TestSettleReopenSurvivesMetadataEdits(t *testing.T) {
	fx := newFlowSettleFixture(t)
	iss := fx.issue("Reopen", protocol.IssueStatusInProgress)
	f := fx.flow("Reopen", []db.FlowStepInput{{Key: "a", Title: "A", IssueID: iss.ID}, {Key: "b", Title: "B", Status: "in_progress"}})
	fx.setIssue(iss.ID, protocol.IssueStatusDone)
	fx.setStep(fx.botCx, f.ID, "b", db.StepPatch{Status: strp("done")})
	if got, _ := fx.load(f.ID); got.State != protocol.FlowStateDone {
		t.Fatalf("setup: %s", got.State)
	}
	fx.setState(fx.person(), f.ID, "active")
	title := "Reopen (renamed)"
	if _, err := fx.store.UpdateIssueFields(fx.botCx, db.DefaultWorkspaceID, iss.ID, db.IssuePatch{Title: &title}); err != nil {
		t.Fatal(err)
	}
	if res, err := fx.store.SettleFlow(fx.ctx, f.ID); err != nil || res.Closed {
		t.Fatalf("an issue title edit re-closed a reopened flow: %+v %v", res, err)
	}
	fx.setStep(fx.botCx, f.ID, "b", db.StepPatch{Note: strp("note only"), Title: strp("B renamed")})
	if got, _ := fx.load(f.ID); got.State != protocol.FlowStateActive {
		t.Fatalf("a note/title edit re-closed a reopened flow: %s", got.State)
	}
	// v5 rule: even a real transition after a person's reopen never re-closes it; it waits for a
	// person (awaiting close).
	fx.setStep(fx.botCx, f.ID, "b", db.StepPatch{Status: strp("in_progress")})
	fx.setStep(fx.botCx, f.ID, "b", db.StepPatch{Status: strp("done")})
	if got, _ := fx.load(f.ID); got.State != protocol.FlowStateActive || !got.AwaitingClose {
		t.Fatalf("finished again after a person's reopen: %s awaitingClose=%v, want open, awaiting close", got.State, got.AwaitingClose)
	}
}

// M4: work that comes back reopens a flow automation closed: an issue reopened through the
// ordinary writer, a raw write caught by the sweep, and the #305 tracker restore. A flow a person
// closed stays closed.
func TestSettleReopensAutoClosedFlowWhenWorkReturns(t *testing.T) {
	fx := newFlowSettleFixture(t)
	iss := fx.issue("Comes back", protocol.IssueStatusInProgress)
	f := fx.flow("Comes back", []db.FlowStepInput{{Key: "a", Title: "A", IssueID: iss.ID}})
	fx.setIssue(iss.ID, protocol.IssueStatusDone)
	if got, _ := fx.load(f.ID); got.State != protocol.FlowStateDone {
		t.Fatalf("setup: %s", got.State)
	}
	fx.setIssue(iss.ID, protocol.IssueStatusInProgress)
	if got, _ := fx.load(f.ID); got.State != protocol.FlowStateActive {
		t.Fatalf("reopened issue: flow = %s, want active", got.State)
	}
	// A raw write (an older writer): the sweep's candidates include the auto-closed flow.
	fx.setIssue(iss.ID, protocol.IssueStatusDone)
	if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE issues SET status = 'todo' WHERE id = $1`, iss.ID); err != nil {
		t.Fatal(err)
	}
	if !fx.candidate(f.ID) {
		t.Fatal("an auto-closed flow with open work is a sweep candidate")
	}
	if res, err := fx.store.SettleFlow(fx.ctx, f.ID); err != nil || !res.Reopened {
		t.Fatalf("settle = %+v %v, want reopened", res, err)
	}
	// A flow a person closed is not a candidate and never reopens.
	mine := fx.flow("Closed by hand", []db.FlowStepInput{{Key: "a", Title: "A", Status: "in_progress"}})
	fx.setState(fx.person(), mine.ID, "done")
	if fx.candidate(mine.ID) {
		t.Fatal("a person's close is not a candidate")
	}
}

func TestSettleFollowsWorkstreamTrackerRestore(t *testing.T) {
	fx := newFlowSettleFixture(t)
	room, issue := newTrackedWorkstream(t, fx.store, "Settle room "+fx.sfx)
	startTurn(t, fx.store, room.ID)
	syncWorkstream(t, fx.store, room.ID)
	f := fx.flow("Workstream", []db.FlowStepInput{{Key: "room", Title: "Room", IssueID: issue.ID}})
	archived, err := fx.store.GetThread(fx.ctx, room.ID)
	if err != nil {
		t.Fatal(err)
	}
	archived.Archived, archived.Status = true, protocol.ThreadStatusArchived
	if _, err := fx.store.UpdateThread(fx.ctx, archived); err != nil {
		t.Fatal(err)
	}
	syncWorkstream(t, fx.store, room.ID)
	if got, _ := fx.load(f.ID); got.State != protocol.FlowStateDone {
		t.Fatalf("archived room: flow = %s, want closed", got.State)
	}
	archived.Archived, archived.Status = false, protocol.ThreadStatusIdle
	if _, err := fx.store.UpdateThread(fx.ctx, archived); err != nil {
		t.Fatal(err)
	}
	syncWorkstream(t, fx.store, room.ID)
	if got, _ := fx.load(f.ID); got.State != protocol.FlowStateActive {
		t.Fatalf("restored room: flow = %s, want reopened", got.State)
	}
}

func (fx *flowSettleFixture) candidate(id string) bool {
	fx.t.Helper()
	var after string
	for {
		ids, next, err := fx.store.ListUnsettledFlowIDs(fx.ctx, after, 200)
		if err != nil {
			fx.t.Fatal(err)
		}
		for _, got := range ids {
			if got == id {
				return true
			}
		}
		if next == "" {
			return false
		}
		after = next
	}
}

// M5: protected flows (pending proposal, open outcome plan, a person's reopen, live crew) never
// enter the candidate list, so they cannot crowd out an older eligible flow.
func TestUnsettledCandidatesSkipProtectedFlows(t *testing.T) {
	fx := newFlowSettleFixture(t)
	finished := []db.FlowStepInput{{Key: "a", Title: "A", Status: "in_progress"}}
	older := fx.flow("Older eligible", finished)
	if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE flow_steps SET status_override = 'done' WHERE flow_id = $1`, older.ID); err != nil {
		t.Fatal(err)
	}
	var protected []string
	for i := 0; i < 5; i++ {
		p := fx.flow("Protected", finished)
		if _, err := fx.store.CreateFlowProposal(fx.botCx, p.ID, protocol.CreateFlowProposalRequest{Kind: "other", Summary: "more"}); err != nil {
			t.Fatal(err)
		}
		if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE flow_steps SET status_override = 'done' WHERE flow_id = $1`, p.ID); err != nil {
			t.Fatal(err)
		}
		protected = append(protected, p.ID)
	}
	if !fx.candidate(older.ID) {
		t.Fatal("the older eligible flow is a candidate")
	}
	for _, id := range protected {
		if fx.candidate(id) {
			t.Fatalf("protected flow %s is a candidate", id)
		}
	}
	// Paging advances: with two eligible flows, a page of one returns a cursor past its last row.
	second := fx.flow("Second eligible", finished)
	if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE flow_steps SET status_override = 'done' WHERE flow_id = $1`, second.ID); err != nil {
		t.Fatal(err)
	}
	ids, next, err := fx.store.ListUnsettledFlowIDs(fx.ctx, "", 1)
	if err != nil || len(ids) != 1 || next == "" {
		t.Fatalf("page of one = %v next=%q %v", ids, next, err)
	}
	more, _, err := fx.store.ListUnsettledFlowIDs(fx.ctx, next, 1)
	if err != nil || (len(more) == 1 && more[0] == ids[0]) {
		t.Fatalf("second page repeats the first: %v %v", more, err)
	}
}

// M6: settling after a committed write gives up when the flow row stays locked, so a slow flow
// never turns the committed write into an error or keeps it waiting past a short bound.
func TestSettleAfterWriteDoesNotWaitOnALockedFlow(t *testing.T) {
	fx := newFlowSettleFixture(t)
	iss := fx.issue("Locked", protocol.IssueStatusInProgress)
	f := fx.flow("Locked", []db.FlowStepInput{{Key: "a", Title: "A", IssueID: iss.ID, Status: "in_progress"}})
	tx, err := fx.store.Pool().Begin(fx.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	release := func() { once.Do(func() { _ = tx.Rollback(context.Background()) }) }
	defer release()
	if _, err := tx.Exec(fx.ctx, `SELECT 1 FROM flows WHERE id = $1 FOR UPDATE`, f.ID); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(fx.botCx, 3*time.Second)
	defer cancel()
	start := time.Now()
	done := protocol.IssueStatusDone
	if _, err := fx.store.UpdateIssueFields(ctx, db.DefaultWorkspaceID, iss.ID, db.IssuePatch{Status: &done}); err != nil {
		t.Fatalf("a committed issue write must not fail because its flow is locked: %v", err)
	}
	if took := time.Since(start); took > 2500*time.Millisecond {
		t.Fatalf("issue write waited %v on the flow lock", took)
	}
	release()
	// The sweep catches it up later.
	if !fx.candidate(f.ID) {
		t.Fatal("the skipped flow is still a sweep candidate")
	}
	if res, err := fx.store.SettleFlow(fx.ctx, f.ID); err != nil || len(res.Unpinned) != 1 {
		t.Fatalf("catch-up settle = %+v %v", res, err)
	}
}

// L1: a crew that has never finished a turn is not "quiet" (it may not have started).
func TestQuietNeedsACompletedTurn(t *testing.T) {
	fx := newFlowSettleFixture(t)
	fx.store.SetFlowIdleWindows(db.FlowIdleWindows{Idle: 12 * time.Hour, Quiet: 2 * time.Hour, Ready: time.Hour})
	t.Cleanup(func() { fx.store.SetFlowIdleAfter(12 * time.Hour) })
	fresh := fx.thread("Fresh crew", false, fx.bot.ID)
	worked := fx.thread("Worked crew", false, fx.bot.ID)
	if _, err := fx.store.CreateTurn(fx.ctx, protocol.TurnRecord{ID: uuid.NewString(), ThreadID: worked.ID, UserMessage: "go",
		Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted}); err != nil {
		t.Fatal(err)
	}
	f := fx.flow("Quiet", []db.FlowStepInput{{Key: "fresh", Title: "Fresh", ThreadID: fresh.ID}, {Key: "worked", Title: "Worked", ThreadID: worked.ID}})
	old := time.Now().Add(-3 * time.Hour)
	if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE flow_steps SET updated_at = $2 WHERE flow_id = $1`, f.ID, old); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.Pool().Exec(fx.ctx, `UPDATE threads SET status = 'idle', last_activity_at = $2 WHERE id = ANY($1)`, []string{fresh.ID, worked.ID}, old); err != nil {
		t.Fatal(err)
	}
	_, steps := fx.load(f.ID)
	if s := steps["fresh"]; s.Idle != nil {
		t.Fatalf("a crew with no finished turn is not quiet: %+v", s.Idle)
	}
	if s := steps["worked"]; s.Idle == nil || !s.Idle.Quiet {
		t.Fatalf("a crew that finished a turn is quiet: %+v", s.Idle)
	}
}
