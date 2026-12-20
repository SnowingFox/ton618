package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TestIssuesSecurityAccessControl is the TON-261 P0 regression suite:
//   1. assignedThreadId and link.ThreadID enforce canWriteThread (404 if !canAccessThread, 403 if read-only);
//   2. Issue reads (GET/LIST/events/SubIssues/listOpenIssuesForBot/realtime) enforce captain & thread visibility;
//   3. Issue mutations/deletes/comments/links/unlinks/asks/import-github/POST /threads?issueId enforce
//      captain visibility (404) and write checks (403);
//   4. Turn tokens are scoped to their own captain / assigned issues (including DELETE /issues/{id}/links/{linkId}).
func TestIssuesSecurityAccessControl(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	ws := f.teamWS.ID
	tgt := "tgt-" + ws

	proj, err := f.store.CreateProject(ctx, protocol.Project{
		WorkspaceID: ws, TargetID: tgt, Name: "SecProj " + randomHex(3),
		Cwd: t.TempDir(), IssuePrefix: "SEC",
	})
	if err != nil {
		t.Fatal(err)
	}

	privCap := f.thread("private", true) // creator + editor; viewer & admin cannot see
	wsCap := f.thread("workspace", true) // creator + editor; viewer & admin read-only

	privVictim, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: tgt, ProjectID: proj.ID, CreatedByUserID: f.creator.ID, Visibility: "private",
		Title: "Private Victim Thread", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatal(err)
	}
	wsVictim, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: tgt, ProjectID: proj.ID, CreatedByUserID: f.creator.ID, Visibility: "workspace",
		Title: "Creator Standalone Thread", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle,
	})
	if err != nil {
		t.Fatal(err)
	}
	wsCrew, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: tgt, ProjectID: proj.ID, CreatedByUserID: f.creator.ID, Visibility: "workspace",
		Title: "WS Crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: wsCap.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	otherCap, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: tgt, ProjectID: proj.ID, CreatedByUserID: f.viewer.ID, Visibility: "workspace",
		Title: "Other Captain", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	otherCrew, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws, TargetID: tgt, ProjectID: proj.ID, CreatedByUserID: f.viewer.ID, Visibility: "workspace",
		Title: "Other Crew", Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle, CaptainID: otherCap.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	issueTurn := func(userID, threadID, tag string) string {
		t.Helper()
		tok, err := f.authn.IssueTurnTokenForUser(ctx, ws, userID, threadID, "tu-iss-"+tag+"-"+randomHex(3), "", "", 0)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	wsCapTok := issueTurn(f.creator.ID, wsCap.ID, "wscap")
	wsCrewTok := issueTurn(f.creator.ID, wsCrew.ID, "wscrew")
	otherCapTok := issueTurn(f.viewer.ID, otherCap.ID, "othercap")
	otherCrewTok := issueTurn(f.viewer.ID, otherCrew.ID, "othercrew")

	// Seed issues:
	// - privCapIss: owned by privCap
	// - privThreadIss: captain-less, assigned to privVictim
	// - wsCapIss: owned by wsCap, with a thread link to wsCrew
	// - viewerIss: owned by otherCap (viewer can mutate this, used to test PATCH/link targeting victim threads)
	privCapIss, err := f.store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: ws, ProjectID: proj.ID, CaptainID: privCap.ID,
		Title: "Secret Private Captain Issue", Status: protocol.IssueStatusTodo, Priority: protocol.IssuePriorityUrgent,
	})
	if err != nil {
		t.Fatal(err)
	}
	privThreadIss, err := f.store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: ws, ProjectID: proj.ID, AssignedThreadID: privVictim.ID,
		Title: "Secret Private Thread Issue", Status: protocol.IssueStatusInProgress, Priority: protocol.IssuePriorityHigh,
	})
	if err != nil {
		t.Fatal(err)
	}
	wsCapIss, err := f.store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: ws, ProjectID: proj.ID, CaptainID: wsCap.ID, AssignedThreadID: wsCrew.ID,
		Title: "Workspace Captain Issue", Status: protocol.IssueStatusInProgress, Priority: protocol.IssuePriorityNormal,
	})
	if err != nil {
		t.Fatal(err)
	}
	wsLink, err := f.store.AddIssueLink(ctx, protocol.IssueLink{
		IssueID: wsCapIss.ID, Kind: protocol.IssueLinkPR, PRURL: "https://github.com/acme/demo/pull/1",
	})
	if err != nil {
		t.Fatal(err)
	}
	viewerIss, err := f.store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: ws, ProjectID: proj.ID, CaptainID: otherCap.ID,
		Title: "Viewer Own Issue", Status: protocol.IssueStatusTodo, Priority: protocol.IssuePriorityNormal,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. assignedThreadId and link.ThreadID enforce canWriteThread (404 if !canAccessThread, 403 if read-only).
	for _, caller := range []struct {
		name, tok, wsHeader string
	}{
		{"viewer", f.viewerTok, ws},
		{"non-editor admin", f.adminTok, ws},
		{"other captain turn token", otherCapTok, ""},
		{"other crew turn token", otherCrewTok, ""},
	} {
		// Private victim thread -> 404 on create, update, link (both code and UUID).
		for _, ref := range []string{privVictim.Code, privVictim.ID, "TH-777777"} {
			if r := f.do(caller.tok, caller.wsHeader, http.MethodPost, "/api/issues", map[string]any{
				"title": "Inject private", "assignedThreadId": ref,
			}); r.Code != http.StatusNotFound {
				t.Fatalf("%s POST /api/issues assignedThreadId=%s: got %d %s, want 404", caller.name, ref, r.Code, r.Body)
			}
			if caller.tok != f.adminTok { // admin doesn't own viewerIss
				if r := f.do(caller.tok, caller.wsHeader, http.MethodPatch, "/api/issues/"+viewerIss.Code, map[string]any{
					"assignedThreadId": ref,
				}); r.Code != http.StatusNotFound {
					t.Fatalf("%s PATCH assignedThreadId=%s: got %d %s, want 404", caller.name, ref, r.Code, r.Body)
				}
				if r := f.do(caller.tok, caller.wsHeader, http.MethodPost, "/api/issues/"+viewerIss.Code+"/links", map[string]any{
					"kind": "thread", "threadId": ref,
				}); r.Code != http.StatusNotFound {
					t.Fatalf("%s POST link threadId=%s: got %d %s, want 404", caller.name, ref, r.Code, r.Body)
				}
			}
		}
		// Workspace-visible read-only victim thread -> 403 on create, update, link!
		if r := f.do(caller.tok, caller.wsHeader, http.MethodPost, "/api/issues", map[string]any{
			"title": "Inject ws thread", "assignedThreadId": wsVictim.Code,
		}); r.Code != http.StatusForbidden {
			t.Fatalf("%s POST /api/issues assignedThreadId=wsVictim: got %d %s, want 403", caller.name, r.Code, r.Body)
		}
		if caller.tok != f.adminTok {
			if r := f.do(caller.tok, caller.wsHeader, http.MethodPatch, "/api/issues/"+viewerIss.Code, map[string]any{
				"assignedThreadId": wsVictim.Code,
			}); r.Code != http.StatusForbidden {
				t.Fatalf("%s PATCH assignedThreadId=wsVictim: got %d %s, want 403", caller.name, r.Code, r.Body)
			}
			if r := f.do(caller.tok, caller.wsHeader, http.MethodPost, "/api/issues/"+viewerIss.Code+"/links", map[string]any{
				"kind": "thread", "threadId": wsVictim.Code,
			}); r.Code != http.StatusForbidden {
				t.Fatalf("%s POST link threadId=wsVictim: got %d %s, want 403", caller.name, r.Code, r.Body)
			}
		}
	}
	// Even creator's own captain turn token CANNOT assign/link creator's unrelated standalone thread!
	if r := f.do(wsCapTok, "", http.MethodPost, "/api/issues", map[string]any{
		"title": "Captain tries standalone thread", "captainId": wsCap.ID, "assignedThreadId": wsVictim.Code,
	}); r.Code != http.StatusForbidden {
		t.Fatalf("wsCapTok assign unrelated standalone thread: got %d %s, want 403", r.Code, r.Body)
	}
	// Legitimate: wsCapTok assigns/links its own crew thread; wsCrewTok links itself.
	if r := f.do(wsCapTok, "", http.MethodPost, "/api/issues", map[string]any{
		"title": "Legit crew task", "captainId": wsCap.ID, "assignedThreadId": wsCrew.Code,
	}); r.Code != http.StatusCreated {
		t.Fatalf("wsCapTok create issue for own crew: got %d %s, want 201", r.Code, r.Body)
	}
	if r := f.do(wsCrewTok, "", http.MethodPost, "/api/issues/"+wsCapIss.Code+"/links", map[string]any{
		"kind": "thread", "threadId": wsCrew.Code,
	}); r.Code != http.StatusCreated {
		t.Fatalf("wsCrewTok link self: got %d %s, want 201", r.Code, r.Body)
	}

	// 2. Captain & thread visibility on reads (GET/LIST/events/listOpenIssuesForBot/realtime).
	for _, who := range []struct {
		name, tok, wsHeader string
	}{
		{"viewer", f.viewerTok, ws},
		{"non-editor admin", f.adminTok, ws},
		{"other captain turn token", otherCapTok, ""},
		{"outsider", f.outsideTok, f.otherWS.ID},
	} {
		for _, secret := range []protocol.Issue{privCapIss, privThreadIss} {
			if r := f.do(who.tok, who.wsHeader, http.MethodGet, "/api/issues/"+secret.Code, nil); r.Code != http.StatusNotFound {
				t.Fatalf("%s GET %s: got %d %s, want 404", who.name, secret.Code, r.Code, r.Body)
			}
			if r := f.do(who.tok, who.wsHeader, http.MethodGet, "/api/issues/"+secret.ID+"/events", nil); r.Code != http.StatusNotFound {
				t.Fatalf("%s GET %s/events: got %d %s, want 404", who.name, secret.Code, r.Code, r.Body)
			}
		}
		for _, listPath := range []string{
			"/api/issues",
			"/api/issues?projectId=" + proj.ID,
			"/api/issues?captainId=" + privCap.ID,
			"/api/issues?captainId=" + privCap.Code,
			"/api/issues?parentIssueId=" + privCapIss.ID,
		} {
			r := f.do(who.tok, who.wsHeader, http.MethodGet, listPath, nil)
			if r.Code != http.StatusOK {
				t.Fatalf("%s GET %s: got %d", who.name, listPath, r.Code)
			}
			var items []protocol.Issue
			_ = json.Unmarshal(r.Body.Bytes(), &items)
			for _, it := range items {
				if it.ID == privCapIss.ID || it.ID == privThreadIss.ID {
					t.Fatalf("%s leaked private issue %s via %s", who.name, it.Code, listPath)
				}
			}
		}
	}
	// Defense in depth: a private sub-issue or private thread link attached to a visible workspace
	// issue is filtered/redacted on GET /api/issues/{id} for non-editors.
	if _, err := f.store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: ws, ProjectID: proj.ID, CaptainID: privCap.ID, ParentIssueID: wsCapIss.ID,
		Title: "Secret Sub-Issue", Status: protocol.IssueStatusTodo, Priority: protocol.IssuePriorityNormal,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.AddIssueLink(ctx, protocol.IssueLink{
		IssueID: wsCapIss.ID, Kind: protocol.IssueLinkThread, ThreadID: privVictim.ID,
	}); err != nil {
		t.Fatal(err)
	}
	detailRec := f.do(f.viewerTok, ws, http.MethodGet, "/api/issues/"+wsCapIss.Code, nil)
	if detailRec.Code != http.StatusOK {
		t.Fatalf("viewer GET wsCapIss detail: %d %s", detailRec.Code, detailRec.Body)
	}
	if strings.Contains(detailRec.Body.String(), "Secret Sub-Issue") || strings.Contains(detailRec.Body.String(), "Private Victim Thread") {
		t.Fatalf("viewer GET wsCapIss leaked private sub-issue or private thread link: %s", detailRec.Body)
	}

	// Editor of privCap CAN see privCapIss.
	if r := f.do(f.editorTok, ws, http.MethodGet, "/api/issues/"+privCapIss.Code, nil); r.Code != http.StatusOK {
		t.Fatalf("editor GET privCapIss: got %d %s, want 200", r.Code, r.Body)
	}
	// listOpenIssuesForBot for otherCap on shared project MUST NOT leak privCapIss or privThreadIss!
	botOpen, err := f.srv.listOpenIssuesForBot(ctx, ws, proj.ID, otherCap.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range botOpen {
		if it.ID == privCapIss.ID || it.ID == privThreadIss.ID {
			t.Fatalf("listOpenIssuesForBot leaked private issue %s into otherCap preamble", it.Code)
		}
	}
	// issueEvent scopes private captain & private assigned-thread issue events via ScopeToThread.
	evPrivCap, ok := f.srv.issueEvent(ctx, "issue.updated", privCapIss.ID, &privCapIss, nil)
	if !ok || len(evPrivCap.OnlyUserIDs) != 2 {
		t.Fatalf("private captain issueEvent: ok=%v audience=%v, want [creator, editor]", ok, evPrivCap.OnlyUserIDs)
	}
	evPrivTh, ok := f.srv.issueEvent(ctx, "issue.updated", privThreadIss.ID, &privThreadIss, nil)
	if !ok || len(evPrivTh.OnlyUserIDs) != 1 || evPrivTh.OnlyUserIDs[0] != f.creator.ID {
		t.Fatalf("private thread issueEvent: ok=%v audience=%v, want [creator]", ok, evPrivTh.OnlyUserIDs)
	}

	// 3. Write checks on mutations, deletes, links, unlinks, comments, asks, import-github, and POST /threads?issueId.
	for _, who := range []struct {
		name, tok string
	}{
		{"viewer", f.viewerTok},
		{"non-editor admin", f.adminTok},
	} {
		// On workspace captain issue -> 403 Forbidden
		for _, tc := range []struct {
			name, method, path string
			body               any
		}{
			{"create on wsCap", http.MethodPost, "/api/issues", map[string]any{"title": "Inject", "captainId": wsCap.ID}},
			{"import-github on wsCap", http.MethodPost, "/api/issues/import-github", map[string]any{"projectId": proj.ID, "captainId": wsCap.ID}},
			{"patch wsCapIss", http.MethodPatch, "/api/issues/" + wsCapIss.Code, map[string]any{"title": "Hijacked"}},
			{"delete wsCapIss", http.MethodDelete, "/api/issues/" + wsCapIss.Code, nil},
			{"add PR link", http.MethodPost, "/api/issues/" + wsCapIss.Code + "/links", map[string]any{"kind": "pr", "prUrl": "https://github.com/acme/demo/pull/99"}},
			{"remove link", http.MethodDelete, "/api/issues/" + wsCapIss.Code + "/links/" + wsLink.ID, nil},
			{"comment", http.MethodPost, "/api/issues/" + wsCapIss.Code + "/comments", map[string]any{"body": "Injected comment"}},
			{"ask", http.MethodPost, "/api/issues/" + wsCapIss.Code + "/ask", map[string]any{"question": "Hijack?"}},
			{"spawn thread on issue", http.MethodPost, "/api/threads", map[string]any{"targetId": tgt, "title": "Steal", "issueId": wsCapIss.Code}},
		} {
			if r := f.do(who.tok, ws, tc.method, tc.path, tc.body); r.Code != http.StatusForbidden {
				t.Fatalf("%s %s: got %d %s, want 403", who.name, tc.name, r.Code, r.Body)
			}
		}
		// On private captain issue -> 404 Not Found
		for _, tc := range []struct {
			name, method, path string
			body               any
		}{
			{"create on privCap", http.MethodPost, "/api/issues", map[string]any{"title": "Inject", "captainId": privCap.ID}},
			{"patch privCapIss", http.MethodPatch, "/api/issues/" + privCapIss.Code, map[string]any{"title": "Hijacked"}},
			{"delete privCapIss", http.MethodDelete, "/api/issues/" + privCapIss.Code, nil},
			{"comment privCapIss", http.MethodPost, "/api/issues/" + privCapIss.Code + "/comments", map[string]any{"body": "Probe"}},
			{"spawn thread on privCapIss", http.MethodPost, "/api/threads", map[string]any{"targetId": tgt, "title": "Steal", "issueId": privCapIss.Code}},
		} {
			if r := f.do(who.tok, ws, tc.method, tc.path, tc.body); r.Code != http.StatusNotFound {
				t.Fatalf("%s %s: got %d %s, want 404", who.name, tc.name, r.Code, r.Body)
			}
		}
	}

	// 4. Turn tokens scoped to own captain / assigned issues (including auth_middleware DELETE /links fix!).
	for _, tok := range []struct {
		name, val string
	}{
		{"otherCapTok", otherCapTok},
		{"otherCrewTok", otherCrewTok},
	} {
		for _, tc := range []struct {
			name, method, path string
			body               any
			want               int
		}{
			{"create on wsCap", http.MethodPost, "/api/issues", map[string]any{"title": "X", "captainId": wsCap.ID}, http.StatusForbidden},
			{"patch wsCapIss", http.MethodPatch, "/api/issues/" + wsCapIss.Code, map[string]any{"status": "done"}, http.StatusForbidden},
			{"comment wsCapIss", http.MethodPost, "/api/issues/" + wsCapIss.Code + "/comments", map[string]any{"body": "hi"}, http.StatusForbidden},
			{"ask wsCapIss", http.MethodPost, "/api/issues/" + wsCapIss.Code + "/ask", map[string]any{"question": "hi?"}, http.StatusForbidden},
			{"link PR on wsCapIss", http.MethodPost, "/api/issues/" + wsCapIss.Code + "/links", map[string]any{"kind": "pr", "prUrl": "https://github.com/acme/demo/pull/2"}, http.StatusForbidden},
			{"unlink on wsCapIss", http.MethodDelete, "/api/issues/" + wsCapIss.Code + "/links/" + wsLink.ID, nil, http.StatusForbidden},
			{"delete wsCapIss", http.MethodDelete, "/api/issues/" + wsCapIss.Code, nil, http.StatusForbidden},
			{"patch privCapIss", http.MethodPatch, "/api/issues/" + privCapIss.Code, map[string]any{"status": "done"}, http.StatusNotFound},
			{"unlink on privCapIss", http.MethodDelete, "/api/issues/" + privCapIss.Code + "/links/any", nil, http.StatusForbidden},
		} {
			if r := f.do(tok.val, "", tc.method, tc.path, tc.body); r.Code != tc.want {
				t.Fatalf("%s %s: got %d %s, want %d", tok.name, tc.name, r.Code, r.Body, tc.want)
			}
		}
	}

	// Crew cannot reassign its issue's captainId away from its captain.
	if r := f.do(wsCrewTok, "", http.MethodPatch, "/api/issues/"+wsCapIss.Code, map[string]any{"captainId": nil}); r.Code != http.StatusForbidden {
		t.Fatalf("wsCrewTok clear captainId: got %d %s, want 403", r.Code, r.Body)
	}

	// Legitimate captain & crew issue workflows continue working cleanly!
	if r := f.do(wsCrewTok, "", http.MethodPatch, "/api/issues/"+wsCapIss.Code, map[string]any{"status": "in_review"}); r.Code != http.StatusOK {
		t.Fatalf("wsCrewTok patch own captain issue: got %d %s, want 200", r.Code, r.Body)
	}
	if r := f.do(wsCrewTok, "", http.MethodPost, "/api/issues/"+wsCapIss.Code+"/comments", map[string]any{"body": "Ready for review"}); r.Code != http.StatusCreated {
		t.Fatalf("wsCrewTok comment own captain issue: got %d %s, want 201", r.Code, r.Body)
	}
	if r := f.do(wsCapTok, "", http.MethodDelete, "/api/issues/"+wsCapIss.Code+"/links/"+wsLink.ID, nil); r.Code != http.StatusNoContent {
		t.Fatalf("wsCapTok unlink own issue link: got %d %s, want 204", r.Code, r.Body)
	}
	// Editor of privCap can edit and delete privCapIss.
	if r := f.do(f.editorTok, ws, http.MethodPatch, "/api/issues/"+privCapIss.Code, map[string]any{"status": "done"}); r.Code != http.StatusOK {
		t.Fatalf("editor patch privCapIss: got %d %s, want 200", r.Code, r.Body)
	}
	if r := f.do(f.editorTok, ws, http.MethodDelete, "/api/issues/"+privCapIss.Code, nil); r.Code != http.StatusNoContent {
		t.Fatalf("editor delete privCapIss: got %d %s, want 204", r.Code, r.Body)
	}

	_ = strings.TrimSpace
}
