package api

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/netguard"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Personal Git access (TON-371). Whether a repository can be used, and with which credential, is
// decided by one person's own GitHub or GitLab account. gitAccessFor is the only place that hands
// out a Git credential: checking an address, cloning, fetching, pushing, reading files and
// opening pull requests all go through it. There is no fallback to another member's token, to
// the project creator's, or to the GitHub App's own.

// gitAccessState says what a person can do with a repository.
type gitAccessState string

const (
	gitAccessOK            gitAccessState = "ok"             // Token is set
	gitAccessPublic        gitAccessState = "public"         // anyone can clone it, without a token; no push
	gitAccessNotConnected  gitAccessState = "not_connected"  // connect the account
	gitAccessReconnect     gitAccessState = "reconnect"      // the connection expired or was revoked
	gitAccessAppMissing    gitAccessState = "app_missing"    // GitHub: the App isn't on the owner's account
	gitAccessAppRequested  gitAccessState = "app_requested"  // GitHub: the person asked its owner to install the App
	gitAccessAppSuspended  gitAccessState = "app_suspended"  // GitHub: it is, but suspended
	gitAccessNotIncluded   gitAccessState = "not_included"   // GitHub: it is, for other repositories
	gitAccessNone          gitAccessState = "no_access"      // the account can't reach it
	gitAccessReadOnly      gitAccessState = "read_only"      // GitHub: the account, or the App for it, may read it only
	gitAccessNotForShared  gitAccessState = "not_for_shared" // GitLab: the token may not leave the person's own computer
	gitAccessPersonLeft    gitAccessState = "person_left"    // they aren't a member of the workspace any more
	gitAccessNotConfigured gitAccessState = "not_configured" // this server has no GitHub App, or can't tell the host's kind
)

// gitAccessRequest asks for one person's access to one repository.
type gitAccessRequest struct {
	WorkspaceID string
	PersonID    string // the ton618 user, as recorded: whether they are still a member is decided here. "" = nobody (a server without sign-in: its owner)
	RepoURL     string
	Write       bool
	// Shared: the credential goes to a computer that isn't the person's own (a shared device, the
	// cloud). A GitLab token can't be narrowed to a repository, so its owner has to allow that.
	Shared bool
	// API: only GitHub's API is used, through gitAccess.GitHub. The answer holds no token.
	API bool
	// Refused is a token git was refused with ("" = none): it isn't handed out again. AccountID is the
	// GitHub account that work started as (0 = it starts now): it never goes on as another one.
	Refused   string
	AccountID int64
}

// gitAccess is the answer. Token is for git, and set only for gitAccessOK.
type gitAccess struct {
	State     gitAccessState
	PersonID  string
	Login     string // the account on the Git host
	AccountID int64  // its GitHub id
	// GitHub is the person on GitHub's API, limited to this repository (nobody when it is only
	// public). nil when they can't use it.
	GitHub    *githubapp.Person
	Ref       githost.RepoRef
	Username  string
	Token     string
	ExpiresAt time.Time
	// Certain is false when the Git host doesn't say why it refused (githubapp.RepoAccess).
	Certain   bool
	ManageURL string
}

// usable reports whether the repository can be read with (or, when public, without) the token.
func (a gitAccess) usable() bool { return a.State == gitAccessOK || a.State == gitAccessPublic }

// gitPersonIn is the member whose access counts: personID while they belong to the workspace. On
// a server without sign-in nobody in particular is its owner.
func (s *Server) gitPersonIn(ctx context.Context, workspaceID, personID string) string {
	if strings.TrimSpace(personID) == "" && s.cfg.AuthMode != "jwt" {
		return s.userID
	}
	return s.verifiedWorkspaceUser(ctx, workspaceID, personID)
}

// gitAccessFor resolves a person's access to a repository and, when they have it, a credential:
// on GitHub one limited to that repository, on GitLab their own token. An error means the host
// or the database couldn't be asked, never that access is missing.
func (s *Server) gitAccessFor(ctx context.Context, in gitAccessRequest) (gitAccess, error) {
	ref, err := githost.ParseURL(in.RepoURL)
	if err != nil {
		return gitAccess{}, err
	}
	out := gitAccess{Ref: ref, PersonID: s.gitPersonIn(ctx, in.WorkspaceID, in.PersonID), Certain: true}
	ctx, cancel := context.WithTimeout(ctx, gitAccessTimeout)
	defer cancel()
	resolve := s.gitHostAccess
	if ref.HostKind == githost.HostGitHub {
		resolve = s.gitHubAccess
	}
	a, err := resolve(ctx, in, out)
	if left := strings.TrimSpace(in.PersonID); err == nil && left != "" && a.PersonID == "" && !a.usable() {
		a.State, a.PersonID = gitAccessPersonLeft, left
	}
	return a, err
}

// errNoGitHubToken: GitHub contradicts itself. It shows the person the repository, and makes no token
// for it or refuses the ones it made.
var errNoGitHubToken = errors.New("github gave no working token for a repository the person can reach")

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
		return github.Limited || temporaryStatus(github.Status)
	case errors.As(err, &other):
		return temporaryStatus(other.StatusCode)
	}
	return errors.As(err, &lost) || errors.Is(err, io.ErrUnexpectedEOF)
}

func (s *Server) gitHubAccess(ctx context.Context, in gitAccessRequest, out gitAccess) (gitAccess, error) {
	repo := out.Ref.RepoPath
	if s.github == nil || s.db == nil || !s.github.Configured(ctx) {
		out.State = gitAccessNotConfigured
		if public, err := s.publicOnHost(ctx, out.Ref); err != nil {
			return out, err
		} else if public {
			out.State = gitAccessPublic
			if s.github != nil {
				out.GitHub = s.github.Public(repo)
			}
		}
		return out, nil
	}
	who, err := s.github.Person(ctx, in.WorkspaceID, out.PersonID)
	if errors.Is(err, githubapp.ErrNoUserToken) {
		if in.AccountID != 0 {
			return out, githubapp.ErrAccountChanged // disconnected since the work started
		}
		why, err := s.github.CheckRepoAccess(ctx, in.WorkspaceID, out.PersonID, repo)
		return s.withoutGitHubToken(out, why), err
	}
	if err != nil {
		return out, err
	}
	out.Login, out.AccountID = who.Account().Login, who.Account().ID
	if in.AccountID != 0 && in.AccountID != out.AccountID {
		return out, githubapp.ErrAccountChanged
	}
	// One question makes at most two new tokens, all its steps together: one, and one replacement.
	ask, write := who.AtMost(maxNewTokens), in.Write
	tok, err := ask.Only(repo, write).Credential(ctx, in.Refused)
	if noToken(err) {
		why, werr := ask.CheckAccess(ctx, repo)
		if werr != nil {
			return out, werr
		}
		if why.State != githubapp.AccessOK {
			return s.withoutGitHubToken(out, why), nil
		}
		if errors.Is(err, githubapp.ErrTokenRefused) {
			return out, errNoGitHubToken
		}
		// They reach it, and GitHub made no token. Once more, only to read: they or the App may not
		// write there, and then git can still fetch while GitHub refuses the push.
		write = false
		if tok, err = ask.Only(repo, write).Credential(ctx, ""); noToken(err) {
			return out, errNoGitHubToken
		}
	}
	if err != nil {
		return out, err
	}
	out.State, out.GitHub = gitAccessOK, who.Only(repo, write)
	if !in.API {
		out.Username, out.Token, out.ExpiresAt = "x-access-token", tok.Value, tok.ExpiresAt
	}
	return out, nil
}

// maxNewTokens is how many repository tokens one question about a person's access may make.
const maxNewTokens = 2

// noToken: GitHub gave the person no token it accepts. CheckAccess tells why.
func noToken(err error) bool {
	return errors.Is(err, githubapp.ErrReauthorize) || errors.Is(err, githubapp.ErrRepoUnreachable)
}

// withoutGitHubToken is the answer when there is no token for the repository. The state names are
// githubapp's.
func (s *Server) withoutGitHubToken(out gitAccess, why githubapp.RepoAccess) gitAccess {
	out.State, out.Login, out.Certain, out.ManageURL = gitAccessState(why.State), why.Login, why.Certain, why.ManageURL
	if out.State == gitAccessPublic {
		out.GitHub = s.github.Public(out.Ref.RepoPath)
	}
	return out
}

// gitHostAccess is gitAccessFor for GitLab and other HTTPS hosts: the person's saved token.
func (s *Server) gitHostAccess(ctx context.Context, in gitAccessRequest, out gitAccess) (gitAccess, error) {
	reg := s.gitHostRegistry()
	auth := githost.AuthContext{WorkspaceID: in.WorkspaceID, ActingUserID: out.PersonID, Write: in.Write, ForSandbox: in.Shared}
	ref, prov, err := reg.Resolve(ctx, in.RepoURL, auth)
	if err == nil {
		out.Ref = ref
		var cred githost.GitCredential
		if cred, err = prov.GitCredentials(ctx, ref, auth); err == nil {
			// A saved token says nothing about this repository. On the person's own computer git
			// finds out by itself, and may have another login for it.
			if in.Shared {
				out.State, err = s.askGitHost(ctx, ref, cred)
			} else {
				out.State = gitAccessOK
			}
			if err != nil {
				return out, err
			}
			if out.State == gitAccessOK {
				out.Username, out.Token = cred.Username, cred.Secret
				if cred.ExpiresAt != nil {
					out.ExpiresAt = *cred.ExpiresAt
				}
				return out, nil
			}
		}
	}
	switch {
	case err == nil: // the host refused the token for this repository
	case errors.Is(err, githost.ErrSandboxTokenNotAllowed):
		out.State = gitAccessNotForShared
	case errors.Is(err, githost.ErrAuthRequired), errors.Is(err, githost.ErrHostUnsupported):
		out.State = gitAccessNotConnected
		if s.savedTokenExpired(ctx, out.PersonID, out.Ref.Host) {
			out.State = gitAccessReconnect
		}
	default:
		return out, err
	}
	public, err := s.publicOnHost(ctx, out.Ref)
	if public {
		out.State = gitAccessPublic
	}
	return out, err
}

// askGitHost asks a host for the repository with the person's token, the way git does: that also
// works for a token without API access. A host this server may not reach or can't find (a private
// network) is left to git on the computer that can. An error means the host didn't answer.
func (s *Server) askGitHost(ctx context.Context, ref githost.RepoRef, cred githost.GitCredential) (gitAccessState, error) {
	err := s.askRepository(ctx, ref, cred.Username, cred.Secret)
	var refused *githost.APIError
	var dns *net.DNSError
	switch {
	case errors.Is(err, githost.ErrBlockedRedirect):
		return gitAccessNone, nil // another host answers for this address, and the token isn't for that one
	case err == nil, errors.Is(err, githost.ErrBlockedHost), errors.Is(err, netguard.ErrBlockedAddress), errors.As(err, &dns) && dns.IsNotFound:
		return gitAccessOK, nil
	case errors.As(err, &refused) && refused.StatusCode == http.StatusUnauthorized:
		return gitAccessReconnect, nil
	case errors.As(err, &refused) && (refused.StatusCode == http.StatusForbidden || refused.StatusCode == http.StatusNotFound):
		return gitAccessNone, nil
	}
	return "", err
}

func (s *Server) savedTokenExpired(ctx context.Context, personID, host string) bool {
	if s.db == nil || personID == "" {
		return false
	}
	row, err := s.db.GetUserGitHostToken(ctx, personID, host)
	return err == nil && row.ExpiresAt != nil && !time.Now().Before(*row.ExpiresAt)
}

// temporaryStatus: an answer that says "later", not "no".
func temporaryStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooEarly || status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}

// publicOnHost asks a host, without credentials, whether it lets anyone read ref. An error means
// the host didn't answer; one this server may not reach or can't find has nothing public for it.
func (s *Server) publicOnHost(ctx context.Context, ref githost.RepoRef) (bool, error) {
	err := s.askRepository(ctx, ref, "", "")
	var refused *githost.APIError
	var dns *net.DNSError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &refused) && !temporaryStatus(refused.StatusCode),
		errors.Is(err, githost.ErrBlockedHost), errors.Is(err, netguard.ErrBlockedAddress), errors.As(err, &dns) && dns.IsNotFound:
		return false, nil
	}
	return false, err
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

// gitAccountName is how a message names the account a person uses on a repository's host.
func gitAccountName(person string, a gitAccess) string {
	account := person + "'s GitHub account"
	if a.Ref.HostKind != githost.HostGitHub {
		account = person + "'s account on " + a.Ref.Host
	}
	if a.Login != "" {
		account += " (@" + a.Login + ")"
	}
	return account
}

// gitAccessHelp is one line that says what is missing and what to do, plus the fix the thread
// offers for it ("" when there is nothing to fix). It names the person, because someone else may
// read it: a member looking at a run that uses its owner's account.
func (s *Server) gitAccessHelp(ctx context.Context, a gitAccess) (message, fix string) {
	person := firstNonEmpty(s.gitPersonName(ctx, a.PersonID), "The person this runs for")
	return gitAccessLine(a, person, gitAccountName(person, a), false)
}

// gitAccessAnswer is gitAccessHelp for the answer to r. A person who reads about their own account is
// "you"; an agent reads who it works for.
func (s *Server) gitAccessAnswer(r *http.Request, a gitAccess) (message, fix string) {
	if _, agent := s.actingThread(r); agent || a.PersonID == "" || a.PersonID != s.callerUserID(r) {
		return s.gitAccessHelp(r.Context(), a)
	}
	account := "your GitHub account"
	if a.Ref.HostKind != githost.HostGitHub {
		account = "your account on " + a.Ref.Host
	}
	if a.Login != "" {
		account += " (@" + a.Login + ")"
	}
	return gitAccessLine(a, "You", account, true)
}

// gitAccessLine words a. person and account are who has to act, with you for the reader themself.
func gitAccessLine(a gitAccess, person, account string, you bool) (message, fix string) {
	repo, owner := a.Ref.RepoPath, a.Ref.Owner
	// say picks the wording for the reader themself, or the one that names the person.
	say := func(toYou, named string) string {
		if you {
			return toYou
		}
		return named
	}
	host, page, connect := "GitHub", "Settings → Account → Integrations → GitHub", protocol.CheckoutFixConnectGitHub
	if a.Ref.HostKind != githost.HostGitHub {
		host, page, connect = a.Ref.Host, "Settings → Account → Integrations → GitLab", protocol.CheckoutFixConnectGitLab
		if you && host == "gitlab.com" {
			host = "GitLab"
		}
	}
	whose, cannot := say("Your", person+"'s"), say("You", account)+" can't"
	either := say(", or "+account+" has no access to it", ", or that account has no access to it")
	if a.Certain {
		either = ""
	}
	switch a.State {
	case gitAccessNotConnected:
		return say("Connect ", person+" has to connect ") + fmt.Sprintf("%s to use %s: %s", host, repo, page), connect
	case gitAccessReconnect:
		if a.Ref.HostKind != githost.HostGitHub {
			return fmt.Sprintf("%s %s token expired or isn't accepted any more. Replace it to use %s: %s", whose, host, repo, page), connect
		}
		return fmt.Sprintf("%s %s connection expired. Reconnect it to use %s: %s", whose, host, repo, page), connect
	case gitAccessAppMissing:
		return fmt.Sprintf("%s use %s: the ton618 GitHub App isn't installed on %s%s", cannot, repo, owner, either), protocol.CheckoutFixInstallApp
	case gitAccessAppRequested:
		return fmt.Sprintf("%s asked an owner of %s to install the ton618 GitHub App. %s can be used once they approve it", person, owner, repo), protocol.CheckoutFixRetry
	case gitAccessPersonLeft:
		return fmt.Sprintf("%s no longer in this workspace, so this can't use %s as %s. Start it again as someone who has access",
			say("You are", person+" is"), repo, say("you", "them")), protocol.CheckoutFixRetry
	case gitAccessAppSuspended:
		return fmt.Sprintf("The ton618 GitHub App is suspended on %s. An owner of %s has to unsuspend it on GitHub", owner, owner), protocol.CheckoutFixRepoAccess
	case gitAccessNotIncluded:
		return fmt.Sprintf("%s use %s: the ton618 GitHub App on %s doesn't include it%s", cannot, repo, owner, either), protocol.CheckoutFixRepoAccess
	case gitAccessNone:
		return fmt.Sprintf("%s has no access to %s, or it doesn't exist", say("Y"+strings.TrimPrefix(account, "y"), account), repo), protocol.CheckoutFixRetry
	case gitAccessReadOnly:
		return fmt.Sprintf("%s change %s: %s needs write access there, and the ton618 GitHub App has to be allowed to write. Ask an owner of %s", cannot, repo, say(account, "it"), owner), protocol.CheckoutFixRepoAccess
	case gitAccessNotForShared:
		return fmt.Sprintf("%s %s token may only be used on %s own computer. Allow it for the cloud and shared computers in %s", whose, host, say("your", "their"), page), connect
	case gitAccessNotConfigured:
		return "GitHub isn't set up on this server, so private repositories can't be used in the cloud or on shared computers", protocol.CheckoutFixRetry
	case gitAccessPublic:
		if a.Ref.HostKind != githost.HostGitHub || a.Login == "" {
			return fmt.Sprintf("%s is public, so it can be cloned. To push, %s %s: %s", repo, say("connect", person+" has to connect"), host, page), connect
		}
		return fmt.Sprintf("%s is public, so it can be cloned. To push as %s, the ton618 GitHub App has to be installed on %s", repo, account, owner), protocol.CheckoutFixInstallApp
	}
	return "", ""
}
