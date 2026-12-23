package sandbox_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/agent37"
)

// TestCloudSmokeAgent37 runs the real Service on a throwaway database against the real Agent37: start with the agent
// uploaded, a turn, the idle pause, a wake, the end. It costs less than a cent. It needs TON618_CLOUD_SMOKE=1 and
// TON618_AGENT37_API_KEY.
func TestCloudSmokeAgent37(t *testing.T) {
	key := os.Getenv("TON618_AGENT37_API_KEY")
	if os.Getenv("TON618_CLOUD_SMOKE") != "1" || key == "" {
		t.Skip("set TON618_CLOUD_SMOKE=1 and TON618_AGENT37_API_KEY")
	}
	ctx, store := context.Background(), openStore(t)
	env := map[string]string{"TON618_CLOUD_PROVIDER": "agent37", "TON618_AGENT37_API_KEY": key, "TON618_CLOUD_ONLY_USERS": "usr-smoke", "TON618_CLOUD_IDLE_AFTER": "10s",
		"TON618_CLOUD_RECONCILE_EVERY": "1s", "TON618_CLOUD_AGENT_WAIT": "1s"}
	cfg, err := sandbox.LoadConfig(func(k string) string { return env[k] })
	if err != nil {
		t.Fatal(err)
	}
	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "smoke", Slug: "smoke-" + sandbox.NewRequestID()[4:12]})
	if err != nil {
		t.Fatal(err)
	}
	svc := sandbox.New(sandbox.Options{Store: store, Config: cfg, Scope: "ton618-test-" + ws.Slug, Tokens: tokens{}, Nodes: &agentNodes{},
		ServerWSURL: "wss://smoke.invalid/ws/nodes", ServerBaseURL: "https://smoke.invalid", AgentBinary: smokeAgent(t),
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderAgent37: func(row db.CloudServiceRow) (sandbox.Driver, error) {
			if row.APIKey != "" || row.APIKeyHint != "" {
				t.Error("the key is in the database")
			}
			return agent37.New(agent37.Config{APIKey: cfg.EnvAgent37.APIKey, NamePrefix: "ton618-test-", UserAgent: "ton618-smoke", Logf: t.Logf})
		}}})
	if err := svc.LoadServices(ctx); err != nil || !svc.Enabled() {
		t.Fatalf("services: %v", err)
	}
	svc.SetWorkSaver(proven)
	th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: ws.ID, Title: "smoke", Harness: protocol.HarnessOpenCode})
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	step := func(name string) { t.Logf("%-34s %5.1f s", name, time.Since(t0).Seconds()); t0 = time.Now() }
	start := func(turn string) *sandbox.Started {
		t.Helper()
		st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: ws.ID, ThreadID: th.ID, OwnerUserID: "usr-smoke", TurnID: turn})
		if err != nil {
			t.Fatalf("%s: %v", turn, err)
		}
		return st
	}
	person := sandbox.Actor{Kind: protocol.CloudActorUser, ID: "usr-smoke"}
	t.Cleanup(func() {
		if r, err := store.GetLiveThreadSandbox(ctx, th.ID); err == nil {
			if _, err := svc.Kill(ctx, r.ID, seenNow(t, store, r.ID), person, protocol.CloudEndRequest); err != nil {
				t.Errorf("end: %v", err)
			}
		}
		left, err := svc.SmokeListScope(ctx)
		if err != nil || len(left) != 0 {
			t.Errorf("LEFT AT AGENT37: %v %v", left, err)
		}
		step("ended, nothing left")
	})
	st := start("turn-1")
	step("start, agent uploaded and started")
	release := svc.Hold(ctx, st, "turn-1", "turn-1")
	if h, err := svc.EnsureHarness(ctx, st, "opencode"); err != nil || !h.Installed {
		t.Fatalf("install the agent program: %+v %v", h, err)
	}
	step("agent program installed")
	out, err := svc.Exec(ctx, st, sandbox.ExecSpec{Cmd: []string{"/bin/bash", "-c", "echo work > /workspace/f && pgrep -f 'ton618-daemon sandbox' | wc -l && git config --system credential.helper && stat -c %U /workspace /var/lib/ton618"}})
	if f := strings.Fields(out.Stdout); err != nil || len(f) < 5 || f[0] == "0" || f[len(f)-1] != "node" || f[len(f)-2] != "node" {
		t.Fatalf("inside: %+v %v", out, err)
	}
	release(ctx)
	svc.Start()
	t.Cleanup(svc.Stop)
	r := waitState(t, store, st.Row.ID, time.Minute, protocol.CloudSandboxPaused)
	if r.PauseMode != "full" || r.KeepUntil == nil || r.ProviderUntil != nil {
		t.Errorf("paused: mode %s, kept until %v, provider until %v", r.PauseMode, r.KeepUntil, r.ProviderUntil)
	}
	step("idle pause by our own clock")
	again := start("turn-2")
	if again.Row.ID != st.Row.ID || !again.Resumed {
		t.Fatalf("another sandbox: %+v", again.Row)
	}
	if out, err := svc.Exec(ctx, again, sandbox.ExecSpec{Cmd: []string{"cat", "/workspace/f"}}); err != nil || out.Stdout != "work\n" {
		t.Fatalf("after the wake: %+v %v", out, err)
	}
	step("woken, the file is there")
}
