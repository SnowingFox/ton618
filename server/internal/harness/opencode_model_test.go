package harness_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// openCodeKnowing is an OpenCode that knows only the models of the config it gets, and stays on another one
// when it is asked for one it does not know, like the real 1.19.6 and 2.5.0 do (TON-531).
type openCodeKnowing struct {
	builtin []string
	silent  bool // it answers a refused model with "ok" and the model it stays on

	mu      sync.Mutex
	asked   string   // the model of the prompt
	started []string // acp or run
}

func (o *openCodeKnowing) serve(_ context.Context, req target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
	o.mu.Lock()
	o.started = append(o.started, req.Args[0])
	o.mu.Unlock()
	known := map[string]bool{}
	for _, m := range o.builtin {
		known[m] = true
	}
	var cfg struct {
		Provider map[string]struct {
			Models map[string]any `json:"models"`
		} `json:"provider"`
	}
	_ = json.Unmarshal([]byte(req.Env["OPENCODE_CONFIG_CONTENT"]), &cfg)
	for p, c := range cfg.Provider {
		for m := range c.Models {
			known[p+"/"+m] = true
		}
	}
	model := "opencode/free-default"
	sc := bufio.NewScanner(stdin)
	for sc.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				ConfigID string `json:"configId"`
				Value    string `json:"value"`
			} `json:"params"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil || len(m.ID) == 0 {
			continue
		}
		result := map[string]any{"sessionId": "ses_1", "stopReason": "end_turn"}
		if m.Method == "session/set_config_option" && m.Params.ConfigID == "model" {
			if !known[m.Params.Value] && !o.silent {
				writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": m.ID, "error": map[string]any{"code": -32602, "message": "Invalid params: model not found: " + m.Params.Value}})
				continue
			}
			if known[m.Params.Value] {
				model = m.Params.Value
			}
			result["configOptions"] = []map[string]any{{"id": "effort", "currentValue": "high"}, {"id": "model", "currentValue": model}}
		}
		if m.Method == "session/prompt" {
			o.mu.Lock()
			o.asked = model
			o.mu.Unlock()
		}
		writeJSON(stdout, map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result})
	}
	return nil
}

func TestOpenCodeRunsTheChosenModelOrNone(t *testing.T) {
	for name, tc := range map[string]struct {
		kind            protocol.ModelRouteKind
		route, provider string
		model, base     string
		agent           *openCodeKnowing
		want            string // "" = the turn does not start
	}{
		"an API key and a model OpenCode does not know": {protocol.RouteKindBYOK, "r1", "anthropic", "claude-sonnet-4-5", "https://api.example.com", &openCodeKnowing{}, "ton618/claude-sonnet-4-5"},
		"Magpie":                           {protocol.RouteKindMagpie, "magpie", "magpie", "auto/gemini-4-neon", "http://127.0.0.1:1", &openCodeKnowing{}, "ton618/auto/gemini-4-neon"},
		"Official":                         {protocol.RouteKindOfficial, "official", "openai", "openai/gpt-6.3-astra", "http://127.0.0.1:1", &openCodeKnowing{}, "ton618/openai/gpt-6.3-astra"},
		"a sign-in OpenCode has":           {protocol.RouteKindSubscription, "subscription:claude", "claude", "claude-opus-5-5", "", &openCodeKnowing{builtin: []string{"anthropic/claude-opus-5-5"}}, "anthropic/claude-opus-5-5"},
		"a sign-in OpenCode has, Codex":    {protocol.RouteKindSubscription, "subscription:codex", "codex", "gpt-6.3-astra", "", &openCodeKnowing{builtin: []string{"openai/gpt-6.3-astra"}}, "openai/gpt-6.3-astra"},
		"a sign-in OpenCode does not have": {protocol.RouteKindSubscription, "subscription:claude", "claude", "claude-opus-5-5", "", &openCodeKnowing{}, ""},
		"it says ok and stays on another":  {protocol.RouteKindSubscription, "subscription:claude", "claude", "claude-opus-5-5", "", &openCodeKnowing{silent: true}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			agent := tc.agent
			req := harness.TurnRequest{ThreadID: "thr", TurnID: "turn", Prompt: "hi", Model: tc.model, RouteKind: tc.kind,
				RouteMeta: harness.RouteMeta{RouteID: tc.route, Provider: tc.provider, ProviderModelID: tc.model, BaseURL: tc.base, APIKey: "key"}}
			active, err := harness.NewOpenCodeRunner(nil).StartTurn(context.Background(), &mockExecTarget{handler: agent.serve}, req, harness.Callbacks{})
			if err == nil {
				_, _ = active.Wait()
			}
			agent.mu.Lock()
			defer agent.mu.Unlock()
			if agent.asked != tc.want || len(agent.started) != 1 {
				t.Errorf("asked %q, want %q; started %v", agent.asked, tc.want, agent.started)
			}
			var unknown *harness.UnknownModelError
			if errors.As(err, &unknown) != (tc.want == "") {
				t.Fatalf("error %v", err)
			}
			if unknown != nil && unknown.Error() != "OpenCode doesn't know the model "+tc.model {
				t.Errorf("the person reads %q", unknown.Error())
			}
		})
	}
}

func TestOpenCodeRouteConfig(t *testing.T) {
	config := func(req harness.TurnRequest) (cfg map[string]any, p map[string]any) {
		t.Helper()
		if err := json.Unmarshal([]byte(harness.BuildRouteEnv(protocol.HarnessOpenCode, req)["OPENCODE_CONFIG_CONTENT"]), &cfg); err != nil {
			t.Fatal(err)
		}
		p, _ = cfg["provider"].(map[string]any)["ton618"].(map[string]any)
		return cfg, p
	}
	for name, tc := range map[string]struct {
		kind                  protocol.ModelRouteKind
		provider, wire, base  string
		wantPackage, wantBase string
	}{
		"Anthropic key":               {protocol.RouteKindBYOK, "anthropic", "", "https://api.anthropic.com", "@ai-sdk/anthropic", "https://api.anthropic.com/v1"},
		"Anthropic format elsewhere":  {protocol.RouteKindBYOK, "custom", "anthropic_messages", "https://relay.example/v1/", "@ai-sdk/anthropic", "https://relay.example/v1"},
		"OpenAI key":                  {protocol.RouteKindBYOK, "openai", "responses", "https://api.openai.com/v1", "@ai-sdk/openai", "https://api.openai.com/v1"},
		"chat completions":            {protocol.RouteKindBYOK, "deepseek", "chat_completions", "https://api.deepseek.com", "@ai-sdk/openai-compatible", "https://api.deepseek.com/v1"},
		"a path of its own stays":     {protocol.RouteKindBYOK, "google", "chat_completions", "https://g.example/v1beta/openai", "@ai-sdk/openai-compatible", "https://g.example/v1beta/openai"},
		"our gateway, a Claude model": {protocol.RouteKindMagpie, "anthropic", "", "http://127.0.0.1:1/gateway/r/x", "@ai-sdk/anthropic", "http://127.0.0.1:1/gateway/r/x/v1"},
		"our gateway, any other":      {protocol.RouteKindOfficial, "deepseek", "", "http://127.0.0.1:1", "@ai-sdk/openai", "http://127.0.0.1:1/v1"},
	} {
		req := harness.TurnRequest{RouteKind: tc.kind, Effort: "high", RouteMeta: harness.RouteMeta{Provider: tc.provider, WireAPI: tc.wire, BaseURL: tc.base, APIKey: "SECRET", ProviderModelID: "m/x", ContextWindow: 128000}}
		cfg, p := config(req)
		opts, _ := p["options"].(map[string]any)
		if p["npm"] != tc.wantPackage || opts["baseURL"] != tc.wantBase || cfg["model"] != "ton618/m/x" || cfg["small_model"] != "ton618/m/x" {
			t.Errorf("%s: %v", name, cfg)
		}
		if raw, _ := json.Marshal(cfg); strings.Contains(string(raw), "SECRET") {
			t.Errorf("%s: the key is in the config", name)
		}
	}
	// What the cloud route or the computer has set already stays.
	cfg, _ := config(harness.TurnRequest{RouteKind: protocol.RouteKindBYOK, RouteMeta: harness.RouteMeta{BaseURL: "https://a.example", ProviderModelID: "m"},
		ExtraEnv: map[string]string{"OPENCODE_CONFIG_CONTENT": `{"share":"disabled","model":"old/x","provider":{"mine":{"name":"mine"}}}`}})
	if cfg["share"] != "disabled" || cfg["provider"].(map[string]any)["mine"] == nil || cfg["model"] != "ton618/m" {
		t.Errorf("merged: %v", cfg)
	}
}

// Codex got no model at all when its sign-in can't run the chosen one, and used its own default.
func TestCodexRefusesAModelItsSignInCannotRun(t *testing.T) {
	var started []string
	mock := &mockExecTarget{handler: func(_ context.Context, req target.ExecRequest, _ io.Reader, _, _ io.Writer) error {
		started = append(started, req.Args[0])
		return nil
	}}
	req := harness.TurnRequest{Prompt: "hi", RouteKind: protocol.RouteKindSubscription, RouteMeta: harness.RouteMeta{ProviderModelID: "claude-opus-5-5"}}
	_, err := harness.NewCodexRunner(nil).StartTurn(context.Background(), mock, req, harness.Callbacks{})
	var unknown *harness.UnknownModelError
	if !errors.As(err, &unknown) || len(started) != 0 {
		t.Fatalf("error %v, started %v", err, started)
	}
	if _, err := harness.AskCodexSideQuestion(context.Background(), mock, req, "why?"); !errors.As(err, &unknown) || len(started) != 0 {
		t.Fatalf("side question: error %v, started %v", err, started)
	}
}

// Both versions say why in an event of the run; 1.19 keeps the real reason for its log.
func TestOpenCodeAnswerShowsTheReason(t *testing.T) {
	for name, tc := range map[string]struct{ stdout, stderr, want string }{
		"2.5":                {`{"type":"error","sessionID":"ses_n","error":{"type":"provider.no-route","message":"Model unavailable: anthropic/x"}}`, "", "OpenCode: Model unavailable: anthropic/x"},
		"1.19":               {`{"type":"error","sessionID":"ses_n","error":{"name":"UnknownError","data":{"message":"Unexpected server error. Check server logs for details.","ref":"err_1"}}}`, `timestamp=2026-12-26T14:29:16Z level=ERROR message=failed ref=err_1 error="ProviderModelNotFoundError: Model not found: anthropic/x. Did you mean: \"y\"?" cause="Error\n at run"`, `OpenCode: Model not found: anthropic/x. Did you mean: "y"?`},
		"1.19 without a log": {`{"type":"error","sessionID":"ses_n","error":{"name":"APIError","data":{"message":"invalid x-api-key"}}}`, "", "OpenCode: invalid x-api-key"},
		"only its log":       {"", "timestamp=2026-12-26T14:29:16Z level=INFO run=1 message=started", "empty response from opencode"},
		"a word on stderr":   {"", "timestamp=2026-12-26T14:29:16Z level=INFO run=1 message=started\nno such option", "OpenCode: no such option"},
	} {
		rec := openCode(false, tc.stdout)
		rec.stderr = tc.stderr
		_, err := harness.AskOpenCodeSideQuestion(context.Background(), rec, harness.TurnRequest{Cwd: "/tmp"}, "why?")
		if err == nil || !strings.HasSuffix(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
		if args := strings.Join(runOf(t, rec).Args, " "); !strings.Contains(args, "--print-logs") || strings.Contains(args, "--log-level") {
			t.Errorf("%s: 2.5 refuses the level names of 1.19: %s", name, args)
		}
	}
}
