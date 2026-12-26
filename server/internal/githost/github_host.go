package githost

import (
	"context"
	"errors"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// GitHub's entry of the Registry.

var (
	_ Host       = (*GitHubProvider)(nil)
	_ DetectHost = (*GitHubProvider)(nil)
	_ LoginHost  = (*GitHubProvider)(nil)
)

// ErrNoGitHubToken: GitHub contradicts itself. It shows the person the repository, and makes no token for it or refuses the
// ones it made.
var ErrNoGitHubToken = errors.New("github gave no working token for a repository the person can reach")

// maxNewTokens is how many repository tokens one question about a person's access may make.
const maxNewTokens = 2

// Match: an address without a host is one on GitHub, as older clients send it.
func (g *GitHubProvider) Match(ref RepoRef) bool { return ref.HostKind == HostGitHub || ref.Host == "" }

func (g *GitHubProvider) About(RepoRef) Integration {
	return Integration{
		Name: "GitHub", Account: "GitHub account", Page: "Settings → Account → Integrations → GitHub", Fix: protocol.CheckoutFixConnectGitHub,
		Button: protocol.FixButton{Label: "Connect GitHub", Page: "/settings/account/integrations/github"}, App: "ton618 GitHub App",
		Codes:    ErrorCodes{NotConnected: "github_not_connected", NoAccess: "github_app_missing", NoRepository: "github_app_missing", Refused: "github_app_missing", Failed: "github_error", NoToken: "github_first_class"},
		Audit:    "github.pull",
		PushNote: "GitHub refuses pushes that change files in `.github/workflows`, because ton618 doesn't ask for that permission. If that happens, tell the user in plain words and leave that file for them to push.",
	}
}

func (g *GitHubProvider) Can(RepoRef) Capabilities {
	return Capabilities{AppGrants: true, RepoToken: true, TokenTravels: true, Snapshots: true, ServerPush: true, CheckFirst: true, WatchPulls: true, LocalCLI: true}
}

func (g *GitHubProvider) Provider(_ context.Context, _ AuthContext, ref RepoRef) (RepoRef, Provider, error) {
	return ref, g, nil
}

func (g *GitHubProvider) Access(ctx context.Context, in AccessRequest) (Access, error) {
	out, repo := in.Answer(), in.Ref.RepoPath
	if g.ready(ctx) != nil {
		out.State = AccessNotConfigured
		if public, err := publicOnHost(ctx, g.ask, in.Ref); err != nil {
			return out, err
		} else if public {
			out.State = AccessPublic
			if g.platform != nil {
				out.GitHub = g.platform.Public(repo)
			}
		}
		return out, nil
	}
	who, err := g.platform.Person(ctx, in.WorkspaceID, in.ActingUserID)
	if errors.Is(err, githubapp.ErrNoUserToken) {
		if in.AccountID != 0 {
			return out, githubapp.ErrAccountChanged // disconnected since the work started
		}
		why, err := g.platform.CheckRepoAccess(ctx, in.WorkspaceID, in.ActingUserID, repo)
		return g.withoutToken(out, why), err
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
			return g.withoutToken(out, why), nil
		}
		if errors.Is(err, githubapp.ErrTokenRefused) {
			return out, ErrNoGitHubToken
		}
		// They reach it, and GitHub made no token. Once more, only to read: they or the App may not
		// write there, and then git can still fetch while GitHub refuses the push.
		write = false
		if tok, err = ask.Only(repo, write).Credential(ctx, ""); noToken(err) {
			return out, ErrNoGitHubToken
		}
	}
	if err != nil {
		return out, err
	}
	out.State, out.GitHub = AccessOK, who.Only(repo, write)
	if !in.API {
		out.Username, out.Token, out.ExpiresAt = "x-access-token", tok.Value, tok.ExpiresAt
	}
	return out, nil
}

// noToken: GitHub gave the person no token it accepts. CheckAccess tells why.
func noToken(err error) bool {
	return errors.Is(err, githubapp.ErrReauthorize) || errors.Is(err, githubapp.ErrRepoUnreachable)
}

// withoutToken is the answer when there is no token for the repository. The state names are githubapp's.
func (g *GitHubProvider) withoutToken(out Access, why githubapp.RepoAccess) Access {
	out.State, out.Login, out.Certain, out.ManageURL = AccessState(why.State), why.Login, why.Certain, why.ManageURL
	if out.State == AccessPublic {
		out.GitHub = g.platform.Public(out.Ref.RepoPath)
	}
	return out
}

// Account is the person's login and noreply address, which links commits to their profile without showing a private address.
func (g *GitHubProvider) Account(ctx context.Context, auth AuthContext, _ RepoRef) (Account, error) {
	if g == nil || g.platform == nil || auth.ActingUserID == "" {
		return Account{}, nil
	}
	conn, err := g.platform.UserConnectionStatus(ctx, auth.WorkspaceID, auth.ActingUserID)
	if err != nil || conn == nil || conn.GitHubID <= 0 || conn.Login == "" {
		return Account{}, err
	}
	return Account{Login: conn.Login, Name: conn.Login, Email: githubapp.NoReplyEmail(conn.GitHubID, conn.Login), ID: conn.GitHubID, Connected: true, Version: conn.Login}, nil
}

// Login never goes to another port or name than https://github.com.
func (g *GitHubProvider) Login(ctx context.Context, auth AuthContext, ref RepoRef) (Login, error) {
	if ref.Scheme != "https" || ref.Host != "github.com" {
		return Login{}, nil
	}
	a, err := g.Access(ctx, AccessRequest{AuthContext: auth, Ref: ref})
	if err != nil {
		return Login{}, err
	}
	return Login{Username: a.Username, Secret: a.Token, Account: a.Login, ForShared: true, Kind: HostGitHub}, nil
}

func (g *GitHubProvider) Detect(ctx context.Context, auth AuthContext, ref RepoRef, _ bool) (DetectResult, error) {
	res := DetectResult{Ref: ref}
	if g.ready(ctx) != nil {
		return res, nil
	}
	if a, err := g.platform.CheckRepoAccess(ctx, auth.WorkspaceID, auth.ActingUserID, ref.RepoPath); err == nil {
		res.HasToken, res.AccountLogin = a.State == githubapp.AccessOK, a.Login
		res.CloudReady = res.HasToken || a.State == githubapp.AccessPublicOnly
	}
	return res, nil
}

// refusedWrite: GitHub refuses the write itself. What the person can fix gets the same answer as when it is known before.
func refusedWrite(ref RepoRef, auth AuthContext, err error) error {
	a := AccessRequest{AuthContext: auth, Ref: ref}.Answer()
	if auth.as != nil {
		a = *auth.as
	}
	switch {
	case errors.Is(err, githubapp.ErrReauthorize):
		a.State = AccessReconnect
	case errors.Is(err, githubapp.ErrRepoUnreachable), githubapp.IsStatus(err, http.StatusForbidden) && !githubapp.IsLimited(err):
		a.State = AccessReadOnly
	default:
		return err
	}
	return &AccessError{Access: a}
}
