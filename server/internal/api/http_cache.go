package api

import (
	"encoding/hex"
	"io"
	"net/http"
	"strings"
	"time"
)

// Browser caching policies (TON-93). Pick by whether a URL's bytes can ever change:
//
//   - cacheImmutablePrivate: the URL names fixed bytes (an uploaded attachment id, a Lark file
//     key). The browser keeps it for a year and never asks again. private: the response is
//     per-user and authenticated, so no shared cache (Cloudflare) may store it.
//   - cacheRevalidatePrivate: the bytes behind the URL can change (an image file on a device).
//     The browser keeps the copy but asks every time; a matching ETag gets an empty 304.
//   - cacheImmutablePublic: content-hashed public build assets (the web app's /assets/*).
//   - cacheRevalidate: unhashed public documents (index.html, favicon) that a deploy replaces.
//   - cacheNoStore: errors, auth failures and JSON answers. Never kept anywhere.
const (
	cacheImmutablePrivate  = "private, max-age=31536000, immutable"
	cacheRevalidatePrivate = "private, no-cache"
	cacheImmutablePublic   = "public, max-age=31536000, immutable"
	cacheRevalidate        = "no-cache"
	cacheNoStore           = "no-store"
)

// strongETag quotes a sha256 hex digest (or another opaque token of safe characters) as a
// strong entity tag.
func strongETag(token string) string {
	return `"` + token + `"`
}

// isSHA256Hex reports whether s is a lowercase hex sha256 digest.
func isSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil && strings.ToLower(s) == s
}

// setCacheHeaders sets Cache-Control and the validators of a cacheable response. A zero modtime
// omits Last-Modified.
func setCacheHeaders(w http.ResponseWriter, cacheControl, etag string, modtime time.Time) {
	h := w.Header()
	h.Set("Cache-Control", cacheControl)
	if etag != "" {
		h.Set("ETag", etag)
	}
	if !modtime.IsZero() && modtime.Unix() > 0 {
		h.Set("Last-Modified", modtime.UTC().Format(http.TimeFormat))
	}
}

// requestNotModified evaluates If-None-Match (weak comparison, RFC 9110 13.1.2) and, only when
// that header is absent, If-Modified-Since. Handlers call it after the access check and before
// reading the content, so a revalidation costs no blob read and no download.
func requestNotModified(r *http.Request, etag string, modtime time.Time) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if inm := r.Header.Get("If-None-Match"); inm != "" {
		return matchesIfNoneMatch(inm, etag)
	}
	ims := r.Header.Get("If-Modified-Since")
	if ims == "" || modtime.IsZero() || modtime.Unix() <= 0 {
		return false
	}
	t, err := http.ParseTime(ims)
	if err != nil {
		return false
	}
	return !modtime.Truncate(time.Second).After(t)
}

// matchesIfNoneMatch implements RFC 9110 weak ETag comparison for comma-separated lists and "*".
func matchesIfNoneMatch(header, etag string) bool {
	if strings.TrimSpace(header) == "" || etag == "" {
		return false
	}
	target := strings.TrimPrefix(strings.TrimSpace(etag), "W/")
	for _, raw := range strings.Split(header, ",") {
		tok := strings.TrimSpace(raw)
		if tok == "*" {
			return true
		}
		if strings.TrimPrefix(tok, "W/") == target {
			return true
		}
	}
	return false
}

// writeNotModified answers 304 with the Cache-Control and validators already set on w, and
// without representation headers (RFC 9110 15.4.5).
func writeNotModified(w http.ResponseWriter) {
	h := w.Header()
	h.Del("Content-Type")
	h.Del("Content-Length")
	h.Del("Content-Encoding")
	h.Del("Content-Disposition")
	if h.Get("ETag") != "" {
		h.Del("Last-Modified")
	}
	w.WriteHeader(http.StatusNotModified)
}

// noStoreOnError wraps a writer handed to http.ServeContent, whose own error replies (416 for a
// bad Range, 412 for If-Match) drop our Cache-Control: they must not be stored either.
type noStoreOnError struct {
	http.ResponseWriter
}

func (w noStoreOnError) WriteHeader(code int) {
	if code >= http.StatusBadRequest {
		forbidCaching(w.Header())
		w.Header().Del("Content-Disposition")
	}
	w.ResponseWriter.WriteHeader(code)
}

// ReadFrom keeps the server's sendfile path for large downloads (the embedded interface alone
// would hide it from io.Copy).
func (w noStoreOnError) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(w.ResponseWriter, r)
}

// noStoreByDefault keeps a JSON answer off the browser's disk unless its handler named a rule.
// Without one, Chrome stored every answer, whole chats included, and never used the copy (TON-365).
func noStoreByDefault(h http.Header) {
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", cacheNoStore)
	}
}

// forbidCaching marks an error response no-store and drops any validators a handler set before
// it failed, so a browser never keeps a 4xx/5xx (e.g. a 404 or "device offline" for an image)
// in place of the real content.
func forbidCaching(h http.Header) {
	h.Set("Cache-Control", cacheNoStore)
	h.Del("ETag")
	h.Del("Last-Modified")
	h.Del("Expires")
}
