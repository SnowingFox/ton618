package api

import (
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/billing"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/provider"
)

// handleGetUsageSummary serves GET /api/usage/summary?from&to&source=all|ton618|own&bucket=hour|day&tz.
// It returns the current period, the "What's left" allowance cards and per-bucket spend, est.
// API value and tokens split by model, member and private work (billing.UsageSummary).
func (s *Server) handleGetUsageSummary(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) {
		return
	}
	q := r.URL.Query()
	from, to, loc, ok := s.usageRange(w, r)
	if !ok {
		return
	}

	wsID, uid := s.callerWorkspaceID(r), s.callerUserID(r)
	sum := func(known *provider.AggregatedDiscovery) (billing.UsageSummary, error) {
		var catalog []protocol.ModelCatalogEntry
		if known != nil {
			catalog = known.Models
		}
		prices := provider.NewListPrices(catalog)
		return s.ledger.UsageSummary(r.Context(), s.requestWorkspaceID(r), billing.SummaryQuery{
			From: from, To: to, Source: q.Get("source"), Bucket: q.Get("bucket"), Location: loc,
			ViewerUserID: uid,
			Threads:      s.threadsForReader(r),
			Price:        listPriceMicros(prices),
			ModelName:    prices.Name,
		})
	}
	known, refreshed := s.knownModels(r.Context(), wsID, uid)
	summary, err := sum(known)
	if err == nil && known == nil && refreshed != nil && summary.Totals.UnpricedTokens > 0 {
		// Nothing was found for this person since the server started, and the built-in catalog lacks a price: without it the
		// amount would be too low, and nothing on the page would correct it.
		select {
		case <-refreshed:
		case <-r.Context().Done():
		}
		known, _ = s.knownModels(r.Context(), wsID, uid)
		summary, err = sum(known)
	}
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
}

// usageZone is the time zone whose days a usage report counts: tz of the request. It is UTC without one, and for one that this
// server or its database doesn't know. The answer names it (timeZone).
func (s *Server) usageZone(r *http.Request) *time.Location {
	loc, err := time.LoadLocation(strings.TrimSpace(r.URL.Query().Get("tz")))
	if err != nil || loc == time.Local || loc != time.UTC && !s.db.KnowsTimeZone(r.Context(), loc.String()) {
		return time.UTC
	}
	return loc
}

// usageRange reads from, to and tz. When one of the times is wrong, it has written the answer.
func (s *Server) usageRange(w http.ResponseWriter, r *http.Request) (from, to time.Time, loc *time.Location, ok bool) {
	q := r.URL.Query()
	from, err := parseUsageTime(q.Get("from"), false)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "from must be RFC3339 or YYYY-MM-DD")
		return from, to, nil, false
	}
	if to, err = parseUsageTime(q.Get("to"), true); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "to must be RFC3339 or YYYY-MM-DD")
		return from, to, nil, false
	}
	return from, to, s.usageZone(r), true
}

// handleGetSandboxUsage serves GET /api/usage/sandboxes?from&to&tz: what the caller's own sandboxes in the workspace
// used. 404 without a person who reads, and when Cloud is off for them.
func (s *Server) handleGetSandboxUsage(w http.ResponseWriter, r *http.Request) {
	if !s.billingReady(w) {
		return
	}
	from, to, loc, ok := s.usageRange(w, r)
	if !ok {
		return
	}
	out, err := s.ledger.SandboxUsage(r.Context(), s.requestWorkspaceID(r), billing.SummaryQuery{From: from, To: to, Location: loc, ViewerUserID: s.callerUserID(r), Threads: s.threadsForReader(r)})
	switch {
	case err != nil:
		writeBillingError(w, err)
	case out == nil:
		writeError(w, http.StatusNotFound, "not_found", "Cloud is not enabled on this server")
	default:
		writeJSON(w, http.StatusOK, out)
	}
}

// listPriceMicros prices tokens at the catalog list price (harness.PriceUsage), in micro-USD.
func listPriceMicros(prices *provider.ListPrices) billing.PriceFunc {
	return func(modelKey string, t billing.TokenCounts) (int64, bool) {
		p, ok := prices.Lookup(modelKey)
		if !ok {
			return 0, false
		}
		usd, ok := harness.PriceUsage(protocol.UsageCounters{
			Input: t.Input, Output: t.Output, CacheRead: t.CacheRead, CacheWrite: t.CacheWrite,
		}, p)
		if !ok {
			return 0, false
		}
		return int64(math.Round(usd * float64(billing.MicrosPerUSD))), true
	}
}
