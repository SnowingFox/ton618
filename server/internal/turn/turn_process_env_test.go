package turn_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-388: OpenCode and Codex stayed alive between turns with the first turn's variables, so from
// the second message on `ton` and git used a token that was already revoked. These tests run stub
// CLIs as real processes; each message makes them call the API with the token they were given.

// TestStubAgentCLI is not a test: the stub `opencode`, `codex` and `claude` run it as their program.
func TestStubAgentCLI(t *testing.T) {
	kind := os.Getenv("TON388_STUB")
	if kind == "" {
		t.Skip("runs only as the stub agent")
	}
	defer os.Exit(0)
	out := func(v any) { b, _ := json.Marshal(v); fmt.Println(string(b)) }
	report := func(text string) string {
		req, _ := http.NewRequest(http.MethodGet, os.Getenv("TON388_API"), nil)
		req.Header.Set("Authorization", "Bearer "+os.Getenv("TON618_TOKEN"))
		req.Header.Set("X-Text", text)
		req.Header.Set("X-Turn", os.Getenv("TON618_TURN_ID"))
		req.Header.Set("X-Pid", strconv.Itoa(os.Getpid()))
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err.Error()
		}
		_ = res.Body.Close()
		return strconv.Itoa(res.StatusCode)
	}
	turnActive := false
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<22)
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Type   string          `json:"type"`
		}
		line := in.Text()
		if json.Unmarshal(in.Bytes(), &m) != nil {
			continue
		}
		text := ""
		for _, w := range []string{"one", "two", "three", "steered"} {
			if strings.Contains(line, "MSG-"+w) {
				text = w
			}
		}
		ok := func(result any) { out(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result}) }
		note := func(method string, params any) {
			out(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
		}
		switch {
		case kind == "claude":
			if m.Type != "user" {
				continue
			}
			out(map[string]any{"type": "result", "subtype": "success", "session_id": "s-claude", "result": report(text)})
			return
		case m.Method == "session/new", m.Method == "session/load":
			ok(map[string]any{"sessionId": "s-" + os.Getenv("TON618_THREAD_ID")})
		case m.Method == "thread/start", m.Method == "thread/resume":
			ok(map[string]any{"thread": map[string]any{"id": "s-" + os.Getenv("TON618_THREAD_ID")}})
		case m.Method == "session/prompt":
			status := report(text)
			if text == "two" {
				time.Sleep(400 * time.Millisecond) // long enough to be steered
			}
			note("session/update", map[string]any{"update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": status}}})
			ok(map[string]any{"stopReason": "end_turn"})
		case m.Method == "turn/start":
			ok(map[string]any{"turn": map[string]any{"id": "ct"}})
			status := report(text)
			if text == "two" { // wait for the steer
				turnActive = true
				continue
			}
			note("item/agentMessage/delta", map[string]any{"itemId": "m", "delta": status})
			note("turn/completed", map[string]any{"status": "completed"})
		case m.Method == "turn/steer" && !turnActive: // as codex 0.175 answers
			out(map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32600, "message": "no active turn to steer"}})
		case m.Method == "turn/steer":
			turnActive = false
			ok(map[string]any{"turnId": "ct"})
			note("item/agentMessage/delta", map[string]any{"itemId": "m", "delta": report(text)})
			note("turn/completed", map[string]any{"status": "completed"})
		case len(m.ID) > 0 && m.Method != "":
			ok(map[string]any{})
		}
	}
}

type agentCall struct {
	text, turnID, token string
	pid, status         int
}

// liveTokens is the server's side of turn tokens: valid from issue to revoke.
type liveTokens struct {
	mu    sync.Mutex
	live  map[string]bool
	calls []agentCall
}

func (l *liveTokens) IssueTurnToken(_ context.Context, _, _, turnID, _, _ string, _ time.Duration) (string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.live["ton_tt_"+turnID] = true
	return "ton_tt_" + turnID, nil
}

func (l *liveTokens) RevokeTurnToken(_ context.Context, tok string) {
	l.mu.Lock()
	delete(l.live, tok)
	l.mu.Unlock()
}

func (l *liveTokens) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	l.mu.Lock()
	defer l.mu.Unlock()
	tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	status := http.StatusOK
	if !l.live[tok] {
		status = http.StatusUnauthorized
	}
	pid, _ := strconv.Atoi(r.Header.Get("X-Pid"))
	l.calls = append(l.calls, agentCall{r.Header.Get("X-Text"), r.Header.Get("X-Turn"), tok, pid, status})
	w.WriteHeader(status)
}

func (l *liveTokens) seen() []agentCall {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]agentCall(nil), l.calls...)
}

// deviceNodes: the threads run on a paired device, where every turn gets a token.
type deviceNodes struct{ stubNodeResolver }

func (deviceNodes) Identity(id string) (node.NodeIdentity, bool) {
	return node.NodeIdentity{NodeID: id, Kind: "device"}, true
}

type agentProcessFixture struct {
	t      *testing.T
	tokens *liveTokens
	store  *memStore
	target target.ExecutionTarget
}

func newAgentProcessFixture(t *testing.T, h protocol.HarnessID, threads ...string) *agentProcessFixture {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	home, work := t.TempDir(), t.TempDir()
	bin := filepath.Join(home, ".local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"opencode", "codex", "claude"} {
		script := fmt.Sprintf("#!/bin/sh\nTON388_STUB=%s exec %q -test.run '^TestStubAgentCLI$'\n", name, exe)
		if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	tokens := &liveTokens{live: map[string]bool{}}
	api := httptest.NewServer(tokens)
	t.Cleanup(api.Close)
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	t.Setenv("TON388_API", api.URL)
	f := &agentProcessFixture{t: t, tokens: tokens, store: newMemStore(), target: target.NewLocalTarget(work, work, nil)}
	f.store.targets["tgt"] = protocol.ExecutionTarget{ID: "tgt", NodeID: "local-node", Name: "t", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline, DefaultCwd: work}
	for _, id := range threads {
		f.store.threads[id] = protocol.Thread{ID: id, WorkspaceID: "default", TargetID: "tgt", Cwd: work, Title: "x", Harness: h, ModelKey: "m", RouteID: "sub", Status: protocol.ThreadStatusIdle}
	}
	return f
}

// server is one server generation: its own coordinator and harness runners over the same store.
func (f *agentProcessFixture) server() *turn.Coordinator {
	resolver := func(context.Context, string, string, string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: "sub"}}
	}
	coord := turn.NewCoordinator(f.store, deviceNodes{stubNodeResolver{rt: &stubNodeRuntime{tgt: f.target}}}, harness.NewRegistry(nil), nil, resolver)
	coord.SetTurnTokenIssuer(f.tokens)
	return coord
}

func (f *agentProcessFixture) say(c *turn.Coordinator, thread, text string) string {
	f.t.Helper()
	res, err := c.StartTurn(context.Background(), thread, turn.StartTurnInput{Message: "MSG-" + text})
	if err != nil {
		f.t.Fatal(err)
	}
	return res.ID
}

func (f *agentProcessFixture) idle(c *turn.Coordinator, thread string) {
	f.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := c.WaitThreadIdle(ctx, thread); err != nil {
		f.t.Fatal(err)
	}
}

func (f *agentProcessFixture) waitCalls(n int) {
	f.t.Helper()
	for end := time.Now().Add(15 * time.Second); len(f.tokens.seen()) < n; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			f.t.Fatalf("want %d calls, got %+v", n, f.tokens.seen())
		}
	}
}

// check: every call carried its own turn's token and id and was let in, and no process is left.
func (f *agentProcessFixture) check(wantTurns map[string]string) {
	f.t.Helper()
	calls := f.tokens.seen()
	if len(calls) != len(wantTurns) {
		f.t.Errorf("want %d calls, got %+v", len(wantTurns), calls)
	}
	for _, c := range calls {
		want := wantTurns[c.text]
		if c.status != http.StatusOK || c.turnID != want || c.token != "ton_tt_"+want {
			f.t.Errorf("message %q: status %d with token %q and turn %q, want 200 for turn %q", c.text, c.status, c.token, c.turnID, want)
		}
		gone := false
		for end := time.Now().Add(3 * time.Second); !gone && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			gone = syscall.Kill(c.pid, 0) != nil
		}
		if !gone {
			f.t.Errorf("message %q: the agent process outlived its turn with its token in the environment", c.text)
		}
	}
}

var processHarnesses = []protocol.HarnessID{protocol.HarnessOpenCode, protocol.HarnessCodex}

func TestEachTurnRunsWithItsOwnToken(t *testing.T) {
	for _, h := range append(processHarnesses, protocol.HarnessClaudeCode) {
		t.Run(string(h), func(t *testing.T) {
			f := newAgentProcessFixture(t, h, "th")
			c, want := f.server(), map[string]string{}
			for _, text := range []string{"one", "three"} {
				want[text] = f.say(c, "th", text)
				f.idle(c, "th")
			}
			f.check(want)
		})
	}
}

func TestSteeredTurnKeepsItsToken(t *testing.T) {
	for _, h := range processHarnesses {
		t.Run(string(h), func(t *testing.T) {
			f := newAgentProcessFixture(t, h, "th")
			c, want := f.server(), map[string]string{}
			want["one"] = f.say(c, "th", "one")
			f.idle(c, "th")
			want["two"] = f.say(c, "th", "two")
			f.waitCalls(2)
			if err := c.SteerTurn(context.Background(), "th", "MSG-steered"); err != nil {
				t.Fatal(err)
			}
			want["steered"] = want["two"]
			f.idle(c, "th")
			want["three"] = f.say(c, "th", "three")
			f.idle(c, "th")
			f.check(want)
		})
	}
}

// After a hot reload the next turn runs on the new server; the one after it as well.
func TestTurnsAfterAHotReloadRunWithTheirOwnToken(t *testing.T) {
	for _, h := range processHarnesses {
		t.Run(string(h), func(t *testing.T) {
			f := newAgentProcessFixture(t, h, "th")
			before, after, want := f.server(), f.server(), map[string]string{}
			want["one"] = f.say(before, "th", "one")
			f.idle(before, "th")
			want["three"] = f.say(after, "th", "three")
			f.idle(after, "th")
			want["steered"] = f.say(after, "th", "steered")
			f.idle(after, "th")
			f.check(want)
		})
	}
}

func TestTwoThreadsAtOnceKeepTheirOwnTokens(t *testing.T) {
	for _, h := range processHarnesses {
		t.Run(string(h), func(t *testing.T) {
			f := newAgentProcessFixture(t, h, "a", "b")
			c := f.server()
			turns := map[string]bool{}
			for range 3 {
				turns[f.say(c, "a", "one")], turns[f.say(c, "b", "three")] = true, true
				f.idle(c, "a")
				f.idle(c, "b")
			}
			used := map[string]bool{}
			for _, call := range f.tokens.seen() {
				if call.status != http.StatusOK || call.token != "ton_tt_"+call.turnID || !turns[call.turnID] || used[call.turnID] {
					t.Errorf("call %+v", call)
				}
				used[call.turnID] = true
			}
			if len(used) != 6 {
				t.Errorf("want 6 turns with a call each, got %d", len(used))
			}
		})
	}
}
