package node

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// A connection that has gone silent (TON-518): nothing is closed, and nothing arrives any more.

// silentWay passes a daemon's connections on to the server. It can make the open ones silent, as a changed
// network does. New ones work.
type silentWay struct {
	ln    net.Listener
	mu    sync.Mutex
	pairs []*silentPair
}

type silentPair struct {
	device, server         net.Conn
	toDeviceLost, toServer atomic.Bool // what is sent that way is lost
}

func newSilentWay(t *testing.T, server string) *silentWay {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	w := &silentWay{ln: ln}
	go func() {
		for {
			in, err := ln.Accept()
			if err != nil {
				return
			}
			out, err := net.Dial("tcp", server)
			if err != nil {
				_ = in.Close()
				continue
			}
			p := &silentPair{device: in, server: out}
			w.mu.Lock()
			w.pairs = append(w.pairs, p)
			w.mu.Unlock()
			go passUntilLost(out, in, &p.toServer)
			go passUntilLost(in, out, &p.toDeviceLost)
		}
	}()
	t.Cleanup(func() {
		_ = ln.Close()
		w.mu.Lock()
		defer w.mu.Unlock()
		for _, p := range w.pairs {
			_, _ = p.device.Close(), p.server.Close()
		}
	})
	return w
}

func passUntilLost(to, from net.Conn, lost *atomic.Bool) {
	buf := make([]byte, 32<<10)
	for {
		n, err := from.Read(buf)
		if n > 0 && !lost.Load() {
			_, _ = to.Write(buf[:n])
		}
		if err != nil {
			if !lost.Load() {
				_ = to.Close()
			}
			return
		}
	}
}

// silence loses everything on the open connections from now on, to the server and, with both, to the device.
func (w *silentWay) silence(both bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, p := range w.pairs {
		p.toServer.Store(true)
		p.toDeviceLost.Store(both)
	}
}

// deviceNotices ends the silent connections on the device's side only, so its daemon dials again.
func (w *silentWay) deviceNotices() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, p := range w.pairs {
		if p.toServer.Load() {
			p.toDeviceLost.Store(true)
			_ = p.device.Close()
		}
	}
}

type silentRig struct {
	*resumeRig
	way *silentWay
	tgt target.ExecutionTarget
}

func startSilentRig(t *testing.T, cfg DaemonConfig) *silentRig {
	t.Helper()
	hub := NewNodeHub("default", nil)
	hub.timing.answerWait, hub.timing.startAsk, hub.timing.startLimit = 300*time.Millisecond, 100*time.Millisecond, 700*time.Millisecond
	srv := newCuttableServer(t, http.HandlerFunc(hub.HandleNodeWS))
	way := newSilentWay(t, srv.Listener.Addr().String())
	cfg.ServerWSURL, cfg.Logger = "ws://"+way.ln.Addr().String(), log.New(io.Discard, "", 0)
	client := NewDaemonClient(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = client.RunWithReconnect(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	rig := &silentRig{resumeRig: &resumeRig{hub: hub, srv: srv, client: client, nodeID: cfg.NodeID}, way: way}
	rig.waitOnline(t)
	rt, _ := hub.GetNode(cfg.NodeID)
	tgt, err := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	if err != nil {
		t.Fatal(err)
	}
	rig.tgt = tgt
	return rig
}

func oldDevice(id string) DaemonConfig { return DaemonConfig{NodeID: id, Kind: "device"} } // continues nothing, like v0.2.1

type startResult struct {
	proc *target.StreamProcess
	err  error
}

func (r *silentRig) startInBackground(script string) <-chan startResult {
	got := make(chan startResult, 1)
	go func() {
		proc, err := r.tgt.ExecStream(context.Background(), target.ExecRequest{Command: script, Shell: true})
		got <- startResult{proc, err}
	}()
	return got
}

func (r *silentRig) waitDropped(t *testing.T) {
	t.Helper()
	waitFor(t, "the dead connection to be dropped", 5*time.Second, func() bool { _, ok := r.hub.GetNode(r.nodeID); return !ok })
}

// A start meets a silent connection. It is dropped long before the heartbeats would, and the process runs once
// when the device is back, whether the start had arrived or not.
func TestAStartIntoSilenceRunsOnce(t *testing.T) {
	for name, neverArrived := range map[string]bool{"the start never arrived": true, "its answer got lost": false} {
		t.Run(name, func(t *testing.T) {
			rig := startSilentRig(t, device("device-silent"))
			runs := filepath.Join(t.TempDir(), "runs")
			rig.way.silence(neverArrived)
			got := rig.startInBackground("echo x >> " + runs + "; exec sleep 30")
			rig.waitDropped(t)
			time.Sleep(time.Second) // longer than a start may take on a connection that works
			rig.way.deviceNotices()
			select {
			case r := <-got:
				if r.err != nil {
					t.Fatalf("start: %v", r.err)
				}
				defer func() { _ = r.proc.Cancel() }()
			case <-time.After(15 * time.Second):
				t.Fatal("the start never went on")
			}
			waitFor(t, "the process to run", 10*time.Second, func() bool { raw, _ := os.ReadFile(runs); return len(raw) > 0 })
			time.Sleep(300 * time.Millisecond) // a second one would follow at once
			if raw, _ := os.ReadFile(runs); string(raw) != "x\n" {
				t.Fatalf("the process ran %d times, want once", strings.Count(string(raw), "x"))
			}
		})
	}
}

// An older daemon can't say whether a start arrived, so it is not sent again here: the caller learns that the
// connection was lost.
func TestAnOlderDeviceLosesAStartIntoSilence(t *testing.T) {
	rig := startSilentRig(t, oldDevice("device-old-silent"))
	rig.way.silence(true)
	select {
	case r := <-rig.startInBackground("exec sleep 30"):
		if !errors.Is(r.err, target.ErrConnectionLost) {
			t.Fatalf("start = %v, want a lost connection", r.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no result")
	}
	rig.waitDropped(t)
}

// The same when the device dials again before the server has dropped the silent connection, because something else still
// runs over it. A process that had begun ends for its own reason, as before.
func TestAnOlderDeviceDialsAgainDuringAStart(t *testing.T) {
	rig := startSilentRig(t, oldDevice("device-old-again"))
	running := <-rig.startInBackground("exec sleep 30")
	if running.err != nil {
		t.Fatal(running.err)
	}
	rig.way.silence(true)
	got := rig.startInBackground("exec sleep 30")
	time.Sleep(600 * time.Millisecond) // asked, no answer, not dropped: a process runs there
	if _, ok := rig.hub.GetNode(rig.nodeID); !ok {
		t.Fatal("the connection was dropped, and the running process with it")
	}
	rig.way.deviceNotices()
	select {
	case r := <-got:
		if !errors.Is(r.err, target.ErrConnectionLost) || errors.Is(r.err, target.ErrNeverSent) {
			t.Fatalf("start = %v, want a lost connection", r.err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no result")
	}
	if err := running.proc.Wait(); !errors.Is(err, ErrStreamLost) {
		t.Fatalf("the running process ended with %v", err)
	}
}

// An older daemon stops everything with its connection. While something runs there, a silence that may pass does
// not end it early; the heartbeats still do.
func TestSilenceDoesNotEndWorkOnAnOlderDevice(t *testing.T) {
	rig := startSilentRig(t, oldDevice("device-old-busy"))
	r := <-rig.startInBackground("exec sleep 30")
	if r.err != nil {
		t.Fatal(r.err)
	}
	defer func() { _ = r.proc.Cancel() }()
	rig.way.silence(true)
	if rig.hub.Answers(context.Background(), rig.nodeID) {
		t.Fatal("a silent device answers")
	}
	if _, ok := rig.hub.GetNode(rig.nodeID); !ok {
		t.Fatal("the connection was dropped, and the running process with it")
	}
}

// A device that sends something large over a slow network is not silent: every part of a message counts.
func TestALargeMessageOnItsWayIsAnAnswer(t *testing.T) {
	hub := NewNodeHub("default", nil)
	hub.timing.answerWait = 300 * time.Millisecond
	srv := newCuttableServer(t, http.HandlerFunc(hub.HandleNodeWS))
	conn, _ := protocolDaemon(t, srv, "device-slow", "daemon-1")
	defer conn.Close()
	waitFor(t, "the device", 5*time.Second, func() bool { _, ok := hub.GetNode("device-slow"); return ok })
	stop := make(chan struct{})
	sent := make(chan struct{})
	go func() { // one message that never ends while the test runs
		defer close(sent)
		w, err := conn.NextWriter(1)
		if err != nil {
			return
		}
		_, _ = io.WriteString(w, `{"type":"node.metrics","error":"`)
		for {
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
				if _, err := io.WriteString(w, strings.Repeat("x", 8<<10)); err != nil {
					return
				}
			}
		}
	}()
	time.Sleep(100 * time.Millisecond)
	if !hub.Answers(context.Background(), "device-slow") {
		t.Error("a device in the middle of a large message counts as silent")
	}
	close(stop)
	<-sent
}

// A connected device is expected, and one that lost its connection a moment ago. Not one whose access was taken away.
func TestWhichDevicesAreExpected(t *testing.T) {
	rig := startSilentRig(t, device("device-back"))
	if !rig.hub.Expects("device-back") || rig.hub.Expects("nobody") {
		t.Fatal("a connected device is not expected, or an unknown one is")
	}
	rig.way.silence(true)
	if rig.hub.Answers(context.Background(), "device-back") {
		t.Fatal("a silent device answers")
	}
	rig.waitDropped(t)
	if !rig.hub.Expects("device-back") {
		t.Fatal("a device that just lost its connection is not expected back")
	}
	rig.hub.Disconnect("device-back")
	if rig.hub.Expects("device-back") {
		t.Fatal("a device without access is expected back")
	}
}
