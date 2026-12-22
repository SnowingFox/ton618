package harness_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/target"
)

var steerMark = regexp.MustCompile(`STEER-\d+`)

// steeredAgent speaks both protocols. A codex turn ends by itself after a moment and refuses later
// steers, as the real one does; got lists the steers that reached a running turn.
type steeredAgent struct {
	mu     sync.Mutex
	active bool
	got    map[string]bool
}

func (a *steeredAgent) serve(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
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
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil || len(m.ID) == 0 {
			continue
		}
		mark := steerMark.FindString(sc.Text())
		result := map[string]any{"sessionId": "s", "thread": map[string]any{"id": "s"}, "turn": map[string]any{"id": "t"}}
		switch m.Method {
		case "session/prompt":
			if mark != "" {
				a.mu.Lock()
				a.got[mark] = true
				a.mu.Unlock()
			}
			time.Sleep(time.Millisecond)
			result = map[string]any{"stopReason": "end_turn"}
		case "turn/start":
			a.mu.Lock()
			a.active = true
			a.mu.Unlock()
			time.AfterFunc(3*time.Millisecond, func() {
				a.mu.Lock()
				a.active = false
				a.mu.Unlock()
				send(map[string]any{"method": "turn/completed", "params": map[string]any{"status": "completed"}})
			})
		case "turn/steer":
			a.mu.Lock()
			active := a.active
			if active {
				a.got[mark] = true
			}
			a.mu.Unlock()
			if !active {
				time.Sleep(5 * time.Millisecond) // the turn has ended on our side by now
				send(map[string]any{"id": m.ID, "error": map[string]any{"code": -32600, "message": "no active turn to steer"}})
				continue
			}
		}
		send(map[string]any{"id": m.ID, "result": result})
	}
	return nil
}

// Review of #341 (TON-388): messages keep coming while the turn ends. Each one either reaches the
// agent or is refused with ErrTurnClosing, which makes the coordinator start a new turn with it.
func TestSteersAtTheEndOfATurnAreSentOrRefused(t *testing.T) {
	for name, runner := range map[string]harness.Runner{"opencode": harness.NewOpenCodeRunner(nil), "codex": harness.NewCodexRunner(nil)} {
		t.Run(name, func(t *testing.T) {
			accepted, refused := 0, 0
			for range 25 {
				agent := &steeredAgent{got: map[string]bool{}}
				active, err := runner.StartTurn(context.Background(), &mockExecTarget{handler: agent.serve}, harness.TurnRequest{TurnID: "t", Prompt: "hi"}, harness.Callbacks{})
				if err != nil {
					t.Fatal(err)
				}
				var wg sync.WaitGroup
				var mu sync.Mutex
				taken := map[string]bool{}
				for i := range 12 {
					wg.Add(1)
					go func() {
						defer wg.Done()
						time.Sleep(time.Duration(i*i) * 200 * time.Microsecond) // ever wider gaps: some fall after the end
						mark := fmt.Sprintf("STEER-%d", i)
						_, err := active.(harness.SteerableTurn).SteerWithOptions(context.Background(), harness.SteerInput{Text: mark})
						if err != nil && !errors.Is(err, harness.ErrTurnClosing) {
							t.Errorf("%s: %v, want it taken or ErrTurnClosing", mark, err)
						}
						mu.Lock()
						taken[mark] = err == nil
						mu.Unlock()
					}()
				}
				wg.Wait()
				if out, _ := active.Wait(); out.ErrorMessage != "" {
					t.Fatalf("turn failed: %+v", out)
				}
				if active.(harness.InputStateReporter).AcceptsInput() {
					t.Error("a finished turn still accepts input")
				}
				for mark, ok := range taken {
					if ok != agent.got[mark] {
						t.Errorf("%s: accepted=%v, reached the agent=%v", mark, ok, agent.got[mark])
					}
					if ok {
						accepted++
					} else {
						refused++
					}
				}
			}
			if accepted == 0 || refused == 0 {
				t.Errorf("the test must see both sides: %d accepted, %d refused", accepted, refused)
			}
			t.Logf("%d accepted, %d refused", accepted, refused)
		})
	}
}
