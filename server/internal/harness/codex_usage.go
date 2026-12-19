// Per-turn usage for Codex. Codex reports OpenAI-style counters (input includes cached input,
// output includes reasoning), and `tokenUsage.total` / exec `turn.completed` usage is a running
// total for the whole Codex thread. Each galaxia turn reports total − baseline, where the
// baseline is the thread's snapshot from the previous turn.
package harness

import (
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// codexUsageCounters builds raw Codex counters (Input includes cached input; Reasoning is part
// of Output).
func codexUsageCounters(input, cached, output, reasoning int64) protocol.UsageCounters {
	return protocol.UsageCounters{Input: input, CacheRead: cached, Output: output, Reasoning: reasoning}
}

// codexTurnCounters returns this turn's share of the cumulative total. restored is decided at
// the turn's first update and kept for the rest of the turn: true when the baseline belongs to
// this Codex thread and total − baseline is non-negative and covers last (the latest request,
// which belongs to this turn); otherwise Codex started counting from zero and total is the turn.
func codexTurnCounters(base *protocol.UsageSnapshot, sessionID string, total protocol.UsageCounters, last *protocol.UsageCounters, restored **bool) protocol.UsageCounters {
	var b protocol.UsageCounters
	match := base != nil && strings.TrimSpace(sessionID) != "" && strings.TrimSpace(base.SessionID) == strings.TrimSpace(sessionID)
	if match {
		b = base.Models[UsageTotalKey]
	}
	if *restored == nil {
		var floor protocol.UsageCounters
		if last != nil {
			floor = *last
		}
		r := match && restoredDelta(total, b, floor)
		*restored = &r
	}
	if **restored {
		if d := total.Sub(b); d.NonNegative() {
			return d
		}
	}
	return total
}

// openAITurnUsage converts raw Codex counters to galaxia TurnUsage: InputTokens excludes cached
// input (reported as CacheReadTokens) and TotalTokens = input + output (cached input is already
// inside input and reasoning inside output, so neither is added again).
func openAITurnUsage(c protocol.UsageCounters) *protocol.TurnUsage {
	cached := min(max(c.CacheRead, 0), max(c.Input, 0))
	return &protocol.TurnUsage{
		InputTokens:     max(c.Input, 0) - cached,
		OutputTokens:    max(c.Output, 0),
		CacheReadTokens: cached,
		ReasoningTokens: max(c.Reasoning, 0),
		TotalTokens:     max(c.Input, 0) + max(c.Output, 0),
	}
}

func codexUsageSnapshot(sessionID string, total protocol.UsageCounters) *protocol.UsageSnapshot {
	if strings.TrimSpace(sessionID) == "" {
		return nil
	}
	return &protocol.UsageSnapshot{SessionID: sessionID, Models: map[string]protocol.UsageCounters{UsageTotalKey: total}}
}
