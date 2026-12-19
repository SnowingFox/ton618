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
	rec = f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "MR CI p90", Unit: "min", Direction: "lower", Baseline: &base, Target: &target,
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
		Baseline:  &base,
		Target:    &target,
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
