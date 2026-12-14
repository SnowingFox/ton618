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
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

func signStripePayload(secret string, ts time.Time, payload []byte) string {
	tsStr := fmt.Sprintf("%d", ts.Unix())
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(tsStr))
	mac.Write([]byte("."))
	mac.Write(payload)
	return fmt.Sprintf("t=%s,v1=%s", tsStr, hex.EncodeToString(mac.Sum(nil)))
}

func TestStripeClientEnabled(t *testing.T) {
	var nilClient *StripeClient
	if nilClient.Enabled() {
		t.Fatal("nil client should not be enabled")
	}
	empty := NewStripeClient(config.StripeConfig{}, nil)
	if empty.Enabled() {
		t.Fatal("empty config should not be enabled")
	}
	live := NewStripeClient(config.StripeConfig{SecretKey: "sk_test_123"}, nil)
	if !live.Enabled() {
		t.Fatal("client with secret key should be enabled")
	}
}

func TestVerifyWebhookSignature(t *testing.T) {
	now := time.Date(2026, 12, 11, 15, 0, 0, 0, time.UTC)
	secret := "whsec_test_secret_123"
	payload := []byte(`{"id":"evt_1","type":"checkout.session.completed"}`)

	client := NewStripeClient(config.StripeConfig{WebhookSecret: secret}, nil)
	client.Now = func() time.Time { return now }

	t.Run("valid signature", func(t *testing.T) {
		sig := signStripePayload(secret, now.Add(-30*time.Second), payload)
		if err := client.VerifyWebhookSignature(payload, sig, 5*time.Minute); err != nil {
			t.Fatalf("expected valid signature, got %v", err)
		}
	})

	t.Run("valid with rotated multiple v1 signatures", func(t *testing.T) {
		validSig := signStripePayload(secret, now, payload)
		// Prepend an old rotated signature and a v0 legacy signature.
		_, rest, _ := strings.Cut(validSig, ",")
		header := fmt.Sprintf("t=%d,v1=deadbeef,v0=cafebabe,%s", now.Unix(), rest)
		if err := client.VerifyWebhookSignature(payload, header, 0); err != nil {
			t.Fatalf("expected rotated signature to verify, got %v", err)
		}
	})

	t.Run("wrong secret", func(t *testing.T) {
		sig := signStripePayload("whsec_wrong_secret", now, payload)
		err := client.VerifyWebhookSignature(payload, sig, 5*time.Minute)
		if !errors.Is(err, ErrStripeSignature) {
			t.Fatalf("expected ErrStripeSignature, got %v", err)
		}
	})

	t.Run("tampered payload", func(t *testing.T) {
		sig := signStripePayload(secret, now, payload)
		tampered := []byte(`{"id":"evt_1","type":"checkout.session.completed","tampered":true}`)
		err := client.VerifyWebhookSignature(tampered, sig, 5*time.Minute)
		if !errors.Is(err, ErrStripeSignature) {
			t.Fatalf("expected ErrStripeSignature for tampered payload, got %v", err)
		}
	})

	t.Run("expired timestamp", func(t *testing.T) {
		sig := signStripePayload(secret, now.Add(-6*time.Minute), payload)
		err := client.VerifyWebhookSignature(payload, sig, 5*time.Minute)
		if !errors.Is(err, ErrStripeSignature) {
			t.Fatalf("expected ErrStripeSignature for expired timestamp, got %v", err)
		}
	})

	t.Run("future timestamp outside tolerance", func(t *testing.T) {
		sig := signStripePayload(secret, now.Add(6*time.Minute), payload)
		err := client.VerifyWebhookSignature(payload, sig, 5*time.Minute)
		if !errors.Is(err, ErrStripeSignature) {
			t.Fatalf("expected ErrStripeSignature for future timestamp, got %v", err)
		}
	})

	t.Run("missing or malformed headers", func(t *testing.T) {
		for _, h := range []string{"", "t=abc,v1=deadbeef", "v1=deadbeef", "t=123456"} {
			if err := client.VerifyWebhookSignature(payload, h, 5*time.Minute); !errors.Is(err, ErrStripeSignature) {
				t.Fatalf("header %q: expected ErrStripeSignature, got %v", h, err)
			}
		}
	})

	t.Run("missing webhook secret", func(t *testing.T) {
		unconfigured := NewStripeClient(config.StripeConfig{}, nil)
		sig := signStripePayload(secret, now, payload)
		if err := unconfigured.VerifyWebhookSignature(payload, sig, 5*time.Minute); !errors.Is(err, ErrStripeSignature) {
			t.Fatalf("expected ErrStripeSignature, got %v", err)
		}
	})
}

func TestCreateCreditsCheckout(t *testing.T) {
	var gotAuth, gotPath, gotContentType string
	var gotForm url.Values

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotPath = r.URL.Path
		gotContentType = r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		gotForm, _ = url.ParseQuery(string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"cs_test_credits","url":"https://checkout.stripe.com/c/pay/cs_test_credits"}`))
	}))
	defer srv.Close()

	client := NewStripeClient(config.StripeConfig{SecretKey: "sk_test_key"}, nil)
	client.BaseURL = srv.URL

	// New customer (no customerID): sends customer_creation=always + customer_email.
	checkoutURL, err := client.CreateCreditsCheckout(
		context.Background(), "ws-1", "", "owner@example.com",
		25_000_000, "https://app.test/ok", "https://app.test/cancel",
	)
	if err != nil {
		t.Fatalf("CreateCreditsCheckout: %v", err)
	}
	if checkoutURL != "https://checkout.stripe.com/c/pay/cs_test_credits" {
		t.Fatalf("checkoutURL = %q", checkoutURL)
	}
	if gotAuth != "Bearer sk_test_key" || gotPath != "/v1/checkout/sessions" || gotContentType != "application/x-www-form-urlencoded" {
		t.Fatalf("request headers/path mismatch: auth=%q path=%q ct=%q", gotAuth, gotPath, gotContentType)
	}
	want := map[string]string{
		"mode":                                 "payment",
		"success_url":                          "https://app.test/ok",
		"cancel_url":                           "https://app.test/cancel",
		"client_reference_id":                  "ws-1",
		"metadata[workspace_id]":               "ws-1",
		"metadata[kind]":                       "credits_topup",
		"metadata[amount_micros]":              "25000000",
		"line_items[0][quantity]":              "1",
		"line_items[0][price_data][currency]":  "usd",
		"line_items[0][price_data][unit_amount]": "2500",
		"customer_creation":                    "always",
		"customer_email":                       "owner@example.com",
	}
	for k, v := range want {
		if got := gotForm.Get(k); got != v {
			t.Errorf("form[%s] = %q, want %q", k, got, v)
		}
	}
	if gotForm.Get("customer") != "" {
		t.Errorf("unexpected customer when customerID empty: %q", gotForm.Get("customer"))
	}

	// Existing customer: sends customer, omits customer_email and customer_creation.
	_, err = client.CreateCreditsCheckout(
		context.Background(), "ws-1", "cus_existing", "owner@example.com",
		5_000_000, "https://app.test/ok", "https://app.test/cancel",
	)
	if err != nil {
		t.Fatalf("CreateCreditsCheckout existing customer: %v", err)
	}
	if gotForm.Get("customer") != "cus_existing" || gotForm.Get("customer_email") != "" || gotForm.Get("customer_creation") != "" {
		t.Fatalf("existing customer fields wrong: customer=%q email=%q creation=%q",
			gotForm.Get("customer"), gotForm.Get("customer_email"), gotForm.Get("customer_creation"))
	}
	if gotForm.Get("line_items[0][price_data][unit_amount]") != "500" {
		t.Fatalf("unit_amount for $5 = %q, want 500", gotForm.Get("line_items[0][price_data][unit_amount]"))
	}

	// Below $5 minimum must fail with ErrInvalidAmount.
	if _, err := client.CreateCreditsCheckout(context.Background(), "ws-1", "", "", 4_990_000, "https://a", "https://b"); !errors.Is(err, ErrInvalidAmount) {
		t.Fatalf("below $5 min: got %v, want ErrInvalidAmount", err)
	}
}

func TestCreatePlanCheckout(t *testing.T) {
	var gotForm url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/checkout/sessions" {
			http.Error(w, "wrong path", http.StatusNotFound)
			return
		}
		body, _ := io.ReadAll(r.Body)
		gotForm, _ = url.ParseQuery(string(body))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"cs_test_plan","url":"https://checkout.stripe.com/c/pay/cs_test_plan"}`))
	}))
	defer srv.Close()

	t.Run("configured stripe price IDs", func(t *testing.T) {
		client := NewStripeClient(config.StripeConfig{
			SecretKey:       "sk_test_plan",
			PriceProMonthly: "price_pro_mo",
			PriceProAnnual:  "price_pro_yr",
		}, nil)
		client.BaseURL = srv.URL

		u, err := client.CreatePlanCheckout(context.Background(), "ws-2", "cus_2", "", PlanPro, IntervalAnnual, "https://ok", "https://cancel")
		if err != nil {
			t.Fatalf("CreatePlanCheckout: %v", err)
		}
		if u != "https://checkout.stripe.com/c/pay/cs_test_plan" {
			t.Fatalf("url = %q", u)
		}
		want := map[string]string{
			"mode":                   "subscription",
			"customer":               "cus_2",
			"metadata[workspace_id]": "ws-2",
			"metadata[kind]":         "plan_subscription",
			"metadata[plan_id]":      "pro",
			"metadata[interval]":     "annual",
			"metadata[price_id]":     "price_pro_yr",
			"line_items[0][price]":   "price_pro_yr",
			"line_items[0][quantity]": "1",
		}
		for k, v := range want {
			if got := gotForm.Get(k); got != v {
				t.Errorf("form[%s] = %q, want %q", k, got, v)
			}
		}
		if gotForm.Get("line_items[0][price_data][unit_amount]") != "" {
			t.Errorf("should not send price_data when explicit price ID is set")
		}
	})

	t.Run("fallback inline recurring price_data with 20% annual discount", func(t *testing.T) {
		client := NewStripeClient(config.StripeConfig{SecretKey: "sk_test_plan"}, nil)
		client.BaseURL = srv.URL

		// Monthly Lite: $20/month -> 2000 cents, interval=month
		if _, err := client.CreatePlanCheckout(context.Background(), "ws-3", "", "a@b.com", PlanLite, IntervalMonthly, "https://ok", "https://cancel"); err != nil {
			t.Fatalf("monthly lite: %v", err)
		}
		if gotForm.Get("line_items[0][price_data][currency]") != "usd" ||
			gotForm.Get("line_items[0][price_data][unit_amount]") != "2000" ||
			gotForm.Get("line_items[0][price_data][recurring][interval]") != "month" ||
			gotForm.Get("customer_email") != "a@b.com" {
			t.Fatalf("monthly lite fallback mismatch: %v", gotForm)
		}

		// Annual Pro: $100/month * 12 * 0.80 = $960/year -> 96000 cents, interval=year
		if _, err := client.CreatePlanCheckout(context.Background(), "ws-3", "", "", PlanPro, IntervalAnnual, "https://ok", "https://cancel"); err != nil {
			t.Fatalf("annual pro: %v", err)
		}
		if gotForm.Get("line_items[0][price_data][unit_amount]") != "96000" ||
			gotForm.Get("line_items[0][price_data][recurring][interval]") != "year" ||
			gotForm.Get("metadata[interval]") != "annual" {
			t.Fatalf("annual pro fallback mismatch: %v", gotForm)
		}

		// Annual Max: $200/month * 12 * 0.80 = $1,920/year -> 192000 cents
		if _, err := client.CreatePlanCheckout(context.Background(), "ws-3", "", "", PlanMax, IntervalAnnual, "https://ok", "https://cancel"); err != nil {
			t.Fatalf("annual max: %v", err)
		}
		if gotForm.Get("line_items[0][price_data][unit_amount]") != "192000" {
			t.Fatalf("annual max unit_amount = %q, want 192000", gotForm.Get("line_items[0][price_data][unit_amount]"))
		}

		// Non-purchasable / invalid plans & intervals
		if _, err := client.CreatePlanCheckout(context.Background(), "ws-3", "", "", PlanFree, IntervalMonthly, "https://ok", "https://cancel"); !errors.Is(err, ErrPlanNotPurchasable) {
			t.Fatalf("free plan: got %v, want ErrPlanNotPurchasable", err)
		}
		if _, err := client.CreatePlanCheckout(context.Background(), "ws-3", "", "", "platinum", IntervalMonthly, "https://ok", "https://cancel"); !errors.Is(err, ErrUnknownPlan) {
			t.Fatalf("unknown plan: got %v, want ErrUnknownPlan", err)
		}
		if _, err := client.CreatePlanCheckout(context.Background(), "ws-3", "", "", PlanLite, "weekly", "https://ok", "https://cancel"); !errors.Is(err, ErrInvalidInterval) {
			t.Fatalf("invalid interval: got %v, want ErrInvalidInterval", err)
		}
	})
}

func TestCreatePortalSession(t *testing.T) {
	var gotPath string
	var gotForm url.Values
	statusCode := http.StatusOK
	respBody := `{"id":"bps_test_1","url":"https://billing.stripe.com/p/session/test_1"}`

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		gotForm, _ = url.ParseQuery(string(body))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(statusCode)
		_, _ = w.Write([]byte(respBody))
	}))
	defer srv.Close()

	client := NewStripeClient(config.StripeConfig{SecretKey: "sk_test_portal"}, nil)
	client.BaseURL = srv.URL

	portalURL, err := client.CreatePortalSession(context.Background(), "cus_123", "https://app.test/billing")
	if err != nil {
		t.Fatalf("CreatePortalSession: %v", err)
	}
	if portalURL != "https://billing.stripe.com/p/session/test_1" {
		t.Fatalf("portalURL = %q", portalURL)
	}
	if gotPath != "/v1/billing_portal/sessions" || gotForm.Get("customer") != "cus_123" || gotForm.Get("return_url") != "https://app.test/billing" {
		t.Fatalf("portal request mismatch: path=%q form=%v", gotPath, gotForm)
	}

	// Stripe API error propagates message cleanly.
	statusCode = http.StatusBadRequest
	respBody = `{"error":{"type":"invalid_request_error","message":"No such customer: cus_missing"}}`
	_, err = client.CreatePortalSession(context.Background(), "cus_missing", "https://app.test/billing")
	if err == nil || !strings.Contains(err.Error(), "No such customer: cus_missing") {
		t.Fatalf("expected Stripe error message, got %v", err)
	}
}

func TestUsageReportPropagatesAwakeSeconds(t *testing.T) {
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	rows := []db.BillingUsageRow{
		{Key: "2026-12-09", MachineMinutes: 8, AwakeSeconds: 125, MachineMicros: 0, ModelMicros: 3000, InputTokens: 100, OutputTokens: 20},
		{Key: "2026-12-10", MachineMinutes: 12, AwakeSeconds: 360, MachineMicros: 16660, ModelMicros: 5000, InputTokens: 200, OutputTokens: 40, BYOKTokens: 50},
	}

	report := buildUsageReport(from, to, "day", rows, map[string]string{})
	if len(report.Buckets) != 2 {
		t.Fatalf("buckets = %d, want 2", len(report.Buckets))
	}
	if report.Buckets[0].AwakeSeconds != 125 || report.Buckets[1].AwakeSeconds != 360 {
		t.Fatalf("bucket awakeSeconds = [%d, %d], want [125, 360]", report.Buckets[0].AwakeSeconds, report.Buckets[1].AwakeSeconds)
	}
	if report.Totals.AwakeSeconds != 485 {
		t.Fatalf("totals.AwakeSeconds = %d, want 485", report.Totals.AwakeSeconds)
	}

	// Verify JSON wire field name is "awakeSeconds".
	raw, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("marshal UsageReport: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("unmarshal UsageReport: %v", err)
	}
	totals, _ := decoded["totals"].(map[string]any)
	if got, _ := totals["awakeSeconds"].(float64); int64(got) != 485 {
		t.Fatalf("JSON totals.awakeSeconds = %v, want 485", totals["awakeSeconds"])
	}
}

// --- DB-backed integration tests (run when DATABASE_URL is configured) ---

func openStripeTestDB(t *testing.T) *db.DB {
	t.Helper()
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL not set; skipping billing DB integration tests")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Skipf("skipping billing DB integration test: %v", err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	return store
}

func newStripeTestWorkspace(t *testing.T, store *db.DB) string {
	t.Helper()
	id := "stripe-test-" + uuid.NewString()[:8]
	if _, err := store.CreateWorkspace(context.Background(), protocol.Workspace{ID: id, Slug: id, Name: id}); err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, id)
	})
	return id
}

func TestUsageReportAwakeSecondsDB(t *testing.T) {
	store := openStripeTestDB(t)
	ctx := context.Background()
	ws := newStripeTestWorkspace(t, store)

	clk := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	l := NewLedger(store, Options{
		Sizes: []Size{
			{ID: "small", Label: "Small", MemoryGB: 4, MachineMinutesPerMinute: 1, MinPlan: PlanLite},
			{ID: "large", Label: "Large", MemoryGB: 16, MachineMinutesPerMinute: 4, MinPlan: PlanLite},
		},
		Now: func() time.Time { return clk },
	})
	if _, err := l.ChangePlan(ctx, ws, PlanLite, Actor{Kind: "user", ID: "admin"}); err != nil {
		t.Fatal(err)
	}

	// Regular tick: 61s awake on large -> 8 machine minutes, 61 awake seconds.
	if err := l.RecordMachineUsage(ctx, MachineUsage{
		WorkspaceID: ws, MachineID: "m-1", Size: "large", AwakeSeconds: 61, IdempotencyKey: "awake-1",
	}); err != nil {
		t.Fatal(err)
	}
	// Force a split tick across included_minutes + included_model to verify awakeSeconds is NOT double-counted.
	if _, err := store.Pool().Exec(ctx, `UPDATE billing_accounts SET machine_minutes_used = 29998 WHERE workspace_id = $1`, ws); err != nil {
		t.Fatal(err)
	}
	if err := l.RecordMachineUsage(ctx, MachineUsage{
		WorkspaceID: ws, MachineID: "m-1", Size: "large", AwakeSeconds: 60, IdempotencyKey: "awake-2",
	}); err != nil {
		t.Fatal(err)
	}

	report, err := l.UsageReport(ctx, ws, clk.Add(-time.Hour), clk.Add(time.Hour), "day")
	if err != nil {
		t.Fatalf("UsageReport: %v", err)
	}
	if len(report.Buckets) != 1 {
		t.Fatalf("buckets = %+v, want 1 bucket", report.Buckets)
	}
	if report.Buckets[0].AwakeSeconds != 121 || report.Totals.AwakeSeconds != 121 {
		t.Fatalf("AwakeSeconds bucket=%d total=%d, want 121", report.Buckets[0].AwakeSeconds, report.Totals.AwakeSeconds)
	}
	if report.Totals.MachineMinutes != 12 {
		t.Fatalf("MachineMinutes = %d, want 12", report.Totals.MachineMinutes)
	}
}

func TestSetPolicyStripeLinkAndBroadcastWorkspaceIDDB(t *testing.T) {
	store := openStripeTestDB(t)
	ctx := context.Background()
	ws := newStripeTestWorkspace(t, store)

	var mu sync.Mutex
	var events []protocol.WorkspaceEvent
	var audits []telemetry.AuditEntry
	sink := &testAuditSink{onAudit: func(a telemetry.AuditEntry) {
		mu.Lock()
		audits = append(audits, a)
		mu.Unlock()
	}}

	l := NewLedger(store, Options{
		StripeConfigured: true,
		Telemetry:        sink,
		Broadcast: func(ev protocol.WorkspaceEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		},
		BroadcastInterval: time.Millisecond,
	})

	acct, err := l.GetAccount(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	if !acct.StripeConfigured || acct.HasStripeCustomer || acct.BillingInterval != IntervalMonthly {
		t.Fatalf("initial view: %+v", acct)
	}

	if _, err := l.SetOutOfCreditsPolicy(ctx, ws, "bogus", Actor{Kind: "user", ID: "u1"}); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("invalid policy: got %v, want ErrInvalidPolicy", err)
	}

	acct, err = l.SetOutOfCreditsPolicy(ctx, ws, PolicyAllowOverdraft, Actor{Kind: "user", ID: "u1"})
	if err != nil {
		t.Fatalf("SetOutOfCreditsPolicy: %v", err)
	}
	if acct.OutOfCreditsPolicy != PolicyAllowOverdraft {
		t.Fatalf("policy = %q, want %q", acct.OutOfCreditsPolicy, PolicyAllowOverdraft)
	}

	// Verify notifier broadcast carries WorkspaceID.
	mu.Lock()
	if len(events) == 0 || events[0].WorkspaceID != ws || events[0].Type != "billing.updated" {
		mu.Unlock()
		t.Fatalf("broadcast events = %+v, want WorkspaceID=%q Type=billing.updated", events, ws)
	}
	if len(audits) != 1 || audits[0].Action != "billing.policy_change" {
		mu.Unlock()
		t.Fatalf("audits = %+v, want billing.policy_change", audits)
	}
	mu.Unlock()

	if err := l.SetStripeLink(ctx, ws, "cus_link_"+ws, "sub_1", "price_pro_yr", IntervalAnnual); err != nil {
		t.Fatalf("SetStripeLink: %v", err)
	}
	// Partial update (customer only) preserves subscription/price/interval.
	if err := l.SetStripeLink(ctx, ws, "cus_link_"+ws, "", "", ""); err != nil {
		t.Fatalf("SetStripeLink partial: %v", err)
	}
	acct, err = l.GetAccount(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	if !acct.HasStripeCustomer || acct.BillingInterval != IntervalAnnual || acct.StripeSubscriptionID != "sub_1" {
		t.Fatalf("after SetStripeLink: %+v", acct)
	}
}

func TestHandleWebhookDB(t *testing.T) {
	store := openStripeTestDB(t)
	ctx := context.Background()
	ws := newStripeTestWorkspace(t, store)

	secret := "whsec_integration_test"
	now := time.Now().UTC()
	l := NewLedger(store, Options{StripeConfigured: true})
	client := NewStripeClient(config.StripeConfig{
		SecretKey:      "sk_test_1",
		WebhookSecret:  secret,
		PriceProAnnual: "price_pro_yr",
	}, store)
	client.Now = func() time.Time { return now }

	// 1. credits_topup webhook (and idempotent replay).
	cusID := "cus_wh_" + uuid.NewString()[:8]
	topupPayload := []byte(fmt.Sprintf(`{
		"id": "evt_topup_%s",
		"type": "checkout.session.completed",
		"data": {
			"object": {
				"id": "cs_topup_1",
				"mode": "payment",
				"payment_status": "paid",
				"amount_total": 1500,
				"currency": "usd",
				"customer": %q,
				"metadata": {
					"workspace_id": %q,
					"kind": "credits_topup",
					"amount_micros": "15000000"
				}
			}
		}
	}`, ws, cusID, ws))
	sig := signStripePayload(secret, now, topupPayload)
	if err := client.HandleWebhook(ctx, l, topupPayload, sig); err != nil {
		t.Fatalf("HandleWebhook topup: %v", err)
	}
	// Replay same event: must be idempotent.
	if err := client.HandleWebhook(ctx, l, topupPayload, sig); err != nil {
		t.Fatalf("HandleWebhook topup replay: %v", err)
	}
	acct, err := l.GetAccount(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	if acct.BalanceMicros != 15_000_000 || !acct.HasStripeCustomer || acct.StripeCustomerID != cusID {
		t.Fatalf("after topup webhook: %+v", acct)
	}

	// 2. plan_subscription webhook.
	subID := "sub_" + uuid.NewString()[:8]
	subPayload := []byte(fmt.Sprintf(`{
		"id": "evt_plan_%s",
		"type": "checkout.session.completed",
		"data": {
			"object": {
				"id": "cs_plan_1",
				"mode": "subscription",
				"payment_status": "paid",
				"amount_total": 96000,
				"currency": "usd",
				"customer": %q,
				"subscription": %q,
				"metadata": {
					"workspace_id": %q,
					"kind": "plan_subscription",
					"plan_id": "pro",
					"interval": "annual"
				}
			}
		}
	}`, ws, cusID, subID, ws))
	if err := client.HandleWebhook(ctx, l, subPayload, signStripePayload(secret, now, subPayload)); err != nil {
		t.Fatalf("HandleWebhook plan: %v", err)
	}
	acct, err = l.GetAccount(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	if acct.PlanID != PlanPro || acct.BillingInterval != IntervalAnnual || acct.StripeSubscriptionID != subID {
		t.Fatalf("after plan webhook: %+v", acct)
	}

	// 3. Stale subscription deletion (different sub ID) must be ignored.
	staleDel := []byte(fmt.Sprintf(`{
		"id": "evt_del_stale_%s",
		"type": "customer.subscription.deleted",
		"data": { "object": { "id": "sub_old_ignored", "customer": %q } }
	}`, ws, cusID))
	if err := client.HandleWebhook(ctx, l, staleDel, signStripePayload(secret, now, staleDel)); err != nil {
		t.Fatalf("HandleWebhook stale delete: %v", err)
	}
	if acct, _ = l.GetAccount(ctx, ws); acct.PlanID != PlanPro {
		t.Fatalf("stale delete downgraded plan to %q", acct.PlanID)
	}

	// 4. Matching customer.subscription.deleted downgrades to free idempotently and preserves customerID.
	delPayload := []byte(fmt.Sprintf(`{
		"id": "evt_del_%s",
		"type": "customer.subscription.deleted",
		"data": { "object": { "id": %q, "customer": %q } }
	}`, ws, subID, cusID))
	delSig := signStripePayload(secret, now, delPayload)
	if err := client.HandleWebhook(ctx, l, delPayload, delSig); err != nil {
		t.Fatalf("HandleWebhook delete: %v", err)
	}
	// Replay: idempotent.
	if err := client.HandleWebhook(ctx, l, delPayload, delSig); err != nil {
		t.Fatalf("HandleWebhook delete replay: %v", err)
	}
	acct, err = l.GetAccount(ctx, ws)
	if err != nil {
		t.Fatal(err)
	}
	if acct.PlanID != PlanFree || !acct.HasStripeCustomer || acct.StripeSubscriptionID != "" {
		t.Fatalf("after subscription deleted: %+v", acct)
	}
}

// TON-106: a checkout.session.completed only grants what Stripe actually collected.
func TestHandleWebhookRejectsUnpaidAndMismatchedSessionsDB(t *testing.T) {
	store := openStripeTestDB(t)
	ctx := context.Background()
	ws := newStripeTestWorkspace(t, store)

	secret := "whsec_ton106"
	now := time.Now().UTC()
	l := NewLedger(store, Options{StripeConfigured: true})
	client := NewStripeClient(config.StripeConfig{SecretKey: "sk_test_ton106", WebhookSecret: secret}, store)
	client.Now = func() time.Time { return now }

	n := 0
	send := func(session map[string]any) error {
		t.Helper()
		n++
		payload, err := json.Marshal(map[string]any{
			"id":   fmt.Sprintf("evt_ton106_%s_%d", ws, n),
			"type": "checkout.session.completed",
			"data": map[string]any{"object": session},
		})
		if err != nil {
			t.Fatal(err)
		}
		return client.HandleWebhook(ctx, l, payload, signStripePayload(secret, now, payload))
	}
	credits := func(over map[string]any) map[string]any {
		sess := map[string]any{
			"id": "cs_" + uuid.NewString()[:8], "mode": "payment", "payment_status": "paid",
			"amount_total": 2000, "currency": "usd",
			"metadata": map[string]any{"workspace_id": ws, "kind": "credits_topup", "amount_micros": "20000000"},
		}
		for k, v := range over {
			sess[k] = v
		}
		return sess
	}
	plan := func(over map[string]any) map[string]any {
		sess := map[string]any{
			"id": "cs_" + uuid.NewString()[:8], "mode": "subscription", "payment_status": "paid",
			"amount_total": 20000, "currency": "usd", "subscription": "sub_" + uuid.NewString()[:8],
			"metadata": map[string]any{"workspace_id": ws, "kind": "plan_subscription", "plan_id": "max", "interval": "monthly"},
		}
		for k, v := range over {
			sess[k] = v
		}
		return sess
	}
	unchanged := func(name string) {
		t.Helper()
		acct, err := l.GetAccount(ctx, ws)
		if err != nil {
			t.Fatal(err)
		}
		if acct.BalanceMicros != 0 || acct.PlanID != PlanFree {
			t.Fatalf("%s granted something: %+v", name, acct)
		}
	}

	// Ignored (no error, nothing granted): not paid.
	for name, sess := range map[string]map[string]any{
		"unpaid credits":              credits(map[string]any{"payment_status": "unpaid"}),
		"no payment required credits": credits(map[string]any{"payment_status": "no_payment_required"}),
		"missing status credits":      credits(map[string]any{"payment_status": nil}),
		"unpaid plan":                 plan(map[string]any{"payment_status": "unpaid"}),
		"free plan via trial":         plan(map[string]any{"payment_status": "no_payment_required", "amount_total": 0}),
	} {
		if err := send(sess); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		unchanged(name)
	}
	// Rejected (error, nothing granted): the session doesn't match what we sold.
	for name, sess := range map[string]map[string]any{
		"credits in subscription mode": credits(map[string]any{"mode": "subscription"}),
		"credits in eur":               credits(map[string]any{"currency": "eur"}),
		"credits zero total":           credits(map[string]any{"amount_total": 0}),
		"credits negative total":       credits(map[string]any{"amount_total": -500}),
		"credits over max":             credits(map[string]any{"amount_total": MaxTopUpMicros/10_000 + 1}),
		"credits negative metadata":    credits(map[string]any{"metadata": map[string]any{"workspace_id": ws, "kind": "credits_topup", "amount_micros": "-5"}}),
		"plan in payment mode":         plan(map[string]any{"mode": "payment"}),
		"plan without subscription":    plan(map[string]any{"subscription": nil}),
		"plan enterprise":              plan(map[string]any{"metadata": map[string]any{"workspace_id": ws, "kind": "plan_subscription", "plan_id": "enterprise"}}),
		"plan free":                    plan(map[string]any{"metadata": map[string]any{"workspace_id": ws, "kind": "plan_subscription", "plan_id": "free"}}),
		"plan in eur":                  plan(map[string]any{"currency": "eur"}),
	} {
		if err := send(sess); err == nil {
			t.Fatalf("%s: accepted", name)
		}
		unchanged(name)
	}

	// Metadata asking for more than was charged credits only what was charged ($20, not $1M).
	if err := send(credits(map[string]any{"metadata": map[string]any{"workspace_id": ws, "kind": "credits_topup", "amount_micros": "1000000000000"}})); err != nil {
		t.Fatal(err)
	}
	if acct, _ := l.GetAccount(ctx, ws); acct.BalanceMicros != 20_000_000 {
		t.Fatalf("credited %d, want what Stripe charged (20000000)", acct.BalanceMicros)
	}
	// The same paid session delivered by a second event credits once.
	sess := credits(nil)
	if err := send(sess); err != nil {
		t.Fatal(err)
	}
	if err := send(sess); err != nil {
		t.Fatal(err)
	}
	if acct, _ := l.GetAccount(ctx, ws); acct.BalanceMicros != 40_000_000 {
		t.Fatalf("session replay under a new event id: balance %d, want 40000000", acct.BalanceMicros)
	}
}

type testAuditSink struct {
	telemetry.NoopSink
	onAudit func(telemetry.AuditEntry)
}

func (s *testAuditSink) Audit(a telemetry.AuditEntry) {
	if s.onAudit != nil {
		s.onAudit(a)
	}
}
