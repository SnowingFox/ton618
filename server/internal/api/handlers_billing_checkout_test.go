package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-106: self-serve checkout never grants credits or plans without a verified payment.
// Without Stripe it is 503 billing_unavailable; the dev-only instant flag runs only on a
// loopback, non-production server; with Stripe it returns a Checkout URL and the balance
// moves only when the signed webhook arrives.
func TestBillingCheckoutModes(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	wsID := "api-ton106-" + uuid.NewString()[:8]
	if _, err := store.CreateWorkspace(ctx, protocol.Workspace{ID: wsID, Slug: wsID, Name: wsID}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsID) })
	ledger := billing.NewLedger(store, billing.Options{})

	// A personal-workspace owner on a jwt server: the attacker in TON-106.
	owner := signedInOnTheWeb(t, store, &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: wsID, UserID: "u-owner-" + wsID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}})

	base := config.Load()
	base.AuthMode = "jwt"
	base.Env = ""
	base.Addr = "127.0.0.1:8628"
	base.PublicURL = ""
	base.Stripe = config.StripeConfig{}
	base.BillingInstantTopUp = false
	base.OfficialGateway.OwnerUserID = ""

	call := func(cfg config.Config, stripeURL, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		srv := NewServer(Dependencies{Config: cfg, DB: store, Billing: ledger, Ledger: ledger})
		if srv.stripe != nil && stripeURL != "" {
			srv.stripe.BaseURL = stripeURL
		}
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		rec := httptest.NewRecorder()
		withPrincipal(srv.Router(), owner).ServeHTTP(rec, httptest.NewRequest(method, path, &buf))
		return rec
	}
	account := func() billing.AccountView {
		t.Helper()
		a, err := ledger.GetAccount(ctx, wsID)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	checkoutMode := func(cfg config.Config) string {
		t.Helper()
		rec := call(cfg, "", http.MethodGet, "/api/billing/account", nil)
		var out struct {
			Checkout string `json:"checkout"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
			t.Fatalf("account: %d %s", rec.Code, rec.Body)
		}
		return out.Checkout
	}
	expect503 := func(name string, cfg config.Config) {
		t.Helper()
		before := account()
		for _, tc := range []struct {
			path string
			body map[string]any
		}{
			{"/api/billing/checkout/credits", map[string]any{"amountMicros": 500_000_000}},
			{"/api/billing/checkout/credits", map[string]any{"amountMicros": billing.MaxTopUpMicros}},
			{"/api/billing/checkout/plan", map[string]any{"planId": "max"}},
			{"/api/billing/checkout/plan", map[string]any{"planId": "max", "interval": "annual"}},
		} {
			rec := call(cfg, "", http.MethodPost, tc.path, tc.body)
			if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"billing_unavailable"`) {
				t.Fatalf("%s: %s %v: %d %s", name, tc.path, tc.body, rec.Code, rec.Body)
			}
		}
		// Legacy self-serve grant routes are gone; the operator routes refuse a workspace owner.
		for _, path := range []string{"/api/billing/topup", "/api/billing/plan"} {
			if rec := call(cfg, "", http.MethodPost, path, map[string]any{"amountMicros": 1_000_000_000, "planId": "max"}); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("%s: legacy %s: %d %s", name, path, rec.Code, rec.Body)
			}
		}
		for _, path := range []string{"/api/admin/billing/topup", "/api/admin/billing/plan"} {
			if rec := call(cfg, "", http.MethodPost, path, map[string]any{"amountMicros": 1_000_000_000, "planId": "max"}); rec.Code != http.StatusForbidden {
				t.Fatalf("%s: owner on %s: %d %s", name, path, rec.Code, rec.Body)
			}
		}
		if rec := call(cfg, "", http.MethodPatch, "/api/billing/policy", map[string]any{"outOfCreditsPolicy": "allow_overdraft"}); rec.Code != http.StatusForbidden {
			t.Fatalf("%s: owner overdraft: %d %s", name, rec.Code, rec.Body)
		}
		after := account()
		if after.BalanceMicros != before.BalanceMicros || after.PlanID != before.PlanID || after.OutOfCreditsPolicy != before.OutOfCreditsPolicy {
			t.Fatalf("%s: account changed: before %+v after %+v", name, before, after)
		}
		if got := checkoutMode(cfg); got != "unavailable" {
			t.Fatalf("%s: checkout mode %q", name, got)
		}
	}

	// 1. No Stripe, no flag (prod today): 503, nothing granted.
	expect503("no stripe", base)

	// 2. The dev flag is ignored on anything internet-facing (fail closed).
	for name, mutate := range map[string]func(*config.Config){
		"production env":      func(c *config.Config) { c.Env = "production" },
		"public URL":          func(c *config.Config) { c.PublicURL = "https://ton618.example.com" },
		"wildcard listener":   func(c *config.Config) { c.Addr = "0.0.0.0:8618" },
		"lan listener":        func(c *config.Config) { c.Addr = "192.168.1.20:8618" },
		"prod and public URL": func(c *config.Config) { c.Env = "prod"; c.PublicURL = "https://ton618.ai-skills.sh" },
	} {
		cfg := base
		cfg.BillingInstantTopUp = true
		mutate(&cfg)
		if cfg.BillingInstantTopUpEnabled() || cfg.BillingInstantTopUpError() == nil {
			t.Fatalf("%s: instant top-up must be refused", name)
		}
		expect503("flag on "+name, cfg)
	}

	// 3. The dev flag on a loopback, non-production server: instant grants (local development).
	dev := base
	dev.BillingInstantTopUp = true
	if !dev.BillingInstantTopUpEnabled() {
		t.Fatalf("loopback dev server should allow instant top-up: %v", dev.BillingInstantTopUpError())
	}
	if got := checkoutMode(dev); got != "instant" {
		t.Fatalf("dev checkout mode %q", got)
	}
	before := account()
	rec := call(dev, "", http.MethodPost, "/api/billing/checkout/credits", map[string]any{"amountMicros": 20_000_000})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"mode":"instant"`) {
		t.Fatalf("dev instant credits: %d %s", rec.Code, rec.Body)
	}
	if got := account().BalanceMicros; got != before.BalanceMicros+20_000_000 {
		t.Fatalf("dev instant credits balance %d", got)
	}
	if rec = call(dev, "", http.MethodPost, "/api/billing/checkout/credits", map[string]any{"amountMicros": billing.MaxTopUpMicros + 1}); rec.Code != http.StatusBadRequest {
		t.Fatalf("dev over max: %d %s", rec.Code, rec.Body)
	}
	if rec = call(dev, "", http.MethodPost, "/api/billing/checkout/credits", map[string]any{"amountMicros": -5_000_000}); rec.Code != http.StatusBadRequest {
		t.Fatalf("dev negative: %d %s", rec.Code, rec.Body)
	}
	// Even on a dev server, manual grants and overdraft stay operator-only in jwt mode.
	if rec = call(dev, "", http.MethodPost, "/api/admin/billing/topup", map[string]any{"amountMicros": 5_000_000}); rec.Code != http.StatusForbidden {
		t.Fatalf("dev owner manual grant: %d %s", rec.Code, rec.Body)
	}

	// Moving to Free needs no payment, with or without a payment provider.
	if rec = call(base, "", http.MethodPost, "/api/billing/checkout/plan", map[string]any{"planId": "free"}); rec.Code != http.StatusOK {
		t.Fatalf("downgrade to free without stripe: %d %s", rec.Code, rec.Body)
	}

	// 4. Stripe configured: checkout returns a Checkout URL and grants nothing until the webhook.
	var stripeCalls int
	stripeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		stripeCalls++
		_ = r.ParseForm()
		if r.URL.Path != "/v1/checkout/sessions" || r.Form.Get("metadata[workspace_id]") != wsID {
			http.Error(w, "unexpected", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id": "cs_test_1", "url": "https://checkout.stripe.test/c/" + r.Form.Get("mode")})
	}))
	defer stripeSrv.Close()
	withStripe := base
	withStripe.Env = "production"
	withStripe.PublicURL = "https://ton618.example.com"
	withStripe.Stripe = config.StripeConfig{SecretKey: "sk_test_ton106", WebhookSecret: "whsec_ton106"}
	if got := checkoutMode(withStripe); got != "stripe" {
		t.Fatalf("stripe checkout mode %q", got)
	}
	before = account()
	rec = call(withStripe, stripeSrv.URL, http.MethodPost, "/api/billing/checkout/credits", map[string]any{"amountMicros": 20_000_000})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"mode":"stripe"`) || !strings.Contains(rec.Body.String(), "checkout.stripe.test/c/payment") {
		t.Fatalf("stripe credits checkout: %d %s", rec.Code, rec.Body)
	}
	rec = call(withStripe, stripeSrv.URL, http.MethodPost, "/api/billing/checkout/plan", map[string]any{"planId": "max"})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "checkout.stripe.test/c/subscription") {
		t.Fatalf("stripe plan checkout: %d %s", rec.Code, rec.Body)
	}
	if rec = call(withStripe, stripeSrv.URL, http.MethodPost, "/api/billing/checkout/plan", map[string]any{"planId": "enterprise"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("stripe enterprise checkout: %d %s", rec.Code, rec.Body)
	}
	if after := account(); after.BalanceMicros != before.BalanceMicros || after.PlanID != before.PlanID {
		t.Fatalf("stripe checkout changed the account before payment: %+v", after)
	}
	if stripeCalls != 2 {
		t.Fatalf("stripe calls = %d, want 2", stripeCalls)
	}
}

// TON-106: in jwt mode only the operator user (TON618_OFFICIAL_OWNER_USER_ID) may grant by hand.
func TestBillingOperatorGrantsJWT(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	wsID := "api-ton106op-" + uuid.NewString()[:8]
	if _, err := store.CreateWorkspace(ctx, protocol.Workspace{ID: wsID, Slug: wsID, Name: wsID}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsID) })
	ledger := billing.NewLedger(store, billing.Options{})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	cfg.Env = "production"
	cfg.PublicURL = "https://ton618.example.com"
	cfg.Stripe = config.StripeConfig{}
	cfg.OfficialGateway.OwnerUserID = "u-op"
	router := NewServer(Dependencies{Config: cfg, DB: store, Billing: ledger, Ledger: ledger}).Router()
	do := func(p *auth.Principal, path string, body any) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(body)
		rec := httptest.NewRecorder()
		withPrincipal(router, p).ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, &buf))
		return rec
	}
	opOwner := &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: "ws-operator", UserID: "u-op", Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}
	opReadKey := &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: "ws-operator", UserID: "u-op", Role: auth.RoleOwner, APIKeyID: "k", Scopes: []auth.Scope{auth.ScopeRead}}
	opMember := &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: wsID, UserID: "u-op", Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}}
	stranger := &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: wsID, UserID: "u-stranger", Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}
	for name, p := range map[string]*auth.Principal{"workspace owner": stranger, "operator read key": opReadKey, "operator as member": opMember} {
		if rec := do(p, "/api/admin/billing/topup", map[string]any{"amountMicros": 5_000_000, "workspaceId": wsID}); rec.Code != http.StatusForbidden {
			t.Fatalf("%s top-up: %d %s", name, rec.Code, rec.Body)
		}
	}
	if a, _ := ledger.GetAccount(ctx, wsID); a.BalanceMicros != 0 {
		t.Fatalf("refused grants changed the balance: %d", a.BalanceMicros)
	}
	rec := do(opOwner, "/api/admin/billing/topup", map[string]any{"amountMicros": 5_000_000, "workspaceId": wsID, "note": "support credit"})
	if rec.Code != http.StatusOK {
		t.Fatalf("operator top-up: %d %s", rec.Code, rec.Body)
	}
	if a, _ := ledger.GetAccount(ctx, wsID); a.BalanceMicros != 5_000_000 {
		t.Fatalf("operator top-up balance: %d", a.BalanceMicros)
	}
	if rec = do(opOwner, "/api/admin/billing/plan", map[string]any{"planId": "lite", "workspaceId": wsID}); rec.Code != http.StatusOK {
		t.Fatalf("operator plan: %d %s", rec.Code, rec.Body)
	}

	// No operator configured: nobody may grant by hand.
	cfg.OfficialGateway.OwnerUserID = ""
	router = NewServer(Dependencies{Config: cfg, DB: store, Billing: ledger, Ledger: ledger}).Router()
	if rec = do(opOwner, "/api/admin/billing/topup", map[string]any{"amountMicros": 5_000_000, "workspaceId": wsID}); rec.Code != http.StatusForbidden {
		t.Fatalf("no operator configured: %d %s", rec.Code, rec.Body)
	}
}
