package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// resolveNodeRuntime returns the node for an explicit nodeID (query params such as
// ?nodeId=): empty means the default node, an unknown id is unavailable (never a fallback).
// It does no access check: request handlers use resolveCallerNode.
func (s *Server) resolveNodeRuntime(nodeID string) (node.NodeRuntime, bool) {
	rt, err := node.ResolveNode(s.nodeLookup(), nodeID)
	return rt, err == nil
}

// callerMayUseNode reports whether the request's caller may point a target at (or otherwise
// run on) node nodeID. Local mode: the embedded node and any unpersisted node pass, as before.
func (s *Server) callerMayUseNode(r *http.Request, nodeID string) bool {
	return s.nodeUsableBy(r.Context(), auth.FromContext(r.Context()), nodeID)
}

// resolveCallerNode is resolveNodeRuntime for a user request (TON-114): the node must be one
// the caller may use (nodeVisibleTo: its workspace, and a personal device only its owner's).
// An empty id is the server's default node in local mode only; in jwt mode it is no node
// (the hub's default would be the first connected daemon of any tenant).
func (s *Server) resolveCallerNode(r *http.Request, nodeID string) (node.NodeRuntime, bool) {
	nodeID = strings.TrimSpace(nodeID)
	if nodeID == "" {
		if s.cfg.AuthMode == "jwt" {
			return nil, false
		}
		return s.resolveNodeRuntime("")
	}
	if !s.callerMayUseNode(r, nodeID) {
		return nil, false
	}
	return s.resolveNodeRuntime(nodeID)
}

// nodeVisibleTo reports whether node nodeID is one the caller (workspaceID, userID) may probe:
// canAccessNode on its persisted row. Without a database (unit tests) every node passes; in
// local mode an unpersisted node (the embedded one) passes too.
func (s *Server) nodeVisibleTo(ctx context.Context, workspaceID, userID, nodeID string) bool {
	if s.db == nil {
		return true
	}
	n, err := s.db.GetNode(ctx, nodeID)
	if err != nil {
		return s.cfg.AuthMode != "jwt" && errors.Is(err, db.ErrNotFound)
	}
	return s.canAccessNode(ctx, auth.Principal{WorkspaceID: workspaceID, UserID: userID}, n)
}

// resolveTargetNode returns the node hosting a persisted target. See node.ResolveTargetNode.
func (s *Server) resolveTargetNode(tgt protocol.ExecutionTarget) (node.NodeRuntime, bool) {
	rt, err := node.ResolveTargetNode(s.nodeLookup(), tgt)
	return rt, err == nil
}

func (s *Server) nodeLookup() node.NodeLookup {
	if s.nodeHub == nil {
		return nil
	}
	return s.nodeHub
}

func (s *Server) getOrDiscover(ctx context.Context, nodeID, targetID string, force bool) *provider.AggregatedDiscovery {
	return s.getOrDiscoverForCaller(ctx, s.workspaceID, "", nodeID, targetID, force)
}

func (s *Server) getOrDiscoverForCaller(ctx context.Context, workspaceID, userID, nodeID, targetID string, force bool) *provider.AggregatedDiscovery {
	const cacheTTL = 30 * time.Second
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	if userID == "" && s.cfg.AuthMode != "jwt" {
		userID = s.userID
	}
	cacheKey := workspaceID + "|" + userID + "|" + nodeID + "|" + targetID
	// Read before looking: a device that connects while we look makes the answer stale (TON-374:
	// "Magpie isn't reachable" from a 1 s drop failed every send for 30 s).
	var epoch uint64
	if s.nodeHub != nil {
		epoch = s.nodeHub.ConnectionEpoch(workspaceID)
	}
	if !force {
		s.discoveryMu.RLock()
		if entry, ok := s.discoveryCache[cacheKey]; ok && entry.disc != nil && entry.epoch == epoch && time.Since(entry.at) < cacheTTL {
			s.discoveryMu.RUnlock()
			return entry.disc
		}
		s.discoveryMu.RUnlock()
	}

	if s.aggregator == nil {
		return nil
	}
	if force {
		s.aggregator.InvalidateCaches()
	}
	disabled := s.disconnectedProviderKeys(ctx, workspaceID, userID)
	// Resolve an eligible node for (workspaceID, userID):
	//   - In jwt multi-tenant mode, only probe the caller's own online personal desktop node
	//     (never another user's node or an unrelated embedded node).
	var rt node.NodeRuntime
	var ok bool
	if nodeID != "" {
		// TON-104: only probe a node the caller may see (its workspace; personal devices only
		// their owner's). Unknown or foreign nodes fall back to the server-side catalog.
		if s.nodeVisibleTo(ctx, workspaceID, userID, nodeID) {
			rt, ok = s.resolveNodeRuntime(nodeID)
		}
	} else if s.cfg.AuthMode == "jwt" && s.nodeHub != nil && s.db != nil {
		var own []node.NodeRuntime
		if dbNodes, err := s.db.ListNodes(ctx, workspaceID); err == nil {
			for _, n := range dbNodes {
				if n.Kind == "device" && n.OwnerUserID == userID && s.nodeVisibleTo(ctx, workspaceID, userID, n.ID) {
					if candidate, online := s.nodeHub.GetNode(n.ID); online {
						own = append(own, candidate)
					}
				}
			}
		}
		rt, ok = s.pickDiscoveryNode(ctx, own)
	} else {
		rt, ok = s.resolveNodeRuntime("")
	}
	if targetID == "" {
		targetID = db.DefaultLocalTargetID
	}

	// Discover from the eligible node (if any), plus workspace/personal BYOK & Official sources.
	var disc *provider.AggregatedDiscovery
	if ok && rt != nil {
		disc = s.aggregator.DiscoverAllFiltered(ctx, rt, targetID, disabled)
	} else if s.aggregator != nil {
		// No node: still list what the server itself serves (the Official catalog).
		disc = s.aggregator.DiscoverServerSide(ctx, targetID, disabled)
	} else {
		disc = &provider.AggregatedDiscovery{
			Providers: []protocol.DiscoveredProvider{},
			Models:    []protocol.ModelCatalogEntry{},
			Quotas:    []protocol.QuotaStatus{},
		}
	}
	// Filter any BYOK models/providers to only those belonging to (workspaceID, userID) so
	// Aggregator's workspace-default BYOK source never leaks across tenants or users.
	if s.db != nil && disc != nil {
		allowed := make(map[string]protocol.ProviderConfig)
		if cfgs, err := s.db.ListProviderConfigsForUser(ctx, workspaceID, userID); err == nil {
			for _, cfg := range cfgs {
				allowed[cfg.ID] = cfg
			}
		}
		filteredModels := make([]protocol.ModelCatalogEntry, 0, len(disc.Models))
		seenBYOK := make(map[string]bool)
		for _, m := range disc.Models {
			if m.RouteKind == protocol.RouteKindMagpie && disabled["magpie"] {
				continue
			}
			if strings.HasPrefix(m.RouteID, "subscription:") && disabled[provider.NormalizeProviderKey(m.RouteID)] {
				continue
			}
			if m.RouteKind == protocol.RouteKindBYOK {
				cfg, ok := allowed[m.RouteID]
				if !ok || !cfg.Enabled || cfg.Discovered {
					continue
				}
				seenBYOK[m.RouteID] = true
			}
			filteredModels = append(filteredModels, m)
		}
		// Append enabled workspace/personal BYOK models that Aggregator didn't include (multi-tenant workspace).
		for _, cfg := range allowed {
			if !cfg.Enabled || cfg.Discovered || seenBYOK[cfg.ID] {
				continue
			}
			for _, mid := range cfg.Models {
				if strings.TrimSpace(mid) == "" {
					continue
				}
				// One row builder for both paths (TON-148): efforts, context, harnesses by kind.
				filteredModels = append(filteredModels, provider.BYOKModelEntry(cfg, strings.TrimSpace(mid)))
			}
		}
		disc.Models = filteredModels
	}
	if disc != nil && !(ok && rt != nil) {
		// No paired computer ran discovery (a fresh hosted server, or the user's device is offline).
		disc.Models = s.withSubscriptionCatalog(ctx, userID, disc.Models, disabled)
	}
	if disc != nil {
		disc = s.officialForCaller(ctx, disc, workspaceID, userID)
		disc = s.webSignInForCaller(ctx, disc, userID)
		// Only Magpie is automatic: a CLI subscription found on a device runs only once this
		// user connected it (TON-144).
		cp := *disc
		cp.Models = markFoundSubscriptions(disc.Models, s.connectedSubscriptionKeys(ctx, workspaceID, userID))
		disc = &cp
	}

	s.discoveryMu.Lock()
	if s.discoveryCache == nil {
		s.discoveryCache = make(map[string]cachedDiscoveryEntry)
	}
	s.discoveryCache[cacheKey] = cachedDiscoveryEntry{disc: disc, at: time.Now(), epoch: epoch}
	s.discoveryMu.Unlock()
	return disc
}

// pickDiscoveryNode picks which of the caller's own online devices discovery runs on: the first
// one with a running Magpie, else the first. A second computer without Magpie must not hide the
// models of the one that has it (TON-378).
func (s *Server) pickDiscoveryNode(ctx context.Context, own []node.NodeRuntime) (node.NodeRuntime, bool) {
	if len(own) == 0 {
		return nil, false
	}
	if len(own) > 1 && s.gateway != nil {
		for _, rt := range own {
			if s.gateway.MagpieOnNode(ctx, rt.Info().ID) {
				return rt, true
			}
		}
	}
	return own[0], true
}

// officialForCaller keeps only the Official models the caller has operator supply for when
// ton618-gateway serves Official: makers with no supply for the caller's tier are hidden (not
// listed disabled). The aggregated discovery is shared across callers, so this copies it.
func (s *Server) officialForCaller(ctx context.Context, disc *provider.AggregatedDiscovery, workspaceID, userID string) *provider.AggregatedDiscovery {
	if s.modelGateway == nil || !s.modelGateway.RemoteOfficialConfigured() {
		return disc
	}
	allowed, ok := s.modelGateway.RemoteModelsFor(ctx, workspaceID, userID)
	out := *disc
	out.Models = make([]protocol.ModelCatalogEntry, 0, len(disc.Models))
	for _, m := range disc.Models {
		if m.RouteKind == protocol.RouteKindOfficial {
			if !ok {
				// The gateway can't say right now: keep the entries, disabled, so a picked
				// thread still shows its model.
				m.Unavailable, m.UnavailableReason, m.Connect = true, "Official models are temporarily unavailable", ""
			} else if !allowed[strings.TrimPrefix(m.Key, provider.OfficialRouteID+"/")] {
				continue
			} else {
				m.Unavailable, m.UnavailableReason, m.Connect = false, "", ""
			}
		}
		out.Models = append(out.Models, m)
	}
	return &out
}

// webSignInForCaller clears the signed-out mark on subscription models the caller signed in to on
// the web: those turns carry the web sign-in, whatever the computer's CLI says. The aggregated
// discovery may be shared, so this copies it when it changes anything.
func (s *Server) webSignInForCaller(ctx context.Context, disc *provider.AggregatedDiscovery, userID string) *provider.AggregatedDiscovery {
	if disc == nil || s.subscriptions == nil || userID == "" {
		return disc
	}
	connected := map[string]bool{}
	var out *provider.AggregatedDiscovery
	for i, m := range disc.Models {
		if !m.SignedOut {
			continue
		}
		key := provider.NormalizeProviderKey(m.RouteID)
		ok, seen := connected[key]
		if !seen {
			ok = s.subscriptions.HasConnection(ctx, userID, key)
			connected[key] = ok
		}
		if !ok {
			continue
		}
		if out == nil {
			cp := *disc
			cp.Models = append([]protocol.ModelCatalogEntry(nil), disc.Models...)
			out = &cp
		}
		out.Models[i].SignedOut, out.Models[i].Unavailable = false, false
		out.Models[i].UnavailableReason, out.Models[i].Connect = "", ""
	}
	if out == nil {
		return disc
	}
	return out
}

func (s *Server) invalidateDiscoveryCache() {
	s.discoveryMu.Lock()
	s.discoveryCache = make(map[string]cachedDiscoveryEntry)
	s.discoveryMu.Unlock()
}

// withSubscriptionCatalog lists the Claude and Codex subscription models when no paired computer
// reported its CLIs (a fresh hosted server): they run on the user's web
// sign-in when there is one, and otherwise come back disabled with a Connect action, so the
// picker is never empty.
func (s *Server) withSubscriptionCatalog(ctx context.Context, userID string, models []protocol.ModelCatalogEntry, disabled map[string]bool) []protocol.ModelCatalogEntry {
	const notConnectedCode = provider.UnavailableNotConnected
	present := map[string]bool{}
	for _, m := range models {
		if strings.HasPrefix(m.RouteID, "subscription:") {
			present[m.RouteID] = true
		}
	}
	add := func(routeID, provider, reason string, entries []protocol.ModelCatalogEntry) {
		if present[routeID] || disabled[provider] {
			return
		}
		connected := s.subscriptions != nil && s.subscriptions.HasConnection(ctx, userID, provider)
		for _, e := range entries {
			if !connected {
				e.Unavailable, e.UnavailableReason, e.Connect = true, reason, provider
				e.UnavailableCode = notConnectedCode
			}
			models = append(models, e)
		}
	}
	add("subscription:claude", "claude", "Connect your Claude subscription", provider.BuiltinClaudeModels(protocol.RouteKindSubscription, "Claude Subscription"))
	add("subscription:codex", "codex", "Connect your Codex subscription", provider.BuiltinCodexModels(protocol.RouteKindSubscription, "Codex Subscription"))
	return models
}
