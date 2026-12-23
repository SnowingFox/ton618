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

// A turn in the fallback takes no messages, so the log has to say that and why.
func TestCodexFallbackIsLogged(t *testing.T) {
	var logged bytes.Buffer
	before := log.Writer()
	log.SetOutput(&logged)
	defer log.SetOutput(before)
	codex := &longCodex{ignoresExclude: true}
	req := harness.TurnRequest{ThreadID: "thread-1", TurnID: "turn-1", Prompt: "go on", ProviderSessionID: "s"}
	active, err := harness.NewCodexRunner(nil).StartTurn(context.Background(), &mockExecTarget{handler: codex.serve}, req, harness.Callbacks{})
	if err != nil {
		t.Fatal(err)
	}
	if out, _ := active.Wait(); out.FinalText != "from exec" {
		t.Errorf("outcome %+v, want the fallback's reply", out)
	}
	for _, want := range []string{"thread-1", "turn-1", "codex exec", "thread/resume", "16 MB"} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("the log does not name %q: %s", want, logged.String())
		}
	}
}
