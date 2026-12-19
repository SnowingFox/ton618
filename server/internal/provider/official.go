package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// OfficialRouteID is the route id of models served by the galaxia official gateway.
const OfficialRouteID = "official"

// OfficialSource lists the models of the official gateway (/gateway/official): the built-in
// Official catalog (OfficialCatalog), keyed "official/<maker>/<model>" and billed to workspace
// credits at list price. Every catalog model is always listed; when the gateway can't serve a
// maker (no upstream configured, upstream down) its models come back disabled with the reason,
// so the picker never shows an empty list on a fresh server.
type OfficialSource struct {
	upstreamURL string
	upstreamKey string
	client      *http.Client
	cacheTTL    time.Duration

	statusMu sync.RWMutex
	status   func(maker string) (bool, string)

	mu        sync.Mutex
	cached    []protocol.ModelCatalogEntry
	fetchedAt time.Time
}

// NewOfficialSource returns the official gateway source for an upstream base URL and key.
func NewOfficialSource(upstreamURL, upstreamKey string) *OfficialSource {
	return &OfficialSource{
		upstreamURL: strings.TrimRight(strings.TrimSpace(upstreamURL), "/"),
		upstreamKey: strings.TrimSpace(upstreamKey),
		client:      &http.Client{Timeout: 5 * time.Second},
		cacheTTL:    time.Minute,
	}
}

// SetStatus installs the gateway's per-maker availability (gateway.ModelGateway.OfficialStatus).
// Without it, availability follows whether the upstream lists models.
func (o *OfficialSource) SetStatus(fn func(maker string) (bool, string)) {
	o.statusMu.Lock()
	o.status = fn
	o.statusMu.Unlock()
}

func (o *OfficialSource) ID() string { return OfficialRouteID }

// ServerSide: the official catalog comes from the server, not a node.
func (o *OfficialSource) ServerSide() bool { return true }

// InvalidateCache clears the cached upstream model list so the next Discover fetches live.
func (o *OfficialSource) InvalidateCache() {
	o.mu.Lock()
	o.cached = nil
	o.fetchedAt = time.Time{}
	o.mu.Unlock()
}

// OfficialModelKey is the catalog key of an upstream model on the official route.
func OfficialModelKey(upstreamID string) string { return OfficialRouteID + "/" + upstreamID }

func (o *OfficialSource) Discover(ctx context.Context, _ node.NodeRuntime, _ string) (*DiscoveryResult, error) {
	o.statusMu.RLock()
	status := o.status
	o.statusMu.RUnlock()
	if status == nil {
		status = o.probeStatus(ctx)
	}
	res := &DiscoveryResult{
		Provider: protocol.DiscoveredProvider{
			ID:        OfficialRouteID,
			Name:      "Galaxia Official",
			Kind:      "official",
			RouteKind: protocol.RouteKindOfficial,
			Source:    "official",
		},
		Models: make([]protocol.ModelCatalogEntry, 0, len(officialCatalog)),
		Quotas: []protocol.QuotaStatus{},
		Meta:   map[string]any{},
	}
	reasons := map[string]string{}
	for _, maker := range OfficialMakers {
		ok, reason := status(maker)
		if ok {
			res.Provider.Available = true
			continue
		}
		if reason == "" {
			reason = "Official gateway unavailable"
		}
		reasons[maker] = reason
	}
	anyOK, anyReason := status("")
	res.Provider.Configured = anyOK || anyReason != "Official gateway not configured"
	if !res.Provider.Available && anyReason != "" {
		res.Provider.Details = map[string]any{"reason": anyReason}
		res.Meta["reason"] = anyReason
	}
	res.Provider.Models = make([]string, 0, len(officialCatalog))
	for _, m := range officialCatalog {
		e := m.Entry()
		if reason := reasons[m.Maker]; reason != "" {
			e.Unavailable, e.UnavailableReason, e.Connect = true, reason, "official"
		}
		res.Models = append(res.Models, e)
		res.Provider.Models = append(res.Provider.Models, e.Key)
	}
	return res, nil
}

// probeStatus derives availability from the upstream's /v1/models when no gateway status is
// wired (tests, tools): configured when there is an upstream URL, available when it answers.
func (o *OfficialSource) probeStatus(ctx context.Context) func(string) (bool, string) {
	if o.upstreamURL == "" {
		return func(string) (bool, string) { return false, "Official gateway not configured" }
	}
	if _, err := o.models(ctx); err != nil {
		return func(string) (bool, string) { return false, "Official gateway unreachable" }
	}
	return func(string) (bool, string) { return true, "" }
}

func (o *OfficialSource) models(ctx context.Context) ([]protocol.ModelCatalogEntry, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.cached != nil && time.Since(o.fetchedAt) < o.cacheTTL {
		return o.cached, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, o.upstreamURL+"/v1/models", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if o.upstreamKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.upstreamKey)
	}
	resp, err := o.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("official upstream unreachable: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, fmt.Errorf("official upstream /v1/models: status %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return nil, err
	}
	parsed, err := ParseMagpieModelsJSON(raw, o.upstreamURL)
	if err != nil {
		return nil, err
	}
	out := make([]protocol.ModelCatalogEntry, 0, len(parsed))
	for _, m := range parsed {
		if m.Pricing == nil {
			continue // unpriced models can't be billed, so the official gateway doesn't serve them
		}
		upstreamID := m.Key
		m.ID = "official:" + upstreamID
		m.Key = OfficialModelKey(upstreamID)
		m.RouteID = OfficialRouteID
		m.RouteKind = protocol.RouteKindOfficial
		m.RouteLabel = "Official"
		m.Badge = "Official"
		m.ProviderModelID = upstreamID
		out = append(out, m)
	}
	out = dedupeOfficialModels(out)
	o.cached, o.fetchedAt = out, time.Now()
	return out, nil
}

// dedupeOfficialModels keeps one official entry per model. The upstream lists the same model
// once per account and once as a routing group (`auto/claude-opus-5-5`, `claude-2/claude-opus-5-5`);
// on the official route those are one product, so the routing group (`auto/`) wins, then a
// featured entry, then the first listed. Variants with a different name (`… @ 1m`) stay separate.
// The gateway still bills any upstream id, so threads pinned to a dropped key keep working.
func dedupeOfficialModels(models []protocol.ModelCatalogEntry) []protocol.ModelCatalogEntry {
	rank := func(m protocol.ModelCatalogEntry) int {
		switch {
		case strings.HasPrefix(m.ProviderModelID, "auto/"):
			return 0
		case m.Featured:
			return 1
		default:
			return 2
		}
	}
	best := make(map[string]int, len(models))
	order := make([]string, 0, len(models))
	for i, m := range models {
		key := officialNameKey(m.Name)
		j, seen := best[key]
		if !seen {
			best[key] = i
			order = append(order, key)
			continue
		}
		if rank(m) < rank(models[j]) {
			best[key] = i
		}
	}
	out := make([]protocol.ModelCatalogEntry, 0, len(order))
	for _, key := range order {
		out = append(out, models[best[key]])
	}
	return out
}

// officialNameKey folds display names that differ only in separators ("GPT-6.2 Sol" / "GPT-6.2-Sol").
func officialNameKey(name string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return r == ' ' || r == '-' || r == '_'
	}), " ")
}
