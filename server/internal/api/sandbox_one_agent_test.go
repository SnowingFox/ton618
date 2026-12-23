package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// agentStarter is the fake provider with real agents: starting the daemon runs one that connects to this server.
type agentStarter struct {
	*fake.Driver
	start func(env map[string]string)
}

func (d *agentStarter) Exec(ctx context.Context, meta sandbox.CallMeta, c sandbox.Conn, spec sandbox.ExecSpec) (sandbox.ExecResult, error) {
	if spec.Background && spec.Env["TON618_NODE_TOKEN"] != "" {
		d.start(spec.Env)
	}
	return d.Driver.Exec(ctx, meta, c, spec)
}

// TON-429: after a memory resume the first agent can need longer than the server waits. The server starts a second
// one, and from then on exactly one may be connected, or the two replace each other and end every turn.
func TestWokenSandboxKeepsOneAgent(t *testing.T) {
	f := newSharingFixture(t)
	ctx := t.Context()
	hub := f.srv.nodeHub
	hub.SetAuthenticator(f.authn.NodeAuthenticator())
	ts := httptest.NewServer(f.srv.Router())
	t.Cleanup(ts.Close)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/nodes"

	var mu sync.Mutex
	var agents []*node.DaemonClient
	var stops []context.CancelFunc
	run := func(env map[string]string) {
		actx, stop := context.WithCancel(ctx)
		a := node.NewDaemonClient(node.DaemonConfig{
			ServerWSURL: wsURL, NodeID: env["TON618_NODE_ID"], WorkspaceID: env["TON618_WORKSPACE_ID"], Kind: "sandbox",
			MachineID: env["TON618_SANDBOX_ID"], Token: env["TON618_NODE_TOKEN"], StreamGrace: time.Minute, Logger: discardLogger(),
		})
		mu.Lock()
		agents, stops = append(agents, a), append(stops, stop)
		mu.Unlock()
		go func() { _ = a.RunWithReconnect(actx) }()
	}
	var envs []map[string]string
	drv := &agentStarter{Driver: fake.New(fake.Options{Record: true, TickEvery: time.Hour, MemoryPause: true})}
	drv.start = func(env map[string]string) { envs = append(envs, env); run(env) }
	t.Cleanup(drv.Close)

	svcID := fmt.Sprintf("svc_one_agent_%d", time.Now().UnixNano())
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider, cfg.IdleAction, cfg.AgentWait = "e2b", sandbox.IdlePause, 10*time.Second
	svc := sandbox.New(sandbox.Options{
		Store: f.store, Config: cfg, Scope: svcID, Tokens: f.authn, Nodes: hubSandboxNodes{hub: hub}, ServerWSURL: wsURL,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("unrelated test service")
			}
			return drv, nil
		}},
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.EnsureCloudTarget(ctx, f.teamWS.ID); err != nil {
		t.Fatal(err)
	}
	th, err := f.store.CreateThread(ctx, protocol.Thread{WorkspaceID: f.teamWS.ID, TargetID: db.CloudTargetID(f.teamWS.ID),
		CreatedByUserID: f.creator.ID, Title: "one agent", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	start := func() *sandbox.Started {
		t.Helper()
		st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: f.teamWS.ID, ThreadID: th.ID})
		if err != nil {
			t.Fatalf("Ensure: %v", err)
		}
		return st
	}
	pause := func(st *sandbox.Started) {
		t.Helper()
		if _, err := svc.Pause(ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorUser, ID: f.creator.ID}, "request"); err != nil {
			t.Fatalf("Pause: %v", err)
		}
	}
	// turnSurvives runs a process on the sandbox for longer than two agents leave each other alone.
	turnSurvives := func(st *sandbox.Started, when string) {
		t.Helper()
		rt, ok := hub.GetNode(st.NodeID)
		if !ok {
			t.Fatalf("%s: no agent is connected", when)
		}
		tgt, err := rt.Target(protocol.ExecutionTarget{Kind: "local"})
		if err != nil {
			t.Fatal(err)
		}
		res, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: "/bin/sh", Args: []string{"-c", "sleep 4; echo done"}})
		if err != nil || !strings.Contains(string(res.Stdout), "done") {
			t.Fatalf("%s: the running turn was cut: %+v, %v", when, res, err)
		}
		if n, err := f.authn.LiveNodeTokens(ctx, st.NodeID); err != nil || n != 1 {
			t.Fatalf("%s: %d agents could connect (%v), want 1", when, n, err)
		}
	}

	st := start()
	pause(st)
	stops[0]() // frozen with the sandbox's memory
	waitDesktopFor(t, 5*time.Second, func() bool { _, on := hub.GetNode(st.NodeID); return !on })
	first := envs[0]
	time.AfterFunc(9*time.Second, func() { run(first) }) // it thaws, but later than the 8 s the server waits
	st = start()
	if len(envs) != 2 {
		t.Fatalf("%d agents were started, want a second one", len(envs))
	}
	time.Sleep(1500 * time.Millisecond)
	turnSurvives(st, "the first agent came back late")

	// A sandbox from before the fix has two agents with a valid token each. Its next wake heals it.
	extra, err := f.authn.IssueSandboxNodeToken(ctx, f.teamWS.ID, st.NodeID, st.Row.ID, 1, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	pause(st)
	second := map[string]string{"TON618_NODE_ID": st.NodeID, "TON618_WORKSPACE_ID": f.teamWS.ID, "TON618_SANDBOX_ID": st.Row.ID, "TON618_NODE_TOKEN": extra}
	run(second)
	turnSurvives(start(), "a sandbox that had two agents")
}
