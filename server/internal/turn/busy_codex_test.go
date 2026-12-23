package turn_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// agentTarget runs serve as the agent program: lines in, lines out.
type agentTarget struct {
	stubTarget
	serve func(ctx context.Context, in *bufio.Scanner, send func(v map[string]any))
}

func (a *agentTarget) ExecStream(ctx context.Context, _ target.ExecRequest) (*target.StreamProcess, error) {
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	var mu sync.Mutex
	send := func(v map[string]any) {
		mu.Lock()
		defer mu.Unlock()
		b, _ := json.Marshal(v)
		_, _ = outW.Write(append(b, '\n'))
	}
	stop := func() error { cancel(); _ = inR.Close(); _ = outW.Close(); _ = errW.Close(); return nil }
	go func() {
		defer close(done)
		defer func() { _ = stop() }()
		in := bufio.NewScanner(inR)
		in.Buffer(nil, 1<<22)
		a.serve(ctx, in, send)
	}()
	return target.NewStreamProcess(outR, errR, inW, func() error { <-done; return nil }, stop), nil
}

// workingCodex is a Codex in the middle of a long, quiet command. steer is its answer to a message then:
// "" takes it.
type workingCodex struct {
	steer    string
	mu       sync.Mutex
	prompts  []string
	steered  []string
	complete func()
	working  chan struct{}
}

func (w *workingCodex) serve(_ context.Context, in *bufio.Scanner, send func(v map[string]any)) {
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Input []struct {
					Text string `json:"text"`
				} `json:"input"`
			} `json:"params"`
		}
		if json.Unmarshal(in.Bytes(), &m) != nil || len(m.ID) == 0 {
			continue
		}
		note := func(method string, params map[string]any) {
			send(map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
		}
		answer := map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{"thread": map[string]any{"id": "s"}, "turn": map[string]any{"id": "ct"}}}
		switch m.Method {
		case "turn/start":
			send(answer)
			note("item/started", map[string]any{"item": map[string]any{"id": "c", "type": "commandExecution", "command": "sleep 600"}})
			w.mu.Lock()
			w.prompts = append(w.prompts, m.Params.Input[0].Text)
			w.complete = func() { note("turn/completed", map[string]any{"status": "completed"}) }
			w.mu.Unlock()
			w.working <- struct{}{}
			continue
		case "turn/steer":
			if w.steer != "" {
				delete(answer, "result")
				answer["error"] = map[string]any{"code": -32600, "message": w.steer}
				break
			}
			w.mu.Lock()
			w.steered = append(w.steered, m.Params.Input[0].Text)
			w.mu.Unlock()
		}
		send(answer)
	}
}

func (w *workingCodex) end() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.complete()
}

func (w *workingCodex) wait(t *testing.T) {
	t.Helper()
	select {
	case <-w.working:
	case <-time.After(5 * time.Second):
		t.Fatal("codex got no turn")
	}
}

// The real Codex runner: a message in the middle of a tool call joins the turn. During a review, and right at
// the end of a turn, Codex says no; then the message is the next turn.
func TestMessageToAWorkingCodex(t *testing.T) {
	for name, tc := range map[string]struct {
		refusal string
		ending  bool // the turn ends while the message is on its way
	}{
		"mid tool call":                  {},
		"review with a long command":     {refusal: "cannot steer a review turn"},
		"turn over, but not yet said so": {refusal: "no active turn to steer"},
		"right at the end":               {refusal: "no active turn to steer", ending: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			codex := &workingCodex{steer: tc.refusal, working: make(chan struct{}, 4)}
			base := newMemStore()
			base.threads[busyThread] = protocol.Thread{ID: busyThread, WorkspaceID: "default", Title: "busy", TargetID: "local-target", Cwd: "/repo",
				Harness: protocol.HarnessCodex, ModelKey: "gpt-5", Status: protocol.ThreadStatusIdle}
			store := &queueMemStore{memStore: base}
			reg := harness.NewRegistry(nil)
			coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &agentTarget{serve: codex.serve}}}, reg, nil, nil)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if _, err := coord.SendOrSteer(ctx, busyThread, turn.StartTurnInput{Message: "go"}); err != nil {
				t.Fatal(err)
			}
			codex.wait(t)
			if tc.ending {
				time.AfterFunc(200*time.Millisecond, codex.end)
			}
			res, err := coord.SendOrSteer(ctx, busyThread, turn.StartTurnInput{Message: "one more thing"})
			if err != nil {
				t.Fatalf("send = %v", err)
			}
			if tc.refusal == "" {
				if res.Steer == nil || len(codex.steered) != 1 || codex.steered[0] != "one more thing" {
					t.Fatalf("send = %+v, codex got %q, want a steer", res, codex.steered)
				}
				codex.end()
			} else {
				if !tc.ending {
					if res.Queued == nil {
						t.Fatalf("send = %+v, want it queued", res)
					}
					codex.end()
				} else if res.Turn == nil {
					t.Fatalf("send = %+v, want a new turn", res)
				}
				codex.wait(t)
				codex.mu.Lock()
				if n := len(codex.prompts); n != 2 || !strings.Contains(codex.prompts[1], "one more thing") {
					t.Errorf("codex got %q", codex.prompts)
				}
				codex.mu.Unlock()
				codex.end()
			}
			if err := coord.WaitThreadIdle(ctx, busyThread); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// Two Claude programs count their requests on their own, so both can ask with the same id at once. Each
// answer must reach the question it was given to (found by TH-2784 in the review of #367).
func TestTwoClaudesAskWithTheSameRequestID(t *testing.T) {
	type reply struct{ thread, answer, requestID string }
	replies := make(chan reply, 2)
	asks := func(ctx context.Context, in *bufio.Scanner, send func(v map[string]any)) {
		thread := ""
		for in.Scan() {
			var m map[string]any
			if json.Unmarshal(in.Bytes(), &m) != nil {
				continue
			}
			switch m["type"] {
			case "control_request":
				send(map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": m["request_id"], "response": map[string]any{}}})
			case "user":
				for _, th := range []string{"th-one", "th-two"} {
					if strings.Contains(in.Text(), "I am "+th) {
						thread = th
					}
				}
				send(map[string]any{"type": "control_request", "request_id": "same", "request": map[string]any{"subtype": "can_use_tool", "tool_name": "AskUserQuestion", "tool_use_id": "toolu_" + thread,
					"input": map[string]any{"questions": []any{map[string]any{"question": "Which?", "header": "Pick", "options": []any{map[string]any{"label": "a"}, map[string]any{"label": "b"}}}}}}})
			case "control_response":
				outer, _ := m["response"].(map[string]any)
				inner, _ := outer["response"].(map[string]any)
				updated, _ := inner["updatedInput"].(map[string]any)
				answers, _ := updated["answers"].(map[string]any)
				got, _ := answers["Which?"].(string)
				id, _ := outer["request_id"].(string)
				replies <- reply{thread, got, id}
				send(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": "ok"})
				return
			}
		}
	}
	store := newMemStore()
	for _, id := range []string{"th-one", "th-two"} {
		store.threads[id] = protocol.Thread{ID: id, WorkspaceID: "default", Title: id, TargetID: "local-target", Cwd: "/repo",
			Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", Status: protocol.ThreadStatusIdle}
	}
	coord := turn.NewCoordinator(store, stubNodeResolver{rt: &stubNodeRuntime{tgt: &agentTarget{serve: asks}}}, harness.NewRegistry(nil), nil, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	question := func(thread string) string {
		for ; ctx.Err() == nil; time.Sleep(10 * time.Millisecond) {
			blocks, _ := store.ListBlocks(ctx, thread)
			for _, b := range blocks {
				if b.Kind == protocol.BlockKindQuestion && b.Status == string(protocol.QuestionPending) {
					return b.QuestionID
				}
			}
		}
		t.Fatalf("%s has no question", thread)
		return ""
	}
	ids := map[string]string{}
	for _, id := range []string{"th-one", "th-two"} {
		if _, err := coord.SendOrSteer(ctx, id, turn.StartTurnInput{Message: "I am " + id}); err != nil {
			t.Fatal(err)
		}
		ids[id] = question(id)
	}
	for thread, answer := range map[string]string{"th-one": "a", "th-two": "b"} {
		if err := coord.AnswerQuestion(ctx, thread, ids[thread], protocol.QuestionAnswers{"Pick": []string{answer}}, false); err != nil {
			t.Errorf("answer in %s: %v", thread, err)
		}
	}
	for range 2 {
		select {
		case r := <-replies:
			if want := map[string]string{"th-one": "a", "th-two": "b"}[r.thread]; r.answer != want || r.requestID != "same" {
				t.Errorf("claude of %s got %q for request %q, want %q", r.thread, r.answer, r.requestID, want)
			}
		case <-ctx.Done():
			t.Fatal("a claude got no answer")
		}
	}
	_ = coord.WaitAllIdle(ctx)
}
