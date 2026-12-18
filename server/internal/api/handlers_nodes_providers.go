package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

func (s *Server) mergedNodes(ctx context.Context) []protocol.NodeInfo {
	return s.mergedNodesForScope(ctx, auth.FromContext(ctx))
}

func (s *Server) mergedNodesForRequest(r *http.Request) []protocol.NodeInfo {
	return s.mergedNodesForScope(r.Context(), auth.FromContext(r.Context()))
}

func (s *Server) mergedNodesForScope(ctx context.Context, p auth.Principal) []protocol.NodeInfo {
	wsID := p.WorkspaceID
	if wsID == "" && s.cfg.AuthMode != "jwt" {
		wsID = s.workspaceID
	}
	liveByID := make(map[string]protocol.NodeInfo)
	if s.nodeHub != nil {
		for _, n := range s.nodeHub.ListNodes() {
			liveByID[n.ID] = n
		}
	}

	dbNodes, err := s.db.ListNodes(ctx, wsID)
	if err != nil {
		out := make([]protocol.NodeInfo, 0, len(liveByID))
		for _, n := range liveByID {
			if n.Kind != "sandbox" && s.canAccessNode(p, n) {
				out = append(out, n)
			}
		}
		return out
	}

	seen := make(map[string]bool, len(dbNodes))
	out := make([]protocol.NodeInfo, 0, len(dbNodes))
	for _, n := range dbNodes {
		seen[n.ID] = true
		if !s.canAccessNode(p, n) {
			continue
		}
		if live, ok := liveByID[n.ID]; ok {
			n.Status = protocol.NodeStatusOnline
			n.LastSeenAt = live.LastSeenAt
			if len(live.Capabilities) > 0 {
				n.Capabilities = live.Capabilities
			}
		} else {
			n.Status = protocol.NodeStatusOffline
		}
		out = append(out, n)
	}
	for id, live := range liveByID {
		if live.Kind == "sandbox" {
			continue // cloud sandboxes are not devices (TON-203)
		}
		if !seen[id] && live.WorkspaceID == wsID && s.canAccessNode(p, live) {
			out = append(out, live)
		}
	}
	return out
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.mergedNodesForRequest(r))
}

func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeJSON(w, http.StatusOK, []protocol.ProviderConfig{})
		return
	}
	items, err := s.db.ListProviderConfigsForUser(r.Context(), s.callerWorkspaceID(r), s.callerUserID(r))
	if err != nil {
		handleDBError(w, err, "providers not found")
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateProvider(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name      string                  `json:"name"`
		Kind      string                  `json:"kind"`
		RouteKind protocol.ModelRouteKind `json:"routeKind"`
		Scope     string                  `json:"scope"` // "personal" | "workspace"
		BaseURL   string                  `json:"baseUrl"`
		WireAPI   string                  `json:"wireApi"`
		APIKey    string                  `json:"apiKey"`
		Headers   map[string]string       `json:"headers"`
		Models    []string                `json:"models"`
		Enabled   *bool                   `json:"enabled"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Name) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "name is required")
		return
	}
	if strings.TrimSpace(in.Kind) == "" {
		in.Kind = "custom"
	}
	if protocol.HasMaskedSecret(in.Headers) {
		writeError(w, http.StatusBadRequest, "validation_error", "header values are hidden once saved; type each value again")
		return
	}
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	rk := in.RouteKind
	if rk == "" {
		rk = protocol.RouteKindBYOK
	}
	wsID := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)
	p := auth.FromContext(r.Context())
	scope := "workspace"
	ownerID := ""
	if strings.EqualFold(strings.TrimSpace(in.Scope), "personal") {
		scope = "personal"
		ownerID = uid
	} else if p.Kind == auth.PrincipalUser && !p.Role.AtLeast(auth.RoleAdmin) {
		scope = "personal"
		ownerID = uid
	}

	created, err := s.db.CreateProviderConfig(r.Context(), protocol.ProviderConfig{
		WorkspaceID: wsID,
		OwnerUserID: ownerID,
		Scope:       scope,
		Name:        strings.TrimSpace(in.Name),
		Kind:        strings.TrimSpace(in.Kind),
		RouteKind:   rk,
		BaseURL:     strings.TrimSpace(in.BaseURL),
		WireAPI:     strings.TrimSpace(in.WireAPI),
		APIKey:      strings.TrimSpace(in.APIKey),
		Headers:     in.Headers,
		Models:      in.Models,
		Enabled:     enabled,
	})
	if err != nil {
		handleDBError(w, err, "failed to create provider")
		return
	}

	s.invalidateDiscoveryCache()
	if s.modelGateway != nil {
		s.modelGateway.InvalidateRoutes()
	}
	if s.realtimeHub != nil {
		ev := protocol.WorkspaceEvent{
			WorkspaceID: wsID,
			Type:        "providers.updated",
			ProviderID:  created.ID,
		}
		if scope == "personal" {
			ev.OnlyUserID = ownerID
		}
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateProvider(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	existing, err := s.db.GetProviderConfig(r.Context(), id)
	if err != nil || !s.canAccessProvider(auth.FromContext(r.Context()), existing) {
		writeError(w, http.StatusNotFound, "not_found", "provider not found")
		return
	}
	if !s.canModifyProvider(auth.FromContext(r.Context()), existing) {
		writeError(w, http.StatusForbidden, "forbidden", "only workspace admins can edit shared providers")
		return
	}

	var in struct {
		Name        *string                  `json:"name"`
		Kind        *string                  `json:"kind"`
		RouteKind   *protocol.ModelRouteKind `json:"routeKind"`
		Scope       *string                  `json:"scope"`
		BaseURL     *string                  `json:"baseUrl"`
		WireAPI     *string                  `json:"wireApi"`
		APIKey      *string                  `json:"apiKey"`
		ClearAPIKey bool                     `json:"clearApiKey"`
		Headers     *map[string]string       `json:"headers"`
		Models      *[]string                `json:"models"`
		Enabled     *bool                    `json:"enabled"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	updated := existing
	updated.APIKey = ""

	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "name cannot be empty")
			return
		}
		updated.Name = name
	}
	if in.Kind != nil {
		kind := strings.TrimSpace(*in.Kind)
		if kind != "" {
			updated.Kind = kind
		}
	}
	if in.RouteKind != nil && *in.RouteKind != "" {
		updated.RouteKind = *in.RouteKind
	}
	if in.Scope != nil && (*in.Scope == "personal" || *in.Scope == "workspace") {
		// TON-126: sharing a personal connection puts it in every member's model routes, so only
		// admins move one to the workspace (canModifyProvider already gates workspace rows).
		if *in.Scope != existing.Scope && *in.Scope == "workspace" && !s.requireWorkspaceConfigAdmin(w, r) {
			return
		}
		// A shared connection has no owner: turning it personal would leave a personal row every
		// member could edit (canModifyProvider) yet nobody owns. Remove it instead.
		if *in.Scope == "personal" && existing.Scope != "personal" {
			writeError(w, http.StatusBadRequest, "validation_error", "a shared connection can't become personal; remove it or add your own")
			return
		}
		updated.Scope = *in.Scope
	}
	if in.BaseURL != nil {
		updated.BaseURL = strings.TrimSpace(*in.BaseURL)
	}
	if in.WireAPI != nil {
		updated.WireAPI = strings.TrimSpace(*in.WireAPI)
	}
	if in.APIKey != nil {
		updated.APIKey = strings.TrimSpace(*in.APIKey)
	}
	if in.Headers != nil {
		// Clients only see masked header values; a masked value keeps the stored one.
		merged, mErr := protocol.MergeSecretMap(existing.Headers, *in.Headers)
		if mErr != nil {
			writeError(w, http.StatusBadRequest, "validation_error", mErr.Error())
			return
		}
		updated.Headers = merged
	}
	// TON-20: saved credentials only go to the origin they were saved for. Moving a provider
	// to another host needs its key and secret headers typed again.
	if existing.BaseURL != "" && !protocol.SameOrigin(existing.BaseURL, updated.BaseURL) {
		keptKey := existing.HasAPIKey && updated.APIKey == "" && !in.ClearAPIKey
		if keptKey || keptStoredHeader(existing.Headers, updated.Headers) {
			writeError(w, http.StatusBadRequest, "credentials_required",
				"the endpoint moved to a different host; enter the API key and secret header values again (or clear them)")
			return
		}
	}
	if in.Models != nil {
		updated.Models = *in.Models
	}
	if in.Enabled != nil {
		updated.Enabled = *in.Enabled
	}

	saved, err := s.db.UpdateProviderConfig(r.Context(), updated, in.ClearAPIKey)
	if err != nil {
		handleDBError(w, err, "provider not found")
		return
	}

	s.invalidateDiscoveryCache()
	if s.modelGateway != nil {
		s.modelGateway.InvalidateRoutes()
	}
	if s.realtimeHub != nil {
		ev := protocol.WorkspaceEvent{
			WorkspaceID: saved.WorkspaceID,
			Type:        "providers.updated",
			ProviderID:  saved.ID,
		}
		if saved.Scope == "personal" {
			ev.OnlyUserID = saved.OwnerUserID
		}
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleProbeProvider(w http.ResponseWriter, r *http.Request) {
	var in provider.ProbeProviderRequest
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	if pid := strings.TrimSpace(in.ProviderID); pid != "" && s.db != nil {
		existing, err := s.db.GetProviderConfig(r.Context(), pid)
		p := auth.FromContext(r.Context())
		if err != nil || !s.canAccessProvider(p, existing) {
			writeError(w, http.StatusNotFound, "not_found", "provider not found")
			return
		}
		// TON-20: stored credentials only ever go to the origin they were saved for. A member
		// may check a shared provider as saved (the row's "Check connection"); changing any
		// of its details in the check needs edit rights.
		asSaved := strings.TrimSpace(in.BaseURL) == "" && in.Headers == nil && strings.TrimSpace(in.APIKey) == "" &&
			!in.ClearAPIKey && strings.TrimSpace(in.WireAPI) == "" && strings.TrimSpace(in.Kind) == ""
		if !asSaved && !s.canModifyProvider(p, existing) {
			writeError(w, http.StatusForbidden, "forbidden", "only workspace admins can change a shared provider's details")
			return
		}
		if strings.TrimSpace(in.BaseURL) == "" {
			in.BaseURL = existing.BaseURL
		}
		sameOrigin := protocol.SameOrigin(existing.BaseURL, in.BaseURL)
		headers, mErr := protocol.MergeSecretMap(existing.Headers, in.Headers)
		if mErr != nil {
			writeJSON(w, http.StatusOK, provider.ProbeProviderResult{Models: []string{}, Error: mErr.Error()})
			return
		}
		if in.Headers == nil {
			headers = existing.Headers
		}
		usesStoredKey := strings.TrimSpace(in.APIKey) == "" && existing.HasAPIKey && !in.ClearAPIKey
		if !sameOrigin && (usesStoredKey || keptStoredHeader(existing.Headers, headers)) {
			writeJSON(w, http.StatusOK, provider.ProbeProviderResult{
				Models: []string{},
				Error:  "This URL is on a different host than the saved one. Enter the API key and secret header values again to check it.",
			})
			return
		}
		if usesStoredKey {
			in.APIKey = existing.APIKey
		}
		in.Headers = headers
		if strings.TrimSpace(in.WireAPI) == "" {
			in.WireAPI = existing.WireAPI
		}
		if strings.TrimSpace(in.Kind) == "" {
			in.Kind = existing.Kind
		}
	} else if protocol.HasMaskedSecret(in.Headers) {
		writeJSON(w, http.StatusOK, provider.ProbeProviderResult{Models: []string{}, Error: "Header values are hidden once saved; type them again to check."})
		return
	}

	res := s.probeProvider(r.Context(), in)
	writeJSON(w, http.StatusOK, res)
}

// probeProvider runs a provider check. Multi-tenant (jwt) servers only reach public
// addresses: a member must not be able to aim it at the server's own network (TON-20).
func (s *Server) probeProvider(ctx context.Context, req provider.ProbeProviderRequest) provider.ProbeProviderResult {
	opts := provider.ProbeOptions{}
	if s.cfg.AuthMode == "jwt" {
		opts.Transport = s.publicTransport()
	}
	return provider.ProbeProviderWith(ctx, req, opts)
}

// keptStoredHeader reports whether next carries any stored header value unchanged.
func keptStoredHeader(stored, next map[string]string) bool {
	for k, v := range next {
		if prev, ok := stored[k]; ok && prev != "" && prev == v {
			return true
		}
	}
	return false
}

func (s *Server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	existing, err := s.db.GetProviderConfig(r.Context(), id)
	if err != nil || !s.canAccessProvider(auth.FromContext(r.Context()), existing) {
		writeError(w, http.StatusNotFound, "not_found", "provider not found")
		return
	}
	if !s.canModifyProvider(auth.FromContext(r.Context()), existing) {
		writeError(w, http.StatusForbidden, "forbidden", "only workspace admins can delete shared providers")
		return
	}
	if err := s.db.DeleteProviderConfig(r.Context(), id); err != nil {
		handleDBError(w, err, "provider not found")
		return
	}
	s.invalidateDiscoveryCache()
	if s.modelGateway != nil {
		s.modelGateway.InvalidateRoutes()
	}
	if s.realtimeHub != nil {
		ev := protocol.WorkspaceEvent{
			WorkspaceID: existing.WorkspaceID,
			Type:        "providers.updated",
			ProviderID:  id,
		}
		if existing.Scope == "personal" {
			ev.OnlyUserID = existing.OwnerUserID
		}
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
	w.WriteHeader(http.StatusNoContent)
}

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

// subscriptionKeyForAction returns the CLI subscription a connect/disconnect id names ("claude",
// "codex", "opencode", "subscription:codex", or the caller's own connection row), else "".
func subscriptionKeyForAction(ctx context.Context, s *Server, rawID string) string {
	if key := provider.NormalizeProviderKey(rawID); cliSubscriptionKey(key) {
		return key
	}
	if s.db != nil && strings.HasPrefix(rawID, "discovered:") {
		if cfg, err := s.db.GetProviderConfig(ctx, rawID); err == nil && cfg.Discovered {
			if key := provider.NormalizeProviderKey(cfg.Kind); cliSubscriptionKey(key) {
				return key
			}
		}
	}
	return ""
}

func writeConnectError(w http.ResponseWriter, err error) {
	if errors.Is(err, errNoUserForConnect) {
		writeError(w, http.StatusBadRequest, "validation_error", "Sign in to connect a subscription.")
		return
	}
	handleDBError(w, err, "failed to update the connection")
}

// afterSubscriptionConnectChange drops cached catalogs and tells the caller's clients.
func (s *Server) afterSubscriptionConnectChange(workspaceID, userID, key string) {
	s.invalidateDiscoveryCache()
	if s.aggregator != nil {
		s.aggregator.InvalidateCaches()
	}
	if s.modelGateway != nil {
		s.modelGateway.InvalidateRoutes()
	}
	s.broadcastProvidersUpdated(workspaceID, "personal", userID, key)
}

func (s *Server) broadcastProvidersUpdated(workspaceID, scope, ownerUserID, providerID string) {
	if s.realtimeHub == nil {
		return
	}
	ev := protocol.WorkspaceEvent{
		WorkspaceID: workspaceID,
		Type:        "providers.updated",
		ProviderID:  providerID,
	}
	if scope == "personal" && ownerUserID != "" {
		ev.OnlyUserID = ownerUserID
	}
	s.realtimeHub.BroadcastWorkspaceEvent(ev)
}

func discoveredStateConfigID(workspaceID, userID, key string) string {
	norm := provider.NormalizeProviderKey(key)
	if userID != "" {
		return fmt.Sprintf("discovered:%s:%s:%s", workspaceID, userID, norm)
	}
	return fmt.Sprintf("discovered:%s::%s", workspaceID, norm)
}

func isDiscoveredRouteID(routeID string) bool {
	r := strings.ToLower(strings.TrimSpace(routeID))
	switch {
	case r == "magpie", r == "claude", r == "codex", r == "opencode":
		return true
	case strings.HasPrefix(r, "subscription:"), strings.HasPrefix(r, "discovered:"):
		return true
	default:
		return false
	}
}

func (s *Server) disconnectedProviderKeys(ctx context.Context, workspaceID, userID string) map[string]bool {
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	if userID == "" && s.cfg.AuthMode != "jwt" {
		userID = s.userID
	}
	disabled := make(map[string]bool)
	if s.db != nil {
		if cfgs, err := s.db.ListProviderConfigsForUser(ctx, workspaceID, userID); err == nil {
			for _, cfg := range cfgs {
				if cfg.Discovered && !cfg.Enabled {
					// CLI subscriptions are found or connected, never "disconnected" (TON-144):
					// an old opt-out row for one must not hide what was found.
					if key := provider.NormalizeProviderKey(cfg.Kind); key != "" && !cliSubscriptionKey(key) {
						disabled[key] = true
					}
				}
			}
		}
		return disabled
	}
	s.disconnectedMu.RLock()
	prefix := workspaceID + "|" + userID + "|"
	for k, v := range s.disconnectedProviders {
		if v && strings.HasPrefix(k, prefix) {
			rest := strings.TrimPrefix(k, prefix)
			if strings.Contains(rest, "|") {
				continue // "connected|<key>": an explicit Connect, not an opt-out
			}
			if key := provider.NormalizeProviderKey(rest); key != "" && !cliSubscriptionKey(key) {
				disabled[key] = true
			}
		}
	}
	s.disconnectedMu.RUnlock()
	return disabled
}

func (s *Server) setDiscoveredProviderDisconnected(ctx context.Context, workspaceID, userID, key string, disconnected bool) error {
	norm := provider.NormalizeProviderKey(key)
	if norm == "" {
		return nil
	}
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	if userID == "" && s.cfg.AuthMode != "jwt" {
		userID = s.userID
	}

	if s.db == nil {
		memKey := workspaceID + "|" + userID + "|" + norm
		s.disconnectedMu.Lock()
		if s.disconnectedProviders == nil {
			s.disconnectedProviders = make(map[string]bool)
		}
		if disconnected {
			s.disconnectedProviders[memKey] = true
		} else {
			delete(s.disconnectedProviders, memKey)
		}
		s.disconnectedMu.Unlock()
		return nil
	}

	stateID := discoveredStateConfigID(workspaceID, userID, norm)
	if !disconnected {
		if err := s.db.DeleteProviderConfig(ctx, stateID); err != nil && !errors.Is(err, db.ErrNotFound) {
			return err
		}
		if userID != "" {
			if err := s.db.DeleteProviderConfig(ctx, discoveredStateConfigID(workspaceID, "", norm)); err != nil && !errors.Is(err, db.ErrNotFound) {
				return err
			}
		}
		return nil
	}

	existing, err := s.db.GetProviderConfig(ctx, stateID)
	if err == nil {
		existing.APIKey = ""
		existing.Enabled = false
		existing.Discovered = true
		_, uErr := s.db.UpdateProviderConfig(ctx, existing, false)
		return uErr
	}
	if !errors.Is(err, db.ErrNotFound) {
		return err
	}

	name, _, rk, _ := provider.DiscoveredProviderMeta(norm)
	scope := "workspace"
	ownerID := ""
	if userID != "" {
		scope = "personal"
		ownerID = userID
	}
	_, cErr := s.db.CreateProviderConfig(ctx, protocol.ProviderConfig{
		ID:          stateID,
		WorkspaceID: workspaceID,
		OwnerUserID: ownerID,
		Scope:       scope,
		Name:        name,
		Kind:        norm,
		RouteKind:   rk,
		Enabled:     false,
		Discovered:  true,
	})
	return cErr
}

func (s *Server) filterQuotasForCaller(ctx context.Context, workspaceID, userID string, quotas []protocol.QuotaStatus) []protocol.QuotaStatus {
	if len(quotas) == 0 {
		return []protocol.QuotaStatus{}
	}
	connected := s.connectedSubscriptionKeys(ctx, workspaceID, userID)
	disabled := s.disconnectedProviderKeys(ctx, workspaceID, userID)
	if len(disabled) == 0 {
		return markQuotaConnections(quotas, connected)
	}
	out := make([]protocol.QuotaStatus, 0, len(quotas))
	for _, q := range quotas {
		if q.Source == protocol.QuotaSourceMagpie && disabled["magpie"] {
			continue
		}
		if disabled[provider.NormalizeProviderKey(q.Provider)] {
			continue
		}
		out = append(out, q)
	}
	return markQuotaConnections(out, connected)
}

func (s *Server) handleListModels(w http.ResponseWriter, r *http.Request) {
	disc := s.getOrDiscoverForCaller(r.Context(), s.callerWorkspaceID(r), s.callerUserID(r), "", "", false)
	if disc == nil || disc.Models == nil {
		writeJSON(w, http.StatusOK, []protocol.ModelCatalogEntry{})
		return
	}
	writeJSON(w, http.StatusOK, disc.Models)
}

func (s *Server) handleListQuotas(w http.ResponseWriter, r *http.Request) {
	wsID := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)
	var quotas []protocol.QuotaStatus
	if s.db != nil {
		var err error
		quotas, err = s.db.ListQuotas(r.Context(), wsID)
		if err != nil {
			handleDBError(w, err, "failed to list quotas")
			return
		}
	}
	quotas = s.filterQuotasForCaller(r.Context(), wsID, uid, quotas)
	if len(quotas) == 0 {
		if disc := s.getOrDiscoverForCaller(r.Context(), wsID, uid, "", "", false); disc != nil && len(disc.Quotas) > 0 {
			quotas = s.filterQuotasForCaller(r.Context(), wsID, uid, disc.Quotas)
		}
	}
	writeJSON(w, http.StatusOK, quotas)
}

func (s *Server) handleProbeQuotas(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TargetID string `json:"targetId"`
	}
	_ = decodeJSON(r, &in)
	wsID := s.callerWorkspaceID(r)
	uid := s.callerUserID(r)

	nodeID := ""
	targetID := strings.TrimSpace(in.TargetID)
	if targetID != "" && s.db != nil {
		if tgt, err := s.db.GetTarget(r.Context(), targetID); err == nil && tgt.WorkspaceID == wsID {
			nodeID = tgt.NodeID
		}
	} else {
		targetID = db.DefaultLocalTargetID
	}

	s.invalidateDiscoveryCache()
	if s.aggregator != nil {
		s.aggregator.InvalidateCaches()
	}

	disc := s.getOrDiscoverForCaller(r.Context(), wsID, uid, nodeID, targetID, true)
	if disc != nil && s.realtimeHub != nil {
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

	if s.db == nil {
		if disc != nil {
			writeJSON(w, http.StatusOK, s.filterQuotasForCaller(r.Context(), wsID, uid, disc.Quotas))
			return
		}
		writeJSON(w, http.StatusOK, []protocol.QuotaStatus{})
		return
	}

	quotas, err := s.db.ListQuotas(r.Context(), wsID)
	if err != nil {
		if disc != nil {
			writeJSON(w, http.StatusOK, s.filterQuotasForCaller(r.Context(), wsID, uid, disc.Quotas))
			return
		}
		handleDBError(w, err, "failed to list quotas")
		return
	}
	writeJSON(w, http.StatusOK, s.filterQuotasForCaller(r.Context(), wsID, uid, quotas))
}
