package config

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/cors"
)

// appOriginPatterns are the browser origins of the app's own clients: the Web SPA served by
// the server or Vite on this computer (any port), the Electron renderer (app://, file://).
var appOriginPatterns = []string{
	"http://localhost:*",
	"http://127.0.0.1:*",
	"https://localhost:*",
	"https://127.0.0.1:*",
	"app://*",
	"file://*",
}

// AllowedAppOrigin reports whether origin is one of the app's own clients: appOriginPatterns
// or any configured public/allowed origin (comma-separated URLs accepted). An empty origin is
// not a browser and is not judged here. Origin "null" (sandboxed iframes, data: URLs) is never
// allowed: Electron strips Origin on local ws:// upgrades in apps/desktop/src/main/index.ts.
func AllowedAppOrigin(origin string, allowed ...string) bool {
	origin = strings.TrimRight(strings.TrimSpace(origin), "/")
	if origin == "" || origin == "null" {
		return false
	}
	for _, entry := range allowed {
		for _, part := range strings.Split(entry, ",") {
			if pub := strings.TrimSpace(part); pub != "" {
				if u, err := url.Parse(pub); err == nil && u.Scheme != "" && u.Host != "" && strings.EqualFold(origin, u.Scheme+"://"+u.Host) {
					return true
				}
			}
		}
	}
	u, err := url.Parse(origin)
	if err != nil || u.Scheme == "" {
		return false
	}
	switch strings.ToLower(u.Scheme) {
	case "app", "file":
		return true
	case "http", "https":
		host := strings.ToLower(u.Hostname())
		return (host == "localhost" || host == "127.0.0.1") && u.Path == "" && u.User == nil
	}
	return false
}

// CORSHandler returns chi CORS middleware configured for local Web SPA and Electron Desktop
// clients, plus any configured public/allowed origins (each entry may be comma-separated).
func CORSHandler(publicURL ...string) func(http.Handler) http.Handler {
	origins := append([]string{}, appOriginPatterns...)
	for _, entry := range publicURL {
		for _, part := range strings.Split(entry, ",") {
			if u, err := url.Parse(strings.TrimSpace(part)); err == nil && u.Scheme != "" && u.Host != "" {
				origins = append(origins, u.Scheme+"://"+u.Host)
			}
		}
	}
	return cors.Handler(cors.Options{
		AllowedOrigins: origins,
		AllowedMethods: []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		// X-Ton618-* entries are the pre-rename (TON-187) names, still accepted from older clients.
		AllowedHeaders: []string{"Accept", "Authorization", "Content-Type", "X-Requested-With", "X-Workspace-ID",
			"X-Galaxia-CSRF", "X-Ton618-CSRF", "X-Galaxia-Acting-Thread", "X-Ton618-Acting-Thread", "Idempotency-Key"},
		ExposedHeaders: []string{"Link", "X-Galaxia-Request-Id", "X-Ton618-Request-Id",
			"X-Galaxia-Mock-Session", "X-Ton618-Mock-Session", "X-Galaxia-Sync-Changed", "X-Ton618-Sync-Changed"},
		AllowCredentials: true,
		MaxAge:           300,
	})
}

// WebSocketOriginChecker is a websocket.Upgrader CheckOrigin: an empty Origin (daemons, the galaxia
// CLI, other non-browser clients) or an app origin (AllowedAppOrigin) passes; any other web
// page is refused, so a site the user visits cannot open sockets to this server with the
// user's cookies. publicURL returns the configured public URL ("" when none).
func WebSocketOriginChecker(publicURL func() string) func(r *http.Request) bool {
	return func(r *http.Request) bool {
		origin := strings.TrimSpace(r.Header.Get("Origin"))
		if origin == "" {
			return true
		}
		pub := ""
		if publicURL != nil {
			pub = publicURL()
		}
		return AllowedAppOrigin(origin, pub)
	}
}
