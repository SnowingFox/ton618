package turn

import (
	"encoding/json"

	"github.com/SnowingFox/ton618/server/internal/harness"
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

// cloudHarnessLock is extra environment that keeps a harness on the turn's route in a sandbox:
// opencode gets an inline config (OPENCODE_CONFIG_CONTENT, highest precedence after managed
// config) that enables only the gateway's provider, so its built-in free models ("opencode"
// provider) and any other provider the template knows can't answer. Claude and Codex read their
// endpoint from the route env alone.
func cloudHarnessLock(h protocol.HarnessID) map[string]string {
	if h != protocol.HarnessOpenCode {
		return nil
	}
	cfg := map[string]any{
		"$schema":           "https://opencode.ai/config.json",
		"enabled_providers": []string{harness.OpenCodeProviderID}, // the harness adds it, with the turn's model
		"disabled_providers": []string{"opencode", "opencode-go", "github-copilot", "google", "groq", "openrouter", "xai",
			"amazon-bedrock", "azure", "vercel", "deepseek", "mistral", "anthropic", "openai"},
		"autoupdate": false,
		"share":      "disabled",
	}
	b, _ := json.Marshal(cfg)
	return map[string]string{"OPENCODE_CONFIG_CONTENT": string(b), "OPENCODE_DISABLE_AUTOUPDATE": "1", "OPENCODE_DISABLE_DEFAULT_PLUGINS": "1"}
}
