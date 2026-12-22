package api

import (
	"context"
	"net/http"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// gitHubProjectOverview builds the overview of a project's GitHub repository (default branch)
// as personID: README, latest commits. ok=false when they have no access.
func (s *Server) gitHubProjectOverview(ctx context.Context, personID string, proj protocol.Project, commitLimit int, summaryOnly bool) (protocol.ProjectOverview, bool) {
	slug := projectRepoSlug(proj)
	ws := proj.WorkspaceID
	if slug == "" {
		return protocol.ProjectOverview{}, false
	}
	cctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	token, err := s.repoReadToken(cctx, ws, personID, slug)
	if err != nil {
		return protocol.ProjectOverview{}, false
	}
	out := protocol.ProjectOverview{ProjectID: proj.ID, IsGitRepo: true, Branch: proj.DefaultBranch,
		RemoteURL: "https://github.com/" + slug, Commits: []protocol.ProjectCommit{}}
	if out.Branch == "" {
		if info, err := s.github.RepoInfo(cctx, token, slug); err == nil {
			out.Branch = info.DefaultBranch
		}
	}
	readmeMax := maxProjectReadmeBytes
	if summaryOnly {
		readmeMax = 4096
	}
	if path, raw, ok, err := s.github.RepoReadme(cctx, token, slug, out.Branch, readmeMax); err == nil && ok {
		out.ReadmePath = path
		text := string(raw)
		out.ReadmeExcerpt = extractReadmeExcerpt(text)
		if !summaryOnly {
			out.ReadmeContent = text
		}
	}
	if !summaryOnly {
		if commits, err := s.github.RepoCommits(cctx, token, slug, out.Branch, commitLimit); err == nil {
			for _, c := range commits {
				short := c.SHA
				if len(short) > 7 {
					short = short[:7]
				}
				out.Commits = append(out.Commits, protocol.ProjectCommit{Hash: c.SHA, ShortHash: short, Subject: c.Subject,
					AuthorName: c.AuthorName, AuthorEmail: c.AuthorEmail, AuthoredAt: c.AuthoredAt})
			}
		}
	}
	return out, true
}

// serveAppProjectFile answers a project file read from GitHub (default branch) as the caller.
// false when they have no access (nothing written).
func (s *Server) serveAppProjectFile(w http.ResponseWriter, r *http.Request, proj protocol.Project, relPath string) bool {
	slug := projectRepoSlug(proj)
	if slug == "" {
		return false
	}
	token, err := s.repoReadToken(r.Context(), proj.WorkspaceID, s.requestGitPerson(r), slug)
	if err != nil {
		return false
	}
	raw, size, truncated, ok, err := s.github.RepoFile(r.Context(), token, slug, relPath, proj.DefaultBranch, maxProjectFileBytes)
	switch {
	case err != nil:
		writeError(w, http.StatusBadGateway, "github_error", githubErrorMessage(err))
	case !ok:
		writeError(w, http.StatusNotFound, "not_found", "file not found")
	default:
		isBinary := looksBinary(raw)
		content := ""
		if !isBinary {
			content = string(raw)
		}
		writeJSON(w, http.StatusOK, protocol.ProjectFileContent{Path: relPath, Content: content, Size: size, Truncated: truncated, Binary: isBinary})
	}
	return true
}
