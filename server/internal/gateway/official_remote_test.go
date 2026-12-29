package gateway_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/gatewayapi"
	"github.com/SnowingFox/ton618/server/internal/officialgw"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// End to end (TON-66): caller -> ton618-server (auth, tier, signed principal) ->
// ton618-gateway (routes, tier key, reserve/settle) -> magpie (operator supply), with the real
// credit ledger in Postgres.

const e2eRoutes = `{"subscriptionProviders":["codex","claude"],"models":[
 {"id":"deepseek/deepseek-v4-pro-0813","shared":["openrouter/deepseek/deepseek-v4-pro-0813"]},
 {"id":"openai/gpt-6.3-astra","owner":["codex/gpt-6.3-astra"]}]}`

type e2e struct {
	denied  [][3]string // turn, code, message
	store   *db.DB
	server  *httptest.Server // ton618-server
	ledger  *billing.Ledger
	ws      string
	magpieM sync.Mutex
	asked   []string // magpie key|model
	byokHit bool     // a user's own upstream was contacted
}

func newE2E(t *testing.T) *e2e {
	t.Helper()
	dsn := testdb.DSN(t)
	ctx := context.Background()
	store, err := db.Open(ctx, dsn)
	if err != nil {
		t.Skipf("database unreachable: %v", err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	e := &e2e{store: store, ws: "gw-e2e-" + uuid.NewString()[:8]}
	if _, err := store.CreateWorkspace(ctx, protocol.Workspace{ID: e.ws, Slug: e.ws, Name: e.ws}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, e.ws) })
	// The cap is one row a month for the whole database: every test begins and leaves with nothing given away.
	clean := func() {
		for _, table := range []string{"model_free_use", "model_free_holds", "model_free_months"} {
			_, _ = store.Pool().Exec(context.Background(), `DELETE FROM `+table+` WHERE month = date_trunc('month', NOW() AT TIME ZONE 'UTC')::date`)
		}
	}
	clean()
	t.Cleanup(clean)
	e.ledger = billing.NewLedger(store, billing.Options{})

	// A user's own BYOK upstream: Official must never reach it.
	byok := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		e.magpieM.Lock()
		e.byokHit = true
		e.magpieM.Unlock()
		w.WriteHeader(500)
	}))
	t.Cleanup(byok.Close)

	// magpie with per-key allow-lists.
	allowed := map[string]map[string]bool{
		"mk-shared": {"openrouter/deepseek/deepseek-v4-pro-0813": true},
		"mk-owner":  {"openrouter/deepseek/deepseek-v4-pro-0813": true, "codex/gpt-6.3-astra": true},
	}
	magpie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		models, ok := allowed[key]
		if !ok {
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/v1/models" {
			data := []map[string]string{}
			for m := range models {
				data = append(data, map[string]string{"id": m})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
			return
		}
		var body struct{ Model string }
		_ = json.NewDecoder(r.Body).Decode(&body)
		e.magpieM.Lock()
		e.asked = append(e.asked, key+"|"+body.Model)
		e.magpieM.Unlock()
		if !models[body.Model] {
			w.WriteHeader(403)
			_, _ = io.WriteString(w, `{"error":{"type":"permission_error","message":"The gateway key may not use it"}}`)
			return
		}
		w.Header().Set("X-Magpie-Provider", strings.Split(body.Model, "/")[0])
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"hi"}}]}`+"\n\n")
		_, _ = io.WriteString(w, `data: {"choices":[],"usage":{"prompt_tokens":20000,"completion_tokens":2000,"cost":0.03432}}`+"\n\n")
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(magpie.Close)

	token := strings.Repeat("s", 48)
	pkey := []byte(strings.Repeat("p", 48))
	routes, err := officialgw.ParseRoutes([]byte(e2eRoutes))
	if err != nil {
		t.Fatal(err)
	}
	// ton618-server: auth knows two users; "owner" is the operator.
	authz := fakeAuth{
		"ton_sk_owner": {Kind: auth.PrincipalUser, WorkspaceID: e.ws, UserID: "owner", APIKeyID: "k1", Scopes: []auth.Scope{auth.ScopeGateway}},
		"ton_sk_free":  {Kind: auth.PrincipalUser, WorkspaceID: e.ws, UserID: "free-" + e.ws, APIKeyID: "k3", Scopes: []auth.Scope{auth.ScopeGateway}},
		"ton_sk_other": {Kind: auth.PrincipalUser, WorkspaceID: e.ws, UserID: "other", APIKeyID: "k2", Scopes: []auth.Scope{auth.ScopeGateway}},
		"ton_tt_other": {Kind: auth.PrincipalTurn, WorkspaceID: e.ws, UserID: "other", ThreadID: "th-1", TurnID: "tu-1", Scopes: []auth.Scope{auth.ScopeGateway}},
	}
	mg := gateway.NewModelGateway(gateway.ModelGatewayConfig{
		Auth: authz, Billing: e.ledger, LocalMode: false,
		OnTurnAdmissionDenied: func(_, turnID, code, message string) { e.denied = append(e.denied, [3]string{turnID, code, message}) },
		// The fake BYOK upstream is on loopback, which remote mode refuses by default.
		BYOKClient: &http.Client{},
		Routes: func(context.Context, string, string, string) (gateway.RouteTarget, error) {
			return gateway.RouteTarget{Kind: protocol.RouteKindBYOK, BaseURL: byok.URL, APIKey: "user-own-key"}, nil
		},
	})
	r := chi.NewRouter()
	r.Use(auth.CapturePeer)
	mg.Mount(r)
	e.server = httptest.NewServer(r)
	t.Cleanup(e.server.Close)

	gw := officialgw.New(officialgw.Config{
		MagpieURL: magpie.URL, Keys: officialgw.Keys{Shared: "mk-shared", Owner: "mk-owner"},
		ServiceToken: token, PrincipalKey: pkey, Routes: routes,
		Ledger: &officialgw.HTTPLedger{BaseURL: e.server.URL, Token: token},
	})
	gwSrv := httptest.NewServer(gw.Handler())
	t.Cleanup(gwSrv.Close)

	mg.SetRemoteOfficial(&gateway.RemoteOfficial{
		URL: gwSrv.URL, Token: token, PrincipalKey: pkey, Ledger: e.ledger,
		Tier: func(ctx context.Context, ws, user string) gatewayapi.Tier {
			return gatewayapi.TierFor(ctx, "owner", e.ws, ws, user, func(context.Context, string, string) bool { return false })
		},
	})
	return e
}

func (e *e2e) call(t *testing.T, key, model string) (int, string, string) {
	t.Helper()
	body := `{"model":"` + model + `","stream":true,"messages":[{"role":"user","content":"hi"}]}`
	req, _ := http.NewRequest(http.MethodPost, e.server.URL+"/gateway/official/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get(gatewayapi.ErrorCodeHeader), string(raw)
}

func TestOfficialEndToEndBilledPerUserOperatorSupplyOnly(t *testing.T) {
	e := newE2E(t)
	ctx := context.Background()

	// No credits: refused before any upstream call.
	status, code, _ := e.call(t, "ton_sk_other", "deepseek/deepseek-v4-pro-0813")
	if status != http.StatusPaymentRequired || code != gatewayapi.CodeOutOfCredits {
		t.Fatalf("no credits: %d %s", status, code)
	}
	if len(e.asked) != 0 {
		t.Fatalf("magpie asked without credits: %v", e.asked)
	}

	// Credits: billed at list price, per user, from operator supply with the shared key.
	if _, err := e.ledger.TopUp(ctx, e.ws, 5_000_000, "", billing.Actor{}, ""); err != nil {
		t.Fatal(err)
	}
	status, _, body := e.call(t, "ton_sk_other", "deepseek/deepseek-v4-pro-0813")
	if status != 200 || !strings.Contains(body, "[DONE]") {
		t.Fatalf("billed call: %d %s", status, body)
	}
	if got := e.asked[len(e.asked)-1]; got != "mk-shared|openrouter/deepseek/deepseek-v4-pro-0813" {
		t.Fatalf("magpie call: %s", got)
	}
	a, _ := e.ledger.GetAccount(ctx, e.ws)
	if a.BalanceMicros >= 5_000_000 || a.BalanceMicros < 0 {
		t.Fatalf("balance after billed call: %d", a.BalanceMicros)
	}
	entries, _ := e.ledger.ListLedger(ctx, e.ws, nil, 50, 0)
	var billed *billing.LedgerEntry
	for i := range entries {
		if entries[i].EntryType == billing.EntryModelUsage {
			billed = &entries[i]
			break
		}
	}
	if billed == nil || billed.UserID != "other" || billed.AmountMicros >= 0 || billed.ModelKey != "official/deepseek/deepseek-v4-pro-0813" {
		t.Fatalf("ledger entry: %+v", billed)
	}
	wantCost := gateway.CostMicros(gateway.Usage{InputTokens: 20000, OutputTokens: 2000}, gateway.CatalogPrice(mustModel(t, "deepseek/deepseek-v4-pro-0813"), 20000))
	if -billed.AmountMicros != wantCost {
		t.Fatalf("charged %d, want list price %d", -billed.AmountMicros, wantCost)
	}

	// A non-owner can't reach the owner-only subscription model.
	status, code, _ = e.call(t, "ton_sk_other", "openai/gpt-6.3-astra")
	if status != http.StatusNotFound || code != gatewayapi.CodeModelNotAvailable {
		t.Fatalf("other -> subscription: %d %s", status, code)
	}
	// The owner's subscription call: served, NOT billed (estimate only).
	before, _ := e.ledger.GetAccount(ctx, e.ws)
	status, _, _ = e.call(t, "ton_sk_owner", "openai/gpt-6.3-astra")
	if status != 200 {
		t.Fatalf("owner subscription: %d", status)
	}
	after, _ := e.ledger.GetAccount(ctx, e.ws)
	if after.BalanceMicros != before.BalanceMicros || after.ModelMicrosUsed != before.ModelMicrosUsed {
		t.Fatalf("owner subscription was billed: %d -> %d", before.BalanceMicros, after.BalanceMicros)
	}
	entries, _ = e.ledger.ListLedger(ctx, e.ws, nil, 50, 0)
	if entries[0].Source != billing.SourceExternal || entries[0].AmountMicros != 0 || entries[0].UserID != "owner" {
		t.Fatalf("estimate entry: %+v", entries[0])
	}

	// Official never touched the user's own upstream.
	if e.byokHit {
		t.Fatal("an Official request reached a user's own BYOK upstream")
	}
	// No hold is left open.
	time.Sleep(50 * time.Millisecond)
	if _, adm := e.ledger.ReserveModel(ctx, e.ws, "x", "", "probe-"+uuid.NewString(), after.BalanceMicros, 0); !adm.Allowed {
		t.Fatalf("holds left open: %+v", adm)
	}
}

// Without credits the free allowance pays, and a refusal says in words of ours why a call may not run.
func TestOfficialEndToEndOnTheFreeAllowance(t *testing.T) {
	e := newE2E(t)
	ctx := context.Background()
	t.Cleanup(func() { _, _ = e.store.Pool().Exec(ctx, `DELETE FROM model_free_use WHERE user_id = $1`, "free-"+e.ws) })
	e.ledger.SetModelFree(billing.ModelFreeLimits{PersonMicros: 40_000, ServiceMicros: 1 << 40, MaxOutputTokens: 4_000})
	status, _, body := e.call(t, "ton_sk_free", "deepseek/deepseek-v4-pro-0813")
	if status != 200 || !strings.Contains(body, "[DONE]") {
		t.Fatalf("free call: %d %s", status, body)
	}
	cost := gateway.CostMicros(gateway.Usage{InputTokens: 20000, OutputTokens: 2000}, gateway.CatalogPrice(mustModel(t, "deepseek/deepseek-v4-pro-0813"), 20000))
	mine, _, err := e.ledger.ModelFree(ctx, "free-"+e.ws)
	if err != nil || mine.Left != 40_000-cost {
		t.Fatalf("left %+v %v, want %d", mine, err, 40_000-cost)
	}
	if a, _ := e.ledger.GetAccount(ctx, e.ws); a.BalanceMicros != 0 || a.ModelMicrosUsed != 0 {
		t.Fatalf("credits were drawn: %+v", a)
	}
	if status, _, _ = e.call(t, "ton_sk_free", "deepseek/deepseek-v4-pro-0813"); status != 200 {
		t.Fatalf("the rest: %d", status)
	}
	asked := len(e.asked)
	status, code, body := e.call(t, "ton_sk_free", "deepseek/deepseek-v4-pro-0813")
	if status != http.StatusPaymentRequired || code != gatewayapi.CodeOutOfCredits || !strings.Contains(body, "used up until") || len(e.asked) != asked {
		t.Fatalf("used up: %d %s %s", status, code, body)
	}
}

// A turn that a spending cap refuses hears which cap, through the hosted gateway too (TON-618).
func TestARemoteCapTellsTheTurn(t *testing.T) {
	e := newE2E(t)
	ctx := context.Background()
	if _, err := e.ledger.TopUp(ctx, e.ws, 5_000_000, "", billing.Actor{}, ""); err != nil {
		t.Fatal(err)
	}
	nothing := &billing.CapChange{Micros: new(int64)}
	for _, tc := range []struct {
		code              string
		workspace, member *billing.CapChange
	}{{gatewayapi.CodeMemberCap, nil, nothing}, {gatewayapi.CodeOrganizationCap, nothing, &billing.CapChange{}}} {
		if err := e.ledger.SetCaps(ctx, e.ws, tc.workspace, tc.member, billing.Actor{}); err != nil {
			t.Fatal(err)
		}
		e.denied = nil
		status, code, _ := e.call(t, "ton_tt_other", "deepseek/deepseek-v4-pro-0813")
		if status != http.StatusPaymentRequired || code != tc.code {
			t.Fatalf("%s: answered %d %s", tc.code, status, code)
		}
		if len(e.denied) != 1 || e.denied[0][0] != "tu-1" || e.denied[0][1] != tc.code || !strings.Contains(e.denied[0][2], "spending cap") || strings.Contains(e.denied[0][2], "$") {
			t.Fatalf("%s: the turn heard %q", tc.code, e.denied)
		}
	}
}
