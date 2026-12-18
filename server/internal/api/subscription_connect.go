package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// CLI subscriptions need an explicit Connect (TON-144, rule R1 of the onboarding audit).
//
// Only Magpie is automatic. A Claude Code / Codex / OpenCode login found on a device is reported
// as "found" (its quotas carry connected:false and its models come back unavailable with code
// not_connected) until the user clicks Connect. Connect is personal: it records an enabled
// discovered provider row for (workspace, user, provider), so it serves only that user's turns,
// even on a shared device. Disconnect removes it (back to found). A web sign-in (Codex device
// code, Claude setup-token) counts as connected too.
//
// The row reuses the discovered-state id (discovered:<ws>:<user>:<key>) that Magpie's opt-out
// uses; for a CLI subscription Enabled=true means connected, and no row means found.

// cliSubscriptionKey reports whether a normalized provider key is a device CLI subscription.
func cliSubscriptionKey(key string) bool {
	switch provider.NormalizeProviderKey(key) {
	case "claude", "codex", "opencode":
		return true
	}
	return false
}

// connectedSubscriptionKeys returns the CLI subscriptions the caller connected: an explicit
// Connect on this workspace, or a web sign-in.
func (s *Server) connectedSubscriptionKeys(ctx context.Context, workspaceID, userID string) map[string]bool {
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	if userID == "" && s.cfg.AuthMode != "jwt" {
		userID = s.userID
	}
	out := map[string]bool{}
	if s.db != nil {
		if cfgs, err := s.db.ListProviderConfigsForUser(ctx, workspaceID, userID); err == nil {
			for _, cfg := range cfgs {
				key := provider.NormalizeProviderKey(cfg.Kind)
				// Personal to the clicker: a workspace-scope row (no user) never connects anyone.
				if cfg.Discovered && cfg.Enabled && cliSubscriptionKey(key) && cfg.Scope == "personal" &&
					cfg.OwnerUserID != "" && cfg.OwnerUserID == userID {
					out[key] = true
				}
			}
		}
	} else {
		s.disconnectedMu.RLock()
		prefix := workspaceID + "|" + userID + "|connected|"
		for k, v := range s.disconnectedProviders {
			if v && strings.HasPrefix(k, prefix) {
				out[provider.NormalizeProviderKey(strings.TrimPrefix(k, prefix))] = true
			}
		}
		s.disconnectedMu.RUnlock()
	}
	if s.subscriptions != nil && userID != "" {
		for _, key := range []string{"claude", "codex"} {
			if !out[key] && s.subscriptions.HasConnection(ctx, userID, key) {
				out[key] = true
			}
		}
	}
	return out
}

// setSubscriptionConnected records (or clears) the caller's explicit Connect of a CLI
// subscription. Connect needs a user: a caller without one (jwt API key with no user) can't own
// a personal connection.
func (s *Server) setSubscriptionConnected(ctx context.Context, workspaceID, userID, key string, connected bool) error {
	norm := provider.NormalizeProviderKey(key)
	if !cliSubscriptionKey(norm) {
		return nil
	}
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	if userID == "" && s.cfg.AuthMode != "jwt" {
		userID = s.userID
	}
	if userID == "" {
		return errNoUserForConnect
	}
	if s.db == nil {
		memKey := workspaceID + "|" + userID + "|connected|" + norm
		s.disconnectedMu.Lock()
		if s.disconnectedProviders == nil {
			s.disconnectedProviders = make(map[string]bool)
		}
		if connected {
			s.disconnectedProviders[memKey] = true
		} else {
			delete(s.disconnectedProviders, memKey)
		}
		s.disconnectedMu.Unlock()
		return nil
	}
	stateID := discoveredStateConfigID(workspaceID, userID, norm)
	if !connected {
		if err := s.db.DeleteProviderConfig(ctx, stateID); err != nil && !errors.Is(err, db.ErrNotFound) {
			return err
		}
		// Old workspace-scope opt-out rows (no user) mean nothing for a found subscription.
		if err := s.db.DeleteProviderConfig(ctx, discoveredStateConfigID(workspaceID, "", norm)); err != nil && !errors.Is(err, db.ErrNotFound) {
			return err
		}
		return nil
	}
	if existing, err := s.db.GetProviderConfig(ctx, stateID); err == nil {
		existing.APIKey = ""
		existing.Enabled = true
		existing.Discovered = true
		_, uErr := s.db.UpdateProviderConfig(ctx, existing, false)
		return uErr
	} else if !errors.Is(err, db.ErrNotFound) {
		return err
	}
	name, _, rk, _ := provider.DiscoveredProviderMeta(norm)
	_, err := s.db.CreateProviderConfig(ctx, protocol.ProviderConfig{
		ID:          stateID,
		WorkspaceID: workspaceID,
		OwnerUserID: userID,
		Scope:       "personal",
		Name:        name,
		Kind:        norm,
		RouteKind:   rk,
		Enabled:     true,
		Discovered:  true,
	})
	return err
}

var errNoUserForConnect = errors.New("connecting a subscription needs a signed-in user")

// markFoundSubscriptions applies the explicit-Connect rule to a discovery for one caller: CLI
// subscription models the caller hasn't connected come back unavailable (code not_connected,
// muted in pickers, never a default), a signed-out CLI keeps its signed_out code. The discovery
// may be shared across callers, so this copies what it changes.
func markFoundSubscriptions(models []protocol.ModelCatalogEntry, connected map[string]bool) []protocol.ModelCatalogEntry {
	out := make([]protocol.ModelCatalogEntry, 0, len(models))
	for _, m := range models {
		key := subscriptionKeyOfModel(m)
		switch {
		case key == "":
		case m.SignedOut:
			m.Unavailable, m.UnavailableCode = true, provider.UnavailableSignedOut
		case !connected[key]:
			name, _, _, _ := provider.DiscoveredProviderMeta(key)
			m.Unavailable = true
			m.UnavailableCode = provider.UnavailableNotConnected
			m.UnavailableReason = "Connect " + name + " in Settings > Models"
			m.Connect = key
		case m.UnavailableCode == provider.UnavailableNotConnected:
			m.Unavailable, m.UnavailableCode, m.UnavailableReason, m.Connect = false, "", "", ""
		}
		if m.Unavailable && m.UnavailableCode == "" && m.RouteKind == protocol.RouteKindOfficial {
			m.UnavailableCode = provider.UnavailableOfficial
		}
		out = append(out, m)
	}
	return out
}

// subscriptionKeyOfModel names the CLI subscription a catalog entry runs on ("claude", "codex"),
// or "" for every other route (Magpie, Official, BYOK).
func subscriptionKeyOfModel(m protocol.ModelCatalogEntry) string {
	if sub := provider.SubscriptionRouteProvider(m.RouteID); sub != "" {
		return sub
	}
	return ""
}

// markQuotaConnections sets Connected on the caller's CLI subscription quotas (claude, codex,
// opencode; from the CLI probe or Magpie's quotas.json) so Settings can show "Found on <device>
// · Connect" for the ones the caller hasn't connected.
func markQuotaConnections(quotas []protocol.QuotaStatus, connected map[string]bool) []protocol.QuotaStatus {
	out := make([]protocol.QuotaStatus, len(quotas))
	for i, q := range quotas {
		if key := provider.NormalizeProviderKey(q.Provider); cliSubscriptionKey(key) {
			v := connected[key]
			q.Connected = &v
		}
		out[i] = q
	}
	return out
}

// refuseIncompatibleModel writes 400 route_mismatch and returns false when (harness, route, model)
// can't run together (TON-144): the static rules, then the caller's catalog when it knows the
// pair. Used by thread/captain/crew create and PATCH and by per-send overrides, so a bad
// combination is rejected when it is chosen, not when it runs. A pair the catalog doesn't list
// right now (an offline device's Magpie) passes: the turn preflight decides then.
func (s *Server) refuseIncompatibleModel(w http.ResponseWriter, r *http.Request, h protocol.HarnessID, routeID, modelKey string) bool {
	if st, code, msg := s.incompatibleModelError(r, h, routeID, modelKey); st != 0 {
		writeError(w, st, code, msg)
		return false
	}
	return true
}

// incompatibleModelError is refuseIncompatibleModel as a value: status 0 when the model runs on
// its route with harness h (or no model is named).
func (s *Server) incompatibleModelError(r *http.Request, h protocol.HarnessID, routeID, modelKey string) (int, string, string) {
	modelKey, routeID = strings.TrimSpace(modelKey), strings.TrimSpace(routeID)
	if st, code, msg := s.officialOffError(routeID, modelKey); st != 0 {
		return st, code, msg
	}
	if modelKey == "" {
		return 0, "", ""
	}
	if h == "" {
		h = protocol.HarnessID(s.cfg.DefaultHarness)
	}
	mm := provider.CheckCompatibility(h, routeID, modelKey)
	if mm.OK() {
		if disc := s.getOrDiscoverForCaller(r.Context(), s.callerWorkspaceID(r), s.callerUserID(r), "", "", false); disc != nil {
			_, _, mm = provider.CheckCatalog(disc.Models, h, routeID, modelKey)
		}
	}
	if mm.OK() {
		return 0, "", ""
	}
	return http.StatusBadRequest, turn.ErrorCodeRouteMismatch, mm.Reason + ". Pick a model to continue."
}

func harnessOrDefault(h protocol.HarnessID, def string) protocol.HarnessID {
	if h != "" {
		return h
	}
	if def != "" {
		return protocol.HarnessID(def)
	}
	return protocol.HarnessClaudeCode
}
