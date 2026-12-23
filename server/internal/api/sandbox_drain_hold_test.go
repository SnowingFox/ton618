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
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/hotreload"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// TON-434, found by TH-2784 in the review of #404. The first generation streams from an agent during a normal handover.
// Does releasing a side hold on the new generation erase the main hold?
func TestReleaseOnOneServerKeepsTheHoldOfAnother(t *testing.T) {
	for _, side := range []bool{false, true} {
		t.Run(fmt.Sprintf("side=%t", side), func(t *testing.T) {
			f := newSharingFixture(t)
			ctx := t.Context()
			hub := f.srv.nodeHub
			hub.SetAuthenticator(f.authn.NodeAuthenticator())
			sockets := make(chan net.Conn, 8)
			nextHub := node.NewNodeHub(f.teamWS.ID, nil)
			nextHub.SetAuthenticator(f.authn.NodeAuthenticator())
			var current atomic.Pointer[node.NodeHub]
			current.Store(hub)
			ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { current.Load().HandleNodeWS(w, r) }))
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
			service := func(hub *node.NodeHub) *sandbox.Service {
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
				return svc
			}
			svc, next := service(hub), service(nextHub)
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
			primary, err := f.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserMessage: "work", Status: protocol.TurnStatusRunning})
			if err != nil {
				t.Fatal(err)
			}
			release, err := svc.HoldChecked(ctx, st, primary.ID, primary.ID)
			if err != nil {
				t.Fatal(err)
			}
			defer release(context.Background())
			// This is an ordinary running sandbox past the eight-second wake period.
			time.Sleep(8100 * time.Millisecond)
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
			<-sockets // the original session stays open
			dir := t.TempDir()
			drain, err := hotreload.StartDrainServer(filepath.Join(dir, "p-4242.sock"), f.srv.coordinator)
			if err != nil {
				t.Fatal(err)
			}
			defer drain.Close()
			drain.SetNodes(hub)
			peer := hotreload.NewPeerHub(hotreload.PeerHubConfig{Dir: dir})
			defer peer.Close()
			peer.DiscoverAndAttach(ctx)
			if peer.PeerCount() != 1 {
				t.Fatal("no draining peer")
			}
			nextHub.SetDisconnectHandler(peer.DisconnectNode)
			nextHub.SetResumeForwarder(peer.ForwardNode)
			current.Store(nextHub)
			hub.BeginDrain()
			online := func() bool { _, ok := nextHub.GetNode(st.NodeID); return ok }
			waitDesktopFor(t, 3*time.Second, online)
			replacementSocket := <-sockets
			sibling, err := f.store.CreateThread(ctx, protocol.Thread{WorkspaceID: f.teamWS.ID, TargetID: th.TargetID, ParentThreadID: th.ID, CreatedByUserID: f.creator.ID, Title: "side", Harness: protocol.HarnessClaudeCode})
			if err != nil {
				t.Fatal(err)
			}
			makeTurn := func() string {
				tr, err := f.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: sibling.ID, UserMessage: "read", Status: protocol.TurnStatusRunning})
				if err != nil {
					t.Fatal(err)
				}
				return tr.ID
			}
			attach := func(turnID string) (*sandbox.Started, error) {
				return next.Ensure(ctx, sandbox.StartRequest{WorkspaceID: f.teamWS.ID, ThreadID: th.ID, OwnerUserID: f.creator.ID, TurnID: turnID})
			}
			if side {
				id := makeTurn()
				other, err := attach(id)
				if err != nil {
					t.Fatal(err)
				}
				end, err := next.HoldSideChecked(ctx, other, id, id)
				if err != nil {
					t.Fatal(err)
				}
				end(ctx)
				if _, err = f.store.Pool().Exec(ctx, "UPDATE turns SET status='completed',completed_at=NOW() WHERE id=$1", id); err != nil {
					t.Fatal(err)
				}
			}
			live, err := f.store.GetCloudSandbox(ctx, st.Row.ID)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("main busy=%v, DB holds main=%v, DB empty=%v", svc.Busy(live.ID), live.BusyHolder == primary.ID, live.BusyHolder == "")
			if !svc.Busy(live.ID) {
				t.Fatal("main lost local lease")
			}
			if err := replacementSocket.Close(); err != nil {
				t.Fatal(err)
			}
			waitDesktopFor(t, 3*time.Second, func() bool { return !online() })
			_, attachErr := attach(makeTurn())
			t.Logf("new attach %v", attachErr)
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
