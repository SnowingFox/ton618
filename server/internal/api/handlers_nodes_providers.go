package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

func (s *Server) mergedNodes(ctx context.Context) []protocol.NodeInfo {
	liveByID := make(map[string]protocol.NodeInfo)
	if s.nodeHub != nil {
		for _, n := range s.nodeHub.ListNodes() {
			liveByID[n.ID] = n
		}
	}

	dbNodes, err := s.db.ListNodes(ctx, s.workspaceID)
	if err != nil {
		out := make([]protocol.NodeInfo, 0, len(liveByID))
		for _, n := range liveByID {
			out = append(out, n)
		}
		return out
	}

	seen := make(map[string]bool, len(dbNodes))
	out := make([]protocol.NodeInfo, 0, len(dbNodes)+len(liveByID))
	for _, n := range dbNodes {
		seen[n.ID] = true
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
		if !seen[id] {
			out = append(out, live)
		}
	}
	return out
}

func (s *Server) handleListNodes(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.mergedNodes(r.Context()))
}

func (s *Server) handleListProviders(w http.ResponseWriter, r *http.Request) {
	items, err := s.db.ListProviderConfigs(r.Context(), s.workspaceID)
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
	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	rk := in.RouteKind
	if rk == "" {
		rk = protocol.RouteKindBYOK
	}

	created, err := s.db.CreateProviderConfig(r.Context(), protocol.ProviderConfig{
		WorkspaceID: s.workspaceID,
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
	if s.realtimeHub != nil {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type:       "providers.updated",
			ProviderID: created.ID,
		})
	}
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleUpdateProvider(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	existing, err := s.db.GetProviderConfig(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "provider not found")
		return
	}

	var in struct {
		Name        *string                  `json:"name"`
		Kind        *string                  `json:"kind"`
		RouteKind   *protocol.ModelRouteKind `json:"routeKind"`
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
	// Clear in-memory key unless a new key is explicitly supplied, so DB preserves existing secret.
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
		updated.Headers = *in.Headers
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
	if s.realtimeHub != nil {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type:       "providers.updated",
			ProviderID: saved.ID,
		})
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
		if err != nil {
			handleDBError(w, err, "provider not found")
			return
		}
		if strings.TrimSpace(in.APIKey) == "" {
			in.APIKey = existing.APIKey
		}
		if strings.TrimSpace(in.BaseURL) == "" {
			in.BaseURL = existing.BaseURL
		}
		if strings.TrimSpace(in.WireAPI) == "" {
			in.WireAPI = existing.WireAPI
		}
		if strings.TrimSpace(in.Kind) == "" {
			in.Kind = existing.Kind
		}
		if in.Headers == nil && len(existing.Headers) > 0 {
			in.Headers = existing.Headers
		}
	}

	res := provider.ProbeProvider(r.Context(), in)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleDeleteProvider(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	if err := s.db.DeleteProviderConfig(r.Context(), id); err != nil {
		handleDBError(w, err, "provider not found")
		return
	}
	s.invalidateDiscoveryCache()
	if s.realtimeHub != nil {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type:       "providers.updated",
			ProviderID: id,
		})
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDiscoverProviders(w http.ResponseWriter, r *http.Request) {
	var in struct {
		NodeID   string `json:"nodeId"`
		TargetID string `json:"targetId"`
	}
	_ = decodeJSON(r, &in)

	disc := s.getOrDiscover(r.Context(), in.NodeID, in.TargetID, true)
	if disc == nil {
		writeJSON(w, http.StatusOK, []protocol.DiscoveredProvider{})
		return
	}
	if s.realtimeHub != nil {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type: "providers.updated",
		})
		for i := range disc.Quotas {
			q := disc.Quotas[i]
			s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
				Type:     "quota.updated",
				TargetID: q.TargetID,
				Provider: q.Provider,
				Quota:    &q,
			})
		}
	}
	writeJSON(w, http.StatusOK, disc.Providers)
}

func (s *Server) handleListModels(w http.ResponseWriter, r *http.Request) {
	disc := s.getOrDiscover(r.Context(), "", "", false)
	if disc == nil || disc.Models == nil {
		writeJSON(w, http.StatusOK, []protocol.ModelCatalogEntry{})
		return
	}
	writeJSON(w, http.StatusOK, disc.Models)
}

func (s *Server) handleListQuotas(w http.ResponseWriter, r *http.Request) {
	quotas, err := s.db.ListQuotas(r.Context(), s.workspaceID)
	if err != nil {
		handleDBError(w, err, "failed to list quotas")
		return
	}
	if len(quotas) == 0 {
		if disc := s.getOrDiscover(r.Context(), "", "", false); disc != nil && len(disc.Quotas) > 0 {
			quotas = disc.Quotas
		}
	}
	writeJSON(w, http.StatusOK, quotas)
}

func (s *Server) handleProbeQuotas(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TargetID string `json:"targetId"`
	}
	_ = decodeJSON(r, &in)

	nodeID := ""
	targetID := strings.TrimSpace(in.TargetID)
	if targetID != "" {
		if tgt, err := s.db.GetTarget(r.Context(), targetID); err == nil {
			nodeID = tgt.NodeID
		}
	} else {
		targetID = db.DefaultLocalTargetID
	}

	disc := s.getOrDiscover(r.Context(), nodeID, targetID, true)
	if disc != nil && s.realtimeHub != nil {
		for i := range disc.Quotas {
			q := disc.Quotas[i]
			s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
				Type:     "quota.updated",
				TargetID: q.TargetID,
				Provider: q.Provider,
				Quota:    &q,
			})
		}
	}

	quotas, err := s.db.ListQuotas(r.Context(), s.workspaceID)
	if err != nil {
		if disc != nil {
			writeJSON(w, http.StatusOK, disc.Quotas)
			return
		}
		handleDBError(w, err, "failed to list quotas")
		return
	}
	writeJSON(w, http.StatusOK, quotas)
}
