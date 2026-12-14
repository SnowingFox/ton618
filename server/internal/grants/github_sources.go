package grants

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Account sources the GitHub connector mints from, besides SourceGHCLI.
const (
	// SourceGitHubApp: installation tokens of the platform GitHub App, scoped to one repo.
	SourceGitHubApp = "github_app"
	// SourceGitHubUser: a signed-in user's user-to-server token (pushes attributed to them).
	SourceGitHubUser = "github_user"
)

// GitHubAppTokens is the platform GitHub App as the connector needs it (githubapp.Platform
// satisfies it through an adapter in package githubapp). Every method returns ErrNoAccount
// (wrapped) when it has nothing for the request, so the connector falls back.
type GitHubAppTokens interface {
	// RepoToken mints an installation token limited to one repository ("owner/name"),
	// read-only unless write. ErrNoAccount when no installation covers the repository.
	RepoToken(ctx context.Context, workspaceID, ownerRepo string, write bool) (secret string, expiresAt time.Time, installationID int64, err error)
	// UserToken returns a signed-in user's (refreshed) access token and GitHub identity.
	// ErrNoAccount when the user never signed in or must sign in again.
	UserToken(ctx context.Context, workspaceID, userID string) (secret string, expiresAt time.Time, githubID int64, login string, err error)
}

// SetGitHubApp lets the GitHub connector mint from the platform app: installation tokens
// (github_app) for reads and the thread creator's token (github_user) for writes, with the
// host's gh login (gh_cli) as the fallback. nil disables both app sources.
func (c *GitHubConnector) SetGitHubApp(app GitHubAppTokens) { c.app = app }

// GitHubSourcePlan is the order the GitHub connector tries sources in for one request.
type GitHubSourcePlan struct {
	Sources []string // SourceGitHubUser, SourceGitHubApp, SourceGHCLI
	UserID  string   // the creating user (github_user)
}

// PlanGitHubSources picks the credential source order:
//   - write: the thread creator's own token first, so pushes and PRs are attributed to them;
//     then the app installation; then the host gh login.
//   - read (clone, fetch, gh api reads): the app installation (narrowest: one repo, read-only
//     permissions), then the creator's token, then the host gh login.
//
// A grant bound to a specific account short-circuits this (pickAccount keeps it).
func PlanGitHubSources(action Action, principals []PrincipalRef) GitHubSourcePlan {
	plan := GitHubSourcePlan{UserID: creatorUser(principals)}
	write := action == ActionWrite || action == ActionAdmin
	switch {
	case write && plan.UserID != "":
		plan.Sources = []string{SourceGitHubUser, SourceGitHubApp, SourceGHCLI}
	case write:
		plan.Sources = []string{SourceGitHubApp, SourceGHCLI}
	case plan.UserID != "":
		plan.Sources = []string{SourceGitHubApp, SourceGitHubUser, SourceGHCLI}
	default:
		plan.Sources = []string{SourceGitHubApp, SourceGHCLI}
	}
	return plan
}

// PurposeGitCredential is a git credential helper request from a machine (clone, fetch, push).
const PurposeGitCredential = "git-credential"

// PlanGitHubSourcesFor is PlanGitHubSources for a whole request: a machine's git credential
// (clone, fetch, push) prefers the installation token scoped to the one repository even for a
// push (TON-74: least privilege; the commits still carry the creator's identity through the
// git identity, and pull requests are opened server-side with the creator's own sign-in).
// The user's token, which reaches every repository they can, is the fallback.
func PlanGitHubSourcesFor(req Request) GitHubSourcePlan {
	plan := PlanGitHubSources(req.Action, req.Principals)
	if req.Purpose != PurposeGitCredential {
		return plan
	}
	if plan.UserID != "" {
		plan.Sources = []string{SourceGitHubApp, SourceGitHubUser, SourceGHCLI}
	}
	return plan
}

// creatorUser is the most specific user principal (a thread's creator comes before a
// machine owner after ExpandPrincipals).
func creatorUser(principals []PrincipalRef) string {
	for _, p := range principals {
		if p.Type == PrincipalUser && p.ID != "" && p.ID != "*" {
			return p.ID
		}
	}
	return ""
}

// mintFromApp tries the app sources of plan in order, stopping at the first gh_cli entry.
// handled=false means the caller should mint from the gh_cli account it was given.
func (c *GitHubConnector) mintFromApp(ctx context.Context, workspaceID string, plan GitHubSourcePlan, resource string, action Action) (Credential, string, bool, error) {
	if c.app == nil {
		return Credential{}, "", false, nil
	}
	ownerRepo := strings.TrimPrefix(resource, "repo:")
	write := action == ActionWrite || action == ActionAdmin
	var lastErr error
	for _, src := range plan.Sources {
		switch src {
		case SourceGHCLI:
			return Credential{}, "", false, lastErr
		case SourceGitHubUser:
			if plan.UserID == "" {
				continue
			}
			secret, exp, _, login, err := c.app.UserToken(ctx, workspaceID, plan.UserID)
			if errors.Is(err, ErrNoAccount) {
				continue
			}
			if err != nil {
				lastErr = err
				continue
			}
			cred := Credential{Username: "x-access-token", Secret: secret}
			if !exp.IsZero() {
				cred.ExpiresAt = &exp
			}
			return cred, SourceGitHubUser + ":" + login, true, nil
		case SourceGitHubApp:
			secret, exp, inst, err := c.app.RepoToken(ctx, workspaceID, ownerRepo, write)
			if errors.Is(err, ErrNoAccount) {
				continue
			}
			if err != nil {
				lastErr = err
				continue
			}
			cred := Credential{Username: "x-access-token", Secret: secret}
			if !exp.IsZero() {
				cred.ExpiresAt = &exp
			}
			return cred, fmt.Sprintf("%s:%d", SourceGitHubApp, inst), true, nil
		}
	}
	return Credential{}, "", false, lastErr
}

// --- git commit identity ---

// IdentityRequest asks which GitHub identity commits on a machine should carry.
type IdentityRequest struct {
	WorkspaceID string
	Principals  []PrincipalRef // thread, machine, ... as for a credential request
	Resource    string         // optional repo:owner/name the identity is for (grants check)
}

// GitIdentity is a git author identity backed by a GitHub account.
type GitIdentity struct {
	Name      string `json:"name"`  // GitHub login
	Email     string `json:"email"` // <id>+<login>@users.noreply.github.com
	Login     string `json:"login"`
	ID        int64  `json:"id"`
	AccountID string `json:"accountId"`
	Source    string `json:"source"` // github_user | gh_cli | github_app
}

// IdentityResolver is implemented by brokers that can name the commit identity.
type IdentityResolver interface {
	Identity(ctx context.Context, req IdentityRequest) (GitIdentity, error)
}

// GitHubNoReplyEmail is GitHub's private commit address for an account.
func GitHubNoReplyEmail(id int64, login string) string {
	return fmt.Sprintf("%d+%s@users.noreply.github.com", id, login)
}

// Identity picks the account commits are attributed to: the thread creator's signed-in
// GitHub account (github_user) when linked, else the connected account the broker would push
// with (a gh_cli login, or the app installation's owner as a last resort is NOT used: an
// installation has no person behind it). Write access must be allowed by grants for the
// resource when one is given. ErrNoAccount when no person-backed account applies.
func (b *CredentialBroker) Identity(ctx context.Context, req IdentityRequest) (GitIdentity, error) {
	s := b.store
	principals, err := s.ExpandPrincipals(ctx, req.WorkspaceID, req.Principals)
	if err != nil {
		return GitIdentity{}, err
	}
	if req.Resource != "" {
		if err := b.Check(ctx, Request{WorkspaceID: req.WorkspaceID, Connector: ConnectorGitHub, Resource: req.Resource,
			Action: ActionWrite, Principals: req.Principals, Purpose: "git-identity"}); err != nil {
			return GitIdentity{}, err
		}
	}
	accts, err := s.Accounts(ctx, req.WorkspaceID, ConnectorGitHub)
	if err != nil {
		return GitIdentity{}, err
	}
	if uid := creatorUser(principals); uid != "" {
		for _, a := range accts {
			if a.Source == SourceGitHubUser && a.Status == AccountConnected && metaString(a.Metadata, "userId") == uid {
				if id, login := metaInt(a.Metadata, "githubId"), metaString(a.Metadata, "login"); id > 0 && login != "" {
					return identityFrom(a, id, login), nil
				}
			}
		}
	}
	// The host gh login: active account first, then the oldest connected one.
	var pick *Account
	for i := range accts {
		a := accts[i]
		if a.Source != SourceGHCLI || a.Status != AccountConnected {
			continue
		}
		if pick == nil || (metaBool(a.Metadata, "active") && !metaBool(pick.Metadata, "active")) {
			pick = &accts[i]
		}
	}
	if pick != nil {
		id := metaInt(pick.Metadata, "githubId")
		login := metaString(pick.Metadata, "login")
		if login == "" {
			login = pick.AccountLabel
		}
		if id == 0 {
			if c, ok := s.Connector(ConnectorGitHub); ok {
				if r, ok := c.(interface {
					LookupUserID(ctx context.Context, login string) (int64, error)
				}); ok {
					if got, err := r.LookupUserID(ctx, login); err == nil && got > 0 {
						id = got
						meta := map[string]any{}
						for k, v := range pick.Metadata {
							meta[k] = v
						}
						meta["githubId"], meta["login"] = id, login
						pick.Metadata = meta
						_, _ = s.UpsertAccount(ctx, *pick)
					}
				}
			}
		}
		if id > 0 {
			return identityFrom(*pick, id, login), nil
		}
	}
	return GitIdentity{}, fmt.Errorf("%w: no GitHub account with a known id to attribute commits to", ErrNoAccount)
}

func identityFrom(a Account, id int64, login string) GitIdentity {
	return GitIdentity{Name: login, Email: GitHubNoReplyEmail(id, login), Login: login, ID: id, AccountID: a.ID, Source: a.Source}
}

// Identity on NoopBroker: nobody.
func (NoopBroker) Identity(context.Context, IdentityRequest) (GitIdentity, error) {
	return GitIdentity{}, ErrNoAccount
}

func metaString(m map[string]any, k string) string {
	if v, ok := m[k].(string); ok {
		return v
	}
	return ""
}

func metaBool(m map[string]any, k string) bool {
	v, _ := m[k].(bool)
	return v
}

func metaInt(m map[string]any, k string) int64 {
	switch v := m[k].(type) {
	case float64:
		return int64(v)
	case int64:
		return v
	case int:
		return int64(v)
	case jsonNumber:
		n, _ := v.Int64()
		return n
	}
	return 0
}

type jsonNumber interface{ Int64() (int64, error) }

// AccountOrderer lets a connector reorder the connected accounts pickAccount chooses from
// (most preferred first) when no grant names an account.
type AccountOrderer interface {
	OrderAccounts(accts []Account)
}

type mintRequestKey struct{}

type mintRequest struct {
	req   Request
	bound bool
}

// withMintRequest gives Connector.Mint the decided request (principals expanded) and whether
// a grant bound the account.
func withMintRequest(ctx context.Context, req Request, bound bool) context.Context {
	return context.WithValue(ctx, mintRequestKey{}, mintRequest{req: req, bound: bound})
}

func mintRequestFrom(ctx context.Context) (mintRequest, bool) {
	m, ok := ctx.Value(mintRequestKey{}).(mintRequest)
	return m, ok
}

// OrderAccounts puts gh_cli logins first: app and user accounts are reached through the plan
// (mintFromApp), and the gh_cli account is the fallback the broker hands Mint.
func (c *GitHubConnector) OrderAccounts(accts []Account) {
	rank := func(a Account) int {
		switch a.Source {
		case SourceGHCLI:
			return 0
		case SourceGitHubApp:
			return 1
		}
		return 2
	}
	for i := 1; i < len(accts); i++ {
		for j := i; j > 0 && rank(accts[j]) < rank(accts[j-1]); j-- {
			accts[j], accts[j-1] = accts[j-1], accts[j]
		}
	}
}
