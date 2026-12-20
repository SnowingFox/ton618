package api

import (
	"bufio"
	"errors"
	"net"
	"net/http"
	"strings"
)

// Browser security headers on ton618-server's responses (review INF-5). The same set as the Next
// apps (packages/ui/lib/security-headers.mjs; keep the two in step): /api, /ws, /gateway, the
// OAuth and integration pages, and the static SPA (TON618_WEB_DIST) all get them.
//
//   - Strict-Transport-Security on https: TLS here, X-Forwarded-Proto: https from the tunnel, or a
//     server whose TON618_PUBLIC_URL is https (browsers ignore the header over plain http anyway,
//     so a local http server never pins localhost).
//   - X-Content-Type-Options: nosniff, Referrer-Policy: strict-origin-when-cross-origin.
//   - X-Frame-Options: DENY and an enforced CSP of frame-ancestors 'none': nothing frames this
//     server's pages (the app's file previews are sandboxed srcdoc iframes, never a URL here).
//   - The candidate full CSP as Content-Security-Policy-Report-Only on HTML responses.
//
// A handler that sets its own Content-Security-Policy (attachments, thread images and the Lark
// bind page use "sandbox") keeps it unchanged, and gets no report-only policy.

const (
	hstsValue          = "max-age=31536000; includeSubDomains"
	cspFrameAncestors  = "frame-ancestors 'none'"
	cspReportOnlyValue = "default-src 'self'; script-src 'self' 'unsafe-inline'; style-src 'self' 'unsafe-inline'; " +
		"img-src 'self' data: blob: https://avatars.githubusercontent.com https://*.googleusercontent.com; " +
		"font-src 'self' data:; connect-src 'self'; media-src 'self' blob: data:; worker-src 'self' blob:; " +
		"frame-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"
)

// securityHeaders is the router middleware that adds the headers above. publicHTTPS: the
// server's public URL is https, so HSTS goes on every response.
func securityHeaders(publicHTTPS bool) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(&securityHeaderWriter{ResponseWriter: w, https: publicHTTPS || requestIsHTTPS(r)}, r)
		})
	}
}

// requestIsHTTPS: TLS on this connection, or the tunnel's X-Forwarded-Proto. Spoofing it only
// adds HSTS to the spoofer's own response.
func requestIsHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	proto, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Proto"), ",")
	return strings.EqualFold(strings.TrimSpace(proto), "https")
}

// securityHeaderWriter sets the headers just before the status line goes out, so a handler's own
// Content-Security-Policy and the final Content-Type are known.
type securityHeaderWriter struct {
	http.ResponseWriter
	https bool
	done  bool
}

func (w *securityHeaderWriter) apply() {
	if w.done {
		return
	}
	w.done = true
	h := w.ResponseWriter.Header()
	if w.https {
		h.Set("Strict-Transport-Security", hstsValue)
	}
	h.Set("X-Content-Type-Options", "nosniff")
	if h.Get("Referrer-Policy") == "" {
		h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	}
	if h.Get("X-Frame-Options") == "" {
		h.Set("X-Frame-Options", "DENY")
	}
	if h.Get("Content-Security-Policy") != "" {
		// The handler's own policy (sandbox on user files) stays as it is; X-Frame-Options still
		// refuses framing, and a user's file is not our document to report on.
		return
	}
	h.Set("Content-Security-Policy", cspFrameAncestors)
	if strings.HasPrefix(strings.ToLower(h.Get("Content-Type")), "text/html") {
		h.Set("Content-Security-Policy-Report-Only", cspReportOnlyValue)
	}
}

func (w *securityHeaderWriter) WriteHeader(code int) {
	w.apply()
	w.ResponseWriter.WriteHeader(code)
}

func (w *securityHeaderWriter) Write(b []byte) (int, error) {
	if !w.done {
		if w.ResponseWriter.Header().Get("Content-Type") == "" {
			// What net/http would sniff, so the HTML check sees it.
			w.ResponseWriter.Header().Set("Content-Type", http.DetectContentType(b))
		}
		w.apply()
	}
	return w.ResponseWriter.Write(b)
}

// Hijack hands the connection to WebSocket upgrades (gorilla/websocket type-asserts
// http.Hijacker on the writer itself; it does not follow Unwrap).
func (w *securityHeaderWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	h, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("security headers: response does not support hijacking")
	}
	w.done = true // the upgrade writes its own status line
	return h.Hijack()
}

// Unwrap lets http.ResponseController reach the underlying writer (deadlines, Flush).
func (w *securityHeaderWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// Flush keeps streaming responses streaming.
func (w *securityHeaderWriter) Flush() {
	w.apply()
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
