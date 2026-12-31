package api

import (
	"context"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/githost"
)

// mountGitHostRoutes registers /api/git-hosts/pulls*, for people and turn tokens: pull requests on whatever host the server works
// with. /api/github/pulls* are the same handlers.
func (s *Server) mountGitHostRoutes(api chi.Router) {
	api.Post("/git-hosts/pulls", s.handleCreateChangeRequest)
	api.Get("/git-hosts/pulls/{number}", s.handleReadChangeRequest) // only under this name: no older client asks
	api.Post("/git-hosts/pulls/{number}/merge", s.handleMergeChangeRequest)
	api.Patch("/git-hosts/pulls/{number}", s.handleUpdateChangeRequest)
}

// wireCloneTokenSources gives the coordinator the turn's person's Git access and identity (TON-371).
func (s *Server) wireCloneTokenSources() {
	if s.coordinator == nil {
		return
	}
	s.coordinator.SetGitAccessSource(s.turnGitAccess)
	s.coordinator.SetAboutAddress(func(repoURL string) githost.Integration {
		about, _ := s.gitHostRegistry().AboutAddress(repoURL)
		return about
	})
	s.coordinator.SetPushIdentitySource(s.pushIdentityFor)
	s.coordinator.SetHostNeedsPerson(s.hostNeedsPerson)
	s.coordinator.SetSharedSaves(sharedSaves{s})
	s.coordinator.SetPushLeaveSource(s.pushLeave)
	s.coordinator.SetOnGitTurnEnded(func(ctx context.Context, turnID string) { s.gitHostRegistry().TurnEnded(ctx, turnID) })
}

// SetGitHosts replaces the Server's githost.Registry: a server with more hosts, or a test.
func (s *Server) SetGitHosts(reg *githost.Registry) {
	s.gitHostsMu.Lock()
	s.gitHosts = reg
	s.gitHostsMu.Unlock()
}

// gitHostRegistry is the one place that knows Git hosts apart. It works with the server's GitHub App.
func (s *Server) gitHostRegistry() *githost.Registry { return s.storedGitHosts().WithGitHub(s.github) }

// storedGitHosts returns the cached Registry, lazily constructing and storing one shared
// instance so underlying HTTP transports and connection pools are reused across requests.
func (s *Server) storedGitHosts() *githost.Registry {
	s.gitHostsMu.RLock()
	reg := s.gitHosts
	s.gitHostsMu.RUnlock()
	if reg != nil {
		return reg
	}
	s.gitHostsMu.Lock()
	defer s.gitHostsMu.Unlock()
	if s.gitHosts != nil {
		return s.gitHosts
	}
	s.gitHosts = githost.NewRegistry(githost.RegistryOptions{
		Provider: s.cfg.CodeProvider(),
		GitHub:   s.github,
		Hosts:    s.moreGitHosts,
		Policy: githost.DialPolicy{
			AllowPrivateHosts: githost.ParseAllowPrivateHosts(s.cfg.GitHostAllowPrivateHosts()),
		},
	})
	return s.gitHosts
}
