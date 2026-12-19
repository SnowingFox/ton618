package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// TestCaptainTurnTokenRunsItsPreambleOnJWT (TON-140): on a multi-tenant server a captain's turn
// token is its only credential (no local owner secret; on a paired device the CLI's own login is
// some other server's). The commands its preamble lists must work with it, scoped to that
// captain: its crew, its issues, its own settings. Crew turns stay narrow, and nothing reaches
// another captain, another workspace, or a person's decisions.
func TestCaptainTurnTokenRunsItsPreambleOnJWT(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	tag := randomHex(4)

	owner, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: "cap-owner-" + tag + "@example.com", Name: "Owner", EmailVerified: true,
		Provider: "email", ProviderUserID: "cap-owner-" + tag + "@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	stranger, wsOther, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: "cap-other-" + tag + "@example.com", Name: "Other", EmailVerified: true,
		Provider: "email", ProviderUserID: "cap-other-" + tag + "@example.com",
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{ws.ID, wsOther.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{owner.ID, stranger.ID})
	})
	nodeID := "node-" + tag
	if _, err := store.UpsertNode(ctx, protocol.NodeInfo{ID: nodeID, WorkspaceID: ws.ID, Name: "Mac", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline}); err != nil {
		t.Fatal(err)
	}
	tgtID := "tgt-cap-" + tag
	if _, err := store.CreateTarget(ctx, protocol.ExecutionTarget{ID: tgtID, WorkspaceID: ws.ID, NodeID: nodeID, Name: "Mac", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline}); err != nil {
		t.Fatal(err)
	}

	mk := func(th protocol.Thread) protocol.Thread {
		t.Helper()
		th.TargetID, th.Harness, th.Status = tgtID, protocol.HarnessClaudeCode, protocol.ThreadStatusIdle
		if th.WorkspaceID == "" {
			th.WorkspaceID = ws.ID
		}
		if th.CreatedByUserID == "" {
			th.CreatedByUserID = owner.ID
		}
		created, err := store.CreateThread(ctx, th)
		if err != nil {
			t.Fatal(err)
		}
		return created
	}
	captain := mk(protocol.Thread{Title: "galaxia", IsCaptain: true})
	otherCaptain := mk(protocol.Thread{Title: "other bot", IsCaptain: true})
	crew := mk(protocol.Thread{Title: "crew", CaptainID: captain.ID})
	sibling := mk(protocol.Thread{Title: "sibling", CaptainID: captain.ID})
	othersCrew := mk(protocol.Thread{Title: "other crew", CaptainID: otherCaptain.ID})
	loose := mk(protocol.Thread{Title: "owner's own thread"})
	foreign := mk(protocol.Thread{WorkspaceID: wsOther.ID, CreatedByUserID: stranger.ID, Title: "foreign"})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	ledger := billing.NewLedger(store, billing.Options{})
	router := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, RealtimeHub: realtime.NewHub(store), Billing: ledger, Ledger: ledger}).Router()

	capTok, err := authSvc.IssueTurnTokenForUser(ctx, ws.ID, owner.ID, captain.ID, "tu-cap-"+tag, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	crewTok, err := authSvc.IssueTurnTokenForUser(ctx, ws.ID, owner.ID, crew.ID, "tu-crew-"+tag, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	do := func(tok, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		// What the `galaxia` CLI sends inside a turn ($GALAXIA_THREAD_ID).
		req.Header.Set(ActingThreadHeader, map[string]string{capTok: captain.ID, crewTok: crew.ID}[tok])
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	ok := func(code int) bool { return code >= 200 && code < 300 }

	// Reads the preamble uses (`galaxia fleet`, `galaxia issues list`, `galaxia bots crew`, `galaxia threads whoami`).
	for _, path := range []string{"/api/fleet/summary", "/api/issues", "/api/captains/" + captain.ID + "/crew", "/api/bots/" + captain.ID, "/api/threads/" + captain.ID, "/api/auth/whoami"} {
		if rec := do(capTok, "GET", path, nil); !ok(rec.Code) {
			t.Fatalf("captain GET %s: %d %s", path, rec.Code, rec.Body)
		}
	}

	// `galaxia issues create|update|comment|link|unlink|delete` on its own issue.
	rec := do(capTok, "POST", "/api/issues", map[string]any{"title": "Track it", "captainId": captain.ID})
	if rec.Code != http.StatusCreated {
		t.Fatalf("issue create: %d %s", rec.Code, rec.Body)
	}
	var iss protocol.Issue
	_ = json.Unmarshal(rec.Body.Bytes(), &iss)
	if iss.CaptainID != captain.ID {
		t.Fatalf("issue captain = %q", iss.CaptainID)
	}
	if rec := do(capTok, "PATCH", "/api/issues/"+iss.ID, map[string]any{"status": "in_progress"}); !ok(rec.Code) {
		t.Fatalf("issue update: %d %s", rec.Code, rec.Body)
	}
	if rec := do(capTok, "POST", "/api/issues/"+iss.ID+"/comments", map[string]any{"body": "on it"}); !ok(rec.Code) {
		t.Fatalf("issue comment: %d %s", rec.Code, rec.Body)
	}
	rec = do(capTok, "POST", "/api/issues/"+iss.ID+"/links", map[string]any{"kind": "thread", "threadId": crew.ID})
	if !ok(rec.Code) {
		t.Fatalf("issue link: %d %s", rec.Code, rec.Body)
	}
	var link protocol.IssueLink
	_ = json.Unmarshal(rec.Body.Bytes(), &link)
	if rec := do(capTok, "DELETE", "/api/issues/"+iss.ID+"/links/"+link.ID, nil); !ok(rec.Code) {
		t.Fatalf("issue unlink: %d %s", rec.Code, rec.Body)
	}

	// `galaxia threads tell` (its crew) passes the allowlist; the handler needs a coordinator, which
	// this server has none of, so only the route decision is checked here.
	if !TurnTokenMayCall(http.MethodPost, "/api/threads/"+crew.ID+"/messages", TurnScope{ThreadID: captain.ID, Controls: func(id string) bool { return id == crew.ID }}) {
		t.Fatal("tell crew refused")
	}
	if TurnTokenMayCall(http.MethodPost, "/api/threads/"+foreign.ID+"/messages", TurnScope{ThreadID: captain.ID, Controls: func(id string) bool { return id == crew.ID }}) {
		t.Fatal("a captain may not tell a thread outside its crew")
	}
	// `galaxia bots recruit|release`, `galaxia bots update` (presentation).
	if rec := do(capTok, "DELETE", "/api/bots/"+captain.ID+"/crew/"+sibling.ID, nil); !ok(rec.Code) {
		t.Fatalf("release crew: %d %s", rec.Code, rec.Body)
	}
	if got, _ := store.GetThread(ctx, sibling.ID); !got.Archived || got.CaptainID != captain.ID {
		t.Fatalf("released crew = archived %v captain %q, want archived and still crew", got.Archived, got.CaptainID)
	}
	if rec := do(capTok, "POST", "/api/bots/"+captain.ID+"/crew", map[string]any{"threadId": sibling.ID}); !ok(rec.Code) {
		t.Fatalf("recruit own crew back: %d %s", rec.Code, rec.Body)
	}
	if rec := do(capTok, "PATCH", "/api/bots/"+captain.ID, map[string]any{"description": "Runs galaxia"}); !ok(rec.Code) {
		t.Fatalf("update own description: %d %s", rec.Code, rec.Body)
	}

	// Its own issue only: another captain's issue can't be deleted.
	other, err := store.CreateIssue(ctx, protocol.Issue{WorkspaceID: ws.ID, Title: "theirs", CaptainID: otherCaptain.ID, Status: "todo", Priority: "normal"})
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, tok, method, path string
		body                    any
	}{
		{"delete another captain's issue", capTok, "DELETE", "/api/issues/" + other.ID, nil},
		{"recruit the owner's own thread", capTok, "POST", "/api/bots/" + captain.ID + "/crew", map[string]any{"threadId": loose.ID}},
		{"recruit another captain's crew", capTok, "POST", "/api/bots/" + captain.ID + "/crew", map[string]any{"threadId": othersCrew.ID}},
		{"release another captain's crew", capTok, "DELETE", "/api/bots/" + otherCaptain.ID + "/crew/" + othersCrew.ID, nil},
		{"update another bot", capTok, "PATCH", "/api/bots/" + otherCaptain.ID, map[string]any{"description": "x"}},
		{"change own model", capTok, "PATCH", "/api/bots/" + captain.ID, map[string]any{"modelKey": "x"}},
		{"change own permission mode", capTok, "PATCH", "/api/bots/" + captain.ID, map[string]any{"permissionMode": "bypassPermissions"}},
		{"change own crew env", capTok, "PATCH", "/api/bots/" + captain.ID, map[string]any{"botConfig": map[string]any{"envVars": map[string]string{"X": "y"}}}},
		{"create a bot", capTok, "POST", "/api/bots", map[string]any{"name": "spawn"}},
		{"delete itself", capTok, "DELETE", "/api/bots/" + captain.ID, nil},
		{"decide a crew approval", capTok, "POST", "/api/threads/" + crew.ID + "/approvals/a1/decide", map[string]any{"decision": "approve"}},
		{"mint an api key", capTok, "POST", "/api/api-keys", map[string]any{"name": "x"}},
		// Crew turns stay narrow: no captain operations.
		{"crew deletes its captain's issue", crewTok, "DELETE", "/api/issues/" + iss.ID, nil},
		{"crew releases a sibling", crewTok, "DELETE", "/api/bots/" + captain.ID + "/crew/" + sibling.ID, nil},
		{"crew updates its captain", crewTok, "PATCH", "/api/bots/" + captain.ID, map[string]any{"description": "x"}},
		{"crew unlinks", crewTok, "DELETE", "/api/issues/" + iss.ID + "/links/x", nil},
	} {
		if rec := do(tc.tok, tc.method, tc.path, tc.body); ok(rec.Code) {
			t.Errorf("%s: %d, want refused (%s)", tc.name, rec.Code, rec.Body)
		}
	}

	// Crew keep their own allowlist: reads, issue create/update, telling the captain.
	if rec := do(crewTok, "GET", "/api/fleet/summary", nil); !ok(rec.Code) {
		t.Fatalf("crew fleet: %d %s", rec.Code, rec.Body)
	}
	if rec := do(crewTok, "PATCH", "/api/issues/"+iss.ID, map[string]any{"status": "in_review"}); !ok(rec.Code) {
		t.Fatalf("crew issue update: %d %s", rec.Code, rec.Body)
	}

	// Last: the captain deletes the issue it tracks.
	if rec := do(capTok, "DELETE", "/api/issues/"+iss.ID, nil); !ok(rec.Code) {
		t.Fatalf("delete own issue: %d %s", rec.Code, rec.Body)
	}
}
