package githost

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
)

// GitHubProvider adapts ton618's first-class GitHub App platform to the githost.Provider
// interface: every call uses the acting person's own token, limited to the one repository.
type GitHubProvider struct {
	platform *githubapp.Platform
}

var _ Provider = (*GitHubProvider)(nil)

// NewGitHubProvider wraps p (may be nil when GitHub App is not configured).
func NewGitHubProvider(p *githubapp.Platform) *GitHubProvider {
	return &GitHubProvider{platform: p}
}

func (g *GitHubProvider) Kind() HostKind { return HostGitHub }

func (g *GitHubProvider) ready(ctx context.Context) error {
	if g == nil || g.platform == nil || !g.platform.Configured(ctx) {
		return ErrNotConfigured
	}
	return nil
}

// person is the acting person limited to ref (nobody, for a public repository read without an account).
func (g *GitHubProvider) person(ctx context.Context, ref RepoRef, auth AuthContext) (*githubapp.Person, error) {
	if err := g.ready(ctx); err != nil {
		return nil, err
	}
	who, err := g.platform.Person(ctx, auth.WorkspaceID, auth.ActingUserID)
	if err == nil {
		who = who.Only(ref.RepoPath, auth.Write)
		err = who.Ready(ctx)
	}
	switch {
	case err == nil:
		return who, nil
	case errors.Is(err, githubapp.ErrNoUserToken), errors.Is(err, githubapp.ErrReauthorize), errors.Is(err, githubapp.ErrRepoUnreachable):
		if auth.AllowAnonymous && !auth.Write {
			if a, aerr := g.platform.CheckRepoAccess(ctx, auth.WorkspaceID, auth.ActingUserID, ref.RepoPath); aerr == nil && a.State == githubapp.AccessPublicOnly {
				return g.platform.Public(ref.RepoPath), nil
			}
		}
		return nil, fmt.Errorf("%w: %v", ErrAuthRequired, err)
	}
	return nil, err
}

func (g *GitHubProvider) GitCredentials(ctx context.Context, ref RepoRef, auth AuthContext) (GitCredential, error) {
	auth.AllowAnonymous = false
	who, err := g.person(ctx, ref, auth)
	if err != nil {
		return GitCredential{}, err
	}
	tok, err := who.Credential(ctx, "")
	if err != nil {
		return GitCredential{}, err
	}
	exp := tok.ExpiresAt
	return GitCredential{Username: "x-access-token", Secret: tok.Value, ExpiresAt: &exp, Source: "user:" + who.Account().Login, HostKind: HostGitHub, UserID: auth.ActingUserID}, nil
}

func (g *GitHubProvider) RepoInfo(ctx context.Context, ref RepoRef, auth AuthContext) (RepoInfo, error) {
	who, err := g.person(ctx, ref, auth)
	if err != nil {
		return RepoInfo{}, err
	}
	info, err := who.RepoInfo(ctx)
	if err != nil {
		return RepoInfo{}, err
	}
	outRef := ref
	if info.FullName != "" {
		outRef.RepoPath = info.FullName
		if o, n, ok := strings.Cut(info.FullName, "/"); ok {
			outRef.Owner, outRef.Name = o, n
		}
		outRef.HTTPSURL = "https://github.com/" + info.FullName + ".git"
		outRef.WebURL = "https://github.com/" + info.FullName
	}
	return RepoInfo{
		Ref:           outRef,
		DefaultBranch: info.DefaultBranch,
		Private:       info.Private,
		Description:   info.Description,
		CloneURL:      outRef.HTTPSURL,
		WebURL:        outRef.WebURL,
	}, nil
}

func (g *GitHubProvider) ListChangeRequests(ctx context.Context, ref RepoRef, auth AuthContext, opts ListCROptions) ([]ChangeRequest, error) {
	who, err := g.person(ctx, ref, auth)
	if err != nil {
		return nil, err
	}
	state := strings.ToLower(strings.TrimSpace(opts.State))
	if state == "" || state == "merged" {
		state = "all"
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = 40
	}
	raw, err := who.RepoPulls(ctx, state, limit)
	if err != nil {
		return nil, err
	}
	out := make([]ChangeRequest, 0, len(raw))
	for _, pr := range raw {
		if opts.State == "merged" && !pr.Merged {
			continue
		}
		out = append(out, ghPullToChangeRequest(ref, pr))
	}
	return out, nil
}

func (g *GitHubProvider) CreateChangeRequest(ctx context.Context, ref RepoRef, auth AuthContext, in CreateCRInput) (ChangeRequest, error) {
	auth.Write = true
	who, err := g.person(ctx, ref, auth)
	if err != nil {
		return ChangeRequest{}, err
	}
	pr, err := who.CreatePull(ctx, githubapp.CreatePullInput{
		Head: in.Head, Base: in.Base, Title: in.Title, Body: in.Body, Draft: in.Draft,
	})
	if err != nil {
		var exists *githubapp.ErrPullExists
		if errors.As(err, &exists) {
			return ChangeRequest{}, &ErrChangeRequestExists{Existing: ghPullToChangeRequest(ref, exists.Existing)}
		}
		return ChangeRequest{}, err
	}
	return ghPullToChangeRequest(ref, pr), nil
}

func (g *GitHubProvider) MergeChangeRequest(ctx context.Context, ref RepoRef, auth AuthContext, number int, method string) (string, error) {
	auth.Write = true
	who, err := g.person(ctx, ref, auth)
	if err != nil {
		return "", err
	}
	return who.MergePull(ctx, number, method)
}

func (g *GitHubProvider) UpdateChangeRequestBase(ctx context.Context, ref RepoRef, auth AuthContext, number int, baseRef string) (ChangeRequest, error) {
	auth.Write = true
	who, err := g.person(ctx, ref, auth)
	if err != nil {
		return ChangeRequest{}, err
	}
	pr, err := who.UpdatePullBase(ctx, number, baseRef)
	if err != nil {
		return ChangeRequest{}, err
	}
	return ghPullToChangeRequest(ref, pr), nil
}

func ghPullToChangeRequest(ref RepoRef, p githubapp.PullRequest) ChangeRequest {
	state := strings.ToLower(strings.TrimSpace(p.State))
	if p.Merged {
		state = "merged"
	} else if state == "" {
		state = "open"
	}
	checks := p.ChecksState
	if checks == "" {
		checks = "none"
	}
	return ChangeRequest{
		Number:      p.Number,
		HostKind:    HostGitHub,
		Host:        "github.com",
		Kind:        "pr",
		RepoPath:    ref.RepoPath,
		RepoName:    ref.Name,
		Title:       strings.TrimSpace(p.Title),
		HTMLURL:     p.HTMLURL,
		State:       state,
		Draft:       p.Draft,
		Merged:      p.Merged,
		HeadRef:     p.HeadRef,
		HeadSHA:     p.HeadSHA,
		BaseRef:     p.BaseRef,
		UpdatedAt:   p.UpdatedAt,
		ChecksState: checks,
		Author:      p.Author,
		MergedAt:    p.MergedAt,
		ClosedAt:    p.ClosedAt,
	}
}
