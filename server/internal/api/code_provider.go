package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A server works with one Git host, its code provider (TON-534). With another one than GitHub, or none, nothing here asks GitHub
// about code or offers it. Signing in with GitHub is a setting of its own (TON618_GITHUB_SIGNIN).

var errNoGitHub = errors.New("This server doesn't work with GitHub")

// CheckCodeProvider reports a TON618_CODE_PROVIDER for which this server got no host.
func (s *Server) CheckCodeProvider() error {
	ids := make([]string, 0, len(s.moreGitHosts))
	for _, h := range s.moreGitHosts {
		ids = append(ids, h.ID())
	}
	return githost.CheckProvider(s.cfg.CodeProvider(), ids...)
}

// onProvider reports whether a project's address is on a host that this server works with.
func (s *Server) onProvider(repoURL string) bool {
	ref, err := githost.ParseURL(repoURL)
	return err == nil && s.storedGitHosts().Knows(ref)
}

// notOnProvider is why a repository can't be used in the cloud.
func (s *Server) notOnProvider(ref githost.RepoRef) string {
	if name := s.codeProviderName(); name != "" {
		return ref.Host + " isn't " + name + ", and this server works with " + name + " only"
	}
	return "This server works with no Git host"
}

// withAddress is proj with another address, as it would be read afterwards.
func (s *Server) withAddress(proj protocol.Project, repoURL string) protocol.Project {
	proj.RepoURL, proj.LocalFolder = repoURL, !s.onProvider(repoURL)
	return proj
}

// hasGitHub reports whether GitHub is the code provider.
func (s *Server) hasGitHub() bool { return s.storedGitHosts().HasGitHub() }

func writeNoGitHub(w http.ResponseWriter) {
	writeError(w, http.StatusNotFound, "github_off", errNoGitHub.Error())
}

// withGitHub is next on a server with GitHub.
func (s *Server) withGitHub(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !s.hasGitHub() {
			writeNoGitHub(w)
			return
		}
		next(w, r)
	}
}

// codeProvider is what the page needs to know about the provider, nil without one.
func (s *Server) codeProvider() *protocol.CodeProvider {
	h := s.gitHostRegistry().Provider()
	if h == nil {
		return nil
	}
	about := h.About(githost.RepoRef{})
	return &protocol.CodeProvider{ID: h.ID(), Name: about.Name, Connect: about.Button}
}

func (s *Server) codeProviderName() string {
	if p := s.codeProvider(); p != nil {
		return p.Name
	}
	return ""
}

// codeIntegrations are the entries of GET /api/integrations about Git hosts: the provider, and where tokens are saved.
func (s *Server) codeIntegrations(ctx context.Context, workspaceID, userID string) []IntegrationSummary {
	reg, out := s.gitHostRegistry(), []IntegrationSummary{}
	switch h := reg.Provider(); {
	case h == nil:
	case reg.HasGitHub():
		out = append(out, s.githubIntegrationSummary(ctx, workspaceID, userID))
	default:
		row := IntegrationSummary{ID: h.ID(), Status: integrationNotConnected}
		who, err := reg.ProviderAccount(ctx, githost.AuthContext{WorkspaceID: workspaceID, ActingUserID: userID})
		switch {
		case err != nil:
			row.Status = integrationUnavailable
		case who.Connected:
			row.Status = integrationConnected
		case who.Login != "":
			row.Status = integrationNeedsReconnect
		}
		if who.Login != "" {
			row.Summary = "@" + who.Login
		}
		out = append(out, row)
	}
	if reg.TakesTokens() {
		out = append(out, s.gitHostsIntegrationSummary(ctx, userID))
	}
	return out
}

// cloudProjectNeeds says which repositories a project in the cloud can have.
func cloudProjectNeeds(reg *githost.Registry) string {
	switch h := reg.Provider(); {
	case reg.TakesTokens():
		return "a cloud project needs a github.com repository, a gitlab.com repository, or a self-hosted git host with a saved token"
	case h != nil:
		return "a cloud project needs a repository on " + h.About(githost.RepoRef{}).Name
	}
	return "this server has no code provider, so a project is a folder on one of your computers"
}
