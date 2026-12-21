package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/browserhost"
	"github.com/SnowingFox/ton618/server/internal/config"
)

// INF-5: every ton618-server response carries the browser security headers.
func TestSecurityHeadersOnAPIAndSPA(t *testing.T) {
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "index.html"), []byte("<!doctype html><title>app</title>"), 0o644); err != nil {
		t.Fatal(err)
	}
	srv := NewServer(Dependencies{Config: config.Config{AuthMode: "local", WebDist: dist}})
	router := srv.Router()

	get := func(path string, hdr map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	common := func(t *testing.T, what string, h http.Header) {
		t.Helper()
		for k, want := range map[string]string{
			"X-Content-Type-Options":  "nosniff",
			"Referrer-Policy":         "strict-origin-when-cross-origin",
			"X-Frame-Options":         "DENY",
			"Content-Security-Policy": "frame-ancestors 'none'",
		} {
			if got := h.Get(k); got != want {
				t.Errorf("%s: %s = %q, want %q", what, k, got, want)
			}
		}
	}

	// A JSON API answer: the common set, no report-only CSP (not a document), and no HSTS over
	// plain http.
	api := get("/api/health", nil)
	common(t, "api", api.Header())
	if api.Header().Get("Content-Security-Policy-Report-Only") != "" {
		t.Error("api: JSON should not carry the report-only document CSP")
	}
	if api.Header().Get("Strict-Transport-Security") != "" {
		t.Error("api: no HSTS on a plain-http request")
	}

	// The app shell (SPA): the common set plus the report-only CSP, and HSTS behind the tunnel.
	shell := get("/threads/abc", map[string]string{"X-Forwarded-Proto": "https"})
	common(t, "spa", shell.Header())
	if ro := shell.Header().Get("Content-Security-Policy-Report-Only"); !strings.Contains(ro, "default-src 'self'") || !strings.Contains(ro, "img-src 'self' data: blob: https:") || strings.Contains(ro, "unsafe-eval") {
		t.Errorf("spa: report-only CSP = %q", ro)
	}
	if got := shell.Header().Get("Strict-Transport-Security"); got != "max-age=31536000; includeSubDomains" {
		t.Errorf("spa over https: HSTS = %q", got)
	}

	// Errors (401/404) carry them too.
	common(t, "404", get("/api/no-such-route", nil).Header())

	// A server with an https public URL (prod behind the tunnel) always sends HSTS.
	prod := NewServer(Dependencies{Config: config.Config{AuthMode: "jwt", PublicURL: "https://ton618.example"}}).Router()
	rec := httptest.NewRecorder()
	prod.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if got := rec.Header().Get("Strict-Transport-Security"); got != "max-age=31536000; includeSubDomains" {
		t.Errorf("https public URL: HSTS = %q", got)
	}
}

// A handler's own CSP (sandbox for attachments and images) is kept as is; framing is still
// refused by X-Frame-Options, and a user's file gets no report-only policy.
func TestSecurityHeadersKeepHandlerCSP(t *testing.T) {
	h := securityHeaders(false)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Security-Policy", "sandbox")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("<p>attachment</p>"))
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if got := rec.Header().Get("Content-Security-Policy"); got != "sandbox" {
		t.Fatalf("CSP = %q", got)
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" || rec.Header().Get("Content-Security-Policy-Report-Only") != "" {
		t.Fatalf("headers = %v", rec.Header())
	}
}

// WebSocket upgrades still work through the header middleware (it must pass Hijack through).
func TestSecurityHeadersKeepWebSocketsWorking(t *testing.T) {
	hub := browserhost.NewHub(nil, browserhost.Options{})
	srv := NewServer(Dependencies{BrowserHost: hub})
	ts := httptest.NewServer(srv.Router())
	defer ts.Close()
	conn, res, err := (&websocket.Dialer{HandshakeTimeout: 5 * time.Second}).Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws/browser-host", nil)
	if err != nil {
		status := 0
		if res != nil {
			status = res.StatusCode
		}
		t.Fatalf("upgrade through the security middleware failed: %v (status %d)", err, status)
	}
	_ = conn.Close()
}
