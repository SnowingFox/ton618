package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

func TestTenantAndPrivateThreadIsolation(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()

	// Provision two completely separate users with their own workspaces.
	userA, wsA, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email:          "alice-" + randomHex(4) + "@example.com",
		Name:           "Alice",
		EmailVerified:  true,
		Provider:       "email",
		ProviderUserID: "alice-" + randomHex(4) + "@example.com",
	})
	if err != nil {
		t.Fatalf("provision alice: %v", err)
	}
	userB, wsB, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email:          "bob-" + randomHex(4) + "@example.com",
		Name:           "Bob",
		EmailVerified:  true,
		Provider:       "email",
		ProviderUserID: "bob-" + randomHex(4) + "@example.com",
	})
	if err != nil {
		t.Fatalf("provision bob: %v", err)
	}

	// Create a shared Team workspace where Alice is owner and Bob is member.
	teamWS, err := store.CreateWorkspaceWithOwner(ctx, protocol.Workspace{
		Name:                    "Acme Team",
		Slug:                    db.MakeWorkspaceSlug("acme"),
		Kind:                    "team",
		DefaultThreadVisibility: "workspace",
		AllowPrivateThreads:     true,
	}, userA.ID)
	if err != nil {
		t.Fatalf("create team workspace: %v", err)
	}
	if err := store.AddWorkspaceMember(ctx, teamWS.ID, userB.ID, "member"); err != nil {
		t.Fatalf("add bob to team: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{wsA.ID, wsB.ID, teamWS.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{userA.ID, userB.ID})
	})

	// Seed a target in wsA, wsB, and teamWS so threads can be created.
	for _, wsID := range []string{wsA.ID, wsB.ID, teamWS.ID} {
		nodeID := "node-" + wsID
		_, _ = store.UpsertNode(ctx, protocol.NodeInfo{
			ID: nodeID, WorkspaceID: wsID, Name: "Test Node", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline,
		})
		_, _ = store.CreateTarget(ctx, protocol.ExecutionTarget{
			ID: "tgt-" + wsID, WorkspaceID: wsID, NodeID: nodeID, Name: "Target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline,
		})
	}

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	rtHub := realtime.NewHub(store)
	ledger := billing.NewLedger(store, billing.Options{})

	srv := NewServer(Dependencies{
		Config:      cfg,
		DB:          store,
		Auth:        authSvc,
		KV:          kvMem,
		RealtimeHub: rtHub,
		Billing:     ledger,
		Ledger:      ledger,
	})
	router := srv.Router()

	aliceTok, _, _, err := authSvc.CreateSessionWithKind(ctx, wsA.ID, userA.ID, "test", "desktop")
	if err != nil {
		t.Fatalf("alice session: %v", err)
	}
	bobTok, _, _, err := authSvc.CreateSessionWithKind(ctx, wsB.ID, userB.ID, "test", "desktop")
	if err != nil {
		t.Fatalf("bob session: %v", err)
	}

	doReq := func(token, wsHeader, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if wsHeader != "" {
			req.Header.Set(WorkspaceHeader, wsHeader)
		}
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. Alice creates a thread in her personal workspace wsA.
	rec := doReq(aliceTok, wsA.ID, http.MethodPost, "/api/threads", map[string]any{
		"targetId": "tgt-" + wsA.ID,
		"title":    "Alice Secret Personal Thread",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("alice create thread: %d %s", rec.Code, rec.Body)
	}
	var aliceThread protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &aliceThread)

	// 2. Bob CANNOT switch into Alice's personal workspace wsA (returns 404, no existence leak).
	if rec := doReq(bobTok, wsA.ID, http.MethodGet, "/api/threads", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("bob accessing wsA should get 404, got %d %s", rec.Code, rec.Body)
	}
	// 3. Bob CANNOT fetch Alice's thread by ID even from his own workspace wsB.
	if rec := doReq(bobTok, wsB.ID, http.MethodGet, "/api/threads/"+aliceThread.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("bob fetching alice's wsA thread should get 404, got %d %s", rec.Code, rec.Body)
	}

	// 4. Inside shared teamWS, Bob creates ONE shared thread and ONE private thread.
	rec = doReq(bobTok, teamWS.ID, http.MethodPost, "/api/threads", map[string]any{
		"targetId":   "tgt-" + teamWS.ID,
		"title":      "Bob Shared Team Thread",
		"visibility": "workspace",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("bob shared thread: %d %s", rec.Code, rec.Body)
	}
	var bobShared protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &bobShared)

	rec = doReq(bobTok, teamWS.ID, http.MethodPost, "/api/threads", map[string]any{
		"targetId":   "tgt-" + teamWS.ID,
		"title":      "Bob Private Thread",
		"visibility": "private",
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("bob private thread: %d %s", rec.Code, rec.Body)
	}
	var bobPrivate protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &bobPrivate)

	// 5. Alice (Team OWNER!) sees Bob's shared thread, but CANNOT list or read Bob's private thread!
	rec = doReq(aliceTok, teamWS.ID, http.MethodGet, "/api/threads", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("alice list team threads: %d %s", rec.Code, rec.Body)
	}
	bodyStr := rec.Body.String()
	if !strings.Contains(bodyStr, bobShared.ID) {
		t.Fatalf("alice should see bob's shared thread in teamWS: %s", bodyStr)
	}
	if strings.Contains(bodyStr, bobPrivate.ID) {
		t.Fatalf("SECURITY VIOLATION: alice (owner) saw bob's private thread in list: %s", bodyStr)
	}
	if rec := doReq(aliceTok, teamWS.ID, http.MethodGet, "/api/threads/"+bobPrivate.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("SECURITY VIOLATION: alice (owner) read bob's private thread by ID: %d", rec.Code)
	}
	if srv.authorizeThreadWS(ctx, teamWS.ID, userA.ID, bobPrivate.ID) {
		t.Fatalf("SECURITY VIOLATION: WS authorizer allowed alice (owner) onto bob's private thread")
	}
	if !srv.authorizeThreadWS(ctx, teamWS.ID, userB.ID, bobPrivate.ID) {
		t.Fatalf("WS authorizer should allow bob onto his own private thread")
	}

	// 6. Personal BYOK provider isolation inside teamWS: Bob creates a personal provider; Alice cannot see or probe it!
	rec = doReq(bobTok, teamWS.ID, http.MethodPost, "/api/providers", map[string]any{
		"name":    "Bob Personal OpenAI",
		"kind":    "openai",
		"scope":   "personal",
		"baseUrl": "https://api.openai.com/v1",
		"apiKey":  "sk-bob-secret-key-123456",
		"models":  []string{"gpt-5"},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("bob create personal provider: %d %s", rec.Code, rec.Body)
	}
	var bobProv protocol.ProviderConfig
	_ = json.Unmarshal(rec.Body.Bytes(), &bobProv)
	if bobProv.Scope != "personal" || bobProv.OwnerUserID != userB.ID {
		t.Fatalf("expected personal provider owned by bob, got %+v", bobProv)
	}

	rec = doReq(aliceTok, teamWS.ID, http.MethodGet, "/api/providers", nil)
	if strings.Contains(rec.Body.String(), bobProv.ID) {
		t.Fatalf("SECURITY VIOLATION: alice saw bob's personal provider in list")
	}
	if rec := doReq(aliceTok, teamWS.ID, http.MethodPatch, "/api/providers/"+bobProv.ID, map[string]any{"name": "hijack"}); rec.Code != http.StatusNotFound {
		t.Fatalf("SECURITY VIOLATION: alice patched bob's personal provider: %d", rec.Code)
	}

	// 7. Pinned turn token fails closed when spoofing X-Workspace-ID.
	turnTok, err := authSvc.IssueTurnTokenForUser(ctx, wsA.ID, userA.ID, aliceThread.ID, "tu-1", "", "", time.Hour)
	if err != nil {
		t.Fatalf("issue turn token: %v", err)
	}
	if rec := doReq(turnTok, wsB.ID, http.MethodGet, "/api/threads", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("turn token with spoofed workspace header must return 403, got %d", rec.Code)
	}

	// 8. Email OTP flow + machine listener blocking check.
	mh := srv.MachineHandler(router)
	mReq := httptest.NewRequest(http.MethodPost, "/api/auth/email/start", strings.NewReader(`{"email":"x@example.com"}`))
	mRec := httptest.NewRecorder()
	mh.ServeHTTP(mRec, mReq)
	if mRec.Code != http.StatusNotFound {
		t.Fatalf("machine listener must block /api/auth/email/start with 404, got %d", mRec.Code)
	}
}
