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
	from, err := parseUsageTime(q.Get("from"), false)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "from must be RFC3339 or YYYY-MM-DD")
		return
	}
	to, err := parseUsageTime(q.Get("to"), true)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "to must be RFC3339 or YYYY-MM-DD")
		return
	}
	loc := time.UTC
	if tz := strings.TrimSpace(q.Get("tz")); tz != "" {
		l, err := time.LoadLocation(tz)
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", "tz must be an IANA time zone")
			return
		}
		loc = l
	}

	wsID, uid := s.callerWorkspaceID(r), s.callerUserID(r)
	var catalog []protocol.ModelCatalogEntry
	if disc := s.getOrDiscoverForCaller(r.Context(), wsID, uid, "", "", false); disc != nil {
		catalog = disc.Models
	}
	prices := provider.NewListPrices(catalog)

	summary, err := s.ledger.UsageSummary(r.Context(), s.requestWorkspaceID(r), billing.SummaryQuery{
		From: from, To: to, Source: q.Get("source"), Bucket: q.Get("bucket"), Location: loc,
		ViewerUserID: uid,
		Threads:      s.threadsForReader(r),
		Price:        listPriceMicros(prices),
		ModelName:    prices.Name,
	})
	if err != nil {
		writeBillingError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, summary)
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
