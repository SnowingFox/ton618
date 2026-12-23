package turn_test

import (
	"context"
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

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Turns on a real daemon with a stub `claude`, whose connection is cut at the TCP level while the
// agent works (TON-374).

// stubClaude speaks enough of Claude Code's stream-json. The prompt picks what it does.
const stubClaude = `#!/bin/sh
echo $$ > "$HOME/agent.pid"
out() { printf '%s\n' "$1"; }
start_text() { out '{"type":"stream_event","session_id":"s1","event":{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}}'; }
word() { out '{"type":"stream_event","session_id":"s1","event":{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"'"$1"' "}}}'; }
end_text() { out '{"type":"stream_event","session_id":"s1","event":{"type":"content_block_stop","index":0}}'; }
finish() { out '{"type":"result","subtype":"success","is_error":false,"session_id":"s1","result":"done"}'; exit 0; }
words() { start_text; i=$1; while [ $i -lt $2 ]; do word "w$i"; i=$((i+1)); sleep 0.02; done; end_text; }
while IFS= read -r line; do
  case "$line" in
    *'"behavior":"allow"'*) words 0 5; finish ;;
    *'"behavior":"deny"'*) words 90 95; finish ;;
    *'STEERED'*) words 5 10; finish ;;
    *'FLOW'*) words 0 150; finish ;;
    *'TOOL'*)
      out '{"type":"assistant","session_id":"s1","message":{"id":"m1","role":"assistant","content":[{"type":"tool_use","id":"tu1","name":"Bash","input":{"command":"make"}}]}}'
      echo run >> "$HOME/tool.runs"
      sleep 2
      out '{"type":"user","session_id":"s1","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"tu1","content":"built"}]}}'
      words 0 5; finish ;;
    *'APPROVE'*)
      out '{"type":"control_request","request_id":"ap1","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"make"}}}' ;;
    *'WAIT'*) words 0 5 ;;
  esac
done
`

type droppableServer struct {
	*httptest.Server
	mu    sync.Mutex
	conns []net.Conn
}

func (s *droppableServer) cut() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_ = c.Close()
	}
	s.conns = nil
}

type deviceTurn struct {
	t     *testing.T
	home  string
	store *memStore
	hub   *node.NodeHub
	srv   *droppableServer
	coord *turn.Coordinator
}

func startDeviceTurn(t *testing.T, grace time.Duration, input turn.StartTurnInput) *deviceTurn {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "claude"), []byte(stubClaude), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home) // the daemon's lookup starts at ~/.local/bin

	d := &deviceTurn{t: t, home: home, store: newMemStore(), hub: node.NewNodeHub("default", nil)}
	d.srv = &droppableServer{Server: httptest.NewUnstartedServer(http.HandlerFunc(d.hub.HandleNodeWS))}
	d.srv.Config.ConnState = func(c net.Conn, st http.ConnState) {
		if st == http.StateNew {
			d.srv.mu.Lock()
			d.srv.conns = append(d.srv.conns, c)
			d.srv.mu.Unlock()
		}
	}
	d.srv.Start()
	client := node.NewDaemonClient(node.DaemonConfig{
		ServerWSURL: "ws" + strings.TrimPrefix(d.srv.URL, "http"), NodeID: "device-t", Kind: "device",
		StreamGrace: grace, Logger: log.New(io.Discard, "", 0),
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = client.RunWithReconnect(ctx) }()
	t.Cleanup(func() { cancel(); <-done; d.srv.Close() })
	d.waitOnline()

	d.store.targets["dev"] = protocol.ExecutionTarget{ID: "dev", NodeID: "device-t", Name: "laptop", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline}
	d.store.threads["th"] = protocol.Thread{ID: "th", WorkspaceID: "default", TargetID: "dev", Cwd: home, Title: "t", TitleSource: "user",
		Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle}
	reg := harness.NewRegistry(nil)
	reg.Register(harness.NewClaudeRunner(nil))
	d.coord = turn.NewCoordinator(d.store, d.hub, reg, nil, nil)
	if wire := wireDeviceConnection; wire != nil {
		wire(d.hub, d.coord)
	}
	if _, err := d.coord.StartTurn(context.Background(), "th", input); err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	return d
}

// wireDeviceConnection connects the hub's stream events to the coordinator, as the server does.
var wireDeviceConnection func(*node.NodeHub, *turn.Coordinator)

func (d *deviceTurn) until(what string, cond func() bool) {
	d.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			turns, _ := d.store.ListTurns(context.Background(), "th")
			d.t.Fatalf("timed out waiting for %s; text %q, turns %+v", what, d.text(), turns)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (d *deviceTurn) waitOnline() {
	d.t.Helper()
	d.until("the device", func() bool { _, ok := d.hub.GetNode("device-t"); return ok })
}

func (d *deviceTurn) drop() {
	d.t.Helper()
	before, _ := d.hub.GetNode("device-t")
	d.srv.cut()
	d.until("the reconnect", func() bool { now, ok := d.hub.GetNode("device-t"); return ok && now != before })
}

func (d *deviceTurn) text() string {
	var sb strings.Builder
	d.store.mu.Lock()
	defer d.store.mu.Unlock()
	for _, rec := range d.store.events["th"] {
		if ev := rec.Event; ev.Type == "text_delta" {
			sb.WriteString(ev.Delta)
		}
	}
	return sb.String()
}

func (d *deviceTurn) sawEvent(typ string) bool {
	_, ok := d.event(typ)
	return ok
}

func (d *deviceTurn) event(typ string) (protocol.StreamEvent, bool) {
	d.store.mu.Lock()
	defer d.store.mu.Unlock()
	for _, rec := range d.store.events["th"] {
		if rec.Event.Type == typ {
			return rec.Event, true
		}
	}
	return protocol.StreamEvent{}, false
}

func (d *deviceTurn) finish() protocol.TurnRecord {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := d.coord.WaitThreadIdle(ctx, "th"); err != nil {
		d.t.Fatalf("the turn never ended: %v", err)
	}
	turns, _ := d.store.ListTurns(context.Background(), "th")
	return turns[len(turns)-1]
}

func wordRange(from, to int) string {
	var sb strings.Builder
	for i := from; i < to; i++ {
		fmt.Fprintf(&sb, "w%d ", i)
	}
	return sb.String()
}

func (d *deviceTurn) wantCompleted(text string) {
	d.t.Helper()
	tr := d.finish()
	if tr.Status != protocol.TurnStatusCompleted {
		d.t.Fatalf("turn ended as %s: %s %s", tr.Status, tr.ErrorCode, tr.ErrorMessage)
	}
	if got := d.text(); got != text {
		d.t.Fatalf("text after the drop:\n got %q\nwant %q", got, text)
	}
}

func TestTurnSurvivesTwoDropsWhileTheAgentWrites(t *testing.T) {
	d := startDeviceTurn(t, time.Minute, turn.StartTurnInput{Message: "FLOW"})
	d.until("first words", func() bool { return strings.Contains(d.text(), "w10 ") })
	d.drop()
	d.until("more words", func() bool { return strings.Contains(d.text(), "w70 ") })
	d.drop()
	d.wantCompleted(wordRange(0, 150))
}

func TestTurnSurvivesADropDuringAToolCall(t *testing.T) {
	d := startDeviceTurn(t, time.Minute, turn.StartTurnInput{Message: "TOOL"})
	d.until("the tool call", func() bool { return d.sawEvent("tool_call_started") })
	d.drop()
	d.wantCompleted(wordRange(0, 5))
	if !d.sawEvent("tool_call_completed") {
		t.Fatal("the tool result is missing")
	}
	if raw, _ := os.ReadFile(filepath.Join(d.home, "tool.runs")); string(raw) != "run\n" {
		t.Fatalf("tool runs = %q, want one", raw)
	}
}

func TestApprovalIsAnsweredAcrossADrop(t *testing.T) {
	for _, tc := range []struct {
		name     string
		whenAway bool
	}{{"after the reconnect", false}, {"while the device is away", true}} {
		t.Run(tc.name, func(t *testing.T) {
			plan := true
			d := startDeviceTurn(t, time.Minute, turn.StartTurnInput{Message: "APPROVE", PlanMode: &plan})
			d.until("the approval", func() bool { return d.sawEvent("approval_requested") })
			if tc.whenAway {
				d.srv.cut()
			} else {
				d.drop()
			}
			asked, _ := d.event("approval_requested")
			if err := d.coord.DecideApproval(context.Background(), "th", asked.ApprovalID, protocol.ApprovalDecisionApprove); err != nil {
				t.Fatal(err)
			}
			d.wantCompleted(wordRange(0, 5))
		})
	}
}

func TestSteerAndCancelWorkAfterADrop(t *testing.T) {
	d := startDeviceTurn(t, time.Minute, turn.StartTurnInput{Message: "WAIT"})
	d.until("first words", func() bool { return strings.Contains(d.text(), "w4 ") })
	d.drop()
	if err := d.coord.SteerTurn(context.Background(), "th", "STEERED"); err != nil {
		t.Fatal(err)
	}
	d.wantCompleted(wordRange(0, 10))

	if _, err := d.coord.StartTurn(context.Background(), "th", turn.StartTurnInput{Message: "WAIT"}); err != nil {
		t.Fatal(err)
	}
	d.until("the second turn's words", func() bool { return strings.Count(d.text(), "w4 ") == 2 })
	d.drop()
	if err := d.coord.CancelTurn(context.Background(), "th"); err != nil {
		t.Fatal(err)
	}
	if tr := d.finish(); tr.Status != protocol.TurnStatusCancelled {
		t.Fatalf("turn ended as %s: %s", tr.Status, tr.ErrorMessage)
	}
}
