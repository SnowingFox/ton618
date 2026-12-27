package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func dbNewFlow(ws, captainID, title string) db.NewFlow {
	return db.NewFlow{WorkspaceID: ws, CaptainID: captainID, Title: title, Steps: []db.FlowStepInput{{Key: "a", Title: "A"}}}
}

// spend records one priced turn of usd on a thread (counted from now).
func spend(t *testing.T, f *sharingFixture, threadID string, usd float64) {
	t.Helper()
	tr, err := f.store.CreateTurn(f.ctx, protocol.TurnRecord{ThreadID: threadID, UserMessage: "go", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.InsertTurnUsage(f.ctx, protocol.TurnUsage{TurnID: tr.ID, ThreadID: threadID, InputTokens: 10, OutputTokens: 10, CostUSD: usd}); err != nil {
		t.Fatal(err)
	}
}

// TestOutcomeCrewLinksOnlyItsOwn (TON-185): a crew thread counts toward its captain's outcome only
// when it is started on the outcome's plan flow or named with --outcome; any other crew of the
// captain is never linked. Removing a link that brought spend back under the total withdraws the
// automatic "Budget used up" request (a captain-made request is kept) and resumes the outcome.
func TestOutcomeCrewLinksOnlyItsOwn(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	tok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-ocl-"+randomHex(3), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode: %v (%s)", err, raw)
		}
		return o
	}
	base, target := 31.0, 15.0
	o := decode(f.do(tok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Metric: "MR CI p90", Unit: "min", Baseline: &base, Target: &target}).Body.Bytes())
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/track", nil)
	o = decode(f.do(tok, ws, "PUT", "/api/outcomes/"+o.ID+"/tasks", protocol.SetOutcomeTasksRequest{Tasks: []protocol.OutcomeTask{{Key: "cache", Title: "Cache"}}}).Body.Bytes())
	_ = f.do(tok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{OneTimeUSD: 40})
	o = decode(f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: true}).Body.Bytes())
	if o.Status != protocol.OutcomeRunning {
		t.Fatalf("running = %s", o.Status)
	}
	st, _ := f.store.GetOutcome(ctx, ws, o.ID)
	plan, err := f.store.GetFlow(ctx, ws, st.FlowID)
	if err != nil {
		t.Fatal(err)
	}
	other, err := f.store.CreateFlow(ctx, dbNewFlow(ws, captain.ID, "Unrelated request"))
	if err != nil {
		t.Fatal(err)
	}
	crew := func(title string) protocol.Thread {
		t.Helper()
		th, err := f.store.CreateThread(ctx, protocol.Thread{WorkspaceID: ws, TargetID: "tgt-" + ws, CreatedByUserID: f.creator.ID,
			Visibility: "workspace", Title: title, Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: captain.ID})
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	linked := func() map[string]bool {
		t.Helper()
		st, _ := f.store.GetOutcome(ctx, ws, o.ID)
		out := map[string]bool{}
		for _, l := range st.Outcome.Links {
			if l.Kind == "thread" {
				out[l.ID] = true
			}
		}
		return out
	}

	unrelated := crew("Multica Outcomes port")
	f.srv.linkCrewToOutcome(ctx, unrelated, "", "")
	otherFlow := crew("Other request crew")
	f.srv.linkCrewToOutcome(ctx, otherFlow, other.Code, "")
	onPlan := crew("Cache deps")
	f.srv.linkCrewToOutcome(ctx, onPlan, plan.Code, "")
	named := crew("Measure CI")
	f.srv.linkCrewToOutcome(ctx, named, "", "oc-"+o.Code[3:])
	wrongOutcome := crew("Wrong outcome ref")
	f.srv.linkCrewToOutcome(ctx, wrongOutcome, "", "OC-999")

	got := linked()
	for _, th := range []protocol.Thread{unrelated, otherFlow, wrongOutcome} {
		if got[th.ID] {
			t.Errorf("%q must not count toward %s", th.Title, o.Code)
		}
	}
	for _, th := range []protocol.Thread{onPlan, named} {
		if !got[th.ID] {
			t.Errorf("%q should count toward %s (links %v)", th.Title, o.Code, got)
		}
	}

	// (b) Crew linked by hand overspend → paused with an automatic request; unlinking it withdraws
	// that request and resumes.
	if rec := f.do(tok, ws, "POST", "/api/outcomes/"+o.ID+"/links", protocol.LinkOutcomeRequest{Thread: unrelated.ID}); rec.Code != http.StatusOK {
		t.Fatalf("link by hand: %d %s", rec.Code, rec.Body)
	}
	spend(t, f, unrelated.ID, 46.72)
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	f.srv.applyOutcomeBudget(ctx, st)
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	if st.Outcome.Status != protocol.OutcomePausedBudget || st.Outcome.Budget.PendingRequest == nil || !st.Outcome.Budget.PendingRequest.Auto {
		t.Fatalf("overspent = %s %+v", st.Outcome.Status, st.Outcome.Budget.PendingRequest)
	}
	// Captain agent cannot unlink to self-resume (TON-288); only a human manager may unlink.
	if rec := f.do(tok, ws, "POST", "/api/outcomes/"+o.ID+"/links", protocol.LinkOutcomeRequest{Thread: unrelated.ID, Unlink: true}); rec.Code != http.StatusForbidden {
		t.Fatalf("captain unlink: want 403, got %d %s", rec.Code, rec.Body)
	}
	rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/links", protocol.LinkOutcomeRequest{Thread: unrelated.ID, Unlink: true})
	if rec.Code != http.StatusOK {
		t.Fatalf("owner unlink: %d %s", rec.Code, rec.Body)
	}
	o = decode(rec.Body.Bytes())
	if o.Budget.PendingRequest != nil {
		t.Fatalf("stale auto request kept after unlink: %+v", o.Budget.PendingRequest)
	}
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	f.srv.applyOutcomeBudget(ctx, st)
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	if st.Outcome.Status != protocol.OutcomeRunning {
		t.Fatalf("after unlink = %s, want running", st.Outcome.Status)
	}
	events, _ := f.store.ListOutcomeEvents(ctx, o.ID)
	withdrawn := 0
	for _, e := range events {
		if e.Kind == "budget_withdrawn" {
			withdrawn++
		}
	}
	if withdrawn != 1 {
		t.Fatalf("budget_withdrawn events = %d", withdrawn)
	}

	// A captain-made request is never withdrawn, even with spend under the total.
	_ = f.do(tok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{OneTimeUSD: 20, Reason: "runner experiment"})
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	f.srv.applyOutcomeBudget(ctx, st)
	st, _ = f.store.GetOutcome(ctx, ws, o.ID)
	if r := st.Outcome.Budget.PendingRequest; r == nil || r.Auto || r.OneTimeUSD != 20 {
		t.Fatalf("captain request = %+v, must stay", r)
	}
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/stop", nil)
}

// An outcome that has used up its budget stays paused when the thread that spent it is deleted, whoever deletes it.
func TestADeletedThreadGivesNoBudgetBack(t *testing.T) {
	f := newSharingFixture(t)
	ws := f.teamWS.ID
	cli, _, _, err := f.authn.CreateSessionWithKind(f.ctx, ws, f.creator.ID, "test", "cli")
	if err != nil {
		t.Fatal(err)
	}
	for who, tok := range map[string]string{"a person in the app": f.creatorTok, "the command line": cli} {
		captain, crew := f.thread("workspace", true), f.thread("workspace", false)
		base, target := 30.0, 10.0
		var o protocol.Outcome
		rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{CaptainID: captain.ID, Metric: "Latency", Unit: "ms", Baseline: &base, Target: &target, BudgetOneTimeUSD: 40})
		if err := json.Unmarshal(rec.Body.Bytes(), &o); err != nil || rec.Code >= 300 {
			t.Fatalf("outcome: %d %s", rec.Code, rec.Body)
		}
		if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{}); rec.Code != http.StatusOK {
			t.Fatalf("approve: %d %s", rec.Code, rec.Body)
		}
		if err := f.store.LinkOutcome(f.ctx, o.ID, crew.ID, "", "started", false); err != nil {
			t.Fatal(err)
		}
		spend(t, f, crew.ID, 55)
		check := func() protocol.Outcome {
			t.Helper()
			st, err := f.store.GetOutcome(f.ctx, ws, o.ID)
			if err != nil {
				t.Fatal(err)
			}
			f.srv.applyOutcomeBudget(f.ctx, st)
			var out struct{ Outcome protocol.Outcome }
			if err := json.Unmarshal(f.do(f.creatorTok, ws, "GET", "/api/outcomes/"+o.ID, nil).Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			return out.Outcome
		}
		before := check()
		if before.Status != protocol.OutcomePausedBudget || before.Budget.SpentUSD != 55 {
			t.Fatalf("before: %s, spent %v", before.Status, before.Budget.SpentUSD)
		}
		if rec := f.do(tok, ws, "DELETE", "/api/threads/"+crew.ID, nil); rec.Code != http.StatusNoContent {
			t.Fatalf("%s deletes the thread: %d %s", who, rec.Code, rec.Body)
		}
		if after := check(); after.Status != before.Status || after.Budget.SpentUSD != before.Budget.SpentUSD {
			t.Errorf("%s deleted the thread: %s, spent %v", who, after.Status, after.Budget.SpentUSD)
		}
		if msg, err := f.srv.outcomeCrewGate(f.ctx, captain.ID, "", o.ID, ""); err != nil || msg == "" {
			t.Errorf("%s deleted the thread, and the outcome may spend again: %v", who, err)
		}
	}
}
