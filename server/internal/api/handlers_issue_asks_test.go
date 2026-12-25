package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func TestTurnTokenMayCallIssueAsks(t *testing.T) {
	crewScope := TurnScope{ThreadID: "crew-1"}
	capScope := TurnScope{
		ThreadID:  "cap-1",
		Captain:   func() bool { return true },
		OwnsIssue: func(string) bool { return true },
	}

	for _, tc := range []struct {
		name   string
		method string
		path   string
		sc     TurnScope
		want   bool
	}{
		{"crew asks", http.MethodPost, "/api/issues/TON-221/ask", crewScope, true},
		{"captain asks", http.MethodPost, "/api/issues/TON-221/ask", capScope, true},
		{"crew cannot answer", http.MethodPost, "/api/issues/TON-221/answer", crewScope, false},
		{"captain cannot answer", http.MethodPost, "/api/issues/TON-221/answer", capScope, false},
		{"crew cannot answer several", http.MethodPost, "/api/issues/answers", crewScope, false},
		{"captain cannot answer several", http.MethodPost, "/api/issues/answers", capScope, false},
	} {
		if got := TurnTokenMayCall(tc.method, tc.path, tc.sc); got != tc.want {
			t.Errorf("%s: TurnTokenMayCall(%s %s) = %v, want %v", tc.name, tc.method, tc.path, got, tc.want)
		}
	}
}

func TestIssueAsksPermissionsAndWake(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	base := t.TempDir()
	isolatedGit(t, base, "init", "-q") // project threads start only in a Git repository (TON-367)

	provision := func(name string) (protocol.User, protocol.Workspace) {
		t.Helper()
		email := name + "-ask-" + randomHex(4) + "@example.com"
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
			Email: email, Name: name, EmailVerified: true, Provider: "email", ProviderUserID: email,
		})
		if err != nil {
			t.Fatalf("provision %s: %v", name, err)
		}
		return u, ws
	}
	alice, wsA := provision("alice")   // workspace owner + captain creator
	editor, wsE := provision("editor") // editor of alice's captain
	viewer, wsV := provision("viewer") // plain member (read-only on alice's workspace captain)
	other, wsB := provision("other")   // different workspace
	for _, u := range []protocol.User{editor, viewer} {
		if err := store.AddWorkspaceMember(ctx, wsA.ID, u.ID, "member"); err != nil {
			t.Fatalf("add member %s: %v", u.Name, err)
		}
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{wsA.ID, wsE.ID, wsV.ID, wsB.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{alice.ID, editor.ID, viewer.ID, other.ID})
	})

	nodeID := "node-ask-" + randomHex(3)
	if _, err := store.UpsertNode(ctx, protocol.NodeInfo{ID: nodeID, WorkspaceID: wsA.ID, Name: "Node", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline}); err != nil {
		t.Fatal(err)
	}
	tgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{ID: "tgt-ask-" + randomHex(3), WorkspaceID: wsA.ID, NodeID: nodeID, Name: "Target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: base})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := store.CreateProject(ctx, protocol.Project{WorkspaceID: wsA.ID, Name: "AskProj " + randomHex(3), TargetID: tgt.ID, Cwd: base, IssuePrefix: "Q" + strings.ToUpper(randomHex(2))})
	if err != nil {
		t.Fatal(err)
	}

	capTh, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: wsA.ID, TargetID: tgt.ID, ProjectID: proj.ID, Cwd: base,
		Title: "OpsCaptain", Harness: protocol.HarnessCodex, IsCaptain: true, BotHome: filepath.Join(base, "bot-home"),
		CreatedByUserID: alice.ID, Visibility: "workspace", EditorUserIDs: []string{editor.ID},
		RouteID: "subscription:codex", TitleSource: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	crewTh, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: wsA.ID, TargetID: tgt.ID, ProjectID: proj.ID, Cwd: base,
		Title: "StorageCrew", Harness: protocol.HarnessCodex, CaptainID: capTh.ID,
		CreatedByUserID: alice.ID, Visibility: "workspace", EditorUserIDs: []string{editor.ID},
		RouteID: "subscription:codex", TitleSource: "user",
	})
	if err != nil {
		t.Fatal(err)
	}
	privCap, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: wsA.ID, TargetID: tgt.ID, ProjectID: proj.ID, Cwd: base,
		Title: "PrivateCaptain", Harness: protocol.HarnessCodex, IsCaptain: true,
		CreatedByUserID: alice.ID, Visibility: "private",
		RouteID: "subscription:codex", TitleSource: "user",
	})
	if err != nil {
		t.Fatal(err)
	}

	iss, err := store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: wsA.ID, ProjectID: proj.ID, CaptainID: capTh.ID, AssignedThreadID: crewTh.ID,
		Title: "Storage backend choice", Status: protocol.IssueStatusInReview,
	})
	if err != nil {
		t.Fatal(err)
	}
	privIss, err := store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: wsA.ID, ProjectID: proj.ID, CaptainID: privCap.ID,
		Title: "Private secret task", Status: protocol.IssueStatusInProgress,
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)

	calls := make(chan commentWake, 16)
	nodeHub := node.NewNodeHub(wsA.ID, nil)
	nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode(nodeID, wsA.ID, "", filepath.Join(base, "wt")))
	reg := harness.NewRegistry(nil)
	reg.Register(&commentWakeRunner{calls: calls})
	coord := turn.NewCoordinator(store, nodeHub, reg, nil, nil)
	coord.SetCaptainConfig("http://fixture.invalid", nil)
	coord.SetCrewWakeDebounce(10 * time.Second)
	coord.SetStrictNodeTenancy(true)
	coord.SetTurnTokenIssuer(authSvc)
	coord.SetUserRouteResolver(func(context.Context, string, string, string, string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: "subscription:codex"}}
	})
	coord.SetSubscriptionCredentials(&subscriptionsByUser{})
	t.Cleanup(func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(shutCtx)
	})
	h := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, NodeHub: nodeHub, Coordinator: coord, RealtimeHub: realtime.NewHub(store)}).Router()

	session := func(ws, uid string) string {
		t.Helper()
		tok, _, _, err := authSvc.CreateSessionWithKind(ctx, ws, uid, "test", "desktop")
		if err != nil {
			t.Fatalf("session: %v", err)
		}
		return tok
	}
	aliceTok := session(wsA.ID, alice.ID)
	editorTok := session(wsA.ID, editor.ID)
	viewerTok := session(wsA.ID, viewer.ID)
	otherTok := session(wsB.ID, other.ID)
	readKey, err := authSvc.CreateAPIKey(ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: wsA.ID, UserID: alice.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
		auth.CreateAPIKeyInput{Name: "alice-read", Scopes: []auth.Scope{auth.ScopeRead}})
	if err != nil {
		t.Fatal(err)
	}
	crewTurnTok, err := authSvc.IssueTurnTokenForUser(ctx, wsA.ID, alice.ID, crewTh.ID, "tu-crew-ask", "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	capTurnTok, err := authSvc.IssueTurnTokenForUser(ctx, wsA.ID, alice.ID, capTh.ID, "tu-cap-ask", "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}

	do := func(tok, acting, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			if err := json.NewEncoder(&buf).Encode(body); err != nil {
				t.Fatal(err)
			}
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		if acting != "" {
			req.Header.Set(ActingThreadHeader, acting)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	// 1. Read-only API key cannot ask.
	if rec := do(readKey.Secret, "", http.MethodPost, "/api/issues/"+iss.Code+"/ask", map[string]any{"question": "Nope?"}); rec.Code != http.StatusForbidden {
		t.Fatalf("read-only key ask = %d %s, want 403", rec.Code, rec.Body)
	}

	// 2. Crew turn token CAN ask (sets needs_you, preserves previous_status=in_review).
	rec := do(crewTurnTok, "", http.MethodPost, "/api/issues/"+iss.Code+"/ask", map[string]any{
		"question": "Which storage backend should staging use?",
		"context":  "MinIO works locally; R2 needs an S3 API token.",
		"options":  []any{"Cloudflare R2", map[string]any{"label": "Local disk", "description": "Keep local files"}},
		"for":      "Alice",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("crew ask = %d %s, want 201", rec.Code, rec.Body)
	}
	var asked protocol.Issue
	if err := json.Unmarshal(rec.Body.Bytes(), &asked); err != nil {
		t.Fatal(err)
	}
	if asked.Status != protocol.IssueStatusNeedsYou || asked.ActiveAsk == nil || asked.ActiveAsk.AskedByID != crewTh.ID {
		t.Fatalf("unexpected asked issue: %+v", asked)
	}

	// 3. GET detail sets canAnswer=true for owner/editor and canAnswer=false for viewer.
	var detailViewer, detailEditor protocol.IssueDetail
	if rec := do(viewerTok, "", http.MethodGet, "/api/issues/"+iss.Code, nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &detailViewer) != nil {
		t.Fatalf("viewer GET detail failed: %d %s", rec.Code, rec.Body)
	}
	if detailViewer.CanAnswer == nil || *detailViewer.CanAnswer {
		t.Fatalf("viewer canAnswer = %v, want false", detailViewer.CanAnswer)
	}
	if rec := do(editorTok, "", http.MethodGet, "/api/issues/"+iss.Code, nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &detailEditor) != nil {
		t.Fatalf("editor GET detail failed: %d %s", rec.Code, rec.Body)
	}
	if detailEditor.CanAnswer == nil || !*detailEditor.CanAnswer {
		t.Fatalf("editor canAnswer = %v, want true", detailEditor.CanAnswer)
	}

	// 4. Turn tokens (crew & captain), acting-thread agents, read-only keys, view-only members, and foreign workspaces CANNOT answer.
	for _, tc := range []struct {
		name   string
		tok    string
		acting string
		code   int
	}{
		{"crew turn token", crewTurnTok, "", http.StatusForbidden},
		{"captain turn token", capTurnTok, "", http.StatusForbidden},
		{"acting-thread agent", aliceTok, crewTh.ID, http.StatusForbidden},
		{"read-only api key", readKey.Secret, "", http.StatusForbidden},
		{"view-only member", viewerTok, "", http.StatusForbidden},
		{"other workspace", otherTok, "", http.StatusNotFound},
	} {
		for _, body := range []map[string]any{{"answer": "Cloudflare R2"}, {"askId": asked.ActiveAsk.ID, "skipped": true}} {
			rec := do(tc.tok, tc.acting, http.MethodPost, "/api/issues/"+iss.Code+"/answer", body)
			if rec.Code != tc.code {
				t.Errorf("%s %v = %d %s, want %d", tc.name, body, rec.Code, rec.Body, tc.code)
			}
		}
	}

	// 4b. Finding 1 + TON-261 regression: read-only viewer commenting via POST /comments is
	// rejected (403), does NOT resolve the structured ask, does NOT clear needs_you, and does NOT wake any agent.
	if rec := do(viewerTok, "", http.MethodPost, "/api/issues/"+iss.Code+"/comments", map[string]any{
		"body": "Viewer trying to hijack answer @" + capTh.Code,
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer comment = %d %s, want 403", rec.Code, rec.Body)
	}
	stillPending, err := store.GetIssue(ctx, wsA.ID, iss.ID)
	if err != nil || stillPending.Status != protocol.IssueStatusNeedsYou || stillPending.ActiveAsk == nil || stillPending.ActiveAsk.ID != asked.ActiveAsk.ID {
		t.Fatalf("viewer comment must not clear structured ask or needs_you: %+v err=%v", stillPending, err)
	}
	// Even an editor's generic comment leaves a pending structured ask open until answered via /answer.
	if rec := do(editorTok, "", http.MethodPost, "/api/issues/"+iss.Code+"/comments", map[string]any{
		"body": "Let me check bucket quota first",
	}); rec.Code != http.StatusCreated {
		t.Fatalf("editor comment = %d %s", rec.Code, rec.Body)
	}
	stillPending, err = store.GetIssue(ctx, wsA.ID, iss.ID)
	if err != nil || stillPending.Status != protocol.IssueStatusNeedsYou || stillPending.ActiveAsk == nil || stillPending.ActiveAsk.ID != asked.ActiveAsk.ID {
		t.Fatalf("generic comment must not silently resolve structured ask: %+v err=%v", stillPending, err)
	}
	// Wait for the editor discussion wake so it cannot be mistaken for the viewer or answer wake.
	select {
	case call := <-calls:
		if !strings.Contains(call.prompt, "Let me check bucket quota first") {
			t.Fatalf("unexpected discussion wake for %s", call.threadID)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for editor discussion wake")
	}

	// Viewer commenting on a legacy needs_you issue (no structured ask) is also rejected (403) and cannot clear needs_you.
	legacyIss, err := store.CreateIssue(ctx, protocol.Issue{
		WorkspaceID: wsA.ID, ProjectID: proj.ID, CaptainID: capTh.ID, AssignedThreadID: crewTh.ID,
		Title: "Legacy needs_you", Status: protocol.IssueStatusNeedsYou,
	})
	if err != nil {
		t.Fatal(err)
	}
	if rec := do(viewerTok, "", http.MethodPost, "/api/issues/"+legacyIss.Code+"/comments", map[string]any{
		"body": "Viewer comment on legacy needs_you",
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer comment on legacy issue = %d %s, want 403", rec.Code, rec.Body)
	}
	if got, gErr := store.GetIssue(ctx, wsA.ID, legacyIss.ID); gErr != nil || got.Status != protocol.IssueStatusNeedsYou {
		t.Fatalf("viewer comment cleared legacy needs_you: %+v err=%v", got, gErr)
	}
	select {
	case unexpected := <-calls:
		t.Fatalf("viewer comment must not wake any thread, woke %s", unexpected.threadID)
	case <-time.After(200 * time.Millisecond):
	}

	// The dock rendered a legacy question. A different author replaces it before the POST.
	if _, err := store.AddIssueComment(ctx, protocol.IssueComment{
		IssueID: legacyIss.ID, AuthorKind: "bot", AuthorID: capTh.ID, Body: "Keep the original plan?",
	}); err != nil {
		t.Fatal(err)
	}
	original, err := store.GetIssue(ctx, wsA.ID, legacyIss.ID)
	if err != nil || original.ActiveAsk == nil || original.ActiveAsk.ID == "" {
		t.Fatalf("legacy revision missing: %+v, %v", original.ActiveAsk, err)
	}
	replacement := do(crewTurnTok, "", http.MethodPost, "/api/issues/"+legacyIss.Code+"/ask", map[string]any{"question": "Ship today?"})
	if replacement.Code != http.StatusCreated {
		t.Fatalf("replace legacy ask = %d %s", replacement.Code, replacement.Body)
	}
	for _, id := range []string{original.ActiveAsk.ID, ""} {
		rejected := do(editorTok, "", http.MethodPost, "/api/issues/"+legacyIss.Code+"/answer", map[string]any{"askId": id, "answer": "Yes"})
		if rejected.Code != http.StatusConflict || !strings.Contains(rejected.Body.String(), "ask_conflict") {
			t.Fatalf("stale or unbound answer = %d %s", rejected.Code, rejected.Body)
		}
	}
	if got, err := store.GetIssue(ctx, wsA.ID, legacyIss.ID); err != nil || got.ActiveAsk == nil || got.ActiveAsk.Question != "Ship today?" {
		t.Fatalf("replacement lost: %+v %v", got.ActiveAsk, err)
	}
	select {
	case call := <-calls:
		t.Fatalf("stale answer woke %s", call.threadID)
	case <-time.After(200 * time.Millisecond):
	}

	// 5. Private captain issue: viewer gets 404 on ask and answer (never leaks).
	if rec := do(viewerTok, "", http.MethodPost, "/api/issues/"+privIss.Code+"/ask", map[string]any{"question": "Probe?"}); rec.Code != http.StatusNotFound {
		t.Fatalf("viewer ask on private captain issue = %d, want 404", rec.Code)
	}
	if rec := do(aliceTok, "", http.MethodPost, "/api/issues/"+privIss.Code+"/ask", map[string]any{"question": "Private question?"}); rec.Code != http.StatusCreated {
		t.Fatalf("alice ask on private issue = %d %s", rec.Code, rec.Body)
	}
	if rec := do(viewerTok, "", http.MethodPost, "/api/issues/"+privIss.Code+"/answer", map[string]any{"answer": "Steal"}); rec.Code != http.StatusNotFound {
		t.Fatalf("viewer answer on private captain issue = %d, want 404", rec.Code)
	}

	// 6. Editor answers the crew's ask -> clears needs_you back to in_review and wakes StorageCrew with fenced data!
	rec = do(editorTok, "", http.MethodPost, "/api/issues/"+iss.Code+"/answer", map[string]any{
		"askId":  asked.ActiveAsk.ID,
		"answer": "Cloudflare R2",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("editor answer = %d %s, want 200", rec.Code, rec.Body)
	}
	var answered protocol.Issue
	if err := json.Unmarshal(rec.Body.Bytes(), &answered); err != nil {
		t.Fatal(err)
	}
	if answered.Status != protocol.IssueStatusInReview || answered.NeedsYou || answered.ActiveAsk != nil {
		t.Fatalf("unexpected answered issue: %+v", answered)
	}

	select {
	case woke := <-calls:
		if woke.threadID != crewTh.ID {
			t.Fatalf("woke thread %q, want asking crew thread %q", woke.threadID, crewTh.ID)
		}
		if !strings.Contains(woke.prompt, "[issue answer]") ||
			!strings.Contains(woke.prompt, "Question: Which storage backend should staging use?") ||
			!strings.Contains(woke.prompt, turn.IssueAskAnswerDataLabel) ||
			!strings.Contains(woke.prompt, "<<<\nCloudflare R2\n>>>") {
			t.Fatalf("unexpected wake prompt:\n%s", woke.prompt)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("timed out waiting for asking crew thread to wake on answer")
	}

	// 6b. A skip (TON-358) restores the status, tells the asker once, and a late answer or second skip loses with 409.
	rec = do(crewTurnTok, "", http.MethodPost, "/api/issues/"+iss.Code+"/ask", map[string]any{"question": "Rename the bucket?"})
	if err := json.Unmarshal(rec.Body.Bytes(), &asked); rec.Code != http.StatusCreated || err != nil || asked.ActiveAsk == nil {
		t.Fatalf("ask to skip = %d %s", rec.Code, rec.Body)
	}
	skippedID := asked.ActiveAsk.ID
	rec = do(editorTok, "", http.MethodPost, "/api/issues/"+iss.Code+"/answer", map[string]any{"askId": skippedID, "skipped": true})
	var skipped protocol.Issue
	if err := json.Unmarshal(rec.Body.Bytes(), &skipped); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("editor skip = %d %s, want 200", rec.Code, rec.Body)
	}
	if skipped.Status != protocol.IssueStatusInReview || skipped.NeedsYou || skipped.ActiveAsk != nil {
		t.Fatalf("unexpected skipped issue: %+v", skipped)
	}
	for _, body := range []map[string]any{{"askId": skippedID, "skipped": true}, {"askId": skippedID, "answer": "Yes"}} {
		if late := do(editorTok, "", http.MethodPost, "/api/issues/"+iss.Code+"/answer", body); late.Code != http.StatusConflict {
			t.Fatalf("late %v = %d %s, want 409", body, late.Code, late.Body)
		}
	}
	select {
	case woke := <-calls:
		if woke.threadID != crewTh.ID || !strings.Contains(woke.prompt, "skipped your question") ||
			!strings.Contains(woke.prompt, "Rename the bucket?") || !strings.Contains(woke.prompt, "your own judgement") {
			t.Fatalf("unexpected skip wake for %s:\n%s", woke.threadID, woke.prompt)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("timed out waiting for the asking crew thread to hear about the skip")
	}
	select {
	case again := <-calls:
		t.Fatalf("a skip must be told once, woke %s again:\n%s", again.threadID, again.prompt)
	case <-time.After(350 * time.Millisecond):
	}

	// 6c. needs_you without an ask (TON-361) asks the newest agent comment since the last one closed and
	// tells its author; with no new comment it is the bare title, told to the assigned thread only.
	type post struct{ tok, body string }
	for _, step := range []struct {
		posts                  []post
		setBy, question, wakes string
	}{
		{[]post{{capTurnTok, "Use R2 for backups?"}}, capTurnTok, "Use R2 for backups?", capTh.ID},
		{[]post{{crewTurnTok, "Drop the old bucket?"}}, crewTurnTok, "Drop the old bucket?", crewTh.ID},
		{[]post{{crewTurnTok, "Which region?"}, {capTurnTok, "Which language?"}}, crewTurnTok, "Which language?", capTh.ID},
		{nil, editorTok, iss.Title, crewTh.ID},
	} {
		for _, p := range step.posts {
			if rec := do(p.tok, "", http.MethodPost, "/api/issues/"+iss.Code+"/comments", map[string]any{"body": p.body}); rec.Code != http.StatusCreated {
				t.Fatalf("comment %q = %d %s", p.body, rec.Code, rec.Body)
			}
		}
		rec := do(step.setBy, "", http.MethodPatch, "/api/issues/"+iss.Code, map[string]any{"status": "needs_you"})
		var asking protocol.Issue
		if err := json.Unmarshal(rec.Body.Bytes(), &asking); rec.Code != http.StatusOK || err != nil {
			t.Fatalf("request %q = %d %s", step.question, rec.Code, rec.Body)
		}
		askID, shown := "legacy:"+asking.UpdatedAt, asking.Title
		if asking.ActiveAsk != nil {
			askID, shown = asking.ActiveAsk.ID, asking.ActiveAsk.Question
		}
		if shown != step.question {
			t.Fatalf("shown %q, want %q", shown, step.question)
		}
		if rec := do(editorTok, "", http.MethodPost, "/api/issues/"+iss.Code+"/answer", map[string]any{"askId": askID, "skipped": true}); rec.Code != http.StatusOK {
			t.Fatalf("skip %q = %d %s", step.question, rec.Code, rec.Body)
		}
		select {
		case woke := <-calls:
			if woke.threadID != step.wakes || !strings.Contains(woke.prompt, "Question: "+step.question) {
				t.Fatalf("skip %q woke %s, want %s:\n%s", step.question, woke.threadID, step.wakes, woke.prompt)
			}
		case <-time.After(30 * time.Second):
			t.Fatalf("nobody heard about the skip of %q", step.question)
		}
	}

	// 7. Finding 3 regression: when the asking crew thread is archived, answering records the answer
	// and clears needs_you, but wakes NOBODY (never falls back to the captain or another thread).
	rec = do(crewTurnTok, "", http.MethodPost, "/api/issues/"+iss.Code+"/ask", map[string]any{
		"question": "Ready to roll out?",
		"options":  []any{"Yes", "No"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("second crew ask = %d %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &asked); err != nil || asked.ActiveAsk == nil {
		t.Fatalf("decode replacement ask: %v", err)
	}
	if _, err := store.Pool().Exec(ctx, `UPDATE threads SET archived = TRUE WHERE id = $1`, crewTh.ID); err != nil {
		t.Fatalf("archive crew thread: %v", err)
	}
	rec = do(editorTok, "", http.MethodPost, "/api/issues/"+iss.Code+"/answer", map[string]any{
		"askId": asked.ActiveAsk.ID, "answer": "Yes",
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("answer after asking thread archived = %d %s", rec.Code, rec.Body)
	}
	select {
	case unexpected := <-calls:
		t.Fatalf("archived asking thread must not fall back to waking %+v", unexpected)
	case <-time.After(350 * time.Millisecond):
	}
}
