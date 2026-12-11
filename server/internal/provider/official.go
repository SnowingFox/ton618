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

// OfficialRouteID is the route id of models served by the ton618 official gateway.
const OfficialRouteID = "official"

// OfficialSource lists the models of the official gateway (/gateway/official): the priced
// models of its upstream (Magpie by default), keyed "official/<id>" and billed to workspace
// credits. The server fetches the upstream directly (the official gateway is server-side),
// so discovery does not depend on which node it runs against.
type OfficialSource struct {
	upstreamURL string
	upstreamKey string
	client      *http.Client
	cacheTTL    time.Duration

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

func (o *OfficialSource) ID() string { return OfficialRouteID }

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
	res := &DiscoveryResult{
		Provider: protocol.DiscoveredProvider{
			ID:         OfficialRouteID,
			Name:       "ton618 Official",
			Kind:       "official",
			RouteKind:  protocol.RouteKindOfficial,
			Source:     "official",
			Configured: o.upstreamURL != "",
		},
		Models: []protocol.ModelCatalogEntry{},
		Quotas: []protocol.QuotaStatus{},
		Meta:   map[string]any{},
	}
	if o.upstreamURL == "" {
		return res, nil
	}
	models, err := o.models(ctx)
	if err != nil {
		res.Meta["upstreamError"] = err.Error()
		res.Provider.Details = map[string]any{"upstreamError": err.Error()}
		return res, nil
	}
	res.Models = models
	res.Provider.Available = len(models) > 0
	res.Provider.Models = make([]string, 0, len(models))
	for _, m := range models {
		res.Provider.Models = append(res.Provider.Models, m.Key)
	}
	return res, nil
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
	o.cached, o.fetchedAt = out, time.Now()
	return out, nil
}
