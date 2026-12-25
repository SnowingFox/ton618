package sandbox_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
)

// TestCloudSmoke is the service-level smoke (scripts/cloud-smoke.sh) against a real
// E2B-compatible endpoint: the real Service, state machine and database (a throwaway one),
// short timeouts. It needs TON618_CLOUD_SMOKE=1 and the E2B_* variables. The agent inside is
// started for real (bootstrap prepare + background exec) but its connection is not awaited:
// a sandbox on a remote endpoint can't dial a server on this computer (docs/cloud/LOCAL.md).
// It logs request ids only, never endpoint URLs or keys.
func TestCloudSmoke(t *testing.T) {
	if os.Getenv("TON618_CLOUD_SMOKE") != "1" || strings.TrimSpace(os.Getenv("E2B_API_KEY")) == "" {
		t.Skip("cloud smoke: set TON618_CLOUD_SMOKE=1 and the E2B_* variables")
	}
	ctx := context.Background()
	store := openStore(t) // migrated throwaway database
	suffix := fmt.Sprintf("%d", time.Now().UnixNano())
	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "smoke-" + suffix, Slug: "smoke-" + suffix})
	if err != nil {
		t.Fatal(err)
	}
	tpl := firstSet(os.Getenv("TON618_E2B_TEMPLATE"), "base")
	cfg, err := sandbox.LoadConfig(os.Getenv)
	if err != nil {
		t.Fatalf("config: %v", err)
	}
	cfg.Template = tpl
	// The sandboxes can't reach a server on this computer: the agent comes from the release.
	cfg.AgentURL = firstSet(os.Getenv("TON618_CLOUD_AGENT_URL"), "https://github.com/SnowingFox/ton618/releases/latest/download/ton618-daemon-linux-{arch}")
	cfg.IdleAction = sandbox.IdlePause
	cfg.IdleAfter = 20 * time.Second
	cfg.TurnLeaseTTL = 2 * time.Minute
	cfg.TurnLeaseHeartbeat = 30 * time.Second
	cfg.PausedRetention = 25 * time.Second
	cfg.ReconcileEvery = 2 * time.Second
	cfg.AgentWait = time.Second
	scope := "smoke-" + suffix
	factory := func(row db.CloudServiceRow) (sandbox.Driver, error) {
		var c protocol.CloudServiceE2BConfig
		_ = json.Unmarshal(row.Config, &c)
		return e2b.New(e2b.Config{APIKey: row.APIKey, APIURL: cfg.EnvE2B.APIURL, SandboxURL: cfg.EnvE2B.SandboxURL, Domain: cfg.EnvE2B.Domain,
			MemorySnapshots: cfg.EnvE2B.MemorySnapshots, CAFile: cfg.EnvE2B.CAFile, Template: tpl, UserAgent: "ton618-smoke"})
	}
	svc := sandbox.New(sandbox.Options{Store: store, Config: cfg, Scope: scope,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderE2B: factory},
		Tokens:    tokens{}, Nodes: &agentNodes{},
		ServerWSURL: "wss://smoke.invalid/ws/nodes", ServerBaseURL: firstSet(os.Getenv("TON618_CLOUD_SERVER_URL"), "https://smoke.invalid"),
		AgentBinary: smokeAgent(t)})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	if !svc.Enabled() {
		t.Fatal("the env service did not load (E2B_API_KEY?)")
	}
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: ws.ID, Title: "smoke", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	var created []string
	t.Cleanup(func() {
		c := context.Background()
		for _, id := range created {
			_, _ = svc.Kill(c, id, seenNow(t, store, id), sandbox.Actor{Kind: protocol.CloudActorSystem}, protocol.CloudEndRequest)
		}
		_, _ = store.Pool().Exec(c, `DELETE FROM cloud_sandboxes WHERE workspace_id = $1`, ws.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	logRow := func(step string, r db.CloudSandboxRow) {
		t.Logf("%-22s sandbox=%s request_id=%s state=%s from=%s", step, r.ID, r.RequestID, r.State, r.StartedFrom)
	}

	// 1. create + a turn (hold, exec, release).
	t0 := time.Now()
	st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: ws.ID, ThreadID: th.ID, TurnID: "turn-1", Kind: protocol.CloudSandboxKindThread})
	if err != nil {
		t.Fatalf("create: %v", err)
	}
	created = append(created, st.Row.ID)
	logRow("create", st.Row)
	t.Logf("create+bootstrap took %s", time.Since(t0).Round(time.Millisecond))
	release := svc.Hold(ctx, st, "turn-1", "turn-1")
	res, err := svc.Exec(ctx, st, sandbox.ExecSpec{Cmd: []string{"/bin/bash", "-c", "mkdir -p /workspace && echo smoke > /workspace/marker && cat /workspace/marker && command -v ton618-daemon"}, Timeout: time.Minute})
	if err != nil || res.ExitCode != 0 || !strings.Contains(res.Stdout, "smoke") {
		t.Fatalf("turn exec: %v exit=%d out=%q err=%q", err, res.ExitCode, res.Stdout, res.Stderr)
	}
	t.Logf("turn exec ok (agent at %s)", strings.TrimSpace(strings.Split(res.Stdout, "\n")[1]))
	release(ctx)

	// 2. idle pause (policy, after IdleAfter; the endpoint's own timeout action).
	svc.Start()
	t.Cleanup(svc.Stop)
	paused := waitState(t, store, st.Row.ID, 90*time.Second, protocol.CloudSandboxPaused)
	logRow("idle pause", paused)

	// 3. resume (the next turn).
	st2, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: ws.ID, ThreadID: th.ID, TurnID: "turn-2", Kind: protocol.CloudSandboxKindThread})
	if err != nil {
		t.Fatalf("resume: %v", err)
	}
	if st2.Row.ID != st.Row.ID || !st2.Resumed {
		t.Fatalf("resume started a different sandbox %s (resumed=%v)", st2.Row.ID, st2.Resumed)
	}
	logRow("resume", st2.Row)
	res, err = svc.Exec(ctx, st2, sandbox.ExecSpec{Cmd: []string{"cat", "/workspace/marker"}, Timeout: 30 * time.Second})
	if err != nil || strings.TrimSpace(res.Stdout) != "smoke" {
		t.Fatalf("file after resume: %v %q", err, res.Stdout)
	}

	// 4. snapshot (named, like a prebuild) and 5. a new sandbox from it.
	ref, err := svc.SmokeSnapshot(ctx, st2, sandbox.SnapshotName(ws.ID, "github.com/acme/smoke-"+suffix[len(suffix)-6:], "main"))
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	t.Logf("snapshot               ref=%s", ref)
	t.Cleanup(func() { _ = svc.SmokeDeleteSnapshot(context.Background(), st2, ref) })
	th2, _ := store.CreateThread(ctx, protocol.Thread{WorkspaceID: ws.ID, Title: "smoke 2", Harness: protocol.HarnessClaudeCode})
	st3, err := svc.SmokeStartFrom(ctx, sandbox.StartRequest{WorkspaceID: ws.ID, ThreadID: th2.ID, TurnID: "turn-3", Kind: protocol.CloudSandboxKindThread}, ref)
	if err != nil {
		t.Fatalf("start from snapshot: %v", err)
	}
	created = append(created, st3.Row.ID)
	logRow("from snapshot", st3.Row)
	res, err = svc.Exec(ctx, st3, sandbox.ExecSpec{Cmd: []string{"cat", "/workspace/marker"}, Timeout: 30 * time.Second})
	if err != nil || strings.TrimSpace(res.Stdout) != "smoke" {
		t.Fatalf("file in the sandbox from the snapshot: %v %q", err, res.Stdout)
	}

	// 6. retention kill: the first sandbox idles to paused again, then retention ends it.
	killed := waitState(t, store, st.Row.ID, 3*time.Minute, protocol.CloudSandboxKilled)
	logRow("retention kill", killed)
	if killed.EndReason != protocol.CloudEndRetention && killed.EndReason != protocol.CloudEndIdle {
		t.Fatalf("end reason %q, want retention", killed.EndReason)
	}

	// 7. orphans: kill the second through the service; nothing in this scope stays alive.
	if _, err := svc.Kill(ctx, st3.Row.ID, seenNow(t, store, st3.Row.ID), sandbox.Actor{Kind: protocol.CloudActorUser}, protocol.CloudEndRequest); err != nil {
		t.Fatalf("kill: %v", err)
	}
	left, err := svc.SmokeListScope(ctx)
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(left) != 0 {
		t.Fatalf("orphans left in scope %s: %v", scope, left)
	}
	t.Logf("orphan check           none left in scope")
}

func waitState(t *testing.T, store *db.DB, id string, d time.Duration, want protocol.CloudSandboxState) db.CloudSandboxRow {
	t.Helper()
	deadline := time.Now().Add(d)
	for {
		r, err := store.GetCloudSandbox(context.Background(), id)
		if err == nil && r.State == want {
			return r
		}
		if time.Now().After(deadline) {
			t.Fatalf("sandbox %s: state %s after %s, want %s (request_id=%s)", id, r.State, d, want, r.RequestID)
		}
		time.Sleep(time.Second)
	}
}

func firstSet(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// agentNodes: the agent is "not connected" when bootstrap first checks (so the prepare step and
// the agent start really run), then "connected" (nothing on this computer can be dialed).
type agentNodes struct {
	mu   sync.Mutex
	seen map[string]bool
}

func (n *agentNodes) Connected(id string) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.seen == nil {
		n.seen = map[string]bool{}
	}
	was := n.seen[id]
	n.seen[id] = true
	return was
}

func (n *agentNodes) Disconnect(id string) {
	n.mu.Lock()
	delete(n.seen, id)
	n.mu.Unlock()
}

func (n *agentNodes) Drop(id, _ string) { n.Disconnect(id) }

// smokeAgent builds the linux agent once (TON618_SMOKE_AGENT = a prebuilt path skips the build),
// uploaded into the sandbox like a server with a hosted build does.
func smokeAgent(t *testing.T) func(arch string) ([]byte, error) {
	t.Helper()
	return func(arch string) ([]byte, error) {
		if p := os.Getenv("TON618_SMOKE_AGENT"); p != "" {
			return os.ReadFile(p)
		}
		out := filepath.Join(t.TempDir(), "ton618-daemon")
		cmd := exec.Command("go", "build", "-trimpath", "-ldflags", "-s -w", "-o", out, "../../cmd/ton618-daemon")
		cmd.Env = append(os.Environ(), "GOOS=linux", "GOARCH="+arch, "CGO_ENABLED=0")
		if b, err := cmd.CombinedOutput(); err != nil {
			return nil, fmt.Errorf("build agent: %v: %s", err, b)
		}
		return os.ReadFile(out)
	}
}
