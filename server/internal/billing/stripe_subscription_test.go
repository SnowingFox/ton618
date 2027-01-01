package billing

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
)

// paying is a workspace that pays through a stand-in for Stripe.
type paying struct {
	t        *testing.T
	store    *db.DB
	l        *Ledger
	c        *StripeClient
	ws, sub  string
	now      time.Time
	interval string
	answer   atomic.Value // what Stripe says about the subscription; "" = it is away
}

func newPaying(t *testing.T, now time.Time) *paying {
	p := &paying{t: t, store: openStripeTestDB(t), sub: "sub_" + uuid.NewString()[:8], now: now, interval: "month"}
	p.ws = newStripeTestWorkspace(t, p.store)
	if _, err := p.store.Pool().Exec(context.Background(), `DELETE FROM billing_accounts WHERE workspace_id = $1`, p.ws); err != nil {
		t.Fatal(err)
	}
	p.answer.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body := p.answer.Load().(string)
		if r.Method != http.MethodGet || r.URL.Path != "/v1/subscriptions/"+p.sub || r.Header.Get("Authorization") != "Bearer sk_test_dates" || body == "" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	clock := func() time.Time { return p.now }
	p.l = NewLedger(p.store, Options{StripeConfigured: true, Now: clock, Sizes: []Size{{ID: "small", Label: "Small", MemoryGB: 4, MachineMinutesPerMinute: 1, MinPlan: PlanLite}}})
	p.c = NewStripeClient(config.StripeConfig{SecretKey: "sk_test_dates", WebhookSecret: "whsec_dates"}, p.store)
	p.c.BaseURL, p.c.Now = srv.URL, clock
	return p
}

// says sets what Stripe answers, in the shape since 2025-03-31, or the one before.
func (p *paying) says(status string, old bool, anchor, start, end time.Time) {
	dates := fmt.Sprintf(`"current_period_start":%d,"current_period_end":%d`, start.Unix(), end.Unix())
	price := fmt.Sprintf(`"price":{"recurring":{"interval":%q}}`, p.interval)
	if old {
		dates += `,"items":{"data":[{` + price + `}]}`
	} else {
		dates = `"items":{"data":[{` + dates + `,` + price + `}]}`
	}
	p.answer.Store(fmt.Sprintf(`{"id":%q,"status":%q,"billing_cycle_anchor":%d,%s}`, p.sub, status, anchor.Unix(), dates))
}

func (p *paying) event(kind string, object map[string]any) error {
	p.t.Helper()
	payload, err := json.Marshal(map[string]any{"id": "evt_" + uuid.NewString(), "type": kind, "data": map[string]any{"object": object}})
	if err != nil {
		p.t.Fatal(err)
	}
	return p.c.HandleWebhook(context.Background(), p.l, payload, signStripePayload("whsec_dates", p.now, payload))
}

func (p *paying) buys(interval string) {
	p.t.Helper()
	if err := p.event("checkout.session.completed", map[string]any{"id": "cs_1", "mode": "subscription", "payment_status": "paid", "amount_total": 10000, "currency": "usd",
		"customer": "cus_" + p.ws, "subscription": p.sub, "metadata": map[string]any{"workspace_id": p.ws, "kind": "plan_subscription", "plan_id": "pro", "interval": interval}}); err != nil {
		p.t.Fatal(err)
	}
}

func (p *paying) renewed() error {
	return p.event("customer.subscription.updated", map[string]any{"id": p.sub, "customer": "cus_" + p.ws})
}

func (p *paying) want(when string, start, end time.Time, used int64, grants int) {
	p.t.Helper()
	a, err := p.l.GetAccount(context.Background(), p.ws)
	if err != nil {
		p.t.Fatal(err)
	}
	var n int
	if err := p.store.Pool().QueryRow(context.Background(), `SELECT COUNT(*) FROM billing_ledger WHERE workspace_id = $1 AND entry_type = 'plan_grant'`, p.ws).Scan(&n); err != nil {
		p.t.Fatal(err)
	}
	if a.PlanID != PlanPro || !a.PeriodStart.Equal(start) || !a.PeriodEnd.Equal(end) || a.MachineMinutesUsed != used || n != grants {
		p.t.Fatalf("%s: %s, %s to %s, %d minutes used, %d grants; want %s to %s, %d, %d", when, a.PlanID, a.PeriodStart, a.PeriodEnd, a.MachineMinutesUsed, n, start, end, used, grants)
	}
}

func (p *paying) use(minutes int64) {
	p.t.Helper()
	if err := p.l.RecordMachineUsage(context.Background(), MachineUsage{WorkspaceID: p.ws, MachineID: "m", Size: "small", AwakeSeconds: minutes * 60, IdempotencyKey: uuid.NewString()}); err != nil {
		p.t.Fatal(err)
	}
}

func day(m time.Month, d, h int) time.Time { return time.Date(2027, m, d, h, 0, 0, 0, time.UTC) }

// The dates of the subscription count, not the moment when its event came in, and a renewal gives the included part once.
func TestStripeDatesWin(t *testing.T) {
	for _, old := range []bool{false, true} {
		t.Run(fmt.Sprintf("dates on the subscription=%t", old), func(t *testing.T) {
			p := newPaying(t, day(1, 31, 10))
			p.says("active", old, day(1, 31, 9), day(1, 31, 9), day(2, 28, 9))
			p.buys("monthly")
			p.want("bought", day(1, 31, 9), day(2, 28, 9), 0, 1)
			p.use(5)
			for range 2 { // events come twice, and some are about something else
				if err := p.renewed(); err != nil {
					t.Fatal(err)
				}
			}
			p.want("nothing new", day(1, 31, 9), day(2, 28, 9), 5, 1)

			p.now = day(2, 28, 11) // ours has begun by itself before the event comes in
			p.says("active", old, day(1, 31, 9), day(2, 28, 9), day(3, 31, 9))
			p.use(7)
			for range 2 {
				if err := p.renewed(); err != nil {
					t.Fatal(err)
				}
			}
			p.want("renewed", day(2, 28, 9), day(3, 31, 9), 7, 2)
			p.now = day(3, 31, 9)
			p.want("without an event", day(3, 31, 9), day(4, 30, 9), 0, 3)
		})
	}
}

// Stripe moves the day on which it renews: its period counts from then on.
func TestStripeMovesItsDates(t *testing.T) {
	p := newPaying(t, day(1, 10, 9))
	p.says("active", false, day(1, 10, 9), day(1, 10, 9), day(2, 10, 9))
	p.buys("monthly")
	p.use(5)
	p.says("active", false, day(2, 20, 9), day(1, 10, 9), day(2, 20, 9)) // the same period, longer
	if err := p.renewed(); err != nil {
		t.Fatal(err)
	}
	p.want("a later end", day(1, 10, 9), day(2, 20, 9), 5, 1)
	p.now = day(2, 1, 9)
	p.says("active", false, day(2, 1, 9), day(2, 1, 9), day(3, 1, 9)) // a new one before the old one ended
	if err := p.renewed(); err != nil {
		t.Fatal(err)
	}
	p.want("a new period", day(2, 1, 9), day(3, 1, 9), 0, 2)
	p.now = day(4, 5, 9)
	p.want("then by itself", day(4, 1, 9), day(5, 1, 9), 0, 3)
}

// A year that is paid at once still has its included part every month.
func TestAPaidYearHasMonths(t *testing.T) {
	p := newPaying(t, day(1, 31, 9))
	p.interval = "year"
	year := day(1, 31, 9).AddDate(1, 0, 0)
	p.says("active", false, day(1, 31, 9), day(1, 31, 9), year)
	p.buys("annual")
	p.want("bought", day(1, 31, 9), day(2, 28, 9), 0, 1)
	p.now = day(5, 2, 9)
	if err := p.renewed(); err != nil {
		t.Fatal(err)
	}
	p.want("in May", day(4, 30, 9), day(5, 31, 9), 0, 2)
}

// Stripe doesn't answer: who has paid has the plan at once, and the next event brings the dates.
func TestStripeIsAwayAtTheCheckout(t *testing.T) {
	p := newPaying(t, day(1, 31, 10))
	p.buys("monthly")
	p.want("bought", day(1, 31, 10), day(2, 28, 10), 0, 1)
	if err := p.renewed(); err == nil || strings.Contains(err.Error(), p.sub) {
		t.Fatalf("an event that could not be handled: %v, want an error, so that Stripe sends it again", err)
	}
	p.use(5)
	p.says("active", false, day(1, 31, 9), day(1, 31, 9), day(2, 28, 9))
	if err := p.renewed(); err != nil {
		t.Fatal(err)
	}
	p.want("with its dates", day(1, 31, 10), day(2, 28, 9), 5, 1)
	p.now = day(2, 28, 9)
	p.want("the next one", day(2, 28, 9), day(3, 31, 9), 0, 2)
}

// What isn't paid, or belongs to another subscription, changes nothing.
func TestOtherStripeEventsChangeNothing(t *testing.T) {
	p := newPaying(t, day(1, 10, 9))
	p.says("active", false, day(1, 10, 9), day(1, 10, 9), day(2, 10, 9))
	p.buys("monthly")
	p.says("past_due", false, day(1, 5, 9), day(1, 5, 9), day(2, 5, 9))
	if err := p.renewed(); err != nil {
		t.Fatal(err)
	}
	p.says("active", false, day(1, 5, 9), day(1, 5, 9), day(2, 5, 9))
	for _, object := range []map[string]any{
		{"id": "sub_other", "customer": "cus_" + p.ws},
		{"id": p.sub, "customer": "cus_nobody"},
		{"customer": "cus_" + p.ws},
	} {
		if err := p.event("customer.subscription.updated", object); err != nil {
			t.Fatal(err)
		}
	}
	p.want("unchanged", day(1, 10, 9), day(2, 10, 9), 0, 1)
}
