package api

import (
	"context"
	"errors"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A project without a computer, or whose computer is away, is read from its Git host: the default branch, as the person who
// asks (TON-505). Which host it is doesn't matter here. An agent and an API key get nothing: an agent reads its checkout.

// repositoryReadTime bounds one page of a project.
const repositoryReadTime = 12 * time.Second

// errNoContents: the host's files are only read from a checkout.
var errNoContents = errors.New("this Git host doesn't show files without a checkout")

// errPeopleOnly: an agent or an API key asked.
var errPeopleOnly = errors.New("only a signed-in person can read a repository here")

// projectRepository is a project's repository, as one person reads it.
type projectRepository struct {
	ref  githost.RepoRef
	host githost.ContentProvider
	auth githost.AuthContext
}

// openProjectRepository finds the repository and the person's access to it. Without access the error is a
// *githost.AccessError.
func (s *Server) openProjectRepository(ctx context.Context, r *http.Request, proj protocol.Project) (out projectRepository, err error) {
	if s.isAgentRequest(r) || auth.FromContext(r.Context()).APIKeyID != "" {
		return out, errPeopleOnly
	}
	reg, person := s.gitHostRegistry(), s.callerUserID(r)
	out.auth = s.hostAuth(r, proj.WorkspaceID, person, false)
	ref, provider, err := reg.Resolve(ctx, strings.TrimSpace(proj.RepoURL), out.auth)
	out.ref = ref
	if errors.Is(err, githost.ErrHostUnsupported) {
		return out, errNoContents
	}
	if err != nil {
		return out, err
	}
	host, ok := provider.(githost.ContentProvider)
	if !ok {
		return out, errNoContents
	}
	out.host = host
	access, err := s.gitAccessFor(s.causeOf(r), gitAccessRequest{WorkspaceID: proj.WorkspaceID, PersonID: person, RepoURL: proj.RepoURL, API: true})
	if err != nil {
		return out, err
	}
	if !access.Usable() {
		return out, &githost.AccessError{Access: access}
	}
	out.auth = out.auth.As(access)
	return out, nil
}

// repositoryOverview is the README and the latest commits of a project's default branch.
func (s *Server) repositoryOverview(r *http.Request, proj protocol.Project, commitLimit int, summaryOnly bool) (protocol.ProjectOverview, error) {
	ctx, cancel := context.WithTimeout(r.Context(), repositoryReadTime)
	defer cancel()
	repo, err := s.openProjectRepository(ctx, r, proj)
	if err != nil {
		return protocol.ProjectOverview{}, err
	}
	q := githost.OverviewQuery{Branch: proj.DefaultBranch, MaxReadme: maxProjectReadmeBytes, Commits: commitLimit}
	if summaryOnly {
		q.MaxReadme, q.Commits = 4096, 0
	}
	found, err := repo.host.Overview(ctx, repo.ref, repo.auth, q)
	if err != nil {
		return protocol.ProjectOverview{}, err
	}
	found.Readme, found.Commits = found.Readme[:min(len(found.Readme), q.MaxReadme)], found.Commits[:min(len(found.Commits), q.Commits)]
	out := protocol.ProjectOverview{ProjectID: proj.ID, IsGitRepo: true, Branch: found.Branch, RemoteURL: repo.ref.WebURL, Commits: []protocol.ProjectCommit{}, ReadmePath: found.ReadmePath}
	if found.ReadmePath != "" {
		text := string(found.Readme)
		if out.ReadmeExcerpt = extractReadmeExcerpt(text); !summaryOnly {
			out.ReadmeContent = text
		}
	}
	for _, c := range found.Commits {
		out.Commits = append(out.Commits, protocol.ProjectCommit{Hash: c.SHA, ShortHash: c.SHA[:min(7, len(c.SHA))], Subject: c.Subject,
			AuthorName: c.AuthorName, AuthorEmail: c.AuthorEmail, AuthoredAt: c.AuthoredAt})
	}
	return out, nil
}

// repositoryFile is one file of a project's default branch. githost.ErrNoSuchFile when there is none.
func (s *Server) repositoryFile(r *http.Request, proj protocol.Project, relPath string) (protocol.ProjectFileContent, error) {
	ctx, cancel := context.WithTimeout(r.Context(), repositoryReadTime)
	defer cancel()
	repo, err := s.openProjectRepository(ctx, r, proj)
	if err != nil {
		return protocol.ProjectFileContent{}, err
	}
	f, err := repo.host.File(ctx, repo.ref, repo.auth, proj.DefaultBranch, relPath, maxProjectFileBytes)
	if err != nil {
		return protocol.ProjectFileContent{}, err
	}
	if len(f.Content) > maxProjectFileBytes {
		f.Content, f.Truncated = f.Content[:maxProjectFileBytes], true
	}
	out := protocol.ProjectFileContent{Path: relPath, Size: f.Size, Truncated: f.Truncated, Binary: looksBinary(f.Content)}
	if !out.Binary {
		out.Content = string(f.Content)
	}
	return out, nil
}

// repositoryFiles lists files of a project's default branch.
func (s *Server) repositoryFiles(r *http.Request, proj protocol.Project, query string, limit int) ([]protocol.TargetFileEntry, error) {
	ctx, cancel := context.WithTimeout(r.Context(), repositoryReadTime)
	defer cancel()
	repo, err := s.openProjectRepository(ctx, r, proj)
	if err != nil {
		return nil, err
	}
	lister, ok := repo.host.(githost.FileListProvider)
	if !ok {
		return nil, errNoContents
	}
	files, err := lister.Files(ctx, repo.ref, repo.auth, proj.DefaultBranch, query, limit)
	if err != nil {
		return nil, err
	}
	files = files[:min(len(files), limit)]
	out := make([]protocol.TargetFileEntry, 0, len(files))
	for _, f := range files {
		out = append(out, protocol.TargetFileEntry{Path: f.Path, Name: path.Base(f.Path), Size: f.Size})
	}
	return out, nil
}

// readsRepository reports whether a project's Git host is asked instead of a computer, why being the error of
// resolveProjectTarget.
func readsRepository(why error) bool {
	return errors.Is(why, errCloudProject) || errors.Is(why, errDeviceOffline) || errors.Is(why, errTeammateDevice)
}

// repositoryProblem says why a repository couldn't be read: what is missing, or that its host is silent.
func (s *Server) repositoryProblem(r *http.Request, proj protocol.Project, err error) (about githost.Integration, message string) {
	ref, _ := githost.ParseURL(proj.RepoURL)
	about = s.gitHostRegistry().About(ref)
	var denied *githost.AccessError
	switch {
	case errors.Is(err, errPeopleOnly):
		message = "Only a signed-in person can read a repository here"
	case proj.LocalFolder:
		message = folderGone
	case errors.As(err, &denied):
		message, _ = s.gitAccessAnswer(r, denied.Access)
	case errors.Is(err, errNoContents), errors.Is(err, githost.ErrInvalidURL):
		message = "Files of this Git host are only read from a checkout. Open a thread, or connect a device that has one"
	case errors.Is(err, githost.ErrNotConfigured):
		message = about.Name + " isn't set up on this server"
	case githubapp.IsGitHubError(err):
		message = githubErrorMessage(err)
	default:
		message = gitHostProblem(about.Name, err)
	}
	return about, message
}

// writeRepositoryProblem answers a request for files of a repository that couldn't be read. why is the reason that its
// computer isn't asked: one that is away, or somebody else's, matters more than the access to its Git host.
func (s *Server) writeRepositoryProblem(w http.ResponseWriter, r *http.Request, proj protocol.Project, why, err error) {
	var denied *githost.AccessError
	noAccess := errors.As(err, &denied) || errors.Is(err, errNoContents) || errors.Is(err, githost.ErrInvalidURL) || errors.Is(err, githost.ErrNotConfigured)
	about, message := s.repositoryProblem(r, proj, err)
	switch {
	case errors.Is(err, errPeopleOnly) && errors.Is(why, errCloudProject):
		writeError(w, http.StatusForbidden, "forbidden", message)
	case errors.Is(err, errPeopleOnly):
		writeNoProjectDevice(w, proj, why)
	case errors.Is(err, githost.ErrNoSuchFile):
		writeError(w, http.StatusNotFound, "not_found", "file not found")
	case noAccess && !errors.Is(why, errCloudProject):
		writeNoProjectDevice(w, proj, why)
	case proj.LocalFolder:
		writeError(w, http.StatusConflict, errCodeDeviceOnly, message)
	case noAccess:
		writeError(w, http.StatusConflict, firstNonEmpty(about.Codes.NoAccess, "checkout_required"), message)
	default:
		writeError(w, http.StatusBadGateway, about.CodeFailed(), message)
	}
}
