package githost

import (
	"context"
	"errors"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
)

// GitHubProvider adapts ton618's first-class GitHub App platform to the githost.Provider
// interface: every call uses the acting person's own token, limited to the one repository.
type GitHubProvider struct {
	platform *githubapp.Platform
	ask      asker // without the platform it can still tell that a repository is public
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
	if auth.as != nil && auth.as.GitHub != nil {
		return auth.as.GitHub, nil
	}
	a, err := g.Access(ctx, AccessRequest{AuthContext: auth, Ref: ref, API: true})
	switch {
	case err != nil:
		return nil, err
	case a.State == AccessOK, a.State == AccessPublic && a.GitHub != nil && auth.AllowAnonymous && !auth.Write:
		return a.GitHub, nil
	case a.State == AccessNotConfigured:
		return nil, ErrNotConfigured
	}
	return nil, &AccessError{Access: a}
}

func (g *GitHubProvider) GitCredentials(ctx context.Context, ref RepoRef, auth AuthContext) (GitCredential, error) {
	a, err := g.Access(ctx, AccessRequest{AuthContext: auth, Ref: ref})
	switch {
	case err != nil:
		return GitCredential{}, err
	case a.State == AccessNotConfigured:
		return GitCredential{}, ErrNotConfigured
	case a.State != AccessOK:
		return GitCredential{}, &AccessError{Access: a}
	}
	return GitCredential{Username: a.Username, Secret: a.Token, ExpiresAt: &a.ExpiresAt, Source: "user:" + a.Login, HostKind: HostGitHub, UserID: auth.ActingUserID}, nil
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
		return ChangeRequest{}, refusedWrite(ref, auth, err)
	}
	return ghPullToChangeRequest(ref, pr), nil
}

func (g *GitHubProvider) MergeChangeRequest(ctx context.Context, ref RepoRef, auth AuthContext, number int, method string) (string, error) {
	auth.Write = true
	who, err := g.person(ctx, ref, auth)
	if err != nil {
		return "", err
	}
	sha, err := who.MergePull(ctx, number, method)
	if err != nil {
		return "", refusedWrite(ref, auth, err)
	}
	return sha, nil
}

func (g *GitHubProvider) UpdateChangeRequestBase(ctx context.Context, ref RepoRef, auth AuthContext, number int, baseRef string) (ChangeRequest, error) {
	auth.Write = true
	who, err := g.person(ctx, ref, auth)
	if err != nil {
		return ChangeRequest{}, err
	}
	pr, err := who.UpdatePullBase(ctx, number, baseRef)
	if err != nil {
		return ChangeRequest{}, refusedWrite(ref, auth, err)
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
