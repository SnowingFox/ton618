package harness_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// lossyTarget loses its connection at the start whose arguments contain at.
type lossyTarget struct {
	*mockExecTarget
	at   string
	lost error
}

func (l lossyTarget) ExecStream(ctx context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	if slices.Contains(req.Args, l.at) {
		l.mu.Lock()
		l.requests = append(l.requests, req)
		l.mu.Unlock()
		return nil, l.lost
	}
	return l.mockExecTarget.ExecStream(ctx, req)
}

// A start whose answer got lost (TON-518). Whoever started the turn may try again only when the agent can't have its
// prompt, and no agent is started a second time here.
func TestALostStartSaysWhetherTheAgentMayHaveBegun(t *testing.T) {
	refuses := func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error { // so the fallback runs
		sc := bufio.NewScanner(stdin)
		for sc.Scan() {
			var m struct {
				ID json.RawMessage `json:"id"`
			}
			if json.Unmarshal(sc.Bytes(), &m) == nil && len(m.ID) > 0 {
				writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -1, "message": "no"}})
			}
		}
		return nil
	}
	long := strings.Repeat("word ", 40<<10)
	for _, tc := range []struct {
		name   string
		runner harness.Runner
		at     string
		prompt string
		lost   error
		begun  bool
		starts int
	}{
		{"Claude", harness.NewClaudeRunner(nil), "-p", "hi", target.ErrConnectionLost, false, 1},
		{"Codex", harness.NewCodexRunner(nil), "app-server", "hi", target.ErrConnectionLost, false, 1},
		{"Codex fallback", harness.NewCodexRunner(nil), "exec", "hi", target.ErrConnectionLost, true, 2},
		{"Codex fallback, never sent", harness.NewCodexRunner(nil), "exec", "hi", target.ErrNeverSent, false, 2},
		{"Codex fallback, prompt follows", harness.NewCodexRunner(nil), "exec", long, target.ErrConnectionLost, false, 2},
		{"OpenCode", harness.NewOpenCodeRunner(nil), "acp", "hi", target.ErrConnectionLost, false, 1},
		{"OpenCode fallback", harness.NewOpenCodeRunner(nil), "run", "hi", target.ErrConnectionLost, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tgt := lossyTarget{&mockExecTarget{handler: refuses}, tc.at, fmt.Errorf("start: %w", tc.lost)}
			_, err := tc.runner.StartTurn(context.Background(), tgt, harness.TurnRequest{Prompt: tc.prompt}, harness.Callbacks{})
			if !errors.Is(err, target.ErrConnectionLost) || errors.Is(err, harness.ErrMayHaveBegun) != tc.begun || len(tgt.requests) != tc.starts {
				t.Fatalf("%d starts, want %d; may have begun: %v, want %v: %v", len(tgt.requests), tc.starts, errors.Is(err, harness.ErrMayHaveBegun), tc.begun, err)
			}
		})
	}
}

// Codex got the prompt and doesn't answer. The fallback would run it a second time.
func TestCodexPromptWithoutAnAnswerIsNotRunAgain(t *testing.T) {
	tgt := &mockExecTarget{handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
		sc := bufio.NewScanner(stdin)
		for sc.Scan() {
			var m struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			if json.Unmarshal(sc.Bytes(), &m) == nil && len(m.ID) > 0 && m.Method != "turn/start" {
				writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{"thread": map[string]any{"id": "s"}}})
			}
		}
		return nil
	}}
	r := harness.NewCodexRunner(nil)
	harness.SetCodexLimitsForTest(r, time.Second, 300*time.Millisecond)
	_, err := r.StartTurn(context.Background(), tgt, harness.TurnRequest{Prompt: "hi"}, harness.Callbacks{})
	if !errors.Is(err, harness.ErrMayHaveBegun) || len(tgt.requests) != 1 {
		t.Fatalf("%d starts, %v", len(tgt.requests), err)
	}
}

// awayTarget starts nothing until its computer is back, or ctx ends.
type awayTarget struct{ *mockExecTarget }

func (awayTarget) ExecStream(ctx context.Context, _ target.ExecRequest) (*target.StreamProcess, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

// Stop ends a start that waits for its computer, with every agent.
func TestStopEndsAStartThatWaits(t *testing.T) {
	for name, r := range map[string]harness.Runner{"Claude": harness.NewClaudeRunner(nil), "Codex": harness.NewCodexRunner(nil), "OpenCode": harness.NewOpenCodeRunner(nil)} {
		t.Run(name, func(t *testing.T) {
			ctx, stop := context.WithCancel(context.Background())
			ended := make(chan error, 1)
			go func() {
				_, err := r.StartTurn(ctx, awayTarget{&mockExecTarget{}}, harness.TurnRequest{Prompt: "hi"}, harness.Callbacks{})
				ended <- err
			}()
			stop()
			select {
			case err := <-ended:
				if err == nil {
					t.Fatal("the agent started after Stop")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("the start still waits after Stop")
			}
		})
	}
}

// losingTarget loses the computer when its process ends.
type losingTarget struct{ *mockExecTarget }

func (l losingTarget) ExecStream(ctx context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	proc, err := l.mockExecTarget.ExecStream(ctx, req)
	proc.Lost = func() bool { return true }
	return proc, err
}

// The computer is lost while Codex starts. With the prompt on its way the turn is not run again, before it is.
func TestCodexLosesItsComputerWhileStarting(t *testing.T) {
	for at, begun := range map[string]bool{"initialize": false, "thread/start": false, "turn/start": true} {
		t.Run(at, func(t *testing.T) {
			tgt := losingTarget{&mockExecTarget{handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
				sc := bufio.NewScanner(stdin)
				for sc.Scan() {
					var m struct {
						ID     json.RawMessage `json:"id"`
						Method string          `json:"method"`
					}
					if json.Unmarshal(sc.Bytes(), &m) != nil || len(m.ID) == 0 {
						continue
					}
					if m.Method == at {
						return nil
					}
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{"thread": map[string]any{"id": "s"}}})
				}
				return nil
			}}}
			_, err := harness.NewCodexRunner(nil).StartTurn(context.Background(), tgt, harness.TurnRequest{Prompt: "hi"}, harness.Callbacks{})
			if !errors.Is(err, target.ErrConnectionLost) || errors.Is(err, harness.ErrMayHaveBegun) != begun || len(tgt.requests) != 1 {
				t.Fatalf("%d starts, may have begun %v, want %v: %v", len(tgt.requests), errors.Is(err, harness.ErrMayHaveBegun), begun, err)
			}
		})
	}
}
