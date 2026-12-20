package api

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

func (s *Server) handleDiscoverProviders(w http.ResponseWriter, r *http.Request) {
	var in struct {
		NodeID   string `json:"nodeId"`
		TargetID string `json:"targetId"`
	}
	_ = decodeJSON(r, &in)
	wsID := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)

	s.invalidateDiscoveryCache()
	if s.aggregator != nil {
		s.aggregator.InvalidateCaches()
	}

	disc := s.getOrDiscoverForCaller(r.Context(), wsID, uid, in.NodeID, in.TargetID, true)
	if disc == nil {
		writeJSON(w, http.StatusOK, []protocol.DiscoveredProvider{})
		return
	}
	if s.realtimeHub != nil {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			WorkspaceID: wsID,
			Type:        "providers.updated",
		})
		for i := range disc.Quotas {
			q := disc.Quotas[i]
			s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
				WorkspaceID: wsID,
				Type:        "quota.updated",
				TargetID:    q.TargetID,
				Provider:    q.Provider,
				Quota:       &q,
			})
		}
	}
	writeJSON(w, http.StatusOK, disc.Providers)
}

func (s *Server) handleRefreshProvider(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(chi.URLParam(r, "id"))
	if rawID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "provider id is required")
		return
	}

	var in struct {
		NodeID   string `json:"nodeId"`
		TargetID string `json:"targetId"`
	}
	_ = decodeJSON(r, &in)

	ctx := r.Context()
	wsID := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)
	principal := auth.FromContext(ctx)

	s.invalidateDiscoveryCache()
	if s.aggregator != nil {
		s.aggregator.InvalidateCaches()
	}
	if s.modelGateway != nil {
		s.modelGateway.InvalidateRoutes()
	}

	// Case 1: direct DB provider_config UUID (BYOK / custom saved endpoint).
	if s.db != nil {
		if existing, err := s.db.GetProviderConfig(ctx, rawID); err == nil && !existing.Discovered {
			if !s.canAccessProvider(principal, existing) {
				writeError(w, http.StatusNotFound, "not_found", "provider not found")
				return
			}
			if !s.canModifyProvider(principal, existing) {
				writeError(w, http.StatusForbidden, "forbidden", "only workspace admins can refresh shared providers")
				return
			}
			res := s.probeProvider(ctx, provider.ProbeProviderRequest{
				Kind:    existing.Kind,
				BaseURL: existing.BaseURL,
				WireAPI: existing.WireAPI,
				APIKey:  existing.APIKey,
				Headers: existing.Headers,
			})
			if !res.OK {
				writeJSON(w, http.StatusOK, map[string]any{
					"ok":         false,
					"providerId": existing.ID,
					"models":     []protocol.ModelCatalogEntry{},
					"modelCount": 0,
					"latencyMs":  res.LatencyMs,
					"error":      res.Error,
				})
				return
			}
			if len(res.Models) > 0 {
				updated := existing
				updated.APIKey = "" // preserve stored secret
				updated.Models = res.Models
				if saved, uErr := s.db.UpdateProviderConfig(ctx, updated, false); uErr == nil {
					existing = saved
				}
			}
			s.invalidateDiscoveryCache()
			if s.modelGateway != nil {
				s.modelGateway.InvalidateRoutes()
			}
			disc := s.getOrDiscoverForCaller(ctx, wsID, uid, in.NodeID, in.TargetID, true)
			matched := make([]protocol.ModelCatalogEntry, 0, len(res.Models))
			if disc != nil {
				for _, m := range disc.Models {
					if m.RouteID == existing.ID {
						matched = append(matched, m)
					}
				}
			}
			if len(matched) == 0 && len(res.Models) > 0 {
				for _, mid := range res.Models {
					matched = append(matched, provider.BYOKModelEntry(existing, mid))
				}
			}
			s.broadcastProvidersUpdated(wsID, existing.Scope, existing.OwnerUserID, existing.ID)
			writeJSON(w, http.StatusOK, map[string]any{
				"ok":         true,
				"providerId": existing.ID,
				"models":     matched,
				"modelCount": len(matched),
				"latencyMs":  res.LatencyMs,
			})
			return
		}
	}

	// Case 2: discovered provider (magpie, official, claude, codex, opencode, etc.).
	key := provider.NormalizeProviderKey(rawID)
	if key == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid provider id")
		return
	}

	disabled := s.disconnectedProviderKeys(ctx, wsID, uid)
	if disabled[key] {
		name, _, _, _ := provider.DiscoveredProviderMeta(key)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           false,
			"providerId":   key,
			"disconnected": true,
			"models":       []protocol.ModelCatalogEntry{},
			"modelCount":   0,
			"error":        name + " is disconnected. Reconnect it to refresh models.",
		})
		return
	}

	// When refreshing Magpie, also refresh any enabled custom DB configs with kind == "magpie".
	customMagpieIDs := make(map[string]bool)
	if key == "magpie" && s.db != nil {
		if cfgs, err := s.db.ListProviderConfigsForUser(ctx, wsID, uid); err == nil {
			for _, cfg := range cfgs {
				if cfg.Discovered || !cfg.Enabled || !strings.EqualFold(cfg.Kind, "magpie") {
					continue
				}
				customMagpieIDs[cfg.ID] = true
				if !s.canModifyProvider(principal, cfg) || strings.TrimSpace(cfg.BaseURL) == "" {
					continue
				}
				res := s.probeProvider(ctx, provider.ProbeProviderRequest{
					Kind:    cfg.Kind,
					BaseURL: cfg.BaseURL,
					WireAPI: cfg.WireAPI,
					APIKey:  cfg.APIKey,
					Headers: cfg.Headers,
				})
				if res.OK && len(res.Models) > 0 {
					updated := cfg
					updated.APIKey = ""
					updated.Models = res.Models
					_, _ = s.db.UpdateProviderConfig(ctx, updated, false)
				}
			}
		}
	}

	disc := s.getOrDiscoverForCaller(ctx, wsID, uid, in.NodeID, in.TargetID, true)
	matchedModels := make([]protocol.ModelCatalogEntry, 0)
	var matchedProvider *protocol.DiscoveredProvider
	if disc != nil {
		for i := range disc.Providers {
			if provider.NormalizeProviderKey(disc.Providers[i].ID) == key {
				dp := disc.Providers[i]
				matchedProvider = &dp
				break
			}
		}
		for _, m := range disc.Models {
			switch key {
			case "magpie":
				if m.RouteKind == protocol.RouteKindMagpie || m.RouteID == "magpie" || customMagpieIDs[m.RouteID] {
					matchedModels = append(matchedModels, m)
				}
			case provider.OfficialRouteID:
				if m.RouteKind == protocol.RouteKindOfficial || m.RouteID == provider.OfficialRouteID {
					matchedModels = append(matchedModels, m)
				}
			default:
				if provider.NormalizeProviderKey(m.RouteID) == key {
					matchedModels = append(matchedModels, m)
				}
			}
		}
		if s.realtimeHub != nil {
			s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
				WorkspaceID: wsID,
				Type:        "providers.updated",
				ProviderID:  key,
			})
			for i := range disc.Quotas {
				q := disc.Quotas[i]
				s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
					WorkspaceID: wsID,
					Type:        "quota.updated",
					TargetID:    q.TargetID,
					Provider:    q.Provider,
					Quota:       &q,
				})
			}
		}
	}

	ok := len(matchedModels) > 0 || (matchedProvider != nil && matchedProvider.Available)
	errMsg := ""
	if !ok {
		if matchedProvider != nil && matchedProvider.Details != nil {
			if v, exists := matchedProvider.Details["gatewayError"].(string); exists && v != "" {
				errMsg = v
			} else if v, exists := matchedProvider.Details["upstreamError"].(string); exists && v != "" {
				errMsg = v
			} else if st, exists := matchedProvider.Details["gatewayStatus"]; exists {
				errMsg = fmt.Sprintf("gateway returned HTTP %v", st)
			}
		}
		if errMsg == "" {
			name, _, _, _ := provider.DiscoveredProviderMeta(key)
			errMsg = name + " is not reachable"
		}
	}

	payload := map[string]any{
		"ok":         ok,
		"providerId": key,
		"models":     matchedModels,
		"modelCount": len(matchedModels),
	}
	if matchedProvider != nil {
		payload["provider"] = matchedProvider
	}
	if errMsg != "" {
		payload["error"] = errMsg
	}
	writeJSON(w, http.StatusOK, payload)
}

func (s *Server) handleDisconnectProvider(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(chi.URLParam(r, "id"))
	if rawID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "provider id is required")
		return
	}

	ctx := r.Context()
	wsID := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)
	principal := auth.FromContext(ctx)

	resultID := rawID
	broadcastScope := "personal"
	broadcastOwner := uid

	// A CLI subscription (Claude Code, Codex, OpenCode): Disconnect drops the caller's own
	// Connect; the login on the device stays found (TON-144).
	if key := subscriptionKeyForAction(ctx, s, rawID); key != "" {
		if err := s.setSubscriptionConnected(ctx, wsID, uid, key, false); err != nil {
			writeConnectError(w, err)
			return
		}
		s.afterSubscriptionConnectChange(wsID, uid, key)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":           true,
			"providerId":   key,
			"disconnected": true,
			"connected":    false,
		})
		return
	}

	handledDirect := false
	if s.db != nil {
		if existing, err := s.db.GetProviderConfig(ctx, rawID); err == nil {
			if !s.canAccessProvider(principal, existing) {
				writeError(w, http.StatusNotFound, "not_found", "provider not found")
				return
			}
			if !s.canModifyProvider(principal, existing) {
				writeError(w, http.StatusForbidden, "forbidden", "only workspace admins can disconnect shared providers")
				return
			}
			updated := existing
			updated.APIKey = ""
			updated.Enabled = false
			if _, uErr := s.db.UpdateProviderConfig(ctx, updated, false); uErr != nil {
				handleDBError(w, uErr, "provider not found")
				return
			}
			if !existing.Discovered && strings.EqualFold(existing.Kind, "magpie") {
				_ = s.setDiscoveredProviderDisconnected(ctx, wsID, uid, "magpie", true)
			}
			resultID = existing.ID
			broadcastScope = existing.Scope
			broadcastOwner = existing.OwnerUserID
			handledDirect = true
		}
	}

	if !handledDirect {
		key := provider.NormalizeProviderKey(rawID)
		if key == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "invalid provider id")
			return
		}
		if err := s.setDiscoveredProviderDisconnected(ctx, wsID, uid, key, true); err != nil {
			handleDBError(w, err, "failed to disconnect provider")
			return
		}
		// When disconnecting Magpie, also disable any enabled custom saved Magpie configs owned by caller.
		if key == "magpie" && s.db != nil {
			if cfgs, err := s.db.ListProviderConfigsForUser(ctx, wsID, uid); err == nil {
				for _, cfg := range cfgs {
					if cfg.Discovered || !cfg.Enabled || !strings.EqualFold(cfg.Kind, "magpie") {
						continue
					}
					if !s.canModifyProvider(principal, cfg) {
						continue
					}
					updated := cfg
					updated.APIKey = ""
					updated.Enabled = false
					_, _ = s.db.UpdateProviderConfig(ctx, updated, false)
				}
			}
		}
		resultID = key
	}

	s.invalidateDiscoveryCache()
	if s.aggregator != nil {
		s.aggregator.InvalidateCaches()
	}
	if s.modelGateway != nil {
		s.modelGateway.InvalidateRoutes()
	}
	s.broadcastProvidersUpdated(wsID, broadcastScope, broadcastOwner, resultID)

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"providerId":   resultID,
		"disconnected": true,
	})
}

func (s *Server) handleReconnectProvider(w http.ResponseWriter, r *http.Request) {
	rawID := strings.TrimSpace(chi.URLParam(r, "id"))
	if rawID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "provider id is required")
		return
	}

	ctx := r.Context()
	wsID := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)
	principal := auth.FromContext(ctx)

	resultID := rawID
	targetKey := provider.NormalizeProviderKey(rawID)
	broadcastScope := "personal"
	broadcastOwner := uid
	connectedSub := false

	// Connect a CLI subscription found on a device: personal to the caller (TON-144).
	if key := subscriptionKeyForAction(ctx, s, rawID); key != "" {
		if err := s.setSubscriptionConnected(ctx, wsID, uid, key, true); err != nil {
			writeConnectError(w, err)
			return
		}
		targetKey, resultID, connectedSub = key, key, true
	}

	handledDirect := connectedSub
	if s.db != nil && !connectedSub {
		if existing, err := s.db.GetProviderConfig(ctx, rawID); err == nil {
			if !s.canAccessProvider(principal, existing) {
				writeError(w, http.StatusNotFound, "not_found", "provider not found")
				return
			}
			if !s.canModifyProvider(principal, existing) {
				writeError(w, http.StatusForbidden, "forbidden", "only workspace admins can reconnect shared providers")
				return
			}
			if existing.Discovered {
				targetKey = provider.NormalizeProviderKey(existing.Kind)
				_ = s.db.DeleteProviderConfig(ctx, existing.ID)
				_ = s.setDiscoveredProviderDisconnected(ctx, wsID, uid, targetKey, false)
				resultID = targetKey
			} else {
				updated := existing
				updated.APIKey = ""
				updated.Enabled = true
				if _, uErr := s.db.UpdateProviderConfig(ctx, updated, false); uErr != nil {
					handleDBError(w, uErr, "provider not found")
					return
				}
				if strings.EqualFold(existing.Kind, "magpie") {
					targetKey = "magpie"
					_ = s.setDiscoveredProviderDisconnected(ctx, wsID, uid, "magpie", false)
				}
				resultID = existing.ID
			}
			broadcastScope = existing.Scope
			broadcastOwner = existing.OwnerUserID
			handledDirect = true
		}
	}

	if !handledDirect {
		if targetKey == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "invalid provider id")
			return
		}
		if err := s.setDiscoveredProviderDisconnected(ctx, wsID, uid, targetKey, false); err != nil {
			handleDBError(w, err, "failed to reconnect provider")
			return
		}
		if targetKey == "magpie" && s.db != nil {
			if cfgs, err := s.db.ListProviderConfigsForUser(ctx, wsID, uid); err == nil {
				for _, cfg := range cfgs {
					if cfg.Discovered || cfg.Enabled || !strings.EqualFold(cfg.Kind, "magpie") {
						continue
					}
					if !s.canModifyProvider(principal, cfg) {
						continue
					}
					updated := cfg
					updated.APIKey = ""
					updated.Enabled = true
					_, _ = s.db.UpdateProviderConfig(ctx, updated, false)
				}
			}
		}
		resultID = targetKey
	}

	s.invalidateDiscoveryCache()
	if s.aggregator != nil {
		s.aggregator.InvalidateCaches()
	}
	if s.modelGateway != nil {
		s.modelGateway.InvalidateRoutes()
	}

	disc := s.getOrDiscoverForCaller(ctx, wsID, uid, "", "", true)
	providers := []protocol.DiscoveredProvider{}
	matchedModels := []protocol.ModelCatalogEntry{}
	if disc != nil {
		providers = disc.Providers
		for _, m := range disc.Models {
			switch targetKey {
			case "magpie":
				if m.RouteKind == protocol.RouteKindMagpie || m.RouteID == "magpie" {
					matchedModels = append(matchedModels, m)
				}
			case provider.OfficialRouteID:
				if m.RouteKind == protocol.RouteKindOfficial || m.RouteID == provider.OfficialRouteID {
					matchedModels = append(matchedModels, m)
				}
			default:
				if m.RouteID == resultID || provider.NormalizeProviderKey(m.RouteID) == targetKey {
					matchedModels = append(matchedModels, m)
				}
			}
		}
		if s.realtimeHub != nil {
			for i := range disc.Quotas {
				q := disc.Quotas[i]
				s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
					WorkspaceID: wsID,
					Type:        "quota.updated",
					TargetID:    q.TargetID,
					Provider:    q.Provider,
					Quota:       &q,
				})
			}
		}
	}

	s.broadcastProvidersUpdated(wsID, broadcastScope, broadcastOwner, resultID)

	payload := map[string]any{
		"ok":           true,
		"providerId":   resultID,
		"disconnected": false,
		"providers":    providers,
		"models":       matchedModels,
		"modelCount":   len(matchedModels),
	}
	if connectedSub {
		payload["connected"] = true
	}
	writeJSON(w, http.StatusOK, payload)
}
