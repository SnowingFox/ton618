package api

import (
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// handleAdminUsageOverview serves GET /api/admin/usage-overview?range=24h|7d|30d|all&scope=workspace|all&tz=<IANA>.
// Workspace admins can read their own workspace; platform-wide scope=all is strictly operator-only.
func (s *Server) handleAdminUsageOverview(w http.ResponseWriter, r *http.Request) {
	if s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "database_unavailable", "database not configured")
		return
	}
	q := r.URL.Query()
	scope := strings.TrimSpace(q.Get("scope"))
	if scope == "" {
		scope = "workspace"
	}
	if scope != "workspace" && scope != "all" {
		writeError(w, http.StatusBadRequest, "validation_error", "scope must be workspace or all")
		return
	}
	wsID := s.adminWorkspace(r)
	if scope == "all" {
		if !s.requireBillingOperator(w, r) {
			return
		}
		wsID = ""
	}

	rangeParam := strings.TrimSpace(q.Get("range"))
	if rangeParam == "" {
		rangeParam = "30d"
	}
	now := time.Now().UTC()
	var from *time.Time
	switch rangeParam {
	case "24h":
		t := now.Add(-24 * time.Hour)
		from = &t
	case "7d":
		t := now.Add(-7 * 24 * time.Hour)
		from = &t
	case "30d":
		t := now.Add(-30 * 24 * time.Hour)
		from = &t
	case "all":
		// Unbounded start.
	default:
		writeError(w, http.StatusBadRequest, "invalid_range", "range must be 24h, 7d, 30d or all")
		return
	}

	loc := s.usageZone(r)
	known, _ := s.knownModels(r.Context(), s.callerWorkspaceID(r), s.callerUserID(r))
	var catalog []protocol.ModelCatalogEntry
	if known != nil {
		catalog = known.Models
	}
	prices := provider.NewListPrices(catalog)
	priceFn := func(modelKey string, input, output, cacheRead, cacheWrite int64) (float64, bool) {
		p, ok := prices.Lookup(modelKey)
		if !ok {
			return 0, false
		}
		return harness.PriceUsage(protocol.UsageCounters{
			Input: input, Output: output, CacheRead: cacheRead, CacheWrite: cacheWrite,
		}, p)
	}

	overview, err := s.db.AdminUsageOverview(r.Context(), db.AdminUsageQuery{
		WorkspaceID:  wsID,
		ViewerUserID: s.callerUserID(r),
		RangeLabel:   rangeParam,
		From:         from,
		To:           now,
		Location:     loc,
		Price:        priceFn,
		ModelName:    prices.Name,
	})
	if err != nil {
		handleDBError(w, err, "query admin usage overview failed")
		return
	}
	writeJSON(w, http.StatusOK, overview)
}
