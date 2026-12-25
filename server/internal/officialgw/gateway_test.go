package officialgw

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/gatewayapi"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

var (
	svcToken = strings.Repeat("t", 40)
	pKey     = []byte(strings.Repeat("k", 40))
)

const testRoutes = `{
  "subscriptionProviders": ["codex","claude"],
  "models": [
    {"id":"deepseek/deepseek-v4-pro-0813","shared":["openrouter/deepseek/deepseek-v4-pro-0813"]},
    {"id":"openai/gpt-6.3-astra","owner":["codex/gpt-6.3-astra"],"team":["codex/gpt-6.3-astra"]}
  ]
}`

// fakeMagpie enforces per-key allow-lists like magpie does and records what each key asked.
type fakeMagpie struct {
	mu      sync.Mutex
	allowed map[string][]string // key -> models
	calls   []string            // key|model
	reply   func(w http.ResponseWriter, model string)
}

func (f *fakeMagpie) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		models, ok := f.allowed[key]
		if !ok {
			w.WriteHeader(401)
			_, _ = io.WriteString(w, `{"error":{"type":"authentication_error","message":"not an enabled magpie gateway key"}}`)
			return
		}
		if r.URL.Path == "/v1/models" {
			data := []map[string]string{}
			for _, m := range models {
				data = append(data, map[string]string{"id": m})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
			return
		}
		var body struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.calls = append(f.calls, key+"|"+body.Model)
		f.mu.Unlock()
		allowed := false
		for _, m := range models {
			if m == body.Model {
				allowed = true
			}
		}
		if !allowed {
			w.WriteHeader(403)
			_, _ = io.WriteString(w, `{"error":{"type":"permission_error","message":"The gateway key may not use `+body.Model+`"}}`)
			return
		}
		f.reply(w, body.Model)
	})
}

type fakeLedger struct {
	mu       sync.Mutex
	balance  int64
	holds    map[string]int64
	reports  []gatewayapi.UsageReport
	extended int
}

func (l *fakeLedger) Reserve(_ context.Context, r gatewayapi.ReserveRequest) (gatewayapi.ReserveResponse, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	avail := l.balance
	for _, h := range l.holds {
		avail -= h
	}
	if avail <= 0 {
		return gatewayapi.ReserveResponse{Allowed: false, Code: gatewayapi.CodeOutOfCredits}, nil
	}
	amt := min(r.Micros, avail)
	l.holds[r.RequestID] = amt
	return gatewayapi.ReserveResponse{Allowed: true, Micros: amt}, nil
}

func (l *fakeLedger) Extend(_ context.Context, r gatewayapi.ExtendRequest) (gatewayapi.ExtendResponse, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.extended++
	cur := l.holds[r.RequestID]
	avail := l.balance
	for _, h := range l.holds {
		avail -= h
	}
	grow := min(r.Micros-cur, max(0, avail))
	l.holds[r.RequestID] = cur + grow
	return gatewayapi.ExtendResponse{Micros: cur + grow}, nil
}

func (l *fakeLedger) Report(_ context.Context, u gatewayapi.UsageReport) (gatewayapi.UsageResponse, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.reports = append(l.reports, u)
	held := l.holds[u.RequestID]
	delete(l.holds, u.RequestID)
	if u.Kind != gatewayapi.UsageBilled {
		return gatewayapi.UsageResponse{}, nil
	}
	c := min(u.ListCostMicros, held)
	l.balance -= c
	return gatewayapi.UsageResponse{ChargedMicros: c}, nil
}

type harness struct {
	gw     *Gateway
	srv    *httptest.Server
	magpie *fakeMagpie
	ledger *fakeLedger
}

func newHarness(t *testing.T, balance int64) *harness {
	t.Helper()
	routes, err := ParseRoutes([]byte(testRoutes))
	if err != nil {
		t.Fatal(err)
	}
	fm := &fakeMagpie{
		allowed: map[string][]string{
			"k-shared": {"openrouter/deepseek/deepseek-v4-pro-0813"},
			"k-team":   {"openrouter/deepseek/deepseek-v4-pro-0813"},
			"k-owner":  {"openrouter/deepseek/deepseek-v4-pro-0813", "codex/gpt-6.3-astra"},
		},
		reply: func(w http.ResponseWriter, model string) {
			w.Header().Set("X-Magpie-Provider", strings.Split(model, "/")[0])
			_, _ = io.WriteString(w, `{"id":"x","choices":[{"message":{"content":"hi"}}],"usage":{"prompt_tokens":1000,"completion_tokens":100}}`)
		},
	}
	mag := httptest.NewServer(fm.handler())
	t.Cleanup(mag.Close)
	led := &fakeLedger{balance: balance, holds: map[string]int64{}}
	gw := New(Config{
		MagpieURL: mag.URL, Keys: Keys{Shared: "k-shared", Team: "k-team", Owner: "k-owner"},
		ServiceToken: svcToken, PrincipalKey: pKey, Routes: routes, Ledger: led,
	})
	srv := httptest.NewServer(gw.Handler())
	t.Cleanup(srv.Close)
	return &harness{gw: gw, srv: srv, magpie: fm, ledger: led}
}

var reqSeq int

func (h *harness) call(t *testing.T, tier gatewayapi.Tier, model string, stream bool) (*http.Response, string) {
	t.Helper()
	reqSeq++
	p := gatewayapi.Principal{WorkspaceID: "ws1", UserID: "u1", Tier: tier, RequestID: fmt.Sprintf("gwr_%d", reqSeq),
		Expires: time.Now().Add(time.Minute).Unix()}
	tok, err := gatewayapi.SignPrincipal(p, pKey)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"model":%q,"stream":%v,"messages":[{"role":"user","content":"hi"}]}`, model, stream)
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/v1/chat/completions", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+svcToken)
	req.Header.Set(gatewayapi.PrincipalHeader, tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(raw)
}

// The owner's hard rule: an Official request resolves only to operator supply in magpie.
func TestOfficialResolvesOnlyToOperatorSupply(t *testing.T) {
	routes, err := ParseRoutes([]byte(testRoutes))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range provider.OfficialCatalog() {
		for _, tier := range []gatewayapi.Tier{gatewayapi.TierShared, gatewayapi.TierTeam, gatewayapi.TierOwner} {
			for _, target := range routes.Targets(m.ID, tier) {
				if err := validTarget(target); err != nil {
					t.Fatalf("%s/%s resolves to %q: %v", m.ID, tier, target, err)
				}
			}
		}
	}
	// The shipped routes too.
	shipped, err := LoadRoutes("../../../deploy/lighthouse/gateway/routes.json")
	if err != nil {
		t.Fatalf("shipped routes.json: %v", err)
	}
	for _, e := range shipped.Models {
		for _, target := range shipped.Targets(e.ID, gatewayapi.TierShared) {
			if shipped.IsSubscription(target) {
				t.Fatalf("shipped shared tier of %s uses subscription %s", e.ID, target)
			}
		}
	}
	// Anything that could carry a user's credential or another upstream is refused at load.
	for _, bad := range []string{
		`{"models":[{"id":"deepseek/deepseek-v4-pro-0813","shared":["https://api.deepseek.com/v1"]}]}`,
		`{"models":[{"id":"deepseek/deepseek-v4-pro-0813","shared":["subscription:codex/gpt-6.3-astra"]}]}`,
		`{"models":[{"id":"deepseek/deepseek-v4-pro-0813","shared":["byok:prov-123/deepseek-v4-pro"]}]}`,
		`{"models":[{"id":"deepseek/deepseek-v4-pro-0813","shared":["official/deepseek/deepseek-v4-pro-0813"]}]}`,
		`{"models":[{"id":"openai/gpt-6.3-astra","shared":["codex/gpt-6.3-astra"]}]}`, // subscription for everyone
		`{"models":[{"id":"not/in-catalog","shared":["openrouter/x/y"]}]}`,
	} {
		if _, err := ParseRoutes([]byte(bad)); err == nil {
			t.Fatalf("routes accepted %s", bad)
		}
	}
}

func TestTiersIsolateSubscriptionSupply(t *testing.T) {
	h := newHarness(t, 1_000_000)
	// A shared caller asking for an owner-only subscription model gets nothing, and magpie is
	// never even asked.
	resp, body := h.call(t, gatewayapi.TierShared, "openai/gpt-6.3-astra", false)
	if resp.StatusCode != 404 || resp.Header.Get(gatewayapi.ErrorCodeHeader) != gatewayapi.CodeModelNotAvailable {
		t.Fatalf("shared -> subscription model: %d %s", resp.StatusCode, body)
	}
	if len(h.magpie.calls) != 0 {
		t.Fatalf("magpie was called: %v", h.magpie.calls)
	}
	// A team caller reaches the team target with the TEAM key; magpie's allow-list for that key
	// has no codex account (owner-only), so it is refused there too.
	resp, _ = h.call(t, gatewayapi.TierTeam, "openai/gpt-6.3-astra", false)
	if resp.StatusCode == 200 {
		t.Fatal("team caller was served by an owner-only subscription")
	}
	for _, c := range h.magpie.calls {
		if strings.HasPrefix(c, "k-owner|") || strings.HasPrefix(c, "k-shared|codex") {
			t.Fatalf("wrong key used: %v", h.magpie.calls)
		}
	}
	// The owner is served by the subscription and NOT billed (estimate only).
	before := h.ledger.balance
	resp, body = h.call(t, gatewayapi.TierOwner, "openai/gpt-6.3-astra", false)
	if resp.StatusCode != 200 {
		t.Fatalf("owner: %d %s", resp.StatusCode, body)
	}
	last := h.ledger.reports[len(h.ledger.reports)-1]
	if last.Kind != gatewayapi.UsageEstimate || last.ListCostMicros <= 0 || h.ledger.balance != before || last.UserID != "u1" {
		t.Fatalf("owner subscription usage: %+v balance %d->%d", last, before, h.ledger.balance)
	}
}

func TestSharedCallIsBilledAtListPrice(t *testing.T) {
	h := newHarness(t, 1_000_000)
	resp, body := h.call(t, gatewayapi.TierShared, "deepseek/deepseek-v4-pro-0813", false)
	if resp.StatusCode != 200 {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if got := h.magpie.calls[0]; got != "k-shared|openrouter/deepseek/deepseek-v4-pro-0813" {
		t.Fatalf("magpie call = %s", got)
	}
	last := h.ledger.reports[len(h.ledger.reports)-1]
	if last.Kind != gatewayapi.UsageBilled || last.InputTokens != 1000 || last.OutputTokens != 100 || last.ServedBy != "openrouter" {
		t.Fatalf("report: %+v", last)
	}
	if h.ledger.balance >= 1_000_000 || len(h.ledger.holds) != 0 {
		t.Fatalf("not charged or hold left open: balance %d holds %v", h.ledger.balance, h.ledger.holds)
	}
}

func TestOutOfCreditsRefusedBeforeUpstream(t *testing.T) {
	h := newHarness(t, 0)
	resp, body := h.call(t, gatewayapi.TierShared, "deepseek/deepseek-v4-pro-0813", false)
	if resp.StatusCode != 402 || resp.Header.Get(gatewayapi.ErrorCodeHeader) != gatewayapi.CodeOutOfCredits {
		t.Fatalf("%d %s", resp.StatusCode, body)
	}
	if len(h.magpie.calls) != 0 {
		t.Fatal("an out-of-credits call reached magpie")
	}
}

func TestStreamStopsWhenCreditsRunOut(t *testing.T) {
	h := newHarness(t, 0)
	h.ledger.balance = 3_000 // a few thousand micro-dollars
	h.gw.cfg.ExtendStep = 100
	h.magpie.reply = func(w http.ResponseWriter, model string) {
		w.Header().Set("Content-Type", "text/event-stream")
		fl := w.(http.Flusher)
		chunk := `data: {"choices":[{"delta":{"content":"` + strings.Repeat("x", 4000) + `"}}]}` + "\n\n"
		for i := 0; i < 200; i++ {
			if _, err := io.WriteString(w, chunk); err != nil {
				return
			}
			fl.Flush()
		}
		_, _ = io.WriteString(w, "data: [DONE]\n\n")
	}
	resp, body := h.call(t, gatewayapi.TierShared, "deepseek/deepseek-v4-pro-0813", true)
	if resp.StatusCode != 200 {
		t.Fatalf("%d", resp.StatusCode)
	}
	if !strings.Contains(body, "out_of_credits") || strings.Contains(body, "[DONE]") {
		t.Fatalf("stream was not stopped (len %d)", len(body))
	}
	if h.ledger.balance < 0 {
		t.Fatalf("balance negative: %d", h.ledger.balance)
	}
	last := h.ledger.reports[len(h.ledger.reports)-1]
	if last.ErrorCode != gatewayapi.CodeOutOfCredits {
		t.Fatalf("report: %+v", last)
	}
}

func TestErrorClassification(t *testing.T) {
	cases := []struct {
		status int
		body   string
		code   string
	}{
		{429, `{"error":{"type":"usage_limit_reached","message":"usage limit reached: every account that serves x"}}`, gatewayapi.CodeSupplyExhausted},
		{429, `{"error":{"type":"rate_limit_error","message":"slow down"}}`, gatewayapi.CodeUpstreamBusy},
		{529, `{"error":{"type":"overloaded_error"}}`, gatewayapi.CodeUpstreamBusy},
		{400, `{"error":{"type":"context_length_exceeded","message":"too long"}}`, gatewayapi.CodeContextLength},
		{404, `{"error":{"message":"magpie knows no model"}}`, gatewayapi.CodeModelNotAvailable},
		{401, `{"error":{"type":"authentication_error","message":"OpenRouter: User not found"}}`, gatewayapi.CodeUpstreamAuth},
		{502, `upstream down`, gatewayapi.CodeUpstreamError},
	}
	for _, c := range cases {
		_, code, msg := Classify(c.status, []byte(c.body))
		if code != c.code {
			t.Errorf("%d %s -> %s, want %s", c.status, c.body, code, c.code)
		}
		if strings.Contains(strings.ToLower(msg), "openrouter") || strings.Contains(msg, "account") {
			t.Errorf("message leaks upstream detail: %q", msg)
		}
	}
}

func TestRejectsBadServiceTokenPrincipalAndReplay(t *testing.T) {
	h := newHarness(t, 1_000_000)
	req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/v1/chat/completions", strings.NewReader(`{"model":"deepseek/deepseek-v4-pro-0813"}`))
	req.Header.Set("Authorization", "Bearer wrong")
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != 401 {
		t.Fatalf("bad service token: %d", resp.StatusCode)
	}
	p := gatewayapi.Principal{WorkspaceID: "ws1", UserID: "u1", Tier: gatewayapi.TierShared, RequestID: "gwr_replay", Expires: time.Now().Add(time.Minute).Unix()}
	tok, _ := gatewayapi.SignPrincipal(p, pKey)
	send := func() int {
		req, _ := http.NewRequest(http.MethodPost, h.srv.URL+"/v1/chat/completions", strings.NewReader(`{"model":"deepseek/deepseek-v4-pro-0813","messages":[]}`))
		req.Header.Set("Authorization", "Bearer "+svcToken)
		req.Header.Set(gatewayapi.PrincipalHeader, tok)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	if s := send(); s != 200 {
		t.Fatalf("first: %d", s)
	}
	if s := send(); s != 401 {
		t.Fatalf("replay accepted: %d", s)
	}
}

func TestStatusListsModelsPerTier(t *testing.T) {
	h := newHarness(t, 1_000_000)
	st := h.gw.status.get(context.Background())
	if !st.OK {
		t.Fatalf("status: %+v", st)
	}
	if got := st.Models[gatewayapi.TierShared]; len(got) != 1 || got[0] != "deepseek/deepseek-v4-pro-0813" {
		t.Fatalf("shared models: %v", got)
	}
	if got := st.Models[gatewayapi.TierOwner]; len(got) != 2 {
		t.Fatalf("owner models: %v", got)
	}
	if mk := st.Makers["openai"]; mk.Shared || !mk.Owner {
		t.Fatalf("openai availability: %+v", mk)
	}
}
