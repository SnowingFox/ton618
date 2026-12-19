package provider

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProbeProvider_AnthropicMessages(t *testing.T) {
	var gotPath, gotAPIKey, gotVersion, gotCustom string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("x-api-key")
		gotVersion = r.Header.Get("anthropic-version")
		gotCustom = r.Header.Get("X-Workspace")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"data": [
				{"id": "claude-sonnet-4-6", "display_name": "Claude Sonnet 4.6"},
				{"id": "claude-opus-4-6", "display_name": "Claude Opus 4.6"},
				{"id": "claude-sonnet-4-6", "display_name": "Duplicate"}
			]
		}`))
	}))
	defer srv.Close()

	res := ProbeProvider(context.Background(), ProbeProviderRequest{
		Kind:    "anthropic",
		BaseURL: srv.URL,
		WireAPI: "anthropic_messages",
		APIKey:  "sk-ant-test-secret",
		Headers: map[string]string{"X-Workspace": "alpha"},
	})

	if !res.OK {
		t.Fatalf("expected OK=true, got error=%q status=%d", res.Error, res.StatusCode)
	}
	if gotPath != "/v1/models" {
		t.Fatalf("expected path /v1/models, got %q", gotPath)
	}
	if gotAPIKey != "sk-ant-test-secret" {
		t.Fatalf("expected x-api-key header, got %q", gotAPIKey)
	}
	if gotVersion != anthropicVersion {
		t.Fatalf("expected anthropic-version %q, got %q", anthropicVersion, gotVersion)
	}
	if gotCustom != "alpha" {
		t.Fatalf("expected custom header alpha, got %q", gotCustom)
	}
	if len(res.Models) != 2 || res.Models[0] != "claude-sonnet-4-6" || res.Models[1] != "claude-opus-4-6" {
		t.Fatalf("unexpected models: %#v", res.Models)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("expected status 200, got %d", res.StatusCode)
	}
}

func TestProbeProvider_AnthropicBaseWithV1Suffix(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		_, _ = w.Write([]byte(`{"data":[{"id":"claude-haiku-4-5"}]}`))
	}))
	defer srv.Close()

	res := ProbeProvider(context.Background(), ProbeProviderRequest{
		Kind:    "anthropic",
		BaseURL: srv.URL + "/v1",
		WireAPI: "anthropic_messages",
		APIKey:  "sk-ant-v1",
	})
	if !res.OK || gotPath != "/v1/models" {
		t.Fatalf("expected OK on /v1/models, got ok=%v path=%q err=%q", res.OK, gotPath, res.Error)
	}
}

func TestProbeProvider_OpenAIBearerAndCustomHeaders(t *testing.T) {
	var gotAuth, gotReferer, gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotReferer = r.Header.Get("HTTP-Referer")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": []map[string]string{
				{"id": "openai/gpt-5.4"},
				{"id": "anthropic/claude-sonnet-4.6"},
			},
		})
	}))
	defer srv.Close()

	res := ProbeProvider(context.Background(), ProbeProviderRequest{
		Kind:    "openrouter",
		BaseURL: srv.URL + "/api/v1",
		WireAPI: "chat_completions",
		APIKey:  "sk-or-v1-abc123",
		Headers: map[string]string{"HTTP-Referer": "https://galaxia.local"},
	})

	if !res.OK {
		t.Fatalf("expected OK=true, got err=%q", res.Error)
	}
	if gotPath != "/api/v1/models" {
		t.Fatalf("expected /api/v1/models, got %q", gotPath)
	}
	if gotAuth != "Bearer sk-or-v1-abc123" {
		t.Fatalf("expected Bearer auth header, got %q", gotAuth)
	}
	if gotReferer != "https://galaxia.local" {
		t.Fatalf("expected HTTP-Referer forwarded, got %q", gotReferer)
	}
	if len(res.Models) != 2 || res.Models[0] != "openai/gpt-5.4" {
		t.Fatalf("unexpected models: %#v", res.Models)
	}
}

func TestProbeProvider_GoogleModelsPrefixStripped(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1beta/openai/models" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{
			"models": [
				{"name": "models/gemini-2.5-pro"},
				{"name": "models/gemini-2.5-flash"}
			]
		}`))
	}))
	defer srv.Close()

	res := ProbeProvider(context.Background(), ProbeProviderRequest{
		Kind:    "google",
		BaseURL: srv.URL + "/v1beta/openai",
		WireAPI: "chat_completions",
		APIKey:  "AIza-test",
	})
	if !res.OK {
		t.Fatalf("expected OK=true, got err=%q", res.Error)
	}
	if len(res.Models) != 2 || res.Models[0] != "gemini-2.5-pro" || res.Models[1] != "gemini-2.5-flash" {
		t.Fatalf("expected models/ prefix stripped, got %#v", res.Models)
	}
}

func TestProbeProvider_OllamaTagsShape(t *testing.T) {
	var paths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		if r.URL.Path != "/api/tags" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{
			"models": [
				{"name": "llama3:latest", "model": "llama3:latest"},
				{"name": "qwen2.5-coder:32b"}
			]
		}`))
	}))
	defer srv.Close()

	// Test fallback when base URL ends with /v1 (OpenAI-compatible Ollama URL)
	res := ProbeProvider(context.Background(), ProbeProviderRequest{
		Kind:    "ollama",
		BaseURL: srv.URL + "/v1",
		WireAPI: "chat_completions",
	})

	if !res.OK {
		t.Fatalf("expected OK=true on ollama fallback, got err=%q paths=%v", res.Error, paths)
	}
	if len(res.Models) != 2 || res.Models[0] != "llama3:latest" || res.Models[1] != "qwen2.5-coder:32b" {
		t.Fatalf("unexpected ollama models: %#v", res.Models)
	}
	if len(paths) != 2 || paths[0] != "/v1/models" || paths[1] != "/api/tags" {
		t.Fatalf("expected /v1/models then /api/tags fallback, got %v", paths)
	}
}

func TestProbeProvider_MagpieHealthFallback(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			_, _ = w.Write([]byte(`{"ok":true,"status":"ok"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	res := ProbeProvider(context.Background(), ProbeProviderRequest{
		Kind:    "magpie",
		BaseURL: srv.URL + "/v1",
		WireAPI: "chat_completions",
	})
	if !res.OK {
		t.Fatalf("expected OK=true via /health fallback, got err=%q", res.Error)
	}
}

func TestProbeProvider_UnauthorizedErrorExtractionAndRedaction(t *testing.T) {
	secretKey := "sk-live-very-secret-9999"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"Incorrect API key provided: ` + secretKey + `"}}`))
	}))
	defer srv.Close()

	res := ProbeProvider(context.Background(), ProbeProviderRequest{
		Kind:    "openai",
		BaseURL: srv.URL + "/v1",
		WireAPI: "responses",
		APIKey:  secretKey,
	})

	if res.OK {
		t.Fatalf("expected OK=false on 401")
	}
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected status 401, got %d", res.StatusCode)
	}
	if !strings.Contains(res.Error, "401 Unauthorized") || !strings.Contains(res.Error, "Incorrect API key") {
		t.Fatalf("expected concise 401 error message, got %q", res.Error)
	}
	if strings.Contains(res.Error, secretKey) {
		t.Fatalf("expected API key to be redacted from error message, got %q", res.Error)
	}
}

func TestProbeProvider_RejectsHTMLResponse(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!DOCTYPE html><html><body>Login required</body></html>`))
	}))
	defer srv.Close()

	res := ProbeProvider(context.Background(), ProbeProviderRequest{
		Kind:    "custom",
		BaseURL: srv.URL,
		WireAPI: "chat_completions",
	})
	if res.OK {
		t.Fatalf("expected OK=false when endpoint returns HTML")
	}
	if !strings.Contains(res.Error, "HTML") {
		t.Fatalf("expected HTML diagnostic error, got %q", res.Error)
	}
}

func TestProbeProvider_InvalidURLRejected(t *testing.T) {
	cases := []struct {
		name    string
		baseURL string
	}{
		{"empty", ""},
		{"whitespace", "   "},
		{"ftp scheme", "ftp://example.com/v1"},
		{"missing host", "https:///v1"},
		{"bare word", "not-a-url"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res := ProbeProvider(context.Background(), ProbeProviderRequest{
				Kind:    "custom",
				BaseURL: tc.baseURL,
				WireAPI: "chat_completions",
			})
			if res.OK {
				t.Fatalf("expected OK=false for baseURL=%q", tc.baseURL)
			}
			if res.Error == "" {
				t.Fatalf("expected non-empty error for baseURL=%q", tc.baseURL)
			}
			if res.Models == nil {
				t.Fatalf("expected non-nil empty Models slice")
			}
		})
	}
}

func TestProbeProvider_ConnectionRefused(t *testing.T) {
	// Bind an ephemeral port and close it immediately to guarantee ECONNREFUSED.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()

	res := ProbeProvider(context.Background(), ProbeProviderRequest{
		Kind:    "custom",
		BaseURL: "http://" + addr + "/v1",
		WireAPI: "chat_completions",
	})
	if res.OK {
		t.Fatalf("expected OK=false for unreachable host")
	}
	if !strings.Contains(res.Error, "Unable to reach host") {
		t.Fatalf("expected unreachable error, got %q", res.Error)
	}
}
