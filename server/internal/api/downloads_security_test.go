package api

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

func hasVaryToken(h http.Header, token string) bool {
	for _, v := range h.Values("Vary") {
		for _, part := range strings.Split(v, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}

func TestTON297DownloadEndpointsNoCachePoisoning(t *testing.T) {
	dir := t.TempDir()
	writeFeed(t, dir)
	daemonDir := filepath.Join(dir, "daemon")
	if err := os.MkdirAll(daemonDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(daemonDir, "ton618-daemon-linux-arm64"), []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(daemonDir, "ton618-daemon-checksums.txt"), []byte(strings.Repeat("b", 64)+"  ton618-daemon-linux-arm64\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(daemonDir, "ton618-daemon-version.txt"), []byte("v0.2.6\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. PublicURL unset: NEVER serve public cacheable responses reflecting attacker Host / X-Forwarded-Proto.
	unpinned := NewServer(Dependencies{Config: config.Config{AuthMode: "jwt", DownloadsDir: dir}}).Router()

	for _, tc := range []struct {
		name string
		path string
	}{
		{"desktop download", "/api/desktop/download"},
		{"daemon release", "/api/daemon/release?os=linux&arch=arm64"},
		{"install script", "/install.sh"},
		{"downloads page", "/downloads/desktop/"},
	} {
		t.Run("unpinned/"+tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			req.Host = "attacker.evil"
			req.RemoteAddr = "203.0.113.5:12345"
			req.Header.Set("X-Forwarded-Proto", "https")
			rec := httptest.NewRecorder()
			unpinned.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
			}
			cc := strings.ToLower(rec.Header().Get("Cache-Control"))
			if strings.Contains(cc, "public") || !strings.Contains(cc, "no-store") {
				t.Fatalf("Cache-Control = %q, must be private/no-store (never public) when PublicURL is empty", rec.Header().Get("Cache-Control"))
			}
			if !hasVaryToken(rec.Header(), "Host") || !hasVaryToken(rec.Header(), "X-Forwarded-Proto") {
				t.Fatalf("Vary = %v, want Host and X-Forwarded-Proto", rec.Header().Values("Vary"))
			}
			// Spoofed X-Forwarded-Proto from non-loopback peer must NOT upgrade scheme to https://.
			if strings.Contains(rec.Body.String(), "https://attacker.evil") {
				t.Fatalf("trusted spoofed X-Forwarded-Proto from non-loopback peer in body: %.300s", rec.Body.String())
			}
		})
	}

	// Malformed Host header must never be reflected into JSON or install.sh.
	for _, badHost := range []string{"evil.com/pwn", "user@evil.com", "evil.com:abc", "evil.com'$(id)"} {
		req := httptest.NewRequest(http.MethodGet, "/install.sh", nil)
		req.Host = badHost
		rec := httptest.NewRecorder()
		unpinned.ServeHTTP(rec, req)
		if strings.Contains(rec.Body.String(), "evil.com") {
			t.Fatalf("malformed Host %q leaked into /install.sh: %.300s", badHost, rec.Body.String())
		}

		req2 := httptest.NewRequest(http.MethodGet, "/api/desktop/download", nil)
		req2.Host = badHost
		rec2 := httptest.NewRecorder()
		unpinned.ServeHTTP(rec2, req2)
		if strings.Contains(rec2.Body.String(), "evil.com") {
			t.Fatalf("malformed Host %q leaked into /api/desktop/download: %.300s", badHost, rec2.Body.String())
		}
	}

	// AllowedOrigins configured without PublicURL: untrusted Host must not be injected.
	withOrigins := NewServer(Dependencies{Config: config.Config{
		AuthMode:       "jwt",
		DownloadsDir:   dir,
		AllowedOrigins: "https://app.example",
	}}).Router()
	req := httptest.NewRequest(http.MethodGet, "/install.sh", nil)
	req.Host = "attacker.evil"
	rec := httptest.NewRecorder()
	withOrigins.ServeHTTP(rec, req)
	if strings.Contains(rec.Body.String(), "attacker.evil") {
		t.Fatalf("untrusted Host leaked when AllowedOrigins configured: %.300s", rec.Body.String())
	}

	// Local reverse proxy (loopback RemoteAddr) X-Forwarded-Proto works for unpinned origin,
	// while still refusing shared caching (private, no-store + Vary).
	reqProxy := httptest.NewRequest(http.MethodGet, "/api/desktop/download", nil)
	reqProxy.Host = "proxy.example"
	reqProxy.RemoteAddr = "127.0.0.1:43210"
	reqProxy.Header.Set("X-Forwarded-Proto", "https")
	recProxy := httptest.NewRecorder()
	unpinned.ServeHTTP(recProxy, reqProxy)
	proxyInfo := decodeDownload(t, recProxy)
	if proxyInfo.ServerURL != "https://proxy.example" {
		t.Fatalf("loopback proxy ServerURL = %q, want https://proxy.example", proxyInfo.ServerURL)
	}
	if !strings.Contains(strings.ToLower(recProxy.Header().Get("Cache-Control")), "no-store") {
		t.Fatalf("loopback proxy Cache-Control = %q, want no-store", recProxy.Header().Get("Cache-Control"))
	}

	// 2. PublicURL configured: completely ignores spoofed Host & X-Forwarded-Proto and stays cacheable.
	pinned := NewServer(Dependencies{Config: config.Config{
		AuthMode:     "jwt",
		PublicURL:    "https://ton618.example",
		DownloadsDir: dir,
	}}).Router()

	reqDesktop := httptest.NewRequest(http.MethodGet, "/api/desktop/download", nil)
	reqDesktop.Host = "attacker.evil"
	reqDesktop.Header.Set("X-Forwarded-Proto", "http")
	recDesktop := httptest.NewRecorder()
	pinned.ServeHTTP(recDesktop, reqDesktop)
	info := decodeDownload(t, recDesktop)
	if info.ServerURL != "https://ton618.example" || info.PageURL != "https://ton618.example/downloads/desktop/" || strings.Contains(recDesktop.Body.String(), "attacker.evil") {
		t.Fatalf("pinned desktop download reflected spoofed host: %+v", info)
	}
	if recDesktop.Header().Get("Cache-Control") != "public, max-age=60" {
		t.Fatalf("pinned desktop Cache-Control = %q", recDesktop.Header().Get("Cache-Control"))
	}

	reqDaemon := httptest.NewRequest(http.MethodGet, "/api/daemon/release?os=linux&arch=arm64", nil)
	reqDaemon.Host = "attacker.evil"
	reqDaemon.Header.Set("X-Forwarded-Proto", "http")
	recDaemon := httptest.NewRecorder()
	pinned.ServeHTTP(recDaemon, reqDaemon)
	rel := decodeBody[selfupdate.Release](t, recDaemon)
	if rel.URL != "https://ton618.example/downloads/daemon/ton618-daemon-linux-arm64" || strings.Contains(recDaemon.Body.String(), "attacker.evil") {
		t.Fatalf("pinned daemon release reflected spoofed host: %+v", rel)
	}
	if recDaemon.Header().Get("Cache-Control") != "public, max-age=300" {
		t.Fatalf("pinned daemon Cache-Control = %q", recDaemon.Header().Get("Cache-Control"))
	}

	reqScript := httptest.NewRequest(http.MethodGet, "/install.sh", nil)
	reqScript.Host = "attacker.evil"
	recScript := httptest.NewRecorder()
	pinned.ServeHTTP(recScript, reqScript)
	if !strings.Contains(recScript.Body.String(), "TON618_SERVER_DEFAULT='https://ton618.example'") || strings.Contains(recScript.Body.String(), "attacker.evil") {
		t.Fatalf("pinned /install.sh reflected spoofed host: %.300s", recScript.Body.String())
	}
}

func TestTON297DownloadsHandlerBlocksDotdirsAndSymlinkEscapes(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	// Create legitimate and hidden files inside root.
	for rel, content := range map[string]string{
		"desktop/good.txt":         "good",
		".git/config":              "[core]\nsecret=1\n",
		".staging/token.txt":       "staged-secret",
		".env":                     "SECRET=1",
		"desktop/.hidden/file.txt": "nested-hidden",
	} {
		full := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Create external secret file + symlinks attempting to escape or reach dotdirs.
	outsideSecret := filepath.Join(outside, "secret.txt")
	if err := os.WriteFile(outsideSecret, []byte("top-secret-outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outsideSecret, filepath.Join(root, "desktop", "escape.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(root, "linked")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, ".git", "config"), filepath.Join(root, "desktop", "git-config.txt")); err != nil {
		t.Fatal(err)
	}
	// Benign internal relative symlink to a regular non-hidden file inside root.
	if err := os.Symlink("good.txt", filepath.Join(root, "desktop", "latest.txt")); err != nil {
		t.Fatal(err)
	}

	srv := NewServer(Dependencies{Config: config.Config{
		AuthMode:     "jwt",
		PublicURL:    "https://ton618.example",
		DownloadsDir: root,
	}})
	h := srv.Router()
	direct := srv.downloadsHandler()

	// All dotdirs, dotfiles, traversals, symlink escapes, and symlinks to dotdirs MUST be blocked.
	blocked := []string{
		"/downloads/.git/config",
		"/downloads/.staging/token.txt",
		"/downloads/.env",
		"/downloads/desktop/.hidden/file.txt",
		"/downloads/desktop/../.git/config",
		"/downloads/desktop/escape.txt",
		"/downloads/linked/secret.txt",
		"/downloads/desktop/git-config.txt",
	}
	for _, p := range blocked {
		rec := getPath(t, h, p)
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusBadRequest {
			t.Errorf("router GET %s = %d (body=%q), want 404 or 400", p, rec.Code, rec.Body.String())
		}
		if strings.Contains(rec.Body.String(), "secret") || strings.Contains(rec.Body.String(), "hidden") {
			t.Errorf("router GET %s leaked secret content: %q", p, rec.Body.String())
		}
		recDirect := getPath(t, direct, p)
		if recDirect.Code != http.StatusNotFound {
			t.Errorf("direct downloadsHandler GET %s = %d (body=%q), want 404", p, recDirect.Code, recDirect.Body.String())
		}
	}

	// Legitimate files and benign internal symlink still work.
	for _, p := range []string{"/downloads/desktop/good.txt", "/downloads/desktop/latest.txt"} {
		rec := getPath(t, h, p)
		if rec.Code != http.StatusOK || rec.Body.String() != "good" {
			t.Errorf("GET %s = %d %q, want 200 'good'", p, rec.Code, rec.Body.String())
		}
	}
}
