package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/selfupdate"
)

// releaseSource answers which daemon build is the latest for this OS and CPU.
type releaseSource interface {
	latest(ctx context.Context, goos, goarch string) (selfupdate.Release, error)
	// allowed reports whether a download URL belongs to this source.
	allowed(rawURL string) bool
}

// serverReleases asks the paired server (GET /api/daemon/release), which answers with its own
// builds (TON618_DOWNLOADS_DIR/daemon) or its GitHub release. A server from before TON-198 has
// no such endpoint (404, or 401 where unknown paths need a sign-in): the daemon then asks GitHub
// itself, like install.sh does.
type serverReleases struct {
	server string // http(s)://host:port
	http   *http.Client
	github selfupdate.GitHub
	ua     string
}

func newReleaseSource(server string) serverReleases {
	srv := strings.TrimRight(strings.TrimSpace(server), "/")
	return serverReleases{
		server: srv,
		http:   newPinnedServerClient(srv, 20*time.Second),
		github: selfupdate.GitHub{
			Repo:      os.Getenv("TON618_RELEASE_REPO"),
			APIBase:   os.Getenv("TON618_RELEASE_API_BASE_URL"),
			UserAgent: "ton618-daemon/" + version,
			Token:     os.Getenv("TON618_GITHUB_TOKEN"),
		},
		ua: "ton618-daemon/" + version,
	}
}

func (s serverReleases) latest(ctx context.Context, goos, goarch string) (selfupdate.Release, error) {
	if s.server == "" {
		return s.fromGitHub(ctx, goos, goarch)
	}
	q := url.Values{"os": {goos}, "arch": {goarch}, "current": {version}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.server+"/api/daemon/release?"+q.Encode(), nil)
	if err != nil {
		return selfupdate.Release{}, err
	}
	req.Header.Set("User-Agent", s.ua)
	resp, err := s.http.Do(req)
	if err != nil {
		return selfupdate.Release{}, fmt.Errorf("ask %s for the latest version: %w", s.server, err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	switch resp.StatusCode {
	case http.StatusNotFound, http.StatusUnauthorized, http.StatusForbidden, http.StatusMethodNotAllowed,
		http.StatusBadGateway, http.StatusServiceUnavailable:
		return s.fromGitHub(ctx, goos, goarch)
	}
	if resp.StatusCode != http.StatusOK {
		return selfupdate.Release{}, fmt.Errorf("ask %s for the latest version: HTTP %d", s.server, resp.StatusCode)
	}
	var rel selfupdate.Release
	if err := json.Unmarshal(body, &rel); err != nil {
		return selfupdate.Release{}, fmt.Errorf("ask %s for the latest version: %w", s.server, err)
	}
	if rel.Source == "server" {
		// The server built these URLs from the request; behind a proxy that rewrites Host they
		// can name another origin. Its own builds are always on the paired server's address.
		rel.URL, rel.ChecksumsURL = s.onServer(rel.URL), s.onServer(rel.ChecksumsURL)
		if rel.ChecksumsSigURL != "" {
			rel.ChecksumsSigURL = s.onServer(rel.ChecksumsSigURL)
		}
	}
	return rel, nil
}

// onServer moves a /downloads/… URL onto the paired server's scheme and host.
func (s serverReleases) onServer(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || s.server == "" || !strings.Contains(u.Path, "/downloads/") {
		return raw
	}
	p := u.Path[strings.Index(u.Path, "/downloads/"):]
	return strings.TrimRight(s.server, "/") + p
}

func (s serverReleases) fromGitHub(ctx context.Context, goos, goarch string) (selfupdate.Release, error) {
	rel, err := s.github.LatestRelease(ctx)
	if err != nil {
		return selfupdate.Release{}, err
	}
	return rel.For(goos, goarch), nil
}

// allowed: the paired server's own /downloads/ origin, or a pinned GitHub release download.
func (s serverReleases) allowed(rawURL string) bool {
	return isAllowedDownloadURL(rawURL, s.server, s.github.Repo)
}

const (
	releasePublicKeyEnv  = "TON618_RELEASE_PUBLIC_KEY"
	maxSignatureDownload = 16 << 10
)

// releaseVerifyKey may be pinned at build time via `-ldflags "-X main.releaseVerifyKey=..."`.
// When non-empty, it cannot be overridden or cleared by the environment.
var releaseVerifyKey = ""

func resolveReleaseVerifyKey() string {
	if k := strings.TrimSpace(releaseVerifyKey); k != "" {
		return k
	}
	return strings.TrimSpace(os.Getenv(releasePublicKeyEnv))
}

var githubSegmentRE = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

func pinnedRepo(configured string) string {
	repo := strings.Trim(strings.TrimSpace(configured), "/")
	if repo == "" {
		return selfupdate.DefaultRepo
	}
	return repo
}

func validGitHubRepo(repo string) bool {
	parts := strings.Split(repo, "/")
	if len(parts) != 2 {
		return false
	}
	for _, p := range parts {
		if p == "" || p == "." || p == ".." || !githubSegmentRE.MatchString(p) {
			return false
		}
	}
	return true
}

func hasCleanPath(u *url.URL) bool {
	if u == nil || u.User != nil || u.Opaque != "" {
		return false
	}
	if !strings.HasPrefix(u.Path, "/") || strings.Contains(u.Path, "\\") || strings.Contains(u.RawPath, "\\") {
		return false
	}
	if strings.Contains(u.Path, "..") || strings.Contains(u.RawPath, "..") {
		return false
	}
	esc := strings.ToLower(u.EscapedPath())
	for _, bad := range []string{"%2e", "%2f", "%5c"} {
		if strings.Contains(esc, bad) {
			return false
		}
	}
	return path.Clean(u.Path) == u.Path
}

// isAllowedGitHubReleaseURL pins GitHub release downloads strictly to
// https://github.com/<owner>/<repo>/releases/download/<tag>/<asset> (TON-285).
func isAllowedGitHubReleaseURL(rawURL, repo string) bool {
	repo = pinnedRepo(repo)
	if !validGitHubRepo(repo) {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || !strings.EqualFold(u.Host, "github.com") || u.Port() != "" {
		return false
	}
	if !hasCleanPath(u) {
		return false
	}
	parts := strings.Split(strings.TrimPrefix(u.Path, "/"), "/")
	if len(parts) != 6 {
		return false
	}
	return strings.EqualFold(parts[0]+"/"+parts[1], repo) &&
		parts[2] == "releases" &&
		parts[3] == "download" &&
		parts[4] != "" &&
		parts[5] != ""
}

func isAllowedServerDownloadURL(u *url.URL, server string) bool {
	srv, err := url.Parse(strings.TrimRight(strings.TrimSpace(server), "/"))
	if err != nil || srv.Host == "" || (srv.Scheme != "http" && srv.Scheme != "https") {
		return false
	}
	if u == nil || u.Scheme != srv.Scheme || !strings.EqualFold(u.Host, srv.Host) || !hasCleanPath(u) {
		return false
	}
	prefix := strings.TrimRight(srv.Path, "/") + "/downloads/"
	return strings.HasPrefix(u.Path, prefix) && len(u.Path) > len(prefix)
}

func isAllowedDownloadURL(rawURL, server, repo string) bool {
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" {
		return false
	}
	return isAllowedGitHubReleaseURL(rawURL, repo) || isAllowedServerDownloadURL(u, server)
}

// isAllowedGitHubAssetRedirect permits HTTPS redirects to GitHub's official release asset CDNs
// or a pinned release download URL on github.com.
func isAllowedGitHubAssetRedirect(u *url.URL, repo string) bool {
	if u == nil || u.Scheme != "https" || u.User != nil || u.Opaque != "" || u.Port() != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "objects.githubusercontent.com", "release-assets.githubusercontent.com":
		return true
	case "github.com":
		return isAllowedGitHubReleaseURL(u.String(), repo)
	default:
		return false
	}
}

func checkUpdateRedirect(req *http.Request, via []*http.Request, serverOrigin *url.URL, repo string, allowGitHubAssets bool) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if req.URL == nil || req.URL.Host == "" || req.URL.User != nil || req.URL.Opaque != "" {
		return errors.New("refusing malformed redirect URL")
	}
	if req.URL.Scheme != "https" && req.URL.Scheme != "http" {
		return fmt.Errorf("refusing redirect to disallowed scheme %q", req.URL.Scheme)
	}
	for _, prev := range via {
		if prev.URL != nil && prev.URL.Scheme == "https" && req.URL.Scheme != "https" {
			return fmt.Errorf("refusing HTTPS downgrade redirect to %s", req.URL)
		}
	}
	if len(via) > 0 && via[0].URL != nil && !strings.EqualFold(req.URL.Host, via[0].URL.Host) {
		req.Header.Del("Authorization")
	}
	if serverOrigin != nil && serverOrigin.Host != "" && strings.EqualFold(req.URL.Host, serverOrigin.Host) {
		if req.URL.Scheme == serverOrigin.Scheme || (serverOrigin.Scheme == "http" && req.URL.Scheme == "https") {
			return nil
		}
	}
	if allowGitHubAssets && isAllowedGitHubAssetRedirect(req.URL, repo) {
		return nil
	}
	return fmt.Errorf("refusing redirect to untrusted host %s", req.URL.Host)
}

func parseOriginURL(raw string) *url.URL {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Host == "" {
		return nil
	}
	return u
}

func newPinnedDownloadClient(server, repo string, timeout time.Duration) *http.Client {
	origin := parseOriginURL(server)
	pinned := pinnedRepo(repo)
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return checkUpdateRedirect(req, via, origin, pinned, true)
		},
	}
}

func newPinnedServerClient(server string, timeout time.Duration) *http.Client {
	origin := parseOriginURL(server)
	return &http.Client{
		Timeout: timeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return checkUpdateRedirect(req, via, origin, "", false)
		},
	}
}

// verifyChecksumsSignature verifies the detached Ed25519/minisign signature over the downloaded
// checksums file when a release public key or custom verifier hook is configured (TON-285).
func (u *updater) verifyChecksumsSignature(ctx context.Context, rel selfupdate.Release, sums []byte) error {
	if u.verifyChecksumSig != nil {
		return u.verifyChecksumSig(ctx, rel, sums)
	}
	rawKey := strings.TrimSpace(u.verifyKey)
	if rawKey == "" {
		return nil
	}
	key, err := selfupdate.ParsePublicKey(rawKey)
	if err != nil {
		return fmt.Errorf("invalid release public key: %w", err)
	}
	var candidates []string
	if sigURL := strings.TrimSpace(rel.ChecksumsSigURL); sigURL != "" {
		candidates = []string{sigURL}
	} else {
		candidates = []string{rel.ChecksumsURL + ".minisig", rel.ChecksumsURL + ".sig"}
	}
	var lastNotFound bool
	for i, sigURL := range candidates {
		if !u.source.allowed(sigURL) {
			return fmt.Errorf("refusing to download signature from untrusted URL %s", sigURL)
		}
		sigBytes, notFound, err := u.fetchSignature(ctx, sigURL, maxSignatureDownload)
		if err != nil {
			if notFound && i+1 < len(candidates) {
				lastNotFound = true
				continue
			}
			if notFound {
				return fmt.Errorf("checksums signature missing at %s (required by configured release public key)", sigURL)
			}
			return fmt.Errorf("download checksums signature: %w", err)
		}
		if err := selfupdate.VerifySignature(key, sums, sigBytes); err != nil {
			return fmt.Errorf("checksums signature verification failed: %w", err)
		}
		u.logf("self-update: verified cryptographic signature for checksums (%s)", sigURL)
		return nil
	}
	if lastNotFound {
		return errors.New("checksums signature missing (required by configured release public key)")
	}
	return errors.New("checksums signature verification failed")
}

func (u *updater) fetchSignature(ctx context.Context, rawURL string, max int64) ([]byte, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", "ton618-daemon/"+u.current)
	resp, err := u.http.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, true, errors.New("HTTP 404")
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, max+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(raw)) > max {
		return nil, false, fmt.Errorf("signature larger than %d bytes", max)
	}
	return raw, false, nil
}

// swapInstalledBinary persists the trial record BEFORE atomically swapping the new binary in
// place (TON-285). That guarantees binaryWatcher / startRestartWatchdog always observes
// r.Installed when the new binary appears on disk, and reverts r.Installed if os.Rename fails.
func (u *updater) swapInstalledBinary(newVersion, tmpPath, backup, sha string) error {
	u.swapMu.Lock()
	defer u.swapMu.Unlock()
	if err := keepBackup(u.binary, backup); err != nil {
		return fmt.Errorf("keep the current binary as %s: %w", backup, err)
	}
	var prevInstalled *installRecord
	if _, err := u.store.changeErr(func(r *updateRecord) {
		prevInstalled = r.Installed
		r.Installed = &installRecord{
			Version: newVersion, Previous: u.current, Binary: u.binary, Backup: backup, SHA256: sha,
			InstalledAt: u.stamp(), ConnectedBefore: u.connected(),
		}
	}); err != nil {
		return fmt.Errorf("persist trial record before swap: %w", err)
	}
	renameFn := u.renameBinary
	if renameFn == nil {
		renameFn = os.Rename
	}
	if err := renameFn(tmpPath, u.binary); err != nil {
		u.store.change(func(r *updateRecord) {
			if r.Installed != nil && selfupdate.Same(r.Installed.Version, newVersion) && r.Installed.SHA256 == sha {
				r.Installed = prevInstalled
			}
		})
		return fmt.Errorf("replace %s: %w", u.binary, err)
	}
	return nil
}
