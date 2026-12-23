package api

import (
	"bufio"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

const (
	// PreviewMaxHTMLBytes caps static HTML preview snapshots at 20 MiB.
	PreviewMaxHTMLBytes int64 = 20 << 20
	// PreviewMaxTitleRunes caps preview titles.
	PreviewMaxTitleRunes = 160
	// PreviewTokenLength gives ~190.5 bits of cryptographic entropy (62^32).
	PreviewTokenLength = 32
	// PreviewSandboxCSP enforces opaque-origin isolation on EVERY response served under
	// `/sandbox-preview/*` (awake, asleep redirects, 401/404/429/502/503 errors, static HTML,
	// proxied assets). Crucially, `allow-same-origin` and `allow-top-navigation` are OMITTED so
	// no document under `/sandbox-preview/*` can ever execute on the ton618 app origin.
	PreviewSandboxCSP = "sandbox allow-scripts allow-forms allow-popups allow-downloads allow-modals allow-pointer-lock; frame-ancestors 'self'"
)

const previewTokenAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// forbiddenPreviewPorts lists internal/reserved ports that agents must NEVER expose
// (22 SSH, 5900 VNC, 6080 desktop websockify, 18443/18618/18873 host relays, 49983 control plane).
// Client-facing errors use a generic "reserved system port" message (L-1).
var forbiddenPreviewPorts = map[int]bool{
	22:               true,
	sandbox.EnvdPort: true,
	5900:             true,
	6080:             true,
	18618:            true,
	18873:            true,
	18443:            true,
}

// GeneratePreviewToken returns a cryptographically random 32-character base62 token (~190.5 bits)
// using rejection sampling to eliminate modulo bias.
func GeneratePreviewToken() (string, error) {
	const maxValid = 256 - (256 % len(previewTokenAlphabet)) // 248
	out := make([]byte, PreviewTokenLength)
	buf := make([]byte, 64)
	i := 0
	for i < PreviewTokenLength {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("generate preview token: %w", err)
		}
		for _, b := range buf {
			if int(b) >= maxValid {
				continue
			}
			out[i] = previewTokenAlphabet[int(b)%len(previewTokenAlphabet)]
			i++
			if i == PreviewTokenLength {
				break
			}
		}
	}
	return string(out), nil
}

// ValidatePreviewToken rejects empty, overly short/long, or non-URL-safe token strings before any
// database query or path construction.
func ValidatePreviewToken(tok string) bool {
	if len(tok) < 16 || len(tok) > 128 {
		return false
	}
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

// ValidatePreviewPort validates a sandbox HTTP service port for exposure or proxying.
// Allows port 80 and unprivileged ports 1024..65535 except the hard-denied reserved system ports.
func ValidatePreviewPort(port int) error {
	if port <= 0 || port > 65535 {
		return fmt.Errorf("port must be 80 or between 1024 and 65535 (got %d)", port)
	}
	if forbiddenPreviewPorts[port] {
		return fmt.Errorf("port %d is a reserved system port and cannot be exposed", port)
	}
	if port != 80 && port < 1024 {
		return fmt.Errorf("port %d is a reserved system port; use port 80 or 1024-65535", port)
	}
	return nil
}

// ValidatePreviewFilePath sanitizes and validates the relative display path of a static HTML
// preview snapshot. Rejects traversal (`..`), backslashes, NUL/control bytes, and non-HTML files.
func ValidatePreviewFilePath(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("filePath is required for HTML previews")
	}
	if len(s) > 512 {
		return "", errors.New("filePath is too long (max 512 characters)")
	}
	if strings.ContainsRune(s, '\\') {
		return "", errors.New("filePath must use forward slashes")
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return "", errors.New("filePath contains invalid control characters")
		}
	}
	for _, seg := range strings.Split(s, "/") {
		if seg == ".." {
			return "", errors.New("filePath cannot contain '..' segments")
		}
	}
	cleaned := strings.TrimPrefix(path.Clean("/"+s), "/")
	if cleaned == "" || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", errors.New("filePath must point to an HTML file")
	}
	ext := strings.ToLower(path.Ext(cleaned))
	if ext != ".html" && ext != ".htm" {
		return "", fmt.Errorf("HTML preview file must have a .html or .htm extension (got %q)", ext)
	}
	return cleaned, nil
}

// ValidatePreviewVisibility parses visibility, defaulting empty to "link".
func ValidatePreviewVisibility(raw string) (protocol.SandboxPreviewVisibility, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", string(protocol.SandboxPreviewVisibilityLink):
		return protocol.SandboxPreviewVisibilityLink, nil
	case string(protocol.SandboxPreviewVisibilityWorkspace):
		return protocol.SandboxPreviewVisibilityWorkspace, nil
	case string(protocol.SandboxPreviewVisibilityPrivate):
		return protocol.SandboxPreviewVisibilityPrivate, nil
	default:
		return "", fmt.Errorf("invalid visibility %q: expected link, workspace, or private", raw)
	}
}

// SanitizePreviewTitle trims and bounds a preview title, removing control characters.
func SanitizePreviewTitle(raw, fallback string) string {
	var b strings.Builder
	for _, r := range strings.TrimSpace(raw) {
		if r < 0x20 || r == 0x7f {
			continue
		}
		b.WriteRune(r)
	}
	s := strings.TrimSpace(b.String())
	if s == "" {
		s = fallback
	}
	runes := []rune(s)
	if len(runes) > PreviewMaxTitleRunes {
		s = strings.TrimSpace(string(runes[:PreviewMaxTitleRunes]))
	}
	return s
}

// cleanPreviewUpstreamPath converts the request path under `/sandbox-preview/{token}` into a safe
// root-rooted upstream path (guaranteed leading `/`, no `..` traversal, no backslashes).
func cleanPreviewUpstreamPath(reqPath, token string) (suffix string, hasTrailingSlash bool, err error) {
	prefix := "/sandbox-preview/" + token
	if reqPath == prefix {
		return "/", false, nil
	}
	if !strings.HasPrefix(reqPath, prefix+"/") {
		return "", false, errors.New("path does not match preview prefix")
	}
	rest := strings.TrimPrefix(reqPath, prefix)
	if strings.ContainsRune(rest, '\\') || strings.ContainsRune(rest, 0) {
		return "", false, errors.New("invalid characters in preview path")
	}
	for _, seg := range strings.Split(rest, "/") {
		if seg == ".." {
			return "", false, errors.New("path traversal not allowed")
		}
	}
	trailing := strings.HasSuffix(rest, "/")
	cleaned := path.Clean(rest)
	if !strings.HasPrefix(cleaned, "/") {
		cleaned = "/" + cleaned
	}
	if trailing && cleaned != "/" && !strings.HasSuffix(cleaned, "/") {
		cleaned += "/"
	}
	return cleaned, true, nil
}

// sensitivePreviewInboundHeaders are stripped from every browser request before forwarding to an
// untrusted sandbox service so app cookies, session/API/turn tokens, CSRF tokens, and spoofed
// routing headers can never reach sandbox code.
var sensitivePreviewInboundHeaders = []string{
	"Cookie",
	"Authorization",
	"Proxy-Authorization",
	"X-Ton618-Csrf",
	"X-Api-Key",
	"X-Workspace-Id",
	"X-Ton618-Acting-Thread",
	"X-Ton618-Acting-Turn",
	"E2b-Traffic-Access-Token",
	"E2b-Sandbox-Id",
	"E2b-Sandbox-Port",
	"Forwarded",
	"X-Forwarded-For",
	"X-Forwarded-Host",
	"X-Forwarded-Proto",
	"X-Real-Ip",
}

// hopByHopHeaders are RFC 7230 hop-by-hop headers stripped on reverse-proxy hops.
var hopByHopHeaders = []string{
	"Connection",
	"Keep-Alive",
	"Proxy-Authenticate",
	"Proxy-Authorization",
	"Te",
	"Trailer",
	"Transfer-Encoding",
	"Upgrade",
}

func stripPreviewRequestHeaders(h http.Header) {
	for _, k := range sensitivePreviewInboundHeaders {
		h.Del(k)
	}
}

func stripHopByHopHeaders(h http.Header) {
	if conn := h.Get("Connection"); conn != "" {
		for _, tok := range strings.Split(conn, ",") {
			if name := strings.TrimSpace(tok); name != "" {
				h.Del(name)
			}
		}
	}
	for _, k := range hopByHopHeaders {
		h.Del(k)
	}
}

// safePreviewOutboundHeaders is an explicit ALLOWLIST (M-3) of benign upstream response headers
// permitted to pass from a sandbox HTTP server to browsers. Every other header — including
// Set-Cookie, Set-Cookie2, Link, Refresh, Clear-Site-Data, Access-Control-*, Service-Worker-Allowed,
// upstream CSP/XFO/HSTS, Report-To, NEL, and internal routing tokens — is dropped by default.
var safePreviewOutboundHeaders = map[string]bool{
	"Accept-Ranges":       true,
	"Content-Disposition": true,
	"Content-Encoding":    true,
	"Content-Language":    true,
	"Content-Length":      true,
	"Content-Range":       true,
	"Content-Type":        true,
	"Etag":                true,
	"Last-Modified":       true,
	"Vary":                true,
	"X-Request-Id":        true,
}

// copySafePreviewResponseHeaders copies ONLY allowlisted benign headers from src to dst.
func copySafePreviewResponseHeaders(dst, src http.Header) {
	for k, vals := range src {
		canon := http.CanonicalHeaderKey(k)
		if !safePreviewOutboundHeaders[canon] {
			continue
		}
		for _, v := range vals {
			if strings.ContainsAny(v, "\r\n") {
				continue
			}
			dst.Add(canon, v)
		}
	}
}

// mandatoryForbiddenOutboundHeaders are ALWAYS stripped by previewHeaderWriter as defense-in-depth
// on every response emitted under `/sandbox-preview/*` (even non-proxied errors/redirects).
var mandatoryForbiddenOutboundHeaders = []string{
	"Set-Cookie",
	"Set-Cookie2",
	"Link",
	"Refresh",
	"Clear-Site-Data",
	"Access-Control-Allow-Credentials",
	"Content-Security-Policy-Report-Only",
	"Service-Worker-Allowed",
	"E2b-Traffic-Access-Token",
	"E2b-Sandbox-Id",
	"E2b-Sandbox-Port",
}

// enforcePreviewSecurityHeaders stamps mandatory opaque-origin CSP sandbox isolation and
// no-cache/no-index headers on h. allowCORS should be true ONLY for visibility == "link" previews.
func enforcePreviewSecurityHeaders(h http.Header, allowCORS bool) {
	for _, k := range mandatoryForbiddenOutboundHeaders {
		h.Del(k)
	}
	h.Del("Access-Control-Allow-Origin")
	h.Set("Content-Security-Policy", PreviewSandboxCSP)
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Cache-Control", "private, no-store")
	if allowCORS {
		h.Set("Access-Control-Allow-Origin", "*")
	}
}

// previewSandboxHeadersMiddleware guarantees EVERY non-WebSocket-upgrade response emitted under
// `/sandbox-preview/*` (200 awake, 302 asleep redirect, 401/403/404/429/502/503 errors) carries
// PreviewSandboxCSP (opaque null origin without allow-same-origin), Cache-Control: private, no-store,
// and zero cookie/Link/CORS-credentials headers (M-1).
func previewSandboxHeadersMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(&previewHeaderWriter{ResponseWriter: w}, r)
	})
}

// previewRecoverMiddleware runs INSIDE previewSandboxHeadersMiddleware so any panic inside a
// preview handler is caught and answered with 500 carrying PreviewSandboxCSP + no-store (M-4),
// rather than bubbling out to chi's outer Recoverer.
func previewRecoverMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler {
					panic(rec)
				}
				enforcePreviewSecurityHeaders(w.Header(), false)
				writeError(w, http.StatusInternalServerError, "preview_internal_error", "preview request failed")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// previewUpgradeResponseHeaders returns the mandatory security headers stamped directly onto the
// WebSocket `101 Switching Protocols` handshake response (M-4).
func previewUpgradeResponseHeaders() http.Header {
	h := http.Header{}
	enforcePreviewSecurityHeaders(h, false)
	return h
}

type previewHeaderWriter struct {
	http.ResponseWriter
	done bool
}

func (w *previewHeaderWriter) apply() {
	if w.done {
		return
	}
	w.done = true
	h := w.ResponseWriter.Header()
	for _, k := range mandatoryForbiddenOutboundHeaders {
		h.Del(k)
	}
	h.Set("Content-Security-Policy", PreviewSandboxCSP)
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Cache-Control", "private, no-store")
}

func (w *previewHeaderWriter) WriteHeader(code int) {
	w.apply()
	w.ResponseWriter.WriteHeader(code)
}

func (w *previewHeaderWriter) Write(b []byte) (int, error) {
	if !w.done {
		w.apply()
	}
	return w.ResponseWriter.Write(b)
}

func (w *previewHeaderWriter) Flush() {
	w.apply()
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *previewHeaderWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("preview headers: response does not support hijacking")
	}
	w.done = true
	return h.Hijack()
}

func (w *previewHeaderWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// validateAndRewritePreviewRedirect enforces strict redirect safety (M-2):
//   - Permits ONLY relative paths (never protocol-relative `//...`, never `..` escape) and
//     absolute HTTP(S) URLs whose host matches the validated upstream sandbox endpoint.
//   - Rejects external URLs (`https://evil.example/`), protocol-relative (`//evil.example/`),
//     backslashes, control chars, and non-HTTP schemes (`javascript:`, `data:`, `blob:`, `file:`)
//     by returning ("", false) so the proxy replies with a local sandboxed 502 instead of an open redirect.
func validateAndRewritePreviewRedirect(loc, token, upstreamHost string, port int) (string, bool) {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return "", true
	}
	for _, r := range loc {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	if strings.ContainsRune(loc, '\\') || strings.HasPrefix(loc, "//") {
		return "", false
	}

	prefix := "/sandbox-preview/" + token
	u, err := url.Parse(loc)
	if err != nil {
		return "", false
	}

	// Absolute URL with scheme: allow ONLY http/https matching the validated upstream sandbox host.
	if u.Scheme != "" {
		scheme := strings.ToLower(u.Scheme)
		if (scheme != "http" && scheme != "https") || u.Host == "" || u.User != nil {
			return "", false
		}
		host := strings.ToLower(u.Host)
		portStr := strconv.Itoa(port)
		isLocalUpstream := host == "localhost:"+portStr ||
			host == "127.0.0.1:"+portStr ||
			host == "[::1]:"+portStr ||
			host == "0.0.0.0:"+portStr ||
			(port == 80 && (host == "localhost" || host == "127.0.0.1")) ||
			(upstreamHost != "" && strings.EqualFold(host, upstreamHost))
		if !isLocalUpstream {
			return "", false
		}
		p := u.EscapedPath()
		if p == "" {
			p = "/"
		}
		if hasDotDotSegment(p) {
			return "", false
		}
		rewritten := prefix + p
		if u.RawQuery != "" {
			rewritten += "?" + u.RawQuery
		}
		if u.Fragment != "" {
			rewritten += "#" + u.Fragment
		}
		return rewritten, true
	}

	// Scheme-less URL with a host (e.g. `//host`) is already rejected above, double-check u.Host.
	if u.Host != "" {
		return "", false
	}
	if hasDotDotSegment(u.Path) {
		return "", false
	}

	// Root-relative path (`/dashboard?x=1`): scope strictly under `/sandbox-preview/<token>`.
	if strings.HasPrefix(loc, "/") {
		if loc == prefix || strings.HasPrefix(loc, prefix+"/") || strings.HasPrefix(loc, prefix+"?") || strings.HasPrefix(loc, prefix+"#") {
			return loc, true
		}
		return prefix + loc, true
	}

	// Safe relative path (`next`, `./done`, `?tab=2`, `#section`) stays under current preview path.
	return loc, true
}

func hasDotDotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}
