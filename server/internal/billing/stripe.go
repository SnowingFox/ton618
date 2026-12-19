package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
)

const (
	// DefaultStripeBaseURL is the production Stripe REST API origin.
	DefaultStripeBaseURL = "https://api.stripe.com"
	// DefaultWebhookTolerance is the default maximum age/skew accepted for Stripe-Signature timestamps.
	DefaultWebhookTolerance = 5 * time.Minute
	// MinCreditsCheckoutMicros is the minimum one-time Stripe credits purchase ($5.00 = 500 cents).
	MinCreditsCheckoutMicros int64 = 5 * MicrosPerUSD
)

var (
	ErrStripeNotConfigured = errors.New("stripe is not configured")
	ErrStripeSignature     = errors.New("invalid stripe webhook signature")
	ErrPlanNotPurchasable  = errors.New("plan cannot be purchased via stripe checkout")
)

// StripeClient talks to the Stripe REST API (Checkout Sessions & Billing Portal) and verifies
// incoming Stripe webhooks using only the Go standard library (net/http + crypto/hmac).
type StripeClient struct {
	Config     config.StripeConfig
	BaseURL    string       // optional; defaults to DefaultStripeBaseURL
	HTTPClient *http.Client // optional; defaults to 15s timeout client
	Store      *db.DB       // optional; used to look up billing_plans monthly prices when Price IDs are unset
	Now        func() time.Time
}

// NewStripeClient creates a StripeClient from cfg. store is optional; when provided,
// CreatePlanCheckout reads billing_plans.monthly_price_micros if explicit Stripe Price IDs
// are not set.
func NewStripeClient(cfg config.StripeConfig, store *db.DB) *StripeClient {
	return &StripeClient{
		Config:     cfg,
		BaseURL:    DefaultStripeBaseURL,
		HTTPClient: &http.Client{Timeout: 15 * time.Second},
		Store:      store,
		Now:        time.Now,
	}
}

// Enabled reports whether a Stripe secret key is configured.
func (c *StripeClient) Enabled() bool {
	return c != nil && strings.TrimSpace(c.Config.SecretKey) != ""
}

func (c *StripeClient) baseURL() string {
	if u := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/"); u != "" {
		return u
	}
	return DefaultStripeBaseURL
}

func (c *StripeClient) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return &http.Client{Timeout: 15 * time.Second}
}

func (c *StripeClient) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

type stripeAPIError struct {
	Error *struct {
		Type    string `json:"type"`
		Code    string `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func (c *StripeClient) postForm(ctx context.Context, path string, form url.Values, out any) error {
	if !c.Enabled() {
		return ErrStripeNotConfigured
	}
	endpoint := c.baseURL() + path
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return fmt.Errorf("stripe request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+strings.TrimSpace(c.Config.SecretKey))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("stripe request %s: %w", path, err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("stripe read response %s: %w", path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var apiErr stripeAPIError
		if json.Unmarshal(body, &apiErr) == nil && apiErr.Error != nil && apiErr.Error.Message != "" {
			return fmt.Errorf("stripe %s (%d): %s", path, resp.StatusCode, apiErr.Error.Message)
		}
		return fmt.Errorf("stripe %s (%d): %s", path, resp.StatusCode, strings.TrimSpace(string(body)))
	}
	if out != nil {
		if err := json.Unmarshal(body, out); err != nil {
			return fmt.Errorf("stripe decode %s: %w", path, err)
		}
	}
	return nil
}

// CreateCreditsCheckout creates a one-time Stripe Checkout Session (mode=payment) to top up
// workspace prepaid credits. Minimum purchase is $5 (500 cents).
func (c *StripeClient) CreateCreditsCheckout(ctx context.Context, workspaceID, customerID, customerEmail string, amountMicros int64, successURL, cancelURL string) (string, error) {
	if !c.Enabled() {
		return "", ErrStripeNotConfigured
	}
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID == "" {
		return "", errors.New("stripe: workspace id is required")
	}
	successURL = strings.TrimSpace(successURL)
	cancelURL = strings.TrimSpace(cancelURL)
	if successURL == "" || cancelURL == "" {
		return "", errors.New("stripe: success and cancel URLs are required")
	}
	cents := amountMicros / 10_000
	if amountMicros < MinCreditsCheckoutMicros || cents < 500 || amountMicros > MaxTopUpMicros {
		return "", fmt.Errorf("%w: credits purchase must be between %s and %s",
			ErrInvalidAmount, formatUSD(MinCreditsCheckoutMicros), formatUSD(MaxTopUpMicros))
	}
	chargedMicros := cents * 10_000

	form := url.Values{}
	form.Set("mode", "payment")
	form.Set("success_url", successURL)
	form.Set("cancel_url", cancelURL)
	form.Set("client_reference_id", workspaceID)
	form.Set("metadata[workspace_id]", workspaceID)
	form.Set("metadata[kind]", "credits_topup")
	form.Set("metadata[amount_micros]", strconv.FormatInt(chargedMicros, 10))
	form.Set("line_items[0][quantity]", "1")
	form.Set("line_items[0][price_data][currency]", "usd")
	form.Set("line_items[0][price_data][unit_amount]", strconv.FormatInt(cents, 10))
	form.Set("line_items[0][price_data][product_data][name]", "Galaxia Credits")
	form.Set("line_items[0][price_data][product_data][description]", fmt.Sprintf("Prepaid usage credits (%s)", formatUSD(chargedMicros)))

	customerID = strings.TrimSpace(customerID)
	customerEmail = strings.TrimSpace(customerEmail)
	if customerID != "" {
		form.Set("customer", customerID)
	} else {
		form.Set("customer_creation", "always")
		if customerEmail != "" {
			form.Set("customer_email", customerEmail)
		}
	}

	var resp struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if err := c.postForm(ctx, "/v1/checkout/sessions", form, &resp); err != nil {
		return "", err
	}
	if resp.URL == "" {
		return "", errors.New("stripe: checkout session returned empty URL")
	}
	return resp.URL, nil
}

// defaultPlanPricing mirrors 014_billing.sql so CreatePlanCheckout works cleanly even when
// Store is nil (e.g. unit tests) and explicit Stripe Price IDs are unset.
var defaultPlanPricing = map[string]struct {
	name               string
	monthlyPriceMicros int64
}{
	PlanFree:       {name: "Free", monthlyPriceMicros: 0},
	PlanLite:       {name: "Lite", monthlyPriceMicros: 20_000_000},
	PlanPro:        {name: "Pro", monthlyPriceMicros: 100_000_000},
	PlanMax:        {name: "Max", monthlyPriceMicros: 200_000_000},
	PlanEnterprise: {name: "Enterprise", monthlyPriceMicros: 0},
}

func (c *StripeClient) planPriceID(planID, interval string) string {
	switch planID {
	case PlanLite:
		if interval == IntervalAnnual {
			return strings.TrimSpace(c.Config.PriceLiteAnnual)
		}
		return strings.TrimSpace(c.Config.PriceLiteMonthly)
	case PlanPro:
		if interval == IntervalAnnual {
			return strings.TrimSpace(c.Config.PriceProAnnual)
		}
		return strings.TrimSpace(c.Config.PriceProMonthly)
	case PlanMax:
		if interval == IntervalAnnual {
			return strings.TrimSpace(c.Config.PriceMaxAnnual)
		}
		return strings.TrimSpace(c.Config.PriceMaxMonthly)
	default:
		return ""
	}
}

func (c *StripeClient) lookupPlanPrice(ctx context.Context, planID string) (string, int64, error) {
	if c.Store != nil {
		p, err := c.Store.GetBillingPlan(ctx, planID)
		if errors.Is(err, db.ErrNotFound) {
			return "", 0, fmt.Errorf("%w: %q", ErrUnknownPlan, planID)
		}
		if err != nil {
			return "", 0, err
		}
		return p.Name, p.MonthlyPriceMicros, nil
	}
	def, ok := defaultPlanPricing[planID]
	if !ok {
		return "", 0, fmt.Errorf("%w: %q", ErrUnknownPlan, planID)
	}
	return def.name, def.monthlyPriceMicros, nil
}

// CreatePlanCheckout creates a Stripe Checkout Session (mode=subscription) for planID and
// interval ("monthly" or "annual"). When explicit Stripe Price IDs are configured in
// StripeConfig they are used directly; otherwise inline recurring price_data is derived from
// billing_plans monthly_price_micros with a 20% annual discount.
func (c *StripeClient) CreatePlanCheckout(ctx context.Context, workspaceID, customerID, customerEmail, planID, interval string, successURL, cancelURL string) (string, error) {
	if !c.Enabled() {
		return "", ErrStripeNotConfigured
	}
	workspaceID = strings.TrimSpace(workspaceID)
	if workspaceID == "" {
		return "", errors.New("stripe: workspace id is required")
	}
	successURL = strings.TrimSpace(successURL)
	cancelURL = strings.TrimSpace(cancelURL)
	if successURL == "" || cancelURL == "" {
		return "", errors.New("stripe: success and cancel URLs are required")
	}
	planID = strings.ToLower(strings.TrimSpace(planID))
	normInterval, err := normalizeBillingInterval(interval)
	if err != nil {
		return "", err
	}
	if normInterval == "" {
		normInterval = IntervalMonthly
	}

	form := url.Values{}
	form.Set("mode", "subscription")
	form.Set("success_url", successURL)
	form.Set("cancel_url", cancelURL)
	form.Set("client_reference_id", workspaceID)
	form.Set("metadata[workspace_id]", workspaceID)
	form.Set("metadata[kind]", "plan_subscription")
	form.Set("metadata[plan_id]", planID)
	form.Set("metadata[interval]", normInterval)
	form.Set("subscription_data[metadata][workspace_id]", workspaceID)
	form.Set("subscription_data[metadata][plan_id]", planID)
	form.Set("subscription_data[metadata][interval]", normInterval)
	form.Set("line_items[0][quantity]", "1")

	priceID := c.planPriceID(planID, normInterval)
	if priceID != "" {
		form.Set("line_items[0][price]", priceID)
		form.Set("metadata[price_id]", priceID)
	} else {
		name, monthlyMicros, err := c.lookupPlanPrice(ctx, planID)
		if err != nil {
			return "", err
		}
		if monthlyMicros <= 0 {
			return "", fmt.Errorf("%w: %q", ErrPlanNotPurchasable, planID)
		}
		stripeInterval := "month"
		unitAmount := monthlyMicros / 10_000
		if normInterval == IntervalAnnual {
			stripeInterval = "year"
			// 20% discount off 12 monthly payments.
			unitAmount = (monthlyMicros*12*80 + 500_000) / 1_000_000
		}
		form.Set("line_items[0][price_data][currency]", "usd")
		form.Set("line_items[0][price_data][unit_amount]", strconv.FormatInt(unitAmount, 10))
		form.Set("line_items[0][price_data][recurring][interval]", stripeInterval)
		form.Set("line_items[0][price_data][product_data][name]", fmt.Sprintf("Galaxia %s Plan", name))
	}

	customerID = strings.TrimSpace(customerID)
	customerEmail = strings.TrimSpace(customerEmail)
	if customerID != "" {
		form.Set("customer", customerID)
	} else if customerEmail != "" {
		form.Set("customer_email", customerEmail)
	}

	var resp struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if err := c.postForm(ctx, "/v1/checkout/sessions", form, &resp); err != nil {
		return "", err
	}
	if resp.URL == "" {
		return "", errors.New("stripe: checkout session returned empty URL")
	}
	return resp.URL, nil
}

// CreatePortalSession creates a Stripe Billing Portal session for customerID.
func (c *StripeClient) CreatePortalSession(ctx context.Context, customerID, returnURL string) (string, error) {
	if !c.Enabled() {
		return "", ErrStripeNotConfigured
	}
	customerID = strings.TrimSpace(customerID)
	returnURL = strings.TrimSpace(returnURL)
	if customerID == "" {
		return "", errors.New("stripe: customer id is required")
	}
	if returnURL == "" {
		return "", errors.New("stripe: return URL is required")
	}

	form := url.Values{}
	form.Set("customer", customerID)
	form.Set("return_url", returnURL)

	var resp struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	if err := c.postForm(ctx, "/v1/billing_portal/sessions", form, &resp); err != nil {
		return "", err
	}
	if resp.URL == "" {
		return "", errors.New("stripe: billing portal session returned empty URL")
	}
	return resp.URL, nil
}

// VerifyWebhookSignature validates a Stripe-Signature header (`t=<unix>,v1=<hex>`) using
// HMAC-SHA256 with constant-time compare and timestamp tolerance (defaults to 5m when <= 0).
func (c *StripeClient) VerifyWebhookSignature(payload []byte, sigHeader string, tolerance time.Duration) error {
	if c == nil || strings.TrimSpace(c.Config.WebhookSecret) == "" {
		return fmt.Errorf("%w: webhook secret not configured", ErrStripeSignature)
	}
	if strings.TrimSpace(sigHeader) == "" {
		return fmt.Errorf("%w: missing signature header", ErrStripeSignature)
	}
	if tolerance <= 0 {
		tolerance = DefaultWebhookTolerance
	}

	var tsRaw string
	var v1Sigs [][]byte
	for _, part := range strings.Split(sigHeader, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch k {
		case "t":
			if tsRaw == "" {
				tsRaw = v
			}
		case "v1":
			sigBytes, err := hex.DecodeString(v)
			if err == nil && len(sigBytes) > 0 {
				v1Sigs = append(v1Sigs, sigBytes)
			}
		}
	}
	if tsRaw == "" {
		return fmt.Errorf("%w: missing timestamp", ErrStripeSignature)
	}
	if len(v1Sigs) == 0 {
		return fmt.Errorf("%w: missing v1 signature", ErrStripeSignature)
	}
	unixSec, err := strconv.ParseInt(tsRaw, 10, 64)
	if err != nil {
		return fmt.Errorf("%w: invalid timestamp", ErrStripeSignature)
	}
	diff := c.now().Sub(time.Unix(unixSec, 0))
	if diff > tolerance || diff < -tolerance {
		return fmt.Errorf("%w: timestamp outside tolerance", ErrStripeSignature)
	}

	mac := hmac.New(sha256.New, []byte(strings.TrimSpace(c.Config.WebhookSecret)))
	mac.Write([]byte(tsRaw))
	mac.Write([]byte("."))
	mac.Write(payload)
	expected := mac.Sum(nil)

	for _, sig := range v1Sigs {
		if hmac.Equal(expected, sig) {
			return nil
		}
	}
	return fmt.Errorf("%w: signature mismatch", ErrStripeSignature)
}

// stripeID unmarshals either a JSON string ("cus_123"), null, or an expanded Stripe object ({"id": "cus_123"}).
type stripeID string

func (id *stripeID) UnmarshalJSON(b []byte) error {
	if len(b) == 0 || string(b) == "null" {
		*id = ""
		return nil
	}
	if b[0] == '"' {
		var s string
		if err := json.Unmarshal(b, &s); err != nil {
			return err
		}
		*id = stripeID(s)
		return nil
	}
	var obj struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(b, &obj); err != nil {
		return err
	}
	*id = stripeID(obj.ID)
	return nil
}

// HandleWebhook verifies the Stripe webhook signature, parses the event, and applies supported
// billing state transitions to ledger idempotently.
func (c *StripeClient) HandleWebhook(ctx context.Context, ledger *Ledger, payload []byte, sigHeader string) error {
	if ledger == nil {
		return errors.New("stripe: nil ledger")
	}
	if err := c.VerifyWebhookSignature(payload, sigHeader, DefaultWebhookTolerance); err != nil {
		return err
	}
	var ev struct {
		ID   string `json:"id"`
		Type string `json:"type"`
		Data struct {
			Object json.RawMessage `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(payload, &ev); err != nil {
		return fmt.Errorf("stripe: decode webhook event: %w", err)
	}
	if ev.Type == "" {
		return errors.New("stripe: webhook event missing type")
	}

	switch ev.Type {
	case "checkout.session.completed":
		return c.handleCheckoutCompleted(ctx, ledger, ev.ID, ev.Data.Object)
	case "customer.subscription.deleted":
		return c.handleSubscriptionDeleted(ctx, ledger, ev.ID, ev.Data.Object)
	default:
		return nil
	}
}

func (c *StripeClient) handleCheckoutCompleted(ctx context.Context, ledger *Ledger, eventID string, raw json.RawMessage) error {
	var sess struct {
		ID                string            `json:"id"`
		Mode              string            `json:"mode"`
		PaymentStatus     string            `json:"payment_status"`
		Customer          stripeID          `json:"customer"`
		Subscription      stripeID          `json:"subscription"`
		ClientReferenceID string            `json:"client_reference_id"`
		AmountTotal       int64             `json:"amount_total"`
		Currency          string            `json:"currency"`
		Metadata          map[string]string `json:"metadata"`
	}
	if err := json.Unmarshal(raw, &sess); err != nil {
		return fmt.Errorf("stripe: decode checkout session: %w", err)
	}
	// Only a session Stripe reports as paid grants anything: "unpaid" (async methods still
	// pending), "no_payment_required" and a missing status are ignored.
	if sess.PaymentStatus != "paid" {
		return nil
	}
	kind := strings.TrimSpace(sess.Metadata["kind"])
	wsID := strings.TrimSpace(sess.Metadata["workspace_id"])
	if wsID == "" {
		wsID = strings.TrimSpace(sess.ClientReferenceID)
	}
	customerID := strings.TrimSpace(string(sess.Customer))
	subscriptionID := strings.TrimSpace(string(sess.Subscription))
	actor := Actor{Kind: "stripe", ID: eventID}

	switch kind {
	case "credits_topup":
		if wsID == "" {
			return errors.New("stripe: credits_topup checkout missing workspace_id")
		}
		if sess.Mode != "payment" {
			return fmt.Errorf("stripe: credits_topup checkout has mode %q, want payment", sess.Mode)
		}
		// Credit what was charged: amount_total (USD cents) bounds the metadata amount, so a
		// discounted or altered session never credits more than Stripe collected.
		if !strings.EqualFold(strings.TrimSpace(sess.Currency), "usd") {
			return fmt.Errorf("%w: credits_topup currency %q, want usd", ErrInvalidAmount, sess.Currency)
		}
		if sess.AmountTotal <= 0 || sess.AmountTotal > MaxTopUpMicros/10_000 {
			return fmt.Errorf("%w: credits_topup amount_total %d out of range", ErrInvalidAmount, sess.AmountTotal)
		}
		amountMicros := sess.AmountTotal * 10_000
		if rawAmt := strings.TrimSpace(sess.Metadata["amount_micros"]); rawAmt != "" {
			n, err := strconv.ParseInt(rawAmt, 10, 64)
			if err != nil || n <= 0 {
				return fmt.Errorf("%w: invalid amount_micros %q", ErrInvalidAmount, rawAmt)
			}
			amountMicros = min(amountMicros, n)
		}
		// One credit per paid session, whichever event delivers it.
		idemKey := "stripe:" + eventID
		if sess.ID != "" {
			idemKey = "stripe:session:" + sess.ID
		}
		if _, err := ledger.TopUp(ctx, wsID, amountMicros, "Stripe credits purchase", actor, idemKey); err != nil {
			return err
		}
		if customerID != "" {
			if err := ledger.SetStripeLink(ctx, wsID, customerID, "", "", ""); err != nil {
				return err
			}
		}
		return nil

	case "plan_subscription":
		if wsID == "" {
			return errors.New("stripe: plan_subscription checkout missing workspace_id")
		}
		if sess.Mode != "subscription" || subscriptionID == "" {
			return fmt.Errorf("stripe: plan_subscription checkout has mode %q (subscription %q), want a subscription", sess.Mode, subscriptionID)
		}
		if !strings.EqualFold(strings.TrimSpace(sess.Currency), "usd") || sess.AmountTotal <= 0 {
			return fmt.Errorf("%w: plan_subscription charged %d %q, want a positive usd amount", ErrInvalidAmount, sess.AmountTotal, sess.Currency)
		}
		planID := strings.ToLower(strings.TrimSpace(sess.Metadata["plan_id"]))
		if planID == "" {
			return fmt.Errorf("%w: plan_subscription checkout missing plan_id", ErrUnknownPlan)
		}
		// Only the self-serve paid tiers are sold through Checkout (never free or enterprise).
		if planID != PlanLite && planID != PlanPro && planID != PlanMax {
			return fmt.Errorf("%w: %q", ErrPlanNotPurchasable, planID)
		}
		interval := strings.TrimSpace(sess.Metadata["interval"])
		priceID := strings.TrimSpace(sess.Metadata["price_id"])
		if priceID == "" {
			normInterval, _ := normalizeBillingInterval(interval)
			if normInterval == "" {
				normInterval = IntervalMonthly
			}
			priceID = c.planPriceID(planID, normInterval)
		}
		if _, err := ledger.ChangePlan(ctx, wsID, planID, actor); err != nil {
			return err
		}
		return ledger.SetStripeLink(ctx, wsID, customerID, subscriptionID, priceID, interval)

	default:
		return nil
	}
}

func (c *StripeClient) handleSubscriptionDeleted(ctx context.Context, ledger *Ledger, eventID string, raw json.RawMessage) error {
	var sub struct {
		ID       string            `json:"id"`
		Customer stripeID          `json:"customer"`
		Status   string            `json:"status"`
		Metadata map[string]string `json:"metadata"`
	}
	if err := json.Unmarshal(raw, &sub); err != nil {
		return fmt.Errorf("stripe: decode subscription: %w", err)
	}
	customerID := strings.TrimSpace(string(sub.Customer))
	var wsID string
	var storedSubID string
	if customerID != "" {
		acct, err := ledger.store.GetBillingAccountByStripeCustomer(ctx, customerID)
		if err == nil {
			wsID = acct.WorkspaceID
			storedSubID = acct.StripeSubscriptionID
		} else if !errors.Is(err, db.ErrNotFound) {
			return err
		}
	}
	if wsID == "" {
		if metaWS := strings.TrimSpace(sub.Metadata["workspace_id"]); metaWS != "" {
			acct, err := ledger.store.GetBillingAccount(ctx, metaWS)
			if err == nil {
				wsID = acct.WorkspaceID
				storedSubID = acct.StripeSubscriptionID
			} else if !errors.Is(err, db.ErrNotFound) {
				return err
			}
		}
	}
	if wsID == "" {
		return nil
	}
	if storedSubID != "" && sub.ID != "" && storedSubID != sub.ID {
		return nil
	}
	if _, err := ledger.ChangePlan(ctx, wsID, PlanFree, Actor{Kind: "stripe", ID: eventID}); err != nil {
		return err
	}
	return ledger.ClearStripeSubscription(ctx, wsID, sub.ID)
}
