package githost

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
)

// RegistryOptions wires the providers inside a Registry.
type RegistryOptions struct {
	GitHub *githubapp.Platform
	Store  TokenStore
	Policy DialPolicy
	// GitLabBaseURLOverride is test-only (forwarded to GitLabOptions.BaseURLOverride).
	GitLabBaseURLOverride func(host string) string
}

// Registry resolves any Git repository URL into a RepoRef and selects the matching Provider:
//   - github.com → GitHubProvider (first-class GitHub App)
//   - gitlab.com / gitlab.* / hosts saved as gitlab / hosts probed as GitLab-compatible → GitLabProvider
//   - everything else → ErrHostUnsupported (caller may still use native unauthenticated/device git)
type Registry struct {
	github  *GitHubProvider
	gitlab  *GitLabProvider
	generic *GenericGitProvider
	store   TokenStore
	policy  DialPolicy
	baseOvr func(host string) string
}

// NewRegistry creates a Registry with GitHub (first-class) and GitLab / self-hosted GitLab-compatible providers.
func NewRegistry(opts RegistryOptions) *Registry {
	return &Registry{
		github: NewGitHubProvider(opts.GitHub),
		gitlab: NewGitLabProvider(GitLabOptions{
			Store:           opts.Store,
			Policy:          opts.Policy,
			BaseURLOverride: opts.GitLabBaseURLOverride,
		}),
		generic: NewGenericGitProvider(opts.Store),
		store:   opts.Store,
		policy:  opts.Policy,
		baseOvr: opts.GitLabBaseURLOverride,
	}
}

// GitHub returns the underlying GitHubProvider.
func (r *Registry) GitHub() *GitHubProvider { return r.github }

// GitLab returns the underlying GitLabProvider.
func (r *Registry) GitLab() *GitLabProvider { return r.gitlab }

// Policy returns the DialPolicy enforced by this registry.
func (r *Registry) Policy() DialPolicy { return r.policy }

// ProbeTargetURL builds the HTTPS Smart Git info/refs endpoint and an SSRF-guarded HTTP client
// honoring this registry's DialPolicy (and any test-only base URL override).
func (r *Registry) ProbeTargetURL(ref RepoRef, timeout time.Duration) (string, *http.Client) {
	base := "https://" + ref.Host
	targetHost := ref.Host
	if r.baseOvr != nil {
		if ovr := strings.TrimRight(strings.TrimSpace(r.baseOvr(ref.Host)), "/"); ovr != "" {
			base = ovr
			if u, err := url.Parse(ovr); err == nil && u.Host != "" {
				targetHost = u.Host
			}
		}
	}
	client := r.gitlab.httpClient(ref.Host)
	if timeout > 0 {
		cp := *client
		cp.Timeout = timeout
		client = &cp
	}
	if targetHost != ref.Host && r.policy.AllowAllForTests {
		client = r.policy.NewHTTPClient(targetHost, timeout)
	}
	return base + "/" + ref.RepoPath + ".git/info/refs?service=git-upload-pack", client
}

// Resolve parses repoURL and refines its HostKind using any saved per-user token configuration
// for the acting person (so a self-hosted host like "code.example.org" registered as
// "gitlab" is recognized automatically even though its hostname doesn't contain "gitlab").
func (r *Registry) Resolve(ctx context.Context, repoURL string, auth AuthContext) (RepoRef, Provider, error) {
	ref, err := ParseURL(repoURL)
	if err != nil {
		return RepoRef{}, nil, err
	}
	if ref.HostKind == HostGitHub {
		return ref, r.github, nil
	}
	// Consult saved per-user host tokens first to learn the configured host kind for custom domains.
	if r.store != nil {
		if uid := auth.ActingUserID; uid != "" {
			row, gerr := r.store.GetUserGitHostToken(ctx, uid, ref.Host)
			if gerr != nil && !errors.Is(gerr, db.ErrNotFound) {
				return ref, nil, gerr
			}
			if HostKind(row.HostKind) == HostGitLab {
				ref.HostKind = HostGitLab
				ref.APIBaseURL = APIBaseURLFor(ref.Host, HostGitLab)
				return ref, r.gitlab, nil
			}
			if HostKind(row.HostKind) == HostGeneric {
				// User explicitly stored an HTTPS token for a plain git host (clone/fetch/push only).
				ref.HostKind = HostGeneric
				return ref, r.generic, nil
			}
		}
	}
	if ref.HostKind == HostGitLab {
		return ref, r.gitlab, nil
	}
	return ref, nil, fmt.Errorf("%w: %s is not recognized as GitHub or GitLab (save a host token or probe it as GitLab-compatible)", ErrHostUnsupported, ref.Host)
}

// DetectResult describes everything known about a Git URL (static detection + saved token status
// + optional live probe).
type DetectResult struct {
	Ref          RepoRef      `json:"ref"`
	HasToken     bool         `json:"hasToken"`
	TokenHost    string       `json:"tokenHost,omitempty"`
	AccountLogin string       `json:"accountLogin,omitempty"`
	CloudReady   bool         `json:"cloudReady"`
	Probe        *ProbeResult `json:"probe,omitempty"`
}

// Detect inspects repoURL for userID. When probe is true and the host is neither github.com nor
// already confirmed as gitlab via a saved token, it actively probes GET /api/v4/version.
func (r *Registry) Detect(ctx context.Context, workspaceID, userID, repoURL string, probe bool) (DetectResult, error) {
	ref, err := ParseURL(repoURL)
	if err != nil {
		return DetectResult{}, err
	}
	res := DetectResult{Ref: ref}
	if ref.HostKind == HostGitHub {
		if r.github != nil && r.github.platform != nil && r.github.platform.Configured(ctx) {
			if a, aerr := r.github.platform.CheckRepoAccess(ctx, workspaceID, userID, ref.RepoPath); aerr == nil {
				res.HasToken, res.AccountLogin = a.State == githubapp.AccessOK, a.Login
				res.CloudReady = res.HasToken || a.State == githubapp.AccessPublicOnly
			}
		}
		return res, nil
	}

	var savedTok string
	var savedKind TokenKind
	if r.store != nil && userID != "" {
		if row, gerr := r.store.GetUserGitHostToken(ctx, userID, ref.Host); gerr == nil {
			expired := row.ExpiresAt != nil && time.Now().UTC().After(*row.ExpiresAt)
			if row.HostKind != "" {
				res.Ref.HostKind = HostKind(row.HostKind)
				res.Ref.APIBaseURL = APIBaseURLFor(ref.Host, res.Ref.HostKind)
			}
			if !expired {
				res.HasToken = true
				res.TokenHost = row.Host
				res.AccountLogin = row.AccountLogin
				savedTok = row.AccessToken
				savedKind = TokenKind(row.TokenKind)
				res.CloudReady = true
			}
		}
	}
	if res.Ref.HostKind == HostGitLab {
		// Public gitlab.com repos can run in cloud even before saving a token; private ones need a token.
		if res.Ref.Host == "gitlab.com" {
			res.CloudReady = true
		}
	}
	if probe && res.Ref.HostKind != HostGitHub {
		// M2b: never send a plain/generic HTTPS Git token to GitLab's /api/v4/version endpoint.
		probeTok := ""
		if res.Ref.HostKind == HostGitLab {
			probeTok = savedTok
		}
		pr, perr := r.gitlab.ProbeHost(ctx, ref.Host, probeTok, savedKind)
		if perr != nil {
			if errors.Is(perr, ErrBlockedHost) {
				return DetectResult{}, perr
			}
		} else {
			res.Probe = &pr
			if pr.Detected {
				res.Ref.HostKind = pr.HostKind
				res.Ref.APIBaseURL = pr.APIBaseURL
			}
		}
	}
	return res, nil
}
