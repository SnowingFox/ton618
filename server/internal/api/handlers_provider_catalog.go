package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// subscriptionKeyForAction returns the CLI subscription a connect/disconnect id names ("claude",
// "codex", "opencode", "subscription:codex", or the caller's own connection row), else "".
func subscriptionKeyForAction(ctx context.Context, s *Server, rawID string) string {
	if key := provider.NormalizeProviderKey(rawID); cliSubscriptionKey(key) {
		return key
	}
	if s.db != nil && strings.HasPrefix(rawID, "discovered:") {
		if cfg, err := s.db.GetProviderConfig(ctx, rawID); err == nil && cfg.Discovered && s.canAccessProvider(auth.FromContext(ctx), cfg) {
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
	if scope == "personal" {
		if ownerUserID == "" {
			return
		}
		ev.OnlyUserID = ownerUserID
	}
	s.realtimeHub.BroadcastWorkspaceEvent(ev)
}

func (s *Server) broadcastPersonalQuotas(workspaceID, userID string, quotas []protocol.QuotaStatus) {
	if s.realtimeHub == nil || userID == "" {
		return
	}
	for _, q := range quotas {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			WorkspaceID: workspaceID,
			OnlyUserID:  userID,
			Type:        "quota.updated",
			TargetID:    q.TargetID,
			Provider:    q.Provider,
			Quota:       &q,
		})
	}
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
	if userID == "" {
		return errNoUserForConnect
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
	_, cErr := s.db.CreateProviderConfig(ctx, protocol.ProviderConfig{
		ID:          stateID,
		WorkspaceID: workspaceID,
		OwnerUserID: userID,
		Scope:       "personal",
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

	out := make([]protocol.QuotaStatus, 0, len(quotas))
	for _, q := range quotas {
		nodeID := q.NodeID
		if q.TargetID != "" && s.db != nil {
			tgt, err := s.db.GetTarget(ctx, q.TargetID)
			if err == nil && !s.canAccessTarget(ctx, auth.Principal{WorkspaceID: workspaceID, UserID: userID}, tgt) {
				continue
			}
			if err != nil && q.TargetID != db.DefaultLocalTargetID {
				continue
			}
			if nodeID == "" {
				nodeID = tgt.NodeID
			}
		}
		if nodeID == "" && s.cfg.AuthMode == "jwt" || nodeID != "" && !s.modelNodeVisibleTo(ctx, workspaceID, userID, nodeID) {
			continue
		}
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
		tgt, err := s.db.GetTarget(r.Context(), targetID)
		if err != nil || !s.canAccessTarget(r.Context(), auth.FromContext(r.Context()), tgt) {
			writeError(w, 404, "not_found", "target not found")
			return
		}
		nodeID = tgt.NodeID
	} else {
		targetID = db.DefaultLocalTargetID
	}

	s.invalidateDiscoveryCache()
	if s.aggregator != nil {
		s.aggregator.InvalidateCaches()
	}

	disc := s.getOrDiscoverForCaller(r.Context(), wsID, uid, nodeID, targetID, true)
	if disc != nil {
		s.broadcastPersonalQuotas(wsID, uid, disc.Quotas)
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
