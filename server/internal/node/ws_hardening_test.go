package node

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// TON-286 part 1: /ws/nodes must set an explicit WebSocket SetReadLimit so an oversized frame
// (before OR after node.register) is rejected and closes the connection instead of risking OOM.
func TestNodeWSReadLimitRejectsOversizedFrames(t *testing.T) {
	hub := NewNodeHub("ws-1", nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/ws/nodes", hub.HandleNodeWS)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	// 1. Oversized frame AFTER registration (> 16 MiB) must terminate the connection promptly.
	conn := dialTestNodeWS(t, srv)
	defer conn.Close()
	if err := conn.WriteJSON(registerFrame("oversize-node", "ws-1", "device")); err != nil {
		t.Fatalf("write register: %v", err)
	}
	var ack Frame
	if err := conn.ReadJSON(&ack); err != nil || ack.Type != FrameNodeRegistered {
		t.Fatalf("read register ack: frame=%+v err=%v", ack, err)
	}

	// Normal frame under the 16 MiB cap (e.g. 1 MiB) is accepted and keeps the node online.
	okFrame, err := marshalFrame("ok-1", FrameNodeEvent, map[string]string{
		"type": "pad",
		"pad":  strings.Repeat("z", 1<<20),
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.WriteJSON(okFrame); err != nil {
		t.Fatalf("write normal 1 MiB frame: %v", err)
	}
	if _, ok := hub.GetNode("oversize-node"); !ok {
		t.Fatalf("node disconnected on legitimate 1 MiB frame")
	}

	// Send a VALID 18 MiB JSON frame (exceeds 16 MiB cap). Without SetReadLimit, ReadJSON
	// decodes all 18 MiB and keeps the node connected; with SetReadLimit, ReadJSON aborts
	// immediately with websocket.ErrReadLimit and closes the connection.
	bigFrame, err := marshalFrame("big-1", FrameNodeEvent, map[string]string{
		"type": "pad",
		"pad":  strings.Repeat("a", 18<<20),
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	_ = conn.WriteJSON(bigFrame)

	// Server must reject the oversized frame and disconnect the node.
	waitFor(t, "oversized frame node disconnect", 3*time.Second, func() bool {
		_, ok := hub.GetNode("oversize-node")
		return !ok
	})

	// 2. Oversized valid initial register frame (> limit) must also be rejected before registering.
	conn2 := dialTestNodeWS(t, srv)
	defer conn2.Close()
	bigReg, err := marshalFrame("reg-big", FrameNodeRegister, RegisterPayload{
		NodeID:      "oversize-reg-node",
		WorkspaceID: "ws-1",
		Name:        strings.Repeat("b", 18<<20),
	}, "")
	if err != nil {
		t.Fatal(err)
	}
	_ = conn2.WriteJSON(bigReg)
	_ = conn2.SetReadDeadline(time.Now().Add(3 * time.Second))
	var resp Frame
	if err := conn2.ReadJSON(&resp); err == nil && resp.Type == FrameNodeRegistered {
		t.Fatalf("expected oversized register frame to be rejected, got %+v", resp)
	}
	if _, ok := hub.GetNode("oversize-reg-node"); ok {
		t.Fatalf("oversized register frame must not register a node")
	}
}

// TON-286 part 2: Unsolicited daemon frames (node.metrics, node.event, node.credential,
// node.git_identity) must be bounded per node by a semaphore, MUST NOT stall readLoop
// (heartbeats / RPCs still succeed while handler slots are saturated), and excess request
// frames receive a fast error reply instead of hanging.
func TestRemoteDaemonNodeUnsolicitedConcurrencyBoundedAndNonBlocking(t *testing.T) {
	gate := make(chan struct{})
	var gateOnce sync.Once
	releaseGate := func() { gateOnce.Do(func() { close(gate) }) }
	t.Cleanup(releaseGate)

	var (
		inFlight      atomic.Int32
		maxInFlight   atomic.Int32
		totalHandled  atomic.Int32
		saturatedOnce sync.Once
		saturatedCh   = make(chan struct{})
	)

	hub := NewNodeHub("ws-1", nil)
	hub.SetFrameHandler(func(_ NodeIdentity, f Frame) (any, error) {
		cur := inFlight.Add(1)
		for {
			prev := maxInFlight.Load()
			if cur <= prev || maxInFlight.CompareAndSwap(prev, cur) {
				break
			}
		}
		if cur >= 8 {
			saturatedOnce.Do(func() { close(saturatedCh) })
		}
		totalHandled.Add(1)
		<-gate
		inFlight.Add(-1)
		return map[string]any{"ok": true}, nil
	})

	mux := http.NewServeMux()
	mux.HandleFunc("/ws/nodes", hub.HandleNodeWS)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	conn := dialTestNodeWS(t, srv)
	defer conn.Close()
	if err := conn.WriteJSON(registerFrame("flood-node", "ws-1", "machine")); err != nil {
		t.Fatal(err)
	}
	var ack Frame
	if err := conn.ReadJSON(&ack); err != nil || ack.Type != FrameNodeRegistered {
		t.Fatalf("ack: %+v err=%v", ack, err)
	}

	// Reader goroutine on daemon side: answers pings and collects credential replies.
	var (
		writeMu      sync.Mutex
		credErrCount atomic.Int32
		credOKCount  atomic.Int32
	)
	writeConn := func(f Frame) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		return conn.WriteJSON(f)
	}
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		for {
			var f Frame
			if err := conn.ReadJSON(&f); err != nil {
				return
			}
			switch f.Type {
			case FramePing:
				_ = writeConn(Frame{ID: f.ID, Type: FramePong})
			case FrameCredentialResult:
				if f.Error != "" {
					credErrCount.Add(1)
				} else {
					credOKCount.Add(1)
				}
			}
		}
	}()

	// Flood 120 unsolicited frames (events + credentials) while handler is blocked on gate.
	const totalFlood = 120
	for i := 0; i < totalFlood; i++ {
		var f Frame
		if i%2 == 0 {
			f, _ = marshalFrame("", FrameNodeEvent, map[string]any{"type": "spam"}, "")
		} else {
			f, _ = marshalFrame("cred-"+string(rune('a'+i%26))+"-"+time.Now().Format("150405.000000000"), FrameCredential, CredentialRequestPayload{Host: "github.com"}, "")
		}
		if err := writeConn(f); err != nil {
			t.Fatalf("write flood frame %d: %v", i, err)
		}
	}

	// Wait until handler concurrency ramps up.
	select {
	case <-saturatedCh:
	case <-time.After(3 * time.Second):
		t.Fatalf("handlers never became active (maxInFlight=%d)", maxInFlight.Load())
	}
	time.Sleep(80 * time.Millisecond)

	// Concurrency MUST be strictly bounded (well below totalFlood=120).
	if got := maxInFlight.Load(); got > 32 {
		t.Fatalf("unbounded unsolicited goroutines! maxInFlight=%d (flood=%d)", got, totalFlood)
	}

	// While handler slots are saturated, readLoop must NOT be blocked: a server->daemon ping RPC
	// must complete promptly.
	rt, ok := hub.GetNode("flood-node")
	if !ok {
		t.Fatalf("flood-node missing from hub")
	}
	remote := rt.(*RemoteDaemonNode)
	pingCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := remote.Call(pingCtx, FramePing, nil); err != nil {
		t.Fatalf("ping RPC failed while unsolicited handlers were saturated: %v", err)
	}

	// Release blocked handlers and verify everything drains cleanly.
	releaseGate()
	_ = conn.Close()
	<-readerDone

	if credErrCount.Load() == 0 {
		t.Fatalf("expected excess credential requests under saturation to get fast error replies, got credErr=%d credOK=%d", credErrCount.Load(), credOKCount.Load())
	}
}

// TON-286 part 3: A single slow/stalled ProxyHTTP consumer must NEVER block RemoteDaemonNode.readLoop
// or cause heartbeat timeout to disconnect the daemon and kill unrelated active turns.
// Instead, only the stalled proxyStream is aborted (sending FrameHTTPProxyCancel to the daemon)
// while heartbeats and unrelated active ExecStream turns keep running uninterrupted.
func TestRemoteProxyHTTP_BackpressureAbortsOnlyStalledStreamAndPreservesNode(t *testing.T) {
	upstreamCanceled := make(chan struct{})
	var upstreamCancelOnce sync.Once
	testDone := make(chan struct{})
	t.Cleanup(func() { close(testDone) })

	// Fast upstream HTTP server that emits >200 full 32 KiB chunks (exceeding
	// proxyStreamChanCap=128 × 32 KiB = 4 MiB) so an unread consumer reliably fills ps.ch
	// and triggers proxyStream backpressure.
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		flusher := w.(http.Flusher)
		payload := "data: " + strings.Repeat("x", 32*1024) + "\n\n"
		for i := 0; i < 300; i++ {
			select {
			case <-r.Context().Done():
				upstreamCancelOnce.Do(func() { close(upstreamCanceled) })
				return
			case <-testDone:
				return
			default:
			}
			if _, err := io.WriteString(w, payload); err != nil {
				upstreamCancelOnce.Do(func() { close(upstreamCanceled) })
				return
			}
			flusher.Flush()
		}
		select {
		case <-r.Context().Done():
			upstreamCancelOnce.Do(func() { close(upstreamCanceled) })
		case <-testDone:
		}
	}))
	defer upstream.Close()

	tn := startTunnel(t, DaemonConfig{NodeID: "daemon-backpressure"})
	rt, ok := tn.hub.GetNode("daemon-backpressure")
	if !ok {
		t.Fatalf("daemon-backpressure not registered")
	}
	remote := rt.(*RemoteDaemonNode)

	// Start an unrelated active streaming turn (ExecStream) on the SAME daemon node.
	tgt, err := rt.Target(protocol.ExecutionTarget{ID: "local", Kind: protocol.TargetKindLocal})
	if err != nil {
		t.Fatalf("Target: %v", err)
	}
	turnProc, err := tgt.ExecStream(context.Background(), target.ExecRequest{
		Command: "echo turn-alive; cat",
		Shell:   true,
	})
	if err != nil {
		t.Fatalf("ExecStream: %v", err)
	}
	defer turnProc.Cancel()

	buf := make([]byte, len("turn-alive\n"))
	if _, err := io.ReadFull(turnProc.Stdout, buf); err != nil || string(buf) != "turn-alive\n" {
		t.Fatalf("initial turn stdout = (%q, %v)", string(buf), err)
	}

	// Open a ProxyHTTP stream and intentionally DO NOT read resp.Stream (stalled consumer!).
	proxyResp, err := rt.ProxyHTTP(context.Background(), ProxyHTTPRequest{
		Method: http.MethodGet,
		URL:    upstream.URL + "/v1/flood",
	})
	if err != nil {
		t.Fatalf("ProxyHTTP failed: %v", err)
	}
	if proxyResp.Stream == nil {
		t.Fatalf("expected streaming response")
	}
	defer proxyResp.Stream.Close()

	// The stalled proxy stream MUST trigger FrameHTTPProxyCancel to the daemon promptly
	// (well under the 8s heartbeat pong deadline) instead of deadlocking readLoop!
	select {
	case <-upstreamCanceled:
	case <-time.After(4 * time.Second):
		t.Fatalf("stalled ProxyHTTP consumer blocked readLoop instead of cancelling upstream via FrameHTTPProxyCancel")
	}

	// Prove readLoop is alive and the daemon node was NOT disconnected:
	// 1) Ping RPC succeeds immediately.
	pingCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if _, err := remote.Call(pingCtx, FramePing, nil); err != nil {
		t.Fatalf("daemon connection died or readLoop stalled after proxy backpressure: %v", err)
	}
	if _, stillOnline := tn.hub.GetNode("daemon-backpressure"); !stillOnline {
		t.Fatalf("daemon node was disconnected after single stalled proxy stream")
	}

	// 2) The unrelated active ExecStream turn is STILL ALIVE and completes cleanly!
	if _, err := turnProc.Stdin.Write([]byte("still-streaming\n")); err != nil {
		t.Fatalf("unrelated turn stdin write failed: %v", err)
	}
	_ = turnProc.Stdin.Close()
	turnRest, err := io.ReadAll(turnProc.Stdout)
	if err != nil {
		t.Fatalf("unrelated turn stdout read failed: %v", err)
	}
	if err := turnProc.Wait(); err != nil {
		t.Fatalf("unrelated turn failed after proxy backpressure: %v", err)
	}
	if strings.TrimSpace(string(turnRest)) != "still-streaming" {
		t.Fatalf("unrelated turn output = %q, want still-streaming", string(turnRest))
	}

	// 3) Reading the stalled proxyResp.Stream returns ErrProxyStreamBackpressure (not silent EOF, not hang).
	readDone := make(chan error, 1)
	go func() {
		_, rErr := io.ReadAll(proxyResp.Stream)
		readDone <- rErr
	}()
	select {
	case rErr := <-readDone:
		if !errors.Is(rErr, ErrProxyStreamBackpressure) {
			t.Fatalf("expected ErrProxyStreamBackpressure reading stalled proxy stream, got %v", rErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("reading aborted proxy stream blocked instead of returning error")
	}

	// Sanity check JSON import unused guard isn't needed (verify json usage).
	_ = json.Valid([]byte(`{}`))
}
