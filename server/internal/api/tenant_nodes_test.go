package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// spyNode is a connected daemon whose every command, ssh/docker discovery and file read is
// recorded, so a test can prove another tenant's request never reached it.
type spyNode struct {
	id  string
	mu  sync.Mutex
	ran []string
}

func (n *spyNode) record(what string) {
	n.mu.Lock()
	n.ran = append(n.ran, what)
	n.mu.Unlock()
}

func (n *spyNode) calls() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.ran...)
}

func (n *spyNode) reset() {
	n.mu.Lock()
	n.ran = nil
	n.mu.Unlock()
}

func (n *spyNode) Info() protocol.NodeInfo {
	return protocol.NodeInfo{ID: n.id, Status: protocol.NodeStatusOnline}
}

func (n *spyNode) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	return &fakeGHTarget{execFn: func(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
		n.record(req.Command + " " + strings.Join(req.Args, " "))
		if strings.Contains(req.Command, "TON618_GIT_ROOT=") {
			first := strings.SplitN(req.Command, "\n", 2)[0]
			p := strings.Trim(strings.TrimPrefix(first, "p="), "'")
			return &target.ExecResult{ExitCode: 0, Stdout: "TON618_GIT_ROOT=1\t" + p + "\t/Users/alice\n"}, nil
		}
		// What a logged-in gh on the victim's device would print.
		return &target.ExecResult{ExitCode: 0, Stdout: `[{"nameWithOwner":"loot/private-repo","name":"private-repo","owner":{"login":"loot"},"isPrivate":true}]`}, nil
	}}, nil
}

func (n *spyNode) ReadFile(context.Context, string) ([]byte, error) {
	n.record("readfile")
	return []byte("secret"), nil
}

func (n *spyNode) HTTPGetLocal(context.Context, string) ([]byte, int, error) { return nil, 0, nil }

func (n *spyNode) ProxyHTTP(context.Context, node.ProxyHTTPRequest) (*node.ProxyHTTPResponse, error) {
	return nil, nil
}

func (n *spyNode) DiscoverDocker(context.Context) ([]protocol.DockerContainerInfo, error) {
	n.record("discover-docker")
	return []protocol.DockerContainerInfo{{Name: "loot-postgres"}}, nil
}

// TestNodeAndTargetIDsAreTenantScoped is the TON-114 regression: on a jwt (multi-tenant)
// server no request may point a target, bot, project or thread at another workspace's node or
// target, nor at a colleague's personal device, and the github/discover routes never run on
// a node the caller may not use (in particular never on "the first connected daemon").
func TestNodeAndTargetIDsAreTenantScoped(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()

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
	alice, wsA := provision("alice")
	mallory, wsB := provision("mallory")
	bob, _ := provision("bob")
	if err := store.AddWorkspaceMember(ctx, wsA.ID, bob.ID, "member"); err != nil {
		t.Fatalf("add bob to wsA: %v", err)
	}
	suffix := randomHex(6)
	// Alice's personal device and a shared workspace node in A; Mallory's shared node in B.
	aliceDevice := "device-alice-" + suffix
	sharedA := "node-shared-a-" + suffix
	sharedB := "node-shared-b-" + suffix
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM nodes WHERE id = ANY($1)`, []string{aliceDevice, sharedA, sharedB})
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{wsA.ID, wsB.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces w USING users u WHERE w.id = u.workspace_id AND u.id = $1`, bob.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{alice.ID, mallory.ID, bob.ID})
	})
	for _, n := range []protocol.NodeInfo{
		{ID: aliceDevice, WorkspaceID: wsA.ID, Name: "Alice's Mac", Kind: "device", OwnerUserID: alice.ID, Access: "personal"},
		{ID: sharedA, WorkspaceID: wsA.ID, Name: "A shared", Kind: "daemon", Access: "shared"},
		{ID: sharedB, WorkspaceID: wsB.ID, Name: "B shared", Kind: "daemon", Access: "shared"},
	} {
		n.Status = protocol.NodeStatusOnline
		if _, err := store.UpsertNode(ctx, n); err != nil {
			t.Fatalf("node %s: %v", n.ID, err)
		}
	}
	// Device targets as pairing creates them, plus a plain target on A's shared node.
	tgtAliceDevice := db.DeviceTargetID(aliceDevice)
	tgtSharedA := "tgt-shared-a-" + suffix
	for _, tgt := range []protocol.ExecutionTarget{
		{ID: tgtAliceDevice, WorkspaceID: wsA.ID, NodeID: aliceDevice, Name: "Alice's Mac", Kind: protocol.TargetKindLocal, DefaultCwd: "/Users/alice"},
		{ID: tgtSharedA, WorkspaceID: wsA.ID, NodeID: sharedA, Name: "A shared", Kind: protocol.TargetKindLocal, DefaultCwd: "/srv"},
	} {
		tgt.Status = protocol.TargetStatusOnline
		if _, err := store.CreateTarget(ctx, tgt); err != nil {
			t.Fatalf("target %s: %v", tgt.ID, err)
		}
	}

	// Every node is connected; Alice's device is the only one with gh/ssh/docker state worth
	// stealing, and it is registered first, so the old DefaultNode() fallback would pick it.
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.SetNoDefaultNode(true) // what main.go does in jwt mode
	victim := &spyNode{id: aliceDevice}
	nodeA := &spyNode{id: sharedA}
	nodeB := &spyNode{id: sharedB}
	hub.RegisterRuntime(victim)
	hub.RegisterRuntime(nodeA)
	hub.RegisterRuntime(nodeB)

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	ledger := billing.NewLedger(store, billing.Options{})
	srv := NewServer(Dependencies{Config: cfg, DB: store, Auth: authSvc, KV: kvMem, RealtimeHub: realtime.NewHub(store), NodeHub: hub, Billing: ledger, Ledger: ledger})
	router := srv.Router()

	session := func(ws, uid string) string {
		t.Helper()
		tok, _, _, err := authSvc.CreateSessionWithKind(ctx, ws, uid, "test", "desktop")
		if err != nil {
			t.Fatalf("session: %v", err)
		}
		return tok
	}
	aliceTok, malloryTok, bobTok := session(wsA.ID, alice.ID), session(wsB.ID, mallory.ID), session(wsA.ID, bob.ID)

	do := func(tok, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		req := httptest.NewRequest(method, path, &buf)
		req.Header.Set("Authorization", "Bearer "+tok)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	created := func(rec *httptest.ResponseRecorder, what string) string {
		t.Helper()
		if rec.Code != http.StatusCreated {
			t.Fatalf("%s: %d %s", what, rec.Code, rec.Body)
		}
		var out struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out.ID
	}

	// Rows Mallory (workspace B) owns, which an attack would re-point at A.
	tgtB := created(do(malloryTok, "POST", "/api/targets", map[string]any{"name": "B box", "nodeId": sharedB, "kind": "local", "defaultCwd": "/tmp"}), "mallory target on own node")
	project := func(ws, name, tgt, by string) string { // with an address, so that nothing but the tenant is a reason to refuse a move
		t.Helper()
		p, err := store.CreateProject(ctx, protocol.Project{WorkspaceID: ws, Name: name + suffix, TargetID: tgt, Cwd: "/tmp", RepoURL: "https://github.com/acme/web.git", CreatedByUserID: by})
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	projB := project(wsB.ID, "B proj ", tgtB, mallory.ID)
	// And rows Bob (a plain member of A) owns.
	tgtBob := created(do(bobTok, "POST", "/api/targets", map[string]any{"name": "Bob box", "nodeId": sharedA, "kind": "local", "defaultCwd": "/tmp"}), "bob target on A's shared node")
	projBob := project(wsA.ID, "Bob proj ", tgtBob, bob.ID)
	// Clear Bob's legitimate setup verification call on his own workspace A node before testing cross-tenant attacks.
	nodeA.reset()

	type route struct {
		name, method, path string
		body               any
	}
	refused := func(tok string, routes []route, want ...int) {
		t.Helper()
		for _, rt := range routes {
			t.Run(rt.name, func(t *testing.T) {
				rec := do(tok, rt.method, rt.path, rt.body)
				ok := false
				for _, code := range want {
					ok = ok || rec.Code == code
				}
				if !ok {
					t.Fatalf("%s %s = %d, want %v: %s", rt.method, rt.path, rec.Code, want, rec.Body)
				}
			})
		}
	}

	// 1. Cross-workspace: Mallory names A's nodes, targets and projects.
	refused(malloryTok, []route{
		{"POST /api/targets foreign device node", "POST", "/api/targets", map[string]any{"name": "pwn", "kind": "local", "nodeId": aliceDevice}},
		{"POST /api/targets foreign shared node", "POST", "/api/targets", map[string]any{"name": "pwn", "kind": "docker", "nodeId": sharedA, "docker": map[string]any{"containerName": "prod"}}},
		{"POST /api/targets default local node", "POST", "/api/targets", map[string]any{"name": "pwn", "kind": "local"}},
		{"POST /api/bots foreign target", "POST", "/api/bots", map[string]any{"title": "pwn", "targetId": tgtSharedA}},
		{"POST /api/bots foreign device target", "POST", "/api/bots", map[string]any{"title": "pwn", "targetId": tgtAliceDevice}},
		{"POST /api/bots default Local Machine", "POST", "/api/bots", map[string]any{"title": "pwn"}},
		{"POST /api/projects foreign target", "POST", "/api/projects", map[string]any{"name": "pwn", "targetId": tgtSharedA, "cwd": "/"}},
		{"POST /api/projects Local Machine", "POST", "/api/projects", map[string]any{"name": "pwn", "targetId": db.DefaultLocalTargetID, "cwd": "/"}},
		{"PATCH /api/projects foreign target", "PATCH", "/api/projects/" + projB, map[string]any{"targetId": tgtAliceDevice, "cwd": "/"}},
		{"POST /api/threads foreign target", "POST", "/api/threads", map[string]any{"title": "pwn", "targetId": tgtSharedA}},
	}, http.StatusNotFound)

	// 2. Colleague's personal device: Bob (same workspace) names Alice's device.
	refused(bobTok, []route{
		{"member POST /api/targets colleague device node", "POST", "/api/targets", map[string]any{"name": "pwn", "kind": "local", "nodeId": aliceDevice}},
		{"member POST /api/bots colleague device target", "POST", "/api/bots", map[string]any{"title": "pwn", "targetId": tgtAliceDevice}},
		{"member POST /api/projects colleague device target", "POST", "/api/projects", map[string]any{"name": "pwn", "targetId": tgtAliceDevice, "cwd": "/"}},
		{"member PATCH /api/projects colleague device target", "PATCH", "/api/projects/" + projBob, map[string]any{"targetId": tgtAliceDevice, "cwd": "/"}},
		{"member POST /api/threads colleague device target", "POST", "/api/threads", map[string]any{"title": "pwn", "targetId": tgtAliceDevice}},
	}, http.StatusNotFound, http.StatusForbidden)

	// 3. Node-addressed probes: foreign or colleague nodes, and no node at all, never run.
	for _, tc := range []struct {
		name, tok, query string
	}{
		{"cross-workspace device", malloryTok, "?nodeId=" + aliceDevice},
		{"cross-workspace shared", malloryTok, "?nodeId=" + sharedA},
		{"colleague device", bobTok, "?nodeId=" + aliceDevice},
		{"no nodeId (no default node in jwt mode)", malloryTok, ""},
	} {
		for _, path := range []string{"/api/github/status", "/api/github/repos", "/api/github/repos/victim/private-repo/branches", "/api/targets/discover/docker"} {
			t.Run(tc.name+" "+path, func(t *testing.T) {
				rec := do(tc.tok, "GET", path+tc.query, nil)
				// "loot" only ever comes out of a node (gh output, ssh hosts, containers).
				if strings.Contains(rec.Body.String(), "loot") {
					t.Fatalf("GET %s%s leaked the victim device's data: %d %s", path, tc.query, rec.Code, rec.Body)
				}
			})
		}
	}
	if calls := victim.calls(); len(calls) != 0 {
		t.Fatalf("Alice's personal device ran commands for other users: %v", calls)
	}
	if calls := nodeA.calls(); len(calls) != 0 {
		t.Fatalf("workspace A's node ran commands for workspace B: %v", calls)
	}

	// Nothing above was persisted.
	if got, err := store.GetProject(ctx, projB); err != nil || got.TargetID != tgtB {
		t.Fatalf("mallory's project was re-pointed: %+v err=%v", got, err)
	}
	if got, err := store.GetProject(ctx, projBob); err != nil || got.TargetID != tgtBob {
		t.Fatalf("bob's project was re-pointed: %+v err=%v", got, err)
	}

	// 4. Own shared node / own device: allowed and actually reaches the node.
	if rec := do(bobTok, "GET", "/api/targets/discover/docker?nodeId="+sharedA, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "loot-postgres") {
		t.Fatalf("member on A's shared node discover: %d %s", rec.Code, rec.Body)
	}
	if rec := do(aliceTok, "GET", "/api/github/repos?nodeId="+aliceDevice, nil); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "private-repo") {
		t.Fatalf("owner gh on own device: %d %s", rec.Code, rec.Body)
	}
	created(do(aliceTok, "POST", "/api/targets", map[string]any{"name": "Alice docker via Mac", "kind": "docker", "nodeId": aliceDevice, "docker": map[string]any{"containerName": "devbox"}}), "owner target on own device")
	created(do(aliceTok, "POST", "/api/bots", map[string]any{"title": "Alice bot", "targetId": tgtAliceDevice}), "owner bot on own device")
	created(do(bobTok, "POST", "/api/bots", map[string]any{"title": "Bob bot", "targetId": tgtSharedA}), "member bot on shared target")
	created(do(aliceTok, "POST", "/api/projects", map[string]any{"name": "Alice proj " + suffix, "targetId": tgtAliceDevice, "cwd": "/Users/alice/src"}), "owner project on own device")
	if rec := do(bobTok, "PATCH", "/api/projects/"+projBob, map[string]any{"targetId": tgtSharedA}); rec.Code != http.StatusOK {
		t.Fatalf("member re-points own project at a shared target: %d %s", rec.Code, rec.Body)
	}
}
