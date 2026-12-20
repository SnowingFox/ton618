package api

import (
	"crypto/rand"
	"errors"
	"fmt"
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
	// PreviewSandboxCSP enforces opaque-origin isolation on every proxied or static preview
	// response. Crucially, `allow-same-origin` and `allow-top-navigation` are OMITTED so
	// untrusted preview HTML/JS executes in a unique `null` origin and cannot read ton618
	// cookies, localStorage, sessionStorage, or call `/api/*` with credentials.
	PreviewSandboxCSP = "sandbox allow-scripts allow-forms allow-popups allow-downloads allow-modals allow-pointer-lock; frame-ancestors 'self'"
)

const previewTokenAlphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"

// forbiddenPreviewPorts are internal infrastructure / daemon / desktop / host-relay ports that
// agents must NEVER be allowed to expose via sandbox previews (defense-in-depth at both creation
// and proxy time).
var forbiddenPreviewPorts = map[int]string{
	22:               "SSH",
	sandbox.EnvdPort: "sandbox envd control plane",
	5900:             "VNC desktop",
	6080:             "desktop websockify",
	18618:            "host API relay",
	18873:            "host rsync relay",
	18443:            "host TLS relay",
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
// Allows port 80 and unprivileged ports 1024..65535 except the hard-denied internal ports.
func ValidatePreviewPort(port int) error {
	if port <= 0 || port > 65535 {
		return fmt.Errorf("port must be 80 or between 1024 and 65535 (got %d)", port)
	}
	if reason, denied := forbiddenPreviewPorts[port]; denied {
		return fmt.Errorf("port %d is reserved (%s) and cannot be exposed", port, reason)
	}
	if port != 80 && port < 1024 {
		return fmt.Errorf("privileged port %d cannot be exposed; use port 80 or 1024-65535", port)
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
	// Reject explicit traversal segments before path.Clean collapses them.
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
// E2B routing headers can never reach sandbox code.
var sensitivePreviewInboundHeaders = []string{
	"Cookie",
	"Authorization",
	"Proxy-Authorization",
	"X-Ton618-Csrf",
	"X-Api-Key",
	"X-Workspace-Id",
	"X-Ton618-Acting-Thread",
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

// stripPreviewRequestHeaders deletes sensitive app/auth/routing headers from h.
func stripPreviewRequestHeaders(h http.Header) {
	for _, k := range sensitivePreviewInboundHeaders {
		h.Del(k)
	}
}

// stripHopByHopHeaders removes RFC 7230 hop-by-hop headers and any header listed in Connection.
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

// sensitivePreviewOutboundHeaders are stripped from sandbox responses so untrusted preview servers
// can never set cookies on the ton618 domain, clear app storage, claim credentials-allowed CORS,
// relax CSP/framing, register root-scoped Service Workers, or echo internal E2B routing tokens.
var sensitivePreviewOutboundHeaders = []string{
	"Set-Cookie",
	"Clear-Site-Data",
	"Access-Control-Allow-Credentials",
	"Access-Control-Allow-Origin",
	"Access-Control-Allow-Headers",
	"Access-Control-Allow-Methods",
	"Access-Control-Expose-Headers",
	"Content-Security-Policy",
	"Content-Security-Policy-Report-Only",
	"X-Frame-Options",
	"X-Powered-By",
	"Server",
	"E2b-Traffic-Access-Token",
	"E2b-Sandbox-Id",
	"E2b-Sandbox-Port",
	"Report-To",
	"Nel",
	"Service-Worker-Allowed",
}

// sanitizePreviewResponseHeaders removes unsafe upstream headers and applies mandatory
// opaque-origin CSP sandbox isolation and no-cache/no-index headers.
// allowCORS should be true ONLY for visibility == "link" previews so the sandboxed (Origin: null)
// page can fetch() its own relative sub-paths under /sandbox-preview/<token>/* without credentials.
func sanitizePreviewResponseHeaders(h http.Header, allowCORS bool) {
	for _, k := range sensitivePreviewOutboundHeaders {
		h.Del(k)
	}
	h.Set("Content-Security-Policy", PreviewSandboxCSP)
	h.Set("X-Frame-Options", "SAMEORIGIN")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Robots-Tag", "noindex, nofollow")
	h.Set("Cache-Control", "private, no-store")
	if allowCORS {
		// Strictly wildcard without Access-Control-Allow-Credentials so browsers never attach
		// credentials while allowing sandboxed opaque-origin documents to fetch their own assets/APIs.
		h.Set("Access-Control-Allow-Origin", "*")
	}
}

// rewritePreviewRedirect rewrites root-relative or sandbox-local Location headers so redirects
// stay scoped inside /sandbox-preview/<token> instead of escaping onto the ton618 app origin.
func rewritePreviewRedirect(loc, token, upstreamHost string, port int) string {
	loc = strings.TrimSpace(loc)
	if loc == "" {
		return ""
	}
	prefix := "/sandbox-preview/" + token
	if strings.HasPrefix(loc, prefix+"/") || loc == prefix {
		return loc
	}
	// Root-relative path (`/dashboard`, `/app?x=1`), but never protocol-relative (`//evil.com`).
	if strings.HasPrefix(loc, "/") && !strings.HasPrefix(loc, "//") {
		return prefix + loc
	}
	u, err := url.Parse(loc)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return loc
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
		return loc
	}
	p := u.EscapedPath()
	if p == "" {
		p = "/"
	}
	rewritten := prefix + p
	if u.RawQuery != "" {
		rewritten += "?" + u.RawQuery
	}
	if u.Fragment != "" {
		rewritten += "#" + u.Fragment
	}
	return rewritten
}
