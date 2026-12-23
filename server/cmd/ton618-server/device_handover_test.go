package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// oldServer is a server that hands over, with one paired device that is idle and one connection it has
// accepted, on which nobody has asked anything yet.
type oldServer struct {
	t      *testing.T
	hub    *node.NodeHub
	device *websocket.Conn
	http   *handoverServer
	conn   net.Conn
	busy   atomic.Bool // a turn uses the device
}

func newOldServer(t *testing.T, handle func(o *oldServer, w http.ResponseWriter)) *oldServer {
	t.Helper()
	o := &oldServer{t: t, hub: node.NewNodeHub("default", nil)}
	ws := httptest.NewServer(http.HandlerFunc(o.hub.HandleNodeWS))
	t.Cleanup(ws.Close)
	var err error
	if o.device, _, err = websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ws.URL, "http")+"/ws/nodes", nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = o.device.Close() })
	o.send(node.Frame{ID: "reg", Type: node.FrameNodeRegister, Payload: json.RawMessage(
		`{"nodeId":"device-1","workspaceId":"default","kind":"device","streamResume":true,"streamGraceMs":60000,"daemonInstance":"one"}`)})
	o.next(node.FrameNodeRegistered)
	waitFor(t, "the device", o.hasDevice)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	o.http = newHandoverServer(&http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { handle(o, w) })}, ln)
	go func() { _ = o.http.serve() }()
	t.Cleanup(func() { _ = o.http.Close() })
	if o.conn, err = net.Dial("tcp", ln.Addr().String()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = o.conn.Close() })
	waitFor(t, "the connection to be accepted", func() bool { o.http.mu.Lock(); defer o.http.mu.Unlock(); return len(o.http.open) == 1 })
	return o
}

func (o *oldServer) hasDevice() bool { _, ok := o.hub.GetNode("device-1"); return ok }

func (o *oldServer) send(f node.Frame) {
	o.t.Helper()
	if err := o.device.WriteJSON(f); err != nil {
		o.t.Fatal(err)
	}
}

func (o *oldServer) next(want string) (f node.Frame) {
	o.t.Helper()
	_ = o.device.SetReadDeadline(time.Now().Add(20 * time.Second))
	if err := o.device.ReadJSON(&f); err != nil || f.Type != want {
		o.t.Fatalf("the device got %q (%v), want %q", f.Type, err, want)
	}
	return f
}

// handOver does what runServeLoop does with connections, in its order. The channel closes when the last
// request is answered.
func (o *oldServer) handOver(quiet, grace time.Duration) chan struct{} {
	o.http.leave()
	o.hub.BeginDrain()
	o.next(node.FrameNodeDrain)
	done := make(chan struct{})
	active := func() map[string]bool { return map[string]bool{"device-1": o.busy.Load()} }
	go func() {
		defer close(done)
		answerThenRelease([]*handoverServer{o.http}, time.Now().Add(quiet), o.hub, active, grace, log.New(io.Discard, "", 0))
	}()
	return done
}

func (o *oldServer) post() {
	o.t.Helper()
	_ = o.conn.SetDeadline(time.Now().Add(20 * time.Second))
	if _, err := io.WriteString(o.conn, "POST /run HTTP/1.1\r\nHost: x\r\nContent-Length: 0\r\n\r\n"); err != nil {
		o.t.Fatal(err)
	}
}

func (o *oldServer) wantAccepted() {
	o.t.Helper()
	res, err := http.ReadResponse(bufio.NewReader(o.conn), nil)
	if err != nil {
		o.t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusAccepted {
		o.t.Fatalf("status %d", res.StatusCode)
	}
}

func (o *oldServer) startAgent() (*target.StreamProcess, error) {
	rt, ok := o.hub.GetNode("device-1")
	if !ok {
		return nil, errors.New("the device is gone")
	}
	tgt, err := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	if err != nil {
		return nil, err
	}
	return tgt.ExecStream(context.Background(), target.ExecRequest{Command: "agent"})
}

// finishes lets the grace pass, and then the agent ends: its turn must see the exit, not a lost device.
func (o *oldServer) finishes(proc *target.StreamProcess, id string, grace time.Duration) {
	o.t.Helper()
	ended := make(chan error, 1)
	go func() { ended <- proc.Wait() }()
	select {
	case err := <-ended:
		o.t.Fatalf("the agent was cut off: %v", err)
	case <-time.After(grace + 300*time.Millisecond):
	}
	o.send(node.Frame{ID: id, Type: node.FrameExecStreamExit, Seq: 2, Payload: json.RawMessage(`{"exitCode":0}`)})
	if err := <-ended; err != nil {
		o.t.Fatal(err)
	}
}

// A request on an accepted connection starts an agent on a device that was idle at the handover.
func TestLateRequestKeepsItsDevice(t *testing.T) {
	const grace = 300 * time.Millisecond
	procs := make(chan *target.StreamProcess, 1)
	o := newOldServer(t, func(o *oldServer, w http.ResponseWriter) {
		proc, err := o.startAgent()
		if err != nil {
			http.Error(w, err.Error(), http.StatusServiceUnavailable)
			return
		}
		procs <- proc
		w.WriteHeader(http.StatusAccepted)
	})
	answered := o.handOver(20*time.Second, grace)
	o.post()
	start := o.next(node.FrameExecStreamStart)
	time.Sleep(2 * grace) // the answer takes longer than the grace
	o.send(node.Frame{ID: start.ID, Type: node.FrameExecStreamStarted, Seq: 1})
	o.wantAccepted()
	<-answered
	o.finishes(<-procs, start.ID, grace)
}

// The very last request only accepts a turn. Its agent starts after the devices were released.
func TestTurnFromTheLastRequestKeepsItsDevice(t *testing.T) {
	const grace = 300 * time.Millisecond
	o := newOldServer(t, func(o *oldServer, w http.ResponseWriter) {
		o.busy.Store(true)
		w.WriteHeader(http.StatusAccepted)
	})
	answered := o.handOver(20*time.Second, grace)
	o.post()
	o.wantAccepted()
	<-answered
	time.Sleep(grace + 300*time.Millisecond)
	type result struct {
		proc *target.StreamProcess
		err  error
	}
	started := make(chan result, 1)
	go func() { proc, err := o.startAgent(); started <- result{proc, err} }()
	start := o.next(node.FrameExecStreamStart)
	o.send(node.Frame{ID: start.ID, Type: node.FrameExecStreamStarted, Seq: 1})
	r := <-started
	if r.err != nil {
		t.Fatal(r.err)
	}
	o.finishes(r.proc, start.ID, grace)
}

// A device that nobody uses is released soon after the last answer.
func TestIdleDeviceIsReleased(t *testing.T) {
	o := newOldServer(t, func(_ *oldServer, w http.ResponseWriter) { w.WriteHeader(http.StatusAccepted) })
	answered := o.handOver(20*time.Second, 50*time.Millisecond)
	time.Sleep(300 * time.Millisecond)
	if !o.hasDevice() {
		t.Fatal("the device was released before the last answer")
	}
	o.post()
	o.wantAccepted()
	<-answered
	waitFor(t, "the device to be released", func() bool { return !o.hasDevice() })
}
