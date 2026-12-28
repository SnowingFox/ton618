package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	magpieGatewayConfigPath = "~/.config/magpie/gateway.json"
	magpieQuotasConfigPath  = "~/.config/magpie/quotas.json"
)

// MagpieSource discovers local Magpie gateway models and live subscription quota windows
// through NodeRuntime without ever exposing raw credentials or tokens.
type MagpieSource struct {
	URLOverride string
}

// NewMagpieSource constructs a MagpieSource with an optional TON618_MAGPIE_URL override.
func NewMagpieSource(urlOverride string) *MagpieSource {
	return &MagpieSource{URLOverride: strings.TrimSpace(urlOverride)}
}

func (m *MagpieSource) ID() string {
	return "magpie"
}

// InvalidateCache implements CacheInvalidator. MagpieSource probes live on each
// Discover call, so this is a no-op hook kept for source cache-invalidation symmetry.
func (m *MagpieSource) InvalidateCache() {}

// Refresh invalidates any cached state and performs a live probe against Magpie /v1/models.
func (m *MagpieSource) Refresh(ctx context.Context, rt node.NodeRuntime, targetID string) (*DiscoveryResult, error) {
	m.InvalidateCache()
	return m.Discover(ctx, rt, targetID)
}

type magpieGatewayConfig struct {
	Addr    string `json:"addr"`
	Version string `json:"version"`
	Serves  string `json:"serves"`
	Host    string `json:"host"`
}

func (m *MagpieSource) Discover(ctx context.Context, rt node.NodeRuntime, targetID string) (*DiscoveryResult, error) {
	meta := map[string]any{}
	nodeID := ""
	if rt != nil {
		nodeID = rt.Info().ID
	}

	baseURL := strings.TrimSuffix(strings.TrimRight(m.URLOverride, "/"), "/v1")
	if baseURL == "" {
		if raw, err := rt.ReadFile(ctx, magpieGatewayConfigPath); err == nil && len(raw) > 0 {
			var gw magpieGatewayConfig
			if err := json.Unmarshal(raw, &gw); err == nil && strings.TrimSpace(gw.Addr) != "" {
				addr := strings.TrimSpace(gw.Addr)
				if !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
					addr = "http://" + addr
				}
				baseURL = strings.TrimSuffix(strings.TrimRight(addr, "/"), "/v1")
				if gw.Version != "" {
					meta["gatewayVersion"] = gw.Version
				}
				if gw.Serves != "" {
					meta["serves"] = gw.Serves
				}
			}
		}
	}

	var models []protocol.ModelCatalogEntry
	var modelIDs []string
	gatewayReachable := false
	if baseURL != "" {
		meta["baseUrl"] = baseURL
		body, status, err := rt.HTTPGetLocal(ctx, baseURL+"/v1/models")
		if err == nil && status >= 200 && status < 300 {
			parsed, parseErr := ParseMagpieModelsJSON(body, baseURL)
			if parseErr == nil {
				models = parsed
				gatewayReachable = true
				for _, entry := range parsed {
					modelIDs = append(modelIDs, entry.Key)
				}
			} else {
				meta["modelsParseError"] = parseErr.Error()
			}
		} else if err != nil {
			meta["gatewayError"] = err.Error()
		} else {
			meta["gatewayStatus"] = status
		}
	}

	var quotas []protocol.QuotaStatus
	if rawQuotas, err := rt.ReadFile(ctx, magpieQuotasConfigPath); err == nil && len(rawQuotas) > 0 {
		parsedQuotas, parseErr := ParseMagpieQuotasJSON(rawQuotas, targetID, nodeID)
		if parseErr == nil {
			quotas = parsedQuotas
		} else {
			meta["quotasParseError"] = parseErr.Error()
		}
	}

	return &DiscoveryResult{
		Provider: protocol.DiscoveredProvider{
			ID:         "magpie",
			Name:       "Magpie Gateway",
			Kind:       "magpie",
			RouteKind:  protocol.RouteKindMagpie,
			Source:     "magpie",
			BaseURL:    baseURL,
			Available:  gatewayReachable || len(quotas) > 0,
			Configured: baseURL != "",
			Models:     modelIDs,
			Details:    meta,
		},
		Models: models,
		Quotas: quotas,
		Meta:   meta,
	}, nil
}

type magpieModelsEnvelope struct {
	Data []magpieModelItem `json:"data"`
}

type magpieModelItem struct {
	ID              string   `json:"id"`
	DisplayName     string   `json:"display_name"`
	MagpieLabel     string   `json:"magpie_label"`
	OwnedBy         string   `json:"owned_by"`
	ContextLength   int      `json:"context_length"`
	ContextWindow   int      `json:"context_window"`
	MaxOutputTokens int      `json:"max_output_tokens"`
	Reasoning       bool     `json:"reasoning"`
	ReasoningLevels []string `json:"reasoning_levels"`
	ServiceTiers    []struct {
		ID string `json:"id"`
	} `json:"service_tiers"`
	Pricing *struct {
		Prompt          string `json:"prompt"`
		Completion      string `json:"completion"`
		InputCacheRead  string `json:"input_cache_read"`
		InputCacheWrite string `json:"input_cache_write"`
	} `json:"pricing"`
}

// ParseMagpieModelsJSON converts Magpie `/v1/models` JSON into ModelCatalogEntry records.
func ParseMagpieModelsJSON(data []byte, baseURL string) ([]protocol.ModelCatalogEntry, error) {
	var env magpieModelsEnvelope
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("parse magpie /v1/models: %w", err)
	}

	out := make([]protocol.ModelCatalogEntry, 0, len(env.Data))
	for _, item := range env.Data {
		id := strings.TrimSpace(item.ID)
		if id == "" {
			continue
		}
		displayName := strings.TrimSpace(item.DisplayName)
		if displayName == "" {
			displayName = id
		}
		ctxWin := item.ContextLength
		if ctxWin == 0 {
			ctxWin = item.ContextWindow
		}
		if ctxWin == 0 {
			ctxWin = 200000
		}

		var maxOut *int
		if item.MaxOutputTokens > 0 {
			v := item.MaxOutputTokens
			maxOut = &v
		}

		efforts := normalizeEfforts(item.ReasoningLevels)
		supportsFast := false
		for _, tier := range item.ServiceTiers {
			if strings.EqualFold(tier.ID, "priority") || strings.EqualFold(tier.ID, "fast") {
				supportsFast = true
				break
			}
		}

		var pricing *protocol.ModelPricing
		if item.Pricing != nil {
			p := &protocol.ModelPricing{
				InputPer1M:      parsePerTokenToPer1M(item.Pricing.Prompt),
				OutputPer1M:     parsePerTokenToPer1M(item.Pricing.Completion),
				CacheReadPer1M:  parsePerTokenToPer1M(item.Pricing.InputCacheRead),
				CacheWritePer1M: parsePerTokenToPer1M(item.Pricing.InputCacheWrite),
			}
			if p.InputPer1M != nil || p.OutputPer1M != nil || p.CacheReadPer1M != nil || p.CacheWritePer1M != nil {
				pricing = p
			}
		}

		providerName := inferProviderFromMagpie(id, item.OwnedBy)
		routeLabel := "Magpie"

		entry := protocol.ModelCatalogEntry{
			ID:              "magpie:" + id,
			Key:             id,
			Name:            displayName,
			Provider:        providerName,
			RouteID:         "magpie",
			RouteKind:       protocol.RouteKindMagpie,
			RouteLabel:      routeLabel,
			Harnesses:       inferHarnessesForModel(id, item.OwnedBy),
			ContextWindow:   ctxWin,
			MaxOutputTokens: maxOut,
			Efforts:         efforts,
			SupportsFast:    supportsFast,
			Pricing:         pricing,
			Featured:        strings.HasPrefix(id, "auto/"),
			Badge:           "Magpie",
			ProviderModelID: id,
		}
		fillModelMaker(&entry)
		if entry.Maker == "" {
			entry.Maker = NormalizeModelMaker(item.OwnedBy)
		}
		out = append(out, entry)
	}
	return out, nil
}

func normalizeEfforts(raw []string) []protocol.EffortLevel {
	out := make([]protocol.EffortLevel, 0, len(raw))
	seen := make(map[protocol.EffortLevel]bool)
	for _, lvl := range raw {
		var eff protocol.EffortLevel
		switch strings.ToLower(strings.TrimSpace(lvl)) {
		case "low":
			eff = protocol.EffortLow
		case "medium":
			eff = protocol.EffortMedium
		case "high":
			eff = protocol.EffortHigh
		case "xhigh":
			eff = protocol.EffortXHigh
		case "max", "ultra":
			eff = protocol.EffortMax
		default:
			continue
		}
		if !seen[eff] {
			seen[eff] = true
			out = append(out, eff)
		}
	}
	return out
}

func parsePerTokenToPer1M(s string) *float64 {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	per1M := math.Round(v*1_000_000*10000) / 10000
	return &per1M
}

func inferProviderFromMagpie(id, ownedBy string) string {
	lowerID := strings.ToLower(id)
	lowerOwner := strings.ToLower(strings.TrimSpace(ownedBy))
	switch {
	case strings.Contains(lowerID, "claude") || strings.Contains(lowerOwner, "anthropic"):
		return "anthropic"
	case strings.Contains(lowerID, "gpt") || strings.Contains(lowerOwner, "codex") || strings.Contains(lowerOwner, "openai"):
		return "openai"
	case strings.Contains(lowerID, "gemini") || strings.Contains(lowerOwner, "google"):
		return "google"
	case strings.Contains(lowerID, "deepseek"):
		return "deepseek"
	case lowerOwner != "":
		return lowerOwner
	default:
		return "magpie"
	}
}

func inferHarnessesForModel(id, ownedBy string) []protocol.HarnessID {
	lowerID := strings.ToLower(id)
	lowerOwner := strings.ToLower(strings.TrimSpace(ownedBy))
	switch {
	case strings.Contains(lowerID, "claude") || strings.Contains(lowerOwner, "anthropic"):
		return []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessOpenCode}
	case strings.Contains(lowerID, "gpt") || strings.Contains(lowerOwner, "codex") || strings.Contains(lowerOwner, "openai") || strings.HasPrefix(lowerID, "o1") || strings.HasPrefix(lowerID, "o3") || strings.HasPrefix(lowerID, "o4"):
		// Magpie & Official gateways translate both OpenAI (/v1/responses, /v1/chat/completions)
		// and Anthropic (/v1/messages) wire formats, so GPT models work in Claude Code, Codex, and OpenCode.
		return []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessCodex, protocol.HarnessOpenCode}
	default:
		// Non-OpenAI Magpie models (DeepSeek, Gemini, GLM, Grok, Kimi, etc.) work via
		// Claude Code (Anthropic-compatible gateway) and OpenCode, NOT Codex ChatGPT accounts.
		return []protocol.HarnessID{protocol.HarnessClaudeCode, protocol.HarnessOpenCode}
	}
}

type magpieQuotaEntry struct {
	At    string `json:"at"`
	Quota *struct {
		Provider string `json:"provider"`
		Name     string `json:"name"`
		Plan     string `json:"plan"`
		Balance  string `json:"balance"`
		ReadAt   string `json:"readAt"`
		Windows  []struct {
			Name      string   `json:"name"`
			Used      float64  `json:"used"`
			ResetsAt  string   `json:"resetsAt"`
			ResetSecs int64    `json:"resetSecs"`
			Display   string   `json:"display"`
			Amount    *float64 `json:"amount"`
			Limit     *float64 `json:"limit"`
			Unit      string   `json:"unit"`
			Aside     bool     `json:"aside"`
		} `json:"windows"`
	} `json:"quota"`
}

// ParseMagpieQuotasJSON parses `~/.config/magpie/quotas.json` into sanitized QuotaStatus snapshots.
// It intentionally discards emails, user fields, tokens, and secrets; account labels are redacted.
func ParseMagpieQuotasJSON(data []byte, targetID, nodeID string) ([]protocol.QuotaStatus, error) {
	var raw map[string]magpieQuotaEntry
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("parse magpie quotas.json: %w", err)
	}

	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	out := make([]protocol.QuotaStatus, 0, len(keys))

	for _, key := range keys {
		entry := raw[key]
		if entry.Quota == nil {
			continue
		}
		q := entry.Quota
		providerName := strings.ToLower(strings.TrimSpace(q.Provider))
		if providerName == "" {
			if prefix, _, ok := strings.Cut(key, "/"); ok {
				providerName = strings.ToLower(strings.TrimSpace(prefix))
			}
		}
		if providerName == "" {
			continue
		}

		probedAt := normalizeRFC3339(q.ReadAt, normalizeRFC3339(entry.At, nowStr))
		windows := make([]protocol.QuotaWindow, 0, len(q.Windows))
		for _, w := range q.Windows {
			wid, label, mins := normalizeWindowMeta(w.Name)
			usedPct := clampPercent(w.Used)
			leftPct := clampPercent(100.0 - usedPct)
			resetsAt := ""
			if w.ResetsAt != "" {
				resetsAt = normalizeRFC3339(w.ResetsAt, "")
			}
			windows = append(windows, protocol.QuotaWindow{
				ID:            wid,
				Label:         label,
				WindowMinutes: mins,
				UsedPercent:   usedPct,
				LeftPercent:   leftPct,
				ResetsAt:      resetsAt,
				Status:        strings.TrimSpace(w.Display),
			})
		}

		label := sanitizeQuotaAccountLabel(key, providerName, q.Plan)
		authState := protocol.AuthStateSubscription
		if providerName == "openrouter" || (len(windows) == 0 && strings.HasPrefix(strings.TrimSpace(q.Balance), "$")) {
			authState = protocol.AuthStateAPIKey
		}

		out = append(out, protocol.QuotaStatus{
			ID:           fmt.Sprintf("magpie:%s:%s", providerName, label),
			TargetID:     targetID,
			NodeID:       nodeID,
			Provider:     providerName,
			Source:       protocol.QuotaSourceMagpie,
			AuthState:    authState,
			PlanTier:     strings.TrimSpace(q.Plan),
			AccountLabel: label,
			Balance:      strings.TrimSpace(q.Balance),
			Windows:      windows,
			ProbedAt:     probedAt,
			UpdatedAt:    nowStr,
		})
	}

	return out, nil
}

func clampPercent(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return math.Round(v*100) / 100
}

func normalizeWindowMeta(raw string) (id, label string, minutes *int) {
	trimmed := strings.TrimSpace(raw)
	lower := strings.ToLower(trimmed)
	switch lower {
	case "5 hours", "5 hour", "5h":
		m := 300
		return "5h", "5h", &m
	case "7 days", "7 day", "7d":
		m := 7 * 24 * 60
		return "7d", "7d", &m
	case "daily", "1 day", "24 hours", "24h":
		m := 24 * 60
		return "24h", "24h", &m
	default:
		slug := strings.ToLower(strings.ReplaceAll(trimmed, " ", "_"))
		if slug == "" {
			slug = "window"
		}
		return slug, trimmed, nil
	}
}

// sanitizeQuotaAccountLabel ensures no full email addresses or API key fragments are leaked.
func sanitizeQuotaAccountLabel(rawKey, providerName, plan string) string {
	_, suffix, ok := strings.Cut(rawKey, "/")
	if !ok {
		if plan != "" {
			return strings.ToLower(strings.TrimSpace(plan))
		}
		return "default"
	}
	suffix = strings.TrimSpace(suffix)
	if suffix == "" {
		return "default"
	}
	if local, domain, isEmail := strings.Cut(suffix, "@"); isEmail {
		prefix := "*"
		if len(local) > 0 {
			prefix = local[:1] + "***"
		}
		return prefix + "@" + domain
	}
	fields := strings.Fields(suffix)
	if len(fields) >= 2 && looksLikeTokenOrHash(fields[len(fields)-1]) {
		return strings.Join(fields[:len(fields)-1], " ")
	}
	if looksLikeTokenOrHash(suffix) {
		return providerName + "-account"
	}
	return suffix
}

func looksLikeTokenOrHash(s string) bool {
	if len(s) < 10 {
		return false
	}
	if strings.HasPrefix(s, "sk-") || strings.HasPrefix(s, "rk-") || strings.HasPrefix(s, "pk-") {
		return true
	}
	hexChars := 0
	for _, r := range s {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			hexChars++
		}
	}
	return hexChars == len(s)
}

func normalizeRFC3339(raw, fallback string) string {
	if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw)); err == nil {
		return t.UTC().Format(time.RFC3339Nano)
	}
	return fallback
}
