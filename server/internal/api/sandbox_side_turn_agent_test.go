package api

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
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

// TON-429, found in the review of #404. Use a real local stream and an ordinary socket interruption, just as the
// agent is about to reconnect. A side turn shares the same sandbox.
func TestSideTurnLeavesTheRunningAgent(t *testing.T) {
	for _, side := range []bool{false, true} {
		t.Run(fmt.Sprintf("side=%t", side), func(t *testing.T) {
			f := newSharingFixture(t)
			ctx := t.Context()
			hub := f.srv.nodeHub
			hub.SetAuthenticator(f.authn.NodeAuthenticator())
			sockets := make(chan net.Conn, 8)
			ts := httptest.NewUnstartedServer(f.srv.Router())
			ts.Config.ConnState = func(c net.Conn, state http.ConnState) {
				if state == http.StateHijacked {
					sockets <- c
				}
			}
			ts.Start()
			t.Cleanup(ts.Close)
			wsURL := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/nodes"

			var mu sync.Mutex
			var agents []*node.DaemonClient
			var stops []context.CancelFunc
			run := func(env map[string]string) {
				actx, stop := context.WithCancel(ctx)
				a := node.NewDaemonClient(node.DaemonConfig{
					ServerWSURL: wsURL, NodeID: env["TON618_NODE_ID"], WorkspaceID: env["TON618_WORKSPACE_ID"], Kind: "sandbox",
					MachineID: env["TON618_SANDBOX_ID"], Token: env["TON618_NODE_TOKEN"], StreamGrace: 90 * time.Second, Logger: discardLogger(),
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

			st := start()
			release, err := svc.HoldChecked(ctx, st, "main", "main")
			if err != nil {
				t.Fatal(err)
			}
			defer release(context.Background())
			rt, ok := hub.GetNode(st.NodeID)
			if !ok {
				t.Fatal("missing node")
			}
			tgt, err := rt.Target(protocol.ExecutionTarget{Kind: "local"})
			if err != nil {
				t.Fatal(err)
			}
			proc, err := tgt.ExecStream(ctx, target.ExecRequest{Command: "/bin/sh", Args: []string{"-c", "echo ready; sleep 4; echo done"}})
			if err != nil {
				t.Fatal(err)
			}
			defer proc.Cancel()
			go func() { _, _ = io.Copy(io.Discard, proc.Stderr) }()
			reader := bufio.NewReader(proc.Stdout)
			if s, err := reader.ReadString('\n'); err != nil || s != "ready\n" {
				t.Fatalf("start %q %v", s, err)
			}
			var conn net.Conn
			select {
			case conn = <-sockets:
			case <-time.After(2 * time.Second):
				t.Fatal("no agent connection")
			}
			if err := conn.Close(); err != nil {
				t.Fatal(err)
			}
			online := func() bool { _, has := hub.GetNode(st.NodeID); return has }
			waitDesktopFor(t, 3*time.Second, func() bool { return !online() })
			if !svc.Busy(st.Row.ID) {
				t.Fatal("setup: the main lease was lost")
			}
			if side {
				_, attachErr := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: f.teamWS.ID, ThreadID: th.ID, OwnerUserID: f.creator.ID, TurnID: "side",
					Progress: func(stage, _ string, _ *db.CloudSandboxRow) {
						if stage == protocol.SandboxStageConnecting {
							// The first agent returns while a provider prepares the machine.
							waitDesktopFor(t, 3*time.Second, online)
							t.Logf("main reconnected before replacement, busy=%v", svc.Busy(st.Row.ID))
						}
					}})
				t.Logf("side Ensure: %v", attachErr)
			}
			rest, readErr := io.ReadAll(reader)
			waitErr := proc.Wait()
			n, err := f.authn.LiveNodeTokens(ctx, st.NodeID)
			t.Logf("starts=%d live=%d countError=%v output=%q read=%v wait=%v", len(envs), n, err, rest, readErr, waitErr)
			if string(rest) != "done\n" || waitErr != nil || readErr != nil {
				t.Errorf("main stream did not survive")
			}
			if len(envs) != 1 || n != 1 || err != nil {
				t.Errorf("expected the original agent to continue")
			}
		})
	}
}
