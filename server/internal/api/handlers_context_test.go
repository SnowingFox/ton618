package api

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func i64p(v int64) *int64     { return &v }
func f64p(v float64) *float64 { return &v }
func intp(v int) *int         { return &v }

// TON-159: the estimate is the latest request's prompt, never the turn's summed counters.
func TestLatestPromptTokens(t *testing.T) {
	cases := []struct {
		name      string
		u         protocol.TurnUsage
		want      int64
		wantKnown bool
	}{
		{
			// The owner's thread (e990935d, Codex, 258.4K window): one long turn summed to
			// input 487,659 + cache read 8,199,551 while the latest request filled 63.71%.
			name: "old row: percent × window, counters ignored",
			u: protocol.TurnUsage{
				InputTokens: 487659, CacheReadTokens: 8199551, OutputTokens: 30616,
				ContextUsedPercent: f64p(63.71), ContextWindow: intp(258400),
			},
			want: 164627, wantKnown: true,
		},
		{
			name: "stored prompt tokens win over the percent",
			u: protocol.TurnUsage{
				InputTokens: 487659, CacheReadTokens: 8199551,
				ContextUsedPercent: f64p(63.71), ContextUsedTokens: i64p(164700), ContextWindow: intp(258400),
			},
			want: 164700, wantKnown: true,
		},
		{
			name: "no reading: unknown, not the counters",
			u:    protocol.TurnUsage{InputTokens: 8013, CacheReadTokens: 1956570, CacheWriteTokens: 131867, ContextWindow: intp(1000000)},
			want: 0, wantKnown: false,
		},
		{
			name: "percent without a window: unknown",
			u:    protocol.TurnUsage{InputTokens: 10, ContextUsedPercent: f64p(40)},
			want: 0, wantKnown: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, known := latestPromptTokens(&tc.u)
			if got != tc.want || known != tc.wantKnown {
				t.Fatalf("latestPromptTokens = %d, %v; want %d, %v", got, known, tc.want, tc.wantKnown)
			}
		})
	}
}

func TestContextEstimate(t *testing.T) {
	thr := protocol.Thread{ID: "thr-1", Harness: protocol.HarnessCodex, ModelKey: "codex/gpt-6.3-astra"}

	u := contextEstimate(thr, 164627, 258400, true)
	if u.Source != "estimate" || u.UsedTokens != 164627 || u.MaxTokens != 258400 || u.Percent != 63.71 {
		t.Fatalf("estimate = %+v", u)
	}
	if len(u.Categories) != 2 || u.Categories[0].Tokens != 164627 || u.Categories[1].Tokens != 258400-164627 {
		t.Fatalf("categories = %+v", u.Categories)
	}

	// Unknown: maxTokens 0 hides the composer ring instead of showing a made-up number.
	u = contextEstimate(thr, 0, 258400, false)
	if u.MaxTokens != 0 || u.UsedTokens != 0 || u.Percent != 0 || len(u.Categories) != 0 || u.Categories == nil {
		t.Fatalf("unknown estimate = %+v", u)
	}

	// A fresh thread with no usage yet: an empty window, as before.
	u = contextEstimate(thr, 0, 200000, true)
	if u.MaxTokens != 200000 || u.Percent != 0 || len(u.Categories) != 2 {
		t.Fatalf("empty estimate = %+v", u)
	}
}
