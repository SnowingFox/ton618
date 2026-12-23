package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// TON-436: two processes come with the token of a new agent. The start fails, neither of them stays connected, and the
// next start has a new token.
func TestStartFailsWhenTwoProcessesShareAToken(t *testing.T) {
	f := newSharingFixture(t)
	ctx := t.Context()
	hub := f.srv.nodeHub
	hub.SetAuthenticator(f.authn.NodeAuthenticator())
	ts := httptest.NewServer(f.srv.Router())
	t.Cleanup(ts.Close)
	wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/nodes"
	client := func(env map[string]string) *node.DaemonClient {
		return node.NewDaemonClient(node.DaemonConfig{ServerWSURL: wsURL, NodeID: env["TON618_NODE_ID"], WorkspaceID: env["TON618_WORKSPACE_ID"], Kind: "sandbox",
			MachineID: env["TON618_SANDBOX_ID"], Token: env["TON618_NODE_TOKEN"], StreamGrace: time.Minute, Logger: discardLogger()})
	}
	drv := &agentStarter{Driver: fake.New(fake.Options{Record: true, TickEvery: time.Hour, MemoryPause: true})}
	t.Cleanup(drv.Close)
	svcID := fmt.Sprintf("svc_taken_%d", time.Now().UnixNano())
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider, cfg.IdleAction, cfg.AgentWait = "e2b", sandbox.IdlePause, 10*time.Second
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: svcID, Tokens: f.authn, Nodes: hubSandboxNodes{hub: hub}, ServerWSURL: wsURL,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("unrelated test service")
			}
			return drv, nil
		}}})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.store.EnsureCloudTarget(ctx, f.teamWS.ID); err != nil {
		t.Fatal(err)
	}
	th, err := f.store.CreateThread(ctx, protocol.Thread{WorkspaceID: f.teamWS.ID, TargetID: db.CloudTargetID(f.teamWS.ID),
		CreatedByUserID: f.creator.ID, Title: "taken", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	ensure := func() (*sandbox.Started, error) {
		return svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: f.teamWS.ID, ThreadID: th.ID})
	}
	var tokens []string
	var agent *node.DaemonClient
	var stopAgent context.CancelFunc
	runAgent := func(env map[string]string) {
		var actx context.Context
		actx, stopAgent = context.WithCancel(ctx)
		agent = client(env)
		go func(a *node.DaemonClient) { _ = a.RunWithReconnect(actx) }(agent)
	}
	drv.start = func(env map[string]string) { tokens = append(tokens, env["TON618_NODE_TOKEN"]); runAgent(env) }
	st, err := ensure()
	if err != nil {
		t.Fatal(err)
	}

	// The agent ends. With the token of the next one, another process connects a moment before it.
	stopAgent()
	waitDesktopFor(t, 5*time.Second, func() bool { _, on := hub.GetNode(st.NodeID); return !on })
	var other *node.DaemonClient
	drv.start = func(env map[string]string) {
		tokens = append(tokens, env["TON618_NODE_TOKEN"])
		other = client(env)
		go func() { _ = other.RunWithReconnect(ctx) }()
		waitDesktopFor(t, 5*time.Second, other.Connected)
		time.AfterFunc(time.Second, func() { runAgent(env) })
	}
	if _, err := ensure(); !errors.Is(err, sandbox.ErrAgentTaken) {
		t.Fatalf("the start gave %v", err)
	}
	time.Sleep(1500 * time.Millisecond) // both try again
	if _, on := hub.GetNode(st.NodeID); on || other.Connected() || agent.Connected() {
		t.Error("somebody is connected with a token that two processes had")
	}
	if n, err := f.authn.LiveNodeTokens(ctx, st.NodeID); err != nil || n != 0 {
		t.Errorf("%d tokens still work (%v)", n, err)
	}
	stopAgent()

	drv.start = func(env map[string]string) { tokens = append(tokens, env["TON618_NODE_TOKEN"]); runAgent(env) }
	if _, err := ensure(); err != nil {
		t.Fatalf("the next start: %v", err)
	}
	if len(tokens) != 3 || tokens[2] == tokens[1] || !agent.Connected() || other.Connected() {
		t.Errorf("%d starts, new token %v, the agent is connected %v, the other one %v", len(tokens), tokens[2] != tokens[1], agent.Connected(), other.Connected())
	}
}
