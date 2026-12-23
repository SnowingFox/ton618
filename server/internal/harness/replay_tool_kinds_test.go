package harness_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Replay tests for the tool adapter layer. testdata/replay holds real stdout recorded from each
// harness CLI (Claude Code stream-json, Codex app-server, OpenCode ACP) for the same task: run
// `ls`, read note.txt, change "hello" to "hi" in it. Local paths are rewritten to /work and
// machine/account details are removed. Each recording is fed through its real harness adapter;
// the same three actions must come out with the same harness-neutral kind and display, so the
// UI renders them the same whichever harness ran.

func readReplay(t *testing.T, name string) []json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "replay", name))
	if err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
	var out []json.RawMessage
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := append([]byte(nil), sc.Bytes()...)
		if len(line) > 0 {
			out = append(out, line)
		}
	}
	return out
}

type replayTool struct {
	name    string
	kind    protocol.ToolKind
	display protocol.ToolDisplay
	cat     protocol.ToolCategory
}

// collectTools runs one turn and returns each tool call's first stamped description, in order.
// The turn normalizer stamps events the same way; here it is applied to the adapter's output.
func collectTools(t *testing.T, runner harness.Runner, mock target.ExecutionTarget) []replayTool {
	t.Helper()
	var mu sync.Mutex
	seen := map[string]bool{}
	var tools []replayTool
	active, err := runner.StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-replay", TurnID: "turn-replay", Prompt: "ls, read note.txt, edit it", Cwd: "/work",
		PermissionMode: "bypassPermissions",
	}, harness.Callbacks{OnEvent: func(ev protocol.StreamEvent) {
		if ev.Type != "tool_call_started" {
			return
		}
		harness.StampToolEvent(&ev)
		mu.Lock()
		defer mu.Unlock()
		if seen[ev.CallID] {
			return
		}
		seen[ev.CallID] = true
		tools = append(tools, replayTool{name: ev.ToolName, kind: ev.ToolKind, display: ev.Display, cat: ev.Category})
	}})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	done := make(chan struct{})
	go func() { _, _ = active.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		_ = active.Cancel(context.Background())
		t.Fatal("replayed turn never finished")
	}
	mu.Lock()
	defer mu.Unlock()
	return tools
}

// The same task must map to the same kinds on every harness: a shell command card for `ls`, a
// read for note.txt (Codex reads with `cat`, which is a shell command), an edit card.
func assertSameActions(t *testing.T, harnessName string, tools []replayTool, wantKinds []protocol.ToolKind) {
	t.Helper()
	if len(tools) != len(wantKinds) {
		t.Fatalf("%s: got %d tool calls %+v, want kinds %v", harnessName, len(tools), tools, wantKinds)
	}
	for i, want := range wantKinds {
		got := tools[i]
		if got.kind != want {
			t.Errorf("%s tool %d (%q): kind %q, want %q", harnessName, i, got.name, got.kind, want)
		}
		wantDisplay := protocol.DescribeTool(got.name).Display
		if got.display != wantDisplay || got.display == "" {
			t.Errorf("%s tool %d (%q): display %q, want %q", harnessName, i, got.name, got.display, wantDisplay)
		}
	}
}

func TestReplayClaudeToolKinds(t *testing.T) {
	frames := readReplay(t, "claude_shell_read_edit.ndjson")
	mock := &mockExecTarget{handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
		sc := bufio.NewScanner(stdin)
		if !sc.Scan() || !sc.Scan() { // initialize + prompt
			return nil
		}
		for _, f := range frames {
			_, _ = stdout.Write(append(append([]byte(nil), f...), '\n'))
		}
		return nil
	}}
	tools := collectTools(t, harness.NewClaudeRunner(nil), mock)
	assertSameActions(t, "claude", tools, []protocol.ToolKind{protocol.ToolKindShell, protocol.ToolKindRead, protocol.ToolKindEdit})
}

// jsonRPCReplay answers the harness's JSON-RPC requests in order and streams the recorded
// notifications after the request that started the turn.
func jsonRPCReplay(frames []json.RawMessage, turnMethod string) *mockExecTarget {
	var notes []json.RawMessage
	codexThread := "codex-thread-1"
	for _, f := range frames {
		var probe struct {
			Method string `json:"method"`
			Params struct {
				ThreadID string `json:"threadId"`
			} `json:"params"`
		}
		_ = json.Unmarshal(f, &probe)
		if probe.Params.ThreadID != "" {
			codexThread = probe.Params.ThreadID // events of another thread are a sub-agent's
		}
		if probe.Method != "" {
			notes = append(notes, f)
		}
	}
	return &mockExecTarget{handler: func(ctx context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
		sc := bufio.NewScanner(stdin)
		sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
		for sc.Scan() {
			var msg struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if json.Unmarshal(sc.Bytes(), &msg) != nil || len(msg.ID) == 0 || msg.Method == "" {
				continue
			}
			result := map[string]any{}
			switch msg.Method {
			case "thread/start", "thread/resume":
				result = map[string]any{"thread": map[string]any{"id": codexThread}}
			case "session/new", "session/load":
				result = map[string]any{"sessionId": "oc-session-1"}
			case "turn/start":
				result = map[string]any{"turn": map[string]any{"id": "turn-1"}}
			}
			if msg.Method == turnMethod {
				if turnMethod == "turn/start" {
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
				}
				for _, n := range notes {
					_, _ = stdout.Write(append(append([]byte(nil), n...), '\n'))
				}
				if turnMethod == "session/prompt" {
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"stopReason": "end_turn"}})
				}
				continue
			}
			writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result})
		}
		<-ctx.Done()
		return nil
	}}
}

func TestReplayCodexToolKinds(t *testing.T) {
	pool := harness.NewWarmSessionPool(time.Minute)
	defer pool.CloseAll()
	frames := readReplay(t, "codex_shell_read_edit.ndjson")
	tools := collectTools(t, harness.NewCodexRunner(pool), jsonRPCReplay(frames, "turn/start"))
	assertSameActions(t, "codex", tools, []protocol.ToolKind{protocol.ToolKindShell, protocol.ToolKindShell, protocol.ToolKindEdit})
}

func TestReplayOpenCodeToolKinds(t *testing.T) {
	pool := harness.NewWarmSessionPool(time.Minute)
	defer pool.CloseAll()
	frames := readReplay(t, "opencode_shell_read_edit.ndjson")
	tools := collectTools(t, harness.NewOpenCodeRunner(pool), jsonRPCReplay(frames, "session/prompt"))
	assertSameActions(t, "opencode", tools, []protocol.ToolKind{protocol.ToolKindShell, protocol.ToolKindRead, protocol.ToolKindEdit})
}
