package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	defaultReleaseAPIBaseURL = "https://api.github.com"
	defaultReleaseRepo       = "SnowingFox/ton618"
	defaultUpdateCacheTTL    = 15 * time.Minute
	updateFetchTimeout       = 5 * time.Second
)

// UpdateCheckInfo is the JSON payload returned by GET /api/updates and POST /api/updates/check.
type UpdateCheckInfo struct {
	CurrentVersion string `json:"currentVersion"`
	LatestVersion  string `json:"latestVersion"`
	Available      bool   `json:"available"`
	ReleaseURL     string `json:"releaseUrl,omitempty"`
	ReleaseNotes   string `json:"releaseNotes,omitempty"`
	PublishedAt    string `json:"publishedAt,omitempty"`
	CheckedAt      string `json:"checkedAt"`
	Source         string `json:"source"`
	Error          string `json:"error,omitempty"`
}

type githubReleasePayload struct {
	TagName     string `json:"tag_name"`
	Name        string `json:"name"`
	Body        string `json:"body"`
	HTMLURL     string `json:"html_url"`
	PublishedAt string `json:"published_at"`
	Draft       bool   `json:"draft"`
	Prerelease  bool   `json:"prerelease"`
}

// updateChecker caches GitHub release checks with single-flight coalescing.
type updateChecker struct {
	mu          sync.Mutex
	cached      *UpdateCheckInfo
	cachedAt    time.Time
	inFlight    chan struct{}
	inFlightRes UpdateCheckInfo

	httpClient *http.Client
	cacheTTL   time.Duration
	apiBaseURL func() string
	repo       func() string
	version    func() string
}

func newUpdateChecker() *updateChecker {
	return &updateChecker{
		httpClient: &http.Client{Timeout: updateFetchTimeout},
		cacheTTL:   defaultUpdateCacheTTL,
		apiBaseURL: func() string {
			if v := strings.TrimRight(strings.TrimSpace(os.Getenv("GALAXIA_RELEASE_API_BASE_URL")), "/"); v != "" {
				return v
			}
			return defaultReleaseAPIBaseURL
		},
		repo: func() string {
			if v := strings.Trim(strings.TrimSpace(os.Getenv("GALAXIA_RELEASE_REPO")), "/"); v != "" {
				return v
			}
			return defaultReleaseRepo
		},
		version: func() string { return ServerVersion },
	}
}

func (c *updateChecker) Check(ctx context.Context, force bool) UpdateCheckInfo {
	c.mu.Lock()
	if !force && c.cached != nil && time.Since(c.cachedAt) < c.cacheTTL {
		res := *c.cached
		c.mu.Unlock()
		return res
	}
	if ch := c.inFlight; ch != nil {
		c.mu.Unlock()
		select {
		case <-ch:
			c.mu.Lock()
			res := c.inFlightRes
			c.mu.Unlock()
			return res
		case <-ctx.Done():
			return UpdateCheckInfo{
				CurrentVersion: normalizeVersionTag(c.version()),
				LatestVersion:  normalizeVersionTag(c.version()),
				Available:      false,
				CheckedAt:      time.Now().UTC().Format(time.RFC3339Nano),
				Source:         "github",
				Error:          ctx.Err().Error(),
			}
		}
	}

	ch := make(chan struct{})
	c.inFlight = ch
	c.mu.Unlock()

	var res UpdateCheckInfo
	completed := false
	defer func() {
		if !completed {
			res = UpdateCheckInfo{
				CurrentVersion: normalizeVersionTag(c.version()),
				LatestVersion:  normalizeVersionTag(c.version()),
				Available:      false,
				CheckedAt:      time.Now().UTC().Format(time.RFC3339Nano),
				Source:         "github",
				Error:          "update check aborted",
			}
		}
		c.mu.Lock()
		c.inFlightRes = res
		if completed && res.Error == "" {
			cp := res
			c.cached = &cp
			c.cachedAt = time.Now()
		}
		if c.inFlight == ch {
			c.inFlight = nil
		}
		close(ch)
		c.mu.Unlock()
	}()

	fetchCtx, cancel := context.WithTimeout(context.Background(), updateFetchTimeout)
	defer cancel()
	res = c.fetchLatest(fetchCtx)
	completed = true

	return res
}

func (c *updateChecker) fetchLatest(ctx context.Context) UpdateCheckInfo {
	current := normalizeVersionTag(c.version())
	repo := c.repo()
	releasesPageURL := fmt.Sprintf("https://github.com/%s/releases", repo)
	now := time.Now().UTC().Format(time.RFC3339Nano)

	endpoint := fmt.Sprintf("%s/repos/%s/releases/latest", c.apiBaseURL(), repo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return UpdateCheckInfo{
			CurrentVersion: current,
			LatestVersion:  current,
			Available:      false,
			ReleaseURL:     releasesPageURL,
			CheckedAt:      now,
			Source:         "github",
			Error:          err.Error(),
		}
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "galaxia-server/"+current)
	if token := strings.TrimSpace(os.Getenv("GALAXIA_GITHUB_TOKEN")); token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return UpdateCheckInfo{
			CurrentVersion: current,
			LatestVersion:  current,
			Available:      false,
			ReleaseURL:     releasesPageURL,
			CheckedAt:      now,
			Source:         "github",
			Error:          err.Error(),
		}
	}
	defer resp.Body.Close()

	// 404 on /releases/latest means no stable release has been published yet.
	if resp.StatusCode == http.StatusNotFound {
		return UpdateCheckInfo{
			CurrentVersion: current,
			LatestVersion:  current,
			Available:      false,
			ReleaseURL:     releasesPageURL,
			CheckedAt:      now,
			Source:         "github",
		}
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		msg := fmt.Sprintf("GitHub releases API returned HTTP %d", resp.StatusCode)
		if resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests {
			msg = "GitHub API rate limit reached; try again later"
		}
		return UpdateCheckInfo{
			CurrentVersion: current,
			LatestVersion:  current,
			Available:      false,
			ReleaseURL:     releasesPageURL,
			CheckedAt:      now,
			Source:         "github",
			Error:          msg,
		}
	}

	var payload githubReleasePayload
	if err := json.NewDecoder(http.MaxBytesReader(nil, resp.Body, 2<<20)).Decode(&payload); err != nil {
		return UpdateCheckInfo{
			CurrentVersion: current,
			LatestVersion:  current,
			Available:      false,
			ReleaseURL:     releasesPageURL,
			CheckedAt:      now,
			Source:         "github",
			Error:          "failed to parse release response",
		}
	}

	if payload.Draft || payload.Prerelease || strings.TrimSpace(payload.TagName) == "" {
		return UpdateCheckInfo{
			CurrentVersion: current,
			LatestVersion:  current,
			Available:      false,
			ReleaseURL:     releasesPageURL,
			CheckedAt:      now,
			Source:         "github",
		}
	}

	latest := normalizeVersionTag(payload.TagName)
	releaseURL := strings.TrimSpace(payload.HTMLURL)
	if releaseURL == "" {
		releaseURL = fmt.Sprintf("https://github.com/%s/releases/tag/%s", repo, payload.TagName)
	}
	notes := strings.TrimSpace(payload.Body)
	if runes := []rune(notes); len(runes) > 4000 {
		notes = string(runes[:4000]) + "\n…"
	}

	return UpdateCheckInfo{
		CurrentVersion: current,
		LatestVersion:  latest,
		Available:      IsNewerVersion(latest, current),
		ReleaseURL:     releaseURL,
		ReleaseNotes:   notes,
		PublishedAt:    strings.TrimSpace(payload.PublishedAt),
		CheckedAt:      now,
		Source:         "github",
	}
}

func (s *Server) handleGetUpdates(w http.ResponseWriter, r *http.Request) {
	info := s.updates.Check(r.Context(), false)
	writeJSON(w, http.StatusOK, info)
}

func (s *Server) handleCheckUpdates(w http.ResponseWriter, r *http.Request) {
	info := s.updates.Check(r.Context(), true)
	writeJSON(w, http.StatusOK, info)
}

// --- Semver parsing & comparison ---

var (
	semverRe      = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z.-]+))?(?:\+[0-9A-Za-z.-]+)?$`)
	gitDescribeRe = regexp.MustCompile(`^\d+\-g[0-9a-f]+(-dirty)?$`)
)

type parsedSemver struct {
	major      int
	minor      int
	patch      int
	prerelease []string
}

func normalizeVersionTag(raw string) string {
	return strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(raw), "v"), "V")
}

func parseSemver(raw string) (parsedSemver, bool) {
	trimmed := strings.TrimSpace(raw)
	m := semverRe.FindStringSubmatch(trimmed)
	if m == nil {
		return parsedSemver{}, false
	}
	if m[4] != "" && (gitDescribeRe.MatchString(m[4]) || strings.EqualFold(m[4], "dev") || strings.EqualFold(m[4], "dirty")) {
		// Dev/git-describe builds cannot be reliably ordered against release tags.
		return parsedSemver{}, false
	}
	major, err1 := strconv.Atoi(m[1])
	minor, err2 := strconv.Atoi(m[2])
	patch, err3 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil || err3 != nil {
		return parsedSemver{}, false
	}
	var pre []string
	if m[4] != "" {
		pre = strings.Split(m[4], ".")
	}
	return parsedSemver{major: major, minor: minor, patch: patch, prerelease: pre}, true
}

func comparePrereleaseIdent(a, b string) int {
	ai, aErr := strconv.Atoi(a)
	bi, bErr := strconv.Atoi(b)
	switch {
	case aErr == nil && bErr == nil:
		if ai < bi {
			return -1
		}
		if ai > bi {
			return 1
		}
		return 0
	case aErr == nil:
		return -1
	case bErr == nil:
		return 1
	default:
		return strings.Compare(a, b)
	}
}

// CompareSemver compares two semver strings (-1 if left < right, 0 if equal or unparseable, 1 if left > right).
func CompareSemver(left, right string) (int, bool) {
	l, okL := parseSemver(left)
	r, okR := parseSemver(right)
	if !okL || !okR {
		return 0, false
	}
	if l.major != r.major {
		if l.major < r.major {
			return -1, true
		}
		return 1, true
	}
	if l.minor != r.minor {
		if l.minor < r.minor {
			return -1, true
		}
		return 1, true
	}
	if l.patch != r.patch {
		if l.patch < r.patch {
			return -1, true
		}
		return 1, true
	}
	if len(l.prerelease) == 0 && len(r.prerelease) == 0 {
		return 0, true
	}
	if len(l.prerelease) == 0 {
		return 1, true
	}
	if len(r.prerelease) == 0 {
		return -1, true
	}
	n := len(l.prerelease)
	if len(r.prerelease) < n {
		n = len(r.prerelease)
	}
	for i := 0; i < n; i++ {
		if cmp := comparePrereleaseIdent(l.prerelease[i], r.prerelease[i]); cmp != 0 {
			return cmp, true
		}
	}
	if len(l.prerelease) < len(r.prerelease) {
		return -1, true
	}
	if len(l.prerelease) > len(r.prerelease) {
		return 1, true
	}
	return 0, true
}

// IsNewerVersion returns true iff latest and current are valid semver versions and latest > current.
func IsNewerVersion(latest, current string) bool {
	cmp, ok := CompareSemver(latest, current)
	return ok && cmp > 0
}
