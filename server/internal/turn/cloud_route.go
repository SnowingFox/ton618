package turn

import (
	"encoding/json"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ErrorCodeCloudNoRoute: a cloud turn whose thread has no ton618 model route the sandbox can use
// (TON-209). The user picks a model; the harness never falls back to its own provider.
const ErrorCodeCloudNoRoute = "cloud_no_route"

// ErrorCodeCloudSubscription: a subscription route (Claude / Codex sign-in) in a cloud sandbox.
// Its credential would have to sit in the sandbox where the agent can read it, so it is refused
// until TON-210 proxies subscriptions through the gateway.
const ErrorCodeCloudSubscription = "cloud_subscription"

// cloudRouteError is the failure for a cloud turn without a route the sandbox may use. A sandbox
// reaches its model only through the ton618 gateway (BYOK, Magpie, Official: viaGateway = a
// gateway token can be issued). Anything else would run on whatever the template's CLI has:
// nothing (codex hangs on a login prompt), a built-in free provider (opencode), or a
// subscription sign-in we'd have to place in the sandbox.
func cloudRouteError(h protocol.HarnessID, route RouteInfo, viaGateway bool) *RouteError {
	switch route.RouteKind {
	case protocol.RouteKindBYOK, protocol.RouteKindMagpie, protocol.RouteKindOfficial:
		if viaGateway {
			return nil
		}
	case protocol.RouteKindSubscription:
		// A named subscription route (a Claude / Codex sign-in). The bare fallback (no route
		// picked, RouteID "") is "no route" below.
		if strings.TrimSpace(route.Meta.RouteID) != "" {
			return &RouteError{Code: ErrorCodeCloudSubscription,
				Message: "Subscription sign-ins don't run in cloud sandboxes yet · pick a Magpie or API key model"}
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
	if m := cloudOpenCodeModel(route); m != "" {
		cfg["model"] = m
		cfg["small_model"] = m
	}
	b, _ := json.Marshal(cfg)
	return map[string]string{"OPENCODE_CONFIG_CONTENT": string(b), "OPENCODE_DISABLE_AUTOUPDATE": "1", "OPENCODE_DISABLE_DEFAULT_PLUGINS": "1"}
}

// cloudOpenCodeModel is the opencode model id on the gateway provider: "<provider>/<the route's
// full model id>". A gateway id that already has a maker prefix ("google/gemini-4",
// "auto/claude-opus-5-5") stays whole after the provider, so it never selects a disabled provider.
func cloudOpenCodeModel(route RouteInfo) string {
	m := strings.TrimSpace(route.Meta.ProviderModelID)
	if m == "" {
		return ""
	}
	prov := cloudOpenCodeProvider(route)
	if strings.HasPrefix(m, prov+"/") {
		return m
	}
	return prov + "/" + m
}

func otherProvider(p string) string {
	if p == "anthropic" {
		return "openai"
	}
	return "anthropic"
}
