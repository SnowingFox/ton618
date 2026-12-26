package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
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

// A turn stores how the person who caused it was signed in (TON-528), and whether it is their own message. Both come from the
// request that the server authenticated, never from what the caller says about itself.
func TestATurnStoresHowItsPersonWasSignedIn(t *testing.T) {
	store := openAPITestDB(t)
	ctx, base := context.Background(), t.TempDir()
	email := "ada-" + randomHex(4) + "@example.com"
	ada, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{Email: email, Name: "Ada", EmailVerified: true, Provider: "email", ProviderUserID: email})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, ada.ID)
	})
	nodeID := "node-via-" + randomHex(3)
	if _, err := store.UpsertNode(ctx, protocol.NodeInfo{ID: nodeID, WorkspaceID: ws.ID, Name: "Node", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline}); err != nil {
		t.Fatal(err)
	}
	tgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{ID: "tgt-via-" + randomHex(3), WorkspaceID: ws.ID, NodeID: nodeID, Name: "Target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: base})
	if err != nil {
		t.Fatal(err)
	}
	route, err := store.CreateProviderConfig(ctx, protocol.ProviderConfig{WorkspaceID: ws.ID, Scope: "workspace", Name: "Team", Kind: "anthropic", RouteKind: protocol.RouteKindBYOK, BaseURL: "https://api.anthropic.com", APIKey: "sk-ant-x", Models: []string{"claude-opus-5-5"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	mem := kv.NewMemory()
	authSvc := auth.NewService(store, mem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	calls := make(chan harness.TurnRequest, 16)
	hub := node.NewNodeHub(ws.ID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(nodeID, ws.ID, "", filepath.Join(base, "wt")))
	reg := harness.NewRegistry(nil)
	reg.Register(&envCaptureRunner{calls: calls})
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	coord.SetStrictNodeTenancy(true)
	coord.SetTurnTokenIssuer(authSvc)
	coord.SetCaptainConfig("http://127.0.0.1:8654", nil)
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(c)
	})
	router := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: mem, NodeHub: hub, Coordinator: coord, RealtimeHub: realtime.NewHub(store)}).Router()

	session := func(kind string) string {
		tok, _, _, err := authSvc.CreateSessionWithKind(ctx, ws.ID, ada.ID, "test", kind)
		if err != nil {
			t.Fatal(err)
		}
		return tok
	}
	if _, _, _, err := authSvc.CreateSessionWithKind(ctx, ws.ID, ada.ID, "test", ""); err == nil {
		t.Error("a session that doesn't say what it is for counts as something")
	}
	key, err := authSvc.CreateAPIKey(ctx, auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: ada.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}, auth.CreateAPIKeyInput{Name: "k", Scopes: []auth.Scope{auth.ScopeThreads}})
	if err != nil {
		t.Fatal(err)
	}
	newThread := func(captainID string) protocol.Thread {
		th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: ws.ID, TargetID: tgt.ID, Cwd: base, Title: "t", TitleSource: "user", Visibility: "workspace", CreatedByUserID: ada.ID, Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", RouteID: route.ID, CaptainID: captainID, IsCaptain: captainID == ""})
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	// says are headers with which a caller claims to be something else.
	post := func(token, threadID, path, text string, says map[string]string) protocol.TurnRecord {
		t.Helper()
		var body bytes.Buffer
		_ = json.NewEncoder(&body).Encode(map[string]any{"message": text, "clientKind": "web", "causedVia": "web"})
		req := httptest.NewRequest(http.MethodPost, "/api/threads/"+threadID+"/turns"+path, &body)
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		for k, v := range says {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("send: %d %s", rec.Code, rec.Body)
		}
		select {
		case <-calls:
		case <-time.After(10 * time.Second):
			t.Fatal("the turn never started")
		}
		turns, err := store.ListTurns(ctx, threadID)
		if err != nil || len(turns) == 0 {
			t.Fatalf("turns: %v", err)
		}
		last := turns[0]
		for _, tr := range turns {
			if tr.TurnIndex > last.TurnIndex {
				last = tr
			}
		}
		_ = coord.WaitThreadIdle(ctx, threadID)
		return last
	}
	send := func(token, threadID string, says map[string]string) protocol.TurnRecord {
		t.Helper()
		return post(token, threadID, "", "hello", says)
	}
	claims := map[string]string{"User-Agent": "ton618-desktop", "Origin": "https://app.example.com", "X-Ton618-Client": "web"}
	for name, tc := range map[string]struct {
		token  string
		says   map[string]string
		via    protocol.SignIn
		direct bool
	}{
		"a browser":                      {session("web"), nil, "web", true},
		"the desktop app":                {session("desktop"), nil, "desktop", true},
		"the command line":               {session("cli"), nil, "cli", true},
		"an API key":                     {key.Secret, nil, "api_key", true},
		"the command line, says web":     {session("cli"), claims, "cli", true},
		"an API key that says it is web": {key.Secret, claims, "api_key", true},
	} {
		if tr := send(tc.token, newThread("").ID, tc.says); tr.CausedBy != ada.ID || tr.CausedVia != tc.via || tr.CausedDirectly != tc.direct {
			t.Errorf("%s: by %q via %q directly %v, want ada via %q directly %v", name, tr.CausedBy, tr.CausedVia, tr.CausedDirectly, tc.via, tc.direct)
		}
	}
	// The app's Retry of a turn that failed sends its message again as an edit (turn-view.tsx): in the browser it is no stronger
	// than it was, and neither is a new text, because files of the old one come along.
	for name, tc := range map[string]struct {
		was, again string // the tokens
		want       protocol.SignIn
	}{
		"an API key's, in the browser":  {key.Secret, session("web"), "api_key"},
		"the CLI's, in the browser":     {session("cli"), session("web"), "cli"},
		"the browser's, in the browser": {session("web"), session("web"), "web"},
		"the browser's, from the CLI":   {session("web"), session("cli"), "cli"},
	} {
		for _, text := range []string{"hello", "something else"} {
			th := newThread("")
			old := send(tc.was, th.ID, nil)
			if tr := post(tc.again, th.ID, "/"+old.ID+"/edit", text, nil); tr.ID == old.ID || tr.UserMessage != text || tr.CausedVia != tc.want || !tr.CausedDirectly {
				t.Errorf("%s, %q: %q via %q directly %v, want %q", name, text, tr.UserMessage, tr.CausedVia, tr.CausedDirectly, tc.want)
			}
		}
	}
	// What an agent starts from such a turn is no message of the person any more, and never better than its turn was.
	for via, want := range map[protocol.SignIn]protocol.SignIn{"web": "web", "api_key": "api_key", "": ""} {
		from := newThread("") // a captain, and the next one is its crew
		parent, err := store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: from.ID, UserID: ada.ID, CausedBy: ada.ID, CausedVia: via, CausedDirectly: true, UserMessage: "x", Status: protocol.TurnStatusRunning})
		if err != nil {
			t.Fatal(err)
		}
		token, err := authSvc.IssueTurnTokenForUser(auth.WithCauseOf(ctx, parent.Cause()), ws.ID, ada.ID, from.ID, parent.ID, "", "", time.Hour)
		if err != nil {
			t.Fatal(err)
		}
		if tr := send(token, newThread(from.ID).ID, claims); tr.CausedVia != want || tr.CausedDirectly {
			t.Errorf("an agent in a turn via %q: via %q directly %v, want %q and not directly", via, tr.CausedVia, tr.CausedDirectly, want)
		}
	}
}
