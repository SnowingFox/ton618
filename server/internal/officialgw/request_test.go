package officialgw

import (
	"context"
	"encoding/json"
	"io"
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

func lastReport(h *harness) gatewayapi.UsageReport { return h.ledger.reports[len(h.ledger.reports)-1] }

// What the provider says it cost is reported, and a stream that breaks off still counts what it brought.
func TestTheRealCostIsReported(t *testing.T) {
	h := newHarness(t, 10_000_000)
	stream := func(events ...string) {
		h.magpie.reply = func(w http.ResponseWriter, _ string) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, "data: "+strings.Join(events, "\n\ndata: ")+"\n\n")
			if !strings.Contains(events[len(events)-1], "usage") {
				w.(http.Flusher).Flush()
				panic(http.ErrAbortHandler)
			}
		}
	}
	text := `{"choices":[{"delta":{"content":"` + strings.Repeat("x", 30_000) + `"}}]}`
	stream(text, `{"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":100,"cost":0.00123}}`)
	h.call(t, gatewayapi.TierShared, "deepseek/deepseek-v4-pro-0813", true)
	if r := lastReport(h); r.UpstreamMicros != 1_230 || r.OutputTokens != 100 {
		t.Errorf("with a cost: %+v", r)
	}
	stream(text, `{"choices":[],"usage":{"prompt_tokens":1000,"completion_tokens":100,"cost":"nonsense"}}`)
	h.call(t, gatewayapi.TierShared, "deepseek/deepseek-v4-pro-0813", true)
	if r := lastReport(h); r.UpstreamMicros != 0 || r.OutputTokens != 100 || r.InputTokens != 1000 {
		t.Errorf("a cost that is none: %+v", r)
	}
	stream(text)
	h.call(t, gatewayapi.TierShared, "deepseek/deepseek-v4-pro-0813", true)
	if r := lastReport(h); r.Kind != gatewayapi.UsageBilled || r.OutputTokens != 10_000 || r.InputTokens == 0 {
		t.Errorf("cut off: %+v", r)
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

// Hanging up early must not make an answer free: the provider generates and charges to the end, and says only then how much.
func TestACallerWhoLeavesStillPaysForTheAnswer(t *testing.T) {
	h := newHarness(t, 10_000)
	leave, left := make(chan struct{}), make(chan struct{})
	h.magpie.reply = func(w http.ResponseWriter, _ string) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"choices":[{"delta":{"content":"hi"}}]}`+"\n\n")
		w.(http.Flusher).Flush()
		close(leave)
		<-left
		time.Sleep(50 * time.Millisecond) // the gateway notices
		_, _ = io.WriteString(w, `data: {"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":2000,"cost":0.008}}`+"\n\n")
	}
	p := gatewayapi.Principal{WorkspaceID: "ws1", UserID: "u1", Tier: gatewayapi.TierShared, RequestID: "gwr_leaves", Expires: time.Now().Add(time.Minute).Unix()}
	tok, err := gatewayapi.SignPrincipal(p, pKey)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, h.srv.URL+"/v1/chat/completions", strings.NewReader(`{"model":"deepseek/deepseek-v4-pro-0813","stream":true,"messages":[]}`))
	req.Header.Set("Authorization", "Bearer "+svcToken)
	req.Header.Set(gatewayapi.PrincipalHeader, tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	<-leave
	cancel()
	_ = resp.Body.Close()
	close(left)
	for range 100 {
		h.ledger.mu.Lock()
		n := len(h.ledger.reports)
		h.ledger.mu.Unlock()
		if n > 0 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	h.ledger.mu.Lock()
	defer h.ledger.mu.Unlock()
	if len(h.ledger.reports) != 1 || h.ledger.reports[0].UpstreamMicros != 8_000 || h.ledger.reports[0].OutputTokens != 2_000 {
		t.Fatalf("reports: %+v", h.ledger.reports)
	}
}

// No answer to a paid call: the provider may have charged for it, so its hold isn't given back. An address that nobody
// listens on has charged for nothing.
func TestAPaidCallWithoutAnAnswerKeepsItsHold(t *testing.T) {
	h := newHarness(t, 1_000_000)
	h.magpie.reply = func(http.ResponseWriter, string) { panic(http.ErrAbortHandler) }
	resp, _ := h.call(t, gatewayapi.TierShared, "deepseek/deepseek-v4-pro-0813", false)
	if resp.StatusCode != http.StatusServiceUnavailable || len(h.ledger.holds) != 1 || len(h.ledger.reports) != 0 {
		t.Errorf("sent: %d, holds %v, reports %+v", resp.StatusCode, h.ledger.holds, h.ledger.reports)
	}
	h = newHarness(t, 1_000_000)
	h.gw.cfg.MagpieURL = "http://127.0.0.1:1"
	resp, _ = h.call(t, gatewayapi.TierShared, "deepseek/deepseek-v4-pro-0813", false)
	if resp.StatusCode != http.StatusServiceUnavailable || len(h.ledger.holds) != 0 {
		t.Errorf("never sent: %d, holds %v", resp.StatusCode, h.ledger.holds)
	}
}
