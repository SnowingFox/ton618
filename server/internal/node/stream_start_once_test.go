package node

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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

// protocolDaemon is a daemon played by the test: it registers and lets the test see each frame.
func protocolDaemon(t *testing.T, srv *cuttableServer, nodeID, instance string) (*websocket.Conn, RegisteredPayload) {
	t.Helper()
	conn := dialTestNodeWS(t, srv.Server)
	reg, _ := marshalFrame("reg", FrameNodeRegister, map[string]any{
		"nodeId": nodeID, "workspaceId": "default", "kind": "device",
		"streamResume": true, "streamGraceMs": 60000, "daemonInstance": instance,
	}, "")
	if err := conn.WriteJSON(reg); err != nil {
		t.Fatal(err)
	}
	var ack Frame
	if err := conn.ReadJSON(&ack); err != nil || ack.Type != FrameNodeRegistered {
		t.Fatalf("register = %+v, %v", ack, err)
	}
	var out RegisteredPayload
	_ = json.Unmarshal(ack.Payload, &out)
	return conn, out
}

// starts counts the starts that arrive on conn within d.
func starts(conn *websocket.Conn, d time.Duration) (n int, last Frame) {
	_ = conn.SetReadDeadline(time.Now().Add(d))
	for {
		var f Frame
		if conn.ReadJSON(&f) != nil {
			return n, last
		}
		if f.Type == FrameExecStreamStart {
			n, last = n+1, f
		}
	}
}

// H2: the start was sent, its confirmation is lost and the connection is replaced. It is sent
// again only when the device says it never got it.
func TestAStartThatMayHaveRunIsNotSentAgain(t *testing.T) {
	for _, tc := range []struct {
		name, second, missing string
		again                 int
	}{
		{"another daemon process", "daemon-2", "", 0},
		{"the same daemon gave it up", "daemon-1", "gone", 0},
		{"the same daemon never got it", "daemon-1", "never", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hub := NewNodeHub("default", nil)
			srv := newCuttableServer(t, http.HandlerFunc(hub.HandleNodeWS))
			first, _ := protocolDaemon(t, srv, "device-once", "daemon-1")
			waitFor(t, "the device", 5*time.Second, func() bool { _, ok := hub.GetNode("device-once"); return ok })
			rt, _ := hub.GetNode("device-once")
			tgt, _ := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
			got := make(chan error, 1)
			go func() {
				_, err := tgt.ExecOnce(context.Background(), target.ExecRequest{Command: "git push", Shell: true})
				got <- err
			}()
			n, start := starts(first, 700*time.Millisecond)
			if n != 1 {
				t.Fatalf("%d starts on the first connection", n)
			}
			_ = first.Close() // it took the start; the confirmation never arrived
			waitFor(t, "the drop", 5*time.Second, func() bool { _, ok := hub.GetNode("device-once"); return !ok })

			second, _ := protocolDaemon(t, srv, "device-once", tc.second)
			defer second.Close()
			answer := Frame{ID: start.ID, Type: FrameExecStreamAck}
			if tc.missing != "" {
				answer.Payload, _ = json.Marshal(map[string]string{"missing": tc.missing})
			}
			_ = second.WriteJSON(answer)
			if n, _ := starts(second, 700*time.Millisecond); n != tc.again {
				t.Fatalf("the start was sent %d more times, want %d", n, tc.again)
			}
			if tc.again > 0 {
				return
			}
			select {
			case err := <-got:
				if err == nil || !strings.Contains(err.Error(), "unknown whether it ran") {
					t.Fatalf("result = %v, want an unknown outcome", err)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("no result")
			}
		})
	}
}

// H2, on the daemon: the same start arrives twice, at once and after it finished. It runs once.
func TestTheDaemonRunsAStartOnce(t *testing.T) {
	up := websocket.Upgrader{}
	conns := make(chan *websocket.Conn, 2)
	srv := newCuttableServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		var reg Frame
		_ = c.ReadJSON(&reg)
		ack, _ := marshalFrame(reg.ID, FrameNodeRegistered, map[string]any{"streamResume": true, "serverId": "server-1"}, "")
		_ = c.WriteJSON(ack)
		conns <- c
	}))
	startDaemonOn(t, srv, device("device-twice"))
	c := <-conns
	runs := filepath.Join(t.TempDir(), "runs")
	start, _ := marshalFrame("one", FrameExecStreamStart, ExecStreamStartPayload{
		Target: WireTarget{Kind: protocol.TargetKindLocal}, Request: target.ExecRequest{Command: "echo x >> " + runs, Shell: true}, Once: true,
	}, "")
	start.Seq = 1
	results := 0
	read := func(d time.Duration) {
		deadline := time.After(d)
		for {
			frames := make(chan Frame, 1)
			go func() {
				var f Frame
				if c.ReadJSON(&f) == nil {
					frames <- f
				}
			}()
			select {
			case f := <-frames:
				if f.Type == FrameExecOnceResult {
					results++
					_ = c.WriteJSON(Frame{ID: "one", Type: FrameExecStreamAck, Seq: f.Seq})
					return
				}
			case <-deadline:
				return
			}
		}
	}
	_ = c.WriteJSON(start)
	_ = c.WriteJSON(start)
	read(5 * time.Second)
	time.Sleep(300 * time.Millisecond) // confirmed and forgotten
	_ = c.WriteJSON(start)
	time.Sleep(time.Second)
	if raw, _ := os.ReadFile(runs); string(raw) != "x\n" || results != 1 {
		t.Fatalf("the command ran %d times, %d results", strings.Count(string(raw), "x"), results)
	}
}

// M3: the command is done after a moment, but the device stays away longer than the command may
// take. The result still arrives.
func TestAResultSurvivesADropLongerThanTheTimeLimit(t *testing.T) {
	hub := NewNodeHub("default", nil)
	var away atomic.Bool
	hub.SetAuthenticator(func(_ *http.Request, reg RegisterPayload) (NodeIdentity, error) {
		if away.Load() {
			return NodeIdentity{}, errors.New("unavailable: resolve node token") // not a refusal
		}
		return NodeIdentity{NodeID: reg.NodeID, WorkspaceID: "w", Kind: "device"}, nil
	})
	rig := startResumeRigOn(t, hub, device("device-long-drop"))
	rt, _ := rig.hub.GetNode("device-long-drop")
	tgt, _ := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	type result struct {
		res *target.ExecResult
		err error
	}
	got := make(chan result, 1)
	go func() {
		res, err := tgt.ExecOnce(context.Background(), target.ExecRequest{Command: "sleep 0.5; echo done", Shell: true, Timeout: time.Second})
		got <- result{res, err}
	}()
	time.Sleep(200 * time.Millisecond)
	away.Store(true)
	rig.srv.cut()
	time.Sleep(7 * time.Second) // the limit was the command's plus 5 s
	away.Store(false)
	select {
	case r := <-got:
		if r.err != nil || r.res.Stdout != "done\n" {
			t.Fatalf("result = %+v, %v", r.res, r.err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("no result")
	}
}

// The command's own limit still holds, on the device, and the caller's ctx ends the wait at once.
func TestTheTimeLimitCountsOnTheDevice(t *testing.T) {
	hub := NewNodeHub("default", nil)
	hub.timing.commandLimit = time.Second
	rig := startResumeRigOn(t, hub, device("device-limit"))
	rt, _ := rig.hub.GetNode("device-limit")
	tgt, _ := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	began := time.Now()
	if _, err := tgt.ExecOnce(context.Background(), target.ExecRequest{Command: "exec sleep 30", Shell: true}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Fatalf("the limit of 1 s took %s", took)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	began = time.Now()
	if _, err := tgt.ExecOnce(ctx, target.ExecRequest{Command: "exec sleep 30", Shell: true, Timeout: time.Minute}); !errors.Is(err, context.DeadlineExceeded) || time.Since(began) > 2*time.Second {
		t.Fatalf("err = %v after %s", err, time.Since(began))
	}
	waitFor(t, "no work left", 10*time.Second, func() bool { return rig.client.ActiveWork() == 0 })
}

// M4: an older server sends input without waiting for the process to take it. The daemon ends
// that one process with a reason, and still answers the heartbeat.
func TestInputFromAnOlderServerIsBounded(t *testing.T) {
	up := websocket.Upgrader{}
	conns := make(chan *websocket.Conn, 2)
	srv := newCuttableServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		var reg Frame
		_ = c.ReadJSON(&reg)
		ack, _ := marshalFrame(reg.ID, FrameNodeRegistered, map[string]any{"node": protocol.NodeInfo{ID: "device-flood"}}, "")
		_ = c.WriteJSON(ack)
		conns <- c
	}))
	cfg := device("device-flood")
	cfg.MaxInputQueue = 1 << 20
	startDaemonOn(t, srv, cfg)
	c := <-conns
	start, _ := marshalFrame("s", FrameExecStreamStart, ExecStreamStartPayload{
		Target: WireTarget{Kind: protocol.TargetKindLocal}, Request: target.ExecRequest{Command: "exec sleep 60", Shell: true},
	}, "")
	_ = c.WriteJSON(start)
	for range 200 { // many small messages: their own size counts too
		_ = c.WriteJSON(must(marshalFrame("s", FrameExecStreamStdin, StreamChunkPayload{Data: make([]byte, 16<<10)}, "")))
	}
	_ = c.WriteJSON(Frame{ID: "p", Type: FramePing})
	pong, exit := false, ""
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	for !pong || exit == "" {
		var f Frame
		if err := c.ReadJSON(&f); err != nil {
			t.Fatalf("pong=%v exit=%q: %v", pong, exit, err)
		}
		switch f.Type {
		case FramePong:
			pong = true
		case FrameExecStreamExit:
			var p StreamExitPayload
			_ = json.Unmarshal(f.Payload, &p)
			exit = p.Error
		}
	}
	if !strings.Contains(exit, "did not read its input") {
		t.Fatalf("exit = %q", exit)
	}
}

func must(f Frame, err error) Frame {
	if err != nil {
		panic(err)
	}
	return f
}

// brokenInput takes nothing.
type brokenInput struct{ closeErr error }

func (brokenInput) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
func (b brokenInput) Close() error            { return b.closeErr }

// M1: a failed write or close is not confirmed, and neither is anything after it.
func TestFailedInputIsNotConfirmed(t *testing.T) {
	for name, chunk := range map[string]StreamChunkPayload{"write": {Data: []byte("x")}, "close": {EOF: true}} {
		st := newDaemonStream("s", "server", true, nil)
		_, _ = st.link.accept(1)
		st.link.handled(1)
		first := must(marshalFrame("s", FrameExecStreamStdin, chunk, ""))
		first.Seq = 2
		st.queueInput(first)
		later := first
		later.Seq = 3
		st.queueInput(later)
		done := make(chan struct{})
		go func() { defer close(done); st.writeInput(brokenInput{closeErr: errors.New("close failed")}) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Fatalf("%s: writeInput goes on after the failure", name)
		}
		if at := st.link.position(); at != 1 {
			t.Fatalf("%s: confirmed up to %d", name, at)
		}
		if st.link.out[0].f.Type != FrameExecStreamStdinFailed {
			t.Fatalf("%s: the server is not told", name)
		}
	}
}

// H1, while the device is away: Stop and Wait return at once with both buffers full.
func TestStopWhileAwayWithFullBuffers(t *testing.T) {
	rig := startResumeRig(t, device("device-away-full"))
	pidFile := filepath.Join(t.TempDir(), "pid")
	proc := rig.start(t, "echo $$ > "+pidFile+"; echo up; exec cat /dev/zero")
	readLine(t, proc.Stdout)
	gone := processGone(t, pidFile)
	go func() { _, _ = proc.Stdin.Write(make([]byte, 3*streamWindowBytes)) }()
	time.Sleep(500 * time.Millisecond)
	rig.srv.cut()
	waitFor(t, "the drop", 5*time.Second, func() bool { _, ok := rig.hub.GetNode("device-away-full"); return !ok })
	within(t, "Stop", time.Second, func() { _ = proc.Cancel() })
	within(t, "Wait", time.Second, func() { _ = proc.Wait() })
	waitFor(t, "the process to stop", 15*time.Second, gone)
}
