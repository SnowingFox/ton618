package node

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// cuttableServer is a node server whose accepted sockets a test can cut at the TCP level, like a
// load balancer, a proxy or a changing network does (TON-374).
type cuttableServer struct {
	*httptest.Server
	mu    sync.Mutex
	conns []net.Conn
}

func newCuttableServer(t *testing.T, h http.Handler) *cuttableServer {
	t.Helper()
	cs := &cuttableServer{}
	cs.Server = httptest.NewUnstartedServer(h)
	cs.Config.ConnState = func(c net.Conn, st http.ConnState) {
		if st == http.StateNew {
			cs.mu.Lock()
			cs.conns = append(cs.conns, c)
			cs.mu.Unlock()
		}
	}
	cs.Start()
	t.Cleanup(cs.Close)
	return cs
}

func (cs *cuttableServer) wsURL() string { return "ws" + strings.TrimPrefix(cs.URL, "http") }

// cut closes every socket accepted so far without a WebSocket close frame (close 1006).
func (cs *cuttableServer) cut() {
	cs.mu.Lock()
	defer cs.mu.Unlock()
	for _, c := range cs.conns {
		_ = c.Close()
	}
	cs.conns = nil
}

type resumeRig struct {
	hub    *NodeHub
	srv    *cuttableServer
	client *DaemonClient
	nodeID string
}

func startResumeRig(t *testing.T, cfg DaemonConfig) *resumeRig {
	t.Helper()
	return startResumeRigOn(t, NewNodeHub("default", nil), cfg)
}

func startResumeRigOn(t *testing.T, hub *NodeHub, cfg DaemonConfig) *resumeRig {
	t.Helper()
	rig := &resumeRig{hub: hub, nodeID: cfg.NodeID}
	rig.srv = newCuttableServer(t, http.HandlerFunc(hub.HandleNodeWS))
	rig.client = startDaemonOn(t, rig.srv, cfg)
	rig.waitOnline(t)
	return rig
}

func startDaemonOn(t *testing.T, srv *cuttableServer, cfg DaemonConfig) *DaemonClient {
	t.Helper()
	cfg.ServerWSURL = srv.wsURL()
	cfg.Logger = log.New(io.Discard, "", 0)
	client := NewDaemonClient(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = client.RunWithReconnect(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	return client
}

func (r *resumeRig) waitOnline(t *testing.T) {
	t.Helper()
	waitFor(t, "the device to be online", 10*time.Second, func() bool { _, ok := r.hub.GetNode(r.nodeID); return ok })
}

// drop cuts the socket and waits until the device is back.
func (r *resumeRig) drop(t *testing.T) {
	t.Helper()
	before, _ := r.hub.GetNode(r.nodeID)
	r.srv.cut()
	waitFor(t, "the device to reconnect", 10*time.Second, func() bool {
		now, ok := r.hub.GetNode(r.nodeID)
		return ok && now != before
	})
}

func (r *resumeRig) stream(t *testing.T, script string) (*target.StreamProcess, <-chan string) {
	t.Helper()
	rt, ok := r.hub.GetNode(r.nodeID)
	if !ok {
		t.Fatal("device is offline")
	}
	tgt, err := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	if err != nil {
		t.Fatal(err)
	}
	proc, err := tgt.ExecStream(context.Background(), target.ExecRequest{Command: script, Shell: true})
	if err != nil {
		t.Fatalf("ExecStream: %v", err)
	}
	go func() { _, _ = io.Copy(io.Discard, proc.Stderr) }()
	lines := make(chan string, 4096)
	go func() {
		defer close(lines)
		sc := bufio.NewScanner(proc.Stdout)
		for sc.Scan() {
			lines <- sc.Text()
		}
	}()
	return proc, lines
}

func nextLine(t *testing.T, lines <-chan string) string {
	t.Helper()
	select {
	case l, ok := <-lines:
		if !ok {
			t.Fatal("the stream ended early")
		}
		return l
	case <-time.After(10 * time.Second):
		t.Fatal("no output for 10s")
	}
	return ""
}

func waitProc(t *testing.T, proc *target.StreamProcess) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- proc.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(15 * time.Second):
		t.Fatal("the process never finished")
		return nil
	}
}

// device is a personal computer's daemon config: the case of TON-374.
func device(id string) DaemonConfig {
	return DaemonConfig{NodeID: id, Kind: "device", StreamGrace: 30 * time.Second}
}

// The socket is cut twice while output flows: every line arrives once, in order, and the
// process's own exit is what ends the stream.
func TestStreamSurvivesTwoDropsWhileOutputFlows(t *testing.T) {
	rig := startResumeRig(t, device("device-flow"))
	proc, lines := rig.stream(t, `i=0; while [ $i -lt 300 ]; do echo line-$i; i=$((i+1)); sleep 0.01; done; exit 7`)
	for i := 0; i < 300; i++ {
		if i == 20 || i == 150 {
			rig.drop(t)
		}
		if got, want := nextLine(t, lines), fmt.Sprintf("line-%d", i); got != want {
			t.Fatalf("line %d = %q, want %q", i, got, want)
		}
	}
	if l, open := <-lines; open {
		t.Fatalf("extra output %q", l)
	}
	if err := waitProc(t, proc); err == nil || !strings.Contains(err.Error(), "7") {
		t.Fatalf("exit after two drops = %v, want the process's own exit status 7", err)
	}
}

// The process is silent and waits for input (a pending approval, a long tool call) when the
// socket is cut: input sent during the gap and after it arrives once and in order.
// The server knows that a sandbox sleeps before any heartbeat fails. It closes the connection then, and what runs there goes on
// with the next one (TON-488).
func TestADroppedDeviceComesBackWithItsStreams(t *testing.T) {
	rig := startResumeRig(t, device("dev-drop"))
	proc, lines := rig.stream(t, `echo one; read x; echo "two $x"`)
	if got := nextLine(t, lines); got != "one" {
		t.Fatalf("the first line: %q", got)
	}
	before, _ := rig.hub.GetNode(rig.nodeID)
	rig.hub.Drop(rig.nodeID, "its sandbox was paused")
	if now, ok := rig.hub.GetNode(rig.nodeID); ok && now == before {
		t.Error("the dropped connection is still the device's")
	}
	waitFor(t, "the device to come back", 10*time.Second, func() bool {
		now, ok := rig.hub.GetNode(rig.nodeID)
		return ok && now != before
	})
	if _, err := proc.Stdin.Write([]byte("more\n")); err != nil {
		t.Fatal(err)
	}
	if got := nextLine(t, lines); got != "two more" {
		t.Errorf("after the drop: %q", got)
	}
	if err := waitProc(t, proc); err != nil {
		t.Errorf("the program: %v", err)
	}
	rig.hub.Drop("nobody", "it isn't there")
}

func TestStreamInputWorksAcrossADrop(t *testing.T) {
	rig := startResumeRig(t, device("device-input"))
	proc, lines := rig.stream(t, `echo ready; while read -r l; do echo "got $l"; done; echo bye`)
	if got := nextLine(t, lines); got != "ready" {
		t.Fatalf("first line = %q", got)
	}
	send := func(s string) {
		t.Helper()
		if _, err := io.WriteString(proc.Stdin, s+"\n"); err != nil {
			t.Fatalf("write %q: %v", s, err)
		}
	}
	send("one")
	rig.srv.cut()
	send("two") // sent into the gap
	rig.waitOnline(t)
	send("three")
	for _, want := range []string{"got one", "got two", "got three"} {
		if got := nextLine(t, lines); got != want {
			t.Fatalf("line = %q, want %q", got, want)
		}
	}
	if err := proc.Stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if got := nextLine(t, lines); got != "bye" {
		t.Fatalf("last line = %q", got)
	}
	if err := waitProc(t, proc); err != nil {
		t.Fatalf("exit = %v", err)
	}
}

// One pong that comes late (a busy computer, a short network stall) must not end the
// connection; a device that stops answering must.
func TestOneLatePongKeepsTheConnection(t *testing.T) {
	hub := NewNodeHub("default", nil)
	hub.timing.heartbeatEvery, hub.timing.heartbeatWait = 40*time.Millisecond, 30*time.Millisecond
	srv := newCuttableServer(t, http.HandlerFunc(hub.HandleNodeWS))
	conn := dialTestNodeWS(t, srv.Server)
	defer conn.Close()
	if err := conn.WriteJSON(registerFrame("device-late", "default", "device")); err != nil {
		t.Fatal(err)
	}
	var ack Frame
	if err := conn.ReadJSON(&ack); err != nil || ack.Type != FrameNodeRegistered {
		t.Fatalf("ack = %+v, %v", ack, err)
	}
	pings := 0
	deadline := time.Now().Add(600 * time.Millisecond)
	for time.Now().Before(deadline) {
		var f Frame
		if err := conn.ReadJSON(&f); err != nil {
			t.Fatalf("the server closed the connection after %d pings: %v", pings, err)
		}
		if f.Type != FramePing {
			continue
		}
		pings++
		if pings == 1 {
			time.Sleep(60 * time.Millisecond) // later than the pong timeout
		}
		if err := conn.WriteJSON(Frame{ID: f.ID, Type: FramePong}); err != nil {
			t.Fatal(err)
		}
	}
	// Now it goes silent.
	waitFor(t, "a silent device to be dropped", 5*time.Second, func() bool { _, ok := hub.GetNode("device-late"); return !ok })
}

// A process that does not read its input must not stop the daemon from answering the server's
// heartbeat: that ended the connection, and every turn on the computer with it.
func TestUnreadStdinDoesNotBlockTheConnection(t *testing.T) {
	rig := startResumeRig(t, device("device-stdin"))
	proc, _ := rig.stream(t, `sleep 5`)
	defer func() { _ = proc.Cancel() }()
	if _, err := proc.Stdin.Write([]byte(strings.Repeat("x", 512<<10))); err != nil {
		t.Fatal(err)
	}
	rt, _ := rig.hub.GetNode("device-stdin")
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := rt.(*RemoteDaemonNode).Call(ctx, FramePing, nil); err != nil {
		t.Fatalf("ping while a process ignores its input: %v", err)
	}
}
