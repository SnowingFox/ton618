package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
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
		return []protocol.NodeInfo{}
	}
	out := make([]protocol.NodeInfo, 0, len(dbNodes))
	for _, n := range dbNodes {
		if !s.canAccessNode(ctx, p, n) {
			continue
		}
		if n.Kind == "ssh" {
			out = append(out, s.sshNodeStatus(ctx, n))
			continue
		}
		live, online := liveByID[n.ID]
		out = append(out, s.withKeepAwake(p, nodeWithStatus(n, live, online)))
	}
	// Never use an unpersisted daemon's self-reported kind, owner or access.
	return out
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.mergedNodesForRequest(r))
}

func nodeWithStatus(n, live protocol.NodeInfo, online bool) protocol.NodeInfo {
	n.Status = protocol.NodeStatusOffline
	if online {
		n.Status = protocol.NodeStatusOnline
		n.LastSeenAt = live.LastSeenAt
		if len(live.Capabilities) > 0 {
			n.Capabilities = live.Capabilities
		}
	}
	return n
}

func (s *Server) handleGetNode(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	n, err := s.db.GetNode(ctx, chi.URLParam(r, "nodeId"))
	if err != nil || n.Kind == "cloud" || n.Kind == "sandbox" || !s.canAccessNode(ctx, auth.FromContext(ctx), n) {
		writeError(w, http.StatusNotFound, "not_found", "node not found")
		return
	}
	if n.Kind == "ssh" {
		writeJSON(w, http.StatusOK, s.sshNodeStatus(ctx, n))
		return
	}
	writeJSON(w, http.StatusOK, s.withKeepAwake(auth.FromContext(ctx), s.liveNode(n)))
}

// liveNode is a stored node with what its connection says now.
func (s *Server) liveNode(n protocol.NodeInfo) protocol.NodeInfo {
	var live protocol.NodeInfo
	online := false
	if s.nodeHub != nil {
		if rt, ok := s.nodeHub.GetNode(n.ID); ok {
			live = rt.Info()
			online = live.Status == protocol.NodeStatusOnline
		}
	}
	return nodeWithStatus(n, live, online)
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
