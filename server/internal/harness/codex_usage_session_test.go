package harness_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const usageSession = "codex-long"

func plus(a, b protocol.UsageCounters) protocol.UsageCounters {
	return protocol.UsageCounters{Input: a.Input + b.Input, CacheRead: a.CacheRead + b.CacheRead, Output: a.Output + b.Output, Reasoning: a.Reasoning + b.Reasoning}
}

// sessionCodex is a Codex thread that lives over many turns and reports its use like Codex 0.175 does:
// running totals in both modes, and the last update once more after a resume.
type sessionCodex struct {
	total, last, spent, sub protocol.UsageCounters // spent: every request made; sub: the sub-agent's total
	turn                    string

	useExec, subAgent, compact bool
	cut                        bool // the process ends in the middle of the turn
	forget                     bool // and Codex has not kept its last request
	requests                   int
}

func (c *sessionCodex) request() protocol.UsageCounters {
	c.requests++
	n := int64(c.requests)
	u := protocol.UsageCounters{Input: 100_000 + 37*n, CacheRead: 90_000 + 31*n, Output: 500 + n, Reasoning: 100 + n%7}
	c.spent = plus(c.spent, u)
	return u
}

func (c *sessionCodex) run(_ context.Context, req target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
	if req.Args[0] == "exec" {
		for range 3 {
			c.total = plus(c.total, c.request())
		}
		writeJSON(stdout, map[string]any{"type": "thread.started", "thread_id": usageSession})
		for _, id := range []string{"item_0", "item_1", "item_2"} {
			writeJSON(stdout, map[string]any{"type": "item.completed", "item": map[string]any{"id": id, "type": "agent_message", "text": "ok"}})
		}
		writeJSON(stdout, map[string]any{"type": "turn.completed", "usage": map[string]any{"input_tokens": c.total.Input,
			"cached_input_tokens": c.total.CacheRead, "output_tokens": c.total.Output, "reasoning_output_tokens": c.total.Reasoning}})
		return nil
	}
	if c.useExec {
		return errors.New("the app server does not start")
	}
	usage := func(thread, turn string, total, last protocol.UsageCounters) {
		tok := func(u protocol.UsageCounters) map[string]any {
			return codexTok(u.Input, u.CacheRead, u.Output, u.Reasoning)
		}
		writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "method": "thread/tokenUsage/updated", "params": map[string]any{
			"threadId": thread, "turnId": turn, "tokenUsage": map[string]any{"total": tok(total), "last": tok(last), "modelContextWindow": 258400}}})
	}
	sc := bufio.NewScanner(stdin)
	for sc.Scan() {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if json.Unmarshal(sc.Bytes(), &msg) != nil {
			continue
		}
		answer := func(result any) { writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": result}) }
		switch msg.Method {
		case "initialize":
			answer(map[string]any{})
		case "thread/start", "thread/resume":
			answer(map[string]any{"thread": map[string]any{"id": usageSession}})
			if msg.Method == "thread/resume" && c.turn != "" {
				usage(usageSession, c.turn, c.total, c.last)
			}
		case "turn/start":
			c.turn = fmt.Sprintf("ct-%d", c.requests)
			answer(map[string]any{"turn": map[string]any{"id": c.turn}})
			for i := range 4 {
				before := c.total
				c.last = c.request()
				c.total = plus(c.total, c.last)
				usage(usageSession, c.turn, c.total, c.last)
				if i == 1 && c.compact {
					usage(usageSession, c.turn, c.total, protocol.UsageCounters{})
				}
				if i == 1 && c.subAgent {
					u := c.request()
					c.sub = plus(c.sub, u)
					usage("codex-sub", "sub-turn", c.sub, u)
				}
				if i == 2 && c.cut {
					if c.forget {
						c.total = before
					}
					return nil
				}
			}
			writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "method": "turn/completed", "params": map[string]any{
				"threadId": usageSession, "turn": map[string]any{"id": c.turn, "status": "completed"}}})
			return nil
		}
	}
	return nil
}

// turnOf runs one ton618 turn and returns its stored usage (nil when none is stored) and the last snapshot.
func (c *sessionCodex) turnOf(t *testing.T, session string, base *protocol.UsageSnapshot) (*protocol.TurnUsage, *protocol.UsageSnapshot) {
	t.Helper()
	var usage *protocol.TurnUsage
	active, err := harness.NewCodexRunner(nil).StartTurn(context.Background(), &mockExecTarget{handler: c.run},
		harness.TurnRequest{ThreadID: "thr", TurnID: "turn", Prompt: "go", ProviderSessionID: session, UsageBaseline: base},
		harness.Callbacks{OnEvent: func(ev protocol.StreamEvent) {
			if ev.Type != "turn_usage" {
				return
			}
			u := *ev.Usage
			usage = &u
			if ev.UsageSnapshot != nil {
				base = ev.UsageSnapshot
			}
		}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := active.Wait(); err != nil {
		t.Fatal(err)
	}
	return usage, base
}

func counters(u *protocol.TurnUsage) protocol.UsageCounters {
	if u == nil {
		return protocol.UsageCounters{}
	}
	return protocol.UsageCounters{Input: u.InputTokens + u.CacheReadTokens, CacheRead: u.CacheReadTokens, Output: u.OutputTokens, Reasoning: u.ReasoningTokens}
}

// TON-432: TH-2784 ran 65 turns in `codex exec`, and each was stored with the total of the whole session.
func TestCodexUsageOverALongSession(t *testing.T) {
	c := &sessionCodex{}
	var base *protocol.UsageSnapshot
	var sum protocol.UsageCounters
	session := ""
	for i := 1; i <= 60; i++ {
		c.useExec = i >= 20 && i < 30 || i == 45
		c.compact = i%9 == 0
		c.subAgent = i%11 == 0
		c.cut = i%8 == 0
		c.forget = i == 40
		if i == 12 || i == 52 {
			base = nil // the baseline was not stored
		}
		before := c.spent
		usage, next := c.turnOf(t, session, base)
		base, session = next, usageSession
		if got, want := counters(usage), c.spent.Sub(before); got != want {
			t.Fatalf("turn %d (exec %v, cut %v): stored %+v, its requests used %+v", i, c.useExec, c.cut, got, want)
		}
		sum = plus(sum, counters(usage))
	}
	if sum != c.spent {
		t.Fatalf("sum of the turns %+v, Codex used %+v", sum, c.spent)
	}
}

// `codex exec` says nothing about its own requests: without a total to compare with, nothing is counted,
// and the next turn is right again.
func TestCodexExecWithoutABaselineNeverStoresTheRunningTotal(t *testing.T) {
	for name, forget := range map[string]bool{"no baseline": false, "stored total is ahead of Codex's": true} {
		t.Run(name, func(t *testing.T) {
			c := &sessionCodex{}
			_, base := c.turnOf(t, "", nil)
			if forget {
				base.Models[harness.UsageTotalKey] = plus(c.total, protocol.UsageCounters{Input: 9_000_000})
			} else {
				base = nil
			}
			c.useExec = true
			usage, base := c.turnOf(t, usageSession, base)
			if got := counters(usage); got != (protocol.UsageCounters{}) {
				t.Fatalf("stored %+v", got)
			}
			before := c.spent
			usage, _ = c.turnOf(t, usageSession, base)
			if got, want := counters(usage), c.spent.Sub(before); got != want {
				t.Fatalf("the turn after: stored %+v, want %+v", got, want)
			}
		})
	}
}
