package api

import (
	"bufio"
	"bytes"
	_ "embed"
	"fmt"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/config"
)

// Desktop downloads (TON-190): one answer, chosen by the server the user is on, for every
// "Download TON 618 Desktop" button (web app, Add a device, onboarding, the site) and for the
// daemon installer. A server whose TON618_DOWNLOADS_DIR holds an electron-builder output in
// desktop/ (latest-mac.yml and the packages) offers those files from /downloads/desktop/,
// which is also the desktop app's update feed. Any other server points at the GitHub release.

// DesktopDownloadAsset is one package of the desktop app.
type DesktopDownloadAsset struct {
	OS   string `json:"os"`   // macos | linux
	Arch string `json:"arch"` // arm64 | x64
	Kind string `json:"kind"` // dmg | zip | AppImage | deb
	Name string `json:"name"`
	URL  string `json:"url"`
}

// DesktopDownloadInfo is GET /api/desktop/download.
type DesktopDownloadInfo struct {
	// Source: "server" (files hosted by this server) or "github" (a GitHub release).
	Source  string `json:"source"`
	Version string `json:"version,omitempty"`
	// ProductName is the app's name ("TON 618"), from the feed when the server hosts it.
	ProductName string `json:"productName,omitempty"`
	// Protocol is the custom URL scheme registered by this server's Desktop app (default "ton618").
	Protocol    string                 `json:"protocol,omitempty"`
	Assets      []DesktopDownloadAsset `json:"assets"`
	// PageURL lists every package (release page, or this server's /downloads/desktop/).
	PageURL string `json:"pageUrl"`
	// NotesURL is the release notes, when there are any.
	NotesURL    string `json:"notesUrl,omitempty"`
	PublishedAt string `json:"publishedAt,omitempty"`
	// ServerURL is where devices reach this server (the CLI and SSH pairing commands use it).
	ServerURL string `json:"serverUrl"`
	// InstallScriptURL installs ton618-daemon on macOS/Linux (curl … | sh).
	InstallScriptURL string `json:"installScriptUrl"`
}

// desktopArtifactRE matches electron-builder package names: <prefix>-<version>-<os>-<arch>.<ext>.
var desktopArtifactRE = regexp.MustCompile(`^([a-z0-9][a-z0-9._-]*?)-(\d+\.\d+\.\d+(?:-[0-9A-Za-z.-]+)?)-(mac|linux)-(arm64|x64|x86_64|amd64)\.(dmg|zip|AppImage|deb)$`)

func artifactArch(a string) string {
	switch a {
	case "x64", "x86_64", "amd64":
		return "x64"
	}
	return a
}

func artifactOS(o string) string {
	if o == "mac" {
		return "macos"
	}
	return o
}

// githubDesktopDownload is the public answer: the GitHub release cfg.DesktopRelease.
func githubDesktopDownload(cfg config.Config) DesktopDownloadInfo {
	v := strings.TrimPrefix(strings.TrimSpace(cfg.DesktopRelease), "v")
	if v == "" {
		v = config.DefaultDesktopRelease
	}
	repo := strings.Trim(strings.TrimSpace(cfg.DesktopReleaseRepo), "/")
	if repo == "" {
		repo = config.DefaultDesktopReleaseRepo
	}
	base := "https://github.com/" + repo + "/releases"
	asset := func(os, arch, kind, name string) DesktopDownloadAsset {
		return DesktopDownloadAsset{OS: os, Arch: arch, Kind: kind, Name: name, URL: base + "/download/v" + v + "/" + name}
	}
	p := "ton618-desktop-" + v
	return DesktopDownloadInfo{
		Source:      "github",
		Version:     v,
		ProductName: "TON 618",
		Assets: []DesktopDownloadAsset{
			asset("macos", "arm64", "dmg", p+"-mac-arm64.dmg"),
			asset("macos", "x64", "dmg", p+"-mac-x64.dmg"),
			asset("linux", "x64", "AppImage", p+"-linux-x86_64.AppImage"),
			asset("linux", "arm64", "AppImage", p+"-linux-arm64.AppImage"),
			asset("linux", "x64", "deb", p+"-linux-amd64.deb"),
			asset("linux", "arm64", "deb", p+"-linux-arm64.deb"),
		},
		PageURL:  base + "/latest",
		NotesURL: base + "/tag/v" + v,
	}
}

// feedVersion reads `version:` and `releaseDate:` from an electron-builder latest*.yml.
func feedVersion(raw []byte) (version, released string) {
	sc := bufio.NewScanner(bytes.NewReader(raw))
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "-") {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.Trim(strings.TrimSpace(v), `'"`)
		switch strings.TrimSpace(k) {
		case "version":
			version = v
		case "releaseDate":
			released = v
		}
	}
	return version, released
}

// serverDesktopDownload lists the packages in <dir>/desktop for the version its latest-mac.yml
// (or latest-linux.yml) names. ok is false when the server hosts no desktop build.
func serverDesktopDownload(dir, base string) (DesktopDownloadInfo, bool) {
	if strings.TrimSpace(dir) == "" {
		return DesktopDownloadInfo{}, false
	}
	desk := filepath.Join(dir, "desktop")
	var version, released string
	for _, feed := range []string{"latest-mac.yml", "latest-linux.yml"} {
		if raw, err := os.ReadFile(filepath.Join(desk, feed)); err == nil {
			if v, r := feedVersion(raw); v != "" {
				version, released = v, r
				break
			}
		}
	}
	if version == "" {
		return DesktopDownloadInfo{}, false
	}
	entries, err := os.ReadDir(desk)
	if err != nil {
		return DesktopDownloadInfo{}, false
	}
	info := DesktopDownloadInfo{Source: "server", Version: version, PublishedAt: released, PageURL: base + "/downloads/desktop/"}
	for _, e := range entries {
		m := desktopArtifactRE.FindStringSubmatch(e.Name())
		if e.IsDir() || m == nil || m[2] != version {
			continue
		}
		info.Assets = append(info.Assets, DesktopDownloadAsset{
			OS: artifactOS(m[3]), Arch: artifactArch(m[4]), Kind: m[5], Name: e.Name(),
			URL: base + "/downloads/desktop/" + e.Name(),
		})
	}
	if name, err := os.ReadFile(filepath.Join(desk, "product-name.txt")); err == nil {
		info.ProductName = strings.TrimSpace(string(name))
	}
	return info, len(info.Assets) > 0
}

// desktopDownloadInfo is this server's answer for a request (base URL from the request).
func (s *Server) desktopDownloadInfo(r *http.Request) DesktopDownloadInfo {
	base := s.serverURL(r)
	info, ok := serverDesktopDownload(s.cfg.DownloadsDir, base)
	if !ok {
		info = githubDesktopDownload(s.cfg)
	}
	info.Protocol = s.cfg.EffectiveDesktopProtocol()
	info.ServerURL = base
	info.InstallScriptURL = base + "/install.sh"
	if info.Assets == nil {
		info.Assets = []DesktopDownloadAsset{}
	}
	return info
}

// GET /api/desktop/download (public): where this server's desktop app and daemon come from.
func (s *Server) handleDesktopDownload(w http.ResponseWriter, r *http.Request) {
	s.setOriginCacheHeaders(w, "public, max-age=60")
	writeJSON(w, http.StatusOK, s.desktopDownloadInfo(r))
}

func hasHiddenOrTraversalSegment(slashPath string) bool {
	if strings.ContainsAny(slashPath, "\\\x00") {
		return true
	}
	for _, seg := range strings.Split(slashPath, "/") {
		if seg == "" {
			continue
		}
		if seg == "." || seg == ".." || strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

// downloadsHandler serves TON618_DOWNLOADS_DIR at /downloads/: files only (no listings except
// a generated page for /downloads/desktop/), feeds revalidated, versioned packages cached.
// Blocks dotdirs/dotfiles at any path depth and enforces symlink containment via EvalSymlinks
// plus os.OpenRoot (TON-297).
func (s *Server) downloadsHandler() http.Handler {
	root := s.cfg.DownloadsDir
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "GET only")
			return
		}
		rawSub := strings.TrimPrefix(r.URL.Path, "/downloads")
		if hasHiddenOrTraversalSegment(rawSub) {
			http.NotFound(w, r)
			return
		}
		rel := strings.TrimPrefix(path.Clean("/"+rawSub), "/")
		if rel == "" || rel == "desktop" {
			if rel == "desktop" && strings.HasSuffix(r.URL.Path, "/") {
				s.writeDesktopDownloadsPage(w, r)
				return
			}
			http.Redirect(w, r, "/downloads/desktop/", http.StatusFound)
			return
		}
		if hasHiddenOrTraversalSegment(rel) {
			http.NotFound(w, r)
			return
		}
		realRoot, err := filepath.EvalSymlinks(root)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		full := filepath.Join(realRoot, filepath.FromSlash(rel))
		realFull, err := filepath.EvalSymlinks(full)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		relReal, err := filepath.Rel(realRoot, realFull)
		if err != nil || relReal == "." || relReal == ".." || strings.HasPrefix(relReal, ".."+string(os.PathSeparator)) {
			http.NotFound(w, r)
			return
		}
		if hasHiddenOrTraversalSegment(filepath.ToSlash(relReal)) {
			http.NotFound(w, r)
			return
		}
		rootFS, err := os.OpenRoot(realRoot)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer rootFS.Close()
		f, err := rootFS.Open(relReal)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		name := path.Base(rel)
		switch {
		case strings.HasSuffix(name, ".yml") || strings.HasSuffix(name, ".txt") || strings.HasSuffix(name, ".sh"):
			w.Header().Set("Cache-Control", cacheRevalidate)
		default:
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		if desktopArtifactRE.MatchString(name) {
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", name))
		}
		http.ServeContent(w, r, name, st.ModTime(), f)
	})
}

// writeDesktopDownloadsPage is a plain page listing this server's desktop packages.
func (s *Server) writeDesktopDownloadsPage(w http.ResponseWriter, r *http.Request) {
	info := s.desktopDownloadInfo(r)
	if info.Source != "server" {
		http.Redirect(w, r, info.PageURL, http.StatusFound)
		return
	}
	name := info.ProductName
	if name == "" {
		name = "TON 618"
	}
	var b strings.Builder
	fmt.Fprintf(&b, `<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s Desktop %s</title>`, htmlEscape(name), htmlEscape(info.Version))
	b.WriteString(`<body style="font:14px/1.6 system-ui;margin:4rem auto;max-width:36rem;padding:0 1rem;color:#222">`)
	fmt.Fprintf(&b, `<h1 style="font-size:16px;font-weight:600;margin:0">%s Desktop %s</h1>`, htmlEscape(name), htmlEscape(info.Version))
	if t, err := time.Parse(time.RFC3339, info.PublishedAt); err == nil {
		fmt.Fprintf(&b, `<p style="margin:0 0 1rem;color:#777">%s</p>`, t.Format("2006-01-02"))
	}
	b.WriteString(`<ul style="padding-left:1.1rem">`)
	for _, a := range info.Assets {
		if a.Kind == "zip" {
			continue
		}
		fmt.Fprintf(&b, `<li><a href="%s">%s</a></li>`, htmlEscape(a.URL), htmlEscape(a.Name))
	}
	b.WriteString(`</ul><p style="color:#777">The app is not notarized yet: the first time, right-click it in Applications and choose Open.</p></body>`)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	s.setOriginCacheHeaders(w, cacheRevalidate)
	_, _ = w.Write([]byte(b.String()))
}

func htmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#39;").Replace(s)
}

// installScript is apps/site/public/install.sh (kept identical by TestInstallScriptMatchesSite).
//
//go:embed assets/install.sh
var installScript string

var safeURLRE = regexp.MustCompile(`^https?://[A-Za-z0-9.\-:\[\]]+(/[A-Za-z0-9._~/\-]*)?$`)

// GET /install.sh: the daemon installer with this server's defaults filled in, so
// `curl -fsSL <server>/install.sh | sh -s -- --server <server> --key <key>` installs and pairs
// against the server the user is on, with its own daemon builds when it hosts them
// (<downloads>/daemon/ton618-daemon-checksums.txt), else the GitHub release.
func (s *Server) handleInstallScript(w http.ResponseWriter, r *http.Request) {
	base := s.serverURL(r)
	var defaults strings.Builder
	if safeURLRE.MatchString(base) {
		fmt.Fprintf(&defaults, "TON618_SERVER_DEFAULT='%s'\n", base)
		if s.cfg.DownloadsDir != "" {
			if _, err := os.Stat(filepath.Join(s.cfg.DownloadsDir, "daemon", "ton618-daemon-checksums.txt")); err == nil {
				fmt.Fprintf(&defaults, ": \"${TON618_DOWNLOAD_BASE:=%s/downloads/daemon}\"\n", base)
			}
		}
	}
	body := strings.Replace(installScript, "# @server-defaults@ (a server that serves this script sets its own defaults on this line)\n", defaults.String(), 1)
	w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
	s.setOriginCacheHeaders(w, cacheRevalidate)
	_, _ = w.Write([]byte(body))
}
