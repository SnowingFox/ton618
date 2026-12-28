package provider

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// QuotaStore persists discovered quota snapshots (satisfied by *db.DB).
type QuotaStore interface {
	UpsertQuota(ctx context.Context, q protocol.QuotaStatus) (protocol.QuotaStatus, error)
}

// AggregatedDiscovery is the unified output of running all registered Sources in parallel.
type AggregatedDiscovery struct {
	// NodeID is the computer discovery ran on ("" = the server side only). A discovered Magpie
	// address is a loopback address of that computer.
	NodeID    string
	Providers []protocol.DiscoveredProvider
	Models    []protocol.ModelCatalogEntry
	Quotas    []protocol.QuotaStatus
	Errors    map[string]string
}

// Aggregator orchestrates concurrent discovery across pluggable provider sources,
// merges models & quota windows, and optionally persists quota snapshots to PostgreSQL.
type Aggregator struct {
	sources          []Source
	quotaStore       QuotaStore
	workspaceID      string
	perSourceTimeout time.Duration
}

// NewAggregator creates an Aggregator with the given sources and optional QuotaStore.
func NewAggregator(workspaceID string, quotaStore QuotaStore, sources ...Source) *Aggregator {
	if workspaceID == "" {
		workspaceID = "default"
	}
	return &Aggregator{
		sources:          sources,
		quotaStore:       quotaStore,
		workspaceID:      workspaceID,
		perSourceTimeout: 8 * time.Second,
	}
}

// SetPerSourceTimeout overrides the default per-source discovery timeout.
func (a *Aggregator) SetPerSourceTimeout(d time.Duration) {
	if d > 0 {
		a.perSourceTimeout = d
	}
}

// InvalidateCaches clears in-memory caches on every registered Source that supports it.
func (a *Aggregator) InvalidateCaches() {
	for _, src := range a.sources {
		if ci, ok := src.(CacheInvalidator); ok {
			ci.InvalidateCache()
		}
	}
}

// RefreshSource invalidates any cache on the matching Source and executes a live Discover pass.
func (a *Aggregator) RefreshSource(ctx context.Context, sourceID string, rt node.NodeRuntime, targetID string) (*DiscoveryResult, error) {
	want := NormalizeProviderKey(sourceID)
	for _, src := range a.sources {
		if NormalizeProviderKey(src.ID()) != want {
			continue
		}
		if ci, ok := src.(CacheInvalidator); ok {
			ci.InvalidateCache()
		}
		srcCtx, cancel := context.WithTimeout(ctx, a.perSourceTimeout)
		defer cancel()
		return src.Discover(srcCtx, rt, targetID)
	}
	return nil, fmt.Errorf("provider source %q not registered", sourceID)
}

// ServerSideSource is implemented by Sources that discover from the server itself and never
// touch a node (the official gateway), so they run even when no node is connected.
type ServerSideSource interface {
	ServerSide() bool
}

// DiscoverServerSide runs only the server-side Sources (no node needed): the hosted case where
// the caller has no paired computer online.
func (a *Aggregator) DiscoverServerSide(ctx context.Context, targetID string, disabled map[string]bool) *AggregatedDiscovery {
	saved := a.sources
	server := make([]Source, 0, len(saved))
	for _, src := range saved {
		if ss, ok := src.(ServerSideSource); ok && ss.ServerSide() {
			server = append(server, src)
		}
	}
	sub := &Aggregator{sources: server, workspaceID: a.workspaceID, perSourceTimeout: a.perSourceTimeout}
	return sub.DiscoverAllFiltered(ctx, nil, targetID, disabled)
}

func discoveryNodeID(rt node.NodeRuntime) string {
	if rt == nil {
		return ""
	}
	return rt.Info().ID
}

// DiscoverAll runs every registered Source concurrently, deduplicates models by route,
// merges live quota windows, and persists quota snapshots when a QuotaStore is attached.
func (a *Aggregator) DiscoverAll(ctx context.Context, rt node.NodeRuntime, targetID string) *AggregatedDiscovery {
	return a.DiscoverAllFiltered(ctx, rt, targetID, nil)
}

// DiscoverAllFiltered runs all registered Sources except those whose normalized provider key
// is present and true in disabled, omitting models and quotas belonging to disabled providers.
func (a *Aggregator) DiscoverAllFiltered(ctx context.Context, rt node.NodeRuntime, targetID string, disabled map[string]bool) *AggregatedDiscovery {
	disabledSet := make(map[string]bool, len(disabled))
	for k, v := range disabled {
		if v {
			if norm := NormalizeProviderKey(k); norm != "" {
				disabledSet[norm] = true
			}
		}
	}

	type sourceResult struct {
		id  string
		res *DiscoveryResult
		err error
	}

	results := make([]sourceResult, len(a.sources))
	var wg sync.WaitGroup
	for i, src := range a.sources {
		if disabledSet[NormalizeProviderKey(src.ID())] {
			name, kind, rk, source := DiscoveredProviderMeta(src.ID())
			results[i] = sourceResult{
				id: src.ID(),
				res: &DiscoveryResult{
					Provider: protocol.DiscoveredProvider{
						ID:         src.ID(),
						Name:       name,
						Kind:       kind,
						RouteKind:  rk,
						Source:     source,
						Available:  false,
						Configured: false,
						Details:    map[string]any{"disconnected": true},
					},
				},
			}
			continue
		}
		wg.Add(1)
		go func(idx int, s Source) {
			defer wg.Done()
			srcCtx, cancel := context.WithTimeout(ctx, a.perSourceTimeout)
			defer cancel()
			r, err := s.Discover(srcCtx, rt, targetID)
			results[idx] = sourceResult{id: s.ID(), res: r, err: err}
		}(i, src)
	}
	wg.Wait()

	agg := &AggregatedDiscovery{
		NodeID:    discoveryNodeID(rt),
		Providers: make([]protocol.DiscoveredProvider, 0, len(a.sources)),
		Models:    make([]protocol.ModelCatalogEntry, 0),
		Quotas:    make([]protocol.QuotaStatus, 0),
		Errors:    make(map[string]string),
	}

	// Deduplicate models by (routeKind, routeId, key).
	modelMap := make(map[string]protocol.ModelCatalogEntry)
	modelOrder := make([]string, 0)

	// Deduplicate quotas by (targetId, provider, source, accountLabel).
	quotaMap := make(map[string]protocol.QuotaStatus)
	quotaOrder := make([]string, 0)

	for _, sr := range results {
		if sr.err != nil {
			agg.Errors[sr.id] = sr.err.Error()
			continue
		}
		if sr.res == nil {
			continue
		}
		agg.Providers = append(agg.Providers, sr.res.Provider)

		for _, m := range sr.res.Models {
			if m.RouteKind == protocol.RouteKindMagpie && disabledSet["magpie"] {
				continue
			}
			if strings.HasPrefix(m.RouteID, "subscription:") && disabledSet[NormalizeProviderKey(m.RouteID)] {
				continue
			}
			fillModelMaker(&m)
			key := fmt.Sprintf("%s|%s|%s", m.RouteKind, m.RouteID, m.Key)
			if existing, exists := modelMap[key]; exists {
				modelMap[key] = mergeModelEntries(existing, m)
			} else {
				modelMap[key] = m
				modelOrder = append(modelOrder, key)
			}
		}

		for _, q := range sr.res.Quotas {
			if q.Source == protocol.QuotaSourceMagpie && disabledSet["magpie"] {
				continue
			}
			if disabledSet[NormalizeProviderKey(q.Provider)] {
				continue
			}
			q.WorkspaceID = a.workspaceID
			if q.TargetID == "" {
				q.TargetID = targetID
			}
			key := fmt.Sprintf("%s|%s|%s|%s", q.TargetID, q.Provider, q.Source, q.AccountLabel)
			if existing, exists := quotaMap[key]; exists {
				quotaMap[key] = mergeQuotaEntries(existing, q)
			} else {
				quotaMap[key] = q
				quotaOrder = append(quotaOrder, key)
			}
		}
	}

	for _, key := range modelOrder {
		agg.Models = append(agg.Models, modelMap[key])
	}
	sort.SliceStable(agg.Models, func(i, j int) bool {
		ri, rj := routeRank(agg.Models[i].RouteKind), routeRank(agg.Models[j].RouteKind)
		if ri != rj {
			return ri < rj
		}
		if agg.Models[i].Featured != agg.Models[j].Featured {
			return agg.Models[i].Featured
		}
		return agg.Models[i].Name < agg.Models[j].Name
	})

	for _, key := range quotaOrder {
		q := quotaMap[key]
		if a.quotaStore != nil {
			if persisted, err := a.quotaStore.UpsertQuota(ctx, q); err == nil {
				q = persisted
			} else {
				agg.Errors["quota_persist:"+q.Provider] = err.Error()
			}
		}
		agg.Quotas = append(agg.Quotas, q)
	}

	return agg
}

func routeRank(routeKind protocol.ModelRouteKind) int {
	switch routeKind {
	case protocol.RouteKindMagpie:
		return 0
	case protocol.RouteKindSubscription:
		return 1
	case protocol.RouteKindBYOK:
		return 2
	default:
		return 3
	}
}

func mergeModelEntries(a, b protocol.ModelCatalogEntry) protocol.ModelCatalogEntry {
	out := a
	if out.ContextWindow == 0 && b.ContextWindow > 0 {
		out.ContextWindow = b.ContextWindow
	}
	if out.MaxOutputTokens == nil && b.MaxOutputTokens != nil {
		out.MaxOutputTokens = b.MaxOutputTokens
	}
	if len(out.Efforts) == 0 && len(b.Efforts) > 0 {
		out.Efforts = b.Efforts
	}
	if out.Pricing == nil && b.Pricing != nil {
		out.Pricing = b.Pricing
	}
	if out.Maker == "" && b.Maker != "" {
		out.Maker = b.Maker
	}
	if b.Featured {
		out.Featured = true
	}
	if b.SupportsFast {
		out.SupportsFast = true
	}
	return out
}

func mergeQuotaEntries(a, b protocol.QuotaStatus) protocol.QuotaStatus {
	out := a
	if len(b.Windows) > len(a.Windows) {
		out.Windows = b.Windows
	}
	if out.Balance == "" && b.Balance != "" {
		out.Balance = b.Balance
	}
	if out.PlanTier == "" && b.PlanTier != "" {
		out.PlanTier = b.PlanTier
	}
	if b.ProbedAt > out.ProbedAt {
		out.ProbedAt = b.ProbedAt
	}
	return out
}
