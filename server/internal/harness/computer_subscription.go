package harness

import (
	"context"
	"errors"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Only a successful owner/device preflight can issue a permit. The callback
// supplies an access token directly to the local Codex process at launch.
type ComputerPermit struct {
	ChatGPT func(context.Context) (string, error)
}

func (r TurnRequest) computerProvider() string {
	name, _, _ := protocol.ParseComputerRoute(r.RouteMeta.RouteID)
	return name
}
func (r TurnRequest) checkComputer(h protocol.HarnessID) error {
	p, id, ok := protocol.ParseComputerRoute(r.RouteMeta.RouteID)
	if !ok {
		return nil
	}
	if id == "" || protocol.ComputerHarness(p) != h || r.RouteMeta.Computer == nil || r.RouteKind != protocol.RouteKindSubscription || strings.TrimSpace(r.RouteMeta.ProviderModelID) == "" || (p == "chatgpt" && r.RouteMeta.Computer.ChatGPT == nil) {
		return errors.New("This sign-in needs a turn on your own computer. Check Settings > Models.")
	}
	return nil
}

const planAccessEnv = "TON618_CHATGPT_ACCESS_TOKEN"

func chatGPTArgs() []string {
	return []string{
		"-c", `model_provider="openai_chatgpt_plan"`,
		"-c", `model_providers.openai_chatgpt_plan.name="ChatGPT plan"`,
		"-c", `model_providers.openai_chatgpt_plan.base_url="https://api.openai.com/v1"`,
		"-c", `model_providers.openai_chatgpt_plan.env_key="` + planAccessEnv + `"`,
		"-c", `model_providers.openai_chatgpt_plan.wire_api="responses"`,
		"-c", `model_providers.openai_chatgpt_plan.requires_openai_auth=false`,
		"-c", `model_providers.openai_chatgpt_plan.supports_websockets=false`,
		"-c", `features.shell_snapshot=false`,
		"-c", `shell_environment_policy.exclude=["` + planAccessEnv + `"]`,
	}
}

func codexAppEnv(ctx context.Context, req TurnRequest) (map[string]string, error) {
	if err := req.checkComputer(protocol.HarnessCodex); err != nil {
		return nil, err
	}
	env := codexEnv(req)
	if req.computerProvider() == "chatgpt" {
		access, err := req.RouteMeta.Computer.ChatGPT(ctx)
		if err != nil {
			return nil, err
		}
		if access == "" {
			return nil, errors.New("Sign in with ChatGPT in Settings > Models.")
		}
		env[planAccessEnv] = access
		env["OPENAI_API_KEY"], env["OPENAI_BASE_URL"], env["CODEX_API_KEY"] = "", "", ""
		if req.CodexCommand != "" {
			env["TON618_OWN_VARS"] += " " + planAccessEnv
		}
	}
	return env, nil
}
