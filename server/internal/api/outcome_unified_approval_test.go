package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestOutcomeUnifiedApprovalCard (TON-226): the captain proposes goal + 3 budget tiers + machine +
// models + proof in one call, creating ONE pending `approve` request. The owner approves in one
// click (picking a tier, a custom budget, or changing the machine), jumping straight from
// `proposed` to `running` with approved budget, baseline reading, and proof embedded in the
// scheduled check prompt.
func TestOutcomeUnifiedApprovalCard(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-uac-"+randomHex(3), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode outcome: %v (%s)", err, raw)
		}
		return o
	}

	base, target := 42.0, 48.0
	rec := f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Title:     "Tests for 6 untested Go packages",
		Metric:    "Go packages in server/ with a test file",
		Unit:      "packages",
		Direction: "higher",
		Kind:      "one_time",
		Baseline:  &base,
		Target:    &target,
		Cadence:   "daily",
		Summary:   "server/ has 48 Go packages and 6 have no tests at all. Approving starts the sweep.",
		BudgetTiers: []protocol.OutcomeBudgetTier{
			{OneTimeUSD: 15, Label: "Pilot wave"},
			{OneTimeUSD: 45, Label: "Full six-package sweep", Suggested: true},
			{OneTimeUSD: 120, Label: "Sweep plus follow-up"},
		},
		Machine: "cloud:medium",
		Models:  "Opus 5.5, Gemini 4 Neon",
		Proof:   "Every package from `go list ./...` in server/ reports non-empty TestGoFiles and `make test-go` passes",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("propose: %d %s", rec.Code, rec.Body)
	}
	o := decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeProposed || o.PendingApproval == nil {
		t.Fatalf("proposed outcome = status %s pendingApproval=%+v", o.Status, o.PendingApproval)
	}
	if len(o.PendingApproval.Tiers) != 3 || !o.PendingApproval.Tiers[1].Suggested || o.PendingApproval.Tiers[1].OneTimeUSD != 45 {
		t.Fatalf("tiers = %+v", o.PendingApproval.Tiers)
	}
	if o.Machine != "cloud:medium" || o.MachineLabel != "Cloud · Medium" || o.Models != "Opus 5.5, Gemini 4 Neon" || !strings.Contains(o.Proof, "go list") {
		t.Fatalf("meta = machine=%q label=%q models=%q proof=%q", o.Machine, o.MachineLabel, o.Models, o.Proof)
	}
	// Exactly one pending request of kind "approve".
	reqs, err := f.store.ListOutcomeRequests(ctx, o.ID)
	if err != nil || len(reqs) != 1 || reqs[0].Kind != "approve" || reqs[0].State != "pending" {
		t.Fatalf("requests = %+v err=%v", reqs, err)
	}
	// Turn tokens and workspace viewers cannot approve.
	if rec := f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{}); rec.Code != http.StatusForbidden {
		t.Fatalf("captain approve: %d, want 403", rec.Code)
	}
	if rec := f.do(f.viewerTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer approve: %d, want 403", rec.Code)
	}

	// Owner approves tier 0 ($15 Pilot) and switches machine to cloud:large in ONE click.
	tierIdx := 0
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{
		TierIndex:    &tierIdx,
		Machine:      "cloud:large",
		MachineLabel: "Cloud · Large (8 vCPU, 16 GB)",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("approve: %d %s", rec.Code, rec.Body)
	}
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeRunning || !o.Budget.Approved || o.Budget.TotalUSD != 15 || o.PendingApproval != nil {
		t.Fatalf("approved = status=%s budget=%+v pending=%+v", o.Status, o.Budget, o.PendingApproval)
	}
	if o.Machine != "cloud:large" || o.MachineLabel != "Cloud · Large (8 vCPU, 16 GB)" {
		t.Fatalf("machine override not saved: %q / %q", o.Machine, o.MachineLabel)
	}
	// Baseline reading was recorded automatically with the proof as its note.
	if len(o.Readings) != 1 || o.Readings[0].Value != 42 || !strings.Contains(o.Readings[0].Note, "go list") {
		t.Fatalf("readings = %+v", o.Readings)
	}
	// OutcomeCheckPrompt embeds the fixed proof measuring method.
	prompt := OutcomeCheckPrompt(o)
	if !strings.Contains(prompt, "agreed method") || !strings.Contains(prompt, "go list") {
		t.Fatalf("check prompt missing proof: %q", prompt)
	}
	// Approving again is a 409.
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{}); rec.Code != http.StatusConflict {
		t.Fatalf("double approve: %d, want 409", rec.Code)
	}
	// Clean up by stopping so next proposal can run.
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/stop", nil)

	// Second proposal: custom budget amount + dismiss test.
	rec = f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "Flaky tests", Direction: "lower", Baseline: &base, Target: &target, BudgetOneTimeUSD: 60,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("propose 2: %d %s", rec.Code, rec.Body)
	}
	o2 := decode(rec.Body.Bytes())
	// Auto-derived 3 tiers around $60 (Pilot / Suggested $60 / Extended).
	if o2.PendingApproval == nil || len(o2.PendingApproval.Tiers) != 3 || o2.PendingApproval.Tiers[1].OneTimeUSD != 60 {
		t.Fatalf("default tiers around $60 = %+v", o2.PendingApproval)
	}
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o2.ID+"/dismiss", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("dismiss: %d %s", rec.Code, rec.Body)
	}
	o2 = decode(rec.Body.Bytes())
	if o2.Status != protocol.OutcomeDismissed || o2.PendingApproval != nil {
		t.Fatalf("after dismiss: %s pending=%+v", o2.Status, o2.PendingApproval)
	}

	// Third proposal: custom amount via oneTimeUsd.
	lowBase, lowTarget := 7.9, 5.0
	rec = f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "MR CI p90", Unit: "min", Direction: "lower", Baseline: &lowBase, Target: &lowTarget,
	})
	o3 := decode(rec.Body.Bytes())
	custom := 75.0
	rec = f.do(f.editorTok, ws, "POST", "/api/outcomes/"+o3.ID+"/approve", protocol.ApproveOutcomeRequest{OneTimeUSD: &custom})
	if rec.Code != http.StatusOK {
		t.Fatalf("custom approve: %d %s", rec.Code, rec.Body)
	}
	o3 = decode(rec.Body.Bytes())
	if o3.Status != protocol.OutcomeRunning || o3.Budget.TotalUSD != 75 {
		t.Fatalf("custom approved = %s %+v", o3.Status, o3.Budget)
	}
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o3.ID+"/stop", nil)

	// Fourth proposal: mixed one-time & recurring tiers + UTF-8 CJK truncation + pre-approval update sync.
	longCJK := strings.Repeat("中文摘要测试", 500) // 3000 runes / 9000 bytes -> truncated safely on rune boundary
	rec = f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric:    "Build p90",
		Unit:      "s",
		Direction: "lower",
		Baseline:  &lowBase,
		Target:    &lowTarget,
		Summary:   longCJK,
		BudgetTiers: []protocol.OutcomeBudgetTier{
			{OneTimeUSD: 15, Label: "One-off pilot"},
			{OneTimeUSD: 45, RecurringUSD: 8, RecurringPeriod: "monthly", Label: "Full with checks", Suggested: true},
			{OneTimeUSD: 120, RecurringUSD: 8, RecurringPeriod: "monthly", Label: "Extended"},
		},
		Machine: "local",
		Proof:   "old method",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("propose CJK/mixed: %d %s", rec.Code, rec.Body)
	}
	o4 := decode(rec.Body.Bytes())
	// Update proof & machine before approval -> pending approval card reflects the update!
	newProof := "new method (14d p90, n>=30)"
	newMachine := "cloud:xlarge"
	rec = f.do(capTok, ws, "PATCH", "/api/outcomes/"+o4.ID, protocol.UpdateOutcomeRequest{
		Proof:   &newProof,
		Machine: &newMachine,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("update before approve: %d %s", rec.Code, rec.Body)
	}
	o4 = decode(rec.Body.Bytes())
	if o4.PendingApproval == nil || o4.PendingApproval.Proof != newProof || o4.PendingApproval.Machine != newMachine || o4.PendingApproval.MachineLabel != "Cloud · XL" {
		t.Fatalf("pending approval not synced after PATCH: %+v", o4.PendingApproval)
	}
	// Approve tier 0 ($15 One-off pilot) -> must NOT inject $8/mo recurring from tier 1!
	pilotIdx := 0
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o4.ID+"/approve", protocol.ApproveOutcomeRequest{TierIndex: &pilotIdx})
	if rec.Code != http.StatusOK {
		t.Fatalf("approve mixed tier 0: %d %s", rec.Code, rec.Body)
	}
	o4 = decode(rec.Body.Bytes())
	if o4.Budget.OneTimeUSD != 15 || o4.Budget.RecurringUSD != 0 {
		t.Fatalf("tier 0 should be one-time only ($15, $0 recurring), got %+v", o4.Budget)
	}
}

// Finding 12: A stale approval must never reinstate a dismissed budget or silently accept a
// newly replaced request's different recurring amount.
func TestOutcomeStaleApprovalCannotReinstateDismissedOrReplacedBudget(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-stale-"+randomHex(3), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode outcome: %v (%s)", err, raw)
		}
		return o
	}

	// 1. Create a migrated-style unapproved awaiting_approval outcome with a pending `approve` request.
	base, target := 8.0, 5.0
	rec := f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "Build time", Unit: "min", Direction: "lower", Baseline: &base, Target: &target,
		BudgetTiers: []protocol.OutcomeBudgetTier{
			{OneTimeUSD: 15, Label: "Pilot"},
			{OneTimeUSD: 45, Label: "Suggested", Suggested: true},
		},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("propose: %d %s", rec.Code, rec.Body)
	}
	o := decode(rec.Body.Bytes())
	r1ID := o.PendingApproval.ID
	// Simulate migration 063 state: outcome in awaiting_approval (unapproved) with pending `approve` request.
	if _, err := f.store.Pool().Exec(ctx, `UPDATE outcomes SET status = 'awaiting_approval' WHERE id = $1`, o.ID); err != nil {
		t.Fatal(err)
	}

	// Dismiss declines r1 back to scoping with NO pending request.
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/dismiss", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("dismiss migrated approval: %d %s", rec.Code, rec.Body)
	}
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeScoping || o.Budget.Approved || o.PendingApproval != nil {
		t.Fatalf("after dismiss: status=%s budget=%+v pending=%+v", o.Status, o.Budget, o.PendingApproval)
	}
	// A second dismiss must 409 (no pending request).
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/dismiss", nil); rec.Code != http.StatusConflict {
		t.Fatalf("double dismiss: %d, want 409", rec.Code)
	}
	// Stale approval WITH old requestId MUST 409 and NOT reinstate the dismissed budget!
	tierIdx := 1
	fortyFive := 45.0
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{
		RequestID: r1ID, TierIndex: &tierIdx, OneTimeUSD: &fortyFive,
	}); rec.Code != http.StatusConflict {
		t.Fatalf("stale approve with dismissed requestId: %d %s, want 409", rec.Code, rec.Body)
	}
	// Stale approval WITHOUT requestId (custom oneTimeUsd) MUST ALSO 409 because zero pending requests exist!
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{
		OneTimeUSD: &fortyFive,
	}); rec.Code != http.StatusConflict {
		t.Fatalf("stale approve without pending request: %d %s, want 409", rec.Code, rec.Body)
	}
	st, err := f.store.GetOutcome(ctx, ws, o.ID)
	if err != nil || st.Outcome.Status != protocol.OutcomeScoping || st.Outcome.Budget.Approved {
		t.Fatalf("outcome should remain unapproved scoping, got %+v err=%v", st.Outcome, err)
	}

	// 2. Replacement request with a recurring charge: stale approval against r1 (or stale tier snapshot) must 409.
	r2, err := f.store.CreateOutcomeRequest(ctx, o.ID, "approve", map[string]any{
		"oneTimeUsd":      45.0,
		"recurringUsd":    800.0,
		"recurringPeriod": "weekly",
		"tiers": []protocol.OutcomeBudgetTier{
			{OneTimeUSD: 15, RecurringUSD: 400, RecurringPeriod: "weekly", Label: "Pilot"},
			{OneTimeUSD: 45, RecurringUSD: 800, RecurringPeriod: "weekly", Label: "Suggested", Suggested: true},
		},
	}, captain.ID, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	// Stale requestId (r1ID) must 409.
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{
		RequestID: r1ID, TierIndex: &tierIdx, OneTimeUSD: &fortyFive,
	}); rec.Code != http.StatusConflict {
		t.Fatalf("approve with superseded requestId: %d %s, want 409", rec.Code, rec.Body)
	}
	// Stale tier snapshot without recurringUsd (even without requestId) must 409!
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{
		TierIndex: &tierIdx, OneTimeUSD: &fortyFive,
	}); rec.Code != http.StatusConflict {
		t.Fatalf("approve tier snapshot missing recurring: %d %s, want 409", rec.Code, rec.Body)
	}
	// Custom oneTimeUsd without recurringUsd must NOT silently apply the $800/wk recurring default!
	customFifty := 50.0
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{
		RequestID: r2.ID, OneTimeUSD: &customFifty,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("custom approve on current requestId: %d %s", rec.Code, rec.Body)
	}
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeRunning || o.Budget.OneTimeUSD != 50 || o.Budget.RecurringUSD != 0 {
		t.Fatalf("custom one-time approve silently attached recurring: %+v", o.Budget)
	}
}

// Finding 40: Unapproved outcomes (including migrated goals) must never hold two competing
// pending initial approval/budget requests at the same time.
func TestOutcomeCompetingInitialRequestsSuperseded(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-comp-"+randomHex(3), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode outcome: %v (%s)", err, raw)
		}
		return o
	}

	base, target := 10.0, 4.0
	rec := f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "Flakes", Direction: "lower", Baseline: &base, Target: &target, BudgetOneTimeUSD: 45,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("propose: %d %s", rec.Code, rec.Body)
	}
	o := decode(rec.Body.Bytes())
	approveReqID := o.PendingApproval.ID
	// Simulate migrated awaiting_approval outcome with a pending `approve` request.
	if _, err := f.store.Pool().Exec(ctx, `UPDATE outcomes SET status = 'awaiting_approval' WHERE id = $1`, o.ID); err != nil {
		t.Fatal(err)
	}

	// Captain sends a `budget` request -> must supersede the pending `approve` request!
	rec = f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{
		OneTimeUSD: 80, Reason: "Revised estimate",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("budget request: %d %s", rec.Code, rec.Body)
	}
	o = decode(rec.Body.Bytes())
	if o.PendingApproval != nil || o.Budget.PendingRequest == nil || o.Budget.PendingRequest.OneTimeUSD != 80 {
		t.Fatalf("expected only budget request pending, got approve=%+v budget=%+v", o.PendingApproval, o.Budget.PendingRequest)
	}
	budgetReqID := o.Budget.PendingRequest.ID
	reqs, err := f.store.ListOutcomeRequests(ctx, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	pendingCount := 0
	for _, rq := range reqs {
		if rq.State == "pending" {
			pendingCount++
		}
		if rq.ID == approveReqID && (rq.State != "declined" || rq.DecidedByName != "superseded") {
			t.Fatalf("old approve request should be superseded, got %+v", rq)
		}
	}
	if pendingCount != 1 {
		t.Fatalf("pending request count = %d, want 1 (%+v)", pendingCount, reqs)
	}

	// Vice versa: a new `approve` request on the unapproved outcome supersedes the pending `budget` request!
	if _, err := f.store.CreateOutcomeRequest(ctx, o.ID, "approve", map[string]any{
		"oneTimeUsd": 60.0,
		"tiers":      protocol.DefaultOutcomeBudgetTiers(60, 0, ""),
	}, captain.ID, "", nil); err != nil {
		t.Fatal(err)
	}
	st, err := f.store.GetOutcome(ctx, ws, o.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Outcome.PendingApproval == nil || st.Outcome.Budget.PendingRequest != nil {
		t.Fatalf("expected only approve request pending, got approve=%+v budget=%+v", st.Outcome.PendingApproval, st.Outcome.Budget.PendingRequest)
	}
	oldBudget, err := f.store.GetOutcomeRequest(ctx, budgetReqID)
	if err != nil || oldBudget.State != "declined" || oldBudget.DecidedByName != "superseded" {
		t.Fatalf("old budget request should be superseded, got %+v err=%v", oldBudget, err)
	}
}

// Finding 41: Approving a proposed one-time goal whose baseline already meets the target must
// evaluate target-met atomically inside the approval transaction and transition straight to
// completion-ready (`met_monitoring` + completion card) instead of starting crew work.
func TestOutcomeAlreadyMetBaselineCompletesImmediately(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-met-"+randomHex(3), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode outcome: %v (%s)", err, raw)
		}
		return o
	}

	// Case 1: One-time goal with baseline 4 already meeting target <= 5 (no readings yet).
	base, target := 4.0, 5.0
	rec := f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "CI p90", Unit: "min", Direction: "lower", Kind: "one_time",
		Baseline: &base, Target: &target, BudgetOneTimeUSD: 45, Proof: "gh run list p90",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("propose already-met: %d %s", rec.Code, rec.Body)
	}
	o := decode(rec.Body.Bytes())
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/approve", protocol.ApproveOutcomeRequest{
		RequestID: o.PendingApproval.ID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("approve already-met: %d %s", rec.Code, rec.Body)
	}
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeMetMonitoring {
		t.Fatalf("already-met baseline status = %s, want met_monitoring", o.Status)
	}
	if o.PendingCompletion == nil {
		t.Fatalf("expected completion card offered immediately, got nil")
	}
	if len(o.Readings) != 1 || o.Readings[0].Value != 4 || o.Current == nil || *o.Current != 4 {
		t.Fatalf("baseline reading = %+v current=%v", o.Readings, o.Current)
	}
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/stop", nil)

	// Case 2: If a reading was already recorded before approval (6.2 > 5), latest reading wins
	// over baseline (4), so approval starts running and does NOT insert a duplicate baseline reading.
	rec = f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "CI p90 v2", Unit: "min", Direction: "lower", Kind: "one_time",
		Baseline: &base, Target: &target, BudgetOneTimeUSD: 45,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("propose v2: %d %s", rec.Code, rec.Body)
	}
	o2 := decode(rec.Body.Bytes())
	regressed := 6.2
	if rec := f.do(capTok, ws, "POST", "/api/outcomes/"+o2.ID+"/readings", protocol.RecordOutcomeReadingRequest{Value: &regressed}); rec.Code != http.StatusCreated {
		t.Fatalf("record reading: %d %s", rec.Code, rec.Body)
	}
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o2.ID+"/approve", protocol.ApproveOutcomeRequest{
		RequestID: o2.PendingApproval.ID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("approve v2: %d %s", rec.Code, rec.Body)
	}
	o2 = decode(rec.Body.Bytes())
	if o2.Status != protocol.OutcomeRunning || o2.PendingCompletion != nil || len(o2.Readings) != 1 || o2.Readings[0].Value != 6.2 {
		t.Fatalf("latest reading should win over baseline: status=%s comp=%+v readings=%+v", o2.Status, o2.PendingCompletion, o2.Readings)
	}
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o2.ID+"/stop", nil)

	// Case 3: Proposal with budget at $1,000,000 generates capped & deduplicated tiers that can be approved!
	rec = f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "Huge goal", Direction: "lower", Baseline: &regressed, Target: &target, BudgetOneTimeUSD: protocol.MaxOutcomeBudgetUSD,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("propose max budget: %d %s", rec.Code, rec.Body)
	}
	o3 := decode(rec.Body.Bytes())
	if o3.PendingApproval == nil || len(o3.PendingApproval.Tiers) != 2 {
		t.Fatalf("max budget tiers should dedupe to 2, got %+v", o3.PendingApproval)
	}
	for _, tier := range o3.PendingApproval.Tiers {
		if tier.OneTimeUSD > protocol.MaxOutcomeBudgetUSD {
			t.Fatalf("generated tier exceeded approval limit: %+v", tier)
		}
	}
	lastIdx := len(o3.PendingApproval.Tiers) - 1
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o3.ID+"/approve", protocol.ApproveOutcomeRequest{
		RequestID: o3.PendingApproval.ID, TierIndex: &lastIdx,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("approve max budget tier: %d %s", rec.Code, rec.Body)
	}
}
