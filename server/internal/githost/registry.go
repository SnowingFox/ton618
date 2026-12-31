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
	// Provider is the id of the one host that this server works with (config.CodeProvider): "" is GitHub, ProviderNone none.
	Provider string
	GitHub   *githubapp.Platform
	Policy   DialPolicy
	// Hosts are what Provider can name besides GitHub. The others among them are never asked.
	Hosts []Host
	// BaseURL is for tests: where a host answers instead of at its own address, "" = there.
	BaseURL func(host string) string
}

// Registry knows the Git hosts of a server (TON-505, TON-534): its code provider answers for its addresses, elsewhere for all
// the others.
type Registry struct {
	provider Host            // nil = none
	rest     Host            // for every other address
	github   *GitHubProvider // the provider, when it is GitHub
	policy   DialPolicy
	baseURL  func(host string) string
	// public reaches only the internet, private also the hosts of DialPolicy.AllowPrivateHosts.
	public, private *http.Transport
}

// NewRegistry creates the Registry of a server. A provider that isn't known (CheckProvider) is none, never GitHub.
func NewRegistry(opts RegistryOptions) *Registry {
	r := &Registry{policy: opts.Policy, baseURL: opts.BaseURL, public: opts.Policy.NewTransport("")}
	if r.private = r.public; len(opts.Policy.AllowPrivateHosts) > 0 && !opts.Policy.AllowAllForTests {
		r.private = newPrivateAllowedTransport()
	}
	r.rest = &elsewhere{ask: r.Ask}
	switch opts.Provider {
	case "", ProviderGitHub:
		r.github = NewGitHubProvider(opts.GitHub)
		r.github.ask = r.Ask
		r.provider = r.github
	case ProviderNone:
	default:
		for _, h := range opts.Hosts {
			if h.ID() == opts.Provider {
				r.provider = h
				break
			}
		}
	}
	return r
}

// WithGitHub is r with another GitHub platform (nil = r as it is). A server without GitHub doesn't get it that way.
func (r *Registry) WithGitHub(p *githubapp.Platform) *Registry {
	if p == nil || r.github == nil || r.github.platform == p {
		return r
	}
	out := *r
	out.github = NewGitHubProvider(p)
	out.github.ask = r.Ask
	out.provider = out.github
	return &out
}

// For is the entry that answers for ref. One without a host is on the provider.
func (r *Registry) For(ref RepoRef) Host {
	if r.provider != nil && (ref.Host == "" || r.provider.Match(ref)) {
		return r.provider
	}
	return r.rest
}

// builtIn tells about the hosts that a server with GitHub knows.
var builtIn = NewRegistry(RegistryOptions{})

// AboutAddress is what people read about the host of an address, on a server with GitHub.
func AboutAddress(repoURL string) (Integration, RepoRef) { return builtIn.AboutAddress(repoURL) }

// AboutAddress is what people read about the host of an address.
func (r *Registry) AboutAddress(repoURL string) (Integration, RepoRef) {
	ref, err := ParseURL(repoURL)
	if err != nil {
		return r.rest.About(ref), ref
	}
	return r.About(ref), ref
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

// TurnEnded tells a provider that hands out something for a turn that it is over.
func (r *Registry) TurnEnded(ctx context.Context, turnID string) {
	if t, ok := r.provider.(TurnHost); ok {
		t.TurnEnded(ctx, turnID)
	}
}

// MayPush reports whether ton618 may push now: nil for yes, a *WaitsForPerson when only the person can.
func (r *Registry) MayPush(ctx context.Context, q PushQuestion) error {
	if h, ok := r.For(q.Ref).(PushHost); ok {
		return h.MayPush(ctx, q)
	}
	return nil
}

// askTimeout bounds one question to a host.
const askTimeout = 10 * time.Second

// Ask asks a host for a repository the way git does (Smart HTTP info/refs), with an HTTPS
// login or without one ("" = as anybody). An *APIError is the host's answer when it refuses; any
// other error means it didn't answer.
func (r *Registry) Ask(ctx context.Context, ref RepoRef, username, secret string) error {
	root, client, err := r.GitAt(ref, askTimeout)
	if err != nil {
		return err
	}
	a, err := githttp.Ask(ctx, client, root+"/info/refs?service=git-upload-pack", username, secret)
	if err != nil {
		return err
	}
	refused := &APIError{Host: ref.Host, StatusCode: a.Status, Message: "unexpected response"}
	if a.Limited {
		refused.StatusCode, refused.Message, refused.Until = http.StatusTooManyRequests, "limiting requests", a.Until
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

// GitAt is where git finds ref over https, and a client that goes nowhere else (DialPolicy). An error means that this server may
// not talk to the host.
func (r *Registry) GitAt(ref RepoRef, timeout time.Duration) (root string, client *http.Client, err error) {
	if !r.policy.AllowsProbePort(ref.Host) {
		return "", nil, errPortRefused
	}
	base, host := "https://"+ref.Host, ref.Host
	if r.baseURL != nil {
		if other := strings.TrimRight(strings.TrimSpace(r.baseURL(ref.Host)), "/"); other != "" {
			base = other
			if u, err := url.Parse(other); err == nil && u.Host != "" {
				host = u.Host
			}
		}
	}
	return base + "/" + ref.RepoPath + ".git", r.policy.NewHTTPClientWithTransport(host, timeout, r.transport(host)), nil
}

// transport is shared by all requests that go out in the same way.
func (r *Registry) transport(host string) *http.Transport {
	if r.policy.AllowsPrivateHost(host) {
		return r.private
	}
	return r.public
}

// Resolve parses repoURL and returns what reads its repository and change requests for the acting person.
func (r *Registry) Resolve(ctx context.Context, repoURL string, auth AuthContext) (RepoRef, Provider, error) {
	ref, err := ParseURL(repoURL)
	if err != nil {
		return RepoRef{}, nil, err
	}
	return r.For(ref).Provider(ctx, auth, ref)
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
