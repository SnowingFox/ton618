package officialgw

import (
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/gatewayapi"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// Routes maps Official catalog models to operator supply in magpie, per tier (routes.json).
//
// Official uses ONLY operator-owned supply: our API keys (OpenRouter, ...) and the operator's
// own subscription accounts, all registered in our magpie. A user's subscription or BYOK key
// is never an Official target, so a route target must be a magpie model id
// "<magpie provider>/<model>" and nothing else (no URL, no route id, no key).
type Routes struct {
	SubscriptionProviders []string     `json:"subscriptionProviders"`
	Models                []RouteEntry `json:"models"`

	byID map[string]RouteEntry
	subs map[string]bool
}

// RouteEntry is one catalog model's targets, in fallback order, per tier.
type RouteEntry struct {
	ID     string   `json:"id"`
	Shared []string `json:"shared,omitempty"`
	Team   []string `json:"team,omitempty"`
	Owner  []string `json:"owner,omitempty"`
}

// DefaultSubscriptionProviders are magpie's subscription account providers.
var DefaultSubscriptionProviders = []string{"codex", "claude", "gemini", "antigravity", "copilot"}

// LoadRoutes reads and validates routes.json.
func LoadRoutes(path string) (*Routes, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read routes: %w", err)
	}
	return ParseRoutes(raw)
}

// ParseRoutes parses and validates routes.
func ParseRoutes(raw []byte) (*Routes, error) {
	var r Routes
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("parse routes: %w", err)
	}
	if err := r.init(); err != nil {
		return nil, err
	}
	return &r, nil
}

func (r *Routes) init() error {
	if len(r.SubscriptionProviders) == 0 {
		r.SubscriptionProviders = DefaultSubscriptionProviders
	}
	r.subs = map[string]bool{}
	for _, p := range r.SubscriptionProviders {
		r.subs[strings.ToLower(strings.TrimSpace(p))] = true
	}
	r.byID = map[string]RouteEntry{}
	for _, e := range r.Models {
		if _, ok := provider.LookupOfficialModel(e.ID); !ok {
			return fmt.Errorf("routes: %q is not an Official catalog model", e.ID)
		}
		if _, dup := r.byID[e.ID]; dup {
			return fmt.Errorf("routes: %q listed twice", e.ID)
		}
		for _, tier := range []struct {
			name    string
			targets []string
		}{{"shared", e.Shared}, {"team", e.Team}, {"owner", e.Owner}} {
			for _, t := range tier.targets {
				if err := validTarget(t); err != nil {
					return fmt.Errorf("routes: %s %s: %w", e.ID, tier.name, err)
				}
				if !r.IsSubscription(t) && !strings.HasPrefix(t, openRouter) {
					return fmt.Errorf("routes: %s %s: %q: a paid call is settled by the cost in its answer, and only OpenRouter's answers carry one", e.ID, tier.name, t)
				}
				if tier.name == "shared" && r.IsSubscription(t) {
					return fmt.Errorf("routes: %s: the shared tier serves every workspace and may not use subscription model %q", e.ID, t)
				}
			}
		}
		r.byID[e.ID] = e
	}
	return nil
}

// validTarget accepts only a magpie model id: "<provider>/<model>" or "group/<id>". Anything
// that could carry a user's credential or reach another upstream (a URL, a route id, a key)
// is refused.
func validTarget(t string) error {
	t = strings.TrimSpace(t)
	low := strings.ToLower(t)
	if t == "" || strings.ContainsAny(t, " \t\n?#@") || strings.Contains(t, "://") {
		return fmt.Errorf("target %q is not a magpie model id", t)
	}
	for _, bad := range []string{"subscription:", "byok", "official/", "magpie-route", "user:"} {
		if strings.Contains(low, bad) {
			return fmt.Errorf("target %q is not operator supply in magpie", t)
		}
	}
	if !strings.Contains(t, "/") {
		return fmt.Errorf("target %q needs a magpie provider (provider/model)", t)
	}
	return nil
}

// IsSubscription reports whether a magpie target is served by a subscription account.
func (r *Routes) IsSubscription(target string) bool {
	p, _, _ := strings.Cut(strings.TrimSpace(target), "/")
	return r.subs[strings.ToLower(p)]
}

// Targets returns where a catalog model goes for tier, in order: the tier's own targets, then
// (for team and owner) the lower tiers' targets as fallback. Owner-only subscription targets
// never appear for team or shared callers.
func (r *Routes) Targets(modelID string, tier gatewayapi.Tier) []string {
	m, ok := provider.LookupOfficialModel(modelID)
	if !ok {
		return nil
	}
	e, ok := r.byID[m.ID]
	if !ok {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(ts []string) {
		for _, t := range ts {
			if !seen[t] {
				seen[t] = true
				out = append(out, t)
			}
		}
	}
	switch tier {
	case gatewayapi.TierOwner:
		add(e.Owner)
		add(e.Team)
		add(e.Shared)
	case gatewayapi.TierTeam:
		add(e.Team)
		add(e.Shared)
	case gatewayapi.TierShared:
		add(e.Shared)
	}
	return out
}

// ModelIDs lists the catalog ids that have a target for tier, sorted.
func (r *Routes) ModelIDs(tier gatewayapi.Tier) []string {
	out := []string{}
	for id := range r.byID {
		if len(r.Targets(id, tier)) > 0 {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}
