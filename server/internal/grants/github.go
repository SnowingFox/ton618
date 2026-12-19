package grants

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/ghcli"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// SourceGHCLI is the account source for logins found in the host's `gh` CLI.
const SourceGHCLI = "gh_cli"

// GitHubTargetResolver returns the execution target `gh` runs on (the host node: the
// embedded local node or the default daemon) and that node's id.
type GitHubTargetResolver func(ctx context.Context) (target.ExecutionTarget, string, error)

// GitHubConnector brokers GitHub access through the host's `gh` login: Discover lists the
// logins `gh auth status` shows, Mint returns `gh auth token` for one of them. Tokens are
// never stored; they go straight back to the caller (the broker caches them briefly in
// memory).
type GitHubConnector struct {
	resolve GitHubTargetResolver
	// app mints from the platform GitHub App (installation and user tokens); nil = gh_cli only.
	app GitHubAppTokens
}

var (
	_ Connector         = (*GitHubConnector)(nil)
	_ Describer         = (*GitHubConnector)(nil)
	_ ImplicitGranter   = (*GitHubConnector)(nil)
	_ PatternNormalizer = (*GitHubConnector)(nil)
)

// NewGitHubConnector builds the connector. resolve picks the host node per call so a
// reconnecting daemon is found again.
func NewGitHubConnector(resolve GitHubTargetResolver) *GitHubConnector {
	return &GitHubConnector{resolve: resolve}
}

func (c *GitHubConnector) ID() ConnectorID      { return ConnectorGitHub }
func (c *GitHubConnector) Name() string         { return "GitHub" }
func (c *GitHubConnector) ResourceHint() string { return "repo:owner/name" }

// DiscoverySource is the account source Discover manages.
func (c *GitHubConnector) DiscoverySource() string { return SourceGHCLI }

// ImplicitGrant: with no explicit GitHub grants, the workspace may read and write every repo
// its connected accounts can reach (like installing a GitHub app on all repositories).
func (c *GitHubConnector) ImplicitGrant() *ImplicitGrant {
	return &ImplicitGrant{Resource: "repo:*", Actions: []Action{ActionRead, ActionWrite}}
}

// Discover runs `gh auth status` on the host node and returns one account per github.com
// login (status needs_reconnect when gh reports the token invalid). When gh prints no
// account lines, `gh api user` names the active login.
func (c *GitHubConnector) Discover(ctx context.Context, workspaceID string) ([]Account, error) {
	tgt, nodeID, err := c.resolve(ctx)
	if err != nil {
		return nil, err
	}
	found, err := ghcli.AuthStatus(ctx, tgt)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	out := make([]Account, 0, len(found))
	seen := map[string]bool{}
	for _, f := range found {
		if f.Host != ghcli.DefaultHost || f.Login == "" || seen[strings.ToLower(f.Login)] {
			continue
		}
		seen[strings.ToLower(f.Login)] = true
		status := AccountConnected
		if !f.OK {
			status = AccountNeedsReconnect
		}
		scopes := f.Scopes
		if scopes == nil {
			scopes = []string{}
		}
		out = append(out, Account{
			WorkspaceID:   workspaceID,
			Connector:     ConnectorGitHub,
			AccountLabel:  f.Login,
			Source:        SourceGHCLI,
			Status:        status,
			Scopes:        scopes,
			Metadata:      map[string]any{"host": f.Host, "nodeId": nodeID, "active": f.Active},
			LastCheckedAt: &now,
		})
	}
	if len(out) == 0 {
		login, lerr := ghcli.APIUserLogin(ctx, tgt)
		if lerr != nil || login == "" {
			return nil, fmt.Errorf("%w: gh on %s is not logged in to github.com (run `gh auth login`)", ErrNoAccount, nodeLabel(nodeID))
		}
		out = append(out, Account{
			WorkspaceID: workspaceID, Connector: ConnectorGitHub, AccountLabel: login, Source: SourceGHCLI,
			Status: AccountConnected, Scopes: []string{},
			Metadata:      map[string]any{"host": ghcli.DefaultHost, "nodeId": nodeID, "active": true},
			LastCheckedAt: &now,
		})
	}
	// Record each login's numeric id (commit identity <id>+<login>@users.noreply.github.com).
	for i := range out {
		if out[i].Status != AccountConnected {
			continue
		}
		if id, err := ghcli.UserID(ctx, tgt, out[i].AccountLabel); err == nil {
			out[i].Metadata["githubId"], out[i].Metadata["login"] = id, out[i].AccountLabel
		}
	}
	return out, nil
}

// LookupUserID returns the numeric GitHub id of login through the host's gh (for the
// <id>+<login>@users.noreply.github.com commit address).
func (c *GitHubConnector) LookupUserID(ctx context.Context, login string) (int64, error) {
	tgt, _, err := c.resolve(ctx)
	if err != nil {
		return 0, err
	}
	return ghcli.UserID(ctx, tgt, login)
}

// Mint returns the gh token of acct as an HTTPS git credential (username x-access-token).
// The token's own scopes bound what it can do; grants decided whether it may be handed out.
//
// With the platform GitHub App set (SetGitHubApp) and no grant bound to a specific account,
// the app sources come first in PlanGitHubSourcesFor order: the thread creator's own token for
// writes (a machine's git push takes the repo-scoped installation token first), an installation token scoped to the one repository for reads, and the gh login last.
func (c *GitHubConnector) Mint(ctx context.Context, acct Account, resource string, action Action) (Credential, error) {
	mr, ok := mintRequestFrom(ctx)
	switch {
	case ok && mr.bound && acct.Source == SourceGitHubApp:
		return c.mintBoundApp(ctx, acct, resource, action)
	case ok && mr.bound && acct.Source == SourceGitHubUser:
		cred, source, handled, err := c.mintFromApp(ctx, mr.req.WorkspaceID,
			GitHubSourcePlan{Sources: []string{SourceGitHubUser}, UserID: metaString(acct.Metadata, "userId")}, resource, action)
		if !handled {
			if err == nil {
				err = fmt.Errorf("%w: the granted GitHub sign-in of %s is not usable; sign in again", ErrNoAccount, acct.AccountLabel)
			}
			return Credential{}, err
		}
		cred.AccountID, cred.Source = acct.ID, source
		return cred, nil
	case ok && !mr.bound:
		cred, source, handled, err := c.mintFromApp(ctx, mr.req.WorkspaceID, PlanGitHubSourcesFor(mr.req), resource, action)
		if handled {
			cred.AccountID, cred.Source = acct.ID, source
			return cred, nil
		}
		if acct.Source != SourceGHCLI {
			if err != nil {
				return Credential{}, err
			}
			return Credential{}, fmt.Errorf("%w: no GitHub App installation or sign-in covers %s, and the host has no gh login", ErrNoAccount, resource)
		}
	}
	if acct.Source != SourceGHCLI {
		return Credential{}, fmt.Errorf("github account %s has source %q; only gh_cli accounts can mint", acct.AccountLabel, acct.Source)
	}
	if write := action == ActionWrite || action == ActionAdmin; write && len(acct.Scopes) > 0 && !hasScope(acct.Scopes, "repo") && !hasScope(acct.Scopes, "public_repo") {
		return Credential{}, fmt.Errorf("%w: the gh token of %s has no repo scope", ErrDenied, acct.AccountLabel)
	}
	tgt, _, err := c.resolve(ctx)
	if err != nil {
		return Credential{}, err
	}
	host := ghcli.DefaultHost
	if h, ok := acct.Metadata["host"].(string); ok && h != "" {
		host = h
	}
	token, err := ghcli.Token(ctx, tgt, host, acct.AccountLabel)
	if err != nil {
		return Credential{}, err
	}
	return Credential{Username: "x-access-token", Secret: token, AccountID: acct.ID}, nil
}

// mintBoundApp mints from the installation a grant bound (account app:<login>).
func (c *GitHubConnector) mintBoundApp(ctx context.Context, acct Account, resource string, action Action) (Credential, error) {
	if c.app == nil {
		return Credential{}, fmt.Errorf("%w: the GitHub App is not configured", ErrNoAccount)
	}
	mr, _ := mintRequestFrom(ctx)
	secret, exp, inst, err := c.app.RepoToken(ctx, mr.req.WorkspaceID, strings.TrimPrefix(resource, "repo:"), action == ActionWrite || action == ActionAdmin)
	if err != nil {
		return Credential{}, err
	}
	cred := Credential{Username: "x-access-token", Secret: secret, AccountID: acct.ID, Source: fmt.Sprintf("%s:%d", SourceGitHubApp, inst)}
	if !exp.IsZero() {
		cred.ExpiresAt = &exp
	}
	return cred, nil
}

var (
	ghRepoPartRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	scpLikeRe    = regexp.MustCompile(`^[A-Za-z0-9._-]+@([^:/]+):(.+)$`)
)

// ParseResource normalizes a GitHub repository reference to `repo:owner/name`. It accepts
// `repo:owner/name`, `owner/name`, `https://github.com/owner/name(.git)`,
// `github.com/owner/name`, `ssh://git@github.com/owner/name.git` and
// `git@github.com:owner/name.git`. Hosts other than github.com are rejected.
func (c *GitHubConnector) ParseResource(raw string) (string, error) {
	return ParseGitHubResource(raw)
}

// starPlaceholder stands in for `*` while a pattern goes through ParseGitHubResource.
const starPlaceholder = "__galaxia_star__"

// NormalizePattern normalizes a grant pattern like a resource, keeping its wildcards:
// `acme/*`, `github.com/acme/*` and `https://github.com/*/infra` become `repo:acme/*` and
// `repo:*/infra`; `repo:*` and other `repo:` patterns stay as written.
func (c *GitHubConnector) NormalizePattern(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "*" || strings.HasPrefix(raw, "repo:") {
		return raw, nil
	}
	parsed, err := ParseGitHubResource(strings.ReplaceAll(raw, "*", starPlaceholder))
	if err != nil {
		return "", fmt.Errorf("%q is not a GitHub repository pattern (want owner/* or repo:owner/name)", raw)
	}
	return strings.ReplaceAll(parsed, starPlaceholder, "*"), nil
}

// ParseGitHubResource is GitHubConnector.ParseResource.
func ParseGitHubResource(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", errors.New("empty GitHub resource")
	}
	if strings.HasPrefix(s, "repo:") {
		s = strings.TrimPrefix(s, "repo:")
	} else if m := scpLikeRe.FindStringSubmatch(s); m != nil && !strings.Contains(s, "://") {
		if !strings.EqualFold(m[1], ghcli.DefaultHost) {
			return "", fmt.Errorf("%s is not a GitHub host", m[1])
		}
		s = m[2]
	} else if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return "", fmt.Errorf("invalid repository URL %q", raw)
		}
		if !strings.EqualFold(u.Hostname(), ghcli.DefaultHost) {
			return "", fmt.Errorf("%s is not a GitHub host", u.Hostname())
		}
		s = u.Path
	} else if i := strings.Index(s, "/"); i > 0 && strings.Contains(s[:i], ".") {
		if !strings.EqualFold(s[:i], ghcli.DefaultHost) {
			return "", fmt.Errorf("%s is not a GitHub host", s[:i])
		}
		s = s[i+1:]
	}
	s = strings.Trim(s, "/")
	s = strings.TrimSuffix(s, ".git")
	parts := strings.Split(s, "/")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return "", fmt.Errorf("%q doesn't name a repository (want owner/name)", raw)
	}
	// Paths under a repo (owner/name/info/refs, owner/name/tree/main) name the repo.
	owner, name := parts[0], strings.TrimSuffix(parts[1], ".git")
	if !ghRepoPartRe.MatchString(owner) || !ghRepoPartRe.MatchString(name) || owner == "." || owner == ".." || name == "." || name == ".." {
		return "", fmt.Errorf("%q doesn't name a repository (want owner/name)", raw)
	}
	return "repo:" + owner + "/" + name, nil
}

// GitHubResourceFromCredentialRequest turns a git credential-helper request (protocol, host,
// path) into a resource.
func GitHubResourceFromCredentialRequest(protocol, host, path string) (string, error) {
	if protocol != "" && protocol != "https" {
		return "", fmt.Errorf("only https git credentials are brokered, not %s", protocol)
	}
	if !strings.EqualFold(strings.TrimSpace(host), ghcli.DefaultHost) {
		return "", fmt.Errorf("%s is not a GitHub host", host)
	}
	return ParseGitHubResource(ghcli.DefaultHost + "/" + strings.TrimLeft(path, "/"))
}

func hasScope(scopes []string, want string) bool {
	for _, s := range scopes {
		if s == want {
			return true
		}
	}
	return false
}

func nodeLabel(nodeID string) string {
	if nodeID == "" {
		return "the host"
	}
	return nodeID
}

// HostNodeResolver resolves `gh` to the server's host node: nodeID when set, else the
// default node (the embedded local node first), as a local execution target.
// NoHostGitHubResolver is the resolver of a multi-tenant (jwt) server: there is no "host" gh
// login to broker. The server's nodes are tenants' devices and the operator's machine, so a
// gh_cli account found on one of them would hand that person's GitHub token to every
// workspace (TON-119). GitHub access comes from the GitHub App and GitHub sign-in instead.
func NoHostGitHubResolver(context.Context) (target.ExecutionTarget, string, error) {
	return nil, "", fmt.Errorf("%w: the gh CLI source is off on a multi-user server; connect the GitHub App instead", ErrNoAccount)
}

func HostNodeResolver(lookup node.NodeLookup, nodeID string) GitHubTargetResolver {
	return func(context.Context) (target.ExecutionTarget, string, error) {
		rt, err := node.ResolveNode(lookup, nodeID)
		if err != nil {
			return nil, "", fmt.Errorf("host node for gh: %w", err)
		}
		info := rt.Info()
		tgt, err := rt.Target(protocol.ExecutionTarget{ID: info.ID, NodeID: info.ID, Kind: protocol.TargetKindLocal})
		if err != nil {
			return nil, "", fmt.Errorf("host node for gh: %w", err)
		}
		return tgt, info.ID, nil
	}
}
