package harness_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// runCodexTokenUsage runs one Codex app-server turn that emits the given tokenUsage payloads
// and returns the turn_usage events.
func runCodexTokenUsage(t *testing.T, req harness.TurnRequest, usages ...map[string]any) []protocol.StreamEvent {
	t.Helper()
	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			for sc.Scan() {
				var msg struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if json.Unmarshal(sc.Bytes(), &msg) != nil {
					continue
				}
				switch msg.Method {
				case "initialize":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
				case "thread/start", "thread/resume":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"thread": map[string]any{"id": "codex-thr"}}})
				case "turn/start":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"turn": map[string]any{"id": "ct-1"}}})
					for _, u := range usages {
						writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "method": "thread/tokenUsage/updated", "params": map[string]any{"tokenUsage": u}})
					}
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "method": "turn/completed", "params": map[string]any{"status": "completed"}})
					return nil
				}
			}
			return nil
		},
	}
	var mu sync.Mutex
	var evs []protocol.StreamEvent
	if req.TurnID == "" {
		req.TurnID = "turn-cx"
	}
	req.Prompt = "go"
	active, err := harness.NewCodexRunner(nil).StartTurn(context.Background(), mock, req, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			if ev.Type == "turn_usage" {
				mu.Lock()
				evs = append(evs, ev)
				mu.Unlock()
			}
		},
	})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	_, _ = active.Wait()
	mu.Lock()
	defer mu.Unlock()
	return append([]protocol.StreamEvent(nil), evs...)
}

func codexTok(in, cached, out, reasoning int64) map[string]any {
	return map[string]any{"inputTokens": in, "cachedInputTokens": cached, "outputTokens": out,
		"reasoningOutputTokens": reasoning, "totalTokens": in + out}
}

func wantCodexUsage(t *testing.T, u *protocol.TurnUsage, in, cached, out, reasoning, total int64) {
	t.Helper()
	if u == nil {
		t.Fatal("no usage")
	}
	if u.InputTokens != in || u.CacheReadTokens != cached || u.OutputTokens != out || u.ReasoningTokens != reasoning || u.TotalTokens != total {
		t.Fatalf("usage = in %d cached %d out %d reasoning %d total %d, want in %d cached %d out %d reasoning %d total %d",
			u.InputTokens, u.CacheReadTokens, u.OutputTokens, u.ReasoningTokens, u.TotalTokens, in, cached, out, reasoning, total)
	}
}

func TestCodexTokenUsagePerTurn(t *testing.T) {
	base := &protocol.UsageSnapshot{SessionID: "codex-thr", Models: map[string]protocol.UsageCounters{
		harness.UsageTotalKey: {Input: 10000, CacheRead: 8000, Output: 500, Reasoning: 200},
	}}
	cases := []struct {
		name                                 string
		req                                  harness.TurnRequest
		total, last                          map[string]any
		in, cached, out, reasoning, totalTok int64
	}{
		{
			// OpenAI input includes cached tokens: not counted twice, reasoning not added to total.
			name:  "first turn: cached split out of input, total is input + output",
			req:   harness.TurnRequest{},
			total: codexTok(10000, 8000, 500, 200), last: codexTok(6000, 5000, 300, 100),
			in: 2000, cached: 8000, out: 500, reasoning: 200, totalTok: 10500,
		},
		{
			name:  "resumed thread: total minus baseline",
			req:   harness.TurnRequest{ProviderSessionID: "codex-thr", UsageBaseline: base},
			total: codexTok(17000, 14000, 900, 260), last: codexTok(7000, 6000, 400, 60),
			in: 1000, cached: 6000, out: 400, reasoning: 60, totalTok: 7400,
		},
		{
			name:  "fresh counters below a stale baseline: total",
			req:   harness.TurnRequest{ProviderSessionID: "codex-thr", UsageBaseline: base},
			total: codexTok(7000, 6000, 400, 60), last: codexTok(7000, 6000, 400, 60),
			in: 1000, cached: 6000, out: 400, reasoning: 60, totalTok: 7400,
		},
		{
			name:  "stored total is ahead of Codex's: only this turn's request",
			req:   harness.TurnRequest{ProviderSessionID: "codex-thr", UsageBaseline: base},
			total: codexTok(12000, 9000, 600, 210), last: codexTok(7000, 6000, 400, 60),
			in: 1000, cached: 6000, out: 400, reasoning: 60, totalTok: 7400,
		},
		{
			name:  "resumed thread without a baseline: only this turn's request",
			req:   harness.TurnRequest{ProviderSessionID: "codex-thr"},
			total: codexTok(17000, 14000, 900, 260), last: codexTok(7000, 6000, 400, 60),
			in: 1000, cached: 6000, out: 400, reasoning: 60, totalTok: 7400,
		},
		{
			name:  "a thread this turn started: total, whatever is stored for another one",
			req:   harness.TurnRequest{UsageBaseline: &protocol.UsageSnapshot{SessionID: "other", Models: base.Models}},
			total: codexTok(17000, 14000, 900, 260), last: codexTok(7000, 6000, 400, 60),
			in: 3000, cached: 14000, out: 900, reasoning: 260, totalTok: 17900,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			evs := runCodexTokenUsage(t, tc.req, map[string]any{"total": tc.total, "last": tc.last, "modelContextWindow": 100000})
			if len(evs) != 1 {
				t.Fatalf("want 1 turn_usage, got %d", len(evs))
			}
			wantCodexUsage(t, evs[0].Usage, tc.in, tc.cached, tc.out, tc.reasoning, tc.totalTok)
			s := evs[0].UsageSnapshot
			if s == nil || s.SessionID != "codex-thr" || s.Models[harness.UsageTotalKey].Input == 0 {
				t.Fatalf("snapshot = %+v", s)
			}
			// Context % from the last request's prompt (input already includes cached input).
			wantPct := float64(tc.last["inputTokens"].(int64)) / 1000
			if p := evs[0].Usage.ContextUsedPercent; p == nil || *p != wantPct {
				t.Fatalf("context %% = %v, want %v", p, wantPct)
			}
		})
	}
}

// Several updates in one turn measure against the same turn-start baseline.
func TestCodexTokenUsageMultipleUpdates(t *testing.T) {
	base := &protocol.UsageSnapshot{SessionID: "codex-thr", Models: map[string]protocol.UsageCounters{
		harness.UsageTotalKey: {Input: 10000, CacheRead: 8000, Output: 500},
	}}
	evs := runCodexTokenUsage(t, harness.TurnRequest{ProviderSessionID: "codex-thr", UsageBaseline: base},
		map[string]any{"total": codexTok(13000, 10000, 600, 0), "last": codexTok(3000, 2000, 100, 0)},
		map[string]any{"total": codexTok(17000, 13000, 800, 0), "last": codexTok(4000, 3000, 200, 0)},
	)
	if len(evs) != 2 {
		t.Fatalf("want 2 turn_usage, got %d", len(evs))
	}
	wantCodexUsage(t, evs[0].Usage, 1000, 2000, 100, 0, 3100)
	wantCodexUsage(t, evs[1].Usage, 2000, 5000, 300, 0, 7300)
}

// codex exec --json: turn.completed usage is split (no double counting of cached input) and,
// for a Codex thread that this turn started, is the turn's.
func TestCodexExecUsageNoDoubleCount(t *testing.T) {
	mock := &mockExecTarget{
		handler: func(_ context.Context, req target.ExecRequest, _ io.Reader, stdout, _ io.Writer) error {
			if len(req.Args) > 0 && req.Args[0] == "app-server" {
				return errors.New("app-server unsupported")
			}
			writeJSON(stdout, map[string]any{"type": "thread.started", "thread_id": "exec-thr"})
			writeJSON(stdout, map[string]any{"type": "turn.completed", "usage": map[string]any{
				"input_tokens": 5000, "cached_input_tokens": 4000, "output_tokens": 300, "reasoning_output_tokens": 120}})
			return nil
		},
	}
	active, err := harness.NewCodexRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		TurnID: "turn-ex", Prompt: "go",
	}, harness.Callbacks{})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	out, _ := active.Wait()
	wantCodexUsage(t, out.Usage, 1000, 4000, 300, 120, 5300)
}

// opencode run --format json: each step_finish is one step; the turn's usage is their sum.
func TestOpenCodeStepFinishAccumulates(t *testing.T) {
	mock := &mockExecTarget{
		handler: func(_ context.Context, req target.ExecRequest, _ io.Reader, stdout, _ io.Writer) error {
			if len(req.Args) > 0 && req.Args[0] == "acp" {
				return errors.New("acp not supported")
			}
			step := func(in, out, reasoning, read, write int64, cost float64) map[string]any {
				return map[string]any{"type": "step_finish", "sessionID": "oc-1", "part": map[string]any{"cost": cost,
					"tokens": map[string]any{"input": in, "output": out, "reasoning": reasoning, "cache": map[string]any{"read": read, "write": write}}}}
			}
			writeJSON(stdout, step(100, 20, 5, 1000, 50, 0.01))
			writeJSON(stdout, step(30, 40, 0, 1100, 0, 0.02))
			writeJSON(stdout, map[string]any{"type": "step_finish", "sessionID": "oc-1", "part": map[string]any{"cost": 0.005,
				"tokens": map[string]any{"input": 7, "output": 3}}})
			return nil
		},
	}
	var mu sync.Mutex
	var costs []float64
	active, err := harness.NewOpenCodeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		TurnID: "turn-oc", Prompt: "go", Model: "openai/gpt-test",
	}, harness.Callbacks{OnEvent: func(ev protocol.StreamEvent) {
		if ev.Type == "turn_usage" && ev.Usage != nil {
			mu.Lock()
			costs = append(costs, ev.Usage.CostUSD)
			mu.Unlock()
		}
	}})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	out, _ := active.Wait()
	u := out.Usage
	if u == nil || u.InputTokens != 137 || u.OutputTokens != 63 || u.ReasoningTokens != 5 ||
		u.CacheReadTokens != 2100 || u.CacheWriteTokens != 50 || u.TotalTokens != 137+63+5+2100+50 {
		t.Fatalf("accumulated usage = %+v", u)
	}
	if d := u.CostUSD - 0.035; d > 1e-12 || d < -1e-12 {
		t.Fatalf("cost = %v, want 0.035", u.CostUSD)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(costs) != 3 || costs[0] != 0.01 || costs[2] != u.CostUSD {
		t.Fatalf("each step_finish should emit the running sum, got %v", costs)
	}
}

// A subscription Codex route reports tokens but no cost; the turn usage is priced from the
// route's catalog list price instead of staying at $0.
func TestCodexTokenUsagePricedFromCatalog(t *testing.T) {
	in, out, cached := 8.0, 40.0, 0.4
	evs := runCodexTokenUsage(t,
		harness.TurnRequest{RouteMeta: harness.RouteMeta{Pricing: &protocol.ModelPricing{
			InputPer1M: &in, OutputPer1M: &out, CacheReadPer1M: &cached,
		}}},
		map[string]any{
			"total": codexTok(1000000, 800000, 100000, 20000),
			"last":  codexTok(1000000, 800000, 100000, 20000),
		})
	if len(evs) != 1 || evs[0].Usage == nil {
		t.Fatalf("want 1 turn_usage, got %+v", evs)
	}
	u := evs[0].Usage
	// input (non-cached) 200k * $8/M + cache read 800k * $0.40/M + output 100k * $40/M
	want := 200000.0*8/1e6 + 800000.0*0.4/1e6 + 100000.0*40/1e6
	if diff := u.CostUSD - want; diff > 1e-9 || diff < -1e-9 {
		t.Fatalf("cost = %v, want %v", u.CostUSD, want)
	}
}

// TON-159: a long Codex turn's counters are summed over every request (each re-reads the whole
// conversation), so they run many times past the window. The context reading is the latest
// request's prompt only, and cached input (already inside input) is not added on top.
func TestCodexContextFollowsLatestPromptNotTurnCounters(t *testing.T) {
	evs := runCodexTokenUsage(t, harness.TurnRequest{},
		map[string]any{"total": codexTok(240_000, 230_000, 300, 10), "last": codexTok(240_000, 230_000, 300, 10), "modelContextWindow": 258400},
		map[string]any{"total": codexTok(386_746, 376_000, 700, 30), "last": codexTok(146_746, 146_000, 400, 20), "modelContextWindow": 258400},
	)
	if len(evs) != 2 {
		t.Fatalf("want 2 turn_usage, got %d", len(evs))
	}
	u := evs[1].Usage
	// The billed counters stay the turn's sums, with cached input split out of input.
	wantCodexUsage(t, u, 386_746-376_000, 376_000, 700, 30, 386_746+700)
	if u.ContextUsedTokens == nil || *u.ContextUsedTokens != 146_746 {
		t.Fatalf("context tokens = %v, want 146746 (latest request's input, cached included once)", u.ContextUsedTokens)
	}
	if u.ContextUsedPercent == nil || *u.ContextUsedPercent != 56.79 {
		t.Fatalf("context %% = %v, want 56.79", u.ContextUsedPercent)
	}
	if u.ContextWindow == nil || *u.ContextWindow != 258400 {
		t.Fatalf("context window = %v", u.ContextWindow)
	}
	// The flat event fields carry the same reading (the normalizer persists either).
	if evs[1].ContextUsedTokens == nil || *evs[1].ContextUsedTokens != 146_746 {
		t.Fatalf("event context tokens = %v", evs[1].ContextUsedTokens)
	}
}

// TON-305(2a): opencode run --format json with cost=0 on all steps must apply catalog list
// pricing to steps 2..N too instead of skipping once step 1 sets CostUSD > 0.
func TestOpenCodeStepFinishRepricesSteps2ThroughN(t *testing.T) {
	inPrice, outPrice, cacheReadPrice, cacheWritePrice := 10.0, 30.0, 1.0, 12.5
	pricing := &protocol.ModelPricing{
		InputPer1M:      &inPrice,
		OutputPer1M:     &outPrice,
		CacheReadPer1M:  &cacheReadPrice,
		CacheWritePer1M: &cacheWritePrice,
	}
	step := func(in, out, read, write int64, cost float64) map[string]any {
		return map[string]any{
			"type": "step_finish", "sessionID": "oc-list-1",
			"part": map[string]any{
				"cost": cost,
				"tokens": map[string]any{
					"input": in, "output": out,
					"cache": map[string]any{"read": read, "write": write},
				},
			},
		}
	}

	t.Run("all steps cost=0", func(t *testing.T) {
		mock := &mockExecTarget{
			handler: func(_ context.Context, req target.ExecRequest, _ io.Reader, stdout, _ io.Writer) error {
				if len(req.Args) > 0 && req.Args[0] == "acp" {
					return errors.New("acp unsupported")
				}
				writeJSON(stdout, step(100_000, 10_000, 200_000, 50_000, 0))
				writeJSON(stdout, step(200_000, 20_000, 300_000, 0, 0))
				writeJSON(stdout, step(300_000, 30_000, 500_000, 50_000, 0))
				return nil
			},
		}
		var mu sync.Mutex
		var costs []float64
		active, err := harness.NewOpenCodeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
			TurnID: "turn-oc-price", Prompt: "go", Model: "openai/gpt-test",
			RouteMeta: harness.RouteMeta{Pricing: pricing},
		}, harness.Callbacks{OnEvent: func(ev protocol.StreamEvent) {
			if ev.Type == "turn_usage" && ev.Usage != nil {
				mu.Lock()
				costs = append(costs, ev.Usage.CostUSD)
				mu.Unlock()
			}
		}})
		if err != nil {
			t.Fatalf("StartTurn: %v", err)
		}
		out, _ := active.Wait()
		if out == nil || out.Usage == nil {
			t.Fatal("missing usage")
		}
		// Total: in=600k ($6.00), out=60k ($1.80), read=1M ($1.00), write=100k ($1.25) => $10.05
		wantTotal := 600_000.0*10/1e6 + 60_000.0*30/1e6 + 1_000_000.0*1/1e6 + 100_000.0*12.5/1e6
		if math.Abs(out.Usage.CostUSD-wantTotal) > 1e-9 {
			t.Fatalf("CostUSD = %.9f, want %.9f (steps 2..N must be priced)", out.Usage.CostUSD, wantTotal)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(costs) != 3 || !(costs[0] < costs[1] && costs[1] < costs[2]) {
			t.Fatalf("expected strictly increasing running costs across 3 steps, got %v", costs)
		}
	})

	t.Run("mixed reported cost and zero cost", func(t *testing.T) {
		mock := &mockExecTarget{
			handler: func(_ context.Context, req target.ExecRequest, _ io.Reader, stdout, _ io.Writer) error {
				if len(req.Args) > 0 && req.Args[0] == "acp" {
					return errors.New("acp unsupported")
				}
				writeJSON(stdout, step(100_000, 10_000, 0, 0, 0.25))
				writeJSON(stdout, step(200_000, 10_000, 0, 0, 0))
				return nil
			},
		}
		active, err := harness.NewOpenCodeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
			TurnID: "turn-oc-mixed", Prompt: "go", Model: "openai/gpt-test",
			RouteMeta: harness.RouteMeta{Pricing: pricing},
		}, harness.Callbacks{})
		if err != nil {
			t.Fatalf("StartTurn: %v", err)
		}
		out, _ := active.Wait()
		want := 0.25 + (200_000.0*10/1e6 + 10_000.0*30/1e6)
		if out == nil || out.Usage == nil || math.Abs(out.Usage.CostUSD-want) > 1e-9 {
			t.Fatalf("mixed CostUSD = %+v, want %.9f", out.Usage, want)
		}
	})
}

// TON-305(2b): openCodeACPTurn must accumulate usage across steers instead of overwriting
// promptRes (and dropping earlier prompt usage).
func TestOpenCodeACPTurnAccumulatesUsageAcrossSteers(t *testing.T) {
	inPrice, outPrice := 10.0, 30.0
	pricing := &protocol.ModelPricing{InputPer1M: &inPrice, OutputPer1M: &outPrice}

	prompt1Started := make(chan struct{})
	releasePrompt1 := make(chan struct{})

	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			promptCount := 0
			for sc.Scan() {
				var msg struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if json.Unmarshal(sc.Bytes(), &msg) != nil {
					continue
				}
				switch msg.Method {
				case "initialize":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"protocolVersion": 1}})
				case "session/new":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"sessionId": "oc-steer-1"}})
				case "session/set_config_option":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"ok": true}})
				case "session/prompt":
					promptCount++
					if promptCount == 1 {
						close(prompt1Started)
						<-releasePrompt1
						writeJSON(stdout, map[string]any{
							"jsonrpc": "2.0", "id": msg.ID,
							"result": map[string]any{
								"stopReason": "end_turn",
								"usage": map[string]any{
									"inputTokens":     1000,
									"outputTokens":    200,
									"cacheReadTokens": 500,
									"totalTokens":     1700,
								},
							},
						})
					} else {
						writeJSON(stdout, map[string]any{
							"jsonrpc": "2.0", "id": msg.ID,
							"result": map[string]any{
								"stopReason": "end_turn",
								"usage": map[string]any{
									"inputTokens":     400,
									"outputTokens":    100,
									"cacheReadTokens": 250,
									"totalTokens":     750,
								},
							},
						})
					}
				}
			}
			return nil
		},
	}

	var mu sync.Mutex
	var emitted []*protocol.TurnUsage
	active, err := harness.NewOpenCodeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		TurnID: "turn-oc-acp-steer", Prompt: "initial", Model: "openai/gpt-test",
		RouteMeta: harness.RouteMeta{Pricing: pricing},
	}, harness.Callbacks{OnEvent: func(ev protocol.StreamEvent) {
		if ev.Type == "turn_usage" && ev.Usage != nil {
			cp := *ev.Usage
			mu.Lock()
			emitted = append(emitted, &cp)
			mu.Unlock()
		}
	}})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}

	select {
	case <-prompt1Started:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for prompt 1")
	}

	st := active.(harness.SteerableTurn)
	if _, err := st.SteerWithOptions(context.Background(), harness.SteerInput{SteerID: "st-1", Text: "follow up"}); err != nil {
		close(releasePrompt1)
		t.Fatalf("SteerWithOptions: %v", err)
	}
	close(releasePrompt1)

	out, err := active.Wait()
	if err != nil || out == nil || out.Usage == nil {
		t.Fatalf("Wait: out=%+v err=%v", out, err)
	}
	u := out.Usage
	if u.InputTokens != 1400 || u.OutputTokens != 300 || u.CacheReadTokens != 750 || u.TotalTokens != 2450 {
		t.Fatalf("accumulated ACP usage = %+v, want in=1400 out=300 cacheRead=750 total=2450", u)
	}
	// List pricing: in 1400 * $10/M + cacheRead 750 * $1/M (default 0.1*in) + out 300 * $30/M
	wantCost := 1400.0*10/1e6 + 750.0*1/1e6 + 300.0*30/1e6
	if math.Abs(u.CostUSD-wantCost) > 1e-9 {
		t.Fatalf("accumulated ACP CostUSD = %.9f, want %.9f", u.CostUSD, wantCost)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(emitted) != 2 || emitted[0].TotalTokens != 1700 || emitted[1].TotalTokens != 2450 {
		t.Fatalf("expected 2 running turn_usage events (1700 then 2450), got %+v", emitted)
	}
}

// TON-305(2b): If a steer prompt fails in openCodeACPTurn after the initial prompt succeeded,
// the initial prompt's usage must still be preserved on TurnOutcome.
func TestOpenCodeACPTurnPreservesInitialUsageWhenSteerErrors(t *testing.T) {
	prompt1Started := make(chan struct{})
	releasePrompt1 := make(chan struct{})

	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			promptCount := 0
			for sc.Scan() {
				var msg struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if json.Unmarshal(sc.Bytes(), &msg) != nil {
					continue
				}
				switch msg.Method {
				case "initialize":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"protocolVersion": 1}})
				case "session/new":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"sessionId": "oc-steer-err"}})
				case "session/set_config_option":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"ok": true}})
				case "session/prompt":
					promptCount++
					if promptCount == 1 {
						close(prompt1Started)
						<-releasePrompt1
						writeJSON(stdout, map[string]any{
							"jsonrpc": "2.0", "id": msg.ID,
							"result": map[string]any{
								"stopReason": "end_turn",
								"usage":      map[string]any{"inputTokens": 900, "outputTokens": 150, "costUsd": 0.04},
							},
						})
					} else {
						writeJSON(stdout, map[string]any{
							"jsonrpc": "2.0", "id": msg.ID,
							"error": map[string]any{"code": -32000, "message": "upstream overloaded"},
						})
					}
				}
			}
			return nil
		},
	}

	active, err := harness.NewOpenCodeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		TurnID: "turn-oc-acp-steer-err", Prompt: "initial", Model: "openai/gpt-test",
	}, harness.Callbacks{})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	<-prompt1Started
	if _, err := active.(harness.SteerableTurn).SteerWithOptions(context.Background(), harness.SteerInput{SteerID: "st-err", Text: "follow up"}); err != nil {
		close(releasePrompt1)
		t.Fatalf("SteerWithOptions: %v", err)
	}
	close(releasePrompt1)

	out, err := active.Wait()
	if err != nil || out == nil {
		t.Fatalf("Wait: out=%+v err=%v", out, err)
	}
	if out.ErrorCode != "opencode_acp_error" || out.Usage == nil || out.Usage.InputTokens != 900 || out.Usage.OutputTokens != 150 || math.Abs(out.Usage.CostUSD-0.04) > 1e-9 {
		t.Fatalf("expected preserved prompt-1 usage on steer failure, got out=%+v usage=%+v", out, out.Usage)
	}
}

// TON-305(2c): codexAppServerTurn turn/completed fallback (when no thread/tokenUsage/updated
// arrived) must not double-count cached/reasoning tokens and must apply catalog list pricing.
func TestCodexAppServerTurnCompletedFallbackUsageAndPricing(t *testing.T) {
	inPrice, outPrice, cachedPrice := 8.0, 40.0, 0.4
	pricing := &protocol.ModelPricing{
		InputPer1M:     &inPrice,
		OutputPer1M:    &outPrice,
		CacheReadPer1M: &cachedPrice,
	}

	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			for sc.Scan() {
				var msg struct {
					ID     json.RawMessage `json:"id"`
					Method string          `json:"method"`
				}
				if json.Unmarshal(sc.Bytes(), &msg) != nil {
					continue
				}
				switch msg.Method {
				case "initialize":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})
				case "thread/start":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"thread": map[string]any{"id": "codex-fb"}}})
				case "turn/start":
					writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"turn": map[string]any{"id": "ct-fb"}}})
					// No thread/tokenUsage/updated — only turn/completed fallback usage (with totalTokens omitted).
					writeJSON(stdout, map[string]any{
						"jsonrpc": "2.0",
						"method":  "turn/completed",
						"params": map[string]any{
							"status": "completed",
							"usage": map[string]any{
								"inputTokens":           10000,
								"cachedInputTokens":     8000,
								"outputTokens":          500,
								"reasoningOutputTokens": 200,
							},
						},
					})
					return nil
				}
			}
			return nil
		},
	}

	var mu sync.Mutex
	var evs []protocol.StreamEvent
	active, err := harness.NewCodexRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		TurnID: "turn-cx-fb", Prompt: "go",
		RouteMeta: harness.RouteMeta{Pricing: pricing},
	}, harness.Callbacks{OnEvent: func(ev protocol.StreamEvent) {
		if ev.Type == "turn_usage" {
			mu.Lock()
			evs = append(evs, ev)
			mu.Unlock()
		}
	}})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	out, err := active.Wait()
	if err != nil || out == nil {
		t.Fatalf("Wait: out=%+v err=%v", out, err)
	}
	// Cached (8000) split out of input (10000 -> 2000 non-cached); reasoning (200) stays inside output (500);
	// total = 10000 + 500 = 10500 (not 18700).
	wantCodexUsage(t, out.Usage, 2000, 8000, 500, 200, 10500)
	wantCost := 2000.0*8/1e6 + 8000.0*0.4/1e6 + 500.0*40/1e6
	if math.Abs(out.Usage.CostUSD-wantCost) > 1e-9 {
		t.Fatalf("fallback CostUSD = %.9f, want %.9f", out.Usage.CostUSD, wantCost)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(evs) != 1 || evs[0].Usage == nil || math.Abs(evs[0].Usage.CostUSD-wantCost) > 1e-9 {
		t.Fatalf("emitted turn_usage = %+v, want CostUSD=%.9f", evs, wantCost)
	}
}
