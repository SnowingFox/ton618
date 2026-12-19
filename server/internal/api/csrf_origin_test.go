package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
)

// Mutating /api calls authenticated by an ambient credential (cookie, trusted loopback peer)
// must look like the app's own JSON fetches; bearer-token callers are unaffected.
func TestCSRFOnAmbientLocalOwner(t *testing.T) {
	f := newListenerFixtureWith(t, config.LocalTrustLoopback)
	for _, tc := range []struct {
		name    string
		headers map[string]string
		body    string
		cookie  bool
		bearer  bool
		want    int
	}{
		{"app json fetch", map[string]string{"Content-Type": "application/json", "Origin": "http://127.0.0.1:5178", "Sec-Fetch-Site": "same-origin"}, `{"name":"k"}`, false, false, 201},
		{"sandboxed iframe null origin rejected", map[string]string{"Content-Type": "application/json", "Origin": "null"}, `{"name":"k"}`, false, false, 403},
		{"curl on host without content type", nil, `{"name":"k"}`, false, false, 201},
		{"cross-site form", map[string]string{"Content-Type": "application/x-www-form-urlencoded", "Origin": "https://evil.example", "Sec-Fetch-Site": "cross-site"}, `name=k`, false, false, 403},
		{"cross-site text/plain", map[string]string{"Content-Type": "text/plain", "Sec-Fetch-Site": "cross-site"}, `{"name":"k"}`, true, false, 403},
		{"foreign origin json", map[string]string{"Content-Type": "application/json", "Origin": "https://evil.example"}, `{"name":"k"}`, false, false, 403},
		{"same-site text/plain", map[string]string{"Content-Type": "text/plain"}, `{"name":"k"}`, false, false, 403},
		{"cookie, typeless body from a browser", map[string]string{"Sec-Fetch-Mode": "no-cors"}, `{"name":"k"}`, true, false, 403},
		{"bearer secret, any content type", map[string]string{"Content-Type": "text/plain", "Origin": "https://evil.example"}, `{"name":"k"}`, false, true, 201},
	} {
		req := httptest.NewRequest("POST", "/api/api-keys", strings.NewReader(tc.body))
		req.RemoteAddr = "127.0.0.1:40000"
		req.Host = "127.0.0.1:8661"
		for k, v := range tc.headers {
			req.Header.Set(k, v)
		}
		if tc.cookie {
			req.AddCookie(&http.Cookie{Name: auth.LocalSecretCookie, Value: f.localSecret})
		}
		if tc.bearer {
			req.Header.Set("Authorization", "Bearer "+f.localSecret)
		}
		rec := httptest.NewRecorder()
		f.main.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s: %d want %d (%s)", tc.name, rec.Code, tc.want, rec.Body)
		}
	}
}

func TestAllowedAppOrigin(t *testing.T) {
	for origin, want := range map[string]bool{
		"http://127.0.0.1:5178":       true,
		"http://localhost:8618":       true,
		"https://localhost":           true,
		"app://galaxia":                true,
		"file://":                     true,
		"null":                        false,
		"https://galaxia.example.com":     true, // the configured public URL
		"https://evil.example":        false,
		"http://127.0.0.1.evil.com":   false,
		"http://host.docker.internal": false,
		"http://192.168.5.2:8618":     false,
	} {
		if got := config.AllowedAppOrigin(origin, "https://galaxia.example.com/"); got != want {
			t.Errorf("AllowedAppOrigin(%q) = %v want %v", origin, got, want)
		}
	}
}

// Browsers on other sites cannot open the client or node sockets; non-browser clients (no
// Origin) and the app's origins can.
func TestWebSocketOriginCheck(t *testing.T) {
	f := newListenerFixture(t)
	ts := httptest.NewServer(f.main)
	t.Cleanup(ts.Close)
	base := "ws" + strings.TrimPrefix(ts.URL, "http")
	for _, tc := range []struct {
		name, path, origin string
		want               int
	}{
		{"events no origin", "/ws/events", "", 101},
		{"events app origin", "/ws/events", "http://127.0.0.1:5178", 101},
		{"events null origin rejected", "/ws/events", "null", 403},
		{"events foreign origin", "/ws/events", "https://evil.example", 403},
		{"thread foreign origin", "/ws/threads/th-1", "https://evil.example", 403},
		{"nodes foreign origin", "/ws/nodes", "https://evil.example", 403},
	} {
		h := http.Header{}
		if tc.origin != "" {
			h.Set("Origin", tc.origin)
		}
		d := websocket.Dialer{HandshakeTimeout: 5 * time.Second}
		conn, resp, err := d.Dial(base+tc.path, h)
		status := 0
		if conn != nil {
			status = 101
			_ = conn.Close()
		} else if resp != nil {
			status = resp.StatusCode
		}
		if status != tc.want {
			t.Errorf("%s: %d want %d (%v)", tc.name, status, tc.want, err)
		}
	}
}

// The pairing rate limit keys on the TCP peer, not X-Forwarded-For / X-Real-IP (chi RealIP
// rewrites RemoteAddr from them).
func TestPairStartRateLimitUsesPeer(t *testing.T) {
	srv := NewServer(Dependencies{Config: config.Config{AuthMode: "local"}})
	h := srv.Router()
	limited := false
	for i := 0; i < 40 && !limited; i++ {
		req := httptest.NewRequest("POST", "/api/devices/pair/start", strings.NewReader(`{}`))
		req.RemoteAddr = "198.51.100.9:1234"
		req.Header.Set("X-Forwarded-For", "203.0.113."+string(rune('0'+i%10))+string(rune('0'+i/10)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		limited = rec.Code == http.StatusTooManyRequests
	}
	if !limited {
		t.Fatal("rotating X-Forwarded-For bypassed the pairing rate limit")
	}
}
