package harness_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func TestComputerPlanUsesOnlyCodexAppServer(t *testing.T) {
	req := harness.TurnRequest{ThreadID: "th", TurnID: "tu", Prompt: "hello", ProviderSessionID: "s", RouteKind: protocol.RouteKindSubscription, RouteMeta: harness.RouteMeta{RouteID: protocol.ComputerRoute("chatgpt", "local-node"), ProviderModelID: "gpt-test"}}
	codex := &longCodex{}
	exec := &mockExecTarget{handler: codex.serve}
	runner := harness.NewCodexRunner(nil)
	if _, err := runner.StartTurn(t.Context(), exec, req, harness.Callbacks{}); err == nil || len(exec.requests) != 0 {
		t.Fatal("started without permit")
	}
	req.RouteMeta.Computer = &harness.ComputerPermit{ChatGPT: func(context.Context) (string, error) { return "", errors.New("no consent") }}
	if _, err := runner.StartTurn(t.Context(), exec, req, harness.Callbacks{}); err == nil || len(exec.requests) != 0 {
		t.Fatal("fell back after refused access")
	}
	req.RouteMeta.Computer.ChatGPT = func(context.Context) (string, error) { return "fake-access-only", nil }
	active, err := runner.StartTurn(t.Context(), exec, req, harness.Callbacks{})
	if err != nil {
		t.Fatal(err)
	}
	codex.complete()
	if out, _ := active.Wait(); out.FinalText != "from app-server" {
		t.Fatal("wrong response")
	}
	call := exec.requests[0]
	args := strings.Join(call.Args, " ")
	if len(exec.requests) != 1 || call.Args[0] != "app-server" || strings.Contains(args, "fake-access-only") || call.Env["TON618_CHATGPT_ACCESS_TOKEN"] != "fake-access-only" || call.Env["OPENAI_API_KEY"] != "" {
		t.Fatal("incorrect token placement")
	}
	for _, want := range []string{`model_provider="openai_chatgpt_plan"`, `base_url="https://api.openai.com/v1"`, `env_key="TON618_CHATGPT_ACCESS_TOKEN"`, `wire_api="responses"`, "requires_openai_auth=false", "supports_websockets=false", "shell_environment_policy.exclude"} {
		if !strings.Contains(args, want) {
			t.Fatalf("missing %s", want)
		}
	}
}

func TestComputerGrokRejectsModelFallback(t *testing.T) {
	seen := make(chan string, 1)
	exec := &mockExecTarget{handler: func(ctx context.Context, r target.ExecRequest, in io.Reader, out, _ io.Writer) error {
		scan := bufio.NewScanner(in)
		for scan.Scan() {
			var msg struct {
				ID     json.RawMessage
				Method string
				Params struct{ ConfigID, Value string }
			}
			if json.Unmarshal(scan.Bytes(), &msg) != nil || len(msg.ID) == 0 {
				continue
			}
			reply := map[string]any{"id": msg.ID, "jsonrpc": "2.0", "result": map[string]any{"sessionId": "fake-session"}}
			if msg.Method == "session/set_config_option" && msg.Params.ConfigID == "model" {
				seen <- msg.Params.Value
				delete(reply, "result")
				reply["error"] = map[string]any{"code": -32602, "message": "not available"}
			}
			writeJSON(out, reply)
		}
		return nil
	}}
	req := harness.TurnRequest{ThreadID: "th", TurnID: "tu", Prompt: "hi", RouteKind: protocol.RouteKindSubscription, RouteMeta: harness.RouteMeta{RouteID: protocol.ComputerRoute("grok", "mac"), ProviderModelID: "xai/grok-fake", Computer: &harness.ComputerPermit{}}}
	if _, err := harness.NewOpenCodeRunner(nil).StartTurn(t.Context(), exec, req, harness.Callbacks{}); err == nil {
		t.Fatal("used another model")
	}
	select {
	case model := <-seen:
		if model != "xai/grok-fake" {
			t.Fatal(model)
		}
	default:
		t.Fatal("model not selected")
	}
	if len(exec.requests) != 1 || exec.requests[0].Args[0] != "acp" || !strings.Contains(exec.requests[0].Env["OPENCODE_CONFIG_CONTENT"], `"enabled_providers":["xai"]`) {
		t.Fatal("used another OpenCode provider or CLI fallback")
	}
}
