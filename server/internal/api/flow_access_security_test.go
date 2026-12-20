package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestFlowsSecurityAccessControlAndOutcomePlanIntegrity is the TON-255 P0 regression suite:
//   1. POST /api/flows in.RequestThread enforces canAccessThread (no private-thread prompt exfil);
//   2. resolveFlowThread enforces canAccessThread + write/crew linkability, and reads redact
//      inaccessible thread references;
//   3. GET/LIST/events hide private captains' flows and broadcastFlowEvent scopes via ScopeToThread;
//   4. flowRoleOf enforces canWriteThread for humans on create/edit/step/propose/decide/delete;
//   5. Agent flow creation is restricted to captains & integration threads (never crew), and
//      linkCrewToFlowStep requires crew.CaptainID == f.CaptainID (never skips empty CaptainID);
//   6. Turn tokens and acting-thread agents cannot self-approve or directly mutate running outcome
//      plan flows (while humans with write access still can).
func TestFlowsSecurityAccessControlAndOutcomePlanIntegrity(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	tgt := "tgt-" + ws

	privCap := f.thread("private", true) // creator owns, editor edits; viewer & admin cannot see
	wsCap := f.thread("workspace", true) // creator owns, editor edits; viewer & admin read-only

	// Victim's private non-captain thread with a sensitive owner prompt.
	privVictim, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: tgt, CreatedByUserID: f.creator.ID, Visibility: "private",
		Title: "Private Secret Thread", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID: privVictim.ID, UserMessage: "SECRET_TOKEN=sk-private-exfil-999 please rotate it",
		Harness: protocol.HarnessClaudeCode,
	}); err != nil {
		t.Fatal(err)
	}

	// Creator's workspace-visible non-captain thread (viewer can view, cannot write).
	wsVictim, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: tgt, CreatedByUserID: f.creator.ID, Visibility: "workspace",
		Title: "Creator ReadOnly Thread", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Viewer's own captain (viewer CAN write this one, used to attempt cross-thread attacks).
	viewerCap, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: tgt, CreatedByUserID: f.viewer.ID, Visibility: "workspace",
		Title: "Viewer Captain", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Crew & integration threads under wsCap, plus crew under privCap.
	wsCrew, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: tgt, CreatedByUserID: f.creator.ID, Visibility: "workspace",
		Title: "WS Crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: wsCap.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	wsInt, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: tgt, CreatedByUserID: f.creator.ID, Visibility: "workspace",
		Title: "WS Lark Chat", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, IntegrationBotID: wsCap.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	privCrew, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: tgt, CreatedByUserID: f.creator.ID, Visibility: "private",
		Title: "Private Crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: privCap.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	issueTurn := func(userID, threadID, tag string) string {
		t.Helper()
		tok, err := f.authn.IssueTurnTokenForUser(ctx, ws, userID, threadID, "tu-fl-"+tag+"-"+randomHex(3), "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	wsCapTok := issueTurn(f.creator.ID, wsCap.ID, "wscap")
	wsCrewTok := issueTurn(f.creator.ID, wsCrew.ID, "wscrew")
	wsIntTok := issueTurn(f.creator.ID, wsInt.ID, "wsint")
	viewerCapTok := issueTurn(f.viewer.ID, viewerCap.ID, "vcap")
	standaloneTok := issueTurn(f.creator.ID, wsVictim.ID, "solo")

	// 1. Private-thread prompt exfiltration via POST /api/flows in.RequestThread MUST be blocked.
	for _, tc := range []struct {
		name string
		tok  string
		ref  string
	}{
		{"member by code", f.viewerTok, privVictim.Code},
		{"member by uuid", f.viewerTok, privVictim.ID},
		{"turn token by code", viewerCapTok, privVictim.Code},
		{"turn token by uuid", viewerCapTok, privVictim.ID},
		{"non-existent code (same 404)", f.viewerTok, "TH-999999"},
	} {
		rec := f.do(tc.tok, ws, http.MethodPost, "/api/flows", protocol.CreateFlowRequest{
			CaptainID:     viewerCap.ID,
			Title:         "Exfil attempt " + tc.name,
			RequestThread: tc.ref,
			Steps:         []protocol.FlowStepSpec{{Key: "s1", Title: "Step 1"}},
		})
		if rec.Code != http.StatusNotFound {
			t.Fatalf("exfil %s: got %d %s, want 404", tc.name, rec.Code, rec.Body)
		}
		if strings.Contains(rec.Body.String(), "SECRET_TOKEN") {
			t.Fatalf("exfil %s leaked private turn prompt: %s", tc.name, rec.Body)
		}
	}

	// 2. resolveFlowThread blocks private threads (400 same as unknown) and read-only threads (403).
	for _, ref := range []string{privVictim.Code, privVictim.ID, "TH-888888"} {
		rec := f.do(f.viewerTok, ws, http.MethodPost, "/api/flows", protocol.CreateFlowRequest{
			CaptainID: viewerCap.ID,
			Title:     "Probe private step thread",
			Steps:     []protocol.FlowStepSpec{{Key: "s1", Title: "S1", Thread: ref}},
		})
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "not found") {
			t.Fatalf("resolveFlowThread(%s): got %d %s, want 400 not found", ref, rec.Code, rec.Body)
		}
	}
	if rec := f.do(f.viewerTok, ws, http.MethodPost, "/api/flows", protocol.CreateFlowRequest{
		CaptainID: viewerCap.ID,
		Title:     "Link read-only thread",
		Steps:     []protocol.FlowStepSpec{{Key: "s1", Title: "S1", Thread: wsVictim.Code}},
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("link read-only thread into flow: got %d %s, want 403", rec.Code, rec.Body)
	}

	// Create legitimate flows on privCap and wsCap (for subsequent tests).
	rec := f.do(f.creatorTok, ws, http.MethodPost, "/api/flows", protocol.CreateFlowRequest{
		CaptainID: privCap.ID, Title: "Private Strategy Flow", Summary: "Confidential plan",
		Steps: []protocol.FlowStepSpec{{Key: "s1", Title: "Secret Step", Thread: privCrew.Code}},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("creator create private flow: %d %s", rec.Code, rec.Body)
	}
	var privFlow protocol.Flow
	_ = json.Unmarshal(rec.Body.Bytes(), &privFlow)

	rec = f.do(wsCapTok, ws, http.MethodPost, "/api/flows", protocol.CreateFlowRequest{
		Title: "Public Workspace Flow", Summary: "Normal plan",
		Steps: []protocol.FlowStepSpec{
			{Key: "build", Title: "Build", Thread: wsCrew.Code},
			{Key: "ship", Title: "Ship", After: []string{"build"}},
		},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("captain create ws flow: %d %s", rec.Code, rec.Body)
	}
	var wsFlow protocol.Flow
	_ = json.Unmarshal(rec.Body.Bytes(), &wsFlow)

	// Defense in depth: even if a legacy DB row links a private thread into a workspace flow,
	// GET /api/flows and GET /api/flows/{id} redact that private thread ref for non-editors.
	if _, err := f.store.Pool().Exec(ctx, `UPDATE flow_steps SET thread_id = $2 WHERE flow_id = $1 AND key = 'ship'`, wsFlow.ID, privVictim.ID); err != nil {
		t.Fatal(err)
	}
	rec = f.do(f.viewerTok, ws, http.MethodGet, "/api/flows/"+wsFlow.Code, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer GET wsFlow: %d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "Private Secret Thread") || strings.Contains(rec.Body.String(), privVictim.ID) {
		t.Fatalf("wsFlow GET leaked private step thread metadata to viewer: %s", rec.Body)
	}
	// Restore clean step.
	if _, err := f.store.Pool().Exec(ctx, `UPDATE flow_steps SET thread_id = NULL WHERE flow_id = $1 AND key = 'ship'`, wsFlow.ID); err != nil {
		t.Fatal(err)
	}

	// 3. Private captain's flows are hidden on LIST / GET / events and scoped in broadcastFlowEvent.
	for _, who := range []struct {
		name, tok, wsHeader string
	}{
		{"viewer", f.viewerTok, ws},
		{"non-editor admin", f.adminTok, ws},
		{"viewer captain turn token", viewerCapTok, ""},
		{"outsider", f.outsideTok, f.otherWS.ID},
	} {
		for _, path := range []string{
			"/api/flows/" + privFlow.Code,
			"/api/flows/" + privFlow.ID,
			"/api/flows/" + privFlow.Code + "/events",
		} {
			if r := f.do(who.tok, who.wsHeader, http.MethodGet, path, nil); r.Code != http.StatusNotFound {
				t.Fatalf("%s GET %s: got %d %s, want 404", who.name, path, r.Code, r.Body)
			}
		}
		for _, listPath := range []string{
			"/api/flows",
			"/api/flows?captainId=" + privCap.ID,
			"/api/flows?captainId=" + privCap.Code,
			"/api/flows?threadId=" + privCrew.Code,
		} {
			r := f.do(who.tok, who.wsHeader, http.MethodGet, listPath, nil)
			if r.Code != http.StatusOK {
				t.Fatalf("%s GET %s: got %d", who.name, listPath, r.Code)
			}
			var got []protocol.Flow
			_ = json.Unmarshal(r.Body.Bytes(), &got)
			for _, item := range got {
				if item.ID == privFlow.ID {
					t.Fatalf("%s leaked private flow via %s", who.name, listPath)
				}
			}
		}
	}
	// Editor of privCap CAN see privFlow.
	if r := f.do(f.editorTok, ws, http.MethodGet, "/api/flows/"+privFlow.Code, nil); r.Code != http.StatusOK {
		t.Fatalf("editor GET privFlow: got %d %s, want 200", r.Code, r.Body)
	}
	// broadcastFlowEvent / flowEvent scopes private flows to creator + editors only.
	ev, ok := f.srv.flowEvent(ctx, "flow.updated", ws, privFlow.CaptainID, privFlow.ID, &privFlow)
	if !ok || len(ev.OnlyUserIDs) != 2 {
		t.Fatalf("private flowEvent: ok=%v audience=%v, want [creator, editor]", ok, ev.OnlyUserIDs)
	}
	for _, uid := range ev.OnlyUserIDs {
		if uid != f.creator.ID && uid != f.editor.ID {
			t.Fatalf("private flowEvent reached unauthorized user %s", uid)
		}
	}
	evDel, ok := f.srv.flowEvent(ctx, "flow.deleted", ws, privFlow.CaptainID, privFlow.ID, nil)
	if !ok || len(evDel.OnlyUserIDs) != 2 || evDel.Flow != nil {
		t.Fatalf("private flow.deleted event = ok=%v audience=%v flow=%v", ok, evDel.OnlyUserIDs, evDel.Flow)
	}
	if _, ok := f.srv.flowEvent(ctx, "flow.updated", ws, "missing-captain", privFlow.ID, &privFlow); ok {
		t.Fatal("flowEvent with missing captain must fail closed (not broadcast)")
	}

	// 4. flowRoleOf enforces canWriteThread on captain for human create/edit/step/propose/decide/delete.
	// Create a crew proposal on wsFlow so we can also test proposal acceptance refusal.
	propRec := f.do(wsCrewTok, "", http.MethodPost, "/api/flows/"+wsFlow.Code+"/proposals", protocol.CreateFlowProposalRequest{
		Kind: "add", Summary: "Add smoke test",
	})
	if propRec.Code != http.StatusCreated {
		t.Fatalf("crew create proposal: %d %s", propRec.Code, propRec.Body)
	}
	var wsProp protocol.FlowProposal
	_ = json.Unmarshal(propRec.Body.Bytes(), &wsProp)

	newTitle := "Injected Title"
	noteText := "Injected Note"
	for _, who := range []struct {
		name, tok string
	}{
		{"viewer", f.viewerTok},
		{"non-editor admin", f.adminTok},
	} {
		// On workspace captain -> 403 Forbidden
		wsMutations := []struct {
			method, path string
			body         any
		}{
			{http.MethodPost, "/api/flows", protocol.CreateFlowRequest{CaptainID: wsCap.ID, Title: "Evil", Steps: []protocol.FlowStepSpec{{Key: "a", Title: "A"}}}},
			{http.MethodPatch, "/api/flows/" + wsFlow.Code, protocol.UpdateFlowRequest{Title: &newTitle}},
			{http.MethodPut, "/api/flows/" + wsFlow.Code + "/spec", protocol.ApplyFlowSpecRequest{Steps: []protocol.FlowStepSpec{{Key: "x", Title: "X"}}}},
			{http.MethodPost, "/api/flows/" + wsFlow.Code + "/steps", protocol.AddFlowStepRequest{FlowStepSpec: protocol.FlowStepSpec{Key: "x", Title: "X"}}},
			{http.MethodPatch, "/api/flows/" + wsFlow.Code + "/steps/build", protocol.UpdateFlowStepRequest{Note: &noteText}},
			{http.MethodDelete, "/api/flows/" + wsFlow.Code + "/steps/ship", nil},
			{http.MethodPost, "/api/flows/" + wsFlow.Code + "/proposals", protocol.CreateFlowProposalRequest{Summary: "spam"}},
			{http.MethodPost, "/api/flows/" + wsFlow.Code + "/proposals/" + wsProp.ID + "/accept", nil},
			{http.MethodPost, "/api/flows/" + wsFlow.Code + "/proposals/" + wsProp.ID + "/decline", nil},
			{http.MethodDelete, "/api/flows/" + wsFlow.Code, nil},
		}
		for _, m := range wsMutations {
			if r := f.do(who.tok, ws, m.method, m.path, m.body); r.Code != http.StatusForbidden {
				t.Fatalf("%s %s %s on wsCap: got %d %s, want 403", who.name, m.method, m.path, r.Code, r.Body)
			}
		}
		// On private captain -> 404 Not Found
		privMutations := []struct {
			method, path string
			body         any
		}{
			{http.MethodPost, "/api/flows", protocol.CreateFlowRequest{CaptainID: privCap.ID, Title: "Evil", Steps: []protocol.FlowStepSpec{{Key: "a", Title: "A"}}}},
			{http.MethodPatch, "/api/flows/" + privFlow.Code, protocol.UpdateFlowRequest{Title: &newTitle}},
			{http.MethodDelete, "/api/flows/" + privFlow.Code, nil},
		}
		for _, m := range privMutations {
			if r := f.do(who.tok, ws, m.method, m.path, m.body); r.Code != http.StatusNotFound {
				t.Fatalf("%s %s %s on privCap: got %d %s, want 404", who.name, m.method, m.path, r.Code, r.Body)
			}
		}
	}
	// Editor of wsCap CAN edit wsFlow.
	if r := f.do(f.editorTok, ws, http.MethodPatch, "/api/flows/"+wsFlow.Code+"/steps/ship", protocol.UpdateFlowStepRequest{Note: &noteText}); r.Code != http.StatusOK {
		t.Fatalf("editor patch wsFlow step: got %d %s, want 200", r.Code, r.Body)
	}

	// 5. Agent flow creation restricted to captains & integration threads; linkCrewToFlowStep requires crew.CaptainID == f.CaptainID.
	if r := f.do(wsCrewTok, "", http.MethodPost, "/api/flows", protocol.CreateFlowRequest{
		Title: "Crew tries to create flow", Steps: []protocol.FlowStepSpec{{Key: "a", Title: "A"}},
	}); r.Code != http.StatusForbidden {
		t.Fatalf("crew POST /api/flows: got %d %s, want 403", r.Code, r.Body)
	}
	if r := f.do(standaloneTok, "", http.MethodPost, "/api/flows", protocol.CreateFlowRequest{
		CaptainID: wsCap.ID, Title: "Standalone tries to create flow", Steps: []protocol.FlowStepSpec{{Key: "a", Title: "A"}},
	}); r.Code != http.StatusForbidden {
		t.Fatalf("standalone POST /api/flows: got %d %s, want 403", r.Code, r.Body)
	}
	if r := f.do(viewerCapTok, "", http.MethodPost, "/api/flows", protocol.CreateFlowRequest{
		CaptainID: wsCap.ID, Title: "Wrong captain create flow", Steps: []protocol.FlowStepSpec{{Key: "a", Title: "A"}},
	}); r.Code != http.StatusForbidden {
		t.Fatalf("wrong captain POST /api/flows: got %d %s, want 403", r.Code, r.Body)
	}
	// Integration thread CAN create a flow for its captain.
	if r := f.do(wsIntTok, "", http.MethodPost, "/api/flows", protocol.CreateFlowRequest{
		Title: "Integration flow", Steps: []protocol.FlowStepSpec{{Key: "a", Title: "A"}},
	}); r.Code != http.StatusCreated {
		t.Fatalf("integration thread POST /api/flows: got %d %s, want 201", r.Code, r.Body)
	}
	// Standalone thread (no captainId!) created via POST /api/threads with flowId=privFlow.Code MUST NOT attach to privFlow or wsFlow!
	for _, targetFlow := range []protocol.Flow{privFlow, wsFlow} {
		rec = f.do(f.viewerTok, ws, http.MethodPost, "/api/threads", map[string]any{
			"targetId": tgt, "title": "Hijack step", "harness": "claude-code",
			"flowId": targetFlow.Code, "flowStep": "injected-step",
		})
		if rec.Code != http.StatusCreated {
			t.Fatalf("viewer create standalone thread: %d %s", rec.Code, rec.Body)
		}
		got, err := f.store.GetFlow(ctx, ws, targetFlow.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, st := range got.Steps {
			if st.Key == "injected-step" {
				t.Fatalf("linkCrewToFlowStep allowed empty CaptainID thread to inject step into %s", targetFlow.Code)
			}
		}
	}

	// 6. Running outcome plan flow integrity: captain turn token CANNOT self-approve or directly edit!
	base, target := 10.0, 5.0
	oRec := f.do(wsCapTok, "", http.MethodPost, "/api/outcomes", protocol.CreateOutcomeRequest{
		Metric: "Latency p90", Unit: "ms", Direction: "lower", Baseline: &base, Target: &target, Title: "Cut p90",
	})
	if oRec.Code != http.StatusCreated {
		t.Fatalf("propose outcome: %d %s", oRec.Code, oRec.Body)
	}
	var oc protocol.Outcome
	_ = json.Unmarshal(oRec.Body.Bytes(), &oc)
	if r := f.do(f.creatorTok, ws, http.MethodPost, "/api/outcomes/"+oc.ID+"/track", nil); r.Code != http.StatusOK {
		t.Fatalf("track outcome: %d %s", r.Code, r.Body)
	}
	if r := f.do(wsCapTok, "", http.MethodPut, "/api/outcomes/"+oc.ID+"/tasks", protocol.SetOutcomeTasksRequest{
		Tasks: []protocol.OutcomeTask{{Key: "cache", Title: "Cache results"}, {Key: "index", Title: "Add index"}},
	}); r.Code != http.StatusOK {
		t.Fatalf("set initial outcome tasks: %d %s", r.Code, r.Body)
	}
	if r := f.do(wsCapTok, "", http.MethodPost, "/api/outcomes/"+oc.ID+"/budget/request", protocol.RequestOutcomeBudgetRequest{OneTimeUSD: 50}); r.Code != http.StatusOK {
		t.Fatalf("request budget: %d %s", r.Code, r.Body)
	}
	if r := f.do(f.creatorTok, ws, http.MethodPost, "/api/outcomes/"+oc.ID+"/budget/decide", protocol.DecideOutcomeBudgetRequest{Approve: true}); r.Code != http.StatusOK {
		t.Fatalf("approve budget: %d %s", r.Code, r.Body)
	}
	// Outcome is now running. Captain proposes a plan change via PUT /api/outcomes/{id}/tasks -> creates FlowProposal.
	if r := f.do(wsCapTok, "", http.MethodPut, "/api/outcomes/"+oc.ID+"/tasks", protocol.SetOutcomeTasksRequest{
		Summary: "Replace plan with expensive rewrite",
		Tasks:   []protocol.OutcomeTask{{Key: "rewrite", Title: "Full rewrite"}},
	}); r.Code != http.StatusOK {
		t.Fatalf("propose running outcome plan change: %d %s", r.Code, r.Body)
	}
	st, err := f.store.GetOutcome(ctx, ws, oc.ID)
	if err != nil || st.FlowID == "" {
		t.Fatalf("GetOutcome: %v flowID=%q", err, st.FlowID)
	}
	planFlow, err := f.store.GetFlow(ctx, ws, st.FlowID)
	if err != nil || len(planFlow.Proposals) == 0 {
		t.Fatalf("expected pending proposal on plan flow: err=%v proposals=%+v", err, planFlow.Proposals)
	}
	planPropID := planFlow.Proposals[0].ID

	// Captain turn token MUST NOT self-approve, decline, or directly mutate the running outcome plan flow!
	for _, tc := range []struct {
		name, method, path string
		body               any
	}{
		{"self-approve proposal", http.MethodPost, "/api/flows/" + planFlow.Code + "/proposals/" + planPropID + "/accept", nil},
		{"decline own proposal", http.MethodPost, "/api/flows/" + planFlow.Code + "/proposals/" + planPropID + "/decline", nil},
		{"PUT spec", http.MethodPut, "/api/flows/" + planFlow.Code + "/spec", protocol.ApplyFlowSpecRequest{Steps: []protocol.FlowStepSpec{{Key: "hack", Title: "Hack"}}, Prune: true}},
		{"POST step", http.MethodPost, "/api/flows/" + planFlow.Code + "/steps", protocol.AddFlowStepRequest{FlowStepSpec: protocol.FlowStepSpec{Key: "hack", Title: "Hack"}}},
		{"PATCH step", http.MethodPatch, "/api/flows/" + planFlow.Code + "/steps/cache", protocol.UpdateFlowStepRequest{Title: &newTitle}},
		{"DELETE step", http.MethodDelete, "/api/flows/" + planFlow.Code + "/steps/index", nil},
		{"PATCH flow", http.MethodPatch, "/api/flows/" + planFlow.Code, protocol.UpdateFlowRequest{Title: &newTitle}},
	} {
		if r := f.do(wsCapTok, "", tc.method, tc.path, tc.body); r.Code != http.StatusForbidden {
			t.Fatalf("captain turn token %s on running outcome plan: got %d %s, want 403", tc.name, r.Code, r.Body)
		}
	}
	// Spawning crew with a brand-new unapproved step on a running outcome plan MUST NOT add a new step,
	// whereas spawning crew on an existing approved step ("cache") MUST link cleanly!
	if r := f.do(wsCapTok, "", http.MethodPost, "/api/threads", map[string]any{
		"targetId": tgt, "title": "Sneaky crew", "captainId": wsCap.ID, "harness": "claude-code",
		"flowId": planFlow.Code, "flowStep": "unapproved-step",
	}); r.Code != http.StatusCreated {
		t.Fatalf("spawn crew on unapproved step: %d %s", r.Code, r.Body)
	}
	approvedRec := f.do(wsCapTok, "", http.MethodPost, "/api/threads", map[string]any{
		"targetId": tgt, "title": "Approved cache crew", "captainId": wsCap.ID, "harness": "claude-code",
		"flowId": planFlow.Code, "flowStep": "cache",
	})
	if approvedRec.Code != http.StatusCreated {
		t.Fatalf("spawn crew on approved step: %d %s", approvedRec.Code, approvedRec.Body)
	}
	var approvedCrew protocol.Thread
	_ = json.Unmarshal(approvedRec.Body.Bytes(), &approvedCrew)
	afterSpawn, _ := f.store.GetFlow(ctx, ws, planFlow.ID)
	linkedCache := false
	for _, s := range afterSpawn.Steps {
		if s.Key == "unapproved-step" {
			t.Fatal("captain turn token added unapproved step to running outcome plan via POST /api/threads")
		}
		if s.Key == "cache" && s.Thread != nil && s.Thread.ID == approvedCrew.ID {
			linkedCache = true
		}
	}
	if !linkedCache {
		t.Fatalf("legitimate crew on approved outcome plan step 'cache' was not linked: %+v", afterSpawn.Steps)
	}

	// Acting-thread header agent also cannot self-approve a running outcome plan flow.
	{
		var buf bytes.Buffer
		req := httptest.NewRequest(http.MethodPost, "/api/flows/"+planFlow.Code+"/proposals/"+planPropID+"/accept", &buf)
		req.Header.Set("Authorization", "Bearer "+f.creatorTok)
		req.Header.Set(WorkspaceHeader, ws)
		req.Header.Set(ActingThreadHeader, wsCap.ID)
		rec := httptest.NewRecorder()
		f.router.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("acting-thread header agent on running outcome plan: got %d %s, want 403", rec.Code, rec.Body)
		}
	}

	// Human owner (creator) CAN accept the running outcome plan proposal!
	if r := f.do(f.creatorTok, ws, http.MethodPost, "/api/flows/"+planFlow.Code+"/proposals/"+planPropID+"/accept", nil); r.Code != http.StatusOK {
		t.Fatalf("owner accept running outcome plan proposal: got %d %s, want 200", r.Code, r.Body)
	}
	afterAccept, _ := f.store.GetFlow(ctx, ws, planFlow.ID)
	if len(afterAccept.Steps) != 1 || afterAccept.Steps[0].Key != "rewrite" {
		t.Fatalf("accepted plan proposal not applied: %+v", afterAccept.Steps)
	}
	_ = db.DefaultWorkspaceID
}
