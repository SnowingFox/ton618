package billing

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
)

// Where a workspace pays through Stripe, its dates are ours (TON-646). Stripe counts like periods.go: from an anchor, and an
// anchor on the 31st renews on the last day of a shorter month.

// stripePeriod is what Stripe says about a subscription that runs.
type stripePeriod struct {
	anchor     time.Time
	start, end time.Time // the period that is paid
	yearly     bool
}

// month is the part of it that our period is, at now: what a plan includes is given every month, also when a year is paid. A
// monthly period that Stripe made longer or shorter stays as it is.
func (p stripePeriod) month(now time.Time) (start, end time.Time) {
	if !p.yearly {
		return p.start, p.end
	}
	n := monthsTo(p.anchor, now)
	start, end = addMonths(p.anchor, n-1), addMonths(p.anchor, n)
	if start.Before(p.start) {
		start = p.start
	}
	if end.After(p.end) {
		end = p.end
	}
	return start, end
}

// subscriptionPeriod asks Stripe for a subscription as it is now: events can come late and in any order. nil: it doesn't run.
func (c *StripeClient) subscriptionPeriod(ctx context.Context, id string) (*stripePeriod, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL()+"/v1/subscriptions/"+url.PathEscape(id), nil)
	if err != nil {
		return nil, fmt.Errorf("stripe request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.Config.SecretKey))
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("stripe read a subscription: %w", err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("stripe read a subscription: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("stripe read a subscription: status %d", resp.StatusCode)
	}
	type dates struct {
		Start int64 `json:"current_period_start"`
		End   int64 `json:"current_period_end"`
	}
	var sub struct {
		Status string `json:"status"`
		Anchor int64  `json:"billing_cycle_anchor"`
		dates         // API versions before 2025-03-31; since then they are on the items
		Items  struct {
			Data []struct {
				dates
				Price struct {
					Recurring struct {
						Interval string `json:"interval"`
					} `json:"recurring"`
				} `json:"price"`
			} `json:"data"`
		} `json:"items"`
	}
	if err := json.Unmarshal(body, &sub); err != nil {
		return nil, fmt.Errorf("stripe decode a subscription: %w", err)
	}
	yearly := false
	if len(sub.Items.Data) > 0 {
		item := sub.Items.Data[0]
		if yearly = item.Price.Recurring.Interval == "year"; sub.End == 0 {
			sub.dates = item.dates
		}
	}
	if sub.Status != "active" && sub.Status != "trialing" {
		return nil, nil
	}
	if sub.Anchor <= 0 || sub.Start <= 0 || sub.End <= sub.Start {
		return nil, errors.New("stripe: a subscription without its dates")
	}
	at := func(s int64) time.Time { return time.Unix(s, 0).UTC() }
	return &stripePeriod{anchor: at(sub.Anchor), start: at(sub.Start), end: at(sub.End), yearly: yearly}, nil
}

// periodAtCheckout is subscriptionPeriod for a plan that was just paid. When Stripe can't say it, the plan begins now: who has
// paid doesn't wait for it. The next event about the subscription brings the dates.
func (c *StripeClient) periodAtCheckout(ctx context.Context, id string) *stripePeriod {
	if !c.Enabled() {
		return nil
	}
	p, err := c.subscriptionPeriod(ctx, id)
	if err != nil {
		log.Printf("billing: a plan begins without the dates of stripe: %s", errkind.Of(err))
	}
	return p
}

// sameStripePeriod: Stripe's clock and ours differ a little, and an account from before this rule began when the event came in.
const sameStripePeriod = 24 * time.Hour

// followStripe gives the account the dates of its subscription. A period that Stripe began since ours did is a new one, with
// all that the plan includes. Else only the end moves: what was used stays used.
func (l *Ledger) followStripe(ctx context.Context, workspaceID, subscriptionID string, p stripePeriod) error {
	changed := false
	err := l.withAccount(ctx, workspaceID, func(tx *db.BillingTx, a *db.BillingAccount, plan *db.BillingPlan, now time.Time) error {
		start, end := p.month(now)
		if a.StripeSubscriptionID != subscriptionID || start.After(now) || !end.After(now) {
			return nil // another subscription, or Stripe has not renewed it yet
		}
		changed = a.PeriodAnchor == nil || !a.PeriodAnchor.Equal(p.anchor) || !a.PeriodEnd.Equal(end)
		a.PeriodAnchor = &p.anchor
		if start.Sub(a.PeriodStart) >= sameStripePeriod {
			return l.startPeriod(ctx, tx, a, *plan, start, end, now)
		}
		a.PeriodEnd = end
		return nil
	})
	if err == nil && changed {
		l.notify(workspaceID)
	}
	return err
}

type stripeSubscription struct {
	ID       string            `json:"id"`
	Customer stripeID          `json:"customer"`
	Metadata map[string]string `json:"metadata"`
}

// subscriptionAccount is the account that an event about a subscription is for, or nil.
func (l *Ledger) subscriptionAccount(ctx context.Context, raw json.RawMessage) (sub stripeSubscription, acct *db.BillingAccount, err error) {
	if err := json.Unmarshal(raw, &sub); err != nil {
		return sub, nil, fmt.Errorf("stripe: decode subscription: %w", err)
	}
	find := func(key string, get func(context.Context, string) (db.BillingAccount, error)) error {
		if key = strings.TrimSpace(key); acct != nil || key == "" {
			return nil
		}
		a, err := get(ctx, key)
		if err == nil {
			acct = &a
		} else if !errors.Is(err, db.ErrNotFound) {
			return err
		}
		return nil
	}
	if err := find(string(sub.Customer), l.store.GetBillingAccountByStripeCustomer); err != nil {
		return sub, nil, err
	}
	return sub, acct, find(sub.Metadata["workspace_id"], l.store.GetBillingAccount)
}

// handleSubscriptionUpdated: Stripe has renewed a subscription, or moved its dates.
func (c *StripeClient) handleSubscriptionUpdated(ctx context.Context, ledger *Ledger, raw json.RawMessage) error {
	sub, acct, err := ledger.subscriptionAccount(ctx, raw)
	if err != nil || acct == nil || sub.ID == "" || acct.StripeSubscriptionID != sub.ID || !c.Enabled() {
		return err // before its checkout is completed, nobody has it: that reads the dates itself
	}
	p, err := c.subscriptionPeriod(ctx, sub.ID)
	if err != nil || p == nil {
		return err // Stripe sends the event again after an error
	}
	return ledger.followStripe(ctx, acct.WorkspaceID, sub.ID, *p)
}

func (c *StripeClient) handleSubscriptionDeleted(ctx context.Context, ledger *Ledger, eventID string, raw json.RawMessage) error {
	sub, acct, err := ledger.subscriptionAccount(ctx, raw)
	if err != nil || acct == nil {
		return err
	}
	if acct.StripeSubscriptionID != "" && sub.ID != "" && acct.StripeSubscriptionID != sub.ID {
		return nil
	}
	if _, err := ledger.ChangePlan(ctx, acct.WorkspaceID, PlanFree, Actor{Kind: "stripe", ID: eventID}); err != nil {
		return err
	}
	return ledger.ClearStripeSubscription(ctx, acct.WorkspaceID, sub.ID)
}
