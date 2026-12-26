package githost

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
)

var (
	hostLabelRe    = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9.-]{0,251}[a-z0-9])?$`)
	pathSegmentRe  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	scpGitURLRe    = regexp.MustCompile(`^(?:([A-Za-z0-9._-]+)@)?([A-Za-z0-9._-]+):(.+)$`)
	ghPullURLRe    = regexp.MustCompile(`(?i)^https?://(?:www\.)?github\.com/([A-Za-z0-9._-]+)/([A-Za-z0-9._-]+)/pull/(\d+)(?:[/?#].*)?$`)
	glMRURLRe      = regexp.MustCompile(`(?i)^https?://([^/\s]+)/(.+?)/-/merge_requests/(\d+)(?:[/?#].*)?$`)
	glLegacyMRRe   = regexp.MustCompile(`(?i)^https?://([^/\s]+)/(.+?)/merge_requests/(\d+)(?:[/?#].*)?$`)
	transportHlpRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*::`)
)

// NormalizeHost turns a user-supplied host or base URL ("https://GitLab.Example.com/",
// "gitlab.com:443", "git.example.com:8443") into a canonical lowercase "host" or "host:port"
// (stripping default HTTPS port 443 and "www." for github.com/gitlab.com).
func NormalizeHost(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("%w: host is required", ErrInvalidURL)
	}
	if hasUnsafeRune(s) || strings.ContainsAny(s, " \t\r\n\\") {
		return "", fmt.Errorf("%w: host contains whitespace or control characters", ErrInvalidURL)
	}
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil || u.Host == "" {
			return "", fmt.Errorf("%w: invalid host URL", ErrInvalidURL)
		}
		if u.Scheme != "https" && u.Scheme != "http" {
			return "", fmt.Errorf("%w: host URL must use https://", ErrInvalidURL)
		}
		if u.User != nil {
			return "", fmt.Errorf("%w: host URL must not contain credentials", ErrInvalidURL)
		}
		s = u.Host
	} else {
		// Strip any accidental trailing slash.
		s = strings.TrimRight(s, "/")
		if strings.Contains(s, "/") {
			return "", fmt.Errorf("%w: host must not contain a path", ErrInvalidURL)
		}
	}
	host := strings.ToLower(s)
	hostname := host
	port := ""
	if h, p, err := net.SplitHostPort(host); err == nil {
		hostname, port = h, p
		n, perr := strconv.Atoi(port)
		if perr != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
			return "", fmt.Errorf("%w: invalid port %q", ErrInvalidURL, port)
		}
	} else if strings.Contains(host, ":") {
		// Bare IPv6 or malformed host:port — reject IP literals unless valid host:port.
		return "", fmt.Errorf("%w: invalid host %q", ErrInvalidURL, raw)
	}
	if !hostLabelRe.MatchString(hostname) || strings.Contains(hostname, "..") {
		return "", fmt.Errorf("%w: invalid host %q", ErrInvalidURL, raw)
	}
	if hostname == "www.github.com" {
		hostname = "github.com"
	} else if hostname == "www.gitlab.com" {
		hostname = "gitlab.com"
	}
	if port == "" || port == "443" {
		return hostname, nil
	}
	return hostname + ":" + port, nil
}

// DetectHostKind determines the git host kind purely from the normalized hostname (no network).
//   - github.com / www.github.com → HostGitHub (first-class via GitHub App)
//   - gitlab.com / www.gitlab.com / gitlab.* / *.gitlab.* / gitlab-* → HostGitLab
//   - everything else → HostGeneric (callers may consult saved per-user host configs or ProbeHost)
func DetectHostKind(host string) HostKind {
	h := strings.ToLower(strings.TrimSpace(host))
	if hp, _, err := net.SplitHostPort(h); err == nil {
		h = hp
	}
	switch h {
	case "github.com", "www.github.com":
		return HostGitHub
	case "gitlab.com", "www.gitlab.com":
		return HostGitLab
	}
	if strings.HasPrefix(h, "gitlab.") || strings.HasPrefix(h, "gitlab-") ||
		strings.Contains(h, ".gitlab.") || strings.Contains(h, ".gitlab-") {
		return HostGitLab
	}
	return HostGeneric
}

// APIBaseURLFor returns the default REST API base URL for (host, kind).
func APIBaseURLFor(host string, kind HostKind) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if host == "" {
		return ""
	}
	switch kind {
	case HostGitHub:
		if host == "github.com" || host == "www.github.com" {
			return "https://api.github.com"
		}
		return "https://" + host + "/api/v3"
	case HostGitLab:
		return "https://" + host + "/api/v4"
	default:
		return ""
	}
}

// Address is the address of a repository that a client names: "owner/name" is one on GitHub, as older clients send it.
func Address(raw string) string {
	raw = strings.TrimSpace(raw)
	if slug := githubapp.RepoSlugFromURL(raw); slug != "" {
		return "https://github.com/" + slug + ".git"
	}
	return raw
}

// SameRepository reports whether two addresses are of one repository.
func SameRepository(a, b string) bool {
	x, errX := ParseURL(a)
	y, errY := ParseURL(b)
	return errX == nil && errY == nil && strings.EqualFold(x.NormalizedRemote(), y.NormalizedRemote())
}

// ParseURL parses an HTTPS, SSH (`ssh://`), or SCP-like (`git@host:path`) git repository URL
// into a normalized RepoRef, preserving nested namespaces (e.g. GitLab subgroups
// `group/subgroup/repo`). Credentials embedded in URLs, queries, fragments, local paths, and
// git remote transport helpers (`ext::`) are rejected.
func ParseURL(raw string) (RepoRef, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return RepoRef{}, fmt.Errorf("%w: repository URL is required", ErrInvalidURL)
	}
	if strings.HasPrefix(s, "-") || hasUnsafeRune(s) || strings.ContainsAny(s, " \t\r\n\\") {
		return RepoRef{}, fmt.Errorf("%w: repository URL contains unsafe characters", ErrInvalidURL)
	}
	if transportHlpRe.MatchString(s) {
		return RepoRef{}, fmt.Errorf("%w: git transport helpers are not allowed", ErrInvalidURL)
	}

	var (
		scheme   string
		rawHost  string
		rawPath  string
		httpPort string
	)

	if i := strings.Index(s, "://"); i >= 0 {
		sc := strings.ToLower(s[:i])
		if sc != "https" && sc != "ssh" {
			return RepoRef{}, fmt.Errorf("%w: unsupported scheme %q (use https://, ssh:// or git@host:path)", ErrInvalidURL, sc)
		}
		u, err := url.Parse(s)
		if err != nil || u.Host == "" || u.Opaque != "" {
			return RepoRef{}, fmt.Errorf("%w: malformed URL", ErrInvalidURL)
		}
		if u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(s, "?#") {
			return RepoRef{}, fmt.Errorf("%w: repository URL must not contain query or fragment", ErrInvalidURL)
		}
		if u.User != nil {
			if _, hasPW := u.User.Password(); hasPW || sc == "https" {
				return RepoRef{}, fmt.Errorf("%w: repository URL must not contain credentials", ErrInvalidURL)
			}
		}
		scheme = sc
		rawHost = u.Hostname()
		if sc == "https" && u.Port() != "" && u.Port() != "443" {
			httpPort = u.Port()
		}
		// Note: for ssh://git@host:2222/group/repo.git, SSH port 2222 is NOT the HTTPS port;
		// canonical HTTPS host drops the SSH port.
		rawPath = u.Path
	} else {
		// SCP-like: [user@]host:path (reject local paths with "/" before ":").
		colon := strings.Index(s, ":")
		if colon <= 0 || strings.Contains(s[:colon], "/") {
			return RepoRef{}, fmt.Errorf("%w: expected https://, ssh:// or git@host:owner/repo", ErrInvalidURL)
		}
		m := scpGitURLRe.FindStringSubmatch(s)
		if m == nil {
			return RepoRef{}, fmt.Errorf("%w: malformed scp-like git URL", ErrInvalidURL)
		}
		scheme = "scp"
		rawHost = m[2]
		rawPath = m[3]
	}

	hostInput := rawHost
	if httpPort != "" {
		hostInput = rawHost + ":" + httpPort
	}
	host, err := NormalizeHost(hostInput)
	if err != nil {
		return RepoRef{}, err
	}

	repoPath, owner, name, err := normalizeRepoPath(rawPath)
	if err != nil {
		return RepoRef{}, err
	}

	kind := DetectHostKind(host)
	// GitHub repositories always have exactly two segments (owner/repo).
	if kind == HostGitHub && strings.Count(repoPath, "/") != 1 {
		parts := strings.Split(repoPath, "/")
		if len(parts) >= 2 {
			// Accept browser URLs like https://github.com/owner/repo/tree/main cleanly only if not
			// arbitrary deep paths — keep strict 2-segment rule for clone URLs.
			return RepoRef{}, fmt.Errorf("%w: github.com repositories must be owner/repo", ErrInvalidURL)
		}
	}

	return RepoRef{
		HostKind:   kind,
		Host:       host,
		RepoPath:   repoPath,
		Owner:      owner,
		Name:       name,
		HTTPSURL:   "https://" + host + "/" + repoPath + ".git",
		WebURL:     "https://" + host + "/" + repoPath,
		APIBaseURL: APIBaseURLFor(host, kind),
		Scheme:     scheme,
	}, nil
}

// normalizeRepoPath cleans a repository path ("/group/sub/repo.git" → "group/sub/repo",
// owner="group/sub", name="repo"). At least two path segments are required; traversal segments
// ("." / "..") and unsafe characters are rejected.
func normalizeRepoPath(raw string) (fullPath, owner, name string, err error) {
	p := strings.TrimSpace(raw)
	if strings.ContainsAny(p, "?#\\") {
		return "", "", "", fmt.Errorf("%w: invalid repository path", ErrInvalidURL)
	}
	p = strings.Trim(p, "/")
	p = strings.TrimSuffix(p, ".git")
	p = strings.TrimSuffix(p, "/")
	if p == "" {
		return "", "", "", fmt.Errorf("%w: repository path is empty", ErrInvalidURL)
	}
	parts := strings.Split(p, "/")
	if len(parts) < 2 {
		return "", "", "", fmt.Errorf("%w: repository path must include namespace and repository name", ErrInvalidURL)
	}
	// Strip GitLab web-URL suffixes like /-/tree/main or /-/merge_requests/12 if a user pasted a browser URL.
	for i, seg := range parts {
		if seg == "-" && i >= 2 {
			parts = parts[:i]
			break
		}
	}
	if len(parts) < 2 {
		return "", "", "", fmt.Errorf("%w: repository path must include namespace and repository name", ErrInvalidURL)
	}
	for i, seg := range parts {
		if i == len(parts)-1 {
			seg = strings.TrimSuffix(seg, ".git")
			parts[i] = seg
		}
		if seg == "" || seg == "." || seg == ".." || !pathSegmentRe.MatchString(seg) {
			return "", "", "", fmt.Errorf("%w: invalid repository path segment %q", ErrInvalidURL, seg)
		}
	}
	fullPath = strings.Join(parts, "/")
	owner = strings.Join(parts[:len(parts)-1], "/")
	name = parts[len(parts)-1]
	return fullPath, owner, name, nil
}

// ParseChangeRequestURL parses a GitHub PR URL (`https://github.com/owner/repo/pull/42`) or
// a GitLab / self-hosted GitLab-compatible MR URL (`https://host/group[/sub...]/repo/-/merge_requests/12`
// or legacy `.../merge_requests/12`). Returns ok=false when raw is not a recognized PR/MR URL.
func ParseChangeRequestURL(raw string) (ChangeRequestRef, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ChangeRequestRef{}, false
	}
	if m := ghPullURLRe.FindStringSubmatch(s); len(m) == 4 {
		n, err := strconv.Atoi(m[3])
		if err != nil || n <= 0 {
			return ChangeRequestRef{}, false
		}
		repoPath := m[1] + "/" + m[2]
		return ChangeRequestRef{
			HostKind: HostGitHub,
			Host:     "github.com",
			RepoPath: repoPath,
			Number:   n,
			Kind:     "pr",
			URL:      fmt.Sprintf("https://github.com/%s/pull/%d", repoPath, n),
		}, true
	}
	for _, re := range []*regexp.Regexp{glMRURLRe, glLegacyMRRe} {
		m := re.FindStringSubmatch(s)
		if len(m) != 4 {
			continue
		}
		host, err := NormalizeHost(m[1])
		if err != nil || host == "github.com" {
			continue
		}
		repoPath, _, _, err := normalizeRepoPath(m[2])
		if err != nil {
			continue
		}
		n, err := strconv.Atoi(m[3])
		if err != nil || n <= 0 {
			continue
		}
		return ChangeRequestRef{
			HostKind: HostGitLab,
			Host:     host,
			RepoPath: repoPath,
			Number:   n,
			Kind:     "mr",
			URL:      fmt.Sprintf("https://%s/%s/-/merge_requests/%d", host, repoPath, n),
		}, true
	}
	return ChangeRequestRef{}, false
}

func hasUnsafeRune(s string) bool {
	if !utf8.ValidString(s) {
		return true
	}
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
		if r >= 0x80 && !unicode.IsPrint(r) {
			return true
		}
	}
	return false
}
