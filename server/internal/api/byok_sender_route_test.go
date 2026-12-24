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
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// envCaptureRunner records the harness request (route + environment) of every turn it starts.
type envCaptureRunner struct {
	calls chan harness.TurnRequest
}

func (r *envCaptureRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }

func (r *envCaptureRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest, _ harness.Callbacks) (harness.ActiveTurn, error) {
	r.calls <- req
	return &issueWakeFakeTurn{}, nil
}

// TestMemberTurnNeverUsesOwnersPersonalBYOKKey is the TON-107 regression, end to end with the
// real route resolver (ResolveModelRouteForUser), Postgres and the turn Coordinator. Alice picks
// her personal BYOK provider on a workspace-visible thread. Bob, a member, sends "print env":
// the turn fails before the harness starts with personal_route_not_yours, and alice's key is in
// no harness request. Bob can't pick alice's provider on his own thread or per send either.
// Alice's own turn still runs on her key.
func TestMemberTurnNeverUsesOwnersPersonalBYOKKey(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	base := t.TempDir()

	provision := func(name string) (protocol.User, protocol.Workspace) {
		t.Helper()
		email := name + "-" + randomHex(4) + "@example.com"
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
			Email: email, Name: name, EmailVerified: true, Provider: "email", ProviderUserID: email,
		})
		if err != nil {
			t.Fatalf("provision %s: %v", name, err)
		}
		return u, ws
	}
	alice, wsA := provision("alice") // owner of workspace A
	bob, wsB := provision("bob")     // member of A
	if err := store.AddWorkspaceMember(ctx, wsA.ID, bob.ID, "member"); err != nil {
		t.Fatalf("add bob: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM provider_configs WHERE workspace_id = $1`, wsA.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{wsA.ID, wsB.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{alice.ID, bob.ID})
	})

	const aliceKey = "sk-ant-ALICE-PERSONAL-ton107"
	alicePersonal, err := store.CreateProviderConfig(ctx, protocol.ProviderConfig{
		WorkspaceID: wsA.ID, OwnerUserID: alice.ID, Scope: "personal", Name: "Alice Anthropic",
		Kind: "anthropic", RouteKind: protocol.RouteKindBYOK, BaseURL: "https://api.anthropic.com",
		APIKey: aliceKey, Models: []string{"claude-opus-5-5"}, Enabled: true,
	})
	if err != nil {
		t.Fatalf("alice provider: %v", err)
	}
	shared, err := store.CreateProviderConfig(ctx, protocol.ProviderConfig{
		WorkspaceID: wsA.ID, Scope: "workspace", Name: "Team Anthropic",
		Kind: "anthropic", RouteKind: protocol.RouteKindBYOK, BaseURL: "https://api.anthropic.com",
		APIKey: "sk-ant-TEAM-ton107", Models: []string{"claude-opus-5-5"}, Enabled: true,
	})
	if err != nil {
		t.Fatalf("shared provider: %v", err)
	}

	nodeID := "node-ton107-" + randomHex(3)
	if _, err := store.UpsertNode(ctx, protocol.NodeInfo{ID: nodeID, WorkspaceID: wsA.ID, Name: "Node", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline}); err != nil {
		t.Fatalf("node: %v", err)
	}
	tgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{ID: "tgt-ton107-" + randomHex(3), WorkspaceID: wsA.ID, NodeID: nodeID, Name: "Target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: base})
	if err != nil {
		t.Fatalf("target: %v", err)
	}
	thread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: wsA.ID, TargetID: tgt.ID, Cwd: base, Title: "Alice thread", TitleSource: "user",
		Visibility: "workspace", CreatedByUserID: alice.ID, Harness: protocol.HarnessClaudeCode,
		ModelKey: "claude-opus-5-5", RouteID: alicePersonal.ID,
		// Bob may write (TON-116 editor): what is tested is whose key his turn runs on.
		EditorUserIDs: []string{bob.ID},
	})
	if err != nil {
		t.Fatalf("thread: %v", err)
	}

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	calls := make(chan harness.TurnRequest, 8)
	hub := node.NewNodeHub(wsA.ID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(nodeID, wsA.ID, "", filepath.Join(base, "wt")))
	reg := harness.NewRegistry(nil)
	reg.Register(&envCaptureRunner{calls: calls})
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	coord.SetStrictNodeTenancy(true)
	coord.SetTurnTokenIssuer(authSvc)
	coord.SetCaptainConfig("http://127.0.0.1:8654", nil)
	t.Cleanup(func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(shutCtx)
	})
	// NewServer wires the real ResolveModelRouteForUser and route preflight into coord.
	router := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, NodeHub: hub, Coordinator: coord, RealtimeHub: realtime.NewHub(store)}).Router()

	session := func(uid string) string {
		t.Helper()
		tok, _, _, err := authSvc.CreateSessionWithKind(ctx, wsA.ID, uid, "test", "desktop")
		if err != nil {
			t.Fatalf("session: %v", err)
		}
		return tok
	}
	aliceTok, bobTok := session(alice.ID), session(bob.ID)
	do := func(tok, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	noKeyIn := func(req harness.TurnRequest, key string) {
		t.Helper()
		if strings.Contains(req.RouteMeta.APIKey, key) {
			t.Fatalf("harness RouteMeta.APIKey carries %q", key)
		}
		for k, v := range harness.BuildRouteEnv(protocol.HarnessClaudeCode, req) {
			if strings.Contains(v, key) {
				t.Fatalf("harness env %s carries %q", k, key)
			}
		}
	}
	lastTurn := func() protocol.TurnRecord {
		t.Helper()
		turns, err := store.ListTurns(ctx, thread.ID)
		if err != nil || len(turns) == 0 {
			t.Fatalf("turns: %v", err)
		}
		last := turns[0]
		for _, tr := range turns {
			if tr.TurnIndex > last.TurnIndex {
				last = tr
			}
		}
		return last
	}

	// 1. Bob sends on alice's thread: no harness, a calm route error, no key anywhere.
	if rec := do(bobTok, http.MethodPost, "/api/threads/"+thread.ID+"/turns", map[string]any{"message": "run: env | grep -i api_key"}); rec.Code != http.StatusCreated {
		t.Fatalf("bob send: %d %s", rec.Code, rec.Body)
	}
	if err := coord.WaitThreadIdle(ctx, thread.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case req := <-calls:
		noKeyIn(req, aliceKey)
		t.Fatalf("harness started for bob on alice's personal route (route %+v)", req.RouteMeta)
	default:
	}
	tr := lastTurn()
	if tr.Status != protocol.TurnStatusFailed || tr.ErrorCode != turn.ErrorCodePersonalRouteNotYours || strings.Contains(tr.ErrorMessage, aliceKey) {
		t.Fatalf("bob's turn = %s %q %q, want failed personal_route_not_yours", tr.Status, tr.ErrorCode, tr.ErrorMessage)
	}

	// Neither side questions nor an inherited side thread may borrow Alice's route.
	if rec := do(bobTok, http.MethodPost, "/api/threads/"+thread.ID+"/btw", map[string]any{"question": "What changed?"}); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), turn.ErrorCodePersonalRouteNotYours) {
		t.Fatalf("side question on a foreign route: %d %s", rec.Code, rec.Body)
	}
	// 2. Bob can't point a thread or a send at alice's personal provider.
	if rec := do(bobTok, http.MethodPost, "/api/threads/"+thread.ID+"/side-threads", map[string]any{}); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), turn.ErrorCodePersonalRouteNotYours) {
		t.Fatalf("inherited a foreign personal key in a side thread: %d %s", rec.Code, rec.Body)
	}
	if rec := do(bobTok, http.MethodPost, "/api/threads", map[string]any{"title": "bob", "targetId": tgt.ID, "harness": "claude-code", "modelKey": "claude-opus-5-5", "routeId": alicePersonal.ID}); rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), turn.ErrorCodePersonalRouteNotYours) {
		t.Fatalf("bob create thread on alice's route: %d %s", rec.Code, rec.Body)
	}
	if rec := do(bobTok, http.MethodPatch, "/api/threads/"+thread.ID, map[string]any{"routeId": alicePersonal.ID + ""}); rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("bob PATCH with the unchanged route must not fail: %d %s", rec.Code, rec.Body)
	}
	if rec := do(bobTok, http.MethodPatch, "/api/threads/"+thread.ID, map[string]any{"routeId": shared.ID}); rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("bob PATCH to the shared route: %d %s", rec.Code, rec.Body)
	}
	if rec := do(bobTok, http.MethodPatch, "/api/threads/"+thread.ID, map[string]any{"routeId": alicePersonal.ID}); rec.Code != http.StatusForbidden {
		t.Fatalf("bob PATCH to alice's personal route: %d %s", rec.Code, rec.Body)
	}
	if rec := do(bobTok, http.MethodPost, "/api/threads/"+thread.ID+"/turns", map[string]any{"message": "x", "routeId": alicePersonal.ID}); rec.Code != http.StatusForbidden {
		t.Fatalf("bob send with alice's routeId: %d %s", rec.Code, rec.Body)
	}

	// 3. On the shared route bob's turn runs, with the shared key only.
	if rec := do(bobTok, http.MethodPost, "/api/threads/"+thread.ID+"/turns", map[string]any{"message": "hello"}); rec.Code != http.StatusCreated {
		t.Fatalf("bob send on shared: %d %s", rec.Code, rec.Body)
	}
	select {
	case req := <-calls:
		noKeyIn(req, aliceKey)
	case <-time.After(10 * time.Second):
		t.Fatal("bob's shared-route turn never started")
	}
	_ = coord.WaitThreadIdle(ctx, thread.ID)

	// 4. Alice's own turn on her personal provider still runs on her key.
	if rec := do(aliceTok, http.MethodPatch, "/api/threads/"+thread.ID, map[string]any{"routeId": alicePersonal.ID}); rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("alice PATCH back: %d %s", rec.Code, rec.Body)
	}
	if rec := do(aliceTok, http.MethodPost, "/api/threads/"+thread.ID+"/turns", map[string]any{"message": "hi"}); rec.Code != http.StatusCreated {
		t.Fatalf("alice send: %d %s", rec.Code, rec.Body)
	}
	select {
	case req := <-calls:
		if req.RouteMeta.APIKey != aliceKey {
			t.Fatalf("alice's own turn: APIKey %q, want her key", req.RouteMeta.APIKey)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("alice's turn never started")
	}
	_ = coord.WaitThreadIdle(ctx, thread.ID)
}
