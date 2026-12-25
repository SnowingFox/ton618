package officialgw

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/gatewayapi"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

func model(t *testing.T, id string) provider.OfficialCatalogModel {
	t.Helper()
	m, ok := provider.LookupOfficialModel(id)
	if !ok {
		t.Fatalf("no model %s", id)
	}
	return m
}

func sentTo(t *testing.T, c *call, target string) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(c.upstreamBody(target), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestAPaidRequestCannotCostMoreThanItsPrice(t *testing.T) {
	body := `{"model":"x","stream":true,"max_tokens":90000,"thinking":{"type":"enabled","budget_tokens":80000},"messages":[],
		"models":["openai/gpt-6.2-cyber"],"provider":{"order":["dear"]},"plugins":[{"id":"web"}],"fallbacks":[{"model":"dear"}],"deferred_tools":{},"service_tier":"priority","speed":"fast","n":8,
		"tools":[{"type":"web_search_20260209","name":"web_search"},{"type":"openrouter:web_search"},{"name":"Bash","input_schema":{}}]}`
	c := &call{endpoint: "/messages", model: model(t, "openai/gpt-6.3-astra"), body: []byte(body), stream: true, billed: true, limit: 16_000, prompt: 1000}
	got := sentTo(t, c, "openrouter/openai/gpt-6.3-astra")
	for _, k := range []string{"models", "fallbacks", "deferred_tools", "plugins", "service_tier", "speed", "n"} {
		if _, ok := got[k]; ok {
			t.Errorf("%s went on", k)
		}
	}
	if tools := got["tools"].([]any); len(tools) != 1 || tools[0].(map[string]any)["name"] != "Bash" {
		t.Errorf("tools %v", tools)
	}
	price := func(m map[string]any) map[string]any {
		return m["provider"].(map[string]any)["max_price"].(map[string]any)
	}
	if p := price(got); p["prompt"] != 8.0 || p["completion"] != 40.0 {
		t.Errorf("price limit %v", p)
	}
	if got["max_tokens"] != 16_000.0 || got["thinking"].(map[string]any)["budget_tokens"] != 8_000.0 {
		t.Errorf("answer %v thinking %v", got["max_tokens"], got["thinking"])
	}
	c.limit = 1_500
	if got := sentTo(t, c, "openrouter/openai/gpt-6.3-astra"); got["thinking"] != nil || got["max_tokens"] != 1_500.0 {
		t.Errorf("a short answer: %v thinking %v", got["max_tokens"], got["thinking"])
	}
	c.prompt = 300_000
	if p := price(sentTo(t, c, "openrouter/openai/gpt-6.3-astra")); p["prompt"] != 16.0 || p["completion"] != 60.0 {
		t.Errorf("price limit of a long prompt %v", p)
	}
	c.endpoint, c.limit = "/responses", 500
	if got := sentTo(t, c, "openrouter/openai/gpt-6.3-astra"); got["max_output_tokens"] != 500.0 {
		t.Errorf("responses: %v", got["max_output_tokens"])
	}
	// The operator's own subscription costs nothing by the call: the request goes on as it came.
	c.billed, c.limit = false, 0
	if got := sentTo(t, c, "codex/gpt-6.3-astra"); got["service_tier"] != "priority" || got["model"] != "codex/gpt-6.3-astra" {
		t.Errorf("the operator's request was changed: %v", got)
	}
}

func TestAnImageIsNotCountedAsText(t *testing.T) {
	image := strings.Repeat("A", 3_000_000)
	for _, body := range []string{
		`{"messages":[{"content":[{"type":"image","source":{"type":"base64","media_type":"image/png","data":"` + image + `"}}]}]}`,
		`{"messages":[{"content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,` + image + `"}}]}]}`,
	} {
		if n := promptTokens([]byte(body)); n < imageTokens || n > imageTokens+200 {
			t.Errorf("%d tokens", n)
		}
	}
	if n := promptTokens([]byte(`{"messages":[{"content":"` + strings.Repeat("word ", 3000) + `"}]}`)); n < 5_000 || n > 5_100 {
		t.Errorf("text: %d tokens", n)
	}
}

// The routes that public prod runs with.
func TestPublicRoutes(t *testing.T) {
	r, err := LoadRoutes("../../../deploy/lighthouse/gateway/routes.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range r.Models {
		shared := r.Targets(m.ID, gatewayapi.TierShared)
		if strings.HasPrefix(m.ID, "anthropic/") || len(shared) != 1 || !strings.HasPrefix(shared[0], openRouter) {
			t.Errorf("%s: everybody gets %v", m.ID, shared)
		}
		if team := r.Targets(m.ID, gatewayapi.TierTeam); len(team) != 1 || team[0] != shared[0] {
			t.Errorf("%s: the team gets %v", m.ID, team)
		}
		if owner := r.Targets(m.ID, gatewayapi.TierOwner); strings.HasPrefix(m.ID, "openai/") && !strings.HasPrefix(owner[0], "codex/") {
			t.Errorf("%s: the owner's Codex is not first: %v", m.ID, owner)
		}
	}
	if m := model(t, "deepseek/deepseek-v4.1-flash-1214"); !m.Default || len(r.Targets(m.ID, gatewayapi.TierShared)) == 0 {
		t.Error("the default model has no route")
	}
}

// Only OpenRouter's answers carry the cost that a paid call is settled by.
func TestPaidRoutesReportACost(t *testing.T) {
	_, err := ParseRoutes([]byte(`{"models":[{"id":"zai/glm-5.4","shared":["zai/glm-5.4"]}]}`))
	if err == nil || !strings.Contains(err.Error(), "settled by the cost") {
		t.Errorf("a paid provider without a cost: %v", err)
	}
}

// Error answers as OpenRouter and magpie 0.1.6363 really word them.
func TestRefused(t *testing.T) {
	for body, want := range map[string]map[int]bool{
		`{"error":{"code":502,"message":"OpenRouter: x (HTTP 502)"}}`:                                                              {502: true, 408: true},
		`{"type":"error","error":{"type":"api_error","message":"x","error_type":"provider_unavailable"}}`:                          {503: true},
		`{"error":{"code":"server_error","message":"x","metadata":{"error_type":"provider_unavailable"}}}`:                         {502: true},
		`{"status":"failed","error":{"code":"server_error","message":"x"},"error_type":"server"}`:                                  {500: true},
		`{"error":{"code":null,"message":"OpenRouter: Post \"http://a\": dial tcp 1.2.3.4:443: connect: connection refused"}}`:     {502: true},
		`{"error":{"code":null,"message":"OpenRouter: Post \"http://a\": read tcp 1.2.3.4:5->6: read: connection reset by peer"}}`: {502: false, 429: true},
		`Bad gateway`: {502: false, 504: false, 400: true, 404: true},
		``:            {500: false, 408: false},
	} {
		for status, cost := range want {
			if got := refused(status, []byte(body)); got != cost {
				t.Errorf("%d %s: surely free = %v", status, body, got)
			}
		}
	}
}

// The provider may think for longer than a hold lasts, without a byte.
func TestTheHoldOfALongAnswerIsRenewed(t *testing.T) {
	h := newHarness(t, 1_000_000)
	h.gw.cfg.RenewHold = 5 * time.Millisecond
	answer := h.magpie.reply
	h.magpie.reply = func(w http.ResponseWriter, model string) {
		for range 200 {
			h.ledger.mu.Lock()
			n := h.ledger.extended
			h.ledger.mu.Unlock()
			if n >= 4 {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		answer(w, model)
	}
	resp, _ := h.call(t, gatewayapi.TierShared, "deepseek/deepseek-v4-pro-0813", false)
	h.ledger.mu.Lock()
	defer h.ledger.mu.Unlock()
	if resp.StatusCode != 200 || h.ledger.extended < 4 || len(h.ledger.holds) != 0 {
		t.Errorf("%d, renewed %d times, holds %v", resp.StatusCode, h.ledger.extended, h.ledger.holds)
	}
}
