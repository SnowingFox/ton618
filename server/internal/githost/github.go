package githost

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
)

// GitHubProvider adapts ton618's first-class GitHub App platform to the githost.Provider
// interface. All GitHub App guarantees (single-repo scoped installation tokens, user sign-in
// attribution for pull requests, short-lived expiry) stay intact.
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

func (g *GitHubProvider) GitCredentials(ctx context.Context, ref RepoRef, auth AuthContext) (GitCredential, error) {
	if err := g.ready(ctx); err != nil {
		return GitCredential{}, err
	}
	tok, instID, err := g.platform.RepoToken(ctx, auth.WorkspaceID, ref.RepoPath, auth.Write)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) || errors.Is(err, githubapp.ErrNotConfigured) {
			return GitCredential{}, fmt.Errorf("%w: no GitHub App installation covers %s", ErrAuthRequired, ref.RepoPath)
		}
		return GitCredential{}, err
	}
	exp := tok.ExpiresAt
	return GitCredential{
		Username:  "x-access-token",
		Secret:    tok.Value,
		ExpiresAt: &exp,
		Source:    "github_app:" + strconv.FormatInt(instID, 10),
		HostKind:  HostGitHub,
	}, nil
}

func (g *GitHubProvider) RepoInfo(ctx context.Context, ref RepoRef, auth AuthContext) (RepoInfo, error) {
	if err := g.ready(ctx); err != nil {
		return RepoInfo{}, err
	}
	info, err := g.platform.RepoInfo(ctx, auth.WorkspaceID, ref.RepoPath)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return RepoInfo{}, fmt.Errorf("%w: no GitHub App installation covers %s", ErrAuthRequired, ref.RepoPath)
		}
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
	if err := g.ready(ctx); err != nil {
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
	raw, err := g.platform.RepoPulls(ctx, auth.WorkspaceID, ref.RepoPath, state, limit)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return nil, fmt.Errorf("%w: no GitHub App installation covers %s", ErrAuthRequired, ref.RepoPath)
		}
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

func (g *GitHubProvider) writeToken(ctx context.Context, ref RepoRef, auth AuthContext) (token, source string, err error) {
	if err := g.ready(ctx); err != nil {
		return "", "", err
	}
	if _, err := g.platform.InstallationForRepo(ctx, auth.WorkspaceID, ref.RepoPath); err != nil {
		if errors.Is(err, db.ErrNotFound) || errors.Is(err, githubapp.ErrNotConfigured) {
			return "", "", fmt.Errorf("%w: no GitHub App installation covers %s", ErrAuthRequired, ref.RepoPath)
		}
		return "", "", err
	}
	if auth.ActingUserID != "" {
		if tok, who, uerr := g.platform.UserAccessToken(ctx, auth.WorkspaceID, auth.ActingUserID); uerr == nil && tok.Value != "" {
			return tok.Value, "user:" + who.Login, nil
		}
	}
	tok, instID, err := g.platform.RepoToken(ctx, auth.WorkspaceID, ref.RepoPath, true)
	if err != nil {
		return "", "", err
	}
	return tok.Value, "app:" + strconv.FormatInt(instID, 10), nil
}

func (g *GitHubProvider) CreateChangeRequest(ctx context.Context, ref RepoRef, auth AuthContext, in CreateCRInput) (ChangeRequest, error) {
	tok, _, err := g.writeToken(ctx, ref, auth)
	if err != nil {
		return ChangeRequest{}, err
	}
	pr, err := g.platform.CreatePull(ctx, tok, ref.RepoPath, githubapp.CreatePullInput{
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
	tok, _, err := g.writeToken(ctx, ref, auth)
	if err != nil {
		return "", err
	}
	return g.platform.MergePull(ctx, tok, ref.RepoPath, number, method)
}

func (g *GitHubProvider) UpdateChangeRequestBase(ctx context.Context, ref RepoRef, auth AuthContext, number int, baseRef string) (ChangeRequest, error) {
	tok, _, err := g.writeToken(ctx, ref, auth)
	if err != nil {
		return ChangeRequest{}, err
	}
	pr, err := g.platform.UpdatePullBase(ctx, tok, ref.RepoPath, number, baseRef)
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
