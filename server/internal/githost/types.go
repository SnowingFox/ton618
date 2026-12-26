// Package githost defines the git-host abstraction across GitHub (first-class via the platform
// GitHub App) and GitLab.com / self-hosted GitLab-compatible hosts (native git over HTTPS + a
// sealed per-user OAuth or personal access token).
package githost

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// HostKind identifies the hosting platform behind a git remote URL.
type HostKind string

const (
	HostGitHub  HostKind = "github" // github.com (first-class via GitHub App)
	HostGitLab  HostKind = "gitlab" // gitlab.com or self-hosted GitLab-compatible host (API v4 + HTTPS git)
	HostGeneric HostKind = "git"    // other HTTPS/SSH git host (native git only unless probed/configured)
)

// TokenKind identifies how a per-user git host token authenticates against the host's REST API
// and git-over-HTTPS transport.
type TokenKind string

const (
	TokenPAT   TokenKind = "pat"   // Personal / Project / Group Access Token (PRIVATE-TOKEN header)
	TokenOAuth TokenKind = "oauth" // OAuth2 access token (Authorization: Bearer header, git user "oauth2")
)

// HasAPI reports whether hosts of this kind have an API that a saved token is checked with.
func (k HostKind) HasAPI() bool { return k == HostGitLab }

// Plain reports whether nothing but git is known to work with the host.
func (k HostKind) Plain() bool { return k == HostGeneric || k == "" }

// ParseTokenHost reads the kind of a host that people save a token for ("" = gitlab).
func ParseTokenHost(raw string) (HostKind, bool) {
	switch k := HostKind(strings.ToLower(strings.TrimSpace(raw))); k {
	case "":
		return HostGitLab, true
	case HostGitLab, HostGeneric:
		return k, true
	}
	return "", false
}

// Shown is the kind as the page for a new project knows it: a plain host is "generic".
func (k HostKind) Shown() string {
	if k.Plain() {
		return "generic"
	}
	return string(k)
}

// RepoRef is a normalized git repository reference parsed from an HTTPS, SSH or SCP-like URL.
type RepoRef struct {
	HostKind   HostKind `json:"hostKind"`
	Host       string   `json:"host"`                 // lowercase host or host:port (default ports stripped)
	RepoPath   string   `json:"repoPath"`             // full path without leading "/" or ".git" (supports nested subgroups)
	Owner      string   `json:"owner"`                // namespace before the last "/" (e.g. "group/subgroup")
	Name       string   `json:"name"`                 // repository short name (last segment)
	HTTPSURL   string   `json:"httpsUrl"`             // canonical https://<host>/<repoPath>.git (never carries credentials)
	WebURL     string   `json:"webUrl"`               // canonical https://<host>/<repoPath>
	APIBaseURL string   `json:"apiBaseUrl,omitempty"` // https://api.github.com or https://<host>/api/v4
	// Scheme is the input URL's transport scheme ("https", "ssh", "scp").
	Scheme string `json:"scheme,omitempty"`
}

// NormalizedRemote returns "<host>/<repoPath>" in lowercase for host and canonical path case.
func (r RepoRef) NormalizedRemote() string {
	if r.Host == "" || r.RepoPath == "" {
		return ""
	}
	return r.Host + "/" + r.RepoPath
}

// ChangeRequestRef is a parsed pull request or merge request URL.
type ChangeRequestRef struct {
	HostKind HostKind `json:"hostKind"`
	Host     string   `json:"host"`
	RepoPath string   `json:"repoPath"`
	Number   int      `json:"number"` // GitHub PR number or GitLab MR IID
	Kind     string   `json:"kind"`   // "pr" | "mr"
	URL      string   `json:"url"`
}

// GitCredential is short-lived or per-user HTTPS credential material for native git operations
// (clone, fetch, push). Secret must never be logged, written into URLs, or placed in argv.
type GitCredential struct {
	Username  string     `json:"username"`
	Secret    string     `json:"-"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	// Source names who/what issued the credential ("github_app:123", "user:<id>", etc.) for audit logs.
	Source string `json:"source,omitempty"`
	// HostKind records the provider that minted this credential.
	HostKind HostKind `json:"hostKind,omitempty"`
	// UserID is the ton618 user whose token was used (empty for app/public credentials).
	UserID string `json:"userId,omitempty"`
	// TokenVersion uniquely identifies the stored credential revision (id + updatedAt) so caches
	// keyed by credential identity automatically miss across all workspaces on rotation or deletion.
	TokenVersion string `json:"-"`
}

// RepoInfo is host-agnostic repository metadata.
type RepoInfo struct {
	Ref           RepoRef `json:"ref"`
	DefaultBranch string  `json:"defaultBranch,omitempty"`
	Private       bool    `json:"private"`
	Description   string  `json:"description,omitempty"`
	CloneURL      string  `json:"cloneUrl"`
	WebURL        string  `json:"webUrl"`
}

// ChangeRequest unifies a GitHub Pull Request and a GitLab Merge Request.
type ChangeRequest struct {
	Number      int      `json:"number"` // GitHub PR number or GitLab MR IID
	HostKind    HostKind `json:"hostKind"`
	Host        string   `json:"host"`
	Kind        string   `json:"kind"` // "pr" | "mr"
	RepoPath    string   `json:"repoPath"`
	RepoName    string   `json:"repoName"`
	Title       string   `json:"title"`
	HTMLURL     string   `json:"htmlUrl"`
	State       string   `json:"state"` // open | closed | merged
	Draft       bool     `json:"draft"`
	Merged      bool     `json:"merged"`
	HeadRef     string   `json:"headRef"`
	HeadSHA     string   `json:"headSha,omitempty"`
	BaseRef     string   `json:"baseRef"`
	UpdatedAt   string   `json:"updatedAt,omitempty"`
	ChecksState string   `json:"checksState,omitempty"` // passing | failing | pending | none
	Author      string   `json:"author,omitempty"`
	MergedAt    string   `json:"mergedAt,omitempty"`
	ClosedAt    string   `json:"closedAt,omitempty"`
}

// CreateCRInput opens a pull request or merge request.
type CreateCRInput struct {
	Head  string `json:"head"`
	Base  string `json:"base"`
	Title string `json:"title"`
	Body  string `json:"body,omitempty"`
	Draft bool   `json:"draft,omitempty"`
}

// ProbeResult is the result of probing a git host's REST API to detect its kind.
type ProbeResult struct {
	Host         string   `json:"host"`
	HostKind     HostKind `json:"hostKind"`
	Detected     bool     `json:"detected"`
	APIBaseURL   string   `json:"apiBaseUrl,omitempty"`
	Version      string   `json:"version,omitempty"`
	AuthRequired bool     `json:"authRequired,omitempty"`
}

// TokenVerifyResult is the identity & scope metadata returned when verifying a per-user token.
type TokenVerifyResult struct {
	Host          string     `json:"host"`
	HostKind      HostKind   `json:"hostKind"`
	Login         string     `json:"login,omitempty"`
	Name          string     `json:"name,omitempty"`
	Email         string     `json:"email,omitempty"`
	UserID        int64      `json:"userId,omitempty"`
	ProjectScoped bool       `json:"projectScoped,omitempty"`
	Scopes        []string   `json:"scopes,omitempty"`
	ExpiresAt     *time.Time `json:"expiresAt,omitempty"`
	Version       string     `json:"version,omitempty"`
}

// Common sentinel errors returned by providers and the registry.
var (
	ErrNotConfigured          = errors.New("git host provider is not configured")
	ErrAuthRequired           = errors.New("git host authentication is required")
	ErrSandboxTokenNotAllowed = errors.New("account-wide git host token is not enabled for cloud sandboxes; use a project-scoped token or opt in explicitly")
	ErrHostUnsupported        = errors.New("git host does not support this operation")
	ErrBlockedHost            = errors.New("git host address is blocked by network policy")
	ErrInvalidURL             = errors.New("invalid git repository URL")
	errPortRefused            = fmt.Errorf("%w: non-standard port refused", ErrBlockedHost)
)

// ErrChangeRequestExists means an open PR/MR for the head branch already exists.
type ErrChangeRequestExists struct {
	Existing ChangeRequest
}

func (e *ErrChangeRequestExists) Error() string {
	noun := "pull request"
	if e.Existing.Kind == "mr" {
		noun = "merge request"
	}
	return fmt.Sprintf("a %s for %s already exists: %s", noun, e.Existing.HeadRef, e.Existing.HTMLURL)
}

// APIError captures a non-2xx REST response from a git host without leaking credentials.
type APIError struct {
	Host       string
	StatusCode int
	Message    string
}

func (e *APIError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("%s returned HTTP %d: %s", e.Host, e.StatusCode, e.Message)
	}
	return fmt.Sprintf("%s returned HTTP %d", e.Host, e.StatusCode)
}

// IsAPIStatus reports whether err wraps an APIError with one of codes.
func IsAPIStatus(err error, codes ...int) bool {
	var ae *APIError
	if !errors.As(err, &ae) {
		return false
	}
	for _, c := range codes {
		if ae.StatusCode == c {
			return true
		}
	}
	return false
}
