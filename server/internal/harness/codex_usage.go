// Per-turn usage for Codex. Codex reports OpenAI-style counters (input includes cached input,
// output includes reasoning) as running totals of a whole Codex thread, in both modes (TON-432):
//   - app-server: `tokenUsage.total` with the latest request beside it (`last`). The total grows by
//     exactly `last`, so a turn starts at the first total minus its `last`.
//   - `codex exec`: only the total, once, at the end. The turn is the difference to the total stored
//     after the turn before.
package harness

import (
	"log"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// codexUsageCounters builds raw Codex counters (Input includes cached input; Reasoning is part
// of Output).
func codexUsageCounters(input, cached, output, reasoning int64) protocol.UsageCounters {
	return protocol.UsageCounters{Input: input, CacheRead: cached, Output: output, Reasoning: reasoning}
}

// codexMeter counts what one Codex thread uses during a turn.
type codexMeter struct {
	base, total protocol.UsageCounters
	known       bool // base is set
	counting    bool // an update of this turn has come
	dropped     bool // the count is impossible, and the log says so
	requests    int64
}

// before notes the total the thread had when the turn began: Codex repeats it after a resume.
func (m *codexMeter) before(total protocol.UsageCounters) {
	m.base, m.total, m.known = total, total, true
}

// add takes an update of this turn. stored is the thread's total after the turn before, nil when it
// is not known. Without last and without stored nothing says where the turn began: the count starts here.
func (m *codexMeter) add(total protocol.UsageCounters, last, stored *protocol.UsageCounters) {
	if !m.known {
		m.base = total
		if last != nil {
			m.base = total.Sub(*last)
		}
		// The stored total again: Codex repeats it after a resume, and the turn before has counted it.
		if stored != nil && (total == *stored || last == nil && total.Sub(*stored).NonNegative()) {
			m.base = *stored
		}
		if !m.base.NonNegative() {
			m.base = protocol.UsageCounters{}
		}
		m.known = true
	}
	m.total, m.counting = total, true
	m.requests++
}

func (m *codexMeter) used() protocol.UsageCounters {
	if d := m.total.Sub(m.base); d.NonNegative() {
		return d
	}
	return protocol.UsageCounters{}
}

// codexStoredTotal is the running total stored for this Codex thread, nil when there is none.
func codexStoredTotal(base *protocol.UsageSnapshot, sessionID string) *protocol.UsageCounters {
	if base == nil || strings.TrimSpace(sessionID) == "" || strings.TrimSpace(base.SessionID) != strings.TrimSpace(sessionID) {
		return nil
	}
	c, ok := base.Models[UsageTotalKey]
	if !ok {
		return nil
	}
	return &c
}

// codexExecCounters returns the turn's share of the total `codex exec` reports. ok is false for a
// resumed thread when the total before the turn is not known.
func codexExecCounters(req TurnRequest, sessionID string, total protocol.UsageCounters) (c protocol.UsageCounters, ok bool) {
	resumed := strings.TrimSpace(req.ProviderSessionID)
	if resumed == "" || resumed != strings.TrimSpace(sessionID) {
		return total, true
	}
	stored := codexStoredTotal(req.UsageBaseline, sessionID)
	if stored == nil {
		return protocol.UsageCounters{}, false
	}
	// Below the stored total: after a cut Codex can forget its last request. Never the whole total.
	d := total.Sub(*stored)
	return d, d.NonNegative()
}

// codexLargestWindow is the largest context window of the models Codex runs.
const codexLargestWindow = 1_050_000

// codexUsagePossible is the last net: no request reads more than the context window. One request more is
// allowed, because the window Codex reports is a little smaller than the model's.
func codexUsagePossible(c protocol.UsageCounters, requests, window int64) bool {
	if window <= 0 {
		window = codexLargestWindow
	}
	return c.Input <= (requests+1)*window
}

func logCodexUsageImpossible(req TurnRequest) {
	log.Printf("thread %s turn %s: codex usage not stored: more input than its requests can hold", req.ThreadID, req.TurnID)
}

// openAITurnUsage converts raw Codex counters to ton618 TurnUsage: InputTokens excludes cached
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
