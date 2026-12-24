package api

import (
	"context"
	"errors"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// Sharing a computer does not share the logins found on it.
func (s *Server) modelNodeVisibleTo(ctx context.Context, ws, uid, id string) bool {
	if s.db == nil {
		return true
	}
	n, err := s.db.GetNode(ctx, id)
	if err != nil {
		return s.cfg.AuthMode != "jwt" && errors.Is(err, db.ErrNotFound)
	}
	if (n.Kind == "device" || n.Kind == "ssh") && (uid == "" || n.OwnerUserID != uid) {
		return false
	}
	return s.canAccessNode(ctx, auth.Principal{WorkspaceID: ws, UserID: uid}, n)
}

// The aggregator's DB source is workspace-default. Rebuild all saved routes
// (including old Magpie rows) from the caller's ordered list. Never edit a
// cached source or include its unfiltered provider rollup.
func scopedCatalog(disc *provider.AggregatedDiscovery, configs []protocol.ProviderConfig, disabled map[string]bool) *provider.AggregatedDiscovery {
	saved := provider.BYOKDiscovery(configs)
	out := *disc
	out.Models = make([]protocol.ModelCatalogEntry, 0, len(disc.Models))
	out.Providers = make([]protocol.DiscoveredProvider, 0, len(disc.Providers))
	for _, p := range disc.Providers {
		if p.ID == "byok" {
			p = saved.Provider
		}
		out.Providers = append(out.Providers, p)
	}
	for _, m := range disc.Models {
		if m.RouteKind == protocol.RouteKindBYOK || strings.HasPrefix(m.ID, "byok:") ||
			(m.RouteKind == protocol.RouteKindMagpie && disabled["magpie"]) ||
			(strings.HasPrefix(m.RouteID, "subscription:") && disabled[provider.NormalizeProviderKey(m.RouteID)]) {
			continue
		}
		if m.RouteID == "magpie" || strings.HasPrefix(m.RouteID, "subscription:") {
			m.RouteScope = "personal"
		}
		out.Models = append(out.Models, m)
	}
	out.Models = append(out.Models, saved.Models...)
	return &out
}
