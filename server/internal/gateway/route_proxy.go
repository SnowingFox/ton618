package gateway

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// ServeRoute handles /gateway/r/{routeId}/*: a turn running on a cloud machine calls its
// thread's Magpie or BYOK route through the server, which holds the route's credentials.
// Only turn tokens bound to this route are accepted. Usage is recorded at $0 (BYOK: the
// user's own key or subscription).
func (g *ModelGateway) ServeRoute(w http.ResponseWriter, r *http.Request) {
	start := g.now()
	reqID := newRequestID()
	w.Header().Set(RequestIDHeader, reqID)
	routeID := strings.TrimSpace(chi.URLParam(r, "routeId"))
	endpoint, ok := checkEndpoint(w, r, chi.URLParam(r, "*"))
	if !ok {
		return
	}
	p, ok := g.authenticate(w, r)
	if !ok {
		return
	}
	if p.Kind != auth.PrincipalTurn {
		writeGatewayError(w, http.StatusForbidden, "forbidden", "route gateways accept turn tokens only")
		return
	}
	if routeID == "" || p.RouteID != routeID {
		writeGatewayError(w, http.StatusForbidden, "forbidden", "this turn token is for another route")
		return
	}
	// Subscription sign-ins are not gateway credentials. Even a matching turn token must
	// not resolve a reserved id to another provider or reuse a cached gateway route.
	if strings.EqualFold(strings.TrimSpace(p.RouteKind), string(protocol.RouteKindSubscription)) || provider.IsSubscriptionRouteID(routeID) {
		writeGatewayError(w, http.StatusBadRequest, "route_unsupported", "Subscription sign-ins are not supported through the gateway. Use a device or pick a different model route.")
		return
	}
	if g.routesForUser == nil && g.routes == nil {
		writeGatewayError(w, http.StatusServiceUnavailable, "route_unavailable", "model routes are not configured")
		return
	}

	var body []byte
	var info modelRequestInfo
	if endpoint != "/models" {
		if body, info, ok = readModelRequest(w, r); !ok {
			return
		}
	}
	tgt, err := g.resolveRoute(r.Context(), p.WorkspaceID, p.UserID, routeID, info.Model)
	if err != nil {
		writeGatewayError(w, http.StatusBadGateway, "route_unavailable", err.Error())
		return
	}
	if strings.EqualFold(strings.TrimSpace(tgt.Scope), "personal") && (strings.TrimSpace(tgt.OwnerUserID) == "" || strings.TrimSpace(p.UserID) != strings.TrimSpace(tgt.OwnerUserID)) {
		writeGatewayError(w, http.StatusForbidden, "forbidden", "personal model route belongs to another user")
		return
	}
	c := call{
		p: p, reqID: reqID, start: start, endpoint: endpoint, model: info.Model, stream: info.Stream,
		baseURL: tgt.BaseURL, body: body, provider: tgt.Provider, headers: tgt.Headers, byok: true,
	}
	switch tgt.Kind {
	case protocol.RouteKindMagpie:
		c.route = "magpie"
		key := tgt.APIKey
		if key == "" {
			key = "magpie"
		}
		c.setAuth = func(h http.Header) { h.Set("Authorization", "Bearer "+key) }
		c.ownerUserID = p.UserID
		c.relayFallback = true
		c.forceRelayOnly = !g.localMode
		if c.baseURL == "" && g.relay == nil {
			writeGatewayError(w, http.StatusBadGateway, "route_unavailable", "the Magpie route has no reachable gateway")
			return
		}
		// The user's own subscriptions: recorded at $0, with the list price for reference
		// when the official catalog (Magpie by default) knows the model.
		if meteredEndpoint(endpoint) {
			c.price, c.hasPrice = g.prices.lookup(r.Context(), info.Model)
		}
	case protocol.RouteKindBYOK:
		c.route = "byok:" + routeID
		if c.baseURL == "" {
			writeGatewayError(w, http.StatusBadGateway, "route_unavailable", fmt.Sprintf("route %s has no base URL", routeID))
			return
		}
		key := tgt.APIKey
		if anthropicStyle(tgt) {
			c.setAuth = func(h http.Header) {
				if key != "" {
					h.Set("X-Api-Key", key)
				}
				if h.Get("Anthropic-Version") == "" {
					h.Set("Anthropic-Version", "2023-06-01")
				}
			}
		} else {
			c.setAuth = func(h http.Header) {
				if key != "" {
					h.Set("Authorization", "Bearer "+key)
				}
			}
		}
	default:
		writeGatewayError(w, http.StatusBadRequest, "route_unsupported", fmt.Sprintf("route %s (%s) cannot be proxied", routeID, tgt.Kind))
		return
	}
	if !g.allowRate(w, r, p, reqID, start, c.route, endpoint) {
		return
	}
	if endpoint == "/chat/completions" && info.Stream {
		c.body = withStreamUsage(c.body)
	}
	g.forward(w, r, c)
}

// anthropicStyle reports whether a BYOK route authenticates Anthropic-style (x-api-key).
func anthropicStyle(t RouteTarget) bool {
	return strings.EqualFold(t.Provider, "anthropic") || strings.EqualFold(t.WireAPI, "anthropic_messages")
}

// resolveRoute resolves (and briefly caches) a workspace/user's route.
func (g *ModelGateway) resolveRoute(ctx context.Context, workspaceID, userID, routeID, model string) (RouteTarget, error) {
	key := workspaceID + "|" + userID + "|" + routeID
	g.routeMu.Lock()
	if c, ok := g.routeCache[key]; ok && g.now().Sub(c.at) < routeCacheTTL {
		g.routeMu.Unlock()
		return c.target, nil
	}
	g.routeMu.Unlock()
	var (
		tgt RouteTarget
		err error
	)
	if g.routesForUser != nil {
		tgt, err = g.routesForUser(ctx, workspaceID, userID, routeID, model)
	} else {
		tgt, err = g.routes(ctx, workspaceID, routeID, model)
	}
	if err != nil {
		return RouteTarget{}, err
	}
	if tgt.Kind != protocol.RouteKindMagpie && tgt.Kind != protocol.RouteKindBYOK {
		return tgt, nil
	}
	g.routeMu.Lock()
	g.routeCache[key] = cachedRoute{target: tgt, at: g.now()}
	g.routeMu.Unlock()
	return tgt, nil
}

// InvalidateRoutes drops cached route targets (a provider config changed).
func (g *ModelGateway) InvalidateRoutes() {
	g.routeMu.Lock()
	g.routeCache = map[string]cachedRoute{}
	g.routeMu.Unlock()
}
