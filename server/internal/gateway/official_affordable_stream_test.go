package gateway_test

import (
	"fmt"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"strings"
	"testing"
)

// The provider respects the forwarded max, with a final reported price lower
// than both the caller's funds and the reservation. Only Read boundaries vary.
func TestAnAffordableStreamArrivesWhole(t *testing.T) {
	for _, tc := range []struct {
		name, word string
		max        int
	}{
		{"requested", " word", 1200}, {"shortened", " example", 12000},
	} {
		for _, split := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/split=%t", tc.name, split), func(t *testing.T) {
				e := newE2E(t)
				ctx := t.Context()
				user := "free-" + e.ws
				e.ledger.SetModelFree(billing.ModelFreeLimits{PersonMicros: 1_000_000, ServiceMicros: 10_000_000, MaxOutputTokens: 16000, Calls: 4, CallsPerMinute: 20})
				paidCallUse(t, e, user, 1_000_000)
				const funds = 50_000
				if _, err := e.ledger.TopUp(ctx, e.ws, funds, "", billing.Actor{}, ""); err != nil {
					t.Fatal(err)
				}
				// Eleven deltas of 100 tokens. 20*8 + 1100*40 = 44,160 microdollars.
				var parts []string
				for range 11 {
					parts = append(parts, fmt.Sprintf("data: {\"choices\":[{\"delta\":{\"content\":%q}}]}\n\n", strings.Repeat(tc.word, 100)))
				}
				parts = append(parts, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":1100,\"cost\":0.044160}}\n\ndata: [DONE]\n\n")
				want := strings.Join(parts, "")
				var sent int
				status, got := paidCallCall(t, e, "chat/completions", true, tc.max, func(limit int) []string {
					sent = limit
					if split {
						return parts
					}
					return []string{want}
				})
				if sent < 1100 || status != 200 {
					t.Fatalf("control: max=%d status=%d", sent, status)
				}
				a, err := e.ledger.GetAccount(ctx, e.ws)
				if err != nil {
					t.Fatal(err)
				}
				paid := funds - a.BalanceMicros
				t.Logf("max=%d actual=1100 provider=44160 paid=%d received=%d/%d out_of_credits=%t", sent, paid, len(got), len(want), strings.Contains(got, "out_of_credits"))
				if got != want || paid != 44160 {
					t.Error("the provider's affordable answer must arrive and settle at its actual cost")
				}
			})
		}
	}
}
