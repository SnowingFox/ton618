package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/gateway"
	"github.com/SnowingFox/ton618/server/internal/node"
)

// The relay to a person's own computer answers like the other model routes: no 502 that a proxy would replace (TON-422).
func TestRelayedModelErrorsReachTheAgent(t *testing.T) {
	status := http.StatusBadGateway
	magpie := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/models" {
			_, _ = w.Write([]byte(`{"data":[]}`))
			return
		}
		w.Header().Set("Retry-After", "60")
		w.WriteHeader(status)
		_, _ = w.Write([]byte("the computer's own words"))
	}))
	defer magpie.Close()
	home := t.TempDir()
	dir := filepath.Join(home, ".config", "magpie")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gateway.json"), []byte(`{"addr":"`+strings.TrimPrefix(magpie.URL, "http://")+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	local := node.NewEmbeddedLocalNode("local-node", "default", filepath.Join(home, "ssh"), filepath.Join(home, "wt"))
	local.SetHomeDirOverride(home)
	hub := node.NewNodeHub("default", nil)
	hub.RegisterEmbedded(local)
	srv := NewServer(Dependencies{Config: config.Config{}, NodeHub: hub, Gateway: gateway.NewRelay(gateway.Config{NodeHub: hub, LocalMode: true})})
	for _, tc := range []struct{ from, to int }{{http.StatusBadGateway, http.StatusServiceUnavailable}, {http.StatusTooManyRequests, http.StatusTooManyRequests}} {
		status = tc.from
		req := httptest.NewRequest(http.MethodPost, "/gateway/v1/responses", strings.NewReader(`{"model":"m"}`))
		req.RemoteAddr, req.Host = "127.0.0.1:5000", "127.0.0.1:8618"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		srv.Router().ServeHTTP(rec, req)
		if rec.Code != tc.to || !strings.Contains(rec.Body.String(), "own words") {
			t.Errorf("%d: got %d %q", tc.from, rec.Code, rec.Body)
		}
	}
}
