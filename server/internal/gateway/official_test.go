package gateway_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// --- usage fixtures (captured from Magpie, trimmed) ---

const anthropicSSE = `event: message_start
data: {"message":{"content":[],"id":"msg_1","model":"auto/claude-sonnet-5-5","role":"assistant","type":"message","usage":{"input_tokens":35,"output_tokens":1,"cache_read_input_tokens":100,"cache_creation_input_tokens":20}},"type":"message_start"}

event: content_block_delta
data: {"delta":{"text":"Hi! What","type":"text_delta"},"index":0,"type":"content_block_delta"}

event: message_delta
data: {"delta":{"stop_reason":"end_turn"},"type":"message_delta","usage":{"output_tokens":13}}

event: message_stop
data: {"type":"message_stop"}

`

const anthropicJSON = `{"content":[{"text":"Hi","type":"text"}],"id":"msg_2","model":"m","role":"assistant","type":"message","usage":{"input_tokens":35,"output_tokens":13,"cache_read_input_tokens":4,"cache_creation_input_tokens":2}}`

const chatSSE = `data: {"choices":[{"delta":{"content":"Hi"},"index":0}],"id":"c1","object":"chat.completion.chunk","usage":null}

data: {"choices":[{"delta":{},"finish_reason":"stop","index":0}],"id":"c1","object":"chat.completion.chunk","usage":null}

data: {"choices":[],"id":"c1","object":"chat.completion.chunk","usage":{"completion_tokens":13,"prompt_tokens":35,"total_tokens":48,"prompt_tokens_details":{"cached_tokens":5}}}

data: [DONE]

: astergate-usage {"schema_version":2}

`

const chatJSON = `{"choices":[{"finish_reason":"stop","index":0,"message":{"content":"Hi","role":"assistant"}}],"id":"c2","object":"chat.completion","usage":{"completion_tokens":13,"prompt_tokens":35,"total_tokens":48}}`

const responsesSSE = `event: response.created
data: {"response":{"id":"r1","status":"in_progress","usage":null},"type":"response.created"}

event: response.output_text.delta
data: {"delta":"Hi","type":"response.output_text.delta"}

event: response.completed
data: {"response":{"id":"r1","status":"completed","usage":{"input_tokens":35,"input_tokens_details":{"cache_write_tokens":3,"cached_tokens":7},"output_tokens":14,"output_tokens_details":{"reasoning_tokens":0},"total_tokens":49}},"type":"response.completed"}

`

const responsesJSON = `{"id":"r2","object":"response","output":[],"status":"completed","usage":{"input_tokens":35,"input_tokens_details":{"cache_write_tokens":0,"cached_tokens":0},"output_tokens":13,"total_tokens":48}}`

func meter(t *testing.T, format gateway.WireFormat, stream bool, body string, chunk int) gateway.Usage {
	t.Helper()
	m := gateway.NewUsageMeter(format, stream)
	for i := 0; i < len(body); i += chunk {
		end := min(i+chunk, len(body))
		if _, err := m.Write([]byte(body[i:end])); err != nil {
			t.Fatal(err)
		}
	}
	return m.Usage()
}

func TestUsageParsing(t *testing.T) {
	cases := []struct {
		name   string
		format gateway.WireFormat
		stream bool
		body   string
		want   gateway.Usage
	}{
		{"anthropic stream", gateway.WireAnthropicMessages, true, anthropicSSE, gateway.Usage{InputTokens: 35, OutputTokens: 13, CacheReadTokens: 100, CacheWriteTokens: 20}},
		{"anthropic json", gateway.WireAnthropicMessages, false, anthropicJSON, gateway.Usage{InputTokens: 35, OutputTokens: 13, CacheReadTokens: 4, CacheWriteTokens: 2}},
		{"chat stream", gateway.WireOpenAIChat, true, chatSSE, gateway.Usage{InputTokens: 30, OutputTokens: 13, CacheReadTokens: 5}},
		{"chat json", gateway.WireOpenAIChat, false, chatJSON, gateway.Usage{InputTokens: 35, OutputTokens: 13}},
		{"responses stream", gateway.WireOpenAIResponses, true, responsesSSE, gateway.Usage{InputTokens: 25, OutputTokens: 14, CacheReadTokens: 7, CacheWriteTokens: 3}},
		{"responses json", gateway.WireOpenAIResponses, false, responsesJSON, gateway.Usage{InputTokens: 35, OutputTokens: 13}},
		{"garbage", gateway.WireOpenAIChat, false, `not json`, gateway.Usage{}},
		{"models", gateway.WireOther, false, `{"data":[]}`, gateway.Usage{}},
	}
	for _, tc := range cases {
		for _, chunk := range []int{1, 7, 64, 1 << 20} {
			if got := meter(t, tc.format, tc.stream, tc.body, chunk); got != tc.want {
				t.Fatalf("%s (chunk %d): got %+v want %+v", tc.name, chunk, got, tc.want)
			}
		}
	}
	// CRLF line endings and a final line without newline.
	crlf := strings.ReplaceAll(strings.TrimRight(chatSSE, "\n"), "\n", "\r\n")
	crlf = strings.TrimSuffix(crlf, "\r\n\r\n: astergate-usage {\"schema_version\":2}")
	if got := meter(t, gateway.WireOpenAIChat, true, crlf, 5); got.OutputTokens != 13 {
		t.Fatalf("crlf: %+v", got)
	}
}

func TestCostMicros(t *testing.T) {
	p := gateway.ModelPrice{
		Prompt: gateway.ParsePrice("0.000004"), Completion: gateway.ParsePrice("0.00002"),
		CacheRead: gateway.ParsePrice("0.0000002"), CacheWrite: gateway.ParsePrice("0.000005"),
	}
	// 35*4 + 13*20 + 100*0.2 + 20*5 = 140 + 260 + 20 + 100 = 520 micro-USD exactly.
	if got := gateway.CostMicros(gateway.Usage{InputTokens: 35, OutputTokens: 13, CacheReadTokens: 100, CacheWriteTokens: 20}, p); got != 520 {
		t.Fatalf("cost %d", got)
	}
	// Fractions round up: 1 cache-read token = 0.2 micro → 1.
	if got := gateway.CostMicros(gateway.Usage{CacheReadTokens: 1}, p); got != 1 {
		t.Fatalf("round up: %d", got)
	}
	if got := gateway.CostMicros(gateway.Usage{}, p); got != 0 {
		t.Fatalf("zero usage: %d", got)
	}
	// Missing cache prices fall back to the prompt price.
	if got := gateway.CostMicros(gateway.Usage{CacheReadTokens: 10}, gateway.ModelPrice{Prompt: gateway.ParsePrice("0.000001")}); got != 10 {
		t.Fatalf("fallback: %d", got)
	}
	if gateway.ParsePrice("") != nil || gateway.ParsePrice("abc") != nil || gateway.ParsePrice("-1") != nil {
		t.Fatal("invalid prices parsed")
	}
	prices, err := gateway.ParseModelPrices([]byte(`{"data":[{"id":"a","pricing":{"prompt":"0.000001","completion":"0.000002"}},{"id":"b"}]}`))
	if err != nil || len(prices) != 1 || prices["a"].Completion == nil {
		t.Fatalf("catalog: %+v %v", prices, err)
	}
}

// --- gateway with fakes ---

type fakeAuth map[string]auth.Principal

func (f fakeAuth) ResolveToken(_ context.Context, tok string) (auth.Principal, error) {
	if p, ok := f[tok]; ok {
		return p, nil
	}
	return auth.Principal{}, fmt.Errorf("%w: unknown", auth.ErrUnauthorized)
}

type fakeBilling struct {
	billing.NoopService
	mu       sync.Mutex
	deny     bool
	recorded []billing.ModelUsage
}

func (f *fakeBilling) AdmitModel(context.Context, string, string, string) billing.Admission {
	if f.deny {
		return billing.Admission{Allowed: false, Code: "out_of_credits", Message: "Out of credits"}
	}
	return billing.Admission{Allowed: true}
}

func (f *fakeBilling) RecordModelUsage(_ context.Context, u billing.ModelUsage) error {
	f.mu.Lock()
	f.recorded = append(f.recorded, u)
	f.mu.Unlock()
	return nil
}

func (f *fakeBilling) usages() []billing.ModelUsage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]billing.ModelUsage(nil), f.recorded...)
}

type fakeSink struct {
	telemetry.NoopSink
	mu    sync.Mutex
	gw    []telemetry.GatewayRequest
	spans []telemetry.Span
}

func (f *fakeSink) Gateway(g telemetry.GatewayRequest) {
	f.mu.Lock()
	f.gw = append(f.gw, g)
	f.mu.Unlock()
}
func (f *fakeSink) Span(s telemetry.Span) { f.mu.Lock(); f.spans = append(f.spans, s); f.mu.Unlock() }
func (f *fakeSink) requests() []telemetry.GatewayRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]telemetry.GatewayRequest(nil), f.gw...)
}

var (
	keyPrincipal  = auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: "ws1", UserID: "u1", APIKeyID: "key1", Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeGateway}, RateLimitRPM: 100}
	readOnlyKey   = auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: "ws1", APIKeyID: "key2", Scopes: []auth.Scope{auth.ScopeRead}}
	officialTurn  = auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: "ws1", ThreadID: "th1", TurnID: "tu1", RouteID: "official"}
	byokTurn      = auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: "ws1", ThreadID: "th2", TurnID: "tu2", RouteID: "byok-anthropic"}
	openaiTurn    = auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: "ws1", ThreadID: "th3", TurnID: "tu3", RouteID: "byok-openai"}
	magpieTurn    = auth.Principal{Kind: auth.PrincipalTurn, WorkspaceID: "ws1", ThreadID: "th4", TurnID: "tu4", RouteID: "magpie"}
	modelsListing = `{"object":"list","data":[{"id":"auto/claude-sonnet-5-5","owned_by":"claude-2","pricing":{"prompt":"0.000002","completion":"0.00001","input_cache_read":"0.0000001","input_cache_write":"0.0000025"}},{"id":"free/unpriced"}]}`
)

// upstream is a fake model API: it records requests and streams SSE in separate flushes,
// blocking between chunks until the test releases them.
type upstream struct {
	srv     *httptest.Server
	mu      sync.Mutex
	reqs    []*http.Request
	bodies  []string
	release chan struct{}
}

func newUpstream(t *testing.T) *upstream {
	u := &upstream{release: make(chan struct{}, 16)}
	u.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		u.mu.Lock()
		u.reqs = append(u.reqs, r.Clone(context.Background()))
		u.bodies = append(u.bodies, string(raw))
		u.mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/models"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, modelsListing)
		case strings.HasSuffix(r.URL.Path, "/messages") && strings.Contains(string(raw), `"stream":true`):
			w.Header().Set("Content-Type", "text/event-stream")
			fl := w.(http.Flusher)
			parts := strings.SplitAfter(anthropicSSE, "\n\n")
			for i, part := range parts {
				if part == "" {
					continue
				}
				_, _ = io.WriteString(w, part)
				fl.Flush()
				if i == 0 {
					select { // hold the stream open until the client saw the first event
					case <-u.release:
					case <-time.After(5 * time.Second):
					}
				}
			}
		case strings.HasSuffix(r.URL.Path, "/messages"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, anthropicJSON)
		case strings.HasSuffix(r.URL.Path, "/chat/completions"):
			if strings.Contains(string(raw), `"stream":true`) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = io.WriteString(w, chatSSE)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, chatJSON)
		case strings.HasSuffix(r.URL.Path, "/responses"):
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, responsesJSON)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(u.srv.Close)
	return u
}

func (u *upstream) last() (*http.Request, string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.reqs[len(u.reqs)-1], u.bodies[len(u.bodies)-1]
}

type fixture struct {
	gw      *gateway.ModelGateway
	srv     *httptest.Server
	up      *upstream
	byokUp  *upstream
	billing *fakeBilling
	sink    *fakeSink
	tokens  fakeAuth
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{up: newUpstream(t), byokUp: newUpstream(t), billing: &fakeBilling{}, sink: &fakeSink{}}
	f.tokens = fakeAuth{"ton_sk_good": keyPrincipal, "ton_sk_read": readOnlyKey, "ton_tt_official": officialTurn,
		"ton_tt_byok": byokTurn, "ton_tt_openai": openaiTurn, "ton_tt_magpie": magpieTurn}
	limited := keyPrincipal
	limited.APIKeyID, limited.RateLimitRPM = "key-limited", 2
	f.tokens["ton_sk_limited"] = limited
	f.gw = gateway.NewModelGateway(gateway.ModelGatewayConfig{
		UpstreamURL: f.up.srv.URL, UpstreamKey: "magpie-upstream", Auth: f.tokens, Limiter: auth.NewRateLimiter(kv.NewMemory()),
		Billing: f.billing, Telemetry: f.sink,
		// The fake BYOK upstreams are on loopback, which remote mode refuses by default.
		BYOKClient: &http.Client{},
		Routes: func(_ context.Context, ws, routeID, _ string) (gateway.RouteTarget, error) {
			switch routeID {
			case "byok-anthropic":
				return gateway.RouteTarget{Kind: protocol.RouteKindBYOK, BaseURL: f.byokUp.srv.URL, APIKey: "sk-ant-secret", Provider: "anthropic", Headers: map[string]string{"X-Extra": "1"}}, nil
			case "byok-openai":
				return gateway.RouteTarget{Kind: protocol.RouteKindBYOK, BaseURL: f.byokUp.srv.URL + "/v1", APIKey: "sk-openai-secret", Provider: "openai"}, nil
			case "magpie":
				return gateway.RouteTarget{Kind: protocol.RouteKindMagpie, BaseURL: f.byokUp.srv.URL}, nil
			case "official":
				return gateway.RouteTarget{Kind: protocol.RouteKindOfficial, BaseURL: "http://127.0.0.1:8618/gateway/official"}, nil
			}
			return gateway.RouteTarget{}, errors.New("no such route")
		},
	})
	r := chi.NewRouter()
	f.gw.Mount(r)
	f.srv = httptest.NewServer(r)
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fixture) do(t *testing.T, method, path, token, body string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(method, f.srv.URL+path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func readAll(t *testing.T, resp *http.Response) string {
	t.Helper()
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestOfficialStreamsIncrementallyAndMeters(t *testing.T) {
	f := newFixture(t)
	resp := f.do(t, http.MethodPost, "/gateway/official/v1/messages", "ton_sk_good",
		`{"model":"auto/claude-sonnet-5-5","max_tokens":32,"stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream") || resp.Header.Get("X-Ton618-Request-Id") == "" {
		t.Fatalf("status %d headers %v", resp.StatusCode, resp.Header)
	}
	// The first event arrives while the upstream is still holding the stream open.
	br := bufio.NewReader(resp.Body)
	first, err := br.ReadString('\n')
	if err != nil || !strings.Contains(first, "message_start") {
		t.Fatalf("first line %q %v", first, err)
	}
	f.up.release <- struct{}{}
	rest, _ := io.ReadAll(br)
	resp.Body.Close()
	if !strings.Contains(string(rest), "message_stop") {
		t.Fatalf("rest %q", rest)
	}

	upReq, _ := f.up.last()
	if upReq.Header.Get("Authorization") != "Bearer magpie-upstream" || upReq.Header.Get("X-Ton618-Request-Id") == "" || upReq.Header.Get("Traceparent") == "" {
		t.Fatalf("upstream headers %v", upReq.Header)
	}
	waitFor(t, func() bool { return len(f.sink.requests()) == 1 })
	us := f.billing.usages()
	if len(us) != 1 {
		t.Fatalf("usages %+v", us)
	}
	u := us[0]
	// 35*2 + 13*10 + 100*0.1 + 20*2.5 = 70+130+10+50 = 260
	if u.WorkspaceID != "ws1" || u.APIKeyID != "key1" || u.UserID != "u1" || u.InputTokens != 35 || u.OutputTokens != 13 ||
		u.CacheReadTokens != 100 || u.CacheWriteTokens != 20 || u.CostMicros != 260 || u.BYOK || !strings.HasPrefix(u.IdempotencyKey, "gw:gwr_") {
		t.Fatalf("usage %+v", u)
	}
	g := f.sink.requests()[0]
	if g.Route != "official" || g.Endpoint != "/v1/messages" || g.Status != 200 || !g.Stream || g.CostMicros != 260 || g.Model != "auto/claude-sonnet-5-5" || g.PrincipalKind != "user" {
		t.Fatalf("gateway log %+v", g)
	}
	if "gw:"+g.ID != u.IdempotencyKey {
		t.Fatalf("request id mismatch %s vs %s", g.ID, u.IdempotencyKey)
	}
}

func TestModelCallSpan(t *testing.T) {
	spans := &fakeSink{}
	telemetry.SetDefault(telemetry.NewTracer(spans))
	t.Cleanup(func() { telemetry.SetDefault(nil) })
	f := newFixture(t)
	req, _ := http.NewRequest(http.MethodPost, f.srv.URL+"/gateway/official/v1/messages", strings.NewReader(`{"model":"auto/claude-sonnet-5-5"}`))
	req.Header.Set("Authorization", "Bearer ton_tt_official")
	req.Header.Set("traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	readAll(t, resp)
	waitFor(t, func() bool { spans.mu.Lock(); defer spans.mu.Unlock(); return len(spans.spans) == 1 })
	sp := spans.spans[0]
	if sp.Name != "model.call" || sp.TraceID != "0af7651916cd43dd8448eb211c80319c" || sp.ParentSpanID != "b7ad6b7169203331" ||
		sp.Status != "ok" || sp.TurnID != "tu1" || sp.Attrs["model"] != "auto/claude-sonnet-5-5" || sp.Attrs["route"] != "official" {
		t.Fatalf("span %+v", sp)
	}
}

func TestOfficialOpenAIFormatsAndTraceparent(t *testing.T) {
	f := newFixture(t)
	req, _ := http.NewRequest(http.MethodPost, f.srv.URL+"/gateway/official/v1/chat/completions",
		strings.NewReader(`{"model":"auto/claude-sonnet-5-5","stream":true,"messages":[]}`))
	req.Header.Set("Authorization", "Bearer ton_sk_good")
	req.Header.Set("traceparent", "00-0af7651916cd43dd8448eb211c80319c-b7ad6b7169203331-01")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if body := readAll(t, resp); resp.StatusCode != 200 || !strings.Contains(body, "[DONE]") {
		t.Fatalf("chat stream %d %s", resp.StatusCode, body)
	}
	upReq, upBody := f.up.last()
	if !strings.Contains(upBody, `"include_usage":true`) {
		t.Fatalf("stream_options not added: %s", upBody)
	}
	if tp := upReq.Header.Get("Traceparent"); !strings.HasPrefix(tp, "00-0af7651916cd43dd8448eb211c80319c-") || strings.Contains(tp, "b7ad6b7169203331") {
		t.Fatalf("traceparent not propagated as a child span: %q", tp)
	}
	// OpenAI SDKs use base <gw>/v1 → <gw>/v1/responses; Anthropic SDKs <gw> → <gw>/v1/messages.
	resp = f.do(t, http.MethodPost, "/gateway/official/v1/responses", "ton_sk_good", `{"model":"auto/claude-sonnet-5-5","input":"hi"}`)
	if readAll(t, resp); resp.StatusCode != 200 {
		t.Fatalf("responses %d", resp.StatusCode)
	}
	waitFor(t, func() bool { return len(f.billing.usages()) == 2 })
	us := f.billing.usages()
	if us[0].InputTokens != 30 || us[0].CacheReadTokens != 5 || us[1].InputTokens != 35 || us[1].OutputTokens != 13 {
		t.Fatalf("usages %+v", us)
	}
}

func TestOfficialModelsAndErrors(t *testing.T) {
	f := newFixture(t)
	resp := f.do(t, http.MethodGet, "/gateway/official/v1/models", "ton_sk_good", "")
	body := readAll(t, resp)
	if resp.StatusCode != 200 || !strings.Contains(body, "auto/claude-sonnet-5-5") || strings.Contains(body, "free/unpriced") {
		t.Fatalf("models %d %s", resp.StatusCode, body)
	}
	var list struct {
		Object string           `json:"object"`
		Data   []map[string]any `json:"data"`
	}
	if json.Unmarshal([]byte(body), &list) != nil || list.Object != "list" || list.Data[0]["id"] != "openai/gpt-6.3-astra" ||
		list.Data[len(list.Data)-1]["owned_by"] != "claude-2" {
		t.Fatalf("models envelope %s", body)
	}

	for _, tc := range []struct {
		name, method, path, token, body string
		status                          int
		code                            string
	}{
		{"no token", "POST", "/gateway/official/v1/messages", "", `{"model":"auto/claude-sonnet-5-5"}`, 401, "unauthorized"},
		{"bad token", "POST", "/gateway/official/v1/messages", "ton_sk_bad", `{"model":"auto/claude-sonnet-5-5"}`, 401, "unauthorized"},
		{"no gateway scope", "POST", "/gateway/official/v1/messages", "ton_sk_read", `{"model":"auto/claude-sonnet-5-5"}`, 403, "forbidden"},
		{"byok turn on official", "POST", "/gateway/official/v1/messages", "ton_tt_byok", `{"model":"auto/claude-sonnet-5-5"}`, 403, "forbidden"},
		{"unknown model", "POST", "/gateway/official/v1/messages", "ton_sk_good", `{"model":"nope"}`, 400, "model_not_found"},
		{"unpriced model", "POST", "/gateway/official/v1/messages", "ton_sk_good", `{"model":"free/unpriced"}`, 400, "model_not_found"},
		{"no model", "POST", "/gateway/official/v1/messages", "ton_sk_good", `{}`, 400, "validation_error"},
		{"bad json", "POST", "/gateway/official/v1/messages", "ton_sk_good", `{`, 400, "invalid_json"},
		{"bad endpoint", "POST", "/gateway/official/v1/embeddings", "ton_sk_good", `{}`, 404, "not_found"},
		{"bad method", "GET", "/gateway/official/v1/messages", "ton_sk_good", ``, 405, "method_not_allowed"},
	} {
		resp := f.do(t, tc.method, tc.path, tc.token, tc.body)
		body := readAll(t, resp)
		if resp.StatusCode != tc.status || !strings.Contains(body, `"code":"`+tc.code+`"`) {
			t.Fatalf("%s: %d %s", tc.name, resp.StatusCode, body)
		}
	}
	// Official turn tokens work.
	if resp := f.do(t, "POST", "/gateway/official/v1/messages", "ton_tt_official", `{"model":"auto/claude-sonnet-5-5"}`); readAll(t, resp) == "" || resp.StatusCode != 200 {
		t.Fatalf("official turn: %d", resp.StatusCode)
	}
	waitFor(t, func() bool { return len(f.billing.usages()) == 1 })
	if u := f.billing.usages()[0]; u.ThreadID != "th1" || u.TurnID != "tu1" || u.APIKeyID != "" {
		t.Fatalf("turn usage %+v", u)
	}
}

func TestOfficialAdmissionDenied(t *testing.T) {
	f := newFixture(t)
	f.billing.deny = true
	resp := f.do(t, http.MethodPost, "/gateway/official/v1/messages", "ton_sk_good", `{"model":"auto/claude-sonnet-5-5"}`)
	body := readAll(t, resp)
	if resp.StatusCode != http.StatusPaymentRequired || !strings.Contains(body, `"code":"out_of_credits"`) {
		t.Fatalf("admission: %d %s", resp.StatusCode, body)
	}
	f.up.mu.Lock()
	for _, r := range f.up.reqs {
		if r.URL.Path != "/v1/models" { // the price catalog fetch validates the model first
			t.Fatalf("upstream model call %s after a refused admission", r.URL.Path)
		}
	}
	f.up.mu.Unlock()
	if reqs := f.sink.requests(); len(reqs) != 1 || reqs[0].Status != 402 || reqs[0].Error != "out_of_credits" {
		t.Fatalf("logged %+v", reqs)
	}
	// Listing models needs no credits.
	if resp := f.do(t, http.MethodGet, "/gateway/official/v1/models", "ton_sk_good", ""); readAll(t, resp) == "" || resp.StatusCode != 200 {
		t.Fatalf("models while out of credits: %d", resp.StatusCode)
	}
}

func TestGatewayRateLimit(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < 2; i++ {
		if resp := f.do(t, "GET", "/gateway/official/v1/models", "ton_sk_limited", ""); readAll(t, resp) == "" || resp.StatusCode != 200 {
			t.Fatalf("request %d: %d", i, resp.StatusCode)
		}
	}
	resp := f.do(t, "GET", "/gateway/official/v1/models", "ton_sk_limited", "")
	body := readAll(t, resp)
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") == "" || !strings.Contains(body, "ton618/RateLimited") {
		t.Fatalf("429: %d %v %s", resp.StatusCode, resp.Header, body)
	}
}

func TestRouteProxy(t *testing.T) {
	f := newFixture(t)
	// Anthropic BYOK: x-api-key, anthropic-version, extra headers; the client's token never leaks.
	resp := f.do(t, "POST", "/gateway/r/byok-anthropic/v1/messages", "ton_tt_byok", `{"model":"claude-sonnet-4-5","max_tokens":8}`)
	if body := readAll(t, resp); resp.StatusCode != 200 || !strings.Contains(body, "msg_2") {
		t.Fatalf("byok anthropic %d %s", resp.StatusCode, body)
	}
	upReq, _ := f.byokUp.last()
	if upReq.URL.Path != "/v1/messages" || upReq.Header.Get("X-Api-Key") != "sk-ant-secret" || upReq.Header.Get("Authorization") != "" ||
		upReq.Header.Get("Anthropic-Version") == "" || upReq.Header.Get("X-Extra") != "1" {
		t.Fatalf("byok anthropic upstream %s %v", upReq.URL.Path, upReq.Header)
	}
	// OpenAI BYOK with a /v1 base: no doubled version segment, Bearer key.
	resp = f.do(t, "POST", "/gateway/r/byok-openai/v1/chat/completions", "ton_tt_openai", `{"model":"gpt-5","messages":[]}`)
	if readAll(t, resp); resp.StatusCode != 200 {
		t.Fatalf("byok openai %d", resp.StatusCode)
	}
	upReq, _ = f.byokUp.last()
	if upReq.URL.Path != "/v1/chat/completions" || upReq.Header.Get("Authorization") != "Bearer sk-openai-secret" {
		t.Fatalf("byok openai upstream %s %v", upReq.URL.Path, upReq.Header)
	}
	// Magpie route: placeholder bearer.
	resp = f.do(t, "POST", "/gateway/r/magpie/v1/messages", "ton_tt_magpie", `{"model":"auto/claude-sonnet-5-5"}`)
	if readAll(t, resp); resp.StatusCode != 200 {
		t.Fatalf("magpie %d", resp.StatusCode)
	}
	upReq, _ = f.byokUp.last()
	if upReq.Header.Get("Authorization") != "Bearer magpie" {
		t.Fatalf("magpie auth %v", upReq.Header)
	}
	waitFor(t, func() bool { return len(f.billing.usages()) == 3 })
	for _, u := range f.billing.usages() {
		if !u.BYOK || u.TurnID == "" {
			t.Fatalf("route usage must be BYOK ($0): %+v", u)
		}
	}
	for _, g := range f.sink.requests() {
		if g.CostMicros != 0 {
			t.Fatalf("route call billed: %+v", g)
		}
	}
	// Refusals: API keys, another route's token, unknown route.
	for _, tc := range []struct {
		path, token string
		status      int
	}{
		{"/gateway/r/byok-anthropic/v1/messages", "ton_sk_good", 403},
		{"/gateway/r/byok-anthropic/v1/messages", "ton_tt_openai", 403},
		{"/gateway/r/official/v1/messages", "ton_tt_official", 400},
	} {
		resp := f.do(t, "POST", tc.path, tc.token, `{"model":"m"}`)
		if body := readAll(t, resp); resp.StatusCode != tc.status {
			t.Fatalf("%s with %s: %d %s", tc.path, tc.token, resp.StatusCode, body)
		}
	}
}

// Subscription routes are never served by the gateway, even with a matching owner turn
// token. Neither a stale route kind nor a colliding route id can select a different upstream.
func TestRouteProxyRefusesSubscriptionsBeforeResolution(t *testing.T) {
	for _, tc := range []struct{ routeID, kind, endpoint string }{
		{"subscription:claude", "subscription", "messages"},
		{"subscription:codex", "subscription", "responses"},
		{"subscription:codex", "byok", "responses"},
		{"claude", "byok", "messages"},
		{"codex", "byok", "responses"},
		{"custom", "subscription", "messages"},
		{"custom", " Subscription ", "messages"},
	} {
		t.Run(tc.routeID+"/"+tc.kind, func(t *testing.T) {
			p := auth.Principal{Kind: auth.PrincipalTurn, UserID: "owner", ThreadID: "thread", TurnID: "turn", RouteID: tc.routeID, RouteKind: tc.kind}
			g := gateway.NewModelGateway(gateway.ModelGatewayConfig{
				Auth: fakeAuth{"fixture": p},
				Routes: func(context.Context, string, string, string) (gateway.RouteTarget, error) {
					t.Fatal("subscription reached upstream resolution")
					return gateway.RouteTarget{}, nil
				},
			})
			r := chi.NewRouter()
			g.Mount(r)
			req := httptest.NewRequest(http.MethodPost, "/gateway/r/"+tc.routeID+"/v1/"+tc.endpoint, strings.NewReader(`{"model":"test"}`))
			req.Header.Set("Authorization", "Bearer fixture")
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"route_unsupported"`) {
				t.Fatalf("expected unsupported route, got %d", rec.Code)
			}
		})
	}
}

func TestOfficialAvailable(t *testing.T) {
	f := newFixture(t)
	f.gw.Warm(context.Background())
	if !f.gw.OfficialAvailable() {
		t.Fatal("official upstream should be available")
	}
	down := gateway.NewModelGateway(gateway.ModelGatewayConfig{UpstreamURL: "http://127.0.0.1:1", Auth: fakeAuth{}})
	down.Warm(context.Background())
	if down.OfficialAvailable() {
		t.Fatal("unreachable upstream reported available")
	}
}

// TestOwnRoutesNeverGatedOnCredits is TON-92 A: when the workspace is out of credits, the
// user's own key or subscription routes still run (and are recorded at $0); only Official
// calls are refused.
func TestOwnRoutesNeverGatedOnCredits(t *testing.T) {
	f := newFixture(t)
	f.billing.deny = true
	for _, tc := range []struct{ path, token, body string }{
		{"/gateway/r/byok-anthropic/v1/messages", "ton_tt_byok", `{"model":"claude-sonnet-4-5","max_tokens":8}`},
		{"/gateway/r/magpie/v1/messages", "ton_tt_magpie", `{"model":"auto/claude-sonnet-5-5"}`},
	} {
		resp := f.do(t, "POST", tc.path, tc.token, tc.body)
		if body := readAll(t, resp); resp.StatusCode != 200 {
			t.Fatalf("%s with zero credits: %d %s", tc.path, resp.StatusCode, body)
		}
	}
	waitFor(t, func() bool { return len(f.billing.usages()) == 2 })
	for _, u := range f.billing.usages() {
		if !u.BYOK {
			t.Fatalf("own-route usage billed: %+v", u)
		}
	}
	resp := f.do(t, http.MethodPost, "/gateway/official/v1/messages", "ton_sk_good", `{"model":"auto/claude-sonnet-5-5"}`)
	if body := readAll(t, resp); resp.StatusCode != http.StatusPaymentRequired || !strings.Contains(body, `"code":"out_of_credits"`) {
		t.Fatalf("official with zero credits: %d %s", resp.StatusCode, body)
	}
}
