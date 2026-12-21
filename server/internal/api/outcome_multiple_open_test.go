package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestMultipleOpenOutcomesPerCaptainAndWorkstream verifies TON-336:
//   - a single captain can propose and approve two open outcomes concurrently;
//   - each outcome has independent plans, crew links, spend, and budget enforcement;
//   - a budget pause on outcome 1 does not pause or gate outcome 2;
//   - a crew thread linked to both is gated when either outcome is paused;
//   - resuming/reopening an outcome while another is open succeeds;
//   - listOutcomesForBot returns every open/proposed outcome even past 5+ closed ones;
//   - workstreams can also hold multiple open outcomes and report OutcomesCount == 2.
func TestMultipleOpenOutcomesPerCaptainAndWorkstream(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-multi-"+randomHex(3), "", "", time.Hour)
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

	// 1. Propose two outcomes before either is approved: neither supersedes the other.
	b1, t1 := 19.0, 3.0
	b2, t2 := 19.0, 5.0
	rec1 := f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Title: "Cut CI p90", Metric: "CI p90", Unit: "min", Direction: "lower",
		Baseline: &b1, Target: &t1, BudgetOneTimeUSD: 20,
	})
	if rec1.Code != http.StatusCreated {
		t.Fatalf("propose OC1: %d %s", rec1.Code, rec1.Body)
	}
	oc1 := decode(rec1.Body.Bytes())

	rec2 := f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
		Title: "Cut open review issues", Metric: "Open in_review issues", Direction: "lower",
		Baseline: &b2, Target: &t2, BudgetOneTimeUSD: 50,
	})
	if rec2.Code != http.StatusCreated {
		t.Fatalf("propose OC2: %d %s", rec2.Code, rec2.Body)
	}
	oc2 := decode(rec2.Body.Bytes())

	// Both proposals are pending at the same time.
	st1Pre, err := f.store.GetOutcome(ctx, ws, oc1.ID)
	if err != nil || st1Pre.Outcome.Status != protocol.OutcomeProposed || st1Pre.Outcome.PendingApproval == nil {
		t.Fatalf("OC1 should remain proposed when OC2 is proposed: %+v err=%v", st1Pre.Outcome, err)
	}

	// 2. Approve BOTH outcomes on the same captain (no 409 outcome_open).
	amt1, amt2 := 20.0, 50.0
	rec1 = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+oc1.ID+"/approve", protocol.ApproveOutcomeRequest{
		RequestID: oc1.PendingApproval.ID, OneTimeUSD: &amt1,
	})
	if rec1.Code != http.StatusOK {
		t.Fatalf("approve OC1: %d %s", rec1.Code, rec1.Body)
	}
	oc1 = decode(rec1.Body.Bytes())
	if oc1.Status != protocol.OutcomeRunning || !oc1.Budget.Approved || oc1.Budget.TotalUSD != 20 {
		t.Fatalf("OC1 approved = %+v", oc1)
	}

	rec2 = f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+oc2.ID+"/approve", protocol.ApproveOutcomeRequest{
		RequestID: oc2.PendingApproval.ID, OneTimeUSD: &amt2,
	})
	if rec2.Code != http.StatusOK {
		t.Fatalf("approve OC2 while OC1 open: %d %s", rec2.Code, rec2.Body)
	}
	oc2 = decode(rec2.Body.Bytes())
	if oc2.Status != protocol.OutcomeRunning || !oc2.Budget.Approved || oc2.Budget.TotalUSD != 50 {
		t.Fatalf("OC2 approved = %+v", oc2)
	}

	// GET /api/outcomes?captainId=...&status=open returns both.
	listRec := f.do(f.creatorTok, ws, "GET", "/api/outcomes?captainId="+captain.ID+"&status=open", nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("list open: %d %s", listRec.Code, listRec.Body)
	}
	var listed []protocol.Outcome
	if err := json.Unmarshal(listRec.Body.Bytes(), &listed); err != nil || len(listed) != 2 {
		t.Fatalf("listed open outcomes = %d (%s), want 2", len(listed), listRec.Body)
	}

	// 3. Give each outcome its own task plan flow and plan issue.
	if rec := f.do(f.creatorTok, ws, "PUT", "/api/outcomes/"+oc1.ID+"/tasks", protocol.SetOutcomeTasksRequest{
		Tasks: []protocol.OutcomeTask{{Key: "step-a", Title: "Cache CI"}},
	}); rec.Code != http.StatusOK {
		t.Fatalf("set tasks OC1: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, ws, "PUT", "/api/outcomes/"+oc2.ID+"/tasks", protocol.SetOutcomeTasksRequest{
		Tasks: []protocol.OutcomeTask{{Key: "step-b", Title: "Triage PRs"}},
	}); rec.Code != http.StatusOK {
		t.Fatalf("set tasks OC2: %d %s", rec.Code, rec.Body)
	}
	st1, _ := f.store.GetOutcome(ctx, ws, oc1.ID)
	st2, _ := f.store.GetOutcome(ctx, ws, oc2.ID)
	plan1, err := f.store.GetFlow(ctx, ws, st1.FlowID)
	if err != nil {
		t.Fatal(err)
	}
	plan2, err := f.store.GetFlow(ctx, ws, st2.FlowID)
	if err != nil {
		t.Fatal(err)
	}
	iss1, err := f.store.CreateIssue(ctx, protocol.Issue{WorkspaceID: ws, Title: "OC1 issue", CaptainID: captain.ID})
	if err != nil {
		t.Fatal(err)
	}
	iss2, err := f.store.CreateIssue(ctx, protocol.Issue{WorkspaceID: ws, Title: "OC2 issue", CaptainID: captain.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool().Exec(ctx, `UPDATE flow_steps SET issue_id = $1 WHERE flow_id = $2 AND key = 'step-a'`, iss1.ID, plan1.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.Pool().Exec(ctx, `UPDATE flow_steps SET issue_id = $1 WHERE flow_id = $2 AND key = 'step-b'`, iss2.ID, plan2.ID); err != nil {
		t.Fatal(err)
	}

	// 4. Create independent crew threads for OC1 (by --flow) and OC2 (by --outcome).
	createCrew := func(body map[string]any) (*http.Response, protocol.Thread, string) {
		t.Helper()
		rec := f.do(capTok, ws, "POST", "/api/threads", body)
		var th protocol.Thread
		if rec.Code == http.StatusCreated {
			_ = json.Unmarshal(rec.Body.Bytes(), &th)
		}
		return rec.Result(), th, rec.Body.String()
	}
	res1, crew1, body1 := createCrew(map[string]any{
		"title": "Crew for OC1", "captainId": captain.ID, "flowId": plan1.Code, "flowStep": "step-a",
	})
	if res1.StatusCode != http.StatusCreated {
		t.Fatalf("create crew1: %d %s", res1.StatusCode, body1)
	}
	res2, crew2, body2 := createCrew(map[string]any{
		"title": "Crew for OC2", "captainId": captain.ID, "outcomeId": oc2.Code,
	})
	if res2.StatusCode != http.StatusCreated {
		t.Fatalf("create crew2: %d %s", res2.StatusCode, body2)
	}

	// Verify crew1 linked ONLY to OC1 and crew2 linked ONLY to OC2.
	hasThreadLink := func(outcomeID, threadID string) bool {
		st, err := f.store.GetOutcome(ctx, ws, outcomeID)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range st.Outcome.Links {
			if l.Kind == "thread" && l.ID == threadID {
				return true
			}
		}
		return false
	}
	if !hasThreadLink(oc1.ID, crew1.ID) || hasThreadLink(oc1.ID, crew2.ID) {
		t.Fatalf("OC1 links wrong: crew1=%v crew2=%v", hasThreadLink(oc1.ID, crew1.ID), hasThreadLink(oc1.ID, crew2.ID))
	}
	if !hasThreadLink(oc2.ID, crew2.ID) || hasThreadLink(oc2.ID, crew1.ID) {
		t.Fatalf("OC2 links wrong: crew1=%v crew2=%v", hasThreadLink(oc2.ID, crew1.ID), hasThreadLink(oc2.ID, crew2.ID))
	}

	// 5. Spend independently: crew1 overspends OC1 ($25 > $20); crew2 spends $10 (< $50).
	spend(t, f, crew1.ID, 25.0)
	spend(t, f, crew2.ID, 10.0)
	f.srv.checkOutcomeBudgets(ctx)

	st1, _ = f.store.GetOutcome(ctx, ws, oc1.ID)
	st2, _ = f.store.GetOutcome(ctx, ws, oc2.ID)
	b1Now, _, err := f.srv.outcomeBudgetNow(ctx, st1, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	b2Now, _, err := f.srv.outcomeBudgetNow(ctx, st2, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if st1.Outcome.Status != protocol.OutcomePausedBudget || b1Now.SpentUSD != 25 || b1Now.LeftUSD != 0 {
		t.Fatalf("OC1 should be paused_budget ($25/$20): status=%s budget=%+v", st1.Outcome.Status, b1Now)
	}
	if st2.Outcome.Status != protocol.OutcomeRunning || b2Now.SpentUSD != 10 || b2Now.LeftUSD != 40 {
		t.Fatalf("OC2 must remain running ($10/$50): status=%s budget=%+v", st2.Outcome.Status, b2Now)
	}

	// 6. Budget pause on OC1 blocks OC1 work only; OC2 work stays unblocked across --outcome, --flow, --issue and thread gate.
	if msg, err := f.srv.outcomeCrewGate(ctx, captain.ID, "", oc1.Code, ""); err != nil || msg == "" {
		t.Fatalf("OC1 --outcome gate must block: msg=%q err=%v", msg, err)
	}
	if msg, err := f.srv.outcomeCrewGate(ctx, captain.ID, plan1.Code, "", ""); err != nil || msg == "" {
		t.Fatalf("OC1 --flow gate must block: msg=%q err=%v", msg, err)
	}
	if msg, err := f.srv.outcomeCrewGate(ctx, captain.ID, "", "", iss1.ID); err != nil || msg == "" {
		t.Fatalf("OC1 --issue gate must block: msg=%q err=%v", msg, err)
	}
	if msg, err := f.srv.outcomeThreadGate(ctx, crew1); err != nil || msg == "" {
		t.Fatalf("crew1 thread gate must block: msg=%q err=%v", msg, err)
	}

	if msg, err := f.srv.outcomeCrewGate(ctx, captain.ID, "", oc2.Code, ""); err != nil || msg != "" {
		t.Fatalf("OC2 --outcome gate must allow: msg=%q err=%v", msg, err)
	}
	if msg, err := f.srv.outcomeCrewGate(ctx, captain.ID, plan2.Code, "", ""); err != nil || msg != "" {
		t.Fatalf("OC2 --flow gate must allow: msg=%q err=%v", msg, err)
	}
	if msg, err := f.srv.outcomeCrewGate(ctx, captain.ID, "", "", iss2.ID); err != nil || msg != "" {
		t.Fatalf("OC2 --issue gate must allow: msg=%q err=%v", msg, err)
	}
	if msg, err := f.srv.outcomeThreadGate(ctx, crew2); err != nil || msg != "" {
		t.Fatalf("crew2 thread gate must allow: msg=%q err=%v", msg, err)
	}
	res2b, _, body2b := createCrew(map[string]any{
		"title": "Second crew for OC2", "captainId": captain.ID, "flowId": plan2.Code, "flowStep": "step-b",
	})
	if res2b.StatusCode != http.StatusCreated {
		t.Fatalf("creating crew for OC2 while OC1 is paused must succeed: %d %s", res2b.StatusCode, body2b)
	}

	// A thread linked to BOTH OC1 (paused) and OC2 (running) must be blocked by outcomeThreadGate.
	sharedCrew, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: "tgt-" + ws, CreatedByUserID: f.creator.ID, Visibility: "workspace",
		Title: "Shared crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: captain.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.LinkOutcome(ctx, oc1.ID, sharedCrew.ID, "", "linked", false); err != nil {
		t.Fatal(err)
	}
	if err := f.store.LinkOutcome(ctx, oc2.ID, sharedCrew.ID, "", "linked", false); err != nil {
		t.Fatal(err)
	}
	threadOutcomeIDs, err := f.store.OutcomesForThread(ctx, sharedCrew.ID)
	if err != nil || len(threadOutcomeIDs) != 2 {
		t.Fatalf("OutcomesForThread(sharedCrew) = %v (%v), want 2", threadOutcomeIDs, err)
	}
	if msg, err := f.srv.outcomeThreadGate(ctx, sharedCrew); err != nil || !strings.Contains(msg, oc1.Code) {
		t.Fatalf("shared crew must be blocked by paused %s: msg=%q err=%v", oc1.Code, msg, err)
	}

	// 7. listOutcomesForBot returns BOTH open outcomes even after 6 more recently updated closed outcomes.
	for i := 0; i < 6; i++ {
		closedRec := f.do(f.creatorTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
			CaptainID: captain.ID, Metric: "Closed metric", Status: "scoping",
		})
		if closedRec.Code != http.StatusCreated {
			t.Fatalf("create closed %d: %d %s", i, closedRec.Code, closedRec.Body)
		}
		co := decode(closedRec.Body.Bytes())
		if stopRec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+co.ID+"/stop", nil); stopRec.Code != http.StatusOK {
			t.Fatalf("stop closed %d: %d %s", i, stopRec.Code, stopRec.Body)
		}
	}
	botOutcomes, err := f.srv.listOutcomesForBot(ctx, captain.ID)
	if err != nil || len(botOutcomes) != 2 {
		t.Fatalf("listOutcomesForBot = %d (%v), want 2 open outcomes", len(botOutcomes), err)
	}
	seen := map[string]protocol.Outcome{}
	for _, o := range botOutcomes {
		seen[o.ID] = o
	}
	if seen[oc1.ID].Budget.SpentUSD != 25 || seen[oc1.ID].Budget.PendingRequest == nil {
		t.Fatalf("preamble OC1 missing spend/pending request: %+v", seen[oc1.ID].Budget)
	}
	if seen[oc2.ID].Budget.SpentUSD != 10 || seen[oc2.ID].Status != protocol.OutcomeRunning {
		t.Fatalf("preamble OC2 missing spend/status: %+v", seen[oc2.ID])
	}

	// 8. Resuming / topping up OC1 while OC2 is open succeeds; reopening a stopped outcome also succeeds.
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+oc1.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{
		Approve: true,
	}); rec.Code != http.StatusOK {
		t.Fatalf("top-up OC1 while OC2 open: %d %s", rec.Code, rec.Body)
	}
	st1After, _ := f.store.GetOutcome(ctx, ws, oc1.ID)
	if st1After.Outcome.Status != protocol.OutcomeRunning {
		t.Fatalf("OC1 after top-up = %s, want running", st1After.Outcome.Status)
	}
	// Pause & resume OC2 by hand while OC1 is running.
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+oc2.ID+"/pause", nil); rec.Code != http.StatusOK {
		t.Fatalf("pause OC2: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+oc2.ID+"/resume", nil); rec.Code != http.StatusOK {
		t.Fatalf("resume OC2 while OC1 open: %d %s", rec.Code, rec.Body)
	}
	// Reopen a stopped outcome while OC1 and OC2 are open.
	if rec := f.do(f.creatorTok, ws, "POST", "/api/outcomes/"+oc2.ID+"/stop", nil); rec.Code != http.StatusOK {
		t.Fatalf("stop OC2: %d %s", rec.Code, rec.Body)
	}
	reopenStatus := protocol.OutcomeRunning
	if err := f.store.UpdateOutcome(ctx, oc2.ID, db.OutcomeUpdate{Status: &reopenStatus}); err != nil {
		t.Fatalf("reopen OC2 while OC1 open: %v", err)
	}

	// 9. Workstream can also hold multiple open outcomes and report OutcomesCount == 2.
	proj, err := f.store.CreateProject(ctx, protocol.Project{
		WorkspaceID: ws, TargetID: "tgt-" + ws, Name: "MultiWS", Cwd: t.TempDir(), IssuePrefix: "MWS",
	})
	if err != nil {
		t.Fatal(err)
	}
	wsRec := f.do(f.creatorTok, ws, "POST", "/api/workstreams", map[string]any{
		"name": "Reliability", "runOn": "target", "targetId": "tgt-" + ws, "projectId": proj.ID,
	})
	if wsRec.Code != http.StatusCreated {
		t.Fatalf("create workstream: %d %s", wsRec.Code, wsRec.Body)
	}
	wsDetail := decodeDetail(t, wsRec.Body.Bytes())
	for _, metric := range []string{"P99 latency", "Error rate"} {
		r := f.do(f.creatorTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
			CaptainID: wsDetail.ID, Metric: metric, Direction: "lower", Status: "scoping",
		})
		if r.Code != http.StatusCreated {
			t.Fatalf("create workstream outcome %s: %d %s", metric, r.Code, r.Body)
		}
	}
	wsListRec := f.do(f.creatorTok, ws, "GET", "/api/workstreams", nil)
	var wsCards []protocol.WorkstreamCard
	if wsListRec.Code != http.StatusOK || json.Unmarshal(wsListRec.Body.Bytes(), &wsCards) != nil {
		t.Fatalf("list workstreams: %d %s", wsListRec.Code, wsListRec.Body)
	}
	foundWS := false
	for _, card := range wsCards {
		if card.ID == wsDetail.ID {
			foundWS = true
			if card.OutcomesCount != 2 {
				t.Fatalf("workstream OutcomesCount = %d, want 2", card.OutcomesCount)
			}
		}
	}
	if !foundWS {
		t.Fatalf("workstream %s missing from list", wsDetail.ID)
	}
}

// TestConcurrentProposalsClaimDistinctKickoffs verifies M2:
// Overlapping captain proposals must resolve and claim the newest unused kickoff turn atomically
// inside the creation transaction (after locking the workspace counter row), so two concurrent
// proposals never claim the same chat command or leave a second command unclaimed.
func TestConcurrentProposalsClaimDistinctKickoffs(t *testing.T) {
	runCase := func(t *testing.T, kickoffCount int) {
		f := newSharingFixture(t)
		ctx := f.ctx
		ws := f.teamWS.ID
		captain := f.thread("workspace", true)
		capTok, err := f.authn.IssueTurnTokenForUser(ctx, ws, f.creator.ID, captain.ID, "tu-kick-race-"+randomHex(3), "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}

		var kickIDs []string
		for i := 0; i < kickoffCount; i++ {
			k, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
				ThreadID: captain.ID, UserID: f.creator.ID,
				UserMessage: fmt.Sprintf("New outcome: goal %d", i+1),
				Intent:      protocol.TurnIntentOutcomeNew, Status: protocol.TurnStatusCompleted,
			})
			if err != nil {
				t.Fatal(err)
			}
			kickIDs = append(kickIDs, k.ID)
			time.Sleep(15 * time.Millisecond) // distinct started_at ordering
		}

		// Hold the workspace counter row lock so both concurrent POST /api/outcomes enter
		// CreateOutcome and wait on nextOutcomeCode simultaneously before either commits.
		blockerTx, err := f.store.Pool().Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = blockerTx.Rollback(ctx) }()
		var nextNum int
		if err := blockerTx.QueryRow(ctx, `SELECT next_outcome_number FROM workspaces WHERE id = $1 FOR UPDATE`, ws).Scan(&nextNum); err != nil {
			t.Fatal(err)
		}

		type res struct {
			code int
			body string
			o    protocol.Outcome
		}
		results := make([]res, 2)
		var wg sync.WaitGroup
		for i := 0; i < 2; i++ {
			i := i
			wg.Add(1)
			go func() {
				defer wg.Done()
				rec := f.do(capTok, ws, "POST", "/api/outcomes", protocol.CreateOutcomeRequest{
					Metric: fmt.Sprintf("Concurrent metric %d", i+1), Direction: "lower",
				})
				var o protocol.Outcome
				_ = json.Unmarshal(rec.Body.Bytes(), &o)
				results[i] = res{code: rec.Code, body: rec.Body.String(), o: o}
			}()
		}

		// Wait until both transactions are blocked on the workspaces row lock (up to 3s).
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			var waiting int
			_ = f.store.Pool().QueryRow(ctx, `
				SELECT COUNT(*) FROM pg_stat_activity
				WHERE datname = current_database() AND wait_event_type = 'Lock' AND query LIKE '%next_outcome_number%'`).Scan(&waiting)
			if waiting >= 2 {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		if err := blockerTx.Rollback(ctx); err != nil {
			t.Fatal(err)
		}
		wg.Wait()

		for i, r := range results {
			if r.code != http.StatusCreated {
				t.Fatalf("proposal %d: %d %s", i, r.code, r.body)
			}
		}
		claimed := map[string]int{}
		for _, r := range results {
			events, err := f.store.ListOutcomeEvents(ctx, r.o.ID)
			if err != nil {
				t.Fatal(err)
			}
			startedEvents := 0
			var evTurnID string
			for _, ev := range events {
				if ev.Kind == "started_from_chat" {
					startedEvents++
					evTurnID = ev.TurnID
				}
			}
			if r.o.KickoffTurnID == "" {
				if startedEvents != 0 {
					t.Fatalf("outcome %s had no kickoffTurnId but %d started_from_chat events", r.o.Code, startedEvents)
				}
				continue
			}
			claimed[r.o.KickoffTurnID]++
			if startedEvents != 1 || evTurnID != r.o.KickoffTurnID {
				t.Fatalf("outcome %s kickoff=%s but started_from_chat count=%d turn=%s", r.o.Code, r.o.KickoffTurnID, startedEvents, evTurnID)
			}
		}

		if kickoffCount == 2 {
			if len(claimed) != 2 {
				t.Fatalf("M2: expected 2 distinct claimed kickoffs, got %v (o1=%s o2=%s)", claimed, results[0].o.KickoffTurnID, results[1].o.KickoffTurnID)
			}
			for _, kid := range kickIDs {
				if claimed[kid] != 1 {
					t.Fatalf("M2: kickoff %s claimed %d times, want 1 (claimed=%v)", kid, claimed[kid], claimed)
				}
			}
		} else {
			if len(claimed) != 1 || claimed[kickIDs[0]] != 1 {
				t.Fatalf("M2: single kickoff must be claimed exactly once, got %v (o1=%s o2=%s)", claimed, results[0].o.KickoffTurnID, results[1].o.KickoffTurnID)
			}
		}
	}

	t.Run("two_commands_two_concurrent_proposals", func(t *testing.T) { runCase(t, 2) })
	t.Run("one_command_two_concurrent_proposals", func(t *testing.T) { runCase(t, 1) })
}

// TestOutcomesListAndPreambleDoNotDropActiveOrPausedBehindHistory verifies L1:
//   - 2 open outcomes (including 1 paused_budget) behind 100 newer completed outcomes are NOT hidden
//     from status=active or status=all;
//   - 101 open outcomes (1 older paused_budget + 100 newer running) are ALL returned by status=open,
//     status=active, and listOutcomesForBot, with the paused_budget outcome prioritized first.
func TestOutcomesListAndPreambleDoNotDropActiveOrPausedBehindHistory(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	captain := f.thread("workspace", true)
	actorCtx := db.WithIssueActor(ctx, db.IssueActor{Kind: protocol.IssueActorUser, ID: f.creator.ID, Name: "Owner"})

	t.Run("two_open_behind_100_newer_completed", func(t *testing.T) {
		oldTime := time.Now().UTC().Add(-2 * time.Hour)
		stRun, err := f.store.CreateOutcome(actorCtx, db.NewOutcome{
			WorkspaceID: ws, CaptainID: captain.ID, Metric: "Older running", Direction: "lower", Status: protocol.OutcomeScoping,
		})
		if err != nil {
			t.Fatal(err)
		}
		stPaused, err := f.store.CreateOutcome(actorCtx, db.NewOutcome{
			WorkspaceID: ws, CaptainID: captain.ID, Metric: "Older paused", Direction: "lower", Status: protocol.OutcomeScoping,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.Pool().Exec(ctx, `
			UPDATE outcomes SET status = 'running', updated_at = $2 WHERE id = $1`, stRun.Outcome.ID, oldTime); err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.Pool().Exec(ctx, `
			UPDATE outcomes SET status = 'paused_budget', updated_at = $2 WHERE id = $1`, stPaused.Outcome.ID, oldTime.Add(-time.Minute)); err != nil {
			t.Fatal(err)
		}
		// Insert 100 newer completed outcomes.
		if _, err := f.store.Pool().Exec(ctx, `
			INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, metric, status, updated_at, closed_at)
			SELECT 'hist-' || g, $1, $2, 'OC-' || (1000 + g), 1000 + g, 'Completed ' || g, 'Completed ' || g, 'completed',
				NOW() + (g * interval '1 second'), NOW()
			FROM generate_series(1, 100) g`, ws, captain.ID); err != nil {
			t.Fatal(err)
		}

		// status=active returns both open outcomes (and zero completed ones).
		recActive := f.do(f.creatorTok, ws, "GET", "/api/outcomes?captainId="+captain.ID+"&status=active", nil)
		if recActive.Code != http.StatusOK {
			t.Fatalf("status=active: %d %s", recActive.Code, recActive.Body)
		}
		var active []protocol.Outcome
		if err := json.Unmarshal(recActive.Body.Bytes(), &active); err != nil {
			t.Fatal(err)
		}
		if len(active) != 2 {
			t.Fatalf("L1: status=active returned %d outcomes, want 2", len(active))
		}
		if active[0].ID != stPaused.Outcome.ID {
			t.Fatalf("L1: expected paused_budget outcome first in status=active, got %s (%s)", active[0].ID, active[0].Status)
		}

		// status=all also keeps both active outcomes ahead of the 100 newer completed rows.
		recAll := f.do(f.creatorTok, ws, "GET", "/api/outcomes?captainId="+captain.ID+"&status=all", nil)
		if recAll.Code != http.StatusOK {
			t.Fatalf("status=all: %d %s", recAll.Code, recAll.Body)
		}
		var all []protocol.Outcome
		if err := json.Unmarshal(recAll.Body.Bytes(), &all); err != nil {
			t.Fatal(err)
		}
		foundRun, foundPaused := false, false
		for _, o := range all {
			if o.ID == stRun.Outcome.ID {
				foundRun = true
			}
			if o.ID == stPaused.Outcome.ID {
				foundPaused = true
			}
		}
		if !foundRun || !foundPaused {
			t.Fatalf("L1: status=all hid open outcomes behind 100 newer completed ones (foundRun=%v foundPaused=%v total=%d)", foundRun, foundPaused, len(all))
		}
	})

	t.Run("101_open_outcomes_keeps_older_paused_in_api_and_preamble", func(t *testing.T) {
		cap2 := f.thread("workspace", true)
		oldTime := time.Now().UTC().Add(-2 * time.Hour)
		stPaused, err := f.store.CreateOutcome(actorCtx, db.NewOutcome{
			WorkspaceID: ws, CaptainID: cap2.ID, Metric: "Lone paused", Direction: "lower", Status: protocol.OutcomeScoping,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.Pool().Exec(ctx, `
			UPDATE outcomes SET status = 'paused_budget', updated_at = $2 WHERE id = $1`, stPaused.Outcome.ID, oldTime); err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.Pool().Exec(ctx, `
			INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, metric, status, updated_at)
			SELECT 'open101-' || g, $1, $2, 'OC-' || (2000 + g), 2000 + g, 'Running ' || g, 'Running ' || g, 'running',
				NOW() + (g * interval '1 second')
			FROM generate_series(1, 100) g`, ws, cap2.ID); err != nil {
			t.Fatal(err)
		}

		// status=open for cap2 returns ALL 101 open outcomes (not truncated to 100) with paused_budget first.
		recOpen := f.do(f.creatorTok, ws, "GET", "/api/outcomes?captainId="+cap2.ID+"&status=open", nil)
		if recOpen.Code != http.StatusOK {
			t.Fatalf("status=open: %d %s", recOpen.Code, recOpen.Body)
		}
		var openList []protocol.Outcome
		if err := json.Unmarshal(recOpen.Body.Bytes(), &openList); err != nil {
			t.Fatal(err)
		}
		if len(openList) != 101 {
			t.Fatalf("L1: status=open returned %d outcomes, want 101", len(openList))
		}
		if openList[0].ID != stPaused.Outcome.ID {
			t.Fatalf("L1: expected lone paused_budget first, got %s (%s)", openList[0].ID, openList[0].Status)
		}

		// Workspace-wide status=open (used by CaptainsCanvas and NewOutcomeDialog) is also uncapped (>= 101).
		recWsOpen := f.do(f.creatorTok, ws, "GET", "/api/outcomes?status=open", nil)
		var wsOpen []protocol.Outcome
		_ = json.Unmarshal(recWsOpen.Body.Bytes(), &wsOpen)
		cap2Count := 0
		for _, o := range wsOpen {
			if o.CaptainID == cap2.ID {
				cap2Count++
			}
		}
		if cap2Count != 101 {
			t.Fatalf("L1: workspace-wide status=open returned %d for cap2, want 101", cap2Count)
		}

		// listOutcomesForBot returns all 101 with the lone paused_budget included and prioritized first.
		botList, err := f.srv.listOutcomesForBot(context.Background(), cap2.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(botList) != 101 {
			t.Fatalf("L1: listOutcomesForBot returned %d outcomes, want 101", len(botList))
		}
		if botList[0].ID != stPaused.Outcome.ID {
			t.Fatalf("L1: listOutcomesForBot must place paused_budget first, got %s (%s)", botList[0].ID, botList[0].Status)
		}
	})

	t.Run("kickoff_filter_finds_goal_beyond_row_100_active_and_closed", func(t *testing.T) {
		cap3 := f.thread("workspace", true)
		kickTurn, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
			ThreadID: cap3.ID, UserID: f.creator.ID, UserMessage: "New outcome: old kickoff goal",
			Intent: protocol.TurnIntentOutcomeNew, Status: protocol.TurnStatusCompleted,
		})
		if err != nil {
			t.Fatal(err)
		}
		stLinked, err := f.store.CreateOutcome(actorCtx, db.NewOutcome{
			WorkspaceID: ws, CaptainID: cap3.ID, Metric: "Old linked CI", Direction: "lower",
			Status: protocol.OutcomeScoping,
			Kickoff: &db.OutcomeKickoff{
				ThreadID: cap3.ID, TurnID: kickTurn.ID, SteerID: "", At: time.Now().UTC().Add(-3 * time.Hour),
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.Pool().Exec(ctx, `
			UPDATE outcomes SET status = 'running', updated_at = NOW() - interval '3 hours' WHERE id = $1`, stLinked.Outcome.ID); err != nil {
			t.Fatal(err)
		}
		// 100 newer running outcomes push stLinked to position 101 in status=all.
		if _, err := f.store.Pool().Exec(ctx, `
			INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, metric, status, updated_at)
			SELECT 'k101-' || g, $1, $2, 'OC-' || (3000 + g), 3000 + g, 'Newer ' || g, 'Newer ' || g, 'running',
				NOW() + (g * interval '1 second')
			FROM generate_series(1, 100) g`, ws, cap3.ID); err != nil {
			t.Fatal(err)
		}

		// Kickoff lookup finds stLinked even beyond row 100 while running.
		recKick := f.do(f.creatorTok, ws, "GET", "/api/outcomes?captainId="+cap3.ID+"&status=all&kickoffTurnId="+kickTurn.ID, nil)
		if recKick.Code != http.StatusOK {
			t.Fatalf("kickoff lookup running: %d %s", recKick.Code, recKick.Body)
		}
		var found []protocol.Outcome
		_ = json.Unmarshal(recKick.Body.Bytes(), &found)
		if len(found) != 1 || found[0].ID != stLinked.Outcome.ID {
			t.Fatalf("L1: kickoffTurnId lookup while running beyond row 100 returned %d outcomes (want [%s])", len(found), stLinked.Outcome.ID)
		}
		// Non-matching steerId must return empty (turn bubble vs steer bubble stay separate).
		recSteer := f.do(f.creatorTok, ws, "GET", "/api/outcomes?captainId="+cap3.ID+"&status=all&kickoffTurnId="+kickTurn.ID+"&kickoffSteerId=steer-x", nil)
		var steerFound []protocol.Outcome
		_ = json.Unmarshal(recSteer.Body.Bytes(), &steerFound)
		if len(steerFound) != 0 {
			t.Fatalf("L1: mismatched kickoffSteerId returned %d outcomes, want 0", len(steerFound))
		}

		// After stLinked closes and 100 newer completed outcomes exist, kickoff lookup STILL finds it.
		if _, err := f.store.Pool().Exec(ctx, `
			UPDATE outcomes SET status = 'completed', closed_at = NOW(), updated_at = NOW() - interval '4 hours' WHERE id = $1`, stLinked.Outcome.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := f.store.Pool().Exec(ctx, `
			INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, metric, status, updated_at, closed_at)
			SELECT 'kdone-' || g, $1, $2, 'OC-' || (4000 + g), 4000 + g, 'Closed ' || g, 'Closed ' || g, 'completed',
				NOW() + (g * interval '1 second'), NOW()
			FROM generate_series(1, 100) g`, ws, cap3.ID); err != nil {
			t.Fatal(err)
		}
		recClosed := f.do(f.creatorTok, ws, "GET", "/api/outcomes?captainId="+cap3.ID+"&status=all&kickoffTurnId="+kickTurn.ID, nil)
		var closedFound []protocol.Outcome
		_ = json.Unmarshal(recClosed.Body.Bytes(), &closedFound)
		if len(closedFound) != 1 || closedFound[0].ID != stLinked.Outcome.ID {
			t.Fatalf("L1: kickoffTurnId lookup after closing beyond row 100 returned %d outcomes (want [%s])", len(closedFound), stLinked.Outcome.ID)
		}
	})
}

// TestOldBinaryAPIProposalsOnUpgradedSchema verifies Round 3 M2:
// A prior-version (f1deb8f8) HTTP writer running against the upgraded 085+086 schema (during
// hot-reload overlap or rollback) must NEVER return HTTP 500 when proposing additional outcomes
// with 0, 1, or 2 chat commands available (including retries). It must return 201, preserve all
// pending proposals, enforce unique kickoff claims, and keep started_from_chat Activity matching.
func TestOldBinaryAPIProposalsOnUpgradedSchema(t *testing.T) {
	// legacyCreateProposalHandler mirrors f1deb8f8's handleCreateOutcome + LatestOutcomeKickoff
	// (excludes 'proposed') + CreateOutcome (bulk-dismisses proposed, INSERTs, UPDATEs kickoff,
	// INSERTs started_from_chat, INSERTs approve request, maps unmapped DB errors via handleDBError -> 500).
	legacyCreateProposal := func(t *testing.T, f *sharingFixture, captainID, metric string) (int, protocol.Outcome, string) {
		t.Helper()
		ctx := f.ctx
		ws := f.teamWS.ID
		rec := httptest.NewRecorder()

		// 1. f1deb8f8 LatestOutcomeKickoff: excludes 'proposed' so it re-picks an already-proposed command!
		var kickoff *db.OutcomeKickoff
		var k db.OutcomeKickoff
		err := f.store.Pool().QueryRow(ctx, `
			SELECT thread_id, turn_id, steer_id, at FROM (
				SELECT t.thread_id, t.id AS turn_id, '' AS steer_id, t.started_at AS at
				FROM turns t WHERE t.thread_id = $1 AND t.intent = $2 AND t.started_at >= $3
				UNION ALL
				SELECT b.thread_id, b.turn_id, COALESCE(b.payload->>'steerId', ''), b.created_at
				FROM thread_blocks b
				WHERE b.thread_id = $1 AND b.kind = 'steer' AND b.turn_id IS NOT NULL
					AND b.payload->>'intent' = $2 AND b.created_at >= $3
			) k
			WHERE NOT EXISTS (
				SELECT 1 FROM outcomes o WHERE o.captain_id = $1 AND o.kickoff_turn_id = k.turn_id
					AND o.kickoff_steer_id = k.steer_id AND o.status NOT IN ('proposed', 'dismissed'))
			ORDER BY at DESC LIMIT 1`,
			captainID, string(protocol.TurnIntentOutcomeNew), time.Now().UTC().Add(-db.OutcomeKickoffWindow)).
			Scan(&k.ThreadID, &k.TurnID, &k.SteerID, &k.At)
		if err == nil {
			kickoff = &k
		}

		// 2. f1deb8f8 CreateOutcome transaction.
		runTx := func() (db.OutcomeState, error) {
			tx, err := f.store.Pool().Begin(ctx)
			if err != nil {
				return db.OutcomeState{}, err
			}
			defer func() { _ = tx.Rollback(ctx) }()
			if _, err := tx.Exec(ctx, `UPDATE outcomes SET status = 'dismissed', closed_at = NOW(), updated_at = NOW()
				WHERE captain_id = $1 AND status = 'proposed'`, captainID); err != nil {
				return db.OutcomeState{}, err
			}
			if _, err := tx.Exec(ctx, `UPDATE outcome_requests SET state = 'declined', decided_at = NOW(), decided_by_name = 'superseded'
				WHERE state = 'pending' AND outcome_id IN (SELECT id FROM outcomes WHERE captain_id = $1 AND status = 'dismissed')`, captainID); err != nil {
				return db.OutcomeState{}, err
			}
			var num int
			if err := tx.QueryRow(ctx, `UPDATE workspaces SET next_outcome_number = next_outcome_number + 1
				WHERE id = $1 RETURNING next_outcome_number - 1`, ws).Scan(&num); err != nil {
				return db.OutcomeState{}, err
			}
			id := uuid.NewString()
			code := fmt.Sprintf("OC-%d", num)
			now := time.Now().UTC()
			if _, err := tx.Exec(ctx, `
				INSERT INTO outcomes (id, workspace_id, captain_id, code, number, title, metric, direction, status, created_at, updated_at, goal_kind)
				VALUES ($1,$2,$3,$4,$5,$6,$6,'lower','proposed',$7,$7,'one_time')`,
				id, ws, captainID, code, num, metric, now); err != nil {
				return db.OutcomeState{}, fmt.Errorf("insert outcome: %w", err)
			}
			if kickoff != nil && kickoff.ThreadID != "" && kickoff.TurnID != "" {
				if _, err := tx.Exec(ctx, `UPDATE outcomes SET kickoff_thread_id = $2, kickoff_turn_id = $3, kickoff_steer_id = $4 WHERE id = $1`,
					id, kickoff.ThreadID, kickoff.TurnID, kickoff.SteerID); err != nil {
					return db.OutcomeState{}, fmt.Errorf("link outcome kickoff: %w", err)
				}
				raw, _ := json.Marshal(map[string]any{"threadId": kickoff.ThreadID, "turnId": kickoff.TurnID, "steerId": kickoff.SteerID})
				if _, err := tx.Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, actor_kind, actor_id,
					actor_name, summary, data, created_at) VALUES ($1,$2,$3,'started_from_chat','user','','','',$4,$5)`,
					uuid.NewString(), id, ws, raw, kickoff.At); err != nil {
					return db.OutcomeState{}, fmt.Errorf("insert outcome kickoff event: %w", err)
				}
			}
			if _, err := tx.Exec(ctx, `INSERT INTO outcome_events (id, outcome_id, workspace_id, kind, actor_kind, actor_name, created_at)
				VALUES ($1,$2,$3,'proposed','bot','Captain',$4)`, uuid.NewString(), id, ws, now); err != nil {
				return db.OutcomeState{}, err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO outcome_requests (id, outcome_id, workspace_id, kind, state, thread_id)
				VALUES ($1,$2,$3,'approve','pending',$4)`, uuid.NewString(), id, ws, captainID); err != nil {
				return db.OutcomeState{}, err
			}
			if err := tx.Commit(ctx); err != nil {
				return db.OutcomeState{}, err
			}
			return f.store.GetOutcome(ctx, ws, id)
		}

		st, err := runTx()
		if err != nil {
			// Exact f1deb8f8 error path: unmapped error -> handleDBError -> HTTP 500 internal_error!
			writeOutcomeError(rec, err, "create outcome failed")
			return rec.Code, protocol.Outcome{}, rec.Body.String()
		}
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(st.Outcome)
		return http.StatusCreated, st.Outcome, buf.String()
	}

	for _, cmdCount := range []int{0, 1, 2} {
		cmdCount := cmdCount
		t.Run(fmt.Sprintf("commands=%d", cmdCount), func(t *testing.T) {
			f := newSharingFixture(t)
			ctx := f.ctx
			captain := f.thread("workspace", true)

			var turnIDs []string
			for i := 0; i < cmdCount; i++ {
				tr, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
					ThreadID: captain.ID, UserID: f.creator.ID,
					UserMessage: fmt.Sprintf("New outcome: goal %d", i+1),
					Intent:      protocol.TurnIntentOutcomeNew, Status: protocol.TurnStatusCompleted,
				})
				if err != nil {
					t.Fatal(err)
				}
				turnIDs = append(turnIDs, tr.ID)
				time.Sleep(15 * time.Millisecond)
			}

			// 3 proposals via the OLD binary (1st pending, 2nd distinct metric, 3rd retry of 2nd metric).
			metrics := []string{"Metric 1", "Metric 2", "Metric 2 retry"}
			for i, m := range metrics {
				status, _, body := legacyCreateProposal(t, f, captain.ID, m)
				if status != http.StatusCreated {
					t.Fatalf("commands=%d proposal #%d (%s): got HTTP %d (%s), want 201 (no 500)", cmdCount, i+1, m, status, body)
				}
			}

			// Verify persisted outcomes, pending approval requests, unique kickoff claims, and matching Activity!
			var totalOutcomes, pendingOutcomes, pendingReqs, totalClaims, distinctClaims, chatEvents, mismatched int
			if err := f.store.Pool().QueryRow(ctx, `
				SELECT
					COUNT(*),
					COUNT(*) FILTER (WHERE status = 'proposed'),
					COUNT(*) FILTER (WHERE kickoff_turn_id <> '' AND status <> 'dismissed'),
					COUNT(DISTINCT (kickoff_turn_id, kickoff_steer_id)) FILTER (WHERE kickoff_turn_id <> '' AND status <> 'dismissed')
				FROM outcomes WHERE captain_id = $1`, captain.ID).
				Scan(&totalOutcomes, &pendingOutcomes, &totalClaims, &distinctClaims); err != nil {
				t.Fatal(err)
			}
			if err := f.store.Pool().QueryRow(ctx, `
				SELECT COUNT(*) FROM outcome_requests r JOIN outcomes o ON o.id = r.outcome_id
				WHERE o.captain_id = $1 AND r.kind = 'approve' AND r.state = 'pending'`, captain.ID).Scan(&pendingReqs); err != nil {
				t.Fatal(err)
			}
			if err := f.store.Pool().QueryRow(ctx, `
				SELECT COUNT(*) FROM outcome_events e JOIN outcomes o ON o.id = e.outcome_id
				WHERE o.captain_id = $1 AND e.kind = 'started_from_chat'`, captain.ID).Scan(&chatEvents); err != nil {
				t.Fatal(err)
			}
			if err := f.store.Pool().QueryRow(ctx, `
				SELECT COUNT(*) FROM outcomes o
				WHERE o.captain_id = $1 AND o.status <> 'dismissed'
				  AND (
					(o.kickoff_turn_id <> '' AND (
						SELECT COUNT(*) FROM outcome_events e
						WHERE e.outcome_id = o.id AND e.kind = 'started_from_chat'
						  AND e.data->>'turnId' = o.kickoff_turn_id
						  AND COALESCE(e.data->>'steerId', '') = o.kickoff_steer_id
					) <> 1)
					OR (o.kickoff_turn_id = '' AND EXISTS (
						SELECT 1 FROM outcome_events e WHERE e.outcome_id = o.id AND e.kind = 'started_from_chat'
					))
				  )`, captain.ID).Scan(&mismatched); err != nil {
				t.Fatal(err)
			}

			if totalOutcomes != 3 || pendingOutcomes != 3 || pendingReqs != 3 {
				t.Fatalf("commands=%d: outcomes=%d pending=%d pendingReqs=%d, want 3/3/3", cmdCount, totalOutcomes, pendingOutcomes, pendingReqs)
			}
			if totalClaims != cmdCount || distinctClaims != cmdCount || chatEvents != cmdCount || mismatched != 0 {
				t.Fatalf("commands=%d: claims=%d distinct=%d chatEvents=%d mismatched=%d, want %d/%d/%d/0",
					cmdCount, totalClaims, distinctClaims, chatEvents, mismatched, cmdCount, cmdCount, cmdCount)
			}
			// Every command turn was claimed by exactly one outcome.
			for _, tid := range turnIDs {
				var n int
				if err := f.store.Pool().QueryRow(ctx, `
					SELECT COUNT(*) FROM outcomes WHERE captain_id = $1 AND kickoff_turn_id = $2 AND status <> 'dismissed'`,
					captain.ID, tid).Scan(&n); err != nil {
					t.Fatal(err)
				}
				if n != 1 {
					t.Fatalf("commands=%d: kickoff turn %s claimed %d times, want 1", cmdCount, tid, n)
				}
			}
		})
	}
}
