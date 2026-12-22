package api

// publicAPIPaths need no principal: health checks, unauthenticated pairing, sign-in endpoints,
// and Stripe webhook (verified via HMAC signature inside handler).
var publicAPIPaths = map[string]bool{
	"/api/health":                true,
	"/api/devices/pair/start":    true,
	"/api/devices/pair/poll":     true,
	"/api/auth/github/login":     true,
	"/api/auth/github/callback":  true,
	"/api/auth/google/login":     true,
	"/api/auth/google/callback":  true,
	"/api/auth/sso/login":        true,
	"/api/auth/sso/callback":     true,
	"/api/auth/email/start":      true,
	"/api/auth/email/verify":     true,
	"/api/auth/password/login":   true, // 404 unless TON618_PASSWORD_SIGNIN (not mounted)
	"/api/auth/desktop/exchange": true,
	"/api/auth/cli/exchange":     true,
	"/api/auth/logout":           true,
	"/api/auth/clear-cache":      true, // the browser empties its own cache; no session left by then
	"/api/auth/providers":        true,
	"/api/desktop/download":      true, // where this server's desktop app comes from (TON-190)
	"/api/daemon/release":        true, // the daemon build devices update to (TON-198)
	// The linux agent a cloud sandbox downloads when its template has none (TON-203): a release
	// binary, no secret.
	"/api/cloud/agent/ton618-daemon": true,
	"/api/webhooks/stripe":           true,
	// GitHub returns here from authorize/install pages; a single-use KV state, the browser's
	// binding cookie and its session bind the flow (TON-117).
	"/api/integrations/github/callback": true,
	// The browser leg of a connect: checks the session itself (sign in first, or refuse).
	"/api/integrations/github/handoff": true,
	// Verified with X-Hub-Signature-256 inside the handler.
	"/api/webhooks/github": true,
}
