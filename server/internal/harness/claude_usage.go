// Per-turn usage from Claude Code `result` frames.
//
// `modelUsage` and `total_cost_usd` are running totals for the whole CLI session, and they keep
// growing across `--resume` when the CLI restores its last totals. The flat `usage` of a result
// is that result's own main-agent usage (it excludes subagents). Each galaxia turn therefore
// reports cum − baseline, where the baseline is the session snapshot persisted after the
// thread's previous turn, and falls back to cum when the CLI started counting from zero.
package harness

import (
	"encoding/json"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// UsageTotalKey is the reserved UsageSnapshot.Models key for session-wide counters that are
// not split by model (Claude total_cost_usd, Codex tokenUsage.total).
const UsageTotalKey = "*total*"

type claudeModelUsage struct {
	InputTokens                         int64   `json:"inputTokens"`
	OutputTokens                        int64   `json:"outputTokens"`
	CacheReadInputTokens                int64   `json:"cacheReadInputTokens"`
	CacheCreationInputTokens            int64   `json:"cacheCreationInputTokens"`
	CacheCreationEphemeral5mInputTokens int64   `json:"cacheCreationEphemeral5mInputTokens"`
	CacheCreationEphemeral1hInputTokens int64   `json:"cacheCreationEphemeral1hInputTokens"`
	CostUSD                             float64 `json:"costUSD"`
	ContextWindow                       int     `json:"contextWindow"`
}

func (m claudeModelUsage) counters() protocol.UsageCounters {
	return protocol.UsageCounters{
		Input:        m.InputTokens,
		Output:       m.OutputTokens,
		CacheRead:    m.CacheReadInputTokens,
		CacheWrite:   m.CacheCreationInputTokens,
		CacheWrite5m: m.CacheCreationEphemeral5mInputTokens,
		CacheWrite1h: m.CacheCreationEphemeral1hInputTokens,
		CostUSD:      m.CostUSD,
	}
}

type claudeFlatUsage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheCreation            *struct {
		Ephemeral5m int64 `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
	OutputTokensDetails *struct {
		ThinkingTokens int64 `json:"thinking_tokens"`
	} `json:"output_tokens_details"`
}

func (f claudeFlatUsage) counters() protocol.UsageCounters {
	c := protocol.UsageCounters{
		Input:      f.InputTokens,
		Output:     f.OutputTokens,
		CacheRead:  f.CacheReadInputTokens,
		CacheWrite: f.CacheCreationInputTokens,
	}
	if f.CacheCreation != nil {
		c.CacheWrite5m = f.CacheCreation.Ephemeral5m
		c.CacheWrite1h = f.CacheCreation.Ephemeral1h
	}
	return c
}

func addCounters(a, b protocol.UsageCounters) protocol.UsageCounters {
	return protocol.UsageCounters{
		Input:        a.Input + b.Input,
		Output:       a.Output + b.Output,
		CacheRead:    a.CacheRead + b.CacheRead,
		CacheWrite:   a.CacheWrite + b.CacheWrite,
		CacheWrite5m: a.CacheWrite5m + b.CacheWrite5m,
		CacheWrite1h: a.CacheWrite1h + b.CacheWrite1h,
		Reasoning:    a.Reasoning + b.Reasoning,
		CostUSD:      a.CostUSD + b.CostUSD,
	}
}

// restoredDelta reports whether cum − base looks like this turn's share of a running total
// that was carried over from base: no counter went backwards and the delta covers floor (usage
// the harness reported for this turn alone). Otherwise the harness started counting from zero.
func restoredDelta(cum, base, floor protocol.UsageCounters) bool {
	d := cum.Sub(base)
	return d.NonNegative() && coversTokens(d, floor)
}

// coversTokens reports whether every token counter of c is at least that of min.
func coversTokens(c, min protocol.UsageCounters) bool {
	return c.Input >= min.Input && c.Output >= min.Output &&
		c.CacheRead >= min.CacheRead && c.CacheWrite >= min.CacheWrite
}

func isJSONNull(raw json.RawMessage) bool {
	s := strings.TrimSpace(string(raw))
	return s == "" || s == "null"
}

// PriceUsage prices tokens at a catalog list price (USD per 1M tokens). Unknown cache prices
// default to Anthropic's ratios (read 0.1×, 5-minute write 1.25× the input price); 1-hour cache
// writes cost 2× input, since a listed cache-write price is the 5-minute rate. Requires input
// and output prices; ok is false otherwise.
func PriceUsage(c protocol.UsageCounters, p *protocol.ModelPricing) (cost float64, ok bool) {
	if p == nil || p.InputPer1M == nil || p.OutputPer1M == nil {
		return 0, false
	}
	in := *p.InputPer1M / 1e6
	out := *p.OutputPer1M / 1e6
	read := 0.1 * in
	if p.CacheReadPer1M != nil {
		read = *p.CacheReadPer1M / 1e6
	}
	write5m := 1.25 * in
	if p.CacheWritePer1M != nil {
		write5m = *p.CacheWritePer1M / 1e6
	}
	w1h := max(c.CacheWrite1h, 0)
	w5m := max(c.CacheWrite-w1h, 0)
	cost = float64(max(c.Input, 0))*in +
		float64(max(c.Output, 0))*out +
		float64(max(c.CacheRead, 0))*read +
		float64(w5m)*write5m +
		float64(w1h)*2*in
	return cost, true
}

// applyListPricing prices a usage row at the route's catalog list price when the harness did
// not report a cost of its own (Codex, OpenCode, and plan/subscription routes).
func applyListPricing(u *protocol.TurnUsage, pricing *protocol.ModelPricing) {
	if u == nil || u.CostUSD > 0 || pricing == nil {
		return
	}
	if cost, ok := PriceUsage(protocol.UsageCounters{
		Input:      u.InputTokens,
		Output:     u.OutputTokens,
		CacheRead:  u.CacheReadTokens,
		CacheWrite: u.CacheWriteTokens,
	}, pricing); ok {
		u.CostUSD = cost
	}
}

// matchMainModel finds the modelUsage key for the model passed to `--model`: exact id, then a
// case/suffix-insensitive match (e.g. "claude-x[1m]"), then the only model present.
func matchMainModel[V any](models map[string]V, modelID string) string {
	modelID = strings.TrimSpace(modelID)
	if modelID != "" {
		if _, ok := models[modelID]; ok {
			return modelID
		}
		norm := normalizeModelKey(modelID)
		for k := range models {
			if normalizeModelKey(k) == norm {
				return k
			}
		}
	}
	if len(models) == 1 {
		for k := range models {
			return k
		}
	}
	return ""
}

func normalizeModelKey(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if i := strings.Index(s, "["); i > 0 {
		s = s[:i]
	}
	return s
}

// baselineSessionMatches reports whether the baseline was recorded for the session this turn
// runs in (the resumed session, or the id the CLI reported).
func baselineSessionMatches(base *protocol.UsageSnapshot, sessionID, resumedID string) bool {
	if base == nil {
		return false
	}
	sid := strings.TrimSpace(base.SessionID)
	if sid == "" {
		return false
	}
	return sid == strings.TrimSpace(sessionID) || sid == strings.TrimSpace(resumedID)
}

// noteMainRequestUsage records the prompt size of the latest main-agent API request for the
// context window: from message_start, or from message_delta when a gateway (Magpie) reports the
// prompt tokens only there. Never a sum over the turn's requests (TON-159).
func (t *claudeActiveTurn) noteMainRequestUsageLocked(input, cacheRead, cacheWrite int64) {
	ctx := input + cacheRead + cacheWrite
	if ctx <= 0 {
		return
	}
	t.lastReqContext = ctx
	t.sawReqUsage = true
}

// computeResultUsage turns one `result` frame into this galaxia turn's usage so far, plus the
// cumulative session snapshot to persist as the next turn's baseline (nil when unknown).
// handleResult can run several times per turn; every call measures against the same
// turn-start baseline, and the normalizer upserts the turn's row.
func (t *claudeActiveTurn) computeResultUsage(rawModelUsage, rawUsage json.RawMessage, totalCostUSD *float64) (*protocol.TurnUsage, *protocol.UsageSnapshot) {
	var flat claudeFlatUsage
	hasFlat := !isJSONNull(rawUsage) && json.Unmarshal(rawUsage, &flat) == nil
	var models map[string]claudeModelUsage
	hasModels := !isJSONNull(rawModelUsage) && json.Unmarshal(rawModelUsage, &models) == nil && len(models) > 0
	hasTotal := totalCostUSD != nil && *totalCostUSD > 0
	if !hasFlat && !hasModels && !hasTotal {
		return nil, nil
	}

	req := t.req
	base := req.UsageBaseline
	mainModelID := EffectiveModelID(req)
	pricing := req.RouteMeta.Pricing

	t.stateMu.Lock()
	defer t.stateMu.Unlock()
	sessionID := t.sessionID
	sessionMatch := baselineSessionMatches(base, sessionID, req.ProviderSessionID)

	flatNow := flat.counters()
	if hasFlat {
		t.flatUsageAccum = addCounters(t.flatUsageAccum, flatNow)
		if flat.OutputTokensDetails != nil && flat.OutputTokensDetails.ThinkingTokens > 0 {
			t.flatThinkingAccum += flat.OutputTokensDetails.ThinkingTokens
		}
	}

	var u protocol.TurnUsage
	window := 0
	if hasModels {
		mainKey := matchMainModel(models, mainModelID)
		baseOf := func(key string) protocol.UsageCounters {
			if base == nil {
				return protocol.UsageCounters{}
			}
			return base.Models[key]
		}
		// Decide once per turn whether the CLI restored its running totals (cum − baseline is
		// this turn's usage) or started from zero (cum is). The flat usage of this result is a
		// lower bound for the main model's share of this turn, so a restored delta covers it.
		if t.usageRestored == nil {
			restored := false
			if sessionMatch {
				var cum, b protocol.UsageCounters
				if mainKey != "" {
					cum, b = models[mainKey].counters(), baseOf(mainKey)
				} else {
					for k, m := range models {
						cum, b = addCounters(cum, m.counters()), addCounters(b, baseOf(k))
					}
				}
				restored = restoredDelta(cum, b, flatNow)
			}
			t.usageRestored = &restored
			// A resumed session with no usable baseline (threads from before baselines were
			// stored, or a lost baseline): the cumulative includes earlier turns of the session,
			// so it can't be this turn's usage. Count only this turn's main-agent requests (the
			// flat usage, summed over the turn's results); subagent usage is unknown here.
			t.usageFlatOnly = !restored && !sessionMatch && strings.TrimSpace(req.ProviderSessionID) != ""
		}
		restored := *t.usageRestored

		if t.usageFlatOnly {
			acc := t.flatUsageAccum
			u.InputTokens = acc.Input
			u.OutputTokens = acc.Output
			u.CacheReadTokens = acc.CacheRead
			u.CacheWriteTokens = acc.CacheWrite
			if cost, ok := PriceUsage(acc, pricing); ok {
				u.CostUSD = cost
			} else if m, ok := models[mainKey]; ok && mainKey != "" {
				// No catalog price: scale the CLI's own price for the main model to this turn's share.
				cum := m.counters()
				if tok := cum.Input + cum.Output + cum.CacheRead + cum.CacheWrite; tok > 0 {
					share := float64(acc.Input+acc.Output+acc.CacheRead+acc.CacheWrite) / float64(tok)
					u.CostUSD = max(cum.CostUSD, 0) * min(share, 1)
				}
			}
			for key, m := range models {
				if mainKey == "" || key == mainKey {
					window = max(window, m.ContextWindow)
				}
			}
		} else {
			for key, m := range models {
				cum := m.counters()
				turnUsage := cum
				if restored {
					if d := cum.Sub(baseOf(key)); d.NonNegative() {
						turnUsage = d
					}
				}
				u.InputTokens += turnUsage.Input
				u.OutputTokens += turnUsage.Output
				u.CacheReadTokens += turnUsage.CacheRead
				u.CacheWriteTokens += turnUsage.CacheWrite
				cost, priced := 0.0, false
				if key == mainKey && key != "" {
					cost, priced = PriceUsage(turnUsage, pricing)
				}
				if !priced {
					cost = max(turnUsage.CostUSD, 0)
				}
				u.CostUSD += cost
				if m.ContextWindow > window && (mainKey == "" || key == mainKey) {
					window = m.ContextWindow
				}
			}
		}
		if window == 0 {
			for _, m := range models {
				window = max(window, m.ContextWindow)
			}
		}
	} else {
		// No per-model running totals: the flat usage is per result, so sum it over the turn.
		acc := t.flatUsageAccum
		u.InputTokens = acc.Input
		u.OutputTokens = acc.Output
		u.CacheReadTokens = acc.CacheRead
		u.CacheWriteTokens = acc.CacheWrite
		if cost, ok := PriceUsage(acc, pricing); ok {
			u.CostUSD = cost
		} else if hasTotal {
			u.CostUSD = *totalCostUSD
			if sessionMatch {
				if b, ok := base.Models[UsageTotalKey]; ok && *totalCostUSD-b.CostUSD >= 0 {
					u.CostUSD = *totalCostUSD - b.CostUSD
				}
			}
		}
	}
	if window == 0 {
		window = req.RouteMeta.ContextWindow
	}

	u.ReasoningTokens = t.flatThinkingAccum
	u.TotalTokens = u.InputTokens + u.OutputTokens + u.CacheReadTokens + u.CacheWriteTokens
	if window > 0 {
		w := window
		u.ContextWindow = &w
		if t.sawReqUsage {
			u.ContextUsedPercent, u.ContextUsedTokens = contextUsage(t.lastReqContext, window)
		}
	}

	var snap *protocol.UsageSnapshot
	if strings.TrimSpace(sessionID) != "" && (hasModels || hasTotal) {
		snap = &protocol.UsageSnapshot{SessionID: sessionID, Models: make(map[string]protocol.UsageCounters, len(models)+1)}
		for k, m := range models {
			snap.Models[k] = m.counters()
		}
		if hasTotal {
			snap.Models[UsageTotalKey] = protocol.UsageCounters{CostUSD: *totalCostUSD}
		}
	}
	return &u, snap
}
