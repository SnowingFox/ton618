package gateway

import (
	"bytes"
	"encoding/json"
	"math/big"
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/provider"
)

// OfficialUpstream is one upstream of the official gateway: a base URL that speaks the
// Anthropic Messages and OpenAI Chat/Responses APIs (an OpenRouter-style router, Magpie, or a
// provider's own API) and the bearer key sent to it. Keys come from server config only.
type OfficialUpstream struct {
	URL string
	Key string
}

// OfficialRouting maps Official catalog models to upstreams.
//
//   - Default: the upstream for every model (TON618_OFFICIAL_UPSTREAM_URL/_KEY).
//   - Makers: per-maker upstreams (TON618_OFFICIAL_UPSTREAM_<MAKER>_URL/_KEY) that win over Default.
//   - Aliases: catalog id → upstream model id (TON618_OFFICIAL_MODEL_ALIASES), for upstreams that
//     name a model differently ("anthropic/claude-opus-5-5" → "auto/claude-opus-5-5").
type OfficialRouting struct {
	Default OfficialUpstream
	Makers  map[string]OfficialUpstream
	Aliases map[string]string
}

// Configured reports whether any upstream is set.
func (o OfficialRouting) Configured() bool {
	if strings.TrimSpace(o.Default.URL) != "" {
		return true
	}
	for _, u := range o.Makers {
		if strings.TrimSpace(u.URL) != "" {
			return true
		}
	}
	return false
}

// upstreamFor returns where a catalog model goes. ok is false when no upstream covers its maker.
func (o OfficialRouting) upstreamFor(m provider.OfficialCatalogModel) (OfficialUpstream, bool) {
	if u, ok := o.Makers[m.Maker]; ok && strings.TrimSpace(u.URL) != "" {
		return u, true
	}
	if strings.TrimSpace(o.Default.URL) != "" {
		return o.Default, true
	}
	return OfficialUpstream{}, false
}

// upstreamModelID is the model id sent upstream for a catalog model: an alias when configured,
// else the catalog id ("anthropic/claude-opus-5-5", the maker/model naming OpenRouter-style
// routers use). A per-maker upstream that is the maker's own API gets the bare model name.
func (o OfficialRouting) upstreamModelID(m provider.OfficialCatalogModel) string {
	if a := strings.TrimSpace(o.Aliases[m.ID]); a != "" {
		return a
	}
	if _, perMaker := o.Makers[m.Maker]; perMaker {
		return strings.TrimPrefix(m.ID, m.Maker+"/")
	}
	return m.ID
}

// CatalogPrice is the list price of a catalog model for a request with promptTokens of input,
// as per-token decimals (the gateway's billing unit). Long-context prices apply above the
// model's threshold.
func CatalogPrice(m provider.OfficialCatalogModel, promptTokens int64) ModelPrice {
	in, cached, out := m.Input, m.CachedInput, m.Output
	if m.AboveThreshold != nil && m.ThresholdTokens > 0 && promptTokens > int64(m.ThresholdTokens) {
		in, cached, out = m.AboveThreshold.Input, m.AboveThreshold.CachedInput, m.AboveThreshold.Output
	}
	p := ModelPrice{Prompt: perToken(in), Completion: perToken(out), CacheRead: perToken(cached)}
	if m.Maker == "openai" {
		p.CacheWrite = new(big.Rat).Mul(p.Prompt, big.NewRat(5, 4))
	}
	return p
}

// perToken converts USD per 1M tokens into an exact per-token decimal.
func perToken(perMillion float64) *big.Rat {
	r, ok := new(big.Rat).SetString(strconv.FormatFloat(perMillion, 'f', -1, 64))
	if !ok {
		return nil
	}
	return r.Quo(r, big.NewRat(1_000_000, 1))
}

// rewriteModel replaces the request's "model" with the upstream id, leaving every other field as is.
func rewriteModel(body []byte, model string) []byte {
	var obj map[string]json.RawMessage
	if json.Unmarshal(body, &obj) != nil {
		return body
	}
	raw, _ := json.Marshal(model)
	obj["model"] = raw
	out, err := json.Marshal(obj)
	if err != nil {
		return body
	}
	return out
}

// officialModelsListing is the /v1/models answer for the built-in catalog (OpenAI list shape,
// with Magpie-style per-token pricing strings so SDKs and tools can read the price).
func officialModelsListing(routing OfficialRouting) []byte {
	type pricing struct {
		Prompt         string `json:"prompt"`
		Completion     string `json:"completion"`
		InputCacheRead string `json:"input_cache_read"`
	}
	type item struct {
		ID            string  `json:"id"`
		Object        string  `json:"object"`
		OwnedBy       string  `json:"owned_by"`
		DisplayName   string  `json:"display_name"`
		ContextLength int     `json:"context_length"`
		Pricing       pricing `json:"pricing"`
	}
	data := []item{}
	for _, m := range provider.OfficialCatalog() {
		if _, ok := routing.upstreamFor(m); !ok {
			continue
		}
		p := CatalogPrice(m, 0)
		data = append(data, item{
			ID: m.ID, Object: "model", OwnedBy: m.Maker, DisplayName: m.Name, ContextLength: m.ContextWindow,
			Pricing: pricing{Prompt: ratString(p.Prompt), Completion: ratString(p.Completion), InputCacheRead: ratString(p.CacheRead)},
		})
	}
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(map[string]any{"object": "list", "data": data})
	return bytes.TrimSpace(buf.Bytes())
}

func ratString(r *big.Rat) string {
	if r == nil {
		return ""
	}
	return strings.TrimRight(strings.TrimRight(r.FloatString(12), "0"), ".")
}

// mergeModelListings appends the items of an upstream listing whose ids the catalog listing
// doesn't already have.
func mergeModelListings(catalog, upstream []byte) []byte {
	var a, b struct {
		Object string            `json:"object"`
		Data   []json.RawMessage `json:"data"`
	}
	if json.Unmarshal(catalog, &a) != nil {
		return upstream
	}
	if json.Unmarshal(upstream, &b) != nil {
		return catalog
	}
	seen := map[string]bool{}
	for _, it := range a.Data {
		var probe struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(it, &probe) == nil {
			seen[probe.ID] = true
		}
	}
	for _, it := range b.Data {
		var probe struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(it, &probe) == nil && !seen[probe.ID] {
			a.Data = append(a.Data, it)
		}
	}
	out, err := json.Marshal(map[string]any{"object": "list", "data": a.Data})
	if err != nil {
		return upstream
	}
	return out
}
