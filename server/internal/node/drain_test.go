package node

import (
	"bufio"
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// switchableNodeServer forwards /ws/nodes to whichever NodeHub is current, like the shared
// listening socket a hot reload hands from one server generation to the next.
type switchableNodeServer struct {
	mu  sync.Mutex
	hub *NodeHub
}

func (s *switchableNodeServer) set(h *NodeHub) { s.mu.Lock(); s.hub = h; s.mu.Unlock() }
func (s *switchableNodeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	h := s.hub
	s.mu.Unlock()
	h.HandleNodeWS(w, r)
}

// TestNodeDrainHandsDaemonToNextGeneration (TON-145): when the old generation sends
// node.drain, the daemon registers with the new generation at once, while the stream the old
// generation started keeps streaming to it until it finishes.
func TestNodeDrainHandsDaemonToNextGeneration(t *testing.T) {
	oldHub := NewNodeHub("default", nil)
	newHub := NewNodeHub("default", nil)
	sw := &switchableNodeServer{hub: oldHub}
	srv := httptest.NewServer(sw)
	defer srv.Close()

	client := NewDaemonClient(DaemonConfig{
		ServerWSURL: "ws" + strings.TrimPrefix(srv.URL, "http"),
		NodeID:      "device-d",
		Kind:        "device",
		Logger:      log.New(io.Discard, "", 0),
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = client.RunWithReconnect(ctx) }()
	waitFor(t, "registration with the old generation", 5*time.Second, func() bool { _, ok := oldHub.GetNode("device-d"); return ok })

	// A turn on the old generation streams from the device.
	rt, _ := oldHub.GetNode("device-d")
	tgt, err := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	if err != nil {
		t.Fatal(err)
	}
	proc, err := tgt.ExecStream(context.Background(), target.ExecRequest{
		Command: `i=0; while [ $i -lt 40 ]; do echo tick-$i; i=$((i+1)); sleep 0.025; done; echo done`, Shell: true,
	})
	if err != nil {
		t.Fatalf("ExecStream: %v", err)
	}
	go func() { _, _ = io.Copy(io.Discard, proc.Stderr) }()
	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(proc.Stdout)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	if first := <-lines; first != "tick-0" {
		t.Fatalf("first line = %q", first)
	}

	// Reload: the new generation owns the socket, the old one drains and keeps the device.
	sw.set(newHub)
	oldHub.BeginDrain()
	oldHub.ReleaseIdleDevices(func() map[string]bool { return map[string]bool{"device-d": true} }, 50*time.Millisecond)
	waitFor(t, "registration with the new generation", 5*time.Second, func() bool { _, ok := newHub.GetNode("device-d"); return ok })
	// The draining generation's stream still counts as work (no idle self-upgrade under it).
	if n := client.ActiveWork(); n < 1 {
		t.Fatalf("ActiveWork while the old generation's stream runs = %d, want >= 1", n)
	}

	// The old generation's stream still delivers every line to the end.
	var last string
	n := 1
	for l := range lines {
		last = l
		n++
	}
	if last != "done" || n != 41 {
		t.Fatalf("old stream after drain: %d lines, last %q (want 41 lines ending in done)", n, last)
	}
	if err := proc.Wait(); err != nil {
		t.Fatalf("stream exit: %v", err)
	}
	if _, still := oldHub.GetNode("device-d"); !still {
		t.Fatal("old generation dropped the device it still runs a turn on")
	}

	// The new generation can run work on the device too.
	rt2, _ := newHub.GetNode("device-d")
	tgt2, _ := rt2.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	res, err := tgt2.ExecOnce(context.Background(), target.ExecRequest{Command: "echo fresh", Shell: true})
	if err != nil || !strings.Contains(res.Stdout, "fresh") {
		t.Fatalf("exec on new generation: %v %+v", err, res)
	}
}

// TestNodeDrainReleasesIdleDevices: a device no draining turn uses is closed by the old
// generation after the grace, and still ends up registered with the new one.
func TestNodeDrainReleasesIdleDevices(t *testing.T) {
	oldHub := NewNodeHub("default", nil)
	newHub := NewNodeHub("default", nil)
	sw := &switchableNodeServer{hub: oldHub}
	srv := httptest.NewServer(sw)
	defer srv.Close()
	client := NewDaemonClient(DaemonConfig{
		ServerWSURL: "ws" + strings.TrimPrefix(srv.URL, "http"),
		NodeID:      "device-idle",
		Kind:        "device",
		Logger:      log.New(io.Discard, "", 0),
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { _ = client.RunWithReconnect(ctx) }()
	waitFor(t, "registration", 5*time.Second, func() bool { _, ok := oldHub.GetNode("device-idle"); return ok })

	sw.set(newHub)
	oldHub.BeginDrain()
	oldHub.ReleaseIdleDevices(func() map[string]bool { return nil }, 50*time.Millisecond)
	waitFor(t, "new generation", 5*time.Second, func() bool { _, ok := newHub.GetNode("device-idle"); return ok })
	waitFor(t, "old generation released the idle device", 5*time.Second, func() bool { _, ok := oldHub.GetNode("device-idle"); return !ok })
}
