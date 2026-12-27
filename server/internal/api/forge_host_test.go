package api

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// forge is the Git host of a build that adds one: people have a token for it, and it is asked the way git asks. madeUpHost is
// the other kind, which never gives a credential away.
type forge struct {
	reg    *githost.Registry
	mu     sync.Mutex
	tokens map[string]string              // by person
	pulls  func() []githost.ChangeRequest // what it lists to whom it lets in, nil: nothing
}

const (
	forgePrivate = "https://forge.example.com/team/app.git"
	forgePublic  = "https://forge.example.com/team/open.git"
	forgeToken   = "forge-token-0123456789"
)

// newForge is a server's registry with forge as its code provider, which answers at the address that at returns.
func newForge(at func() string, tokens map[string]string) *forge {
	h := &forge{tokens: tokens}
	h.reg = githost.NewRegistry(githost.RegistryOptions{Provider: "forge", Hosts: []githost.Host{h}, Policy: githost.DialPolicy{AllowAllForTests: true},
		BaseURL: func(string) string { return at() }})
	return h
}

// onForge makes forge the code provider of the server. Ada has a token for it.
func (f *gitPeople) onForge(answers http.HandlerFunc) *forge {
	f.t.Helper()
	srv := httptest.NewServer(answers)
	f.t.Cleanup(srv.Close)
	return f.onForgeAt(srv.URL)
}

func (f *gitPeople) onForgeAt(url string) *forge {
	h := newForge(func() string { return url }, map[string]string{f.ada: forgeToken})
	f.srv.SetGitHosts(h.reg)
	return h
}

func (h *forge) forget(person string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.tokens, person)
}

func (h *forge) token(person string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.tokens[person]
}

func (h *forge) ID() string                     { return "forge" }
func (h *forge) Match(ref githost.RepoRef) bool { return ref.Host == "forge.example.com" }
func (h *forge) About(githost.RepoRef) githost.Integration {
	return githost.Integration{Name: "Forge", Account: "Forge account", Page: "Settings → Account → Integrations → Forge",
		Fix: protocol.CheckoutFixConnectHost, Button: protocol.FixButton{Label: "Connect Forge", Page: "/settings/account/integrations/forge"}}
}

func (h *forge) Can(githost.RepoRef) githost.Capabilities {
	return githost.Capabilities{TokenTravels: true, ServerPush: true}
}

func (h *forge) Access(ctx context.Context, in githost.AccessRequest) (githost.Access, error) {
	out, token := in.Answer(), h.token(in.ActingUserID)
	if out.State = githost.AccessNotConnected; token != "" {
		err := h.reg.Ask(ctx, in.Ref, "oauth2", token)
		switch {
		case err == nil:
			out.State, out.Username, out.Token = githost.AccessOK, "oauth2", token
			return out, nil
		case githost.IsAPIStatus(err, http.StatusUnauthorized):
			out.State = githost.AccessReconnect
		case githost.IsAPIStatus(err, http.StatusForbidden, http.StatusNotFound):
			out.State = githost.AccessNone
		default:
			return out, err
		}
	}
	var refused *githost.APIError
	switch err := h.reg.Ask(ctx, in.Ref, "", ""); {
	case err == nil:
		out.State = githost.AccessPublic
	case !errors.As(err, &refused) || githost.TemporaryStatus(refused.StatusCode):
		return out, err
	}
	return out, nil
}

func (h *forge) Account(_ context.Context, a githost.AuthContext, _ githost.RepoRef) (githost.Account, error) {
	if h.token(a.ActingUserID) == "" {
		return githost.Account{}, nil
	}
	return githost.Account{Login: "ada", Connected: true, Version: "1"}, nil
}

func (h *forge) Provider(_ context.Context, _ githost.AuthContext, ref githost.RepoRef) (githost.RepoRef, githost.Provider, error) {
	return ref, forgeProvider{madeUpProvider{}, h}, nil
}

type forgeProvider struct {
	madeUpProvider
	h *forge
}

func (p forgeProvider) RepoInfo(_ context.Context, ref githost.RepoRef, _ githost.AuthContext) (githost.RepoInfo, error) {
	return githost.RepoInfo{Ref: ref, DefaultBranch: "main", CloneURL: ref.HTTPSURL}, nil
}

func (p forgeProvider) ListChangeRequests(ctx context.Context, ref githost.RepoRef, a githost.AuthContext, _ githost.ListCROptions) ([]githost.ChangeRequest, error) {
	if err := p.h.reg.Ask(ctx, ref, "oauth2", p.h.token(a.ActingUserID)); err != nil || p.h.pulls == nil {
		return nil, err
	}
	return p.h.pulls(), nil
}
