package githost

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githttp"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
)

// RegistryOptions wires the hosts inside a Registry.
type RegistryOptions struct {
	GitHub *githubapp.Platform
	Store  TokenStore
	Policy DialPolicy
	// Hosts are more hosts. They are asked first, in this order, before GitHub and the hosts with a saved token.
	Hosts []Host
	// GitLabBaseURLOverride is test-only (forwarded to GitLabOptions.BaseURLOverride).
	GitLabBaseURLOverride func(host string) string
}

// Registry knows every Git host (TON-505). The first entry that matches an address answers for it:
//   - the hosts that a server adds (RegistryOptions.Hosts)
//   - github.com: GitHubProvider (first-class GitHub App)
//   - everything else: a token that the person saved, for GitLab and for plain Git hosts
type Registry struct {
	hosts   []Host
	github  *GitHubProvider
	tokens  *tokenHosts
	policy  DialPolicy
	baseOvr func(host string) string
}

// NewRegistry creates a Registry with GitHub, GitLab and what opts adds.
func NewRegistry(opts RegistryOptions) *Registry {
	r := &Registry{policy: opts.Policy, baseOvr: opts.GitLabBaseURLOverride}
	r.github = NewGitHubProvider(opts.GitHub)
	r.github.ask = r.Ask
	r.tokens = &tokenHosts{
		gitlab:  NewGitLabProvider(GitLabOptions{Store: opts.Store, Policy: opts.Policy, BaseURLOverride: opts.GitLabBaseURLOverride}),
		generic: NewGenericGitProvider(opts.Store), store: opts.Store, ask: r.Ask,
	}
	r.hosts = append(append(r.hosts, opts.Hosts...), r.github, r.tokens)
	return r
}

// WithGitHub is r with another GitHub platform (nil = r as it is).
func (r *Registry) WithGitHub(p *githubapp.Platform) *Registry {
	if p == nil || r.github.platform == p {
		return r
	}
	out := *r
	out.github = NewGitHubProvider(p)
	out.github.ask = r.Ask
	out.hosts = append([]Host(nil), r.hosts...)
	for i, h := range out.hosts {
		if h == Host(r.github) {
			out.hosts[i] = out.github
		}
	}
	return &out
}

// For is the entry that answers for ref.
func (r *Registry) For(ref RepoRef) Host {
	for _, h := range r.hosts {
		if h.Match(ref) {
			return h
		}
	}
	return r.tokens
}

// AboutHost is what people read about a host by its name.
func (r *Registry) AboutHost(host string) Integration {
	return r.About(RepoRef{Host: host, HostKind: DetectHostKind(host)})
}

// builtIn tells about the hosts that every server knows.
var builtIn = NewRegistry(RegistryOptions{})

// AboutAddress is what people read about the host of an address, on a server that adds no host.
func AboutAddress(repoURL string) (Integration, RepoRef) {
	ref, err := ParseURL(repoURL)
	if err != nil {
		return builtIn.tokens.About(ref), ref
	}
	return builtIn.About(ref), ref
}

// About is what people read about the host of ref.
func (r *Registry) About(ref RepoRef) Integration { return r.For(ref).About(ref) }

// Can says what works with the host of ref.
func (r *Registry) Can(ref RepoRef) Capabilities { return r.For(ref).Can(ref) }

// Access is what a person can do with a repository. An error means that the host couldn't be asked, never that access is
// missing.
func (r *Registry) Access(ctx context.Context, in AccessRequest) (Access, error) {
	h := r.For(in.Ref)
	a, err := h.Access(ctx, in)
	if a.Ref.Host == "" {
		a.Ref = in.Ref
	}
	if a.PersonID == "" {
		a.PersonID = in.ActingUserID
	}
	if in.ForSandbox && a.Through == "" && !h.Can(a.Ref).TokenTravels {
		a.Username, a.Token = "", "" // it stays on this server
	}
	a.About = h.About(a.Ref)
	return a, err
}

// Account is a person's account on the host of ref, as it is stored.
func (r *Registry) Account(ctx context.Context, auth AuthContext, ref RepoRef) (Account, error) {
	return r.For(ref).Account(ctx, auth, ref)
}

// TurnGit is what the host of ref hands to git for one turn.
func (r *Registry) TurnGit(ctx context.Context, in TurnRequest) (GitSettings, error) {
	if h, ok := r.For(in.Ref).(TurnHost); ok {
		return h.TurnGit(ctx, in)
	}
	return GitSettings{}, nil
}

// TurnEnded tells every host that hands out something for a turn that it is over.
func (r *Registry) TurnEnded(ctx context.Context, turnID string) {
	for _, h := range r.hosts {
		if t, ok := h.(TurnHost); ok {
			t.TurnEnded(ctx, turnID)
		}
	}
}

// MayPush reports whether ton618 may push now: nil for yes, a *WaitsForPerson when only the person can.
func (r *Registry) MayPush(ctx context.Context, q PushQuestion) error {
	if h, ok := r.For(q.Ref).(PushHost); ok {
		return h.MayPush(ctx, q)
	}
	return nil
}

// GitHub returns the underlying GitHubProvider.
func (r *Registry) GitHub() *GitHubProvider { return r.github }

// GitLab returns the underlying GitLabProvider.
func (r *Registry) GitLab() *GitLabProvider { return r.tokens.gitlab }

// Policy returns the DialPolicy enforced by this registry.
func (r *Registry) Policy() DialPolicy { return r.policy }

// askTimeout bounds one question to a host.
const askTimeout = 10 * time.Second

// Ask asks a host for a repository the way git does (Smart HTTP info/refs), with an HTTPS
// login or without one ("" = as anybody). An *APIError is the host's answer when it refuses; any
// other error means it didn't answer.
func (r *Registry) Ask(ctx context.Context, ref RepoRef, username, secret string) error {
	if !r.policy.AllowsProbePort(ref.Host) {
		return errPortRefused
	}
	address, client := r.ProbeTargetURL(ref, askTimeout)
	a, err := githttp.Ask(ctx, client, address, username, secret)
	if err != nil {
		return err
	}
	refused := &APIError{Host: ref.Host, StatusCode: a.Status, Message: "unexpected response"}
	if a.Limited {
		refused.StatusCode, refused.Message = http.StatusTooManyRequests, "limiting requests"
	}
	switch refused.StatusCode {
	case http.StatusOK:
		if a.Git {
			return nil
		}
		// A sign-in page.
		refused.StatusCode, refused.Message = http.StatusUnauthorized, "credentials rejected"
	case http.StatusUnauthorized, http.StatusForbidden:
		refused.Message = "credentials rejected"
	case http.StatusNotFound:
		refused.Message = "repository not found or inaccessible"
	}
	return refused
}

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
	client := r.GitLab().httpClient(ref.Host)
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

// Resolve parses repoURL and returns what reads its repository and change requests for the acting person. Its kind is
// refined on the way, for example by the token they saved.
func (r *Registry) Resolve(ctx context.Context, repoURL string, auth AuthContext) (RepoRef, Provider, error) {
	ref, err := ParseURL(repoURL)
	if err != nil {
		return RepoRef{}, nil, err
	}
	return r.For(ref).Provider(ctx, auth, ref)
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

// Detect inspects repoURL for userID. probe: a host whose kind isn't known may be asked for it.
func (r *Registry) Detect(ctx context.Context, workspaceID, userID, repoURL string, probe bool) (DetectResult, error) {
	ref, err := ParseURL(repoURL)
	if err != nil {
		return DetectResult{}, err
	}
	auth := AuthContext{WorkspaceID: workspaceID, ActingUserID: userID}
	h := r.For(ref)
	if d, ok := h.(DetectHost); ok {
		return d.Detect(ctx, auth, ref, probe)
	}
	a, err := h.Access(ctx, AccessRequest{AuthContext: auth, Ref: ref, API: true})
	if err != nil {
		return DetectResult{}, err
	}
	return DetectResult{Ref: ref, HasToken: a.State == AccessOK, AccountLogin: a.Login, CloudReady: a.Usable()}, nil
}

// Login is the login git can use on the host itself for the person. ok is false for a host that has none: it is asked with
// Access.
func (r *Registry) Login(ctx context.Context, auth AuthContext, ref RepoRef) (login Login, ok bool, err error) {
	h, ok := r.For(ref).(LoginHost)
	if !ok {
		return Login{}, false, nil
	}
	login, err = h.Login(ctx, auth, ref)
	return login, true, err
}

// DefaultBranch asks the host's API for the default branch, "" when it doesn't tell. shown is ref with the kind its answers
// showed. A token that was saved for plain Git is never sent to an API, and a host that only looks like GitLab is asked
// without any login.
func (r *Registry) DefaultBranch(ctx context.Context, auth AuthContext, shown RepoRef, login Login) string {
	var from Provider = r.GitLab()
	switch h := r.For(shown); {
	case h != Host(r.tokens):
		_, p, err := h.Provider(ctx, auth, shown)
		if err != nil {
			return ""
		}
		from = p
	case shown.HostKind != HostGitLab || login.Kind == HostGeneric:
		return ""
	case login.Kind != HostGitLab:
		auth.ActingUserID = ""
	}
	auth.AllowAnonymous = true
	info, err := from.RepoInfo(ctx, shown, auth)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(info.DefaultBranch)
}

// ByHeaders is ref with the kind that the headers of an answer show, when it isn't known. That is a hint for people: a saved
// token never goes to another address because of it.
func ByHeaders(ref RepoRef, h http.Header) RepoRef {
	if ref.HostKind != HostGeneric {
		return ref
	}
	if h.Get("X-Gitlab-Meta") != "" || h.Get("X-Gitlab-Feature-Category") != "" {
		ref.HostKind = HostGitLab
	}
	for _, c := range h.Values("Set-Cookie") {
		if strings.Contains(strings.ToLower(c), "_gitlab_session") {
			ref.HostKind = HostGitLab
		}
	}
	return ref
}

// Refine asks a host whose kind isn't known, without any login, whether it is GitLab: a token for plain Git is never sent
// to an address of an API.
func (r *Registry) Refine(ctx context.Context, ref RepoRef) RepoRef {
	if ref.HostKind != HostGeneric || r.For(ref) != Host(r.tokens) {
		return ref
	}
	ctx, cancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer cancel()
	if pr, err := r.GitLab().ProbeHost(ctx, ref.Host, "", TokenPAT); err == nil && pr.Detected {
		ref.HostKind = pr.HostKind
	}
	return ref
}
