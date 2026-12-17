package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestOutcomePlanDependenciesAndBudgetNotes covers TON-182 (plan tasks carry real dependencies;
// the plan flow knows its outcome) and TON-181 (approve a different amount or decline, each with
// an optional note that lands in the activity and the request's decision).
func TestOutcomePlanDependenciesAndBudgetNotes(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	tok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-opb-"+randomHex(3), "", "", 0)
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
	base, target := 7.9, 5.0
	o := decode(f.do(tok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{Definition: testOutcomeDefinition(), Metric: "CI p90", Unit: "min", Baseline: &base, Target: &target}).Body.Bytes())
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/track", nil)

	// --- TON-182: dependencies ---
	bad := f.do(tok, ws, "PUT", "/api/outcomes/"+o.ID+"/tasks", protocol.SetOutcomeTasksRequest{Tasks: []protocol.OutcomeTask{
		{Key: "a", Title: "A"}, {Key: "b", Title: "B", After: []string{"nope"}},
	}})
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "not a task of this plan") {
		t.Fatalf("unknown dependency: %d %s", bad.Code, bad.Body)
	}
	if rec := f.do(tok, ws, "PUT", "/api/outcomes/"+o.ID+"/tasks", protocol.SetOutcomeTasksRequest{Tasks: []protocol.OutcomeTask{
		{Key: "a", Title: "A", After: []string{"a"}},
	}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("self dependency: %d", rec.Code)
	}
	rec := f.do(tok, ws, "PUT", "/api/outcomes/"+o.ID+"/tasks", protocol.SetOutcomeTasksRequest{Tasks: []protocol.OutcomeTask{
		{Key: "cache-deps", Title: "Cache dependencies"},
		{Key: "drop-checks", Title: "Drop redundant checks"},
		{Key: "shard-e2e", Title: "Shard e2e", After: []string{"cache-deps", "Drop-Checks"}},
	}})
	if rec.Code != http.StatusOK {
		t.Fatalf("set tasks: %d %s", rec.Code, rec.Body)
	}
	o = decode(rec.Body.Bytes())
	if len(o.Tasks) != 3 || strings.Join(o.Tasks[2].After, ",") != "cache-deps,drop-checks" || len(o.Tasks[0].After) != 0 {
		t.Fatalf("tasks = %+v", o.Tasks)
	}
	st, _ := f.store.GetOutcome(ctx, ws, o.ID)
	plan, err := f.store.GetFlow(ctx, ws, st.FlowID)
	if err != nil {
		t.Fatal(err)
	}
	if plan.OutcomeCode != o.Code {
		t.Fatalf("plan flow outcomeCode = %q, want %q", plan.OutcomeCode, o.Code)
	}
	var shard protocol.FlowStep
	for _, s := range plan.Steps {
		if s.Key == "shard-e2e" {
			shard = s
		}
	}
	if strings.Join(shard.After, ",") != "cache-deps,drop-checks" {
		t.Fatalf("flow edges = %v", shard.After)
	}
	// Re-planning before approval can drop an edge.
	rec = f.do(tok, ws, "PUT", "/api/outcomes/"+o.ID+"/tasks", protocol.SetOutcomeTasksRequest{Tasks: []protocol.OutcomeTask{
		{Key: "cache-deps", Title: "Cache dependencies"}, {Key: "drop-checks", Title: "Drop redundant checks"}, {Key: "shard-e2e", Title: "Shard e2e"},
	}})
	if o = decode(rec.Body.Bytes()); len(o.Tasks[2].After) != 0 {
		t.Fatalf("edge kept after re-plan: %+v", o.Tasks[2])
	}

	// --- TON-181: decline with a note, then approve a different amount with a note ---
	_ = f.do(tok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{OneTimeUSD: 80, RecurringUSD: 10, RecurringPeriod: "monthly"})
	long := strings.Repeat("x", 300)
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: false, Note: long}); rec.Code != http.StatusBadRequest {
		t.Fatalf("long note: %d", rec.Code)
	}
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: false, Note: "  try  caching first  "})
	if o = decode(rec.Body.Bytes()); o.Status != protocol.OutcomeScoping {
		t.Fatalf("declined = %s", o.Status)
	}
	_ = f.do(tok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{OneTimeUSD: 80, RecurringUSD: 10, RecurringPeriod: "monthly"})
	less, rec2 := 40.0, 5.0
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: true, OneTimeUSD: &less, RecurringUSD: &rec2, Note: "start with caching"})
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeRunning || o.Budget.OneTimeUSD != 40 || o.Budget.RecurringUSD != 5 {
		t.Fatalf("approved = %s %+v", o.Status, o.Budget)
	}
	events, _ := f.store.ListOutcomeEvents(ctx, o.ID)
	var rejected, approved *protocol.OutcomeEvent
	for i := range events {
		switch events[i].Kind {
		case "budget_rejected":
			rejected = &events[i]
		case "budget_approved":
			approved = &events[i]
		}
	}
	if rejected == nil || rejected.Summary != "try caching first" {
		t.Fatalf("rejected event = %+v", rejected)
	}
	if approved == nil || approved.Summary != "start with caching" || approved.Data["askedOneTimeUsd"] != 80.0 || approved.Data["oneTimeUsd"] != 40.0 {
		t.Fatalf("approved event = %+v", approved)
	}
	reqs, _ := f.store.ListOutcomeRequests(ctx, o.ID)
	var notes []string
	for _, rq := range reqs {
		if rq.Kind == "budget" && rq.Decision != nil {
			if n, _ := rq.Decision["note"].(string); n != "" {
				notes = append(notes, rq.State+":"+n)
			}
		}
	}
	if strings.Join(notes, "|") != "declined:try caching first|accepted:start with caching" {
		t.Fatalf("decision notes = %v", notes)
	}
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/stop", nil)
}

func TestBudgetDecisionWake(t *testing.T) {
	ask := protocol.OutcomeBudgetRequest{OneTimeUSD: 80, RecurringUSD: 10}
	got := budgetDecisionWake("OC-1", true, ask, 40, 5, "start with caching")
	if want := "The owner approved the budget for OC-1 ($40 of the $80 asked, recurring $5 of the $10 asked). Their note: \"start with caching\". You may start crew work"; !strings.HasPrefix(got, want) {
		t.Fatalf("approve less:\n%s\nwant prefix\n%s", got, want)
	}
	if got := budgetDecisionWake("OC-1", true, ask, 80, 10, ""); !strings.HasPrefix(got, "The owner approved the budget for OC-1. You may start") {
		t.Fatalf("approve full: %s", got)
	}
	if got := budgetDecisionWake("OC-1", false, ask, 0, 0, "try caching first"); got != "The owner declined the budget request on OC-1. Their note: \"try caching first\". Don't start crew work for it; re-plan or ask for less." {
		t.Fatalf("decline: %s", got)
	}
}
