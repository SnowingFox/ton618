package api

import (
	"context"
	"errors"
	"net/http"
	"path"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// A project without a computer, or whose computer is away, is read from its Git host: the default branch, as the person who
// asks (TON-505). Which host it is doesn't matter here. Only the web and the desktop app show it: an agent reads its checkout.

// repositoryReadTime bounds one page of a project.
const repositoryReadTime = 12 * time.Second

// errNoContents: the host's files are only read from a checkout.
var errNoContents = errors.New("this Git host doesn't show files without a checkout")

// errAppOnly: an agent, an API key or the command line asked.
var errAppOnly = errors.New("a repository is only shown in the web and the desktop app")

// appOnlyMessage is what they are told.
const appOnlyMessage = "This is only shown in the web and the desktop app"

// asksInApp reports whether a person asks in the web or the desktop app, or as the owner of a server without sign-in. The command
// line isn't enough: an agent on that computer can use its sign-in, and doesn't have to say that it is one.
func asksInApp(r *http.Request) bool {
	p := auth.FromContext(r.Context())
	return !namesItsThread(r) && (p.Kind == auth.PrincipalLocalOwner || p.SignIn().InApp())
}

// projectRepository is a project's repository, as one person reads it.
type projectRepository struct {
	ref  githost.RepoRef
	host githost.ContentProvider
	auth githost.AuthContext
}

// openProjectRepository finds the repository and the person's access to it. Without access the error is a
// *githost.AccessError.
func (s *Server) openProjectRepository(ctx context.Context, r *http.Request, proj protocol.Project) (out projectRepository, err error) {
	if !asksInApp(r) {
		return out, errAppOnly
	}
	reg, person := s.gitHostRegistry(), s.callerUserID(r)
	out.auth = s.hostAuth(r, proj.WorkspaceID, person, false)
	ref, provider, err := reg.Resolve(ctx, githost.Address(proj.RepoURL), out.auth)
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
	access, err := s.gitAccessFor(s.causeOf(r), gitAccessRequest{WorkspaceID: proj.WorkspaceID, PersonID: person, RepoURL: githost.Address(proj.RepoURL), API: true})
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
	found.Readme, found.Commits = textcut.Whole(found.Readme[:min(len(found.Readme), q.MaxReadme)]), found.Commits[:min(len(found.Commits), q.Commits)]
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
	if f.Truncated { // also when the host has cut it
		f.Content = textcut.Whole(f.Content)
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
	ref, _ := githost.ParseURL(githost.Address(proj.RepoURL))
	about = s.gitHostRegistry().About(ref)
	var denied *githost.AccessError
	switch {
	case errors.Is(err, errAppOnly):
		message = appOnlyMessage
	case errors.Is(err, githost.ErrFileTooLarge):
		message = "This file is too large to show here"
	case proj.LocalFolder:
		message = folderGone
	case errors.As(err, &denied) && !denied.Access.Usable():
		access := denied.Access
		if access.About.Name == "" { // the host refused it itself
			access.About = about
		}
		message, _ = s.gitAccessAnswer(r, access)
	case denied != nil, errors.Is(err, errNoContents), errors.Is(err, githost.ErrInvalidURL): // denied: it is public, and only git may read it
		message = "Files of this Git host are only read from a checkout. Open a thread, or connect a device that has one"
	case errors.Is(err, githost.ErrNotConfigured):
		message = about.Name + " isn't set up on this server"
	case githubapp.IsGitHubError(err) && !gitHostAway(err):
		message = githubErrorMessage(err)
	default:
		message = gitHostProblem(about.Name, err)
	}
	return about, message
}

// writeRepositoryProblem answers a request for files of a repository that couldn't be read. why is the reason that its
// computer isn't asked. One that is away, or somebody else's, stays the reason unless the Git host has told about the file.
func (s *Server) writeRepositoryProblem(w http.ResponseWriter, r *http.Request, proj protocol.Project, why, err error) {
	var denied *githost.AccessError
	about, message := s.repositoryProblem(r, proj, err)
	switch {
	case errors.Is(err, githost.ErrNoSuchFile):
		writeError(w, http.StatusNotFound, "not_found", "file not found")
	case errors.Is(err, githost.ErrFileTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "file_too_large", message)
	case !errors.Is(why, errCloudProject):
		writeNoProjectDevice(w, proj, why)
	case errors.Is(err, errAppOnly):
		writeError(w, http.StatusForbidden, "forbidden", message)
	case proj.LocalFolder:
		writeError(w, http.StatusConflict, errCodeDeviceOnly, message)
	case errors.As(err, &denied), errors.Is(err, errNoContents), errors.Is(err, githost.ErrInvalidURL), errors.Is(err, githost.ErrNotConfigured):
		writeError(w, http.StatusConflict, firstNonEmpty(about.Codes.NoAccess, "checkout_required"), message)
	default:
		writeError(w, http.StatusBadGateway, about.CodeFailed(), message)
	}
}
