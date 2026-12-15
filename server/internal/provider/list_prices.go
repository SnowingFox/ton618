package provider

import (
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ListPrices resolves the model key recorded on a turn ("claude-2/claude-opus-5-5",
// "auto/gemini-4-neon", "official/anthropic/claude-opus-5-5", "claude-opus-5-5[1m]",
// "cursor/gemini-4-neon@1m") to a catalog list price in USD per 1M tokens, for the usage page's
// "Est. API value".
//
// The maker's list price in the Official catalog wins (matched by full id, then by the bare model
// name), then the price a discovered catalog entry carries for the exact key (Magpie, BYOK), then
// a discovered entry with the same bare name. Keys with no priced match stay unpriced.
type ListPrices struct {
	exact map[string]listPrice // discovered entries by key / provider model id
	bare  map[string]listPrice // discovered entries by bare model name
}

type listPrice struct {
	pricing *protocol.ModelPricing
	name    string
}

// NewListPrices indexes the priced entries of a discovered model catalog.
func NewListPrices(entries []protocol.ModelCatalogEntry) *ListPrices {
	p := &ListPrices{exact: map[string]listPrice{}, bare: map[string]listPrice{}}
	for _, e := range entries {
		if !usablePricing(e.Pricing) {
			continue
		}
		lp := listPrice{pricing: e.Pricing, name: e.Name}
		for _, k := range []string{e.Key, e.ProviderModelID} {
			k = strings.TrimSpace(k)
			if k == "" {
				continue
			}
			if _, ok := p.exact[k]; !ok {
				p.exact[k] = lp
			}
			if b := bareModelName(k); b != "" {
				if _, ok := p.bare[b]; !ok {
					p.bare[b] = lp
				}
			}
		}
	}
	return p
}

// Lookup returns the list price for modelKey, or false when no catalog prices it.
func (p *ListPrices) Lookup(modelKey string) (*protocol.ModelPricing, bool) {
	lp, ok := p.find(modelKey)
	return lp.pricing, ok
}

// PricingForModelKey resolves a catalog list price for a model key ("codex/gpt-6.3-astra",
// "claude-2/claude-opus-5-5") using the built-in Official catalog. Nil when the catalog has no
// price for the model.
func PricingForModelKey(modelKey string) *protocol.ModelPricing {
	if p, ok := NewListPrices(nil).Lookup(modelKey); ok {
		return p
	}
	return nil
}

// Name returns a display name for modelKey (catalog name, or the key itself).
func (p *ListPrices) Name(modelKey string) string {
	if lp, ok := p.find(modelKey); ok && lp.name != "" {
		return lp.name
	}
	if p != nil {
		if lp, ok := p.exact[strings.TrimSpace(modelKey)]; ok && lp.name != "" {
			return lp.name
		}
	}
	return modelKey
}

func (p *ListPrices) find(modelKey string) (listPrice, bool) {
	key := strings.TrimSpace(modelKey)
	if key == "" {
		return listPrice{}, false
	}
	if m, ok := LookupOfficialModel(key); ok {
		return officialListPrice(m), true
	}
	bare := bareModelName(key)
	if bare != "" {
		if m, ok := LookupOfficialModel(bare); ok {
			return officialListPrice(m), true
		}
	}
	if p == nil {
		return listPrice{}, false
	}
	if lp, ok := p.exact[key]; ok {
		return lp, true
	}
	if lp, ok := p.bare[bare]; ok && bare != "" {
		return lp, true
	}
	return listPrice{}, false
}

func officialListPrice(m OfficialCatalogModel) listPrice {
	return listPrice{pricing: m.Entry().Pricing, name: m.Name}
}

func usablePricing(p *protocol.ModelPricing) bool {
	return p != nil && p.InputPer1M != nil && p.OutputPer1M != nil
}

// bareModelName strips route prefixes ("official/", "claude-2/", "auto/"), a context suffix
// ("@1m", "[1m]") and case: "cursor/gemini-4-neon@1m" → "gemini-4-neon".
func bareModelName(key string) string {
	key = strings.ToLower(strings.TrimSpace(key))
	if i := strings.LastIndex(key, "/"); i >= 0 {
		key = key[i+1:]
	}
	if i := strings.IndexAny(key, "@["); i >= 0 {
		key = key[:i]
	}
	return strings.TrimSpace(key)
}
