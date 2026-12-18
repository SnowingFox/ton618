package turn_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/testdb"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Continue in cloud (TON-203): a thread on the workspace cloud target runs in a sandbox the
// turn starts (fake provider, recorded), with injection steps in the Setup block, the request
// id on the turn, the agent wording, and the branch pushed at the end.

type cloudTokens struct{}

func (cloudTokens) IssueSandboxNodeToken(context.Context, string, string, string, int64, time.Duration) (string, error) {
	return "ton_nt_test", nil
}
func (cloudTokens) RevokeNodeTokens(context.Context, string) error { return nil }

type cloudNodesUp struct{}

func (cloudNodesUp) Connected(string) bool { return true }

// cloudStore adds the sandbox request id column to memStore.
type cloudStore struct {
	*memStore
	mu    sync.Mutex
	reqs  map[string]string
	setup map[string]*protocol.ThreadCheckoutStatus
}

func (s *cloudStore) SetTurnSetupStatus(_ context.Context, turnID string, st *protocol.ThreadCheckoutStatus) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.setup == nil {
		s.setup = map[string]*protocol.ThreadCheckoutStatus{}
	}
	s.setup[turnID] = st
	return nil
}

func (s *cloudStore) SetTurnSandboxRequestID(_ context.Context, turnID, requestID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reqs[turnID] = requestID
	return nil
}

func cloudFixture(t *testing.T) (*db.DB, string) {
	t.Helper()
	dsn := testdb.DSN(t)
	store, err := db.Open(context.Background(), dsn)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(context.Background()); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	ws, err := store.CreateWorkspace(context.Background(), protocol.Workspace{Name: "cloud-turn-" + suffix, Slug: "cloud-turn-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID) })
	return store, ws.ID
}

// cloudTurnEnv is a coordinator wired to a fake-provider sandbox service and a cloud thread
// "th-cloud" on project "p-skills" (repoURL "" = a folder-only project).
type cloudTurnEnv struct {
	pg    *db.DB
	f     *machineTurnFixture
	cs    *cloudStore
	bc    *captureBroadcaster
	coord *turn.Coordinator
	reqs  *[]harness.TurnRequest
}

// cloudBYOK is the model route cloud tests run on: a BYOK route the gateway proxies.
var cloudBYOK = turn.RouteInfo{RouteKind: protocol.RouteKindBYOK, Meta: harness.RouteMeta{RouteID: "byok-test", RouteLabel: "Test",
	BaseURL: "https://llm.example/v1", APIKey: "sk-test", Provider: "openai", ProviderModelID: "deepseek-flash"}}

func newCloudTurnEnv(t *testing.T, repoURL string, mutate func(*protocol.Project)) *cloudTurnEnv {
	return newCloudTurnEnvRoute(t, repoURL, mutate, &cloudBYOK)
}

// newCloudTurnEnvRoute: route nil = the thread has no route of its own (subscription fallback).
func newCloudTurnEnvRoute(t *testing.T, repoURL string, mutate func(*protocol.Project), route *turn.RouteInfo) *cloudTurnEnv {
	t.Helper()
	pg, wsID := cloudFixture(t)
	ctx := context.Background()

	// The sandbox: a fake provider service in this workspace's DB, recorded (no processes).
	svcID := fmt.Sprintf("svc_turn_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true, TickEvery: 50 * time.Millisecond})
	t.Cleanup(drv.Close)
	if _, err := pg.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: "local", Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{Store: pg, Config: cfg, Scope: "turn-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("not this test's service")
			}
			return drv, nil
		}},
		Tokens: cloudTokens{}, Nodes: cloudNodesUp{}, ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud-test.example"})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}

	// The coordinator: memStore threads/turns; the sandbox's node is a shell target with a
	// clone-able remote.
	f := newMachineTurnFixture(t, repoURL, protocol.Thread{ID: "th-cloud", ProjectID: "p-skills", Title: "Skills", Branch: "ton/fix"})
	cs := &cloudStore{memStore: f.store, reqs: map[string]string{}}
	cloudTgt := protocol.ExecutionTarget{ID: db.CloudTargetID(wsID), WorkspaceID: wsID, NodeID: db.CloudPlaceholderNodeID(wsID), Name: "Cloud", Kind: protocol.TargetKindCloud, Status: protocol.TargetStatusOnline}
	f.store.targets[cloudTgt.ID] = cloudTgt
	th := f.store.threads["th-cloud"]
	th.TargetID, th.WorkspaceID = cloudTgt.ID, wsID
	f.store.threads["th-cloud"] = th
	proj := f.store.projects["p-skills"]
	proj.WorkspaceID, proj.TargetID = wsID, ""
	if mutate != nil {
		mutate(&proj)
	}
	f.store.projects["p-skills"] = proj

	// The sandbox's "remote" thread row must exist for the live-sandbox uniqueness index.
	if _, err := pg.Pool().Exec(ctx, `INSERT INTO threads (id, workspace_id, target_id, title, harness, status) VALUES ($1, $2, 'local-target', 't', 'claude-code', 'idle') ON CONFLICT DO NOTHING`, "th-cloud", wsID); err != nil {
		t.Logf("thread row (optional): %v", err)
	}
	reg := harness.NewRegistry(nil)
	reqs := &[]harness.TurnRequest{}
	for _, h := range []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessCodex, protocol.HarnessOpenCode} {
		reg.Register(&fakeRunner{id: h, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			*reqs = append(*reqs, req)
			return &harness.TurnOutcome{FinalText: "ok"}, nil
		}})
	}
	bc := &captureBroadcaster{}
	coord := turn.NewCoordinator(cs, stubNodeResolver{rt: &stubNodeRuntime{tgt: f.mach}}, reg, bc, nil)
	coord.SetTitleGenerator(func(context.Context, protocol.Thread, target.ExecutionTarget, harness.TurnRequest, string) (string, error) {
		return "Test title", nil
	})
	coord.SetCloud(svc, nil)
	if route != nil {
		r := *route
		coord.SetUserRouteResolver(func(context.Context, string, string, string, string) turn.RouteInfo { return r })
		coord.SetTurnTokenIssuer(&senderIssuer{})
	}
	return &cloudTurnEnv{pg: pg, f: f, cs: cs, bc: bc, coord: coord, reqs: reqs}
}

// lastCheckout is the last published Setup environment block of th-cloud.
func (e *cloudTurnEnv) lastCheckout() *protocol.ThreadCheckoutStatus {
	var st *protocol.ThreadCheckoutStatus
	e.bc.mu.Lock()
	defer e.bc.mu.Unlock()
	for _, ev := range e.bc.wsEv {
		if ev.Type == "thread.checkout" && ev.ThreadID == "th-cloud" && ev.Checkout != nil {
			st = ev.Checkout
		}
	}
	return st
}

func TestCloudTurnStartsSandboxInjectsAndPushes(t *testing.T) {
	ctx := context.Background()
	remote := bareRemote(t)
	e := newCloudTurnEnv(t, remote, nil)
	pg, f, cs, bc, coord := e.pg, e.f, e.cs, e.bc, e.coord
	_ = bc

	rec, err := coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatal(err)
	}
	reqs := *e.reqs
	if len(reqs) != 1 {
		turnRec := f.store.turns[rec.ID]
		t.Fatalf("harness runs = %d (turn %s %s: %s)", len(reqs), turnRec.Status, turnRec.ErrorCode, turnRec.ErrorMessage)
	}
	req := reqs[0]
	// It ran in the thread's worktree of a fresh clone, with the cloud wording.
	if !strings.Contains(req.Cwd, "ton") || !strings.Contains(req.SystemInstructions, "disposable cloud sandbox") {
		t.Fatalf("cwd %q / instructions missing cloud note", req.Cwd)
	}
	if got := req.ExtraEnv["TON618_API_URL"]; got != "https://cloud-test.example" {
		t.Fatalf("TON618_API_URL = %q, want the cloud server URL", got)
	}
	// The request id is on the turn and the stream carried sandbox_status ... ready.
	reqID := cs.reqs[rec.ID]
	if !strings.HasPrefix(reqID, "req_") {
		t.Fatalf("turn sandbox request id = %q", reqID)
	}
	var stages []string
	for _, ev := range f.store.events["th-cloud"] {
		if ev.Event.Type == "sandbox_status" {
			stages = append(stages, ev.Event.Status)
			if ev.Event.RequestID != "" && ev.Event.RequestID != reqID {
				t.Fatalf("stream request id %q != turn %q", ev.Event.RequestID, reqID)
			}
		}
	}
	if len(stages) == 0 || stages[len(stages)-1] != protocol.SandboxStageReady {
		t.Fatalf("sandbox stages = %v, want … ready", stages)
	}
	// Setup block: sandbox and injection steps (the last published thread.checkout).
	st := e.lastCheckout()
	if st == nil || st.Sandbox == nil || st.Sandbox.RequestID != reqID || st.Phase != protocol.CheckoutPhaseReady {
		t.Fatalf("checkout status = %+v", st)
	}
	ids := map[string]bool{}
	for _, s := range st.Steps {
		ids[s.ID] = true
	}
	for _, want := range []string{protocol.CheckoutStepSandboxRequest, protocol.CheckoutStepSandboxStart, protocol.CheckoutStepAgentBootstrap,
		protocol.CheckoutStepGitFetch, protocol.CheckoutStepGitCheckout, protocol.CheckoutStepHarnessConfig} {
		if !ids[want] {
			t.Fatalf("missing step %s in %+v", want, st.Steps)
		}
	}
	// The sandbox is live, held no more, and the branch was pushed at the end.
	live, err := pg.GetLiveThreadSandbox(ctx, "th-cloud")
	if err != nil || live.BusyHolder != "" || live.State != protocol.CloudSandboxRunning {
		t.Fatalf("live sandbox %+v err %v", live, err)
	}
	if f.mach.count(func(r target.ExecRequest) bool {
		return r.Shell && strings.Contains(r.Command, "git push -q -u origin")
	}) == 0 {
		t.Fatal("the thread branch was not pushed at the end of the turn")
	}

	// A second turn reuses the sandbox (same request id), no second clone.
	rec2, err := coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "again"})
	if err != nil {
		t.Fatal(err)
	}
	_ = coord.WaitThreadIdle(ctx, "th-cloud")
	if cs.reqs[rec2.ID] != reqID {
		t.Fatalf("second turn sandbox %q, want the same %q", cs.reqs[rec2.ID], reqID)
	}
	if n := f.mach.count(isClone); n != 1 {
		t.Fatalf("clones = %d, want 1", n)
	}
}

// TON-209: a folder-only project (no git remote, its folder on a Mac) in the cloud. The turn
// runs in /workspace, never in the Mac path (which made every harness fail with "fork/exec
// <binary>: no such file or directory"), every injection step is listed with skipped ones and
// their reason, and the agent is told the code is only on the device.
func TestCloudTurnFolderProjectRunsInWorkspaceAndSaysWhy(t *testing.T) {
	ctx := context.Background()
	e := newCloudTurnEnv(t, "", func(p *protocol.Project) {
		p.Name, p.Cwd, p.TargetID = "ton618", "/Users/someone/ton618", "local-target"
	})
	e.f.store.targets["local-target"] = protocol.ExecutionTarget{ID: "local-target", Name: "Studio Mac", Kind: protocol.TargetKindLocal}
	// The thread still carries the device cwd from before Continue in cloud.
	th := e.f.store.threads["th-cloud"]
	th.Cwd = "/Users/someone/ton618"
	e.f.store.threads["th-cloud"] = th

	rec, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "what is this project?"})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatal(err)
	}
	reqs := *e.reqs
	if len(reqs) != 1 {
		tr := e.f.store.turns[rec.ID]
		t.Fatalf("harness runs = %d (turn %s %s: %s)", len(reqs), tr.Status, tr.ErrorCode, tr.ErrorMessage)
	}
	req := reqs[0]
	// The sandbox's workspace: /workspace on real templates; this test sandbox has none, so its
	// $HOME (like project checkouts). Never the device folder.
	sandboxHome, _ := filepath.EvalSymlinks(e.f.mach.home)
	if req.Cwd != protocol.MachineWorkspaceRoot && req.Cwd != sandboxHome {
		t.Fatalf("cwd = %q, want the sandbox workspace (never the device path)", req.Cwd)
	}
	if strings.HasPrefix(req.Cwd, "/Users/someone") {
		t.Fatalf("cwd = %q is the device path", req.Cwd)
	}
	if !strings.Contains(req.SystemInstructions, "ton618 has no git remote; its code is only on Studio Mac") ||
		!strings.Contains(req.SystemInstructions, "Continue on Studio Mac") {
		t.Fatalf("agent brief does not say why the code is missing:\n%s", req.SystemInstructions)
	}
	if got := e.f.store.threads["th-cloud"].Cwd; got != req.Cwd {
		t.Fatalf("thread cwd = %q, want the sandbox path %q", got, req.Cwd)
	}

	st := e.lastCheckout()
	if st == nil || st.Phase != protocol.CheckoutPhaseReady || st.Sandbox == nil || !st.Sandbox.NoCode {
		t.Fatalf("checkout status = %+v", st)
	}
	byID := map[string]protocol.CheckoutStep{}
	for _, s := range st.Steps {
		byID[s.ID] = s
	}
	fetch := byID[protocol.CheckoutStepGitFetch]
	if fetch.Status != protocol.CheckoutStepSkipped || fetch.Detail != "skipped: ton618 has no git remote (its folder is on Studio Mac)" {
		t.Fatalf("fetch step = %+v", fetch)
	}
	for _, id := range []string{protocol.CheckoutStepGitCheckout, protocol.CheckoutStepEnvInject, protocol.CheckoutStepRefresh, protocol.CheckoutStepStartup} {
		if s := byID[id]; s.Status != protocol.CheckoutStepSkipped || !strings.HasPrefix(s.Detail, "skipped: ") {
			t.Fatalf("step %s = %+v, want skipped with a reason", id, s)
		}
	}
	if s := byID[protocol.CheckoutStepHarnessConfig]; s.Status != protocol.CheckoutStepCompleted {
		t.Fatalf("harness step = %+v", s)
	}
	// The block is kept on the turn too (a reload shows it for this turn).
	if saved := e.cs.setup[rec.ID]; saved == nil || len(saved.Steps) != len(st.Steps) {
		t.Fatalf("turn setup status = %+v", saved)
	}
}

// TON-209 (captain check 2): a cloud thread created before the fix still carries a Mac cwd; its
// next turn runs in the sandbox worktree and rewrites thread.cwd to the sandbox path.
func TestCloudTurnSelfCorrectsAStaleDeviceCwd(t *testing.T) {
	ctx := context.Background()
	e := newCloudTurnEnv(t, bareRemote(t), nil)
	th := e.f.store.threads["th-cloud"]
	th.Cwd = "/Users/me/dev/skills" // the project's Mac folder, left over from before the fix
	e.f.store.threads["th-cloud"] = th
	if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatal(err)
	}
	reqs := *e.reqs
	if len(reqs) != 1 {
		t.Fatalf("harness runs = %d", len(reqs))
	}
	got := e.f.store.threads["th-cloud"]
	if strings.HasPrefix(reqs[0].Cwd, "/Users/") || strings.HasPrefix(got.Cwd, "/Users/") {
		t.Fatalf("turn cwd %q / thread cwd %q still a device path", reqs[0].Cwd, got.Cwd)
	}
	// Cwd is the checkout root; the worktree lives only in WorktreePath.
	if got.Cwd == got.WorktreePath || !strings.HasSuffix(got.Cwd, "/skills") {
		t.Fatalf("thread cwd %q should be the checkout root (worktree %q)", got.Cwd, got.WorktreePath)
	}
	if got.WorktreePath == "" || reqs[0].Cwd != got.WorktreePath {
		t.Fatalf("turn cwd %q, want the sandbox worktree %q", reqs[0].Cwd, got.WorktreePath)
	}
	st := e.lastCheckout()
	if st == nil || st.Sandbox == nil || st.Sandbox.NoCode {
		t.Fatalf("a repo project has code: %+v", st)
	}
	byID := map[string]protocol.CheckoutStep{}
	for _, s := range st.Steps {
		byID[s.ID] = s
	}
	if s := byID[protocol.CheckoutStepGitFetch]; s.Status != protocol.CheckoutStepCompleted || !strings.HasPrefix(s.Detail, "@ ") {
		t.Fatalf("fetch step = %+v, want completed with the commit", s)
	}
	if s := byID[protocol.CheckoutStepSnapshot]; s.Status != protocol.CheckoutStepSkipped || s.Detail == "" {
		t.Fatalf("snapshot step = %+v, want a skipped line with its reason", s)
	}
}

// TON-209: in a sandbox the harness runs only on the thread's ton618 route. Without one the turn
// fails before the harness starts (opencode answered on its built-in free model; codex hung on a
// login it doesn't have). With a gateway route, opencode is locked to that route's provider.
func TestCloudTurnWithoutARouteFailsEarly(t *testing.T) {
	ctx := context.Background()
	for _, h := range []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessCodex, protocol.HarnessOpenCode} {
		t.Run(string(h), func(t *testing.T) {
			e := newCloudTurnEnvRoute(t, "", func(p *protocol.Project) { p.Name, p.Cwd = "scratch", "" }, nil)
			th := e.f.store.threads["th-cloud"]
			th.Harness = h
			e.f.store.threads["th-cloud"] = th
			rec, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "hello"})
			if err != nil {
				t.Fatal(err)
			}
			_ = e.coord.WaitThreadIdle(ctx, "th-cloud")
			got := e.f.store.turns[rec.ID]
			if got.Status != protocol.TurnStatusFailed || got.ErrorCode != turn.ErrorCodeCloudNoRoute || !strings.HasPrefix(got.ErrorMessage, "Pick a model for this thread") {
				t.Fatalf("turn = %s %s %q", got.Status, got.ErrorCode, got.ErrorMessage)
			}
			if len(*e.reqs) != 0 {
				t.Fatal("the harness ran without a route")
			}
		})
	}
}

func TestCloudOpenCodeIsLockedToTheGatewayProvider(t *testing.T) {
	ctx := context.Background()
	e := newCloudTurnEnv(t, "", func(p *protocol.Project) { p.Name, p.Cwd = "scratch", "" })
	th := e.f.store.threads["th-cloud"]
	th.Harness = protocol.HarnessOpenCode
	e.f.store.threads["th-cloud"] = th
	if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "hello"}); err != nil {
		t.Fatal(err)
	}
	_ = e.coord.WaitThreadIdle(ctx, "th-cloud")
	got := *e.reqs
	if len(got) != 1 {
		t.Fatalf("opencode runs = %d", len(got))
	}
	raw := got[0].ExtraEnv["OPENCODE_CONFIG_CONTENT"]
	var cfg struct {
		Enabled  []string `json:"enabled_providers"`
		Disabled []string `json:"disabled_providers"`
		Model    string   `json:"model"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("OPENCODE_CONFIG_CONTENT = %q: %v", raw, err)
	}
	if len(cfg.Enabled) != 1 || cfg.Enabled[0] != "openai" || cfg.Model != "openai/deepseek-flash" {
		t.Fatalf("opencode config = %+v", cfg)
	}
	free := false
	for _, p := range cfg.Disabled {
		if p == "opencode" {
			free = true
		}
	}
	if !free {
		t.Fatalf("the built-in free provider must be disabled: %+v", cfg.Disabled)
	}
	// The route goes through the ton618 gateway, never the key itself.
	if env := harness.BuildRouteEnv(protocol.HarnessOpenCode, got[0]); !strings.Contains(env["OPENAI_BASE_URL"], "/gateway/") || env["OPENAI_API_KEY"] == "sk-test" {
		t.Fatalf("route env = %v", env)
	}
}

// TON-209 guard (TON-210 proxies them later): a subscription route never runs in a sandbox. The
// turn fails before a sandbox starts, and no OAuth token or auth.json reaches it.
type subscriptionCreds struct{ asked int }

func (s *subscriptionCreds) CredentialFor(context.Context, string, protocol.HarnessID, string) (*subscriptions.Credential, error) {
	s.asked++
	return &subscriptions.Credential{Env: map[string]string{"CLAUDE_CODE_OAUTH_TOKEN": "sk-ant-oat-secret"}, CodexAuth: []byte(`{"tokens":{"refresh_token":"rt"}}`)}, nil
}

func TestCloudSubscriptionRouteIsRefusedAndNeverPlaced(t *testing.T) {
	ctx := context.Background()
	sub := turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: "subscription:claude", ProviderModelID: "claude-opus-5-5"}}
	e := newCloudTurnEnvRoute(t, "", func(p *protocol.Project) { p.Name, p.Cwd = "scratch", "" }, &sub)
	creds := &subscriptionCreds{}
	e.coord.SetSubscriptionCredentials(creds)
	th := e.f.store.threads["th-cloud"]
	th.RouteID, th.CreatedByUserID = "subscription:claude", "u-owner"
	e.f.store.threads["th-cloud"] = th
	rec, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "hello", UserID: "u-owner"})
	if err != nil {
		t.Fatal(err)
	}
	_ = e.coord.WaitThreadIdle(ctx, "th-cloud")
	got := e.f.store.turns[rec.ID]
	if got.ErrorCode != turn.ErrorCodeCloudSubscription || got.ErrorMessage != "Subscription sign-ins don't run in cloud sandboxes yet · pick a Magpie or API key model" {
		t.Fatalf("turn = %s %s %q", got.Status, got.ErrorCode, got.ErrorMessage)
	}
	if len(*e.reqs) != 0 || creds.asked != 0 {
		t.Fatalf("harness runs %d, credential lookups %d: nothing may reach the sandbox", len(*e.reqs), creds.asked)
	}
	// No sandbox was started for it, and nothing wrote a sign-in anywhere.
	if rows, _, _ := e.pg.ListCloudSandboxes(ctx, db.CloudSandboxFilter{ThreadID: "th-cloud", Limit: 5}); len(rows) != 0 {
		t.Fatalf("a sandbox started for a refused route: %d", len(rows))
	}
	if e.f.mach.count(func(r target.ExecRequest) bool {
		return strings.Contains(r.Command, "codex-subscriptions") || strings.Contains(string(r.Stdin), "refresh_token") || r.Env["CLAUDE_CODE_OAUTH_TOKEN"] != ""
	}) != 0 {
		t.Fatal("a subscription credential reached the sandbox")
	}
}
