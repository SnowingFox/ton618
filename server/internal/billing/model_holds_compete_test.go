package billing_test

import (
	"fmt"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"testing"
)

func TestCreditsThatOtherCallsHold(t *testing.T) {
	for _, freeOn := range []bool{false, true} {
		for _, busy := range []int64{50_000, 10_000, 0} {
			t.Run(fmt.Sprintf("free_%t_held_%d", freeOn, busy), func(t *testing.T) {
				ctx := t.Context()
				limits := billing.ModelFreeLimits{}
				if freeOn {
					limits = billing.ModelFreeLimits{PersonMicros: 100_000, ServiceMicros: 300_000, Calls: 4, CallsPerMinute: 20, MaxOutputTokens: 16000}
				}
				r := newFreeRig(t, limits)
				other := newLedger(openTestDB(t), billing.Options{Now: r.clk.Now})
				other.SetModelFree(limits)
				u := r.user("credit-review@example.com")
				if freeOn {
					if h, code := r.reserve(r.ws, u, "use-free", 100_000, 1); code != "" || h.FreeMicros != 100_000 {
						t.Fatalf("seed %v %+v", code, h)
					}
					r.settle(r.ws, u, "use-free", 100_000)
				}
				if _, err := r.l.TopUp(ctx, r.ws, 50_000, "", billing.Actor{}, ""); err != nil {
					t.Fatal(err)
				}
				if busy > 0 {
					if h, code := r.reserve(r.ws, u, "first", busy, 1); code != "" || h.Micros != busy {
						t.Fatalf("first %v %+v", code, h)
					}
				}
				const need = 41_000
				second, a := other.ReserveModel(ctx, r.ws, u, "", "second", 150_000, need)
				t.Logf("code=%s held=%d message=%s", a.Code, second.Micros, a.Message)
				if busy > 0 {
					if a.Allowed || a.Code != billing.CodeRateLimited {
						t.Fatalf("not a temporary refusal: %+v", a)
					}
					if err := r.l.ReleaseModel(ctx, r.ws, "first"); err != nil {
						t.Fatal(err)
					}
					second, a = other.ReserveModel(ctx, r.ws, u, "", "second", 150_000, need)
				}
				if !a.Allowed || second.Micros != 50_000 {
					t.Fatalf("after release: %+v %+v", second, a)
				}
				if charged := r.settle(r.ws, u, "second", 45_000); charged != 45_000 {
					t.Fatalf("paid %d", charged)
				}
				if _, last := other.ReserveModel(ctx, r.ws, u, "", "third", 150_000, need); last.Allowed || last.Code != billing.CodeOutOfCredits {
					t.Fatalf("true shortage: %+v", last)
				}
			})
		}
	}
}
