package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func TestComputerSignInOwnership(t *testing.T) {
	s := &Server{cfg: config.Config{AuthMode: "jwt"}, userID: "owner", workspaceID: "ws"}
	personal := protocol.NodeInfo{ID: "device-a", WorkspaceID: "ws", OwnerUserID: "owner", Access: "personal", Kind: "device"}
	if s.localPlan("ws", "owner", db.DefaultLocalNodeID) || !s.ownComputer(personal, "ws", "owner") {
		t.Fatal("remote app must have no ChatGPT client")
	}
	if s.ownComputer(personal, "ws", "other") || s.ownComputer(personal, "another", "owner") {
		t.Fatal("foreign computer visible")
	}
	for _, kind := range []string{"sandbox", "cloud", "ssh", "daemon", "embedded"} {
		n := personal
		n.Kind = kind
		if s.ownComputer(n, "ws", "owner") {
			t.Fatalf("accepted %s", kind)
		}
	}
	for _, access := range []string{"selected", "shared"} {
		n := personal
		n.Access = access
		if s.ownComputer(n, "ws", "owner") {
			t.Fatal("accepted shared computer")
		}
	}
	a, _ := s.signIns.start(loginKey{"ws", "owner", "node", "grok"})
	id := a.state.SessionID
	s.signIns.show(a, "https://accounts.x.ai/device", "EXAM-PLE1")
	for _, k := range []loginKey{{workspace: "ws", user: "another"}, {workspace: "foreign", user: "owner"}} {
		if attempt, state := s.signIns.lookup(k.workspace, k.user, id); attempt != nil || state.Code != "" {
			t.Fatal("cross-owner device code")
		}
	}
	if dup, _ := s.signIns.start(a.key); dup != nil {
		t.Fatal("duplicate pending grant")
	}
	s.signIns.finish(a, nil)
	if _, state := s.signIns.lookup("ws", "owner", id); state.Code != "" || state.URL != "" || state.Status != "connected" {
		t.Fatal("completed prompt retained")
	}
}

func TestComputerHostedCannotStartLegacyCodexLogin(t *testing.T) {
	f := newConfigRolesFixture(t)
	for _, sess := range []string{f.memberSess, f.adminSess} {
		f.expect(410, sess, "POST", "/api/model-connections/codex/device", map[string]string{"scope": "personal"})
	}
}

func TestComputerDeviceFlowAndDisconnect(t *testing.T) {
	ctx := t.Context()
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("TON618_FAKE_SANDBOX_PATH_PINNED", "1")
	t.Setenv("TON618_SANDBOX_ROOT", home)
	const stub = `#!/bin/sh
case "$*" in
"auth list --format json")
 if test -e "$HOME/logged-in"; then
 echo '[{"id":"xai","connections":[{"type":"credential","id":"stub-link"}]}]'
 else echo '[]'; fi ;;
"auth login xai --method device")
 echo 'Not for display'
 echo 'Open https://accounts.x.ai/device on any device and enter code: FAKE-1234' >&2
 while ! test -e "$HOME/approve"; do sleep .05; done
 touch "$HOME/logged-in" ;;
"models xai") echo 'xai/grok-fake' ;;
"auth logout xai --credential stub-link") rm "$HOME/logged-in" ;;
*) exit 87 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "opencode"), []byte(stub), 0700); err != nil {
		t.Fatal(err)
	}
	store := openAPITestDB(t)
	rt := node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", home)
	rt.SetHomeDirOverride(home)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(rt)
	cfg := config.Load()
	cfg.AuthMode = "local"
	s := NewServer(Dependencies{Config: cfg, DB: store, NodeHub: hub})
	router := s.Router()
	const path = "/api/model-connections/computer"
	do := func(method, suffix, body string, want int) string {
		t.Helper()
		req := httptest.NewRequest(method, path+suffix, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "127.0.0.1:50000"
		req = req.WithContext(auth.WithPrincipal(req.Context(), auth.Principal{Kind: auth.PrincipalLocalOwner, WorkspaceID: db.DefaultWorkspaceID, UserID: db.DefaultUserID}))
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != want || strings.Contains(rec.Body.String(), "Not for display") || strings.Contains(rec.Body.String(), "stub-link") {
			t.Fatalf("HTTP %d %s", rec.Code, rec.Body.String())
		}
		return rec.Body.String()
	}
	if body := do("GET", "", "", 200); !strings.Contains(body, `"online":true`) {
		t.Fatal(body)
	}
	do("POST", "", `{"nodeId":"local-node","provider":"grok","action":"start","scope":"workspace"}`, 400)
	do("POST", "", `{"nodeId":"local-node","provider":"claude","action":"start"}`, 400)
	do("POST", "", `{"nodeId":"someone-else","provider":"grok","action":"start"}`, 403)
	var a computerLogin
	if err := json.Unmarshal([]byte(do("POST", "", `{"nodeId":"local-node","provider":"grok","action":"start"}`, 201)), &a); err != nil {
		t.Fatal(err)
	}
	wait := func(want string) {
		t.Helper()
		for until := time.Now().Add(6 * time.Second); time.Now().Before(until); {
			state := do("GET", "/"+a.SessionID, "", 200)
			if strings.Contains(state, want) {
				return
			}
			if strings.Contains(state, "failed") {
				t.Fatal(state)
			}
			time.Sleep(35 * time.Millisecond)
		}
		t.Fatal("timed out waiting for", want)
	}
	wait("FAKE-1234")
	if err := os.WriteFile(filepath.Join(home, "approve"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	wait(`"connected"`)
	models := s.computerModels(ctx, db.DefaultWorkspaceID, db.DefaultUserID, db.DefaultLocalNodeID)
	if len(models) != 1 || models[0].Key != "xai/grok-fake" || models[0].Harnesses[0] != protocol.HarnessOpenCode {
		t.Fatalf("catalog %+v", models)
	}
	if len(s.computerModels(ctx, db.DefaultWorkspaceID, "other", "")) != 0 {
		t.Fatal("visible to teammate")
	}
	in := turn.RoutePreflightInput{WorkspaceID: db.DefaultWorkspaceID, ActorID: db.DefaultUserID, UserID: db.DefaultUserID, NodeID: db.DefaultLocalNodeID, TargetIsLocal: true, Harness: protocol.HarnessOpenCode, ModelKey: models[0].Key, RouteID: models[0].RouteID, LaunchMeta: &harness.RouteMeta{}}
	if err := s.routeAvailabilityForTurn(ctx, in); err != nil || in.LaunchMeta.Computer == nil {
		t.Fatalf("not authorized: %v", err)
	}
	for _, change := range []func(*turn.RoutePreflightInput){func(i *turn.RoutePreflightInput) { i.ActorID = "other" }, func(i *turn.RoutePreflightInput) { i.TargetIsLocal = false }, func(i *turn.RoutePreflightInput) { i.Harness = protocol.HarnessCodex }, func(i *turn.RoutePreflightInput) { i.ModelKey = "other/model" }, func(i *turn.RoutePreflightInput) { i.NodeID = "other" }} {
		bad := in
		bad.LaunchMeta = &harness.RouteMeta{}
		change(&bad)
		if s.routeAvailabilityForTurn(ctx, bad) == nil || bad.LaunchMeta.Computer != nil {
			t.Fatal("accepted a foreign launch")
		}
	}
	do("POST", "", `{"nodeId":"local-node","provider":"grok","action":"disconnect"}`, 200)
	if _, err := os.Stat(filepath.Join(home, "logged-in")); !os.IsNotExist(err) {
		t.Fatal("OpenCode logout not called")
	}
	if s.routeAvailabilityForTurn(ctx, in) == nil {
		t.Fatal("disconnected route fell back")
	}
}

func TestComputerChatGPTBackgroundPreflight(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".ton618", "chatgpt")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(`{"Host":"test","Client":"issued","Access":"fake","Refresh":"fake-refresh","Expires":4102444800,"Models":[{"slug":"fake","visibility":"list","display_name":"Fake"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	rt := node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", home)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(rt)
	s := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}, DB: openAPITestDB(t), NodeHub: hub})
	in := turn.RoutePreflightInput{WorkspaceID: s.workspaceID, ActorID: s.userID, UserID: s.userID, NodeID: db.DefaultLocalNodeID, Harness: protocol.HarnessCodex, ModelKey: "fake", RouteID: protocol.ComputerRoute("chatgpt", db.DefaultLocalNodeID), TargetIsLocal: true, Background: true, LaunchMeta: &harness.RouteMeta{}}
	if err := s.routeAvailabilityForTurn(t.Context(), in); err == nil || err.Message != subscriptions.ErrBackground.Error() || in.LaunchMeta.Computer != nil {
		t.Fatalf("background guard: %v", err)
	}
	p, _ := subscriptions.LocalChatGPT()
	if err := p.AllowBackground(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if err := s.routeAvailabilityForTurn(t.Context(), in); err != nil || in.LaunchMeta.Computer == nil {
		t.Fatalf("no permit after consent: %v", err)
	}
	if err := p.AllowBackground(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if _, err := in.LaunchMeta.Computer.ChatGPT(context.Background()); err != subscriptions.ErrBackground {
		t.Fatal("stale consent on launch")
	}
}
