package gateway_test

import (
	"fmt"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/billing"
)

// A call fits under the cap with its whole hold, credits included, or it does not run: a provider that never says the price
// can't take the service over it (TON-490). The gateway, ledger and database are real; paidCallCall supplies a local transport.
func TestTheCapHoldsWhenNoPriceArrives(t *testing.T) {
	const capUSD = int64(10_000_000)
	for _, tc := range []struct {
		name         string
		left, credit int64
		priced       bool
		requested    int
	}{
		{"enough room", 200_000, 500_000, false, 4000},
		{"extension with twenty cents left", 200_000, 500_000, false, 12000},
		{"last five cents allowance only", 50_000, 0, false, 4000},
		{"last five cents with credits", 50_000, 500_000, false, 4000},
		{"cap already full", 0, 500_000, false, 4000},
		{"cap already full, and a price would come", 0, 500_000, true, 4000},
		{"last five cents with credits, and the price comes", 50_000, 500_000, true, 4000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newE2E(t)
			ctx, user, req := t.Context(), "free-"+e.ws, "call-"+e.ws
			m := billing.ModelFreeLimits{PersonMicros: 1_000_000, ServiceMicros: capUSD, MaxOutputTokens: 16_000, Calls: 4, CallsPerMinute: 20}
			e.ledger.SetModelFree(m)
			for n := capUSD - tc.left; n > 0; n -= m.PersonMicros {
				paidCallUse(t, e, fmt.Sprintf("prior-%s-%d", e.ws, n), min(n, m.PersonMicros))
			}
			if tc.credit > 0 {
				if _, err := e.ledger.TopUp(ctx, e.ws, tc.credit, "", billing.Actor{}, ""); err != nil {
					t.Fatal(err)
				}
			}
			before := e.booked(t, user, req)
			if before.service != capUSD-tc.left {
				t.Fatalf("bad setup %+v", before)
			}
			var free, credit int64
			var sent, limit int
			status, _ := paidCallCall(t, e, "chat/completions", true, tc.requested, func(n int) []string {
				sent++
				limit = n
				if err := e.store.Pool().QueryRow(ctx, "SELECT micros, credits FROM model_free_holds WHERE id=$1", req).Scan(&free, &credit); err != nil {
					t.Fatal(err)
				}
				parts := []string{"data: {\"choices\":[{\"delta\":{\"content\":\"hi\"}}]}\n\n"}
				if tc.priced {
					parts = append(parts, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":20,\"completion_tokens\":1,\"cost\":0.000200}}\n\ndata: [DONE]\n\n")
				}
				return parts
			})
			after := e.booked(t, user, req)
			charged := before.credits - after.credits
			t.Logf("HTTP=%d calls=%d limit=%d free_hold=%d credit_hold=%d personal_free_used=%d credits_spent=%d service_before=%d service_after=%d cap=%d remaining_holds=%d", status, sent, limit, free, credit, after.free-before.free, charged, before.service, after.service, capUSD, after.holds)
			if (sent == 0) != (tc.left == 0) {
				t.Fatalf("sent %d times with %d left", sent, tc.left)
			}
			if sent == 0 {
				if status == 200 || charged != 0 || after.service != before.service || after.free != before.free || after.holds != 0 {
					t.Error("incorrect preflight refusal")
				}
				return
			}
			if sent != 1 || status != 200 || after.holds != 0 || after.entries != 1 {
				t.Fatalf("unexpected end %+v", after)
			}
			if tc.priced {
				if charged+after.free-before.free != 200 || after.service-before.service != 200 {
					t.Error("known cost booked incorrectly")
				}
			} else if charged != 0 || after.free != before.free || after.service-before.service != free+credit {
				t.Error("unknown must charge only the service for the entire hold")
			}
			if after.service > capUSD {
				t.Errorf("service cap exceeded by %d microdollars", after.service-capUSD)
			}
		})
	}
}
