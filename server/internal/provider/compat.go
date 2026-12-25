package provider

import (
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Compatibility of (harness, route, model) (TON-144). One rule set used by the catalog, the
// pickers (through catalog Harnesses), thread/captain/crew create and PATCH, per-turn overrides
// and the turn preflight, so a model is never launched where its route can't serve it.
//
// The prod failure it prevents: a Magpie model id ("codex/gpt-6.3-astra") launched on Claude Code
// with no Magpie gateway behind it. Claude Code then talked to Anthropic directly and the CLI
// rejected the model name.

// Unavailable codes on catalog entries (ModelCatalogEntry.UnavailableCode).
const (
	// UnavailableNotConnected: a CLI subscription found on a device that this user hasn't
	// connected (explicit Connect; detection never connects one).
	UnavailableNotConnected = "not_connected"
	// UnavailableSignedOut: the CLI is installed but signed out on the device.
	UnavailableSignedOut = "signed_out"
	// UnavailableOfficial: the Official gateway can't serve the model right now.
	UnavailableOfficial = "official_unavailable"
)

// IsSubscriptionRouteID reports whether routeID names a subscription route (including
// disconnected, unknown, or legacy CLI subscription IDs): a reserved subscription id must not
// be reinterpreted as a gateway route during discovery.
func IsSubscriptionRouteID(routeID string) bool {
	r := strings.ToLower(strings.TrimSpace(routeID))
	return strings.HasPrefix(r, "subscription:") || r == "claude" || r == "codex"
}

// SubscriptionRouteProvider returns "claude" or "codex" for a subscription route id, else "".
func SubscriptionRouteProvider(routeID string) string {
	switch strings.ToLower(strings.TrimSpace(routeID)) {
	case "subscription:claude":
		return "claude"
	case "subscription:codex":
		return "codex"
	}
	return ""
}

// SubscriptionModels lists the catalog entries a subscription route serves (with the harnesses
// each runs on: a Claude subscription on Claude Code or OpenCode, a Codex one on Codex or
// OpenCode, never across).
func SubscriptionModels(provider string) []protocol.ModelCatalogEntry {
	switch NormalizeProviderKey(provider) {
	case "claude":
		return BuiltinClaudeModels(protocol.RouteKindSubscription, "")
	case "codex":
		return BuiltinCodexModels(protocol.RouteKindSubscription, "")
	}
	return nil
}

// IsMagpieModelKey reports whether key is a Magpie model id ("auto/…", "codex/…", "cursor/…"):
// a "<upstream>/<model>" id that isn't an Official key. Only a Magpie gateway serves these.
func IsMagpieModelKey(key string) bool {
	key = strings.TrimSpace(key)
	if key == "" || strings.HasPrefix(key, OfficialRouteID+"/") {
		return false
	}
	return strings.Contains(key, "/")
}

// HarnessName names a harness in copy.
func HarnessName(h protocol.HarnessID) string {
	switch h {
	case protocol.HarnessClaudeCode:
		return "Claude Code"
	case protocol.HarnessCodex:
		return "Codex"
	case protocol.HarnessOpenCode:
		return "OpenCode"
	}
	if h == "" {
		return "this harness"
	}
	return string(h)
}

// ModelDisplayName is a readable model name for copy when no catalog entry is at hand:
// "official/openai/gpt-6.3-astra" and "codex/gpt-6.3-astra" become "GPT-6.3 Astra".
func ModelDisplayName(key string) string {
	key = strings.TrimSpace(key)
	if m, ok := LookupKnownModel(key); ok {
		return m.Name
	}
	for _, list := range [][]protocol.ModelCatalogEntry{BuiltinClaudeModels("", ""), BuiltinCodexModels("", "")} {
		for _, e := range list {
			if e.Key == key {
				return e.Name
			}
		}
	}
	base := key
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	base = strings.SplitN(base, "@", 2)[0]
	if base == "" {
		return "This model"
	}
	// Built-in names by key without the upstream prefix ("codex/gpt-6.3-astra").
	for _, list := range [][]protocol.ModelCatalogEntry{BuiltinClaudeModels("", ""), BuiltinCodexModels("", "")} {
		for _, e := range list {
			if e.Key == base {
				return e.Name
			}
		}
	}
	for _, m := range knownModels {
		if strings.HasSuffix(m.ID, "/"+base) {
			return m.Name
		}
	}
	parts := strings.Split(base, "-")
	for i, p := range parts {
		switch {
		case strings.EqualFold(p, "gpt"):
			parts[i] = "GPT"
		case p != "":
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}
	if len(parts) > 1 && parts[0] == "GPT" {
		return "GPT-" + strings.Join(parts[1:], " ")
	}
	return strings.Join(parts, " ")
}

// Mismatch is why (harness, route, model) can't run together. Empty Reason = compatible.
type Mismatch struct {
	// Reason is one quiet sentence: "GPT-6.3 Astra isn't available on Claude Code here".
	Reason string
}

func (m Mismatch) OK() bool { return m.Reason == "" }

func notAvailable(modelKey string, h protocol.HarnessID) Mismatch {
	return Mismatch{Reason: ModelDisplayName(modelKey) + " isn't available on " + HarnessName(h) + " here"}
}

// CheckCompatibility applies the static rules that hold whatever the catalog says:
//   - a subscription route serves only its own models, on the harnesses its catalog lists
//     (never Claude Code on a Codex subscription or the reverse);
//   - an Official catalog model runs only on the harnesses its maker speaks.
//
// Magpie and custom routes (BYOK provider ids) pass here: whether their gateway is there is a
// run-time question (preflight), and the catalog check covers their harness lists.
func CheckCompatibility(h protocol.HarnessID, routeID, modelKey string) Mismatch {
	routeID = strings.TrimSpace(routeID)
	modelKey = strings.TrimSpace(modelKey)
	if modelKey == "" {
		return Mismatch{}
	}
	if name, id, ok := protocol.ParseComputerRoute(routeID); ok {
		if id == "" || protocol.ComputerHarness(name) == "" || (h != "" && h != protocol.ComputerHarness(name)) {
			return notAvailable(modelKey, h)
		}
		return Mismatch{}
	}
	if sub := SubscriptionRouteProvider(routeID); sub != "" {
		for _, e := range SubscriptionModels(sub) {
			if e.Key == modelKey {
				if h != "" && !containsHarness(e.Harnesses, h) {
					return notAvailable(modelKey, h)
				}
				return Mismatch{}
			}
		}
		return notAvailable(modelKey, h)
	}
	if routeID == OfficialRouteID {
		// A catalog model runs on the harnesses its maker speaks. Other keys are the gateway's
		// own business: the run-time supply check (officialForCaller / preflight) decides.
		if m, ok := LookupKnownModel(modelKey); ok && m.Retired {
			return Mismatch{Reason: m.Name + " isn't offered on Official any more"}
		}
		if m, ok := LookupOfficialModel(modelKey); ok && h != "" && !containsHarness(OfficialHarnesses(m.Maker), h) {
			return notAvailable(modelKey, h)
		}
	}
	return Mismatch{}
}

func containsHarness(list []protocol.HarnessID, h protocol.HarnessID) bool {
	for _, x := range list {
		if x == h {
			return true
		}
	}
	return false
}

// CheckCatalog finds the catalog entry for (routeID, modelKey) and checks that it lists the
// harness. found=false when the catalog doesn't know the pair (an offline device's routes): the
// caller decides (create/PATCH accept it after CheckCompatibility; preflight reports the route).
func CheckCatalog(models []protocol.ModelCatalogEntry, h protocol.HarnessID, routeID, modelKey string) (entry protocol.ModelCatalogEntry, found bool, mm Mismatch) {
	for _, m := range models {
		if m.Key != modelKey || (routeID != "" && m.RouteID != routeID) {
			continue
		}
		if h != "" && !containsHarness(m.Harnesses, h) {
			name := m.Name
			if name == "" {
				name = ModelDisplayName(modelKey)
			}
			return m, true, Mismatch{Reason: name + " isn't available on " + HarnessName(h) + " here"}
		}
		return m, true, Mismatch{}
	}
	return protocol.ModelCatalogEntry{}, false, Mismatch{}
}
