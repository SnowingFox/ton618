package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/netguard"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

const (
	probeTimeout      = 12 * time.Second
	maxProbeBodyBytes = 2 << 20 // 2 MiB
	maxProbeRedirects = 5
	anthropicVersion  = "2023-06-01"
)

// ProbeProviderRequest describes an endpoint and credentials to verify before saving.
type ProbeProviderRequest struct {
	ProviderID string            `json:"providerId,omitempty"`
	Kind       string            `json:"kind"`
	BaseURL    string            `json:"baseUrl"`
	WireAPI    string            `json:"wireApi"`
	APIKey     string            `json:"apiKey,omitempty"`
	Headers    map[string]string `json:"headers,omitempty"`
	// ClearAPIKey: with ProviderID, check without the provider's saved key (the edit form
	// is about to clear it).
	ClearAPIKey bool `json:"clearApiKey,omitempty"`
}

// ProbeProviderResult reports connectivity, latency, and discovered model IDs.
type ProbeProviderResult struct {
	OK         bool     `json:"ok"`
	StatusCode int      `json:"statusCode,omitempty"`
	LatencyMs  int64    `json:"latencyMs"`
	Models     []string `json:"models"`
	Endpoint   string   `json:"endpoint,omitempty"`
	Message    string   `json:"message,omitempty"`
	Error      string   `json:"error,omitempty"`
}

// ProbeOptions tunes ProbeProvider.
type ProbeOptions struct {
	// Transport, when set, carries every probe request (netguard.NewTransport on multi-tenant
	// servers, so a probe can't reach loopback, private or metadata addresses).
	Transport http.RoundTripper
}

// ProbeProvider verifies reachability and credentials for an LLM provider endpoint
// and returns the list of model IDs it serves.
func ProbeProvider(ctx context.Context, req ProbeProviderRequest) ProbeProviderResult {
	return ProbeProviderWith(ctx, req, ProbeOptions{})
}

// ProbeProviderWith is ProbeProvider with options.
func ProbeProviderWith(ctx context.Context, req ProbeProviderRequest, opts ProbeOptions) ProbeProviderResult {
	start := time.Now()
	result := ProbeProviderResult{
		Models: []string{},
	}

	rawBase := strings.TrimSpace(req.BaseURL)
	if rawBase == "" {
		result.Error = "Base URL is required"
		result.LatencyMs = time.Since(start).Milliseconds()
		return result
	}

	parsed, err := url.Parse(rawBase)
	if err != nil {
		result.Error = "Invalid Base URL format"
		result.LatencyMs = time.Since(start).Milliseconds()
		return result
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		result.Error = "Base URL must start with http:// or https://"
		result.LatencyMs = time.Since(start).Milliseconds()
		return result
	}
	if strings.TrimSpace(parsed.Host) == "" || strings.TrimSpace(parsed.Hostname()) == "" {
		result.Error = "Base URL must include a valid host"
		result.LatencyMs = time.Since(start).Milliseconds()
		return result
	}

	candidates := buildModelsProbeURLs(rawBase, req.WireAPI, req.Kind)
	if len(candidates) == 0 {
		result.Error = "Could not build verification URL from Base URL"
		result.LatencyMs = time.Since(start).Milliseconds()
		return result
	}

	client := &http.Client{
		Transport: opts.Transport,
		Timeout:   probeTimeout,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= maxProbeRedirects {
				return errors.New("stopped after too many redirects")
			}
			nextScheme := strings.ToLower(r.URL.Scheme)
			if nextScheme != "http" && nextScheme != "https" {
				return errors.New("redirect to unsupported URL scheme")
			}
			return nil
		},
	}

	wire := strings.ToLower(strings.TrimSpace(req.WireAPI))
	apiKey := strings.TrimSpace(req.APIKey)

	var lastResult ProbeProviderResult
	hasLast := false

	for idx, endpoint := range candidates {
		isLastCandidate := idx == len(candidates)-1
		attempt := executeProbeRequest(ctx, client, endpoint, wire, apiKey, req.Headers)
		attempt.Endpoint = endpoint
		attempt.LatencyMs = time.Since(start).Milliseconds()

		if attempt.OK {
			return attempt
		}

		lastResult = attempt
		hasLast = true

		// Only fall back to alternate candidate paths when the current path returned 404/405
		// (or returned non-JSON on a non-final candidate). Never mask auth, rate-limit,
		// server, or network errors.
		if !isLastCandidate && (attempt.StatusCode == http.StatusNotFound || attempt.StatusCode == http.StatusMethodNotAllowed) {
			continue
		}
		return attempt
	}

	if hasLast {
		lastResult.LatencyMs = time.Since(start).Milliseconds()
		return lastResult
	}

	result.Error = "Unable to verify endpoint"
	result.LatencyMs = time.Since(start).Milliseconds()
	return result
}

func executeProbeRequest(
	ctx context.Context,
	client *http.Client,
	endpoint string,
	wire string,
	apiKey string,
	customHeaders map[string]string,
) ProbeProviderResult {
	res := ProbeProviderResult{
		Models:   []string{},
		Endpoint: endpoint,
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		res.Error = "Invalid verification URL"
		return res
	}

	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("User-Agent", "ton618/1.0")

	if wire == "anthropic_messages" {
		httpReq.Header.Set("anthropic-version", anthropicVersion)
		if apiKey != "" {
			httpReq.Header.Set("x-api-key", apiKey)
		}
	} else {
		if apiKey != "" {
			httpReq.Header.Set("Authorization", "Bearer "+apiKey)
		}
	}

	for k, v := range customHeaders {
		key := strings.TrimSpace(k)
		if key == "" {
			continue
		}
		httpReq.Header.Set(key, strings.TrimSpace(v))
	}

	resp, err := client.Do(httpReq)
	if err != nil {
		res.Error = formatNetworkError(err, apiKey)
		return res
	}
	defer resp.Body.Close()

	res.StatusCode = resp.StatusCode
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxProbeBodyBytes+1))
	if readErr != nil {
		res.Error = "Failed reading response from endpoint"
		return res
	}
	if int64(len(body)) > maxProbeBodyBytes {
		body = body[:maxProbeBodyBytes]
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		res.Error = extractProbeError(resp.StatusCode, body, apiKey)
		return res
	}

	// Some gateways return HTTP 200 with a JSON error envelope.
	if errMsg := extractJSONErrorMessage(body); errMsg != "" {
		res.Error = sanitizeProbeMessage(errMsg, apiKey)
		return res
	}

	isHealthEndpoint := strings.HasSuffix(strings.ToLower(strings.TrimRight(endpoint, "/")), "/health")
	models, recognized := parseProbeModels(body)
	if recognized {
		res.OK = true
		res.Models = models
		if len(models) == 1 {
			res.Message = "Connected · 1 model available"
		} else {
			res.Message = fmt.Sprintf("Connected · %d models available", len(models))
		}
		return res
	}

	if isHealthEndpoint && isHealthyJSONOrText(body) {
		res.OK = true
		res.Models = []string{}
		res.Message = "Connected · Gateway reachable"
		return res
	}

	if looksLikeHTML(body) {
		res.Error = "Endpoint returned HTML instead of JSON — check the Base URL"
		return res
	}

	res.Error = "Unexpected response format from models endpoint"
	return res
}

// buildModelsProbeURLs returns an ordered, deduplicated list of candidate verification URLs.
func buildModelsProbeURLs(baseURL, wireAPI, kind string) []string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		return nil
	}
	parsed, err := url.Parse(trimmed)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return nil
	}

	origin := parsed.Scheme + "://" + parsed.Host
	cleanPath := strings.TrimRight(parsed.Path, "/")
	lowerPath := strings.ToLower(cleanPath)
	wire := strings.ToLower(strings.TrimSpace(wireAPI))
	k := strings.ToLower(strings.TrimSpace(kind))

	urls := make([]string, 0, 3)
	seen := make(map[string]bool, 3)
	add := func(u string) {
		u = strings.TrimSpace(u)
		if u == "" || seen[u] {
			return
		}
		seen[u] = true
		urls = append(urls, u)
	}

	// Already points directly at a models/tags/health endpoint.
	if strings.HasSuffix(lowerPath, "/models") ||
		strings.HasSuffix(lowerPath, "/api/tags") ||
		strings.HasSuffix(lowerPath, "/health") {
		add(trimmed)
		return urls
	}

	if wire == "anthropic_messages" {
		if strings.HasSuffix(lowerPath, "/v1") || strings.HasSuffix(lowerPath, "/api/v1") {
			add(trimmed + "/models")
		} else {
			add(trimmed + "/v1/models")
			add(trimmed + "/models")
		}
		return urls
	}

	if k == "ollama" {
		switch {
		case cleanPath == "":
			add(trimmed + "/api/tags")
			add(trimmed + "/v1/models")
		case strings.HasSuffix(lowerPath, "/api"):
			add(trimmed + "/tags")
			add(origin + "/v1/models")
		case strings.HasSuffix(lowerPath, "/v1"):
			add(trimmed + "/models")
			add(origin + "/api/tags")
		default:
			add(trimmed + "/models")
			add(trimmed + "/api/tags")
			add(origin + "/api/tags")
		}
		return urls
	}

	if k == "magpie" {
		if strings.HasSuffix(lowerPath, "/v1") {
			add(trimmed + "/models")
		} else {
			add(trimmed + "/v1/models")
			add(trimmed + "/models")
		}
		add(origin + "/health")
		return urls
	}

	// OpenAI-compatible (chat_completions / responses / default)
	if cleanPath == "" {
		add(trimmed + "/v1/models")
		add(trimmed + "/models")
		return urls
	}

	if hasVersionOrAPIPathSuffix(lowerPath) {
		add(trimmed + "/models")
		if !strings.HasSuffix(lowerPath, "/v1") {
			add(trimmed + "/v1/models")
		}
		return urls
	}

	// Non-empty custom prefix (e.g. https://proxy.example.com/llm): try {base}/models first,
	// then {base}/v1/models if 404/405.
	add(trimmed + "/models")
	add(trimmed + "/v1/models")
	return urls
}

func hasVersionOrAPIPathSuffix(lowerPath string) bool {
	suffixes := []string{
		"/v1",
		"/v2",
		"/v3",
		"/v4",
		"/v1beta",
		"/v1beta/openai",
		"/openai",
		"/api",
		"/api/v1",
		"/api/v2",
		"/api/paas/v4",
		"/coding/v1",
		"/coding/paas/v4",
	}
	for _, s := range suffixes {
		if strings.HasSuffix(lowerPath, s) {
			return true
		}
	}
	return false
}

// parseProbeModels extracts deduplicated model IDs from OpenAI, Anthropic, OpenRouter,
// Google, Ollama, or plain-array JSON responses.
func parseProbeModels(body []byte) ([]string, bool) {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return []string{}, false
	}

	// Top-level JSON array: ["m1", "m2"] or [{"id": "m1"}]
	if strings.HasPrefix(trimmed, "[") {
		var rawArr []json.RawMessage
		if err := json.Unmarshal(body, &rawArr); err == nil {
			return extractModelList(rawArr), true
		}
		return []string{}, false
	}

	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(body, &envelope); err != nil {
		return []string{}, false
	}

	if rawData, ok := envelope["data"]; ok {
		var items []json.RawMessage
		if err := json.Unmarshal(rawData, &items); err == nil {
			return extractModelList(items), true
		}
	}

	if rawModels, ok := envelope["models"]; ok {
		var items []json.RawMessage
		if err := json.Unmarshal(rawModels, &items); err == nil {
			return extractModelList(items), true
		}
	}

	return []string{}, false
}

func extractModelList(items []json.RawMessage) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))

	addID := func(raw string) {
		id := strings.TrimSpace(raw)
		id = strings.TrimPrefix(id, "models/")
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, id)
	}

	for _, raw := range items {
		var asString string
		if err := json.Unmarshal(raw, &asString); err == nil {
			addID(asString)
			continue
		}

		var obj struct {
			ID          string `json:"id"`
			Model       string `json:"model"`
			Name        string `json:"name"`
			DisplayName string `json:"display_name"`
		}
		if err := json.Unmarshal(raw, &obj); err != nil {
			continue
		}
		switch {
		case strings.TrimSpace(obj.ID) != "":
			addID(obj.ID)
		case strings.TrimSpace(obj.Model) != "":
			addID(obj.Model)
		case strings.TrimSpace(obj.Name) != "":
			addID(obj.Name)
		case strings.TrimSpace(obj.DisplayName) != "":
			addID(obj.DisplayName)
		}
	}

	return out
}

func extractJSONErrorMessage(body []byte) string {
	var env map[string]json.RawMessage
	if err := json.Unmarshal(body, &env); err != nil {
		return ""
	}

	if rawErr, ok := env["error"]; ok && len(rawErr) > 0 && string(rawErr) != "null" {
		var errStr string
		if err := json.Unmarshal(rawErr, &errStr); err == nil && strings.TrimSpace(errStr) != "" {
			return strings.TrimSpace(errStr)
		}
		var errObj struct {
			Message string `json:"message"`
			Detail  string `json:"detail"`
			Type    string `json:"type"`
		}
		if err := json.Unmarshal(rawErr, &errObj); err == nil {
			if strings.TrimSpace(errObj.Message) != "" {
				return strings.TrimSpace(errObj.Message)
			}
			if strings.TrimSpace(errObj.Detail) != "" {
				return strings.TrimSpace(errObj.Detail)
			}
			if strings.TrimSpace(errObj.Type) != "" {
				return strings.TrimSpace(errObj.Type)
			}
		}
	}

	return ""
}

func extractProbeError(status int, body []byte, apiKey string) string {
	statusLabel := fmt.Sprintf("%d %s", status, http.StatusText(status))
	if http.StatusText(status) == "" {
		statusLabel = fmt.Sprintf("HTTP %d", status)
	}

	detail := extractJSONErrorMessage(body)
	if detail == "" {
		var env struct {
			Message string `json:"message"`
			Detail  string `json:"detail"`
		}
		if err := json.Unmarshal(body, &env); err == nil {
			if strings.TrimSpace(env.Message) != "" {
				detail = strings.TrimSpace(env.Message)
			} else if strings.TrimSpace(env.Detail) != "" {
				detail = strings.TrimSpace(env.Detail)
			}
		}
	}

	if detail == "" && !looksLikeHTML(body) {
		plain := strings.TrimSpace(string(body))
		if plain != "" && !strings.HasPrefix(plain, "{") && !strings.HasPrefix(plain, "[") {
			detail = plain
		}
	}

	detail = sanitizeProbeMessage(detail, apiKey)
	if detail != "" {
		return fmt.Sprintf("%s — %s", statusLabel, detail)
	}

	switch status {
	case http.StatusUnauthorized:
		return statusLabel + " — invalid or missing API key"
	case http.StatusForbidden:
		return statusLabel + " — access denied for this key"
	case http.StatusNotFound:
		return statusLabel + " — models endpoint not found; check Base URL"
	case http.StatusTooManyRequests:
		return statusLabel + " — rate limit exceeded"
	default:
		return statusLabel
	}
}

func formatNetworkError(err error, apiKey string) string {
	if errors.Is(err, netguard.ErrBlockedAddress) {
		return "This server can't reach private, loopback or link-local addresses. Use the provider's public URL."
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "Connection timed out after 12s"
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		if urlErr.Timeout() {
			return "Connection timed out after 12s"
		}
		if urlErr.Err != nil {
			return "Unable to reach host — " + sanitizeProbeMessage(urlErr.Err.Error(), apiKey)
		}
	}
	return "Unable to reach host — " + sanitizeProbeMessage(err.Error(), apiKey)
}

func sanitizeProbeMessage(msg, apiKey string) string {
	s := strings.Join(strings.Fields(strings.TrimSpace(msg)), " ")
	if apiKey != "" && len(apiKey) >= 4 {
		s = strings.ReplaceAll(s, apiKey, "[redacted]")
	}
	const maxLen = 220
	if len(s) > maxLen {
		s = textcut.Start(s, maxLen-1) + "…"
	}
	return s
}

func looksLikeHTML(body []byte) bool {
	prefix := strings.ToLower(strings.TrimSpace(string(body)))
	if len(prefix) > 128 {
		prefix = prefix[:128]
	}
	return strings.HasPrefix(prefix, "<!doctype html") ||
		strings.HasPrefix(prefix, "<html") ||
		strings.HasPrefix(prefix, "<head") ||
		strings.HasPrefix(prefix, "<body")
}

func isHealthyJSONOrText(body []byte) bool {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" || strings.EqualFold(trimmed, "ok") {
		return true
	}
	var env map[string]any
	if err := json.Unmarshal(body, &env); err == nil {
		if okVal, ok := env["ok"].(bool); ok {
			return okVal
		}
		if statusVal, ok := env["status"].(string); ok {
			low := strings.ToLower(strings.TrimSpace(statusVal))
			return low == "ok" || low == "healthy" || low == "ready"
		}
		return true
	}
	return false
}
