package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestOutcomesProposalBudgetAndAuth walks one outcome through its life on a multi-user server:
// the captain (its turn token) proposes, measures, plans and asks for budget; the owner tracks
// and approves; a workspace viewer reads but can't decide; crew spend pauses it at the budget.
func TestOutcomesProposalBudgetAndAuth(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	captain := f.thread("workspace", true) // creator owns it, editor may edit, viewer may read
	crew, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, CreatedByUserID: f.creator.ID, Visibility: "workspace",
		Title: "Cache deps", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: captain.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, f.teamWS.ID, f.creator.ID, captain.ID, "tu-oc-"+randomHex(3), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	crewTok, err := f.authn.IssueTurnTokenForUser(ctx, f.teamWS.ID, f.creator.ID, crew.ID, "tu-ocrew-"+randomHex(3), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	ws := f.teamWS.ID
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode outcome: %v (%s)", err, raw)
		}
		return o
	}

	// 1. The captain proposes (its turn token; the captain comes from the token's thread).
	baseline, target := 7.9, 5.0
	rec := f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "PR required-CI p90", Unit: "min", Direction: "lower", Baseline: &baseline, Target: &target,
		Cadence: "daily", BudgetOneTimeUSD: 240, BudgetRecurringUSD: 8, BudgetRecurringPeriod: "monthly",
		Title: "Keep required CI under 5 minutes", Status: "scoping", // agents can't skip the card
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("propose: %d %s", rec.Code, rec.Body)
	}
	o := decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeProposed || o.CaptainID != captain.ID || o.Code == "" || o.Budget.Approved {
		t.Fatalf("proposal = %+v", o)
	}
	if o.CreatedByKind != protocol.IssueActorBot {
		t.Fatalf("created by %q, want bot", o.CreatedByKind)
	}

	// Crew of the captain may read it but not change it.
	if rec := f.do(crewTok, ws, "GET", "/api/outcomes/"+o.Code, nil); rec.Code != http.StatusOK {
		t.Fatalf("crew read: %d", rec.Code)
	}
	v := 7.8
	if rec := f.do(crewTok, ws, "POST", "/api/outcomes/"+o.ID+"/readings", protocol.RecordOutcomeReadingRequest{Value: &v}); rec.Code != http.StatusForbidden {
		t.Fatalf("crew measure: %d, want 403", rec.Code)
	}
	// Turn tokens never decide.
	if rec := f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/track", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("captain track: %d, want 403", rec.Code)
	}
	// A viewer (workspace member, not an editor) can read but can't track.
	if rec := f.do(f.viewerTok, ws, "GET", "/api/outcomes?captainId="+captain.ID, nil); rec.Code != http.StatusOK {
		t.Fatalf("viewer list: %d", rec.Code)
	}
	if rec := f.do(f.viewerTok, ws, "POST", "/api/outcomes/"+o.ID+"/track", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer track: %d, want 403", rec.Code)
	}
	// Another workspace doesn't see it.
	if rec := f.do(f.outsideTok, f.otherWS.ID, "GET", "/api/outcomes/"+o.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("outsider read: %d, want 404", rec.Code)
	}

	// 2. The editor clicks Track goal: scoping, approved by, spend starts, baseline is a reading.
	rec = f.do(f.editorTok, ws, "POST", "/api/outcomes/"+o.ID+"/track", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("track: %d %s", rec.Code, rec.Body)
	}
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeScoping || o.ApprovedByName != "Editor" || !o.CanManage {
		t.Fatalf("tracked = status %s approved by %q canManage %v", o.Status, o.ApprovedByName, o.CanManage)
	}
	// A captain may own more than one open outcome at a time (TON-336).
	recOther := f.do(f.creatorTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{CaptainID: captain.ID, Metric: "Other", Status: "scoping"})
	if recOther.Code != http.StatusCreated {
		t.Fatalf("second open outcome: %d %s, want 201", recOther.Code, recOther.Body)
	}
	otherOutcome := decode(recOther.Body.Bytes())
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+otherOutcome.ID+"/stop", nil)

	// 3. Before approval the captain measures and plans, but its plan's crew are refused.
	for _, val := range []float64{7.6, 7.1} {
		val := val
		if rec := f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/readings", protocol.RecordOutcomeReadingRequest{Value: &val, Note: "gh api"}); rec.Code != http.StatusCreated {
			t.Fatalf("measure: %d %s", rec.Code, rec.Body)
		}
	}
	rec = f.do(capTok, ws, "PUT", "/api/outcomes/"+o.ID+"/tasks", protocol.SetOutcomeTasksRequest{Tasks: []protocol.OutcomeTask{
		{Key: "cache-deps", Title: "Cache dependencies", Effect: "-1.5 min", CostUSD: 60},
		{Key: "drop-checks", Title: "Drop redundant required checks", Effect: "-0.8 min", CostUSD: 40},
	}})
	if rec.Code != http.StatusOK {
		t.Fatalf("set tasks: %d %s", rec.Code, rec.Body)
	}
	o = decode(rec.Body.Bytes())
	if len(o.Tasks) != 2 || o.Tasks[0].Effect != "-1.5 min" || o.Tasks[1].CostUSD != 40 {
		t.Fatalf("tasks = %+v", o.Tasks)
	}
	st, err := f.store.GetOutcome(ctx, ws, o.ID)
	if err != nil || st.FlowID == "" {
		t.Fatalf("plan flow: %v %q", err, st.FlowID)
	}
	plan, err := f.store.GetFlow(ctx, ws, st.FlowID)
	if err != nil {
		t.Fatal(err)
	}
	gate, err := f.srv.outcomeCrewGate(ctx, captain.ID, plan.Code, "", "")
	if err != nil || gate == "" {
		t.Fatalf("crew on the plan must wait for the budget (gate=%q err=%v)", gate, err)
	}

	// History: baseline + two readings, oldest first; current and progress follow the last one.
	rec = f.do(f.viewerTok, ws, "GET", "/api/outcomes/"+o.Code, nil)
	var detail protocol.OutcomeDetail
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	if len(detail.Readings) != 3 || detail.Readings[0].Value != 7.9 || detail.Readings[2].Value != 7.1 {
		t.Fatalf("readings = %+v", detail.Readings)
	}
	if detail.Outcome.Current == nil || *detail.Outcome.Current != 7.1 || detail.Outcome.Progress == nil {
		t.Fatalf("current/progress = %v %v", detail.Outcome.Current, detail.Outcome.Progress)
	}
	if detail.Outcome.CanManage {
		t.Fatal("a viewer can't manage")
	}

	// 4. Budget request → awaiting approval; a first decline goes back to scoping.
	rec = f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{OneTimeUSD: 240, RecurringUSD: 8, RecurringPeriod: "monthly", Reason: "two plan tasks"})
	if rec.Code != http.StatusOK {
		t.Fatalf("budget request: %d %s", rec.Code, rec.Body)
	}
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeAwaitingApproval || o.Budget.PendingRequest == nil || o.Budget.PendingRequest.OneTimeUSD != 240 {
		t.Fatalf("after request = %s %+v", o.Status, o.Budget.PendingRequest)
	}
	if rec := f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: true}); rec.Code != http.StatusForbidden {
		t.Fatalf("captain approves own budget: %d, want 403", rec.Code)
	}
	if rec := f.do(f.viewerTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: true}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer approves: %d, want 403", rec.Code)
	}
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: false})
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeScoping || o.Budget.PendingRequest != nil || o.Budget.Approved {
		t.Fatalf("after decline = %s %+v", o.Status, o.Budget)
	}
	// Asked again; a workspace admin (not the captain's editor) approves less than asked.
	_ = f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{OneTimeUSD: 240})
	less := 100.0
	rec = f.do(f.adminTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: true, OneTimeUSD: &less})
	if rec.Code != http.StatusOK {
		t.Fatalf("admin approve: %d %s", rec.Code, rec.Body)
	}
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeRunning || !o.Budget.Approved || o.Budget.TotalUSD != 100 {
		t.Fatalf("approved = %s %+v", o.Status, o.Budget)
	}
	if msg, err := f.srv.outcomeCrewGate(ctx, captain.ID, plan.Code, "", ""); err != nil || msg != "" {
		t.Fatalf("approved: the plan's crew may start (msg=%q err=%v)", msg, err)
	}

	// 5. Crew spend crosses the budget → paused, a budget request card, needs the owner.
	if err := f.store.LinkOutcome(ctx, o.ID, crew.ID, "", "started", false); err != nil {
		t.Fatal(err)
	}
	turnRec, err := f.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: crew.ID, UserMessage: "go", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.InsertTurnUsage(ctx, protocol.TurnUsage{TurnID: turnRec.ID, ThreadID: crew.ID, InputTokens: 10, OutputTokens: 10, CostUSD: 101.5}); err != nil {
		t.Fatal(err)
	}
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	f.srv.applyOutcomeBudget(ctx, st)
	rec = f.do(f.editorTok, ws, "GET", "/api/outcomes/"+o.ID, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &detail)
	o = detail.Outcome
	if o.Status != protocol.OutcomePausedBudget || o.Budget.LeftUSD != 0 || o.Budget.SpentUSD != 101.5 || o.Budget.PendingRequest == nil {
		t.Fatalf("after overspend = %s %+v", o.Status, o.Budget)
	}
	var crewLink *protocol.OutcomeLink
	for i := range o.Links {
		if o.Links[i].ID == crew.ID {
			crewLink = &o.Links[i]
		}
	}
	if crewLink == nil || crewLink.CostUSD != 101.5 {
		t.Fatalf("crew link = %+v", crewLink)
	}
	if msg, err := f.srv.outcomeCrewGate(ctx, captain.ID, plan.Code, "", ""); err != nil || msg == "" {
		t.Fatalf("paused: the plan's crew must wait (msg=%q err=%v)", msg, err)
	}
	// The editor approves more: running again.
	rec = f.do(f.editorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: true})
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeRunning || o.Budget.LeftUSD <= 0 {
		t.Fatalf("after top-up = %s %+v", o.Status, o.Budget)
	}

	// 6. Target met → monitoring continues; the captain proposes completing; the owner confirms.
	met := 4.8
	_ = f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/readings", protocol.RecordOutcomeReadingRequest{Value: &met})
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	if st.Outcome.Status != protocol.OutcomeMetMonitoring {
		t.Fatalf("met status = %s", st.Outcome.Status)
	}
	rec = f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/complete", protocol.CompleteOutcomeRequest{Summary: "p90 4.8 min for 7 days", Evidence: []string{"https://ci.example/run/1"}})
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeMetMonitoring || o.PendingCompletion == nil {
		t.Fatalf("captain completion should be a proposal: %s %+v", o.Status, o.PendingCompletion)
	}
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/complete", protocol.CompleteOutcomeRequest{Summary: o.PendingCompletion.Summary})
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeCompleted || o.Report == nil || o.ClosedAt == "" {
		t.Fatalf("completed = %s %+v", o.Status, o.Report)
	}
	// Closed history is read-only.
	if rec := f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/readings", protocol.RecordOutcomeReadingRequest{Value: &met}); rec.Code != http.StatusConflict {
		t.Fatalf("reading on closed: %d, want 409", rec.Code)
	}
	events, _ := f.store.ListOutcomeEvents(ctx, o.ID)
	kinds := map[string]bool{}
	for _, e := range events {
		kinds[e.Kind] = true
	}
	for _, k := range []string{"proposed", "tracked", "reading", "tasks_set", "budget_requested", "budget_rejected", "budget_approved", "paused", "met", "complete_requested", "completed"} {
		if !kinds[k] {
			t.Errorf("missing %q event (have %v)", k, kinds)
		}
	}
}

// TestOutcomeDismissAndStop: a dismissed proposal and a stopped outcome are closed; stop keeps
// the readings; only managers delete.
func TestOutcomeDismissAndStop(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	captain := f.thread("workspace", true)
	ws := f.teamWS.ID
	rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{CaptainID: captain.ID, Metric: "Flaky tests", Unit: "tests"})
	var o protocol.Outcome
	_ = json.Unmarshal(rec.Body.Bytes(), &o)
	if o.Status != protocol.OutcomeProposed {
		t.Fatalf("people create proposals by default: %s", o.Status)
	}
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/dismiss", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &o)
	if o.Status != protocol.OutcomeDismissed {
		t.Fatalf("dismissed = %s", o.Status)
	}
	// Tracked right away (people may), measured, stopped: history stays.
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{CaptainID: captain.ID, Metric: "Open bugs", Status: "scoping"})
	_ = json.Unmarshal(rec.Body.Bytes(), &o)
	v := 148.0
	ctxActor := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, Name: "t"})
	if _, err := f.store.RecordOutcomeReading(ctxActor, o.ID, v, "", "", time.Now()); err != nil {
		t.Fatal(err)
	}
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/stop", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &o)
	if o.Status != protocol.OutcomeStopped || len(o.Readings) != 1 {
		t.Fatalf("stopped = %s readings %d", o.Status, len(o.Readings))
	}
	// The board hides dismissed ones; "Started by you" filters by creator.
	rec = f.do(f.creatorTok, ws, "GET", "/api/outcomes?startedBy=mine", nil)
	var list []protocol.Outcome
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list) != 1 || list[0].ID != o.ID {
		t.Fatalf("started by me = %d", len(list))
	}
	rec = f.do(f.viewerTok, ws, "GET", "/api/outcomes?startedBy=mine", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &list)
	if len(list) != 0 {
		t.Fatalf("viewer started none, got %d", len(list))
	}
	if rec := f.do(f.viewerTok, ws, "DELETE", "/api/outcomes/"+o.ID, nil); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer delete: %d", rec.Code)
	}
	if rec := f.do(f.creatorTok, ws, "DELETE", "/api/outcomes/"+o.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	_ = auth.Principal{}
}

// TestOutcomeEventScopedToCaptain (TON-169 review #11): an outcome event of a private captain
// reaches only its creator and editors; with no audience (or no captain) nothing is sent, never
// the whole workspace.
func TestOutcomeEventScopedToCaptain(t *testing.T) {
	f := newSharingFixture(t)
	private := f.thread("private", true) // creator + editor
	public := f.thread("workspace", true)
	ownerless, err := f.store.CreateThread(f.ctx, protocol.Thread{
		WorkspaceID: f.teamWS.ID, TargetID: "tgt-" + f.teamWS.ID, Visibility: "private", IsCaptain: true,
		CreatedByUserID: "", Title: "ownerless", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = ownerless

	ev, ok := f.srv.outcomeEvent(f.ctx, "outcome.updated", protocol.Outcome{ID: "o1", WorkspaceID: f.teamWS.ID, CaptainID: private.ID})
	if !ok || len(ev.OnlyUserIDs) == 0 {
		t.Fatalf("private captain: ok=%v audience=%v", ok, ev.OnlyUserIDs)
	}
	for _, uid := range ev.OnlyUserIDs {
		if uid != f.creator.ID && uid != f.editor.ID {
			t.Fatalf("private outcome reached %s", uid)
		}
	}
	ev, ok = f.srv.outcomeEvent(f.ctx, "outcome.updated", protocol.Outcome{ID: "o2", WorkspaceID: f.teamWS.ID, CaptainID: public.ID})
	if !ok || ev.OnlyUserIDs != nil {
		t.Fatalf("workspace captain: ok=%v audience=%v (want workspace-wide)", ok, ev.OnlyUserIDs)
	}
	// A captain that can't be loaded: nothing is sent (no workspace-wide fallback).
	if _, ok := f.srv.outcomeEvent(f.ctx, "outcome.updated", protocol.Outcome{ID: "o3", WorkspaceID: f.teamWS.ID, CaptainID: "missing"}); ok {
		t.Fatal("unknown captain must not broadcast")
	}
	// A deleted event carries no outcome body.
	ev, _ = f.srv.outcomeEvent(f.ctx, "outcome.deleted", protocol.Outcome{ID: "o1", WorkspaceID: f.teamWS.ID, CaptainID: private.ID})
	if ev.Outcome != nil {
		t.Fatal("deleted event must not carry the outcome")
	}
}

// TestOutcomeCrewGateLocalCaptain (TON-169 review #8): a local captain (the `ton` CLI on the
// server's computer: local owner + acting-thread header) can't start crew on its outcome's plan
// before the budget is approved, like a turn token can't.
func TestOutcomeCrewGateLocalCaptain(t *testing.T) {
	store := openAPITestDB(t)
	cfg := config.Load()
	cfg.AuthMode = "local"
	srv := NewServer(Dependencies{Config: cfg, DB: store})
	router := srv.Router()
	ctx := context.Background()
	captain, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "gate-cap " + uuid.NewString()[:6],
		Harness: protocol.HarnessClaudeCode, IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), captain.ID) })
	do := func(method, path, acting string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.RemoteAddr = "127.0.0.1:5555"
		req.Header.Set("Content-Type", "application/json")
		if acting != "" {
			req.Header.Set(ActingThreadHeader, acting)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	rec := do("POST", "/api/outcomes", "", protocol.CreateOutcomeRequest{CaptainID: captain.ID, Metric: "Gate metric", Status: "scoping"})
	var o protocol.Outcome
	_ = json.Unmarshal(rec.Body.Bytes(), &o)
	if o.Status != protocol.OutcomeScoping {
		t.Fatalf("tracked = %s %s", o.Status, rec.Body)
	}
	t.Cleanup(func() { _ = store.DeleteOutcome(context.Background(), o.ID) })
	rec = do("PUT", "/api/outcomes/"+o.ID+"/tasks", captain.ID, protocol.SetOutcomeTasksRequest{Tasks: []protocol.OutcomeTask{{Title: "Cache deps"}}})
	if rec.Code != http.StatusOK {
		t.Fatalf("tasks: %d %s", rec.Code, rec.Body)
	}
	st, _ := store.GetOutcome(ctx, db.DefaultWorkspaceID, o.ID)
	plan, _ := store.GetFlow(ctx, db.DefaultWorkspaceID, st.FlowID)
	rec = do("POST", "/api/threads", captain.ID, map[string]any{
		"title": "crew", "captainId": captain.ID, "flowId": plan.Code, "flowStep": "cache-deps", "targetId": db.DefaultLocalTargetID,
	})
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "outcome_budget_needed") {
		t.Fatalf("local captain crew before approval: %d %s", rec.Code, rec.Body)
	}
}

// TestOutcomeTasksNormalizedAndValidated (TON-169 review #6, #14): keys are stored the way flow
// steps are, so effects and costs line up; a bad cost is refused before any write.
func TestOutcomeTasksNormalizedAndValidated(t *testing.T) {
	steps, _, err := normalizeOutcomeTasks([]protocol.OutcomeTask{
		{Key: "Cache Deps!", Title: "Cache dependencies", CostUSD: 60},
		{Title: "Drop redundant checks"},
	})
	if err != nil || steps[0].Key != "cache-deps" || steps[1].Key != "drop-redundant-checks" {
		t.Fatalf("keys = %+v err %v", steps, err)
	}
	if _, _, err := normalizeOutcomeTasks([]protocol.OutcomeTask{{Title: "A", CostUSD: -1}}); err == nil {
		t.Fatal("negative cost must be refused")
	}
	if _, _, err := normalizeOutcomeTasks([]protocol.OutcomeTask{{Key: "x", Title: "A"}, {Key: "X", Title: "B"}}); err == nil {
		t.Fatal("duplicate keys after normalizing must be refused")
	}
}

// TestOutcomeReviewLogic covers review findings #1 (a manual pause never auto-resumes), #7
// (a backfilled reading doesn't flip met / missed), #10 (concurrent pauses write once and keep the
// captain's own budget request) and #3 (the newest events come back, not the oldest).
func TestOutcomeReviewLogic(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	crew, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: "tgt-" + ws, CreatedByUserID: f.creator.ID, Visibility: "workspace",
		Title: "crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: captain.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	target := 5.0
	rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{CaptainID: captain.ID, Metric: "CI p90", Unit: "min", Direction: "lower", Target: &target, Status: "scoping"})
	var o protocol.Outcome
	_ = json.Unmarshal(rec.Body.Bytes(), &o)
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{OneTimeUSD: 50})
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: true})
	_ = json.Unmarshal(rec.Body.Bytes(), &o)
	if o.Status != protocol.OutcomeRunning {
		t.Fatalf("running = %s", o.Status)
	}

	// #1: the owner pauses; the watcher sees money left and must NOT resume it.
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/pause", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &o)
	if o.Status != protocol.OutcomePaused {
		t.Fatalf("manual pause status = %s, want paused", o.Status)
	}
	st, _ := f.store.GetOutcome(ctx, ws, o.ID)
	f.srv.applyOutcomeBudget(ctx, st)
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	if st.Outcome.Status != protocol.OutcomePaused {
		t.Fatalf("watcher resumed a manual pause: %s", st.Outcome.Status)
	}
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/resume", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &o)
	if o.Status != protocol.OutcomeRunning {
		t.Fatalf("resume = %s", o.Status)
	}

	// #7: a current reading meets the target; a backfilled old reading above it doesn't flip back.
	now := 4.8
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/readings", protocol.RecordOutcomeReadingRequest{Value: &now})
	old := 7.5
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/readings", protocol.RecordOutcomeReadingRequest{Value: &old, MeasuredAt: time.Now().Add(-72 * time.Hour).UTC().Format(time.RFC3339)})
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	if st.Outcome.Status != protocol.OutcomeMetMonitoring || st.Outcome.Current == nil || *st.Outcome.Current != 4.8 {
		t.Fatalf("after backfill: status %s current %v (want met_monitoring, 4.8)", st.Outcome.Status, st.Outcome.Current)
	}

	// #10: the captain asked for more itself; the budget runs out; two watchers race.
	_ = f.store.LinkOutcome(ctx, o.ID, crew.ID, "", "started", false)
	tr, _ := f.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: crew.ID, UserMessage: "go", Harness: protocol.HarnessClaudeCode})
	_, _ = f.store.InsertTurnUsage(ctx, protocol.TurnUsage{TurnID: tr.ID, ThreadID: crew.ID, InputTokens: 1, OutputTokens: 1, CostUSD: 60})
	capCtx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorBot, ID: captain.ID, Name: "cap"})
	if _, err := f.store.CreateOutcomeRequest(capCtx, o.ID, "budget", map[string]any{"oneTimeUsd": 120.0, "reason": "two more passes"}, captain.ID, "", nil); err != nil {
		t.Fatal(err)
	}
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	done := make(chan struct{}, 2)
	for i := 0; i < 2; i++ {
		go func() { f.srv.applyOutcomeBudget(ctx, st); done <- struct{}{} }()
	}
	<-done
	<-done
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	if st.Outcome.Status != protocol.OutcomePausedBudget {
		t.Fatalf("after overspend = %s", st.Outcome.Status)
	}
	if req := st.Outcome.Budget.PendingRequest; req == nil || req.OneTimeUSD != 120 || req.Reason != "two more passes" {
		t.Fatalf("the captain's own request must survive the auto-pause: %+v", req)
	}
	events, _ := f.store.ListOutcomeEvents(ctx, o.ID)
	pauses := 0
	for _, e := range events {
		if e.Kind == "paused" && e.Summary == "Paused: budget used up" {
			pauses++
		}
	}
	if pauses != 1 {
		t.Fatalf("budget pause written %d times, want once", pauses)
	}

	// #3: more events than the cap → the newest come back.
	actor := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorSystem, Name: "t"})
	if _, err := f.store.Pool().Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, created_at)
		SELECT gen_random_uuid()::text, $1, $2, 'filler', NOW() - interval '30 days' + (g * interval '1 second')
		FROM generate_series(1, $3) g`, o.ID, ws, db.MaxOutcomeEvents); err != nil {
		t.Fatal(err)
	}
	_ = f.store.AddOutcomeEvent(actor, o.ID, ws, db.OutcomeEventInput{Kind: "newest"})
	events, _ = f.store.ListOutcomeEvents(ctx, o.ID)
	if len(events) != db.MaxOutcomeEvents || events[len(events)-1].Kind != "newest" {
		t.Fatalf("events: %d, last %q (want the newest kept)", len(events), events[len(events)-1].Kind)
	}
}
