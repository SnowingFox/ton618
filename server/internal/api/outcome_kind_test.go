package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestOutcomeGoalKindTransitions (TON-179): a one-time goal at its target posts the completion
// card (no report yet) that the captain fills and the owner confirms; "Keep monitoring" keeps it
// met and checked without another card. An ongoing goal at its target just keeps monitoring.
// New outcomes default to one-time; the kind is validated and can be changed.
func TestOutcomeGoalKindTransitions(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	decode := func(raw []byte) protocol.Outcome {
		t.Helper()
		var o protocol.Outcome
		if err := json.Unmarshal(raw, &o); err != nil {
			t.Fatalf("decode outcome: %v (%s)", err, raw)
		}
		return o
	}
	// startRunning: captain proposes, the creator tracks and approves a budget → running.
	startRunning := func(captainID, capTok, kind string) protocol.Outcome {
		t.Helper()
		base, target := 7.9, 5.0
		rec := f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
			Metric: "PR required-CI p90", Unit: "min", Direction: "lower", Baseline: &base, Target: &target, Kind: kind,
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("propose: %d %s", rec.Code, rec.Body)
		}
		o := decode(rec.Body.Bytes())
		if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/track", nil); rec.Code != http.StatusOK {
			t.Fatalf("track: %d %s", rec.Code, rec.Body)
		}
		_ = f.do(capTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{OneTimeUSD: 60})
		rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: true})
		o = decode(rec.Body.Bytes())
		if o.Status != protocol.OutcomeRunning {
			t.Fatalf("approved = %s", o.Status)
		}
		return o
	}
	measure := func(capTok, id string, v float64) protocol.Outcome {
		t.Helper()
		if rec := f.do(capTok, ws, "POST", "/api/outcomes/"+id+"/readings", protocol.RecordOutcomeReadingRequest{Value: &v}); rec.Code != http.StatusCreated {
			t.Fatalf("measure %v: %d %s", v, rec.Code, rec.Body)
		}
		rec := f.do(f.creatorTok, ws, "GET", "/api/outcomes/"+id, nil)
		var d protocol.OutcomeDetail
		_ = json.Unmarshal(rec.Body.Bytes(), &d)
		return d.Outcome
	}
	completeCards := func(id string) (pending, total int) {
		t.Helper()
		reqs, err := f.store.ListOutcomeRequests(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		for _, rq := range reqs {
			if rq.Kind == "complete" {
				total++
				if rq.State == "pending" {
					pending++
				}
			}
		}
		return
	}

	// --- One-time (the default) ---
	cap1 := f.thread("workspace", true)
	tok1, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, cap1.ID, "tu-ok1-"+randomHex(3), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	o := startRunning(cap1.ID, tok1, "")
	if o.Kind != protocol.OutcomeKindOneTime {
		t.Fatalf("default kind = %q, want one_time", o.Kind)
	}
	if o = measure(tok1, o.ID, 6.1); o.Status != protocol.OutcomeRunning || o.PendingCompletion != nil {
		t.Fatalf("off target = %s %+v", o.Status, o.PendingCompletion)
	}
	o = measure(tok1, o.ID, 4.8)
	if o.Status != protocol.OutcomeMetMonitoring || o.PendingCompletion == nil || o.PendingCompletion.Summary != "" {
		t.Fatalf("one-time at target = %s %+v, want met_monitoring with an empty completion card", o.Status, o.PendingCompletion)
	}
	// Another reading at the target doesn't post a second card.
	o = measure(tok1, o.ID, 4.7)
	if p, n := completeCards(o.ID); p != 1 || n != 1 {
		t.Fatalf("completion cards pending %d total %d, want 1/1", p, n)
	}
	// The captain writes the report into that card (filled, not replaced).
	rec := f.do(tok1, ws, "POST", "/api/outcomes/"+o.ID+"/complete", protocol.CompleteOutcomeRequest{Summary: "p90 4.7 min over 40 runs", Evidence: []string{"https://ci.example/run/9"}})
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeMetMonitoring || o.PendingCompletion == nil || o.PendingCompletion.Summary != "p90 4.7 min over 40 runs" {
		t.Fatalf("report = %s %+v", o.Status, o.PendingCompletion)
	}
	if p, n := completeCards(o.ID); p != 1 || n != 1 {
		t.Fatalf("after the report: completion cards pending %d total %d, want the same card filled", p, n)
	}
	// The owner keeps monitoring: it stays met and checked, and no new card appears at the target.
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/resume", nil)
	o = decode(rec.Body.Bytes())
	if o.Status != protocol.OutcomeMetMonitoring || o.PendingCompletion != nil {
		t.Fatalf("kept monitoring = %s %+v", o.Status, o.PendingCompletion)
	}
	o = measure(tok1, o.ID, 5.4) // drifts off
	if o.Status != protocol.OutcomeRunning {
		t.Fatalf("drift = %s", o.Status)
	}
	o = measure(tok1, o.ID, 4.9) // back at target
	if o.Status != protocol.OutcomeMetMonitoring || o.PendingCompletion != nil {
		t.Fatalf("met again after Keep monitoring = %s %+v, want no new card", o.Status, o.PendingCompletion)
	}
	// Pausing and resuming leaves a waiting completion card alone (only "Keep monitoring" declines it).
	rec = f.do(tok1, ws, "POST", "/api/outcomes/"+o.ID+"/complete", protocol.CompleteOutcomeRequest{Summary: "held 4.9 min"})
	if o = decode(rec.Body.Bytes()); o.PendingCompletion == nil {
		t.Fatal("captain proposal after Keep monitoring")
	}
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/pause", nil)
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/resume", nil)
	if o = decode(rec.Body.Bytes()); o.Status != protocol.OutcomeMetMonitoring || o.PendingCompletion == nil {
		t.Fatalf("resumed from a pause = %s %+v, want the completion card still waiting", o.Status, o.PendingCompletion)
	}
	// The captain may still propose completing; the owner completes.
	rec = f.do(tok1, ws, "POST", "/api/outcomes/"+o.ID+"/complete", protocol.CompleteOutcomeRequest{Summary: "held 4.9 min"})
	if o = decode(rec.Body.Bytes()); o.PendingCompletion == nil {
		t.Fatal("captain proposal after Keep monitoring")
	}
	rec = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+o.ID+"/complete", protocol.CompleteOutcomeRequest{Summary: o.PendingCompletion.Summary})
	if o = decode(rec.Body.Bytes()); o.Status != protocol.OutcomeCompleted {
		t.Fatalf("completed = %s", o.Status)
	}
	events, _ := f.store.ListOutcomeEvents(ctx, o.ID)
	var offered int
	for _, e := range events {
		if e.Kind == "complete_offered" {
			offered++
		}
	}
	if offered != 1 {
		t.Fatalf("complete_offered events = %d, want 1", offered)
	}

	// --- Ongoing ---
	cap2 := f.thread("workspace", true)
	tok2, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, cap2.ID, "tu-ok2-"+randomHex(3), "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	g := startRunning(cap2.ID, tok2, "ongoing")
	if g.Kind != protocol.OutcomeKindOngoing {
		t.Fatalf("kind = %q, want ongoing", g.Kind)
	}
	g = measure(tok2, g.ID, 4.8)
	if g.Status != protocol.OutcomeMetMonitoring || g.PendingCompletion != nil {
		t.Fatalf("ongoing at target = %s %+v, want monitoring without a card", g.Status, g.PendingCompletion)
	}
	if p, n := completeCards(g.ID); p != 0 || n != 0 {
		t.Fatalf("ongoing completion cards = %d/%d", p, n)
	}
	g = measure(tok2, g.ID, 5.6)
	if g.Status != protocol.OutcomeRunning {
		t.Fatalf("ongoing drift = %s", g.Status)
	}
	g = measure(tok2, g.ID, 4.9)
	if g.Status != protocol.OutcomeMetMonitoring {
		t.Fatalf("ongoing back = %s", g.Status)
	}
	// Switching an ongoing goal that sits at its target to one-time posts the card now.
	kind := "one-time"
	rec = f.do(tok2, ws, "PATCH", "/api/outcomes/"+g.ID, protocol.UpdateOutcomeRequest{Kind: &kind})
	if rec.Code != http.StatusOK {
		t.Fatalf("set kind: %d %s", rec.Code, rec.Body)
	}
	g = decode(rec.Body.Bytes())
	if g.Kind != protocol.OutcomeKindOneTime || g.PendingCompletion == nil {
		t.Fatalf("switched to one-time at target = %q %+v", g.Kind, g.PendingCompletion)
	}
	bad := "sometimes"
	if rec := f.do(tok2, ws, "PATCH", "/api/outcomes/"+g.ID, protocol.UpdateOutcomeRequest{Kind: &bad}); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad kind: %d, want 400", rec.Code)
	}
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{CaptainID: f.thread("workspace", true).ID, Metric: "x", Kind: "weekly"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("create with a bad kind: %d, want 400", rec.Code)
	}
	_ = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+g.ID+"/stop", nil)
}

// TestOutcomeCheckPromptIsNeutral (TON-179): the scheduled check asks for the reading and leaves
// the next step to the captain, with no pacing words. TON-192: measured the same way as the
// previous readings, with the window and sample size noted.
func TestOutcomeCheckPromptIsNeutral(t *testing.T) {
	got := OutcomeCheckPrompt(protocol.Outcome{Code: "OC-7", Metric: "Flaky tests"})
	want := "Outcome check for OC-7 (Flaky tests): measure it the same way as the previous readings (same window and statistic) " +
		"and note the window and sample size: `galaxia outcomes measure OC-7 <value> --note '<how; window; sample size>'`. " +
		"Then decide what, if anything, to do next."
	if got != want {
		t.Fatalf("prompt = %q\nwant      %q", got, want)
	}
	for _, banned := range []string{"immediately", "as early", "as cheap", "now", "next check", "wait"} {
		if strings.Contains(strings.ToLower(got), banned) {
			t.Errorf("check prompt has pacing word %q", banned)
		}
	}
}
