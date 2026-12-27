package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// withPrincipal stands in for the W4 auth middleware.
func withPrincipal(h http.Handler, p *auth.Principal) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p != nil {
			r = r.WithContext(auth.WithPrincipal(r.Context(), *p))
		}
		h.ServeHTTP(w, r)
	})
}

// signedInOnTheWeb makes p a member of its workspace with a session of the web app.
func signedInOnTheWeb(t *testing.T, store *db.DB, p *auth.Principal) *auth.Principal {
	t.Helper()
	ctx := context.Background()
	if _, err := store.Pool().Exec(ctx, `INSERT INTO users (id, workspace_id, email, name) VALUES ($1, $2, $1 || '@test', $1) ON CONFLICT (id) DO NOTHING`, p.UserID, p.WorkspaceID); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, p.UserID) })
	if err := store.AddWorkspaceMember(ctx, p.WorkspaceID, p.UserID, string(p.Role)); err != nil {
		t.Fatal(err)
	}
	p.SessionID, p.ClientKind = "s-"+p.UserID, "web"
	return p
}

func jsonKeys(t *testing.T, raw []byte) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("decode %s: %v", raw, err)
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func TestBillingAndGrantsAPI(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	wsID := "api-w5-" + uuid.NewString()[:8]
	if _, err := store.CreateWorkspace(ctx, protocol.Workspace{ID: wsID, Slug: wsID, Name: wsID}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsID) })

	sizes := make([]billing.Size, 0, len(machines.Sizes))
	for _, s := range machines.Sizes {
		sizes = append(sizes, billing.Size{ID: s.ID, Label: s.Label, MemoryGB: s.MemoryGB, MachineMinutesPerMinute: s.MachineMinutesPerMinute, MinPlan: s.MinPlan})
	}
	ledger := billing.NewLedger(store, billing.Options{Sizes: sizes, AwakeMemory: func(context.Context, string) int { return 16 }})

	gh := &fakeGHTarget{execFn: func(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
		switch strings.Join(req.Args, " ") {
		case "auth status":
			return &target.ExecResult{Stdout: "github.com\n  ✓ Logged in to github.com account SnowingFox (keyring)\n  - Token scopes: 'repo'\n"}, nil
		}
		return &target.ExecResult{ExitCode: 1, Stderr: "unexpected"}, nil
	}}
	hub := node.NewNodeHub("default", nil)
	hub.RegisterEmbedded(&fakeNodeRuntime{tgt: gh})
	gstore := grants.NewStore(store, grants.StoreOptions{})
	broker := grants.NewBroker(gstore, grants.BrokerOptions{})
	broker.RegisterConnector(grants.NewGitHubConnector(grants.HostNodeResolver(hub, "")))

	cfg := config.Load()
	cfg.AuthMode = "local"
	cfg.Stripe = config.StripeConfig{}
	cfg.BillingInstantTopUp = false
	cfg.OfficialGateway.OwnerUserID = "u-operator"
	srv := NewServer(Dependencies{Config: cfg, DB: store, NodeHub: hub, Billing: ledger, Ledger: ledger, Grants: broker, GrantStore: gstore})
	router := srv.Router()

	operator := signedInOnTheWeb(t, store, &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: wsID, UserID: "u-operator", Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}})
	admin := signedInOnTheWeb(t, store, &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: wsID, UserID: "u-admin", Role: auth.RoleAdmin, Scopes: []auth.Scope{auth.ScopeAll}})
	member := &auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: wsID, UserID: "u-member", Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}}
	do := func(p *auth.Principal, method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var buf bytes.Buffer
		if body != nil {
			_ = json.NewEncoder(&buf).Encode(body)
		}
		rec := httptest.NewRecorder()
		withPrincipal(router, p).ServeHTTP(rec, httptest.NewRequest(method, path, &buf))
		return rec
	}

	// Plans
	rec := do(admin, http.MethodGet, "/api/billing/plans", nil)
	var plans []json.RawMessage
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &plans) != nil || len(plans) != 5 {
		t.Fatalf("plans: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(jsonKeys(t, plans[0]), ","); got != "apiRpm,id,includedMachineMinutes,includedModelMicros,maxSize,memoryCapGb,monthlyPriceMicros,name,sortOrder" {
		t.Fatalf("BillingPlan keys: %s", got)
	}

	// Account (created lazily, free plan)
	rec = do(admin, http.MethodGet, "/api/billing/account", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("account: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(jsonKeys(t, rec.Body.Bytes()), ","); got != "awakeMemoryGb,balanceMicros,billingEnforced,billingInterval,checkout,defaultPlan,machineMinutesIncluded,machineMinutesUsed,modelMicrosIncluded,modelMicrosUsed,officialRoutes,outOfCredits,outOfCreditsPolicy,periodEnd,periodStart,plan,planId,updatedAt,workspaceId" {
		t.Fatalf("BillingAccount keys: %s", got)
	}
	var acct billing.AccountView
	_ = json.Unmarshal(rec.Body.Bytes(), &acct)
	if acct.WorkspaceID != wsID || acct.PlanID != "free" || acct.DefaultPlan != "" || !acct.OfficialRoutes || !acct.OutOfCredits || acct.AwakeMemoryGB != 16 || acct.OutOfCreditsPolicy != "block" {
		t.Fatalf("account: %+v", acct)
	}

	if !strings.Contains(rec.Body.String(), `"checkout":"unavailable"`) || strings.Contains(rec.Body.String(), `"operator"`) {
		t.Fatalf("account checkout/operator for a workspace admin without Stripe: %s", rec.Body)
	}

	// The legacy self-serve grant routes are gone.
	for _, path := range []string{"/api/billing/topup", "/api/billing/plan"} {
		if rec = do(admin, http.MethodPost, path, map[string]any{"amountMicros": 5_000_000, "planId": "max"}); rec.Code != http.StatusNotFound && rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("legacy %s: %d %s", path, rec.Code, rec.Body)
		}
	}

	// Manual grants are operator-only: a workspace admin (every sign-up owns one) is refused.
	for _, p := range []*auth.Principal{member, admin} {
		if rec = do(p, http.MethodPost, "/api/admin/billing/topup", map[string]any{"amountMicros": 5_000_000}); rec.Code != http.StatusForbidden {
			t.Fatalf("%s operator top-up: %d %s", p.UserID, rec.Code, rec.Body)
		}
		if rec = do(p, http.MethodPost, "/api/admin/billing/plan", map[string]any{"planId": "max"}); rec.Code != http.StatusForbidden {
			t.Fatalf("%s operator plan: %d %s", p.UserID, rec.Code, rec.Body)
		}
	}
	for _, amt := range []int64{0, -5_000_000, billing.MaxTopUpMicros + 1} {
		if rec = do(operator, http.MethodPost, "/api/admin/billing/topup", map[string]any{"amountMicros": amt}); rec.Code != http.StatusBadRequest {
			t.Fatalf("operator top-up %d: %d %s", amt, rec.Code, rec.Body)
		}
	}
	if rec = do(operator, http.MethodPost, "/api/admin/billing/topup", map[string]any{"amountMicros": 5_000_000, "workspaceId": "ws-does-not-exist"}); rec.Code != http.StatusNotFound {
		t.Fatalf("operator top-up unknown workspace: %d %s", rec.Code, rec.Body)
	}
	rec = do(operator, http.MethodPost, "/api/admin/billing/topup", map[string]any{"amountMicros": 5_000_000, "note": "seed", "workspaceId": wsID})
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &acct) != nil || acct.BalanceMicros != 5_000_000 || acct.OutOfCredits {
		t.Fatalf("operator top-up: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"operator":true`) {
		t.Fatalf("operator flag missing: %s", rec.Body)
	}
	if rec = do(operator, http.MethodPost, "/api/admin/billing/plan", map[string]any{"planId": "platinum"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown plan: %d %s", rec.Code, rec.Body)
	}
	rec = do(operator, http.MethodPost, "/api/admin/billing/plan", map[string]any{"planId": "pro"})
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &acct) != nil || acct.PlanID != "pro" || acct.Plan.MemoryCapGB != 512 {
		t.Fatalf("plan change: %d %s", rec.Code, rec.Body)
	}

	// Without Stripe, self-serve checkout grants nothing: 503 billing_unavailable, ledger unchanged.
	assertUnchanged := func(when string) {
		t.Helper()
		got, err := ledger.GetAccount(ctx, wsID)
		if err != nil {
			t.Fatal(err)
		}
		if got.BalanceMicros != 5_000_000 || got.PlanID != "pro" || got.OutOfCreditsPolicy != "block" {
			t.Fatalf("%s changed the account: %+v", when, got)
		}
	}
	for _, tc := range []struct {
		path string
		body map[string]any
	}{
		{"/api/billing/checkout/credits", map[string]any{"amountMicros": 500_000_000}},
		{"/api/billing/checkout/credits", map[string]any{"amountMicros": billing.MaxTopUpMicros}},
		{"/api/billing/checkout/plan", map[string]any{"planId": "max"}},
		{"/api/billing/checkout/plan", map[string]any{"planId": "enterprise"}},
	} {
		rec = do(admin, http.MethodPost, tc.path, tc.body)
		if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"code":"billing_unavailable"`) {
			t.Fatalf("no-Stripe %s %v: %d %s", tc.path, tc.body, rec.Code, rec.Body)
		}
		assertUnchanged(tc.path)
	}

	// Overdraft lifts the out-of-credits stop on credit nobody collects: operator only.
	if rec = do(admin, http.MethodPatch, "/api/billing/policy", map[string]any{"outOfCreditsPolicy": "allow_overdraft"}); rec.Code != http.StatusForbidden {
		t.Fatalf("admin overdraft: %d %s", rec.Code, rec.Body)
	}
	assertUnchanged("admin overdraft")
	if rec = do(admin, http.MethodPatch, "/api/billing/policy", map[string]any{"outOfCreditsPolicy": "block"}); rec.Code != http.StatusOK {
		t.Fatalf("admin block policy: %d %s", rec.Code, rec.Body)
	}
	if rec = do(operator, http.MethodPatch, "/api/billing/policy", map[string]any{"outOfCreditsPolicy": "allow_overdraft"}); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"outOfCreditsPolicy":"allow_overdraft"`) {
		t.Fatalf("operator overdraft: %d %s", rec.Code, rec.Body)
	}
	if rec = do(admin, http.MethodPatch, "/api/billing/policy", map[string]any{"outOfCreditsPolicy": "block"}); rec.Code != http.StatusOK {
		t.Fatalf("admin turns overdraft off: %d %s", rec.Code, rec.Body)
	}
	assertUnchanged("policy round trip")

	// Usage + ledger
	if err := ledger.RecordModelUsage(ctx, billing.ModelUsage{WorkspaceID: wsID, ModelKey: "opus", InputTokens: 10, OutputTokens: 2, CostMicros: 700, IdempotencyKey: "api-" + wsID}); err != nil {
		t.Fatal(err)
	}
	rec = do(admin, http.MethodGet, "/api/billing/ledger?limit=2", nil)
	var entries []json.RawMessage
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &entries) != nil || len(entries) != 2 {
		t.Fatalf("ledger: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(jsonKeys(t, entries[0]), ","); got != "amountMicros,createdAt,description,entryType,id,machineMinutes,modelKey,quantity,source,workspaceId" {
		t.Fatalf("LedgerEntry keys: %s", got)
	}
	var first struct{ ID int64 }
	_ = json.Unmarshal(entries[1], &first)
	rec = do(admin, http.MethodGet, "/api/billing/ledger?before="+jsonNumber(first.ID), nil)
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &entries) != nil || len(entries) != 2 { // plan_change and top-up
		t.Fatalf("ledger page 2: %d %s", rec.Code, rec.Body)
	}
	if rec = do(admin, http.MethodGet, "/api/billing/ledger?limit=x", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad limit: %d", rec.Code)
	}
	rec = do(member, http.MethodGet, "/api/billing/usage?groupBy=model", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("usage: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(jsonKeys(t, rec.Body.Bytes()), ","); got != "buckets,from,groupBy,to,totals" {
		t.Fatalf("BillingUsageReport keys: %s", got)
	}
	var report billing.UsageReport
	_ = json.Unmarshal(rec.Body.Bytes(), &report)
	if report.GroupBy != "model" || len(report.Buckets) != 1 || report.Buckets[0].Key != "opus" || report.Totals.ModelMicros != 700 {
		t.Fatalf("usage report: %+v", report)
	}
	if rec = do(admin, http.MethodGet, "/api/billing/usage?groupBy=planet", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad groupBy: %d", rec.Code)
	}
	if rec = do(admin, http.MethodGet, "/api/billing/usage?from=yesterday", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad from: %d", rec.Code)
	}

	// Connectors
	rec = do(admin, http.MethodGet, "/api/permissions/connectors", nil)
	var infos []grants.ConnectorInfo
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &infos) != nil || len(infos) != 2 || len(infos[0].Accounts) != 0 {
		t.Fatalf("connectors: %d %s", rec.Code, rec.Body)
	}
	if rec = do(member, http.MethodPost, "/api/permissions/connectors/github/discover", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("member discover: %d", rec.Code)
	}
	rec = do(admin, http.MethodPost, "/api/permissions/connectors/github/discover", nil)
	var accts []json.RawMessage
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &accts) != nil || len(accts) != 1 {
		t.Fatalf("discover: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(jsonKeys(t, accts[0]), ","); got != "accountLabel,connector,createdAt,id,lastCheckedAt,scopes,source,status,workspaceId" {
		t.Fatalf("ConnectorAccount keys: %s", got)
	}
	if rec = do(admin, http.MethodPost, "/api/permissions/connectors/jira/discover", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown connector: %d", rec.Code)
	}

	// Grants
	check := func(p *auth.Principal, body map[string]any) grants.Decision {
		t.Helper()
		rec := do(p, http.MethodPost, "/api/grants/check", body)
		var d grants.Decision
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &d) != nil {
			t.Fatalf("check: %d %s", rec.Code, rec.Body)
		}
		return d
	}
	if d := check(member, map[string]any{"connector": "github", "resource": "https://github.com/acme/api.git", "action": "write", "principalType": "workspace"}); !d.Allowed || !d.Implicit || d.Reason == "" {
		t.Fatalf("implicit check: %+v", d)
	}
	if rec = do(member, http.MethodPost, "/api/grants", map[string]any{"connector": "github", "principalType": "workspace", "actions": []string{"read"}}); rec.Code != http.StatusForbidden {
		t.Fatalf("member create grant: %d", rec.Code)
	}
	if rec = do(admin, http.MethodPost, "/api/grants", map[string]any{"connector": "github", "principalType": "planet", "actions": []string{"read"}}); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad grant: %d %s", rec.Code, rec.Body)
	}
	rec = do(admin, http.MethodPost, "/api/grants", map[string]any{"connector": "github", "principalType": "machine", "principalId": "m1", "resource": "acme/*", "actions": []string{"read"}, "expiresInDays": 3})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create grant: %d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(jsonKeys(t, rec.Body.Bytes()), ","); got != "actions,connector,createdAt,createdBy,expiresAt,id,principalId,principalType,resource,workspaceId" {
		t.Fatalf("PermissionGrant keys: %s", got)
	}
	var created grants.Grant
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.CreatedBy != "u-admin" || created.Resource != "repo:acme/*" {
		t.Fatalf("created grant: %+v", created)
	}
	if d := check(member, map[string]any{"connector": "github", "resource": "acme/api", "action": "read", "principalType": "machine", "principalId": "m1"}); !d.Allowed || d.GrantID != created.ID {
		t.Fatalf("machine read: %+v", d)
	}
	if d := check(member, map[string]any{"connector": "github", "resource": "acme/api", "action": "write", "principalType": "machine", "principalId": "m1"}); d.Allowed {
		t.Fatalf("machine write should be denied: %+v", d)
	}
	if rec = do(admin, http.MethodPost, "/api/grants/check", map[string]any{"connector": "github", "resource": "acme/api", "principalType": "machine"}); rec.Code != http.StatusBadRequest {
		t.Fatalf("check without principalId: %d", rec.Code)
	}
	rec = do(member, http.MethodGet, "/api/grants", nil)
	var list []grants.Grant
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &list) != nil || len(list) != 1 {
		t.Fatalf("list grants: %d %s", rec.Code, rec.Body)
	}
	if rec = do(admin, http.MethodDelete, "/api/grants/"+created.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete grant: %d", rec.Code)
	}
	if rec = do(admin, http.MethodDelete, "/api/grants/"+created.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("delete again: %d", rec.Code)
	}

	// With no authenticator wired the caller is the local owner in local mode and anonymous
	// in jwt mode, which the auth middleware refuses (401).
	local := NewServer(Dependencies{Config: cfg, DB: store, Ledger: ledger, GrantStore: gstore}).Router()
	rec = httptest.NewRecorder()
	local.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/admin/billing/topup", strings.NewReader(`{"amountMicros":1000}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("anonymous local top-up: %d %s", rec.Code, rec.Body)
	}
	jwtCfg := cfg
	jwtCfg.AuthMode = "jwt"
	remote := NewServer(Dependencies{Config: jwtCfg, DB: store, Ledger: ledger, GrantStore: gstore}).Router()
	rec = httptest.NewRecorder()
	remote.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/admin/billing/topup", strings.NewReader(`{"amountMicros":1000}`)))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous jwt top-up: %d", rec.Code)
	}

	// Not configured → 503.
	bare := NewServer(Dependencies{Config: cfg}).Router()
	for _, path := range []string{"/api/billing/account", "/api/permissions/connectors"} {
		rec = httptest.NewRecorder()
		bare.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("%s without service: %d", path, rec.Code)
		}
	}
}

func TestBillingIncludedPlanAndOfficialOffAPI(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	wsID := "api-incl-" + uuid.NewString()[:8]
	if _, err := store.CreateWorkspace(ctx, protocol.Workspace{ID: wsID, Slug: wsID, Name: wsID}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsID) })

	ledger := billing.NewLedger(store, billing.Options{
		NotEnforced:       true,
		DefaultPlan:       billing.PlanMax,
		OfficialRoutesOff: true,
	})
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	cfg.Stripe = config.StripeConfig{}
	cfg.BillingInstantTopUp = false
	cfg.BillingEnforced = false
	cfg.OfficialRoutesOff = true
	srv := NewServer(Dependencies{Config: cfg, DB: store, Billing: ledger, Ledger: ledger})
	router := srv.Router()
	admin := &auth.Principal{Kind: auth.PrincipalUser, UserID: "u-admin", WorkspaceID: wsID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}

	// Usage summary read on a brand-new workspace seeds Max immediately.
	rec := httptest.NewRecorder()
	withPrincipal(router, admin).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/usage/summary", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("usage summary: %d %s", rec.Code, rec.Body)
	}
	var summary billing.UsageSummary
	if err := json.Unmarshal(rec.Body.Bytes(), &summary); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if summary.PlanID != billing.PlanMax || summary.PlanName != "Max" {
		t.Fatalf("usage summary plan: %+v", summary)
	}

	// Billing account read reports Max, defaultPlan="max", billingEnforced=false, officialRoutes=false.
	rec = httptest.NewRecorder()
	withPrincipal(router, admin).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/billing/account", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("account: %d %s", rec.Code, rec.Body)
	}
	var acct billing.AccountView
	if err := json.Unmarshal(rec.Body.Bytes(), &acct); err != nil {
		t.Fatalf("decode account: %v", err)
	}
	if acct.PlanID != billing.PlanMax || acct.DefaultPlan != billing.PlanMax || acct.BillingEnforced || acct.OfficialRoutes || acct.OutOfCredits {
		t.Fatalf("included account: %+v", acct)
	}
}

// The caller reads their own free Official models; what all calls of the service cost only the operator.
func TestFreeModelsInTheAccount(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	wsID := "api-free-" + uuid.NewString()[:8]
	if _, err := store.CreateWorkspace(ctx, protocol.Workspace{ID: wsID, Slug: wsID, Name: wsID}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, wsID) })
	month := `date_trunc('month', NOW() AT TIME ZONE 'UTC')::date`
	clean := func() {
		for _, table := range []string{"model_free_use", "model_free_holds", "model_free_months"} {
			_, _ = store.Pool().Exec(context.Background(), `DELETE FROM `+table+` WHERE month = `+month)
		}
	}
	clean()
	t.Cleanup(clean)
	ledger := billing.NewLedger(store, billing.Options{})
	ledger.SetModelFree(billing.ModelFreeLimits{PersonMicros: 1_000_000, ServiceMicros: 10_000_000})
	cfg := config.Load()
	cfg.AuthMode, cfg.OfficialRoutesOff, cfg.OfficialGateway.OwnerUserID = "jwt", false, "u-operator"
	get := func(user string, off bool) map[string]json.RawMessage {
		t.Helper()
		c := cfg
		c.OfficialRoutesOff = off
		gw := gateway.NewModelGateway(gateway.ModelGatewayConfig{OfficialOff: off})
		router := NewServer(Dependencies{Config: c, DB: store, Billing: ledger, Ledger: ledger, ModelGateway: gw}).Router()
		rec := httptest.NewRecorder()
		p := &auth.Principal{Kind: auth.PrincipalUser, UserID: user, WorkspaceID: wsID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}}
		withPrincipal(router, p).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/billing/account", nil))
		var out map[string]json.RawMessage
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || rec.Code != http.StatusOK {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return out
	}
	if a := get("u-lee", false); !strings.Contains(string(a["modelFree"]), `"left":1000000`) || a["modelFreeService"] != nil {
		t.Errorf("a person: %s %s", a["modelFree"], a["modelFreeService"])
	}
	if a := get("u-operator", false); !strings.Contains(string(a["modelFreeService"]), `"capMicros":10000000`) {
		t.Errorf("the operator: %s", a["modelFreeService"])
	}
	// At the cap everybody reads until when, without the amounts, also where nothing is free. The cap is one row for the
	// whole database, so it is this server's cap that goes down to what is used.
	if a := get("u-lee", false); a["officialPausedUntil"] != nil {
		t.Errorf("below the cap: %s", a["officialPausedUntil"])
	}
	if h, adm := ledger.ReserveModel(ctx, wsID, "u-lee", "api-cap-"+wsID, 20_000, 1); !adm.Allowed || h.Micros != 20_000 {
		t.Fatalf("%+v %+v", h, adm)
	}
	if err := ledger.WriteOffModel(ctx, "api-cap-"+wsID, billing.ModelUsage{WorkspaceID: wsID, UserID: "u-lee"}); err != nil {
		t.Fatal(err)
	}
	for _, free := range []int64{1_000_000, 0} {
		ledger.SetModelFree(billing.ModelFreeLimits{PersonMicros: free, ServiceMicros: 20_000})
		a := get("u-lee", false)
		var until time.Time
		if err := json.Unmarshal(a["officialPausedUntil"], &until); err != nil || !until.After(time.Now()) || a["modelFreeService"] != nil || (a["modelFree"] != nil) != (free > 0) {
			t.Errorf("at the cap with %d free: %s %s %s %v", free, a["officialPausedUntil"], a["modelFree"], a["modelFreeService"], err)
		}
		if a := get("u-lee", true); a["officialPausedUntil"] != nil {
			t.Errorf("with Official off: %s", a["officialPausedUntil"])
		}
	}
	ledger.SetModelFree(billing.ModelFreeLimits{PersonMicros: 1_000_000, ServiceMicros: 10_000_000})
	if a := get("u-operator", true); a["modelFree"] != nil || a["modelFreeService"] != nil {
		t.Errorf("with Official off: %s %s", a["modelFree"], a["modelFreeService"])
	}
}

func jsonNumber(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}
