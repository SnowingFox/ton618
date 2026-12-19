package harness_test

import (
	"bufio"
	"context"
	"io"
	"math"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// runClaudeReq streams frames through a real Claude turn started with req and returns the
// turn_usage events that came from result frames (they carry a cost).
func runClaudeReq(t *testing.T, req harness.TurnRequest, frames ...map[string]any) []protocol.StreamEvent {
	t.Helper()
	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			for i := 0; i < 2 && sc.Scan(); i++ {
			}
			for _, f := range frames {
				writeJSON(stdout, f)
			}
			return nil
		},
	}
	var mu sync.Mutex
	var events []protocol.StreamEvent
	if req.TurnID == "" {
		req.TurnID = "turn-u"
	}
	if req.Prompt == "" {
		req.Prompt = "go"
	}
	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, req, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			if ev.Type == "turn_usage" && ev.CostUSD != nil {
				mu.Lock()
				events = append(events, ev)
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
	return append([]protocol.StreamEvent(nil), events...)
}

type mu struct {
	in, out, cr, cw, cw5m, cw1h int64
	cost                        float64
	window                      int
}

func modelUsageJSON(m mu) map[string]any {
	v := map[string]any{
		"inputTokens":              m.in,
		"outputTokens":             m.out,
		"cacheReadInputTokens":     m.cr,
		"cacheCreationInputTokens": m.cw,
		"costUSD":                  m.cost,
		"contextWindow":            m.window,
	}
	if m.cw5m > 0 || m.cw1h > 0 {
		v["cacheCreationEphemeral5mInputTokens"] = m.cw5m
		v["cacheCreationEphemeral1hInputTokens"] = m.cw1h
	}
	return v
}

func resultFrame(session string, flat [4]int64, total float64, models map[string]mu) map[string]any {
	mus := map[string]any{}
	for k, m := range models {
		mus[k] = modelUsageJSON(m)
	}
	f := map[string]any{
		"type": "result", "subtype": "success", "is_error": false, "session_id": session,
		"usage": map[string]any{
			"input_tokens": flat[0], "output_tokens": flat[1],
			"cache_read_input_tokens": flat[2], "cache_creation_input_tokens": flat[3],
		},
		"total_cost_usd": total,
	}
	if len(mus) > 0 {
		f["modelUsage"] = mus
	}
	return f
}

func messageStart(in, cr, cw int64) map[string]any {
	return map[string]any{"type": "stream_event", "event": map[string]any{
		"type": "message_start",
		"message": map[string]any{"usage": map[string]any{
			"input_tokens": in, "output_tokens": 1, "cache_read_input_tokens": cr, "cache_creation_input_tokens": cw,
		}},
	}}
}

func snap(session string, models map[string]protocol.UsageCounters) *protocol.UsageSnapshot {
	return &protocol.UsageSnapshot{SessionID: session, Models: models}
}

func f64(v float64) *float64 { return &v }

const opus = "claude-opus-test"

func lastUsage(t *testing.T, evs []protocol.StreamEvent) *protocol.TurnUsage {
	t.Helper()
	if len(evs) == 0 || evs[len(evs)-1].Usage == nil {
		t.Fatalf("no result turn_usage emitted")
	}
	return evs[len(evs)-1].Usage
}

func wantTokens(t *testing.T, u *protocol.TurnUsage, in, out, cr, cw int64) {
	t.Helper()
	if u.InputTokens != in || u.OutputTokens != out || u.CacheReadTokens != cr || u.CacheWriteTokens != cw {
		t.Fatalf("tokens = in %d out %d cr %d cw %d, want in %d out %d cr %d cw %d",
			u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens, in, out, cr, cw)
	}
	if u.TotalTokens != in+out+cr+cw {
		t.Fatalf("total = %d, want %d", u.TotalTokens, in+out+cr+cw)
	}
}

func wantCost(t *testing.T, got, want float64) {
	t.Helper()
	if math.Abs(got-want) > 1e-9 {
		t.Fatalf("cost = %.9f, want %.9f", got, want)
	}
}

func TestClaudeResultUsagePerTurn(t *testing.T) {
	// Real CLI numbers: turn 2 of a process left modelUsage at {226,6,17360,17592,$.09246};
	// the resumed process then reported {230,9,34952,17606,$.09612} with flat {4,3,17592,14}.
	base := snap("sess-a", map[string]protocol.UsageCounters{
		opus: {Input: 226, Output: 6, CacheRead: 17360, CacheWrite: 17592, CostUSD: 0.09246},
	})

	cases := []struct {
		name     string
		req      harness.TurnRequest
		frame    map[string]any
		in       [4]int64
		cost     float64
		snapSess string
	}{
		{
			name:     "first turn without baseline reports the cumulative",
			req:      harness.TurnRequest{Model: opus},
			frame:    resultFrame("sess-a", [4]int64{222, 3, 0, 17360}, 0.08775, map[string]mu{opus: {222, 3, 0, 17360, 0, 0, 0.08775, 200000}}),
			in:       [4]int64{222, 3, 0, 17360},
			cost:     0.08775,
			snapSess: "sess-a",
		},
		{
			name:     "restored running total reports cumulative minus baseline",
			req:      harness.TurnRequest{Model: opus, ProviderSessionID: "sess-a", UsageBaseline: base},
			frame:    resultFrame("sess-a", [4]int64{4, 3, 17592, 14}, 0.09612, map[string]mu{opus: {230, 9, 34952, 17606, 0, 0, 0.09612, 200000}}),
			in:       [4]int64{4, 3, 17592, 14},
			cost:     0.09612 - 0.09246,
			snapSess: "sess-a",
		},
		{
			name: "fresh process with a stale baseline (counters below it) reports the cumulative",
			req:  harness.TurnRequest{Model: opus, ProviderSessionID: "sess-a", UsageBaseline: base},
			frame: resultFrame("sess-a", [4]int64{4, 3, 17592, 14}, 0.0106,
				map[string]mu{opus: {4, 3, 17592, 14, 0, 0, 0.0106, 200000}}),
			in:       [4]int64{4, 3, 17592, 14},
			cost:     0.0106,
			snapSess: "sess-a",
		},
		{
			name: "fresh process above a small baseline: delta below the flat usage picks the cumulative",
			req: harness.TurnRequest{Model: opus, ProviderSessionID: "sess-a", UsageBaseline: snap("sess-a", map[string]protocol.UsageCounters{
				opus: {Input: 2, Output: 1, CacheRead: 100, CacheWrite: 10, CostUSD: 0.001},
			})},
			frame: resultFrame("sess-a", [4]int64{4, 3, 17592, 14}, 0.0106,
				map[string]mu{opus: {4, 3, 17592, 14, 0, 0, 0.0106, 200000}}),
			in:       [4]int64{4, 3, 17592, 14},
			cost:     0.0106,
			snapSess: "sess-a",
		},
		{
			name: "different session id reports the cumulative",
			req:  harness.TurnRequest{Model: opus, UsageBaseline: base},
			frame: resultFrame("sess-b", [4]int64{4, 3, 17592, 14}, 0.09612,
				map[string]mu{opus: {230, 9, 34952, 17606, 0, 0, 0.09612, 200000}}),
			in:       [4]int64{230, 9, 34952, 17606},
			cost:     0.09612,
			snapSess: "sess-b",
		},
		{
			// A thread from before baselines existed resumes a long session: the running total
			// covers earlier turns, so only this turn's flat (main-agent) usage counts, priced at
			// the CLI's own rate for the main model scaled to this turn's share of its tokens.
			name: "resumed session without a baseline reports the flat usage",
			req:  harness.TurnRequest{Model: opus, ProviderSessionID: "sess-a"},
			frame: resultFrame("sess-a", [4]int64{4, 3, 17592, 14}, 0.09612,
				map[string]mu{opus: {230, 9, 34952, 17606, 0, 0, 0.09612, 200000}}),
			in:       [4]int64{4, 3, 17592, 14},
			cost:     0.09612 * float64(4+3+17592+14) / float64(230+9+34952+17606),
			snapSess: "sess-a",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			evs := runClaudeReq(t, tc.req, tc.frame)
			u := lastUsage(t, evs)
			wantTokens(t, u, tc.in[0], tc.in[1], tc.in[2], tc.in[3])
			wantCost(t, u.CostUSD, tc.cost)
			if *evs[len(evs)-1].CostUSD != u.CostUSD {
				t.Fatalf("event costUsd %v != usage cost %v", *evs[len(evs)-1].CostUSD, u.CostUSD)
			}
			s := evs[len(evs)-1].UsageSnapshot
			if s == nil || s.SessionID != tc.snapSess {
				t.Fatalf("snapshot = %+v, want session %q", s, tc.snapSess)
			}
			if got := s.Models[opus]; got.Input == 0 {
				t.Fatalf("snapshot missing cumulative main model counters: %+v", s.Models)
			}
		})
	}
}

// A foreground subagent on another model: flat usage excludes it, modelUsage includes it.
// Both models' deltas are summed; the subagent model is priced by its CLI cost delta.
func TestClaudeResultUsageIncludesSubagentModel(t *testing.T) {
	const haiku = "claude-haiku-test"
	base := snap("sess-a", map[string]protocol.UsageCounters{
		opus:  {Input: 100, Output: 10, CacheRead: 1000, CacheWrite: 500, CostUSD: 0.05},
		haiku: {Input: 50, Output: 5, CacheRead: 0, CacheWrite: 200, CostUSD: 0.001},
	})
	evs := runClaudeReq(t, harness.TurnRequest{Model: opus, ProviderSessionID: "sess-a", UsageBaseline: base},
		resultFrame("sess-a", [4]int64{20, 4, 900, 30}, 0.2, map[string]mu{
			opus:  {120, 14, 1900, 530, 0, 0, 0.06, 200000},
			haiku: {350, 25, 400, 1200, 0, 0, 0.004, 200000},
		}))
	u := lastUsage(t, evs)
	wantTokens(t, u, 20+300, 4+20, 900+400, 30+1000)
	wantCost(t, u.CostUSD, (0.06-0.05)+(0.004-0.001))
}

// The catalog price of the --model wins over the CLI's estimate (which prices unknown model ids
// at a default Claude rate); other models keep their CLI cost delta.
func TestClaudeResultUsageCatalogPricing(t *testing.T) {
	const sub = "claude-haiku-test"
	pricing := &protocol.ModelPricing{InputPer1M: f64(2), OutputPer1M: f64(10), CacheReadPer1M: f64(0.5), CacheWritePer1M: f64(3)}
	req := harness.TurnRequest{
		Model:     "gemini-test",
		RouteMeta: harness.RouteMeta{ProviderModelID: "gemini-test", Pricing: pricing},
	}
	evs := runClaudeReq(t, req, resultFrame("sess-g", [4]int64{1000, 200, 3000, 400}, 9.99, map[string]mu{
		"gemini-test": {1000, 200, 3000, 400, 0, 0, 9.0, 1000000},
		sub:           {10, 1, 0, 0, 0, 0, 0.002, 200000},
	}))
	u := lastUsage(t, evs)
	want := (1000*2+200*10+3000*0.5+400*3)/1e6 + 0.002
	wantCost(t, u.CostUSD, want)

	// No catalog price: the CLI's per-model cost.
	evs = runClaudeReq(t, harness.TurnRequest{Model: "gemini-test"}, resultFrame("sess-g", [4]int64{1000, 200, 3000, 400}, 9.99, map[string]mu{
		"gemini-test": {1000, 200, 3000, 400, 0, 0, 9.0, 1000000},
	}))
	wantCost(t, lastUsage(t, evs).CostUSD, 9.0)

	// Catalog price without cache prices: read 0.1× input, write 1.25× input.
	req.RouteMeta.Pricing = &protocol.ModelPricing{InputPer1M: f64(2), OutputPer1M: f64(10)}
	evs = runClaudeReq(t, req, resultFrame("sess-g", [4]int64{1000, 200, 3000, 400}, 9.99, map[string]mu{
		"gemini-test": {1000, 200, 3000, 400, 0, 0, 9.0, 1000000},
	}))
	wantCost(t, lastUsage(t, evs).CostUSD, (1000*2+200*10+3000*0.2+400*2.5)/1e6)
}

// 1-hour cache writes cost 2× input; the listed cache-write price is the 5-minute rate.
func TestClaudeResultUsageOneHourCacheWrites(t *testing.T) {
	pricing := &protocol.ModelPricing{InputPer1M: f64(5), OutputPer1M: f64(25), CacheReadPer1M: f64(0.5), CacheWritePer1M: f64(6.25)}
	evs := runClaudeReq(t, harness.TurnRequest{Model: opus, RouteMeta: harness.RouteMeta{Pricing: pricing}},
		resultFrame("sess-h", [4]int64{10, 100, 0, 3000}, 1, map[string]mu{
			opus: {10, 100, 0, 3000, 1000, 2000, 0.5, 200000},
		}))
	u := lastUsage(t, evs)
	wantTokens(t, u, 10, 100, 0, 3000)
	wantCost(t, u.CostUSD, (10*5+100*25+1000*6.25+2000*10)/1e6)

	// Split absent (gateway reports 0): every write at the 5-minute rate.
	evs = runClaudeReq(t, harness.TurnRequest{Model: opus, RouteMeta: harness.RouteMeta{Pricing: pricing}},
		resultFrame("sess-h", [4]int64{10, 100, 0, 3000}, 1, map[string]mu{opus: {10, 100, 0, 3000, 0, 0, 0.5, 200000}}))
	wantCost(t, lastUsage(t, evs).CostUSD, (10*5+100*25+3000*6.25)/1e6)
}

// Context % comes from the last main-agent request's prompt, not from cumulative totals.
func TestClaudeResultUsageContextFromLastRequest(t *testing.T) {
	evs := runClaudeReq(t, harness.TurnRequest{Model: opus},
		messageStart(5, 40000, 2000),
		messageStart(3, 42000, 1000),
		resultFrame("sess-c", [4]int64{8, 10, 82000, 3000}, 0.1, map[string]mu{opus: {900000, 10, 5000000, 3000, 0, 0, 0.1, 200000}}),
	)
	u := lastUsage(t, evs)
	if u.ContextWindow == nil || *u.ContextWindow != 200000 {
		t.Fatalf("context window = %v", u.ContextWindow)
	}
	if u.ContextUsedPercent == nil || math.Abs(*u.ContextUsedPercent-21.5) > 1e-9 {
		t.Fatalf("context %% = %v, want 21.5 (43003 of 200000)", *u.ContextUsedPercent)
	}
	if u.ContextUsedTokens == nil || *u.ContextUsedTokens != 43003 {
		t.Fatalf("context tokens = %v, want 43003 (not the summed counters)", u.ContextUsedTokens)
	}

	// No request usage seen: omit it.
	evs = runClaudeReq(t, harness.TurnRequest{Model: opus},
		resultFrame("sess-c", [4]int64{8, 10, 82000, 3000}, 0.1, map[string]mu{opus: {900000, 10, 5000000, 3000, 0, 0, 0.1, 200000}}))
	if p := lastUsage(t, evs).ContextUsedPercent; p != nil {
		t.Fatalf("context %% = %v, want nil without request usage", *p)
	}
}

// messageDelta is a gateway-style message_delta that carries the request's prompt tokens.
func messageDelta(in, cr, cw, out int64) map[string]any {
	return map[string]any{"type": "stream_event", "event": map[string]any{
		"type":  "message_delta",
		"delta": map[string]any{"stop_reason": "end_turn"},
		"usage": map[string]any{
			"input_tokens": in, "output_tokens": out, "cache_read_input_tokens": cr, "cache_creation_input_tokens": cw,
		},
	}}
}

// TON-159: Magpie sends message_start with zero usage and the request's prompt tokens only on
// message_delta. The context reading is the LATEST request's prompt, never the result's summed
// counters, and a delta that splits the prompt differently from message_start is not added to it.
func TestClaudeContextFromMessageDeltaWhenStartIsZero(t *testing.T) {
	evs := runClaudeReq(t, harness.TurnRequest{Model: opus},
		messageStart(0, 0, 0),
		messageDelta(1439, 0, 25046, 4),
		messageStart(0, 0, 0),
		messageDelta(2, 26485, 3100, 40),
		// The turn's counters: two requests' prompts summed, far beyond what one request holds.
		resultFrame("sess-m", [4]int64{1441, 44, 26485, 28146}, 0.2, map[string]mu{opus: {1441, 44, 26485, 28146, 0, 0, 0.2, 200000}}),
	)
	u := lastUsage(t, evs)
	if u.ContextUsedTokens == nil || *u.ContextUsedTokens != 2+26485+3100 {
		t.Fatalf("context tokens = %v, want %d (latest request)", u.ContextUsedTokens, 2+26485+3100)
	}
	if u.ContextUsedPercent == nil || math.Abs(*u.ContextUsedPercent-14.79) > 1e-9 {
		t.Fatalf("context %% = %v, want 14.79", u.ContextUsedPercent)
	}

	// message_start and message_delta split the same prompt differently (seen on the Anthropic
	// API): 18010 input at start, 90 + 768 + 17152 at delta. One request = one prompt, not two.
	evs = runClaudeReq(t, harness.TurnRequest{Model: opus},
		messageStart(18010, 0, 0),
		messageDelta(90, 768, 17152, 3),
		resultFrame("sess-n", [4]int64{90, 3, 768, 17152}, 0.1, map[string]mu{opus: {90, 3, 768, 17152, 0, 0, 0.1, 200000}}),
	)
	if got := lastUsage(t, evs).ContextUsedTokens; got == nil || *got != 18010 {
		t.Fatalf("context tokens = %v, want 18010", got)
	}

	// A delta with only output tokens keeps message_start's reading.
	evs = runClaudeReq(t, harness.TurnRequest{Model: opus},
		messageStart(5, 40000, 2000),
		messageDelta(0, 0, 0, 120),
		resultFrame("sess-o", [4]int64{5, 120, 40000, 2000}, 0.1, map[string]mu{opus: {5, 120, 40000, 2000, 0, 0, 0.1, 200000}}),
	)
	if got := lastUsage(t, evs).ContextUsedTokens; got == nil || *got != 42005 {
		t.Fatalf("context tokens = %v, want 42005", got)
	}
}

// Several results in one galaxia turn (steers, background wake-ups) all measure against the
// turn-start baseline, so the upserted row ends at the turn's full usage.
func TestClaudeResultUsageMultipleResultsKeepTurnStartBaseline(t *testing.T) {
	base := snap("sess-a", map[string]protocol.UsageCounters{opus: {Input: 100, Output: 10, CacheRead: 1000, CacheWrite: 100, CostUSD: 0.01}})
	evs := runClaudeReq(t, harness.TurnRequest{Model: opus, ProviderSessionID: "sess-a", UsageBaseline: base},
		resultFrame("sess-a", [4]int64{5, 2, 1000, 50}, 0.02, map[string]mu{opus: {105, 12, 2000, 150, 0, 0, 0.02, 200000}}),
		resultFrame("sess-a", [4]int64{3, 4, 1050, 20}, 0.03, map[string]mu{opus: {108, 16, 3050, 170, 0, 0, 0.03, 200000}}),
	)
	if len(evs) != 2 {
		t.Fatalf("want 2 result usages, got %d", len(evs))
	}
	wantTokens(t, evs[0].Usage, 5, 2, 1000, 50)
	wantTokens(t, evs[1].Usage, 8, 6, 2050, 70)
	wantCost(t, evs[1].Usage.CostUSD, 0.02)
}

// Without modelUsage the flat usage is per result: summed over the turn; cost falls back to
// the total_cost_usd delta against the stored "*total*" counter.
func TestClaudeResultUsageFlatFallback(t *testing.T) {
	base := snap("sess-a", map[string]protocol.UsageCounters{harness.UsageTotalKey: {CostUSD: 1.5}})
	evs := runClaudeReq(t, harness.TurnRequest{Model: opus, ProviderSessionID: "sess-a", UsageBaseline: base},
		resultFrame("sess-a", [4]int64{4, 3, 17592, 14}, 1.6, nil),
		resultFrame("sess-a", [4]int64{1, 2, 17600, 5}, 1.7, nil),
	)
	u := lastUsage(t, evs)
	wantTokens(t, u, 5, 5, 35192, 19)
	wantCost(t, u.CostUSD, 0.2)
	s := evs[len(evs)-1].UsageSnapshot
	if s == nil || s.Models[harness.UsageTotalKey].CostUSD != 1.7 {
		t.Fatalf("snapshot should carry the running total cost: %+v", s)
	}
}

func TestPriceUsage(t *testing.T) {
	if _, ok := harness.PriceUsage(protocol.UsageCounters{Input: 1}, nil); ok {
		t.Fatal("nil pricing must not price")
	}
	if _, ok := harness.PriceUsage(protocol.UsageCounters{Input: 1}, &protocol.ModelPricing{OutputPer1M: f64(1)}); ok {
		t.Fatal("pricing without an input price must not price")
	}
	got, ok := harness.PriceUsage(protocol.UsageCounters{Input: 1_000_000, Output: 1_000_000, CacheRead: 1_000_000, CacheWrite: 2_000_000, CacheWrite1h: 1_000_000},
		&protocol.ModelPricing{InputPer1M: f64(3), OutputPer1M: f64(15)})
	if !ok {
		t.Fatal("expected a price")
	}
	wantCost(t, got, 3+15+0.3+3.75+6)
}
