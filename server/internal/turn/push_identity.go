package turn

import (
	"context"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// PushIdentity is how a turn's agent pushes to and opens pull requests on its project's GitHub
// repository (TON-348), decided by the API server from the workspace's PR identity setting.
type PushIdentity struct {
	// Repo is the thread's project repository ("owner/name"); "" = not a GitHub repository.
	Repo string
	// UseApp: git pushes through `ton git-credential` (a short-lived App installation token for
	// Repo only) and commits are authored by the App's bot.
	UseApp bool
	// HostFallback: when the App can't serve the repository, `ton prs create` may fall back to the
	// host's gh login. Only the owner's own personal runtime, driven by the owner, gets it.
	HostFallback bool
	// BotName / BotEmail: the App bot's git identity (empty when unknown; git keeps its own).
	BotName, BotEmail string
	// CoAuthor: the triggering human's linked GitHub identity as a trailer value
	// ("login <id+login@users.noreply.github.com>"); empty when they never linked GitHub.
	CoAuthor string
	// Required: the workspace insists on the App ("app"), so the helper is set even when the
	// runtime's CLI can't be confirmed; Automatic keeps the device's git login in that case.
	Required bool
	// HelperToken is the turn's own token the helper authenticates with (the credential endpoint
	// accepts nothing else, in every auth mode). Set at launch by withHelperToken.
	HelperToken string
}

// PushIdentityInput is what the server needs to decide a turn's push identity.
type PushIdentityInput struct {
	Thread       protocol.Thread
	Target       protocol.ExecutionTarget
	ActingUserID string
	// Unattended: no person sent this message (automation, timer, flow, crew wake, outcome).
	Unattended bool
}

// PushIdentitySource decides a turn's push identity (nil = device git, as before TON-348).
type PushIdentitySource func(ctx context.Context, in PushIdentityInput) PushIdentity

// SetPushIdentitySource wires the server's PR identity resolver.
func (c *Coordinator) SetPushIdentitySource(fn PushIdentitySource) {
	c.cfgMu.Lock()
	c.pushIdentity = fn
	c.cfgMu.Unlock()
}

func (c *Coordinator) pushIdentityFor(ctx context.Context, in PushIdentityInput) PushIdentity {
	c.cfgMu.RLock()
	fn := c.pushIdentity
	c.cfgMu.RUnlock()
	if fn == nil || strings.TrimSpace(in.Thread.ProjectID) == "" {
		return PushIdentity{}
	}
	return fn(ctx, in)
}

// confirmHelper keeps an Automatic-mode turn on the device's own git login when the runtime's
// `ton` can't serve as the credential helper (an older CLI): switching it would break a push
// that works today. A required App identity keeps the helper either way.
func (c *Coordinator) confirmHelper(ctx context.Context, id PushIdentity, targetID string, execTarget target.ExecutionTarget, env map[string]string) PushIdentity {
	if !id.UseApp || id.Required || c.gitCredProbe.available(ctx, targetID, execTarget, env) {
		return id
	}
	return PushIdentity{Repo: id.Repo}
}

// unattendedSource reports whether a turn's message came from no person (TON-348: unattended
// runs never use host credentials).
func unattendedSource(src *protocol.MessageSource) bool {
	if src == nil {
		return false
	}
	switch src.Kind {
	case protocol.MessageSourceAutomation, protocol.MessageSourceTimer, protocol.MessageSourceFlow,
		protocol.MessageSourceCrewUpdate, protocol.MessageSourceOutcome, protocol.MessageSourceThread:
		return true
	}
	return false
}

// withHelperToken gives the App helper the turn's own token (TON-348 review M2: the credential
// endpoint accepts only a turn token, in every auth mode). A turn whose CLI already
// authenticates with a turn token reuses it. A local launch, whose CLI otherwise uses the
// owner's local secret, gets one for the helper only, revoked when the turn ends. Without a
// token issuer the helper can't authenticate: Automatic keeps the device's git login, and a
// required App keeps the helper (the push then fails visibly instead of borrowing a login).
func withHelperToken(id PushIdentity, res *turnResources, issue func(routeID, routeKind string) (string, error), tokens TurnTokenIssuer) PushIdentity {
	if !id.UseApp {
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
			return id
		}
	}
	if id.Required {
		return id
	}
	return PushIdentity{Repo: id.Repo}
}

// Env values `ton prs create` reads to know how this turn pushes.
const (
	GitIdentityEnv       = "TON618_GIT_IDENTITY" // "app" | "app+host" (unset = device git)
	GitIdentityApp       = "app"
	GitIdentityAppOrHost = "app+host"
	// GitCredentialTokenEnv carries the turn token `ton git-credential` sends (a ton618 turn
	// token, never a GitHub token).
	GitCredentialTokenEnv = "TON618_GIT_CREDENTIAL_TOKEN"
)

// GitCredentialHelperCommand is the git credential helper the turn configures for its repo.
const GitCredentialHelperCommand = "!ton git-credential"

// gitConfigParam quotes one `key=value` for GIT_CONFIG_PARAMETERS (git's sq_quote: single
// quotes, an embedded ' becomes '\”).
func gitConfigParam(kv string) string {
	return "'" + strings.ReplaceAll(kv, "'", `'\''`) + "'"
}

// appPushEnv is the environment that sends the repository's git traffic through the App:
//   - a credential helper for https://github.com/<repo> (with and without .git) that first
//     resets the helper chain (so a host osxkeychain/manager/gh helper neither answers nor
//     stores the token) and then runs `ton git-credential`; other repositories and hosts keep
//     the host's helpers untouched;
//   - useHttpPath for those URLs so the helper learns which repository git asks for;
//   - pushInsteadOf for the SSH spellings of the same repository, so a checkout whose origin is
//     git@github.com:<repo> pushes over https through the helper (fetches stay on SSH);
//   - the App bot as author and committer (when known).
//
// existing is the GIT_CONFIG_PARAMETERS already in the environment (kept, ours appended).
func appPushEnv(id PushIdentity, existing string) map[string]string {
	out := map[string]string{}
	repo := strings.TrimSpace(id.Repo)
	if !id.UseApp || repo == "" {
		return out
	}
	base := "https://github.com/" + repo
	var params []string
	for _, u := range []string{base + ".git", base} {
		params = append(params,
			gitConfigParam("credential."+u+".helper="),
			gitConfigParam("credential."+u+".helper="+GitCredentialHelperCommand),
			gitConfigParam("credential."+u+".useHttpPath=true"),
		)
	}
	for _, ssh := range []string{"git@github.com:" + repo + ".git", "git@github.com:" + repo, "ssh://git@github.com/" + repo + ".git", "ssh://git@github.com/" + repo} {
		params = append(params, gitConfigParam("url."+base+".git.pushInsteadOf="+ssh))
	}
	joined := strings.Join(params, " ")
	if e := strings.TrimSpace(existing); e != "" {
		joined = e + " " + joined
	}
	out["GIT_CONFIG_PARAMETERS"] = joined
	out["GIT_TERMINAL_PROMPT"] = "0"
	if id.BotName != "" && id.BotEmail != "" {
		out["GIT_AUTHOR_NAME"], out["GIT_AUTHOR_EMAIL"] = id.BotName, id.BotEmail
		out["GIT_COMMITTER_NAME"], out["GIT_COMMITTER_EMAIL"] = id.BotName, id.BotEmail
	}
	if id.HelperToken != "" {
		out[GitCredentialTokenEnv] = id.HelperToken
	}
	out[GitIdentityEnv] = GitIdentityApp
	if id.HostFallback {
		out[GitIdentityEnv] = GitIdentityAppOrHost
	}
	return out
}

// PushIdentityNote tells the agent how this turn pushes (appended to the commit attribution
// note). Device-git turns get nothing new.
func PushIdentityNote(id PushIdentity) string {
	if !id.UseApp {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## GitHub identity\n")
	who := "the workspace GitHub App"
	if id.BotName != "" {
		who += " (`" + id.BotName + "`)"
	}
	sb.WriteString(fmt.Sprintf("Pushes and pull requests for `%s` go through %s: plain `git push` and `ton prs create` already authenticate with a short-lived token scoped to this repository. Never run `gh auth login`, ask for a personal token, or change git credential settings; open PRs with `ton prs create`.", id.Repo, who))
	if id.CoAuthor != "" {
		sb.WriteString(fmt.Sprintf("\nAlso end commit messages with `Co-authored-by: %s` (the person this turn works for).", id.CoAuthor))
	}
	return sb.String()
}
