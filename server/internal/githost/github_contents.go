package githost

import (
	"context"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
)

var (
	_ ContentProvider  = (*GitHubProvider)(nil)
	_ FileListProvider = (*GitHubProvider)(nil)
)

func (g *GitHubProvider) reader(ctx context.Context, ref RepoRef, auth AuthContext) (*githubapp.Person, error) {
	auth.Write, auth.AllowAnonymous = false, true
	return g.person(ctx, ref, auth)
}

func (g *GitHubProvider) Overview(ctx context.Context, ref RepoRef, auth AuthContext, q OverviewQuery) (Overview, error) {
	who, err := g.reader(ctx, ref, auth)
	if err != nil {
		return Overview{}, err
	}
	out := Overview{Branch: q.Branch}
	if out.Branch == "" {
		if info, err := who.RepoInfo(ctx); err == nil {
			out.Branch = info.DefaultBranch
		}
	}
	path, readme, found, readmeErr := who.RepoReadme(ctx, out.Branch, q.MaxReadme)
	readmeErr = unlessEmpty(readmeErr)
	if readmeErr == nil && found {
		out.ReadmePath, out.Readme = path, readme
	}
	if q.Commits <= 0 {
		return out, readmeErr
	}
	commits, err := who.RepoCommits(ctx, out.Branch, q.Commits)
	if err = unlessEmpty(err); err != nil {
		if readmeErr != nil {
			return out, err
		}
		return out, nil
	}
	for _, c := range commits {
		out.Commits = append(out.Commits, Commit(c))
	}
	return out, nil
}

// unlessEmpty is err, but nil when GitHub says with it that the repository has no commit yet.
func unlessEmpty(err error) error {
	if githubapp.IsStatus(err, http.StatusConflict) {
		return nil
	}
	return err
}

func (g *GitHubProvider) File(ctx context.Context, ref RepoRef, auth AuthContext, branch, path string, max int) (File, error) {
	who, err := g.reader(ctx, ref, auth)
	if err != nil {
		return File{}, err
	}
	content, size, truncated, found, err := who.RepoFile(ctx, path, branch, max)
	switch {
	case err != nil:
		return File{}, err
	case !found:
		return File{}, ErrNoSuchFile
	case size > 0 && len(content) == 0: // from 1 MB on GitHub gives the size alone
		return File{}, ErrFileTooLarge
	}
	return File{Content: content, Size: size, Truncated: truncated}, nil
}

func (g *GitHubProvider) Files(ctx context.Context, ref RepoRef, auth AuthContext, branch, query string, limit int) ([]FileEntry, error) {
	who, err := g.reader(ctx, ref, auth)
	if err != nil {
		return nil, err
	}
	tree, err := who.RepoTree(ctx, branch, query, limit)
	if err != nil {
		return nil, err
	}
	out := make([]FileEntry, 0, len(tree))
	for _, e := range tree {
		size := e.Size
		out = append(out, FileEntry{Path: e.Path, Size: &size})
	}
	return out, nil
}
