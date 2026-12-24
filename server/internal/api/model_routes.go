package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// ResolveModelRoute inspects cached/live provider discovery and DB provider_configs
// so the turn Coordinator receives clean per-turn Magpie/BYOK routing metadata.
func (s *Server) ResolveModelRoute(ctx context.Context, workspaceID, routeID, modelKey string) turn.RouteInfo {
	return s.ResolveModelRouteForUser(ctx, workspaceID, "", routeID, modelKey)
}

// ResolveModelRouteForUser resolves a model route strictly scoped to (workspaceID, userID)
// so personal BYOK keys and personal Desktop Magpie are never exposed across users.
func (s *Server) ResolveModelRouteForUser(ctx context.Context, workspaceID, userID, routeID, modelKey string) turn.RouteInfo {
	routeID = strings.TrimSpace(routeID)
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}

	if name, _, ok := protocol.ParseComputerRoute(routeID); ok {
		return turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: harness.RouteMeta{RouteID: strings.TrimSpace(routeID), Provider: name, ProviderModelID: modelKey}}
	}
	// Another user's personal provider (BYOK key, personal gateway) serves only that user: say
	// so instead of resolving it, so the turn fails with a clear error and never runs on their
	// key nor silently falls back to another route (TON-107).
	if foreign, ok := s.foreignPersonalRoute(ctx, workspaceID, userID, routeID); ok {
		return foreign
	}

	disabled := s.disconnectedProviderKeys(ctx, workspaceID, userID)
	if isDiscoveredRouteID(routeID) && disabled[provider.NormalizeProviderKey(routeID)] {
		if provider.NormalizeProviderKey(routeID) == "magpie" {
			// Magpie is off for this user: an unreachable Magpie route, so preflight says so
			// instead of launching the Magpie model id on the harness's own login (TON-144).
			return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: harness.RouteMeta{RouteID: "magpie", ProviderModelID: modelKey}}
		}
		return turn.RouteInfo{}
	}

	// 1. Check cached or fresh discovery for Magpie / official / BYOK routes.
	disc := s.getOrDiscoverForCaller(ctx, workspaceID, userID, "", "", false)
	if disc != nil {
		var magpieBaseURL string
		if !disabled["magpie"] {
			for _, p := range disc.Providers {
				if p.ID == "magpie" && p.Available && p.BaseURL != "" {
					magpieBaseURL = p.BaseURL
					break
				}
			}
		}

		for _, m := range disc.Models {
			if strings.HasPrefix(m.RouteID, protocol.ComputerRoutePrefix) {
				continue
			}
			matchRoute := routeID == "" || m.RouteID == routeID
			if m.Key == modelKey && matchRoute {
				pricing := m.Pricing
				if pricing == nil {
					pricing = provider.PricingForModelKey(modelKey)
				}
				meta := harness.RouteMeta{
					RouteID:         m.RouteID,
					Provider:        m.Provider,
					ProviderModelID: m.ProviderModelID,
					ContextWindow:   m.ContextWindow,
					Pricing:         pricing,
				}
				if meta.ProviderModelID == "" {
					meta.ProviderModelID = m.Key
				}
				if m.RouteKind == protocol.RouteKindMagpie {
					meta.BaseURL = magpieBaseURL
					return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: meta, MagpieNodeID: disc.NodeID}
				}
				if m.RouteKind == protocol.RouteKindOfficial {
					meta.BaseURL = s.officialGatewayBaseURL()
					return turn.RouteInfo{RouteKind: protocol.RouteKindOfficial, Meta: meta}
				}
				if provider.SubscriptionRouteProvider(m.RouteID) != "" {
					// The CLI's own login on the device (OAuth or an API key it holds): never a
					// saved provider, so never "missing API key" (TON-144).
					return turn.RouteInfo{RouteKind: protocol.RouteKindSubscription, Meta: meta}
				}
				if m.RouteKind == protocol.RouteKindBYOK {
					if s.db != nil {
						if cfg, err := s.db.GetProviderConfig(ctx, m.RouteID); err == nil && cfg.Enabled && !cfg.Discovered && cfg.WorkspaceID == workspaceID &&
							!personalOfOther(cfg, userID) {
							meta.BaseURL = cfg.BaseURL
							meta.APIKey = cfg.APIKey
							meta.WireAPI = cfg.WireAPI
							meta.Headers = cfg.Headers
						}
					}
					return turn.RouteInfo{RouteKind: protocol.RouteKindBYOK, Meta: meta}
				}
				return turn.RouteInfo{RouteKind: m.RouteKind, Meta: meta}
			}
		}

		if routeID == "magpie" && !disabled["magpie"] && magpieBaseURL != "" {
			return turn.RouteInfo{
				RouteKind:    protocol.RouteKindMagpie,
				MagpieNodeID: disc.NodeID,
				Meta: harness.RouteMeta{
					RouteID:         "magpie",
					BaseURL:         magpieBaseURL,
					ProviderModelID: modelKey,
					Pricing:         provider.PricingForModelKey(modelKey),
				},
			}
		}
	}
	if routeID == "magpie" {
		// No reachable Magpie for this user (device offline, gateway stopped): an empty Magpie
		// route, which preflight turns into magpie_unavailable. Never a subscription (TON-144).
		return turn.RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: harness.RouteMeta{RouteID: "magpie", ProviderModelID: modelKey}}
	}

	if routeID == provider.OfficialRouteID {
		return turn.RouteInfo{
			RouteKind: protocol.RouteKindOfficial,
			Meta: harness.RouteMeta{
				RouteID:         provider.OfficialRouteID,
				BaseURL:         s.officialGatewayBaseURL(),
				ProviderModelID: strings.TrimPrefix(modelKey, provider.OfficialRouteID+"/"),
			},
		}
	}

	// 2. Check persisted BYOK provider_configs directly (strictly scoped to workspace & owner).
	if routeID != "" && s.db != nil {
		if cfg, err := s.db.GetProviderConfig(ctx, routeID); err == nil && cfg.Enabled && !cfg.Discovered && cfg.WorkspaceID == workspaceID &&
			!personalOfOther(cfg, userID) {
			rk := cfg.RouteKind
			if rk == "" {
				rk = protocol.RouteKindBYOK
			}
			return turn.RouteInfo{
				RouteKind: rk,
				Meta: harness.RouteMeta{
					RouteID:         cfg.ID,
					BaseURL:         cfg.BaseURL,
					APIKey:          cfg.APIKey,
					Provider:        cfg.Kind,
					ProviderModelID: modelKey,
					WireAPI:         cfg.WireAPI,
					Headers:         cfg.Headers,
				},
			}
		}
	}

	return turn.RouteInfo{
		RouteKind: protocol.RouteKindSubscription,
		Meta: harness.RouteMeta{
			RouteID:         routeID,
			ProviderModelID: modelKey,
			Pricing:         provider.PricingForModelKey(modelKey),
		},
	}
}

// Withhold a saved route outside this workspace, and a personal one without its owner.
func (s *Server) foreignPersonalRoute(ctx context.Context, workspaceID, userID, routeID string) (turn.RouteInfo, bool) {
	routeID = strings.TrimSpace(routeID)
	if routeID == "" || s.db == nil || isDiscoveredRouteID(routeID) || routeID == provider.OfficialRouteID {
		return turn.RouteInfo{}, false
	}
	if !s.db.RouteHiddenFrom(ctx, workspaceID, strings.TrimSpace(userID), routeID) {
		return turn.RouteInfo{}, false
	}
	return turn.ForeignPersonalRoute(routeID), true
}

// personalOfOther: cfg is a personal provider that userID does not own.
func personalOfOther(cfg protocol.ProviderConfig, userID string) bool {
	owner := strings.TrimSpace(cfg.OwnerUserID)
	return cfg.Scope == "personal" && (owner == "" || owner != strings.TrimSpace(userID))
}

// routeAvailabilityForTurn fails a turn fast when its model's route can't run for the owner:
// the catalog marks such entries Unavailable (a hint pickers never show), so the turn gets a
// classified error with a fix action instead of a hung or raw harness failure.
func (s *Server) routeAvailabilityForTurn(ctx context.Context, in turn.RoutePreflightInput) *turn.RouteError {
	routeID := strings.TrimSpace(in.RouteID)
	if routeID == "" {
		routeID = strings.TrimSpace(in.Route.Meta.RouteID)
	}
	if name, id, ok := protocol.ParseComputerRoute(routeID); ok {
		return s.authorizeComputer(ctx, in, name, id)
	}
	isSubscription := strings.HasPrefix(routeID, "subscription:")
	if in.Route.RouteKind == protocol.RouteKindOfficial || routeID == provider.OfficialRouteID {
		if s.officialOff() {
			return officialOffRouteError()
		}
		if s.modelGateway != nil {
			m, known := provider.LookupOfficialModel(strings.TrimPrefix(in.ModelKey, provider.OfficialRouteID+"/"))
			if s.modelGateway.RemoteOfficialConfigured() {
				// Official runs only on operator supply the caller's tier may use.
				allowed, ok := s.modelGateway.RemoteModelsFor(ctx, in.WorkspaceID, in.UserID)
				if !ok || !known || !allowed[m.ID] {
					return turn.OfficialUnavailable("")
				}
				return nil
			}
			maker := ""
			if known {
				maker = m.Maker
			}
			if ok, reason := s.modelGateway.OfficialStatus(maker); !ok {
				return turn.OfficialUnavailable(reason)
			}
		}
		return nil
	}
	if !isSubscription {
		return nil
	}
	// A subscription runs on the owner's web sign-in, or on a CLI login on their own computer.
	provKey := provider.NormalizeProviderKey(routeID)
	if s.subscriptions != nil && in.UserID != "" && s.subscriptions.HasConnection(ctx, in.UserID, provKey) {
		return nil
	}
	// Discovery below probes the caller's own computer. A turn on a cloud machine, docker or SSH
	// target may be logged in there even when that computer is offline or not logged in, so only
	// gate turns that run on the caller's computer; elsewhere the harness reports a missing login.
	if !in.TargetIsLocal {
		return nil
	}
	// Probe the computer the turn runs on (its CLI login), not just any of the caller's devices.
	disc := s.getOrDiscoverForCaller(ctx, in.WorkspaceID, in.UserID, in.NodeID, "", false)
	if disc == nil {
		return nil
	}
	for _, m := range disc.Models {
		if m.RouteID == routeID && m.Key == in.ModelKey {
			label := turn.SubscriptionLabel(in.Harness, routeID)
			switch {
			case m.SignedOut:
				return turn.SubscriptionSignedOut(label, in.TargetName)
			case m.Unavailable:
				return turn.SubscriptionNotConnected(label)
			}
			return nil
		}
	}
	return nil
}

// refuseForeignPersonalRoute writes 403 and returns false when routeID is another member's
// personal provider: a thread or turn may only pick the caller's own personal routes, and
// shared ones (TON-107).
func (s *Server) refuseForeignPersonalRoute(w http.ResponseWriter, r *http.Request, workspaceID, routeID string) bool {
	if st, code, msg := s.foreignPersonalRouteError(r.Context(), r, workspaceID, routeID); st != 0 {
		writeError(w, st, code, msg)
		return false
	}
	return true
}

// foreignPersonalRouteError is refuseForeignPersonalRoute as a value: status 0 when routeID is
// the caller's own or shared.
func (s *Server) foreignPersonalRouteError(ctx context.Context, r *http.Request, workspaceID, routeID string) (int, string, string) {
	if _, foreign := s.foreignPersonalRoute(ctx, workspaceID, s.callerUserID(r), routeID); foreign {
		return http.StatusForbidden, turn.ErrorCodePersonalRouteNotYours, "That model uses another member's personal API key. Pick one of your own models."
	}
	return 0, "", ""
}
