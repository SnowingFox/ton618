package harness_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// TON-435: the ChatGPT app had opened TH-2784's session, and Codex lets only one program write to it. The
// turn began a new session with a summary, which took 8 minutes to write.
func TestCodexSessionOpenInAnotherProgram(t *testing.T) {
	const openElsewhere = "thread s already has an active writer"
	for name, tc := range map[string]struct {
		resumeError string
		forkFails   bool
		methods     []string
		session     string
		carried     bool // the prompt got the conversation as text
		used        int64
	}{
		"goes on in a fork":      {openElsewhere, false, []string{"thread/resume", "thread/fork", "turn/start"}, "forked", false, 1000},
		"no fork either":         {openElsewhere, true, []string{"thread/resume", "thread/fork", "thread/start", "turn/start"}, "new", true, 700_001_000},
		"the session is gone":    {"no rollout found for thread id s", false, []string{"thread/resume", "thread/start", "turn/start"}, "new", true, 700_001_000},
		"another refused resume": {"Cannot change this thread's model provider", false, []string{"thread/resume", "thread/start", "turn/start"}, "new", true, 700_001_000},
	} {
		t.Run(name, func(t *testing.T) {
			var mu sync.Mutex
			var methods []string
			var prompt string
			mock := &mockExecTarget{handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
				session := ""
				sc := bufio.NewScanner(stdin)
				for sc.Scan() {
					var m struct {
						ID     json.RawMessage `json:"id"`
						Method string          `json:"method"`
						Params struct {
							ThreadID     string `json:"threadId"`
							ExcludeTurns bool   `json:"excludeTurns"`
							Input        []struct {
								Text string `json:"text"`
							} `json:"input"`
						} `json:"params"`
					}
					if json.Unmarshal(sc.Bytes(), &m) != nil || len(m.ID) == 0 {
						continue
					}
					if m.Method != "initialize" {
						mu.Lock()
						methods = append(methods, m.Method)
						mu.Unlock()
					}
					refuse := func(text string) {
						writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32600, "message": text}})
					}
					switch m.Method {
					case "thread/resume":
						refuse(tc.resumeError)
						continue
					case "thread/fork":
						if tc.forkFails || m.Params.ThreadID != "s" || !m.Params.ExcludeTurns {
							refuse("no fork")
							continue
						}
						session = "forked"
					case "thread/start":
						session = "new"
					case "turn/start":
						mu.Lock()
						prompt = m.Params.Input[0].Text
						mu.Unlock()
					}
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{"thread": map[string]any{"id": session}, "turn": map[string]any{"id": "t"}}})
					if m.Method == "turn/start" {
						// A fork takes over the running total of its session.
						writeJSON(stdout, codexEvent("thread/tokenUsage/updated", session, map[string]any{"turnId": "t", "tokenUsage": map[string]any{
							"total": codexTok(700_001_000, 0, 10, 0), "last": codexTok(1000, 0, 10, 0), "modelContextWindow": 900_000_000}}))
						writeJSON(stdout, codexEvent("turn/completed", session, map[string]any{"turn": map[string]any{"id": "t", "status": "completed"}}))
					}
				}
				return nil
			}}
			var used int64
			var out *harness.TurnOutcome
			logged := logOf(func() {
				active, err := harness.NewCodexRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
					ThreadID: "thread-1", TurnID: "turn-1", Prompt: "go on", ProviderSessionID: "s", ResumeFallback: func() string { return "SUMMARY" },
				}, harness.Callbacks{OnEvent: func(ev protocol.StreamEvent) {
					if ev.Type == "turn_usage" {
						used = ev.Usage.InputTokens
					}
				}})
				if err != nil {
					t.Fatal(err)
				}
				out, _ = active.Wait()
			})
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(methods, tc.methods) {
				t.Errorf("asked %v, want %v", methods, tc.methods)
			}
			if out.SessionID != tc.session || out.SessionFallback != tc.carried || strings.Contains(prompt, "SUMMARY") != tc.carried {
				t.Errorf("session %q, fallback %v, prompt %q", out.SessionID, out.SessionFallback, prompt)
			}
			if used != tc.used {
				t.Errorf("the turn used %d, want %d", used, tc.used)
			}
			wantLogged(t, logged, "thread/resume: refused, code -32600")
		})
	}
}
