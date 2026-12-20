package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Release is one daemon build to install: what GET /api/daemon/release answers and what the
// daemon downloads.
type Release struct {
	// Source: "github" (a GitHub release) or "server" (builds the server hosts itself in
	// TON618_DOWNLOADS_DIR/daemon).
	Source  string `json:"source"`
	Version string `json:"version,omitempty"`
	// AssetName is the file for the requested OS and CPU, e.g. ton618-daemon-darwin-arm64.
	AssetName       string `json:"assetName,omitempty"`
	URL             string `json:"url,omitempty"`
	ChecksumsURL    string `json:"checksumsUrl,omitempty"`
	ChecksumsSigURL string `json:"checksumsSigUrl,omitempty"`
	// SHA256 is a second opinion on the asset's hash when one is known (GitHub's own digest,
	// computed when the asset was uploaded). It must agree with the checksums file.
	SHA256      string `json:"sha256,omitempty"`
	NotesURL    string `json:"notesUrl,omitempty"`
	PublishedAt string `json:"publishedAt,omitempty"`
	// Message says why there is no version to offer (no build for this OS, no version file).
	Message string `json:"message,omitempty"`
}

// AssetFamilies are the names the daemon's release assets have had: ton618-daemon-* up to
// 0.2.x and galaxia-daemon-* from 0.3.0 (TON-187). A daemon of either name updates to a release
// of either, so keep every family here through renames.
var AssetFamilies = []string{"ton618", "galaxia"}

// AssetName is a family's daemon binary for an OS and CPU: <family>-daemon-<os>-<arch>.
func AssetName(family, goos, goarch string) string {
	return family + "-daemon-" + goos + "-" + goarch
}

// ChecksumsName is a family's checksums file (sha256sum format), next to the binaries.
func ChecksumsName(family string) string { return family + "-daemon-checksums.txt" }

// VersionFileName is the file with the version of the binaries a server hosts itself
// (`make release-daemon` writes it; GitHub releases carry the version in their tag).
func VersionFileName(family string) string { return family + "-daemon-version.txt" }

// ReleaseSumsName is the release-wide checksums file of a GitHub release (all assets).
const ReleaseSumsName = "SHA256SUMS.txt"

// SupportedPlatform reports whether daemon builds are published for goos/goarch.
func SupportedPlatform(goos, goarch string) bool {
	return (goos == "darwin" || goos == "linux") && (goarch == "arm64" || goarch == "amd64")
}

var sumLineRE = regexp.MustCompile(`^([0-9a-fA-F]{64})\s+\*?(\S.*?)\s*$`)

// ParseChecksums reads `sha256sum` output (`<hex>  <name>` per line) into name → lowercase hex.
func ParseChecksums(text string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		if m := sumLineRE.FindStringSubmatch(strings.TrimRight(line, "\r")); m != nil {
			out[m[2]] = strings.ToLower(m[1])
		}
	}
	return out
}

// DefaultRepo is where releases are published (install.sh and the desktop updater use it too).
const DefaultRepo = "SnowingFox/ton618"

// DefaultAPIBase is the GitHub API.
const DefaultAPIBase = "https://api.github.com"

// ErrNoRelease: the repository has no published (non-draft, non-prerelease) release.
var ErrNoRelease = errors.New("no published release")

// GitHub reads the latest release of a repository.
type GitHub struct {
	HTTP      *http.Client
	APIBase   string // default DefaultAPIBase
	Repo      string // default DefaultRepo
	UserAgent string
	Token     string // optional, raises the API rate limit
}

// GitHubAsset is one file of a GitHub release.
type GitHubAsset struct {
	Name   string `json:"name"`
	URL    string `json:"browser_download_url"`
	Digest string `json:"digest"` // sha256:<hex>, computed by GitHub at upload
}

// GitHubRelease is the part of a GitHub release the update uses.
type GitHubRelease struct {
	TagName     string        `json:"tag_name"`
	HTMLURL     string        `json:"html_url"`
	PublishedAt string        `json:"published_at"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
	Assets      []GitHubAsset `json:"assets"`
}

// LatestRelease is the newest published (non-draft, non-prerelease) release of the repository.
func (g GitHub) LatestRelease(ctx context.Context) (GitHubRelease, error) {
	api := strings.TrimRight(strings.TrimSpace(g.APIBase), "/")
	if api == "" {
		api = DefaultAPIBase
	}
	repo := strings.Trim(strings.TrimSpace(g.Repo), "/")
	if repo == "" {
		repo = DefaultRepo
	}
	client := g.HTTP
	if client == nil {
		apiOrigin, _ := url.Parse(api)
		client = &http.Client{
			Timeout: 20 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 10 {
					return errors.New("stopped after 10 redirects")
				}
				for _, prev := range via {
					if prev.URL != nil && prev.URL.Scheme == "https" && req.URL.Scheme != "https" {
						return fmt.Errorf("refusing HTTPS downgrade redirect to %s", req.URL)
					}
				}
				if apiOrigin == nil || apiOrigin.Host == "" || req.URL.User != nil || !strings.EqualFold(req.URL.Host, apiOrigin.Host) {
					return fmt.Errorf("refusing redirect to untrusted host %s", req.URL.Host)
				}
				return nil
			},
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, api+"/repos/"+repo+"/releases/latest", nil)
	if err != nil {
		return GitHubRelease{}, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	ua := g.UserAgent
	if ua == "" {
		ua = "ton618-daemon"
	}
	req.Header.Set("User-Agent", ua)
	if tok := strings.TrimSpace(g.Token); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := client.Do(req)
	if err != nil {
		return GitHubRelease{}, fmt.Errorf("GitHub releases: %w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case resp.StatusCode == http.StatusNotFound:
		return GitHubRelease{}, ErrNoRelease
	case resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests:
		return GitHubRelease{}, errors.New("GitHub API rate limit reached; trying again later")
	case resp.StatusCode != http.StatusOK:
		return GitHubRelease{}, fmt.Errorf("GitHub releases: HTTP %d", resp.StatusCode)
	}
	var rel GitHubRelease
	if err := json.Unmarshal(body, &rel); err != nil {
		return GitHubRelease{}, fmt.Errorf("GitHub releases: %w", err)
	}
	if rel.Draft || rel.Prerelease || strings.TrimSpace(rel.TagName) == "" {
		return GitHubRelease{}, ErrNoRelease
	}
	return rel, nil
}

// For is the release's daemon build for goos/goarch. A release without that build (or without
// checksums for it) answers with its version and a Message, and no URL.
func (rel GitHubRelease) For(goos, goarch string) Release {
	out := Release{Source: "github", Version: strings.TrimSpace(rel.TagName), NotesURL: rel.HTMLURL, PublishedAt: rel.PublishedAt}
	byName := map[string]GitHubAsset{}
	for _, a := range rel.Assets {
		byName[a.Name] = a
	}
	for _, fam := range AssetFamilies {
		bin, ok := byName[AssetName(fam, goos, goarch)]
		if !ok || bin.URL == "" {
			continue
		}
		sums, ok := byName[ChecksumsName(fam)]
		if !ok {
			sums, ok = byName[ReleaseSumsName]
		}
		if !ok || sums.URL == "" {
			out.Message = fmt.Sprintf("release %s has no checksums for %s", out.Version, bin.Name)
			return out
		}
		out.AssetName, out.URL, out.ChecksumsURL = bin.Name, bin.URL, sums.URL
		if sig, ok := byName[sums.Name+".minisig"]; ok && sig.URL != "" {
			out.ChecksumsSigURL = sig.URL
		} else if sig, ok := byName[sums.Name+".sig"]; ok && sig.URL != "" {
			out.ChecksumsSigURL = sig.URL
		}
		if d := strings.ToLower(strings.TrimSpace(bin.Digest)); strings.HasPrefix(d, "sha256:") {
			out.SHA256 = strings.TrimPrefix(d, "sha256:")
		}
		return out
	}
	out.Message = fmt.Sprintf("release %s has no daemon build for %s/%s", out.Version, goos, goarch)
	return out
}

// FromDir describes the daemon build a server hosts in dir (TON618_DOWNLOADS_DIR/daemon),
// served at baseURL (…/downloads/daemon). ok is false when dir holds no daemon builds.
func FromDir(dir, baseURL, goos, goarch string) (Release, bool) {
	if strings.TrimSpace(dir) == "" {
		return Release{}, false
	}
	base := strings.TrimRight(baseURL, "/")
	for _, fam := range AssetFamilies {
		sumsPath := filepath.Join(dir, ChecksumsName(fam))
		raw, err := os.ReadFile(sumsPath)
		if err != nil {
			continue
		}
		out := Release{Source: "server"}
		asset := AssetName(fam, goos, goarch)
		want, listed := ParseChecksums(string(raw))[asset]
		if _, err := os.Stat(filepath.Join(dir, asset)); err != nil || !listed {
			out.Message = fmt.Sprintf("this server hosts no daemon build for %s/%s", goos, goarch)
			return out, true
		}
		v, err := os.ReadFile(filepath.Join(dir, VersionFileName(fam)))
		version := strings.TrimSpace(string(v))
		if err != nil || version == "" {
			out.Message = "this server's daemon builds have no " + VersionFileName(fam) + "; not offering an update"
			return out, true
		}
		if _, ok := Parse(version); !ok {
			out.Message = fmt.Sprintf("%s says %q, which is not a version", VersionFileName(fam), version)
			return out, true
		}
		out.Version = version
		out.AssetName = asset
		out.URL = base + "/" + asset
		out.ChecksumsURL = base + "/" + ChecksumsName(fam)
		for _, ext := range []string{".minisig", ".sig"} {
			sigName := ChecksumsName(fam) + ext
			if st, err := os.Stat(filepath.Join(dir, sigName)); err == nil && !st.IsDir() {
				out.ChecksumsSigURL = base + "/" + sigName
				break
			}
		}
		out.SHA256 = want
		return out, true
	}
	return Release{}, false
}
