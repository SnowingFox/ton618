package gateway_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/gatewayapi"
	"github.com/SnowingFox/ton618/server/internal/officialgw"
)

// Public routes, real gateway, local HTTP ledger and private PostgreSQL.
// Only the provider is a stand-in. Its Read boundaries don't change its price.
type paidCallSupply func(*http.Request) (*http.Response, error)

func (f paidCallSupply) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func paidCallCall(t *testing.T, e *e2e, endpoint string, stream bool, maxout int, serve func(limit int) []string) (int, string) {
	t.Helper()
	routes, err := officialgw.LoadRoutes("../../../deploy/lighthouse/gateway/routes.json")
	if err != nil {
		t.Fatal(err)
	}
	supply := paidCallSupply(func(r *http.Request) (*http.Response, error) {
		var b struct {
			Model string `json:"model"`
			Max   int    `json:"max_tokens"`
			Out   int    `json:"max_output_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
			t.Fatal(err)
		}
		if b.Model != "openrouter/openai/gpt-6.3-astra" {
			t.Fatalf("unexpected route %q", b.Model)
		}
		var parts []io.Reader
		for _, s := range serve(max(b.Max, b.Out)) {
			parts = append(parts, strings.NewReader(s))
		}
		ct := "application/json"
		if stream {
			ct = "text/event-stream"
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {ct}}, Body: io.NopCloser(io.MultiReader(parts...))}, nil
	})
	token := strings.Repeat("s", 48) // newE2E's loopback stub
	key := []byte(strings.Repeat("f", 48))
	g := officialgw.New(officialgw.Config{MagpieURL: "http://local.invalid", Keys: officialgw.Keys{Shared: "test-only"}, Client: &http.Client{Transport: supply}, ServiceToken: token, PrincipalKey: key, Routes: routes, Ledger: &officialgw.HTTPLedger{BaseURL: e.server.URL, Token: token}})
	p := gatewayapi.Principal{WorkspaceID: e.ws, UserID: "free-" + e.ws, RequestID: "call-" + e.ws, Tier: gatewayapi.TierShared, Expires: time.Now().Add(time.Minute).Unix()}
	signed, err := gatewayapi.SignPrincipal(p, key)
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"model": "openai/gpt-6.3-astra", "stream": stream}
	if endpoint == "responses" {
		body["max_output_tokens"] = maxout
		body["input"] = "A short question"
	} else {
		body["max_tokens"] = maxout
		body["messages"] = []map[string]string{{"role": "user", "content": "A short question"}}
	}
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest("POST", "/v1/"+endpoint, strings.NewReader(string(raw)))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set(gatewayapi.PrincipalHeader, signed)
	w := httptest.NewRecorder()
	g.Handler().ServeHTTP(w, req)
	return w.Code, w.Body.String()
}

func TestTheProvidersCostIsBookedWhereverAReadEnds(t *testing.T) {
	for _, mode := range []string{"JSON", "SSE", "Responses SSE", "JSON over 32 KiB"} {
		for _, split := range []bool{false, true} {
			if mode == "JSON over 32 KiB" && split {
				continue
			}
			t.Run(fmt.Sprintf("%s/split=%t", mode, split), func(t *testing.T) {
				e := newE2E(t)
				ctx := t.Context()
				const initial = 2_000_000
				if _, err := e.ledger.TopUp(ctx, e.ws, initial, "", billing.Actor{}, ""); err != nil {
					t.Fatal(err)
				}
				e.ledger.SetModelFree(billing.ModelFreeLimits{PersonMicros: 1_000_000, ServiceMicros: 10_000_000, MaxOutputTokens: 16000, Calls: 4, CallsPerMinute: 20})
				paidCallUse(t, e, "free-"+e.ws, 999900)
				endpoint := "chat/completions"
				if mode == "Responses SSE" {
					endpoint = "responses"
				}
				stream := strings.Contains(mode, "SSE")
				expected := int64(200) // 20 prompt and one answer at 8 and 40 per million
				payload := ""
				if !stream {
					out, text := 1, "hi"
					if mode == "JSON over 32 KiB" {
						out, text = 8000, strings.Repeat("word ", 8000)
						expected = 320160
					}
					payload = fmt.Sprintf(`{"choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":20,"completion_tokens":%d,"cost":%.6f}}`, text, out, float64(expected)/1e6)
				} else if endpoint == "responses" {
					payload = "data: " + `{"type":"response.output_text.delta","delta":"hi"}` + "\n\ndata: " + `{"type":"response.completed","response":{"usage":{"input_tokens":20,"output_tokens":1,"cost":0.000200}}}` + "\n\n"
				} else {
					payload = "data: " + `{"choices":[{"delta":{"content":"hi"}}]}` + "\n\ndata: " + `{"choices":[],"usage":{"prompt_tokens":20,"completion_tokens":1,"cost":0.000200}}` + "\n\ndata: [DONE]\n\n"
				}
				status, got := paidCallCall(t, e, endpoint, stream, 12000, func(int) []string {
					if !split {
						return []string{payload}
					}
					at := strings.Index(payload, `"cost"`) + 3
					return []string{payload[:at], payload[at:]}
				})
				if status != 200 || got != payload {
					t.Fatalf("didn't receive complete provider answer: status=%d received=%d want=%d", status, len(got), len(payload))
				}
				a, err := e.ledger.GetAccount(ctx, e.ws)
				if err != nil {
					t.Fatal(err)
				}
				me, _, err := e.ledger.ModelFree(ctx, "free-"+e.ws)
				if err != nil {
					t.Fatal(err)
				}
				paid, free := initial-a.BalanceMicros, 100-me.Left
				t.Logf("provider=%d free=%d credits=%d total=%d received=%d", expected, free, paid, free+paid, len(got))
				if paid+free != expected || free != 100 {
					t.Error("provider total and ledger differ")
				}
			})
		}
	}
}

func paidCallUse(t *testing.T, e *e2e, u string, amount int64) {
	t.Helper()
	ctx := t.Context()
	h, a := e.ledger.ReserveModel(ctx, e.ws, u, "past-"+u, amount, 1)
	if !a.Allowed || h.FreeMicros != amount {
		t.Fatalf("seed hold %d got %d %s", amount, h.FreeMicros, a.Code)
	}
	if v, err := e.ledger.SettleModel(ctx, h.ID, billing.ModelUsage{WorkspaceID: e.ws, UserID: u, InputTokens: 1, CostMicros: amount}); err != nil || v != 0 {
		t.Fatalf("seed paid=%d err=%v", v, err)
	}
}

// The provider honors the gateway's output limit. Its answer fits in one read.
func TestAtTheCapACallFitsItsCreditsOrDoesNotRun(t *testing.T) {
	for _, balance := range []int64{500_000, 0, 50_000} {
		t.Run(fmt.Sprintf("credits_%d", balance), func(t *testing.T) {
			e := newE2E(t)
			ctx := t.Context()
			user := "free-" + e.ws
			m := billing.ModelFreeLimits{PersonMicros: 1_000_000, ServiceMicros: 10_000_000, MaxOutputTokens: 16_000, Calls: 4, CallsPerMinute: 20}
			e.ledger.SetModelFree(m)
			_, before, err := e.ledger.ModelFree(ctx, user)
			if err != nil {
				t.Fatal(err)
			}
			if before.HeldMicros != 0 || before.UsedMicros > m.ServiceMicros {
				t.Fatalf("unexpected prior use %+v", before)
			}
			for n := m.ServiceMicros - before.UsedMicros; n > 0; n -= m.PersonMicros {
				paidCallUse(t, e, fmt.Sprintf("past-%s-%d", e.ws, n), min(n, m.PersonMicros))
			}
			_, before, err = e.ledger.ModelFree(ctx, user)
			if err != nil || before.UsedMicros != m.ServiceMicros {
				t.Fatalf("seed state %+v %v", before, err)
			}
			if balance > 0 {
				if _, err := e.ledger.TopUp(ctx, e.ws, balance, "", billing.Actor{}, ""); err != nil {
					t.Fatal(err)
				}
			}
			var sent, used int
			var price int64
			var payload string
			status, answer := paidCallCall(t, e, "chat/completions", false, 12000, func(limit int) []string {
				sent = limit
				used = min(8000, limit)
				price = int64(160 + 40*used)
				payload = fmt.Sprintf(`{"choices":[{"message":{"content":%q}}],"usage":{"prompt_tokens":20,"completion_tokens":%d,"cost":%.6f}}`, strings.Repeat("x ", used), used, float64(price)/1e6)
				return []string{payload}
			})
			_, after, err := e.ledger.ModelFree(ctx, user)
			if err != nil {
				t.Fatal(err)
			}
			a, err := e.ledger.GetAccount(ctx, e.ws)
			if err != nil {
				t.Fatal(err)
			}
			charged := balance - a.BalanceMicros
			t.Logf("limit sent=%d tokens used=%d provider=%d credits charged=%d cap=%d service used after=%d HTTP=%d upstream bytes=%d bytes returned=%d", sent, used, price, charged, m.ServiceMicros, after.UsedMicros, status, len(payload), len(answer))
			if after.UsedMicros > m.ServiceMicros {
				t.Error("new spending beyond an already exhausted cap")
			}
			if status == 200 && (len(payload) == 0 || answer != payload || price != charged) {
				t.Error("paid request must be affordable and delivered")
			}
			if status != 200 && (sent != 0 || charged != 0) {
				t.Error("a refused request must not run or cost anything")
			}
			if balance == 0 && status != 402 || balance == 500000 && status != 200 {
				t.Error("control failed")
			}
		})
	}
}
