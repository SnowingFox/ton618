package node

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func pidScript(file string) string { return "echo $$ > " + file + "; echo up; sleep 60" }

func processGone(t *testing.T, file string) func() bool {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	pid := strings.TrimSpace(string(raw))
	return func() bool {
		res, err := target.NewLocalTarget("", "", nil).ExecOnce(context.Background(), target.ExecRequest{Command: "kill -0 " + pid, Shell: true})
		return err == nil && res.ExitCode != 0
	}
}

// A setup command (clone, git status, a file write) runs through a drop like a turn does.
func TestOneShotCommandSurvivesADrop(t *testing.T) {
	rig := startResumeRig(t, device("device-once"))
	runs := filepath.Join(t.TempDir(), "runs")
	rt, _ := rig.hub.GetNode("device-once")
	tgt, _ := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	type result struct {
		res *target.ExecResult
		err error
	}
	got := make(chan result, 1)
	go func() {
		res, err := tgt.ExecOnce(context.Background(), target.ExecRequest{Command: "echo x >> " + runs + "; sleep 1.5; cat; exit 4", Stdin: []byte("in"), Shell: true})
		got <- result{res, err}
	}()
	waitFor(t, "the command to run", 5*time.Second, func() bool { _, err := os.Stat(runs); return err == nil })
	rig.drop(t)
	r := <-got
	if r.err != nil || r.res.Stdout != "in" || r.res.ExitCode != 4 {
		t.Fatalf("result = %+v, %v", r.res, r.err)
	}
	if raw, _ := os.ReadFile(runs); string(raw) != "x\n" {
		t.Fatalf("the command ran more than once: %q", raw)
	}
	// The turn's old handle keeps working for the next command.
	if res, err := tgt.ExecOnce(context.Background(), target.ExecRequest{Command: "echo again", Shell: true}); err != nil || res.Stdout != "again\n" {
		t.Fatalf("next command on the same target = %+v, %v", res, err)
	}
}

// A device revoked while it is away: its turn ends at once, and its processes stop when the
// server refuses it.
func TestRevokedWhileAwayStopsTheProcess(t *testing.T) {
	rig := startResumeRig(t, device("device-revoked"))
	pidFile := filepath.Join(t.TempDir(), "pid")
	proc, lines := rig.stream(t, pidScript(pidFile))
	nextLine(t, lines)
	gone := processGone(t, pidFile)

	var lost atomic.Value
	rig.hub.SetStreamsLostHandler(func(_ string, err error) { lost.Store(err) })
	rig.hub.SetAuthenticator(func(*http.Request, RegisterPayload) (NodeIdentity, error) {
		return NodeIdentity{}, errors.New("token revoked")
	})
	rig.srv.cut()
	waitFor(t, "the drop", 5*time.Second, func() bool { _, ok := rig.hub.GetNode("device-revoked"); return !ok })
	rig.hub.Disconnect("device-revoked")
	if err := waitProc(t, proc); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("stream ended with %v", err)
	}
	if err, _ := lost.Load().(error); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("reported reason = %v", err)
	}
	waitFor(t, "the process to stop", 15*time.Second, gone)
}

// Another credential for the same device id gets nothing of the running stream.
func TestAnotherCredentialCannotContinueAStream(t *testing.T) {
	var cred atomic.Value
	cred.Store("token-1")
	auth := func(_ *http.Request, reg RegisterPayload) (NodeIdentity, error) {
		return NodeIdentity{NodeID: reg.NodeID, WorkspaceID: "w", Kind: "device", CredentialID: cred.Load().(string)}, nil
	}
	hub := NewNodeHub("default", nil)
	hub.SetAuthenticator(auth)
	rig := startResumeRigOn(t, hub, device("device-cred"))
	pidFile := filepath.Join(t.TempDir(), "pid")
	proc, lines := rig.stream(t, pidScript(pidFile))
	nextLine(t, lines)
	gone := processGone(t, pidFile)
	cred.Store("token-2")
	rig.drop(t)
	if err := waitProc(t, proc); !errors.Is(err, ErrDeviceRevoked) {
		t.Fatalf("stream ended with %v", err)
	}
	waitFor(t, "the process to stop", 15*time.Second, gone)
}

// The device stays away longer than its work is kept: both sides end it, with a clear reason.
func TestStreamEndsAfterTheGrace(t *testing.T) {
	cfg := device("device-away")
	cfg.StreamGrace = 300 * time.Millisecond
	rig := startResumeRig(t, cfg)
	pidFile := filepath.Join(t.TempDir(), "pid")
	proc, lines := rig.stream(t, pidScript(pidFile))
	nextLine(t, lines)
	gone := processGone(t, pidFile)
	rig.srv.cut() // the daemon waits 1 s before it dials again
	if err := waitProc(t, proc); !errors.Is(err, ErrDeviceAway) {
		t.Fatalf("stream ended with %v", err)
	}
	waitFor(t, "the process to stop", 15*time.Second, gone)
}

// An older daemon on this server: no numbers, no confirmations, and a drop ends its streams.
func TestOlderDaemonKeepsWorking(t *testing.T) {
	hub := NewNodeHub("default", nil)
	srv := newCuttableServer(t, http.HandlerFunc(hub.HandleNodeWS))
	conn := dialTestNodeWS(t, srv.Server)
	defer conn.Close()
	_ = conn.WriteJSON(registerFrame("device-old", "default", "device"))
	var ack Frame
	if err := conn.ReadJSON(&ack); err != nil {
		t.Fatal(err)
	}
	seen := make(chan Frame, 16)
	go func() {
		defer close(seen)
		for {
			var f Frame
			if conn.ReadJSON(&f) != nil {
				return
			}
			seen <- f
			if f.Type == FrameExecStreamStart {
				out, _ := marshalFrame(f.ID, FrameExecStreamStdout, StreamChunkPayload{Data: []byte("hello\n")}, "")
				_ = conn.WriteJSON(Frame{ID: f.ID, Type: FrameExecStreamStarted})
				_ = conn.WriteJSON(out)
			}
		}
	}()
	rig := &resumeRig{hub: hub, srv: srv, nodeID: "device-old"}
	rig.waitOnline(t)
	proc, lines := rig.stream(t, "x")
	if got := nextLine(t, lines); got != "hello" {
		t.Fatalf("output = %q", got)
	}
	srv.cut()
	if err := waitProc(t, proc); err == nil || !strings.Contains(err.Error(), "disconnected") {
		t.Fatalf("a drop of an older daemon ended with %v", err)
	}
	for f := range seen {
		if f.Seq != 0 || f.Type == FrameExecStreamAck {
			t.Fatalf("an older daemon got %+v", f)
		}
	}
}

// This daemon on an older server: plain frames, and a drop stops its processes at once.
func TestOlderServerKeepsWorking(t *testing.T) {
	up := websocket.Upgrader{}
	frames := make(chan Frame, 64)
	conns := make(chan *websocket.Conn, 4)
	srv := newCuttableServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		var reg Frame
		_ = c.ReadJSON(&reg)
		ack, _ := marshalFrame(reg.ID, FrameNodeRegistered, map[string]any{"node": protocol.NodeInfo{ID: "device-new"}}, "")
		_ = c.WriteJSON(ack)
		conns <- c
		for {
			var f Frame
			if c.ReadJSON(&f) != nil {
				return
			}
			frames <- f
		}
	}))
	cfg := device("device-new")
	client := startDaemonOn(t, srv, cfg)
	c := <-conns
	pidFile := filepath.Join(t.TempDir(), "pid")
	start, _ := marshalFrame("s1", FrameExecStreamStart, ExecStreamStartPayload{
		Target: WireTarget{Kind: protocol.TargetKindLocal}, Request: target.ExecRequest{Command: pidScript(pidFile), Shell: true},
	}, "")
	if err := c.WriteJSON(start); err != nil {
		t.Fatal(err)
	}
	for f := range frames {
		if f.Seq != 0 || f.Type == FrameExecStreamAck {
			t.Fatalf("an older server got %+v", f)
		}
		if f.Type == FrameExecStreamStdout {
			break
		}
	}
	gone := processGone(t, pidFile)
	srv.cut()
	waitFor(t, "the process to stop", 15*time.Second, gone)
	waitFor(t, "no work left", 5*time.Second, func() bool { return client.ActiveWork() == 0 })
}

// A command the server gave up on must not count as running work on the device forever: the
// daemon would never install an update again.
func TestAbandonedCommandLeavesNoWork(t *testing.T) {
	rig := startResumeRig(t, device("device-abandoned"))
	rt, _ := rig.hub.GetNode("device-abandoned")
	tgt, _ := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: "sleep 30", Shell: true}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	waitFor(t, "the daemon to be idle", 10*time.Second, func() bool { return rig.client.ActiveWork() == 0 })
}

// A result larger than one frame may be is an error, not a connection that breaks again and again.
func TestOversizedResultDoesNotBreakTheConnection(t *testing.T) {
	rig := startResumeRig(t, device("device-big"))
	rt, _ := rig.hub.GetNode("device-big")
	tgt, _ := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	_, err := tgt.ExecOnce(context.Background(), target.ExecRequest{Command: "head -c 20000000 /dev/zero | tr '\\0' a", Shell: true})
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("err = %v", err)
	}
	if now, ok := rig.hub.GetNode("device-big"); !ok || now != rt {
		t.Fatal("the connection was lost")
	}
}

// The server's database is down while the device reconnects: that is not a revoked token, so
// its work goes on.
func TestUnavailableAuthKeepsTheWork(t *testing.T) {
	var down atomic.Bool
	hub := NewNodeHub("default", nil)
	hub.SetAuthenticator(func(_ *http.Request, reg RegisterPayload) (NodeIdentity, error) {
		if down.Load() {
			return NodeIdentity{}, fmt.Errorf("%w: connection refused", ErrAuthUnavailable)
		}
		return NodeIdentity{NodeID: reg.NodeID, WorkspaceID: "w", Kind: "device", CredentialID: "t"}, nil
	})
	rig := startResumeRigOn(t, hub, device("device-dbdown"))
	proc, lines := rig.stream(t, `echo a; read -r x; echo "b$x"`)
	nextLine(t, lines)
	down.Store(true)
	rig.srv.cut()
	time.Sleep(1500 * time.Millisecond) // at least one refused attempt
	down.Store(false)
	rig.waitOnline(t)
	if _, err := proc.Stdin.Write([]byte("1\n")); err != nil {
		t.Fatal(err)
	}
	if got := nextLine(t, lines); got != "b1" {
		t.Fatalf("line = %q", got)
	}
	if err := waitProc(t, proc); err != nil {
		t.Fatal(err)
	}
}

// The daemon gave a process up just before it reconnected, while the server still waits for it:
// the server must hear that, or the turn would hang on a healthy connection.
func TestProcessGivenUpBeforeTheReconnectEndsTheStream(t *testing.T) {
	rig := startResumeRig(t, device("device-gaveup"))
	proc, lines := rig.stream(t, `trap '' TERM; echo up; sleep 60`) // still dying when it is asked for
	nextLine(t, lines)
	rig.srv.cut()
	waitFor(t, "the drop", 5*time.Second, func() bool { n, _ := rig.client.DetachedStreams(); return n == 1 })
	for _, st := range rig.client.streamsWhere(isDetached) {
		go st.stop()
	}
	rig.waitOnline(t)
	if err := waitProc(t, proc); !errors.Is(err, ErrStreamLost) {
		t.Fatalf("stream ended with %v", err)
	}
}
