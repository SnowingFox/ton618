package turn

import (
	"encoding/json"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrorCodeCloudNoRoute: a cloud turn whose thread has no ton618 model route the sandbox can use
// (TON-209). The user picks a model; the harness never falls back to its own provider.
const ErrorCodeCloudNoRoute = "cloud_no_route"

// cloudRouteError is the early failure for a cloud turn without a usable route: the turn must
// reach its model through the ton618 gateway (BYOK, Magpie, Official: usedGateway) or, for a
// subscription route, the owner's web sign-in placed in the sandbox (webSignIn). Anything else
// would run on whatever the template's CLI has: nothing (codex hangs on a login prompt) or a
// built-in free provider (opencode).
func cloudRouteError(h protocol.HarnessID, route RouteInfo, usedGateway, webSignIn bool) *RouteError {
	switch route.RouteKind {
	case protocol.RouteKindBYOK, protocol.RouteKindMagpie, protocol.RouteKindOfficial:
		if usedGateway {
			return nil
		}
	case protocol.RouteKindSubscription:
		if webSignIn && h != protocol.HarnessOpenCode {
			return nil
		}
	}
	return &RouteError{Code: ErrorCodeCloudNoRoute, Message: "Pick a model for this thread: cloud sandboxes run only on a model route of yours (" +
		harnessLabel(h) + " has no sign-in or built-in model there)."}
}

// cloudOpenCodeProvider is the opencode provider id the gateway route uses in a sandbox.
func cloudOpenCodeProvider(route RouteInfo) string {
	if strings.EqualFold(route.Meta.Provider, "anthropic") {
		return "anthropic"
	}
	return "openai"
}

// cloudHarnessLock is extra environment that keeps a harness on the turn's route in a sandbox:
// opencode gets an inline config (OPENCODE_CONFIG_CONTENT, highest precedence after managed
// config) that enables only the gateway's provider, so its built-in free models ("opencode"
// provider) and any other provider the template knows can't answer. Claude and Codex read their
// endpoint from the route env alone.
func cloudHarnessLock(h protocol.HarnessID, route RouteInfo) map[string]string {
	if h != protocol.HarnessOpenCode {
		return nil
	}
	prov := cloudOpenCodeProvider(route)
	cfg := map[string]any{
		"$schema":           "https://opencode.ai/config.json",
		"enabled_providers": []string{prov},
		"disabled_providers": []string{"opencode", "opencode-go", "github-copilot", "google", "groq", "openrouter", "xai",
			"amazon-bedrock", "azure", "vercel", "deepseek", "mistral", otherProvider(prov)},
		"autoupdate": false,
		"share":      "disabled",
	}
	if m := strings.TrimSpace(route.Meta.ProviderModelID); m != "" {
		if !strings.Contains(m, "/") {
			m = prov + "/" + m
		}
		cfg["model"] = m
		cfg["small_model"] = m
	}
	b, _ := json.Marshal(cfg)
	return map[string]string{"OPENCODE_CONFIG_CONTENT": string(b), "OPENCODE_DISABLE_AUTOUPDATE": "1", "OPENCODE_DISABLE_DEFAULT_PLUGINS": "1"}
}

func otherProvider(p string) string {
	if p == "anthropic" {
		return "openai"
	}
	return "anthropic"
}
