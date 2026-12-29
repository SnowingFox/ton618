package api

import (
	"context"
	"crypto/tls"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Personal Git access (TON-371). Whether a repository can be used, and with which credential, is
// decided by one person's own account on its Git host. gitAccessFor is the only place that hands
// out a Git credential: checking an address, cloning, fetching, pushing, reading files and
// opening pull requests all go through it. There is no fallback to another member's token, to
// the project creator's, or to the GitHub App's own.

// The words of githost for it. What each host answers, and in which words, is decided by its entry in the registry.
type (
	gitAccessState = githost.AccessState
	gitAccess      = githost.Access
)

const (
	gitAccessOK            = githost.AccessOK
	gitAccessPublic        = githost.AccessPublic
	gitAccessNotConnected  = githost.AccessNotConnected
	gitAccessReconnect     = githost.AccessReconnect
	gitAccessAppMissing    = githost.AccessAppMissing
	gitAccessAppRequested  = githost.AccessAppRequested
	gitAccessAppSuspended  = githost.AccessAppSuspended
	gitAccessNotIncluded   = githost.AccessNotIncluded
	gitAccessNone          = githost.AccessNone
	gitAccessReadOnly      = githost.AccessReadOnly
	gitAccessNotForShared  = githost.AccessNotForShared
	gitAccessPersonLeft    = githost.AccessPersonLeft
	gitAccessNotConfigured = githost.AccessNotConfigured
)

// gitAccessRequest asks for one person's access to one repository.
type gitAccessRequest struct {
	WorkspaceID string
	PersonID    string // the ton618 user, as recorded: whether they are still a member is decided here. "" = nobody (a server without sign-in: its owner)
	// CausedBy is who is confirmed to have caused this, "" = not known. Without it the one in the context counts.
	CausedBy string
	TurnID   string // "" = it is for no turn
	BuildID  string // the build of a snapshot that it is for
	RepoURL  string
	Write    bool
	// Shared: the credential goes to a computer that isn't the person's own (a shared device, the
	// cloud). A host whose tokens open more than one repository lets their owner decide about that.
	Shared bool
	Cloud  bool // Shared, and that computer is a sandbox or a cloud machine
	// API: only the host's API is used. The answer holds no token.
	API bool
	// Refused is a token git was refused with ("" = none): it isn't handed out again. AccountID is the
	// GitHub account that work started as (0 = it starts now): it never goes on as another one.
	Refused   string
	AccountID int64
}

// gitPersonIn is the member whose access counts: personID while they belong to the workspace. On
// a server without sign-in nobody in particular is its owner.
func (s *Server) gitPersonIn(ctx context.Context, workspaceID, personID string) string {
	if strings.TrimSpace(personID) == "" && s.cfg.AuthMode != "jwt" {
		return s.userID
	}
	return s.verifiedWorkspaceUser(ctx, workspaceID, personID)
}

// gitAccessFor resolves a person's access to a repository and, when they have it, a credential:
// on GitHub one limited to that repository. An error means the host
// or the database couldn't be asked, never that access is missing.
func (s *Server) gitAccessFor(ctx context.Context, in gitAccessRequest) (gitAccess, error) {
	ref, err := githost.ParseURL(in.RepoURL)
	if err != nil {
		return gitAccess{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, gitAccessTimeout)
	defer cancel()
	a, err := s.gitHostRegistry().Access(ctx, githost.AccessRequest{AuthContext: s.gitAuth(ctx, in), Ref: ref, Cloud: in.Cloud, API: in.API, Refused: in.Refused, AccountID: in.AccountID})
	if left := strings.TrimSpace(in.PersonID); err == nil && left != "" && a.PersonID == "" && !a.Usable() {
		a.State, a.PersonID = gitAccessPersonLeft, left
	}
	return a, err
}

// gitAuth names the person of in to a Git host, "" when they aren't a member any more.
func (s *Server) gitAuth(ctx context.Context, in gitAccessRequest) githost.AuthContext {
	person, cause := s.gitPersonIn(ctx, in.WorkspaceID, in.PersonID), auth.CauseOf(ctx)
	if in.CausedBy != "" {
		cause = protocol.Cause{By: in.CausedBy}
	}
	return githost.AuthContext{WorkspaceID: in.WorkspaceID, ActingUserID: person, Confirmed: person != "" && person == cause.By, SignIn: signInOf(person, cause), TurnID: in.TurnID, BuildID: in.BuildID, Write: in.Write, ForSandbox: in.Shared}
}

// signInOf is how person was signed in when cause is their own request, and not known otherwise.
func signInOf(person string, cause protocol.Cause) protocol.SignIn {
	if person == "" || person != cause.By || !cause.Directly {
		return protocol.SignInUnknown
	}
	return cause.Via
}

// readsRepository reports whether whoever asks may read the project's repository with their own account. It has answered when it
// is false.
func (s *Server) readsRepository(w http.ResponseWriter, r *http.Request, proj protocol.Project) bool {
	a, err := s.gitAccessFor(s.causeOf(r), gitAccessRequest{WorkspaceID: proj.WorkspaceID, PersonID: s.requestGitPerson(r), RepoURL: proj.RepoURL, API: true})
	switch {
	case err != nil:
		writeError(w, http.StatusBadGateway, "git_host_failed", gitHostProblem(a.Ref.Host, err))
		return false
	case !a.Usable():
		msg, _ := s.gitAccessHelp(r.Context(), a)
		writeError(w, http.StatusForbidden, "no_repository_access", msg)
		return false
	}
	return true
}

// causeOf is r's context with who is confirmed to have caused it, and how. A Git host may insist on that.
func (s *Server) causeOf(r *http.Request) context.Context {
	return auth.WithCauseOf(r.Context(), s.cause(r))
}

var errNoGitHubToken = githost.ErrNoGitHubToken

// gitAccessTimeout bounds one question about a person's access, so that a Git host that doesn't
// answer never holds up a turn, or the git of an agent that waits for a credential.
var gitAccessTimeout = 25 * time.Second

// gitHostProblem says why gitAccessFor returned an error. It is never the person's fault.
func gitHostProblem(host string, err error) string {
	switch {
	case errors.Is(err, githubapp.ErrAccountChanged):
		return err.Error()
	case gitHostLimits(err):
		return host + " is limiting requests right now. Try again in a few minutes"
	case errors.Is(err, errNoGitHubToken):
		return host + " gave no working token for it, although the account has access. Try again in a few minutes, or reconnect the account: Settings → Account → Integrations → GitHub"
	}
	return host + " didn't answer. Try again"
}

// gitHostLimits: the host was asked too often, which says nothing about access.
func gitHostLimits(err error) bool {
	var answer *githost.APIError
	return githubapp.IsLimited(err) || errors.As(err, &answer) && answer.StatusCode == http.StatusTooManyRequests
}

// gitHostAway: the host gave no answer, or one that says "later" (TON-417). Every other error is the same one
// next time: what GitHub refuses, an account that changed, a certificate or a secret that isn't good.
func gitHostAway(err error) bool {
	var github *githubapp.APIError
	var other *githost.APIError
	var untrusted *tls.CertificateVerificationError
	var lost net.Error // also a timeout, and everything else that an http.Client returns
	switch {
	case errors.Is(err, githubapp.ErrAccountChanged), errors.Is(err, errNoGitHubToken), errors.As(err, &untrusted):
		return false
	case errors.As(err, &github):
		return github.Limited || githost.TemporaryStatus(github.Status)
	case errors.As(err, &other):
		return githost.TemporaryStatus(other.StatusCode)
	}
	return errors.As(err, &lost) || errors.Is(err, io.ErrUnexpectedEOF)
}

// gitPersonName is how messages name someone: their name, else the part of their email before @.
func (s *Server) gitPersonName(ctx context.Context, personID string) string {
	if s.db == nil || personID == "" {
		return ""
	}
	u, err := s.db.GetUser(ctx, personID)
	if err != nil {
		return ""
	}
	if n := strings.TrimSpace(u.Name); n != "" {
		return n
	}
	name, _, _ := strings.Cut(u.Email, "@")
	return strings.TrimSpace(name)
}

// gitAccessHelp is one line that says what is missing and what to do, plus the fix the thread
// offers for it ("" when there is nothing to fix). It names the person, because someone else may
// read it: a member looking at a run that uses its owner's account.
func (s *Server) gitAccessHelp(ctx context.Context, a gitAccess) (message, fix string) {
	person := firstNonEmpty(s.gitPersonName(ctx, a.PersonID), "The person this runs for")
	return a.Line(person, a.About.Called(person+"'s", a.Login), false)
}

// gitAccessAnswer is gitAccessHelp for the answer to r. A person who reads about their own account is
// "you"; an agent reads who it works for.
func (s *Server) gitAccessAnswer(r *http.Request, a gitAccess) (message, fix string) {
	if _, agent := s.actingThread(r); agent || a.PersonID == "" || a.PersonID != s.callerUserID(r) {
		return s.gitAccessHelp(r.Context(), a)
	}
	return a.Line("You", a.About.Called("your", a.Login), true)
}

func gitAccessLine(a gitAccess, person, account string, you bool) (message, fix string) {
	return a.Line(person, account, you)
}
