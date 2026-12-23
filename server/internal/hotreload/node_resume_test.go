package hotreload

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// handover is one port that moves from an old server process to a new one, with a device on it.
type handover struct {
	t        *testing.T
	old, new *node.NodeHub
	peers    *PeerHub

	mu    sync.Mutex
	cur   *node.NodeHub
	conns []net.Conn
}

func (h *handover) cut() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, c := range h.conns {
		_ = c.Close()
	}
	h.conns = nil
}

func (h *handover) until(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func onHub(h *node.NodeHub) func() bool {
	return func() bool { _, ok := h.GetNode("device-h"); return ok }
}

func startHandover(t *testing.T) *handover {
	t.Helper()
	dir, err := os.MkdirTemp("", "t618hr-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	h := &handover{t: t, old: node.NewNodeHub("default", nil), new: node.NewNodeHub("default", nil)}
	h.cur = h.old
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		cur := h.cur
		h.mu.Unlock()
		cur.HandleNodeWS(w, r)
	}))
	srv.Config.ConnState = func(c net.Conn, st http.ConnState) {
		if st == http.StateNew {
			h.mu.Lock()
			h.conns = append(h.conns, c)
			h.mu.Unlock()
		}
	}
	srv.Start()
	t.Cleanup(srv.Close)

	drain, err := StartDrainServer(filepath.Join(dir, "p-7001.sock"), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(drain.Close)
	drain.SetNodes(h.old)
	h.peers = NewPeerHub(PeerHubConfig{Dir: dir})
	t.Cleanup(h.peers.Close)
	h.peers.DiscoverAndAttach(context.Background())
	h.new.SetResumeForwarder(h.peers.ForwardNode)
	h.new.SetDisconnectHandler(h.peers.DisconnectNode)

	client := node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL: "ws" + strings.TrimPrefix(srv.URL, "http"), NodeID: "device-h", Kind: "device",
		StreamGrace: time.Minute, Logger: log.New(io.Discard, "", 0),
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = client.RunWithReconnect(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	h.until("the device on the old process", onHub(h.old))
	return h
}

func (h *handover) stream(script string) (*target.StreamProcess, *bufio.Scanner) {
	h.t.Helper()
	rt, _ := h.old.GetNode("device-h")
	tgt, _ := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	proc, err := tgt.ExecStream(context.Background(), target.ExecRequest{Command: script, Shell: true})
	if err != nil {
		h.t.Fatal(err)
	}
	go func() { _, _ = io.Copy(io.Discard, proc.Stderr) }()
	return proc, bufio.NewScanner(proc.Stdout)
}

func (h *handover) reload() {
	h.mu.Lock()
	h.cur = h.new
	h.mu.Unlock()
	h.old.BeginDrain()
	h.old.ReleaseIdleDevices(func() map[string]bool { return map[string]bool{"device-h": true} }, 50*time.Millisecond)
	h.until("the device on the new process", onHub(h.new))
}

// The device loses its connection while the old process finishes a turn: the new process has the
// port and passes the stream on to the old one, twice.
func TestDropDuringAHandoverReachesTheOldProcess(t *testing.T) {
	h := startHandover(t)
	proc, out := h.stream(`i=0; while [ $i -lt 300 ]; do echo line-$i; i=$((i+1)); sleep 0.02; done`)
	for i := 0; i < 300; i++ {
		switch i {
		case 20:
			h.reload()
		case 40, 200:
			h.cut()
		}
		if !out.Scan() || out.Text() != fmt.Sprintf("line-%d", i) {
			t.Fatalf("line %d = %q (%v)", i, out.Text(), out.Err())
		}
	}
	if out.Scan() {
		t.Fatalf("extra output %q", out.Text())
	}
	if err := proc.Wait(); err != nil {
		t.Fatal(err)
	}
	h.until("the device on the new process", onHub(h.new))
}

// Revoking a device on the new process also ends what the old one still runs there.
func TestRevokeDuringAHandoverEndsTheOldTurn(t *testing.T) {
	h := startHandover(t)
	proc, out := h.stream(`echo up; sleep 60`)
	out.Scan()
	h.reload()
	h.new.Disconnect("device-h")
	done := make(chan error, 1)
	go func() { done <- proc.Wait() }()
	select {
	case err := <-done:
		if !errors.Is(err, node.ErrDeviceRevoked) {
			t.Fatalf("stream ended with %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the old process kept the stream of a revoked device")
	}
}

// The old process is gone: the device is told so and stops what it still ran for it.
func TestUnknownServerProcessIsRefused(t *testing.T) {
	h := startHandover(t)
	if h.peers.ForwardNode("no-such-process", node.NodeIdentity{NodeID: "device-h"}, node.Frame{}, nil) {
		t.Fatal("a connection for an unknown process was accepted")
	}
}
