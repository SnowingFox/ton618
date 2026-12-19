package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
)

func getPath(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

func decodeDownload(t *testing.T, rec *httptest.ResponseRecorder) DesktopDownloadInfo {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var info DesktopDownloadInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	return info
}

// A server without hosted builds points every download at the GitHub release (public prod), and
// the endpoint answers without a session (jwt mode, no cookie).
func TestDesktopDownloadDefaultsToGitHubRelease(t *testing.T) {
	h := NewServer(Dependencies{Config: config.Config{AuthMode: "jwt", PublicURL: "https://galaxia.example"}}).Router()
	info := decodeDownload(t, getPath(t, h, "/api/desktop/download"))
	if info.Source != "github" || info.Version != config.DefaultDesktopRelease {
		t.Fatalf("info = %+v", info)
	}
	want := "https://github.com/SnowingFox/ton618/releases/download/v" + config.DefaultDesktopRelease +
		"/" + desktopArtifactPrefix(config.DefaultDesktopRelease) + config.DefaultDesktopRelease + "-mac-arm64.dmg"
	if info.Assets[0].URL != want || info.Assets[0].OS != "macos" || info.Assets[0].Arch != "arm64" {
		t.Fatalf("first asset = %+v", info.Assets[0])
	}
	if info.PageURL != "https://github.com/SnowingFox/ton618/releases/latest" {
		t.Fatalf("page = %q", info.PageURL)
	}
	if info.ServerURL != "https://galaxia.example" || info.InstallScriptURL != "https://galaxia.example/install.sh" {
		t.Fatalf("server = %q install = %q", info.ServerURL, info.InstallScriptURL)
	}

	// GALAXIA_DESKTOP_RELEASE moves every link at once.
	h = NewServer(Dependencies{Config: config.Config{AuthMode: "jwt", PublicURL: "https://galaxia.example", DesktopRelease: "0.3.0", DesktopReleaseRepo: "acme/fork"}}).Router()
	info = decodeDownload(t, getPath(t, h, "/api/desktop/download"))
	if !strings.HasPrefix(info.Assets[0].URL, "https://github.com/acme/fork/releases/download/v0.3.0/galaxia-desktop-0.3.0-") {
		t.Fatalf("asset = %q", info.Assets[0].URL)
	}
}

func writeFeed(t *testing.T, dir string) {
	t.Helper()
	desk := filepath.Join(dir, "desktop")
	if err := os.MkdirAll(desk, 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"latest-mac.yml":                           "version: 0.2.2\nfiles:\n  - url: acme-desktop-0.2.2-mac-arm64.zip\n    sha512: x\nreleaseDate: '2026-12-17T12:00:00.000Z'\n",
		"acme-desktop-0.2.2-mac-arm64.dmg":         "dmg",
		"acme-desktop-0.2.2-mac-x64.dmg":           "dmg",
		"acme-desktop-0.2.2-mac-arm64.zip":         "zip",
		"acme-desktop-0.2.1-mac-arm64.dmg":         "old",
		"acme-desktop-0.2.2-linux-x86_64.AppImage": "appimage",
		"product-name.txt":                         "Acme Internal\n",
		".secret":                                  "no",
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(desk, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// A server that hosts its own build (GALAXIA_DOWNLOADS_DIR) offers it from /downloads/desktop/,
// the current version only, and serves the files and the update feed.
func TestDesktopDownloadServedByServer(t *testing.T) {
	dir := t.TempDir()
	writeFeed(t, dir)
	h := NewServer(Dependencies{Config: config.Config{AuthMode: "jwt", PublicURL: "https://int.example", DownloadsDir: dir}}).Router()

	info := decodeDownload(t, getPath(t, h, "/api/desktop/download"))
	if info.Source != "server" || info.Version != "0.2.2" || info.ProductName != "Acme Internal" || info.PageURL != "https://int.example/downloads/desktop/" {
		t.Fatalf("info = %+v", info)
	}
	names := map[string]DesktopDownloadAsset{}
	for _, a := range info.Assets {
		names[a.Name] = a
	}
	if _, old := names["acme-desktop-0.2.1-mac-arm64.dmg"]; old || len(info.Assets) != 4 {
		t.Fatalf("assets = %+v", info.Assets)
	}
	if a := names["acme-desktop-0.2.2-linux-x86_64.AppImage"]; a.OS != "linux" || a.Arch != "x64" || a.Kind != "AppImage" {
		t.Fatalf("appimage = %+v", a)
	}
	if a := names["acme-desktop-0.2.2-mac-x64.dmg"]; a.URL != "https://int.example/downloads/desktop/acme-desktop-0.2.2-mac-x64.dmg" {
		t.Fatalf("dmg url = %q", a.URL)
	}

	rec := getPath(t, h, "/downloads/desktop/acme-desktop-0.2.2-mac-arm64.dmg")
	if rec.Code != http.StatusOK || rec.Body.String() != "dmg" || !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("dmg: %d %q %v", rec.Code, rec.Body.String(), rec.Header())
	}
	rec = getPath(t, h, "/downloads/desktop/latest-mac.yml")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != cacheRevalidate {
		t.Fatalf("feed: %d %v", rec.Code, rec.Header())
	}
	page := getPath(t, h, "/downloads/desktop/")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "acme-desktop-0.2.2-mac-x64.dmg") || strings.Contains(page.Body.String(), ".zip<") {
		t.Fatalf("page: %d %s", page.Code, page.Body.String())
	}
	for _, p := range []string{"/downloads/desktop/.secret", "/downloads/../go.mod", "/downloads/desktop/nope.dmg", "/downloads/desktop"} {
		if rec := getPath(t, h, p); rec.Code == http.StatusOK {
			t.Fatalf("%s should not be served: %d", p, rec.Code)
		}
	}
}

// Without a downloads dir there is no /downloads route; a feed without packages falls back to
// GitHub.
func TestDesktopDownloadFallbacks(t *testing.T) {
	h := NewServer(Dependencies{Config: config.Config{AuthMode: "jwt"}}).Router()
	if rec := getPath(t, h, "/downloads/desktop/latest-mac.yml"); rec.Code == http.StatusOK {
		t.Fatalf("downloads served without a dir: %d", rec.Code)
	}
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "desktop"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "desktop", "latest-mac.yml"), []byte("version: 9.9.9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h = NewServer(Dependencies{Config: config.Config{AuthMode: "jwt", DownloadsDir: dir}}).Router()
	if info := decodeDownload(t, getPath(t, h, "/api/desktop/download")); info.Source != "github" {
		t.Fatalf("info = %+v", info)
	}
}

// /install.sh pairs against the server that served it, and uses its hosted daemon builds when
// there are some.
func TestInstallScriptCarriesServerDefaults(t *testing.T) {
	h := NewServer(Dependencies{Config: config.Config{AuthMode: "jwt", PublicURL: "https://int.example"}}).Router()
	rec := getPath(t, h, "/install.sh")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.HasPrefix(body, "#!/bin/sh") || !strings.Contains(body, "GALAXIA_SERVER_DEFAULT='https://int.example'") {
		t.Fatalf("install.sh: %d %.300s", rec.Code, body)
	}
	if strings.Contains(body, "@server-defaults@") || strings.Contains(body, "GALAXIA_DOWNLOAD_BASE:=") {
		t.Fatalf("unexpected defaults: %.600s", body)
	}

	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "daemon"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "daemon", "galaxia-daemon-checksums.txt"), []byte("x  galaxia-daemon-linux-amd64\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	h = NewServer(Dependencies{Config: config.Config{AuthMode: "jwt", PublicURL: "https://int.example", DownloadsDir: dir}}).Router()
	if body := getPath(t, h, "/install.sh").Body.String(); !strings.Contains(body, `: "${GALAXIA_DOWNLOAD_BASE:=https://int.example/downloads/daemon}"`) {
		t.Fatalf("hosted daemon base missing: %.600s", body)
	}
}

// The embedded installer is the site's install.sh, byte for byte.
func TestInstallScriptMatchesSite(t *testing.T) {
	site, err := os.ReadFile(filepath.Join("..", "..", "..", "apps", "site", "public", "install.sh"))
	if err != nil {
		t.Skipf("site install.sh not found: %v", err)
	}
	if string(site) != installScript {
		t.Fatal("server/internal/api/assets/install.sh differs from apps/site/public/install.sh: copy it over")
	}
}

// TON-187: releases before 0.3.0 were published as ton618-desktop-*, so the links for those
// releases keep the old prefix; 0.3.0 and later are galaxia-desktop-*.
func TestDesktopArtifactPrefixFollowsTheRelease(t *testing.T) {
	for v, want := range map[string]string{
		"0.2.1":      "ton618-desktop-",
		"0.2.0":      "ton618-desktop-",
		"0.3.0":      "galaxia-desktop-",
		"0.3.1":      "galaxia-desktop-",
		"1.0.0":      "galaxia-desktop-",
		"not-semver": "galaxia-desktop-",
	} {
		if got := desktopArtifactPrefix(v); got != want {
			t.Errorf("desktopArtifactPrefix(%q) = %q, want %q", v, got, want)
		}
	}
	info := githubDesktopDownload(config.Config{DesktopRelease: "0.2.1", DesktopReleaseRepo: "SnowingFox/ton618"})
	if info.Assets[0].Name != "ton618-desktop-0.2.1-mac-arm64.dmg" {
		t.Fatalf("0.2.1 asset = %q (the published release uses ton618-desktop-*)", info.Assets[0].Name)
	}
}
