package turn_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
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

func (cloudTokens) LiveNodeTokens(context.Context, string) (int, error) { return 0, nil }

func (cloudTokens) IssueSandboxNodeToken(context.Context, string, string, string, int64, time.Duration) (string, error) {
	return "ton_nt_test", nil
}
func (cloudTokens) AcceptSandboxNodeToken(context.Context, string, string, string, int64, time.Duration, string) error {
	return nil
}
func (cloudTokens) RevokeNodeTokens(context.Context, string) error { return nil }

type cloudNodesUp struct{}

func (cloudNodesUp) Connected(string) bool { return true }
func (cloudNodesUp) Disconnect(string)     {}
func (cloudNodesUp) Drop(string, string)   {}

// cloudStore adds the sandbox request id column to memStore.
type cloudStore struct {
	*memStore
	mu    sync.Mutex
	reqs  map[string]string
	setup map[string]*protocol.ThreadCheckoutStatus
	env   *machines.EnvironmentSpec // of every project (nil = none has one)
}

func (s *cloudStore) GetEnvironmentByProject(context.Context, string) (machines.Environment, error) {
	if s.env == nil {
		return machines.Environment{}, db.ErrNotFound
	}
	return machines.Environment{Spec: *s.env}, nil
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

// cloudThreadRow puts a thread into the database. The turn tests keep theirs in memory, but a sandbox starts only for
// one that exists: a deletion locks its row.
func cloudThreadRow(t *testing.T, pg *db.DB, wsID, id string) {
	t.Helper()
	if err := pg.SeedLocalDefaults(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := pg.Pool().Exec(context.Background(), `INSERT INTO threads (id, workspace_id, target_id, title, harness, status) VALUES ($1, $2, $3, 't', 'claude-code', 'idle')
		ON CONFLICT (id) DO UPDATE SET workspace_id = $2`, id, wsID, db.DefaultLocalTargetID); err != nil {
		t.Fatal(err)
	}
}

// cloudTurnEnv is a coordinator wired to a fake-provider sandbox service and a cloud thread
// "th-cloud" on project "p-skills" (repoURL "" = a folder-only project).
type cloudTurnEnv struct {
	pg    *db.DB
	svc   *sandbox.Service
	f     *machineTurnFixture
	cs    *cloudStore
	bc    *captureBroadcaster
	coord *turn.Coordinator
	reqs  *[]harness.TurnRequest
	// onRun (optional) runs inside each harness call with the turn's request (TON-347: an agent
	// shell in the sandbox).
	onRun *func(harness.TurnRequest)
	// onlyUsers is a file that can limit Cloud to named people (TON-418); it doesn't exist at first.
	onlyUsers string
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
	return newCloudTurnEnvOn(t, repoURL, mutate, route, fake.Options{}, cloudNodesUp{})
}

// newCloudTurnEnvOn: with a provider and agent connections of the test's own.
func newCloudTurnEnvOn(t *testing.T, repoURL string, mutate func(*protocol.Project), route *turn.RouteInfo, provider fake.Options, nodes sandbox.Nodes) *cloudTurnEnv {
	t.Helper()
	pg, wsID := cloudFixture(t)
	ctx := context.Background()

	// The sandbox: a fake provider service in this workspace's DB, recorded (no processes).
	svcID := fmt.Sprintf("svc_turn_%d", time.Now().UnixNano())
	provider.Record, provider.TickEvery = true, 50*time.Millisecond
	drv := fake.New(provider)
	t.Cleanup(drv.Close)
	if _, err := pg.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = pg.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider, cfg.OnlyUsersFile = "e2b", filepath.Join(t.TempDir(), "only-users")
	svc := sandbox.New(sandbox.Options{Store: pg, Config: cfg, Scope: "turn-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("not this test's service")
			}
			return drv, nil
		}},
		Tokens: cloudTokens{}, Nodes: nodes, ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud-test.example"})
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

	cloudThreadRow(t, pg, wsID, "th-cloud")
	reg := harness.NewRegistry(nil)
	reqs := &[]harness.TurnRequest{}
	onRun := new(func(harness.TurnRequest))
	for _, h := range []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessCodex, protocol.HarnessOpenCode} {
		reg.Register(&fakeRunner{id: h, run: func(_ context.Context, req harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
			*reqs = append(*reqs, req)
			if fn := *onRun; fn != nil {
				fn(req)
			}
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
	return &cloudTurnEnv{pg: pg, svc: svc, f: f, cs: cs, bc: bc, coord: coord, reqs: reqs, onRun: onRun, onlyUsers: cfg.OnlyUsersFile}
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
	// It ran in the main checkout of a fresh clone, where the setup runs (TON-614), with the cloud wording.
	if !strings.HasSuffix(req.Cwd, "/skills") || !strings.Contains(req.SystemInstructions, "temporary cloud sandbox") {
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
		return r.Shell && strings.Contains(r.Command, `push -q origin "$sha:refs/heads/$cur"`)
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
	if got, err := e.f.store.GetThread(ctx, "th-cloud"); err != nil || got.Cwd != req.Cwd {
		t.Fatalf("thread cwd = %q (err=%v), want the sandbox path %q", got.Cwd, err, req.Cwd)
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
	got, err := e.f.store.GetThread(ctx, "th-cloud")
	if err != nil {
		t.Fatalf("GetThread: %v", err)
	}
	if strings.HasPrefix(reqs[0].Cwd, "/Users/") || strings.HasPrefix(got.Cwd, "/Users/") {
		t.Fatalf("turn cwd %q / thread cwd %q still a device path", reqs[0].Cwd, got.Cwd)
	}
	// The thread works in the main checkout, on its own branch: there is no worktree (TON-614).
	if !strings.HasSuffix(got.Cwd, "/skills") {
		t.Fatalf("thread cwd %q should be the checkout root", got.Cwd)
	}
	if got.WorktreePath != "" || reqs[0].Cwd != got.Cwd {
		t.Fatalf("turn cwd %q, want the checkout %q and no worktree %q", reqs[0].Cwd, got.Cwd, got.WorktreePath)
	}
	if on, err := exec.Command("git", "-C", got.Cwd, "symbolic-ref", "--short", "HEAD").Output(); err != nil || got.Branch == "" || strings.TrimSpace(string(on)) != got.Branch {
		t.Fatalf("the checkout is on %q, want the thread's branch %q (%v)", on, got.Branch, err)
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

// Cloud for named people (TON-418): neither a thread of somebody else nor their message in a named person's thread starts a
// sandbox, whoever or whatever sends it.
func TestCloudTurnOnlyForNamedPeople(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, creator, sender string
		runs                  bool
	}{
		{"their own thread", "usr-a", "usr-a", true}, {"an agent or timer in it", "usr-a", "", true}, {"somebody else writes there", "usr-a", "usr-b", false},
		{"a named person in another's thread", "usr-b", "usr-a", false}, {"an agent of somebody else", "usr-b", "", false}, {"nobody known", "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newCloudTurnEnv(t, "", func(p *protocol.Project) { p.Name, p.Cwd = "scratch", "" })
			if err := os.WriteFile(e.onlyUsers, []byte("usr-a"), 0o600); err != nil {
				t.Fatal(err)
			}
			th := e.f.store.threads["th-cloud"]
			th.CreatedByUserID = tc.creator
			e.f.store.threads["th-cloud"] = th
			_, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "go", UserID: tc.sender})
			_ = e.coord.WaitThreadIdle(ctx, "th-cloud")
			var boxes int
			if qerr := e.pg.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM cloud_sandboxes WHERE workspace_id = $1`, th.WorkspaceID).Scan(&boxes); qerr != nil {
				t.Fatal(qerr)
			}
			if (err == nil) != tc.runs || (len(*e.reqs) == 1) != tc.runs || (boxes == 1) != tc.runs {
				t.Fatalf("err %v, %d runs, %d sandboxes", err, len(*e.reqs), boxes)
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
	raw := harness.BuildRouteEnv(protocol.HarnessOpenCode, got[0])["OPENCODE_CONFIG_CONTENT"]
	var cfg struct {
		Enabled  []string `json:"enabled_providers"`
		Disabled []string `json:"disabled_providers"`
		Model    string   `json:"model"`
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatalf("OPENCODE_CONFIG_CONTENT = %q: %v", raw, err)
	}
	if len(cfg.Enabled) != 1 || cfg.Enabled[0] != harness.OpenCodeProviderID || cfg.Model != harness.OpenCodeProviderID+"/deepseek-flash" {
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

// A device sign-in source is available; a cloud turn must not even ask it for credentials.
type subscriptionCreds struct{ asked int }

func (s *subscriptionCreds) CredentialFor(context.Context, string, protocol.HarnessID, string) (*subscriptions.Credential, error) {
	s.asked++
	return nil, errors.New("unexpected subscription lookup")
}

func TestCloudSubscriptionRouteIsRefusedAndNeverPlaced(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name, routeID, owner, sender string
		harness                      protocol.HarnessID
		resolved                     protocol.ModelRouteKind
	}{
		{"Claude owner", "subscription:claude", "owner", "owner", protocol.HarnessClaudeCode, protocol.RouteKindSubscription},
		{"Codex owner", "subscription:codex", "owner", "owner", protocol.HarnessCodex, protocol.RouteKindSubscription},
		{"editor", "subscription:codex", "owner", "editor", protocol.HarnessCodex, protocol.RouteKindSubscription},
		{"wake", "subscription:claude", "owner", "", protocol.HarnessOpenCode, protocol.RouteKindSubscription},
		{"disconnected", "subscription:claude", "owner", "owner", protocol.HarnessClaudeCode, ""},
		{"no creator and stale Official resolution", "subscription:codex", "", "sender", protocol.HarnessCodex, protocol.RouteKindOfficial},
	} {
		t.Run(tc.name, func(t *testing.T) {
			route := turn.RouteInfo{RouteKind: tc.resolved}
			switch tc.resolved {
			case protocol.RouteKindSubscription:
				route.Meta.RouteID = tc.routeID
			case protocol.RouteKindOfficial:
				route.Meta.RouteID = "official"
			}
			e := newCloudTurnEnvRoute(t, "", nil, &route)
			creds := &subscriptionCreds{}
			e.coord.SetSubscriptionCredentials(creds)
			issuer := &senderIssuer{}
			e.coord.SetTurnTokenIssuer(issuer)
			th := e.f.store.threads["th-cloud"]
			th.Harness, th.RouteID, th.CreatedByUserID = tc.harness, tc.routeID, tc.owner
			e.f.store.threads[th.ID] = th
			rec, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "hello", UserID: tc.sender})
			if err != nil {
				t.Fatal(err)
			}
			if err := e.coord.WaitThreadIdle(ctx, th.ID); err != nil {
				t.Fatal(err)
			}
			got := e.f.store.turns[rec.ID]
			if got.Status != protocol.TurnStatusFailed || got.ErrorCode != turn.ErrorCodeCloudSubscription || !strings.Contains(got.ErrorMessage, "add one in Settings > Models") || !strings.Contains(got.ErrorMessage, "connect a computer") {
				t.Fatalf("turn = %s %s %q", got.Status, got.ErrorCode, got.ErrorMessage)
			}
			if rows, _, err := e.pg.ListCloudSandboxes(ctx, db.CloudSandboxFilter{ThreadID: th.ID, Limit: 5}); err != nil || len(rows) != 0 {
				t.Fatalf("sandboxes = %d, error = %v", len(rows), err)
			}
			if len(*e.reqs) != 0 || creds.asked != 0 || len(issuer.users) != 0 || e.f.mach.count(func(target.ExecRequest) bool { return true }) != 0 {
				t.Fatal("refusal must precede all credential lookups, token issuance and sandbox commands")
			}
		})
	}
}

func TestCloudSubscriptionCannotUseRunningSandboxForAuxWork(t *testing.T) {
	ctx := context.Background()
	e := newCloudTurnEnv(t, "", nil)
	if _, err := e.coord.StartTurn(ctx, "th-cloud", turn.StartTurnInput{Message: "start on BYOK"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, "th-cloud"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pg.GetLiveThreadSandbox(ctx, "th-cloud"); err != nil || len(*e.reqs) != 1 {
		t.Fatalf("expected a running sandbox after a BYOK turn: %v", err)
	}
	th, err := e.f.store.GetThread(ctx, "th-cloud")
	if err != nil {
		t.Fatal(err)
	}
	// Baseline: while on BYOK, aux work can target the running sandbox through the gateway.
	if tgt, _, auxReq := e.coord.BuildAuxTurnRequest(ctx, th); tgt == nil || !strings.Contains(auxReq.RouteMeta.BaseURL, "/gateway/r/") {
		t.Fatalf("expected aux request on BYOK cloud thread, got tgt=%v base=%q", tgt != nil, auxReq.RouteMeta.BaseURL)
	}
	// Explicit subscription route ID: aux work and side questions fail closed.
	th.RouteID = "subscription:claude"
	if _, err := e.f.store.UpdateThread(ctx, th); err != nil {
		t.Fatal(err)
	}
	if tgt, _, _ := e.coord.BuildAuxTurnRequest(ctx, th); tgt != nil {
		t.Fatal("a subscription route must not run an auxiliary CLI in an existing sandbox")
	}
	_, err = e.coord.AskBtw(ctx, th.ID, "question", nil)
	var routeErr *turn.RouteError
	if !errors.As(err, &routeErr) || routeErr.Code != turn.ErrorCodeCloudSubscription {
		t.Fatalf("side question: %v", err)
	}
	// Empty routeId whose model resolves to a subscription: still fails closed with cloud_subscription.
	e.coord.SetUserRouteResolver(func(context.Context, string, string, string, string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: "subscription:claude"}}
	})
	th.RouteID = ""
	if _, err := e.f.store.UpdateThread(ctx, th); err != nil {
		t.Fatal(err)
	}
	if tgt, _, _ := e.coord.BuildAuxTurnRequest(ctx, th); tgt != nil {
		t.Fatal("a resolved subscription route must not run an auxiliary CLI in an existing sandbox")
	}
	_, err = e.coord.AskBtw(ctx, th.ID, "question", nil)
	routeErr = nil
	if !errors.As(err, &routeErr) || routeErr.Code != turn.ErrorCodeCloudSubscription {
		t.Fatalf("resolved subscription side question: %v", err)
	}
}

func TestCloudSubscriptionRewindClearsUnrewoundCodexSession(t *testing.T) {
	ctx := context.Background()
	e := newCloudTurnEnv(t, "", nil)
	th := e.f.store.threads["th-cloud"]
	th.Harness = protocol.HarnessCodex
	e.f.store.threads[th.ID] = th
	if _, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "turn 1"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	t2, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "turn 2"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	th, err = e.f.store.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	th.HarnessSessionID = "sess-codex-1"
	th.RouteID = "subscription:codex"
	if _, err := e.f.store.UpdateThread(ctx, th); err != nil {
		t.Fatal(err)
	}
	beforeExecs := e.f.mach.count(func(target.ExecRequest) bool { return true })
	if _, err := e.coord.RewindTurn(ctx, th.ID, t2.ID, false); err != nil {
		t.Fatalf("RewindTurn: %v", err)
	}
	afterExecs := e.f.mach.count(func(target.ExecRequest) bool { return true })
	if afterExecs != beforeExecs {
		t.Fatalf("expected no sandbox exec during refused subscription rewind, got %d new execs", afterExecs-beforeExecs)
	}
	rewound, err := e.f.store.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rewound.HarnessSessionID != "" {
		t.Fatalf("expected Codex session ID cleared when native rollback cannot run, got %q", rewound.HarnessSessionID)
	}
}

func TestCloudRouteGuardDeletedBYOKForeignPersonalAndOpenCodeAuxLock(t *testing.T) {
	ctx := context.Background()
	// 1. Deleted/disabled BYOK provider resolves to RouteKindSubscription fallback with a non-subscription
	// routeId -> must report cloud_no_route, NOT cloud_subscription.
	t.Run("deleted BYOK reports cloud_no_route", func(t *testing.T) {
		deleted := turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: "prov_deleted_123"}}
		e := newCloudTurnEnvRoute(t, "", nil, &deleted)
		th := e.f.store.threads["th-cloud"]
		th.RouteID = "prov_deleted_123"
		e.f.store.threads[th.ID] = th
		rec, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "hello"})
		if err != nil {
			t.Fatal(err)
		}
		_ = e.coord.WaitThreadIdle(ctx, th.ID)
		got := e.f.store.turns[rec.ID]
		if got.Status != protocol.TurnStatusFailed || got.ErrorCode != turn.ErrorCodeCloudNoRoute {
			t.Fatalf("turn = %s %s %q, want %s", got.Status, got.ErrorCode, got.ErrorMessage, turn.ErrorCodeCloudNoRoute)
		}
		if rows, _, err := e.pg.ListCloudSandboxes(ctx, db.CloudSandboxFilter{ThreadID: th.ID, Limit: 5}); err != nil || len(rows) != 0 {
			t.Fatalf("sandboxes = %d, err = %v", len(rows), err)
		}
	})
	// 2. Foreign personal BYOK key must fail BEFORE a sandbox starts (never bill a sandbox).
	t.Run("foreign personal BYOK fails before sandbox start", func(t *testing.T) {
		foreign := turn.ForeignPersonalRoute("prov-alice")
		e := newCloudTurnEnvRoute(t, "", nil, &foreign)
		th := e.f.store.threads["th-cloud"]
		th.RouteID, th.CreatedByUserID = "prov-alice", "alice"
		e.f.store.threads[th.ID] = th
		rec, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "hello", UserID: "bob"})
		if err != nil {
			t.Fatal(err)
		}
		_ = e.coord.WaitThreadIdle(ctx, th.ID)
		got := e.f.store.turns[rec.ID]
		if got.Status != protocol.TurnStatusFailed || got.ErrorCode != turn.ErrorCodePersonalRouteNotYours {
			t.Fatalf("turn = %s %s %q, want %s", got.Status, got.ErrorCode, got.ErrorMessage, turn.ErrorCodePersonalRouteNotYours)
		}
		if rows, _, err := e.pg.ListCloudSandboxes(ctx, db.CloudSandboxFilter{ThreadID: th.ID, Limit: 5}); err != nil || len(rows) != 0 {
			t.Fatalf("a sandbox started for a foreign personal route: %d, err = %v", len(rows), err)
		}
	})
	// 3. Cloud OpenCode aux request (for /btw or carry-over summary) stays locked to the gateway provider.
	t.Run("cloud opencode aux request carries harness lock", func(t *testing.T) {
		e := newCloudTurnEnv(t, "", nil)
		th := e.f.store.threads["th-cloud"]
		th.Harness = protocol.HarnessOpenCode
		e.f.store.threads[th.ID] = th
		if _, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "hello"}); err != nil {
			t.Fatal(err)
		}
		_ = e.coord.WaitThreadIdle(ctx, th.ID)
		th, _ = e.f.store.GetThread(ctx, th.ID)
		tgt, _, auxReq := e.coord.BuildAuxTurnRequest(ctx, th)
		if tgt == nil || auxReq.ExtraEnv["OPENCODE_CONFIG_CONTENT"] == "" || auxReq.RouteMeta.ProviderModelID != "deepseek-flash" {
			t.Fatalf("opencode aux request missing cloud harness lock: tgt=%v cfg=%q model=%q", tgt != nil, auxReq.ExtraEnv["OPENCODE_CONFIG_CONTENT"], auxReq.RouteMeta.ProviderModelID)
		}
	})
	// 4. Carry-over summarization during an editor's turn runs with the editor's sender context
	// so buildAuxTurnRequest resolves the editor's routes/token, never the thread creator's.
	t.Run("carryover summarizer carries editor sender", func(t *testing.T) {
		e := newCloudTurnEnv(t, "", nil)
		th := e.f.store.threads["th-cloud"]
		th.CreatedByUserID = "alice"
		th.MessageCount = 85
		e.f.store.threads[th.ID] = th
		big := strings.Repeat("word ", 700)
		for i := 1; i <= 80; i++ {
			id := fmt.Sprintf("old-%d", i)
			e.f.store.turns[id] = protocol.TurnRecord{
				ID: id, ThreadID: th.ID, TurnIndex: i, UserMessage: big, Status: protocol.TurnStatusCompleted,
			}
		}
		var summaries int
		var gotSender string
		e.coord.SetContextSummarizer(func(sumCtx context.Context, _ protocol.Thread, _ string) (string, error) {
			summaries++
			gotSender = turn.SenderFrom(sumCtx)
			return "summary", nil
		})
		if _, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "editor follow-up", UserID: "bob"}); err != nil {
			t.Fatal(err)
		}
		_ = e.coord.WaitThreadIdle(ctx, th.ID)
		if summaries != 1 || gotSender != "bob" {
			t.Fatalf("summaries=%d sender=%q, want 1 and %q", summaries, gotSender, "bob")
		}
	})
	// 5. On a local/device thread owned by Alice, editor Bob's aux request on Bob's personal BYOK
	// key must proxy through the gateway (never placing Bob's raw key on Alice's machine).
	t.Run("editor aux request on owner device proxies through gateway", func(t *testing.T) {
		store := newMemStore()
		th := protocol.Thread{
			ID: "th-local", WorkspaceID: "default", TargetID: "local-target",
			CreatedByUserID: "alice", Harness: protocol.HarnessClaudeCode, RouteID: "prov-bob",
			Status: protocol.ThreadStatusIdle,
		}
		store.threads[th.ID] = th
		coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, harness.NewRegistry(nil), nil, nil)
		coord.SetUserRouteResolver(func(_ context.Context, _, userID, _, _ string) turn.RouteInfo {
			if userID == "bob" {
				return turn.RouteInfo{RouteKind: protocol.RouteKindBYOK, Meta: harness.RouteMeta{RouteID: "prov-bob", BaseURL: "https://llm.example/v1", APIKey: "sk-bob-secret"}}
			}
			return turn.ForeignPersonalRoute("prov-bob")
		})
		// Without a turn token issuer, fail closed so Bob's raw key never lands on Alice's machine.
		if tgt, _, _ := coord.BuildAuxTurnRequest(turn.WithSender(ctx, "bob"), th); tgt != nil {
			t.Fatal("expected fail-closed aux request without turn token issuer for editor personal key")
		}
		// With a turn token issuer, proxy through the gateway with a turn token, never the raw key.
		coord.SetTurnTokenIssuer(&senderIssuer{})
		tgt, _, req := coord.BuildAuxTurnRequest(turn.WithSender(ctx, "bob"), th)
		if tgt == nil || !strings.Contains(req.RouteMeta.BaseURL, "/gateway/r/prov-bob") || req.RouteMeta.APIKey == "sk-bob-secret" {
			t.Fatalf("editor aux request leaked raw key or skipped gateway: tgt=%v base=%q key=%q", tgt != nil, req.RouteMeta.BaseURL, req.RouteMeta.APIKey)
		}
	})
}
