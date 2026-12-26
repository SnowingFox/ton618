package harness_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// longCodex is a Codex whose session has a 20 MB history. Like the real one it puts all of it into one
// line of its answer to thread/resume and thread/fork, unless it is asked to leave the turns out.
type longCodex struct {
	ignoresExclude bool // a Codex that doesn't know excludeTurns yet

	mu       sync.Mutex
	started  []string // how it was started: app-server or exec
	steered  []string
	complete func()
}

func (c *longCodex) serve(_ context.Context, req target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
	c.mu.Lock()
	c.started = append(c.started, req.Args[0])
	c.mu.Unlock()
	if req.Args[0] == "exec" {
		writeJSON(stdout, map[string]any{"type": "item.completed", "item": map[string]any{"id": "item_0", "type": "agent_message", "text": "from exec"}})
		return nil
	}
	var out sync.Mutex
	send := func(v map[string]any) {
		out.Lock()
		defer out.Unlock()
		v["jsonrpc"] = "2.0"
		writeJSON(stdout, v)
	}
	sc := bufio.NewScanner(stdin)
	for sc.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				ExcludeTurns bool `json:"excludeTurns"`
				Input        []struct {
					Text string `json:"text"`
				} `json:"input"`
			} `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil || len(m.ID) == 0 {
			continue
		}
		result := map[string]any{"turn": map[string]any{"id": "t"}}
		switch m.Method {
		case "thread/resume", "thread/fork":
			thread := map[string]any{"id": "s"}
			if !m.Params.ExcludeTurns || c.ignoresExclude {
				thread["turns"] = strings.Repeat("x", 20<<20)
			}
			result = map[string]any{"thread": thread, "model": "gpt-5"}
		case "config/read":
			result = map[string]any{"config": map[string]any{}}
		case "turn/start":
			c.mu.Lock()
			c.complete = func() {
				send(map[string]any{"method": "item/agentMessage/delta", "params": map[string]any{"delta": "from app-server"}})
				send(map[string]any{"method": "turn/completed", "params": map[string]any{"status": "completed"}})
			}
			c.mu.Unlock()
			if len(m.Params.Input) > 0 && strings.Contains(m.Params.Input[0].Text, "side question") {
				send(map[string]any{"id": m.ID, "result": result})
				c.complete()
				continue
			}
		case "turn/steer":
			c.mu.Lock()
			c.steered = append(c.steered, m.Params.Input[0].Text)
			c.mu.Unlock()
		}
		send(map[string]any{"id": m.ID, "result": result})
	}
	return nil
}

// TON-381: two threads grew past the 16 MB a line may have. Their turns silently ran in `codex exec`,
// which takes no message while it works, so every message to them was refused for hours.
func TestCodexResumesALongSessionInTheAppServer(t *testing.T) {
	codex := &longCodex{}
	req := harness.TurnRequest{ThreadID: "th", TurnID: "tu", Prompt: "go on", ProviderSessionID: "s"}
	active, err := harness.NewCodexRunner(nil).StartTurn(context.Background(), &mockExecTarget{handler: codex.serve}, req, harness.Callbacks{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(codex.started, []string{"app-server"}) {
		t.Fatalf("codex was started as %v, want only app-server", codex.started)
	}
	steerable, ok := active.(harness.SteerableTurn)
	if !ok {
		t.Fatal("the turn takes no messages")
	}
	if _, err := steerable.SteerWithOptions(context.Background(), harness.SteerInput{Text: "one more thing"}); err != nil || !slices.Equal(codex.steered, []string{"one more thing"}) {
		t.Errorf("steer: %v, the agent got %q", err, codex.steered)
	}
	codex.complete()
	if out, _ := active.Wait(); out.FinalText != "from app-server" || out.SessionFallback {
		t.Errorf("outcome %+v, want the reply of the resumed session", out)
	}
}

func TestCodexRewindAndSideQuestionOfALongSession(t *testing.T) {
	req := harness.TurnRequest{ThreadID: "th", TurnID: "tu", ProviderSessionID: "s"}
	codex := &longCodex{}
	if sid, ok := harness.RewindCodexThread(context.Background(), nil, &mockExecTarget{handler: codex.serve}, req, "", "t1", 1); !ok || sid != "s" {
		t.Errorf("rewind = %q, %v, want the forked session", sid, ok)
	}
	codex = &longCodex{}
	answer, err := harness.AskCodexSideQuestion(context.Background(), &mockExecTarget{handler: codex.serve}, req, "why?")
	if err != nil || answer != "from app-server" || !slices.Equal(codex.started, []string{"app-server"}) {
		t.Errorf("side question = %q, %v, started %v, want an answer that knows the conversation", answer, err, codex.started)
	}
}

// logOf returns what the server log says while run works.
func logOf(run func()) string {
	var logged bytes.Buffer
	before := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(before)
	run()
	return logged.String()
}

func wantLogged(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range append(want, "thread-1", "turn-1") {
		if !strings.Contains(got, w) {
			t.Errorf("the log does not name %q: %s", w, got)
		}
	}
	if strings.Contains(got, "PRIVATE") {
		t.Errorf("the agent's own text went to the server log: %s", got)
	}
}

// A turn in the fallback takes no messages, so the log has to say that and why.
func TestCodexFallbackIsLogged(t *testing.T) {
	codex := &longCodex{ignoresExclude: true}
	req := harness.TurnRequest{ThreadID: "thread-1", TurnID: "turn-1", Prompt: "go on", ProviderSessionID: "s"}
	got := logOf(func() {
		active, err := harness.NewCodexRunner(nil).StartTurn(context.Background(), &mockExecTarget{handler: codex.serve}, req, harness.Callbacks{})
		if err != nil {
			t.Fatal(err)
		}
		if out, _ := active.Wait(); out.FinalText != "from exec" {
			t.Errorf("outcome %+v, want the fallback's reply", out)
		}
	})
	wantLogged(t, got, "codex exec", "thread/resume: a line longer than 16 MB")
}

// What an agent says can repeat a person's words. The log names the step and the kind of reason only.
func TestFallbackLogHoldsNoAgentText(t *testing.T) {
	// agent answers failing with an error that repeats the input, or dies after writing it to stderr.
	agent := func(failing string, dies bool) *mockExecTarget {
		return &mockExecTarget{handler: func(_ context.Context, req target.ExecRequest, stdin io.Reader, stdout, stderr io.Writer) error {
			if req.Args[0] == "exec" || req.Args[0] == "run" {
				writeJSON(stdout, map[string]any{"type": "item.completed", "item": map[string]any{"id": "item_0", "type": "agent_message", "text": "done"}})
				return nil
			}
			sc := bufio.NewScanner(stdin)
			for sc.Scan() {
				var m struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if json.Unmarshal(sc.Bytes(), &m) != nil || len(m.ID) == 0 {
					continue
				}
				out := map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{"thread": map[string]any{"id": "s"}, "sessionId": "s", "config": map[string]any{}}}
				if m.Method == failing && dies {
					_, _ = io.WriteString(stderr, "PRIVATE words of a person")
					return nil
				}
				if m.Method == failing {
					out = map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32602, "message": "bad input: PRIVATE words", "data": "PRIVATE"}}
				}
				writeJSON(stdout, out)
				if m.Method == "turn/start" && failing != "turn/start" {
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "method": "turn/completed", "params": map[string]any{"status": "completed"}})
				}
			}
			return nil
		}}
	}
	req := harness.TurnRequest{ThreadID: "thread-1", TurnID: "turn-1", Prompt: "PRIVATE words", ProviderSessionID: "s"}
	start := func(r harness.Runner, tgt *mockExecTarget) func() {
		return func() {
			if active, err := r.StartTurn(context.Background(), tgt, req, harness.Callbacks{}); err == nil {
				_, _ = active.Wait()
			}
		}
	}
	codex, openCode := harness.NewCodexRunner(nil), harness.NewOpenCodeRunner(nil)
	wantLogged(t, logOf(start(codex, agent("turn/start", false))), "codex exec: turn/start: refused, code -32602")
	wantLogged(t, logOf(start(codex, agent("thread/resume", true))), "codex exec: thread/resume: closed")
	wantLogged(t, logOf(start(codex, agent("thread/resume", false))), "a new codex thread: thread/resume: refused, code -32602")
	wantLogged(t, logOf(start(openCode, agent("initialize", true))), "opencode run: initialize: closed")
	wantLogged(t, logOf(func() {
		_, _ = harness.AskCodexSideQuestion(context.Background(), agent("thread/fork", false), req, "PRIVATE question")
	}), "side question", "thread/fork: refused, code -32602")
	req.ProviderSessionID = "" // a new session
	wantLogged(t, logOf(start(openCode, agent("session/new", false))), "opencode run: session/new: refused, code -32602")
}

// TON-435: the resume of a long session used up the time of the step after it. The turn ran in the
// fallback, and the log blamed thread/start.
func TestCodexSlowResume(t *testing.T) {
	run := func(resumeTakes, resumeLimit time.Duration) (started []string, logged string) {
		var mu sync.Mutex
		mock := &mockExecTarget{handler: func(_ context.Context, req target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			var out sync.Mutex
			send := func(v map[string]any) {
				out.Lock()
				defer out.Unlock()
				writeJSON(stdout, v)
			}
			var late sync.WaitGroup
			defer late.Wait()
			mu.Lock()
			started = append(started, req.Args[0])
			mu.Unlock()
			sc := bufio.NewScanner(stdin)
			for sc.Scan() {
				var m struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if json.Unmarshal(sc.Bytes(), &m) != nil || len(m.ID) == 0 {
					continue
				}
				mu.Lock()
				started = append(started, m.Method)
				mu.Unlock()
				thread := map[string]any{"thread": map[string]any{"id": "s"}, "turn": map[string]any{"id": "t"}}
				if m.Method == "thread/resume" {
					late.Add(1)
					go func(id json.RawMessage) {
						defer late.Done()
						time.Sleep(resumeTakes)
						send(map[string]any{"jsonrpc": "2.0", "id": id, "result": thread})
					}(m.ID)
					continue
				}
				if m.Method == "thread/start" {
					thread["thread"] = map[string]any{"id": "new"}
				}
				send(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": thread})
				if m.Method == "turn/start" {
					send(map[string]any{"jsonrpc": "2.0", "method": "turn/completed", "params": map[string]any{"turn": map[string]any{"id": "t", "status": "completed"}}})
				}
			}
			return nil
		}}
		r := harness.NewCodexRunner(nil)
		harness.SetCodexLimitsForTest(r, resumeLimit, 2*time.Second)
		logged = logOf(func() {
			active, err := r.StartTurn(context.Background(), mock, harness.TurnRequest{ThreadID: "thread-1", TurnID: "turn-1", Prompt: "PRIVATE words", ProviderSessionID: "s"}, harness.Callbacks{})
			if err != nil {
				t.Fatal(err)
			}
			_, _ = active.Wait()
		})
		mu.Lock()
		defer mu.Unlock()
		return started, logged
	}

	// Longer than the other steps may take, within its own limit.
	if started, logged := run(2500*time.Millisecond, 20*time.Second); slices.Contains(started, "exec") || slices.Contains(started, "thread/start") || logged != "" {
		t.Errorf("a slow resume: %v, log %q", started, logged)
	}
	// Over its limit: the fallback goes on with the same session, and the log names the resume.
	started, logged := run(time.Second, 100*time.Millisecond)
	if !slices.Contains(started, "exec") || slices.Contains(started, "thread/start") {
		t.Errorf("a resume over its limit: %v", started)
	}
	wantLogged(t, logged, "codex exec", "thread/resume: timeout")
}
