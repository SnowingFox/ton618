package api

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"html"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/kv"
)

// OAuth round trips (GitHub and Google sign-in, GitHub connect/install) are bound to the
// browser that started them (TON-117). The KV state alone only says who started a round trip:
// anyone who obtains its URL could finish it in their own browser. That gives login CSRF on
// sign-in, and on connect it puts the finisher's GitHub token on the starter's account.
//
// Starting a round trip sets a short-lived HttpOnly, SameSite=Lax cookie holding a random
// nonce and stores only the nonce's hash with the state. The callback (a top-level GET from
// github.com or accounts.google.com, so the Lax cookie rides along) requires the cookie to
// match before it exchanges anything. Each state has its own cookie name, so two round trips
// in two tabs don't clobber each other. The connect/install flow also requires the browser's
// signed-in galaxia user to be the user who started it (browserUserID).

const oauthBindCookiePrefix = "galaxia_oauth_"

// legacyOAuthBindCookiePrefix / legacyOAuthBindSalt are the pre-rename (TON-187) cookie name:
// a sign-in round trip started before the upgrade still matches.
const (
	legacyOAuthBindCookiePrefix = "ton618_oauth_"
	legacyOAuthBindSalt         = "ton618-oauth-browser:"
)

// oauthBindCookieName is the cookie that binds state to a browser.
func oauthBindCookieName(state string) string {
	sum := sha256.Sum256([]byte("galaxia-oauth-browser:" + state))
	return oauthBindCookiePrefix + hex.EncodeToString(sum[:8])
}

// legacyOAuthBindCookieName is the pre-rename (TON-187) cookie name for state.
func legacyOAuthBindCookieName(state string) string {
	sum := sha256.Sum256([]byte(legacyOAuthBindSalt + state))
	return legacyOAuthBindCookiePrefix + hex.EncodeToString(sum[:8])
}

func oauthBindHash(nonce string) string {
	sum := sha256.Sum256([]byte(nonce))
	return hex.EncodeToString(sum[:])
}

// secureCookies reports whether cookies set on r's response should be Secure (https).
func (s *Server) secureCookies(r *http.Request) bool {
	return r.TLS != nil || strings.HasPrefix(strings.ToLower(s.cfg.PublicURL), "https://") ||
		strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// bindOAuthBrowser sets the binding cookie for state on w and returns the hash to store
// with the state.
func (s *Server) bindOAuthBrowser(w http.ResponseWriter, r *http.Request, state string, ttl time.Duration) string {
	nonce := randomHex(32)
	http.SetCookie(w, &http.Cookie{Name: oauthBindCookieName(state), Value: nonce, Path: "/api/",
		MaxAge: max(int(ttl/time.Second), 1), HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: s.secureCookies(r)})
	return oauthBindHash(nonce)
}

// oauthBrowserMatches reports whether r carries state's binding cookie with the nonce whose
// hash is want, and clears the cookie (the state is single use either way).
func (s *Server) oauthBrowserMatches(w http.ResponseWriter, r *http.Request, state, want string) bool {
	name, legacyName := oauthBindCookieName(state), legacyOAuthBindCookieName(state)
	for _, n := range []string{name, legacyName} {
		http.SetCookie(w, &http.Cookie{Name: n, Value: "", Path: "/api/", MaxAge: -1, HttpOnly: true,
			SameSite: http.SameSiteLaxMode, Secure: s.secureCookies(r)})
	}
	if want == "" {
		return false
	}
	for _, n := range []string{name, legacyName} {
		c, err := r.Cookie(n)
		if err != nil || c.Value == "" {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(oauthBindHash(c.Value)), []byte(want)) == 1 {
			return true
		}
	}
	return false
}

// browserUserID is the signed-in human behind a request on a public route ("" when none): a
// session, or the local owner in local mode (the Vite dev proxy adds the local secret on this
// computer). API keys, turn and node tokens never count. Browsers add no Authorization header
// to a navigation, so a link opened in someone else's browser only ever brings their cookies.
func (s *Server) browserUserID(r *http.Request) string {
	if s.auth == nil {
		return ""
	}
	p, err := s.auth.Resolve(r)
	if err != nil {
		return ""
	}
	p = untrustedListenerPrincipal(r, p)
	switch {
	case p.Kind == auth.PrincipalUser && p.APIKeyID == "":
		return p.UserID
	case p.Kind == auth.PrincipalLocalOwner && s.cfg.AuthMode != "jwt":
		if p.UserID != "" {
			return p.UserID
		}
		return s.userID
	}
	return ""
}

// takeFlowValue reads and deletes a single-use flow value in one step when the store can
// (kv.ValueTaker), so a state or one-time code can't be redeemed twice concurrently.
func (s *Server) takeFlowValue(ctx context.Context, key string) ([]byte, bool, error) {
	vs := s.kvValues()
	if t, ok := vs.(kv.ValueTaker); ok {
		return t.TakeValue(ctx, key)
	}
	raw, ok, err := vs.GetValue(ctx, key)
	if err == nil && ok {
		_ = vs.DeleteValue(ctx, key)
	}
	return raw, ok, err
}

// publicBrowserPostOK applies checkCSRF's browser rules to a public POST that signs a
// browser in (no principal yet, so the auth middleware skipped them): no cross-site
// requests, no foreign Origin, JSON only. Otherwise a page on another site could post a
// form that signs the visitor into the attacker's account (login CSRF). Writes 403 and
// returns false on refusal.
func (s *Server) publicBrowserPostOK(w http.ResponseWriter, r *http.Request) bool {
	reason := ""
	ct := r.Header.Get("Content-Type")
	switch {
	case strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site"):
		reason = "cross-site request"
	case r.Header.Get("Origin") != "" && !config.AllowedAppOrigin(r.Header.Get("Origin"), s.cfg.PublicURL, s.cfg.AllowedOrigins):
		reason = "origin " + r.Header.Get("Origin") + " is not an app origin"
	case ct != "" && !isJSONContentType(ct):
		reason = "requests must send Content-Type: application/json"
	case ct == "" && hasBody(r) && fromBrowser(r):
		reason = "requests must send Content-Type: application/json"
	}
	if reason == "" {
		return true
	}
	s.auditDenied(r, auth.Principal{Kind: auth.PrincipalAnonymous}, "csrf: "+reason)
	writeError(w, http.StatusForbidden, "csrf_rejected", reason)
	return false
}

// writeCalmPage answers a browser navigation with a short plain page (no app shell needed).
func writeCalmPage(w http.ResponseWriter, status int, title, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", cacheNoStore)
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Galaxia</title>`+
		`<body style="font:14px/1.5 system-ui;margin:4rem auto;max-width:32rem;padding:0 1rem;color:#222"><h1 style="font-size:16px;font-weight:600;margin:0 0 .5rem">%s</h1><p style="margin:0">%s</p></body>`,
		html.EscapeString(title), html.EscapeString(msg))
}
