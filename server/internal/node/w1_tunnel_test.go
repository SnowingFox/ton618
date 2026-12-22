package node

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

type fixedMetrics struct{ n int }

func (f *fixedMetrics) Sample() (MetricsPayload, bool) {
	f.n++
	return MetricsPayload{TS: time.Now().UTC().Format(time.RFC3339Nano), CPUPercent: 12.5, Processes: f.n}, true
}

type frameLog struct {
	mu     sync.Mutex
	frames []Frame
	ids    []NodeIdentity
}

func (l *frameLog) handle(id NodeIdentity, f Frame) (any, error) {
	l.mu.Lock()
	l.frames = append(l.frames, f)
	l.ids = append(l.ids, id)
	l.mu.Unlock()
	return nil, nil
}

func (l *frameLog) count(typ string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for _, f := range l.frames {
		if f.Type == typ {
			n++
		}
	}
	return n
}

func waitFor(t *testing.T, what string, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type tunnel struct {
	hub    *NodeHub
	client *DaemonClient
	url    string
	authz  chan string
	done   chan error
	cancel context.CancelFunc
}

func startTunnel(t *testing.T, cfg DaemonConfig) *tunnel {
	t.Helper()
	tn := &tunnel{authz: make(chan string, 8), done: make(chan error, 1)}
	tn.hub = NewNodeHub("default", nil)
	mux := http.NewServeMux()
	mux.HandleFunc("/ws/nodes", func(w http.ResponseWriter, r *http.Request) {
		select {
		case tn.authz <- r.Header.Get("Authorization"):
		default:
		}
		tn.hub.HandleNodeWS(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	cfg.ServerWSURL = "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws/nodes"
	cfg.Logger = log.New(io.Discard, "", 0)
	tn.client = NewDaemonClient(cfg)
	ctx, cancel := context.WithCancel(context.Background())
	tn.cancel = cancel
	t.Cleanup(func() {
		cancel()
		tn.client.killDetached()
	})
	go func() { tn.done <- tn.client.RunOnce(ctx) }()
	waitFor(t, "registration", 5*time.Second, func() bool { _, ok := tn.hub.GetNode(cfg.NodeID); return ok })
	return tn
}

func TestMachineDaemonTunnelFeatures(t *testing.T) {
	root := t.TempDir()
	writeFixture(t, root, map[string]string{"repo/.ton618/setup.json": `{"format_version":1}`})
	frames := &frameLog{}
	tn := startTunnel(t, DaemonConfig{
		NodeID:          "machine-m1",
		WorkspaceID:     "ws1",
		Token:           "ton_nt_abc",
		Kind:            "machine",
		MachineID:       "m1",
		Generation:      3,
		Version:         "v-test",
		Capabilities:    []string{"local", "machine"},
		Metrics:         &fixedMetrics{},
		MetricsInterval: 30 * time.Millisecond,
		ReadRoots:       []string{root},
	})
	tn.hub.SetFrameHandler(frames.handle)

	if got := <-tn.authz; got != "Bearer ton_nt_abc" {
		t.Fatalf("upgrade Authorization = %q", got)
	}
	id, ok := tn.hub.Identity("machine-m1")
	if !ok || id.Kind != "machine" || id.MachineID != "m1" || id.Generation != 3 || id.WorkspaceID != "ws1" {
		t.Fatalf("identity = %+v", id)
	}
	rt, _ := tn.hub.GetNode("machine-m1")
	if info := rt.Info(); info.Version != "v-test" || strings.Join(info.Capabilities, ",") != "local,machine" {
		t.Fatalf("node info = %+v", info)
	}

	// Metrics frames arrive on the interval; boot.ready once (it may predate SetFrameHandler,
	// so only require the metrics here and check boot.ready in its own tunnel below).
	waitFor(t, "metrics frames", 3*time.Second, func() bool { return frames.count(FrameNodeMetrics) >= 2 })
	frames.mu.Lock()
	for i, f := range frames.frames {
		if f.Type == FrameNodeMetrics {
			var m MetricsPayload
			_ = json.Unmarshal(f.Payload, &m)
			if m.CPUPercent != 12.5 || frames.ids[i].MachineID != "m1" {
				t.Errorf("metrics frame %+v from %+v", m, frames.ids[i])
			}
		}
	}
	frames.mu.Unlock()

	// read_file_abs under the root only.
	remote := rt.(*RemoteDaemonNode)
	ctx := context.Background()
	data, err := remote.ReadFileAbs(ctx, filepath.Join(root, "repo/.ton618/setup.json"))
	if err != nil || string(data) != `{"format_version":1}` {
		t.Fatalf("ReadFileAbs = %q, %v", data, err)
	}
	if _, err := remote.ReadFileAbs(ctx, "/etc/hosts"); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("ReadFileAbs outside root = %v", err)
	}
}

func TestBootReadyEvent(t *testing.T) {
	frames := &frameLog{}
	hub := NewNodeHub("default", nil)
	hub.SetFrameHandler(frames.handle)
	srv := httptest.NewServer(http.HandlerFunc(hub.HandleNodeWS))
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client := NewDaemonClient(DaemonConfig{
		ServerWSURL: "ws" + strings.TrimPrefix(srv.URL, "http"),
		NodeID:      "device-1",
		Kind:        "device",
		Logger:      log.New(io.Discard, "", 0),
	})
	go func() { _ = client.RunOnce(ctx) }()
	waitFor(t, "boot.ready", 3*time.Second, func() bool { return frames.count(FrameNodeEvent) == 1 })
	frames.mu.Lock()
	var ev NodeEventPayload
	_ = json.Unmarshal(frames.frames[0].Payload, &ev)
	frames.mu.Unlock()
	if ev.Type != "boot.ready" || ev.Data["kind"] != "device" || ev.Data["reconnect"] != false {
		t.Fatalf("event = %+v", ev)
	}
	// ReadFileAbs is refused when no read roots are configured.
	rt, _ := hub.GetNode("device-1")
	if _, err := rt.(*RemoteDaemonNode).ReadFileAbs(ctx, "/etc/hosts"); err == nil || !strings.Contains(err.Error(), "not enabled") {
		t.Fatalf("ReadFileAbs without roots = %v", err)
	}
}

const tickScript = `i=0; while [ $i -lt 400 ]; do echo tick-$i; i=$((i+1)); sleep 0.02; done`

func startTickStream(t *testing.T, hub *NodeHub, nodeID string) *target.StreamProcess {
	t.Helper()
	rt, _ := hub.GetNode(nodeID)
	tgt, err := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	if err != nil {
		t.Fatal(err)
	}
	proc, err := tgt.ExecStream(context.Background(), target.ExecRequest{Command: tickScript, Shell: true})
	if err != nil {
		t.Fatalf("ExecStream: %v", err)
	}
	go func() { _, _ = io.Copy(io.Discard, proc.Stdout) }()
	go func() { _, _ = io.Copy(io.Discard, proc.Stderr) }()
	return proc
}

func TestStreamGraceKeepsProcessesAcrossDisconnect(t *testing.T) {
	tn := startTunnel(t, DaemonConfig{NodeID: "machine-g", Kind: "machine", StreamGrace: 400 * time.Millisecond})
	_ = startTickStream(t, tn.hub, "machine-g")
	time.Sleep(80 * time.Millisecond)

	tn.hub.Disconnect("machine-g")
	select {
	case <-tn.done:
	case <-time.After(3 * time.Second):
		t.Fatal("RunOnce did not return after disconnect")
	}
	n, _ := tn.client.DetachedStreams()
	if n != 1 {
		t.Fatalf("detached streams after disconnect = %d, want 1 (process must keep running)", n)
	}
	waitFor(t, "output buffered while detached", 2*time.Second, func() bool {
		_, buffered := tn.client.DetachedStreams()
		return buffered > 0
	})
	// After grace the process is stopped and forgotten.
	waitFor(t, "grace expiry", 5*time.Second, func() bool {
		n, _ := tn.client.DetachedStreams()
		return n == 0
	})
}

func TestNoGraceKillsStreamsOnDisconnect(t *testing.T) {
	tn := startTunnel(t, DaemonConfig{NodeID: "daemon-ng"})
	_ = startTickStream(t, tn.hub, "daemon-ng")
	time.Sleep(50 * time.Millisecond)
	tn.hub.Disconnect("daemon-ng")
	select {
	case <-tn.done:
	case <-time.After(3 * time.Second):
		t.Fatal("RunOnce did not return after disconnect")
	}
	if n, _ := tn.client.DetachedStreams(); n != 0 {
		t.Fatalf("daemon mode kept %d streams detached", n)
	}
}

// While the server is away a stream keeps at most one window of output, then the process waits.
// Nothing is thrown away.
func TestDetachedBufferIsBounded(t *testing.T) {
	st := &daemonStream{id: "s", link: newStreamLink("s", true, nil)}
	chunk := make([]byte, 1<<20)
	var pushed atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 20; i++ {
			st.send(FrameExecStreamStdout, StreamChunkPayload{Data: chunk}, len(chunk))
			pushed.Add(1)
		}
	}()
	waitFor(t, "the window to fill", 3*time.Second, func() bool { return pushed.Load() == streamWindowBytes>>20 })
	time.Sleep(50 * time.Millisecond)
	if _, held := st.link.detached(); held != streamWindowBytes || pushed.Load() != streamWindowBytes>>20 {
		t.Fatalf("held=%d after %d chunks, want the producer to wait at %d", held, pushed.Load(), streamWindowBytes)
	}
	st.link.peerAt(8)
	waitFor(t, "the producer to go on", 3*time.Second, func() bool { return pushed.Load() == 16 })
	st.link.close()
	<-done
}

func TestRequestCredentialWaitsForSession(t *testing.T) {
	client := NewDaemonClient(DaemonConfig{NodeID: "machine-x", Logger: log.New(io.Discard, "", 0)})
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if _, err := client.RequestCredential(ctx, CredentialRequestPayload{}); err == nil || !strings.Contains(err.Error(), ErrNotConnected.Error()) {
		t.Fatalf("RequestCredential without session = %v", err)
	}
}
