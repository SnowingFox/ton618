package turn

import (
	"encoding/json"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// ErrorCodeCloudNoRoute: a cloud turn whose thread has no ton618 model route the sandbox can use
// (TON-209). The user picks a model; the harness never falls back to its own provider.
const ErrorCodeCloudNoRoute = "cloud_no_route"

// ErrorCodeCloudSubscription is a route restriction, not a missing or expired login.
const ErrorCodeCloudSubscription = "cloud_subscription"

func cloudSubscriptionError() *RouteError {
	return &RouteError{Code: ErrorCodeCloudSubscription,
		Message: "Claude and Codex sign-ins work only on a computer of yours, not in Cloud. For Cloud, pick a model that runs on an API key: you can add one in Settings > Models. Or connect a computer in Devices and run the thread there."}
}

// Check the requested id as well as discovery: a disconnected subscription can resolve
// to an empty route, and another member's personal route must fail before a sandbox starts.
// Unknown or deleted non-subscription route IDs fall through to cloud_no_route rather than
// misreporting as a personal subscription. Never substitute another route or a sandbox CLI login.
func cloudRouteError(h protocol.HarnessID, routeID string, route RouteInfo, viaGateway bool) *RouteError {
	if provider.IsSubscriptionRouteID(routeID) || provider.IsSubscriptionRouteID(route.Meta.RouteID) {
		return cloudSubscriptionError()
	}
	if route.ForeignPersonal {
		return PersonalRouteNotYours()
	}
	switch route.RouteKind {
	case protocol.RouteKindBYOK, protocol.RouteKindMagpie, protocol.RouteKindOfficial:
		if viaGateway {
			return nil
		}
	}
	return &RouteError{Code: ErrorCodeCloudNoRoute, Message: "Pick a model for this thread: " + harnessLabel(h) +
		" has none of its own in Cloud. Add an API key in Settings > Models, or connect a computer in Devices and run the thread there."}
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
