package turn

import (
	"context"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// PushIdentity is how a turn's agent uses git and opens pull requests (TON-371), decided by the
// API server from the turn's GitPerson and the computer it runs on.
type PushIdentity struct {
	// Computer says whose git setup the turn finds there.
	Computer GitComputer
	// RepoURL is the project repository's https address ("" = the project has none), and SSHURLs
	// its ssh spellings.
	RepoURL string
	SSHURLs []string
	// AuthorName, AuthorEmail: the person's commit identity, for computers that aren't theirs.
	AuthorName, AuthorEmail string
	// Account is how the agent names the identity ("@ada on GitHub"), "" when nothing is connected.
	Account string
	// Connected: the person has an account for the repository's host, so git signs in with it.
	Connected bool
	// NoSignIn says why git can't sign in on this computer ("" = it can).
	NoSignIn string
	// HelperToken is the turn's own token that `ton git-credential` authenticates with. Set at
	// launch by withHelperToken.
	HelperToken string
	// Git is what the repository's host hands to git for this turn, on any computer but the person's own.
	Git GitSettings
}

// GitComputer is whose computer a turn runs on, as far as git is concerned.
type GitComputer string

const (
	// GitUnknownComputer: nobody said (no server behind the coordinator). git is left alone.
	GitUnknownComputer GitComputer = ""
	// GitOwnComputer: the person's own. Its git config, login, author and signing stay as they are.
	GitOwnComputer GitComputer = "own"
	// GitSharedComputer: someone else's logins may be on it, and they never answer for the person.
	GitSharedComputer GitComputer = "shared"
	// GitCloudComputer: no logins; the sandbox's credential helper asks the server.
	GitCloudComputer GitComputer = "cloud"
)

// PushIdentityInput is what the server needs to decide a turn's push identity.
type PushIdentityInput struct {
	Thread   protocol.Thread
	Target   protocol.ExecutionTarget
	PersonID string // GitPerson
	Turn     GitTurn
}

// PushIdentitySource decides a turn's push identity (nil = the computer's own git).
type PushIdentitySource func(ctx context.Context, in PushIdentityInput) PushIdentity

// SetPushIdentitySource wires the server's identity resolver.
func (c *Coordinator) SetPushIdentitySource(fn PushIdentitySource) {
	c.cfgMu.Lock()
	c.pushIdentity = fn
	c.cfgMu.Unlock()
}

func (c *Coordinator) pushIdentityFor(ctx context.Context, in PushIdentityInput) PushIdentity {
	c.cfgMu.RLock()
	fn := c.pushIdentity
	c.cfgMu.RUnlock()
	if fn == nil {
		return PushIdentity{}
	}
	return fn(ctx, in)
}

// withHelperToken gives the credential helper the turn's own token: the endpoint accepts nothing
// else, in every auth mode. A turn whose CLI already has a turn token reuses it; otherwise one is
// issued for the helper only and revoked when the turn ends. Without a token issuer a push fails
// visibly instead of borrowing the computer's login.
func withHelperToken(id PushIdentity, res *turnResources, issue func(routeID, routeKind string) (string, error), tokens TurnTokenIssuer) PushIdentity {
	if id.Computer != GitSharedComputer || id.RepoURL == "" {
		return id
	}
	if res != nil && res.token != "" {
		id.HelperToken = res.token
		return id
	}
	if tokens != nil && issue != nil {
		if tok, err := issue("", ""); err == nil && tok != "" {
			res.addCleanup(func(ctx context.Context) { tokens.RevokeTurnToken(ctx, tok) })
			id.HelperToken = tok
		}
	}
	return id
}

// Env values `ton prs create` and `ton git-credential` read.
const (
	GitIdentityEnv = "TON618_GIT_IDENTITY"
	// GitIdentityApp: open pull requests through the server only, never with this computer's gh
	// login. The value is what CLIs from before TON-371 know.
	GitIdentityApp = "app"
	// GitCredentialTokenEnv carries the turn token `ton git-credential` sends (a ton618 turn
	// token, never a Git host's).
	GitCredentialTokenEnv = "TON618_GIT_CREDENTIAL_TOKEN"
)

// GitCredentialHelperCommand is the git credential helper the turn configures for its repo.
const GitCredentialHelperCommand = "!ton git-credential"

// noSSHLogin is an ssh that finds none of the computer's keys, agents or configuration.
const noSSHLogin = "ssh -F /dev/null -o IdentityFile=/dev/null -o IdentitiesOnly=yes -o IdentityAgent=none -o BatchMode=yes"

// gitConfigParam quotes one `key=value` for GIT_CONFIG_PARAMETERS (git's sq_quote: single
// quotes, an embedded ' becomes '\”).
func gitConfigParam(kv string) string {
	return "'" + strings.ReplaceAll(kv, "'", `'\''`) + "'"
}

// gitEnv is the environment that makes git act as the person:
//   - on their own computer, nothing: it already does;
//   - in the cloud, their commit identity;
//   - on a shared computer, also: no saved git login, ssh key, gh login or signing key of that
//     computer applies, and the project's repository (also through its ssh spellings) asks
//     `ton git-credential` for a token at every operation.
//
// existing is the GIT_CONFIG_PARAMETERS already in the environment (kept, ours appended).
func gitEnv(id PushIdentity, existing string) map[string]string {
	out := map[string]string{}
	if id.Computer == GitOwnComputer || id.Computer == GitUnknownComputer {
		return out
	}
	if id.AuthorName != "" && id.AuthorEmail != "" {
		out["GIT_AUTHOR_NAME"], out["GIT_AUTHOR_EMAIL"] = id.AuthorName, id.AuthorEmail
		out["GIT_COMMITTER_NAME"], out["GIT_COMMITTER_EMAIL"] = id.AuthorName, id.AuthorEmail
	}
	out[GitIdentityEnv] = GitIdentityApp
	out["GIT_TERMINAL_PROMPT"] = "0" // nobody is there to type a password: fail instead of waiting
	if id.Computer == GitCloudComputer {
		addGitSettings(out, id.Git, existing)
		return out
	}
	params := []string{gitConfigParam("credential.helper="), gitConfigParam("commit.gpgsign=false"), gitConfigParam("tag.gpgsign=false")}
	if id.RepoURL != "" {
		for _, u := range []string{id.RepoURL, strings.TrimSuffix(id.RepoURL, ".git")} {
			params = append(params,
				gitConfigParam("credential."+u+".helper="),
				gitConfigParam("credential."+u+".helper="+GitCredentialHelperCommand),
				gitConfigParam("credential."+u+".useHttpPath=true"),
			)
		}
		for _, ssh := range id.SSHURLs {
			params = append(params, gitConfigParam("url."+id.RepoURL+".insteadOf="+ssh))
		}
	}
	joined := strings.Join(params, " ")
	if e := strings.TrimSpace(existing); e != "" {
		joined = e + " " + joined
	}
	out["GIT_CONFIG_PARAMETERS"] = joined
	out["GIT_SSH_COMMAND"] = noSSHLogin
	out["GH_CONFIG_DIR"], out["GH_TOKEN"], out["GITHUB_TOKEN"] = "/nonexistent/ton618-no-gh-login", "", ""
	if id.HelperToken != "" {
		out[GitCredentialTokenEnv] = id.HelperToken
	}
	addGitSettings(out, id.Git, joined)
	return out
}

// PushIdentityNote tells the agent whose identity it uses (appended to the commit attribution
// note).
func PushIdentityNote(id PushIdentity) string {
	if id.Computer == GitUnknownComputer {
		return ""
	}
	const say = " Before your first commit in this thread, say in one short line which identity you commit as."
	if id.Computer == GitOwnComputer {
		return "## Git identity\nThis is the person's own computer: commits, signing and pushes use its git config and login. Never change them." + say
	}
	var sb strings.Builder
	sb.WriteString("## Git identity\n")
	if id.AuthorName != "" {
		sb.WriteString(fmt.Sprintf("Commits are authored by %s <%s>, the person this turn works for.", id.AuthorName, id.AuthorEmail))
	}
	if id.NoSignIn != "" {
		sb.WriteString(" " + id.NoSignIn + ". Pushes and private fetches fail here: if the user asks for one, tell them why and to use another computer.")
	} else if id.RepoURL != "" && id.Account != "" {
		sb.WriteString(fmt.Sprintf(" Pushes and pull requests go out as %s: plain `git push` and `ton prs create` already authenticate, for this repository only.", id.Account))
		sb.WriteString(" GitHub refuses pushes that change files in `.github/workflows`, because ton618 doesn't ask for that permission. If that happens, tell the user in plain words and leave that file for them to push. If GitHub refuses the sign-in itself, run the same command once more: that uses a new token. If it is refused again, stop and tell the user to reconnect GitHub in Settings → Account → Integrations. If it says permission denied (403), don't try again: the user needs write access to the repository, and the ton618 GitHub App has to be installed for it (same page).")
	}
	sb.WriteString(" Never run `gh auth login`, ask for a token, or change git credential or identity settings." + say)
	return sb.String()
}
