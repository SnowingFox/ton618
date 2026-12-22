package githubapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// RepoAccessState says whether a person can use a repository, and if not, what to do about it.
type RepoAccessState string

const (
	AccessOK           RepoAccessState = "ok"            // the person and the App both reach it
	AccessPublicOnly   RepoAccessState = "public"        // anyone can clone it; pushing isn't possible
	AccessNotConnected RepoAccessState = "not_connected" // connect GitHub
	AccessReconnect    RepoAccessState = "reconnect"     // the connection expired or was revoked
	AccessAppMissing   RepoAccessState = "app_missing"   // the App isn't on the owner's account
	AccessAppRequested RepoAccessState = "app_requested" // the person asked its owner to install the App
	AccessAppSuspended RepoAccessState = "app_suspended" // it is, but suspended
	AccessNotIncluded  RepoAccessState = "not_included"  // it is, for selected repositories only
	AccessNone         RepoAccessState = "no_access"     // it is, for all: the person lacks access
)

// RepoAccess is what a person can do with one repository. Everything in it comes from what their
// own token may see. GitHub answers 404 both for "no access" and for "the App isn't there", so
// unless Certain, a message must leave both open: the server never confirms that a private
// repository exists to someone who can't see it.
type RepoAccess struct {
	State   RepoAccessState
	Certain bool
	Login   string // the connected account
	Owner   string // the account that owns the repository
	Repo    Repo   // set for ok and public
	CanPush bool
	// ManageURL is the owner's installation on GitHub, when the person can see it.
	ManageURL string
}

// CheckRepoAccess asks GitHub what a person can do with ownerRepo, as that person.
func (p *Platform) CheckRepoAccess(ctx context.Context, workspaceID, userID, ownerRepo string) (RepoAccess, error) {
	owner, _, err := SplitRepo(ownerRepo)
	if err != nil {
		return RepoAccess{}, err
	}
	out := RepoAccess{Owner: owner}
	tok, who, err := p.UserAccessToken(ctx, workspaceID, userID)
	out.Login = who.Login
	if errors.Is(err, ErrNoUserToken) || errors.Is(err, ErrReauthorize) {
		return p.accessWithoutAccount(ctx, out, ownerRepo, err)
	}
	if err != nil {
		return out, err
	}
	base, err := p.repoBase(ownerRepo)
	if err != nil {
		return out, err
	}
	var g ghRepo
	err = p.call(ctx, http.MethodGet, base, bearer(tok.Value), nil, &g)
	if IsStatus(err, http.StatusUnauthorized) {
		p.endUserConnection(ctx, workspaceID, userID, who, tok.Value)
		return p.accessWithoutAccount(ctx, out, ownerRepo, ErrReauthorize)
	}
	if err == nil {
		out.Repo, out.Certain = repoFrom(g, 0), true
		// A private repository answers only when both reach it. A public one always answers: the
		// scoped token says whether the App is there.
		out.State, out.CanPush = AccessOK, g.Permissions.Push
		if !g.Private {
			if _, _, serr := p.ScopedUserToken(ctx, workspaceID, userID, ownerRepo, false); errors.Is(serr, ErrRepoUnreachable) {
				out.State, out.CanPush = AccessPublicOnly, false
			} else if serr != nil {
				return out, serr
			}
		}
		return out, nil
	}
	if !IsStatus(err, http.StatusNotFound, http.StatusForbidden) {
		return out, err
	}
	installs, err := p.userInstallations(ctx, tok.Value)
	if err != nil {
		return out, err
	}
	// Someone always sees installations on their own account, so there the answer is certain.
	out.State, out.Certain = AccessAppMissing, strings.EqualFold(owner, who.Login)
	for _, in := range installs {
		if !strings.EqualFold(in.Account.Login, owner) {
			continue
		}
		out.ManageURL = p.InstallationManageURL(in.Account.Login, in.Account.Type, in.ID)
		switch {
		case in.SuspendedAt != nil:
			out.State, out.Certain = AccessAppSuspended, true
		case in.RepositorySelection == "selected":
			out.State, out.Certain = AccessNotIncluded, false
		default:
			out.State, out.Certain = AccessNone, false
		}
	}
	if out.State == AccessAppMissing && !out.Certain && p.installRequested(ctx, who.ID, owner) {
		out.State = AccessAppRequested
	}
	return out, nil
}

// accessWithoutAccount: with no usable account only a public repository is left.
func (p *Platform) accessWithoutAccount(ctx context.Context, out RepoAccess, ownerRepo string, why error) (RepoAccess, error) {
	out.State, out.Certain = AccessNotConnected, true
	if errors.Is(why, ErrReauthorize) {
		out.State = AccessReconnect
	}
	public, err := p.publicRepo(ctx, ownerRepo)
	if public {
		out.State, out.Repo = AccessPublicOnly, Repo{FullName: ownerRepo, Owner: out.Owner}
	}
	return out, err
}

// publicRepo asks the way git does, without credentials: the REST API allows an address only 60
// anonymous requests an hour.
func (p *Platform) publicRepo(ctx context.Context, ownerRepo string) (bool, error) {
	owner, name, err := SplitRepo(ownerRepo)
	if err != nil {
		return false, err
	}
	err = p.call(ctx, http.MethodGet, fmt.Sprintf("%s/%s/%s.git/info/refs?service=git-upload-pack", p.web,
		url.PathEscape(owner), url.PathEscape(strings.TrimSuffix(name, ".git"))), "", nil, nil)
	if IsStatus(err, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound) {
		return false, nil
	}
	return err == nil, err
}

// userInstallation is an installation as a user token lists it.
type userInstallation struct {
	ghInstallation
	Permissions map[string]string `json:"permissions"`
}

// userInstallations lists the App's installations a user token can see.
func (p *Platform) userInstallations(ctx context.Context, token string) ([]userInstallation, error) {
	out := []userInstallation{}
	for page := 1; page <= 10; page++ {
		var list struct {
			TotalCount    int                `json:"total_count"`
			Installations []userInstallation `json:"installations"`
		}
		if err := p.call(ctx, http.MethodGet, fmt.Sprintf("%s/user/installations?per_page=100&page=%d", p.api, page), bearer(token), nil, &list); err != nil {
			return nil, err
		}
		out = append(out, list.Installations...)
		if len(list.Installations) < 100 || len(out) >= list.TotalCount {
			break
		}
	}
	return out, nil
}

// PersonalInstallation is an account the App is installed on, as one person sees it.
type PersonalInstallation struct {
	Installation
	RepositoryCount int // repositories both the person and the App reach
	// PendingPermissions the App asks for and the account hasn't accepted yet.
	PendingPermissions []string
	ManageURL          string
}

// PersonalInstallations lists where the App is installed for a person, read live with their own
// token and never stored for the workspace.
func (p *Platform) PersonalInstallations(ctx context.Context, workspaceID, userID string) ([]PersonalInstallation, error) {
	tok, who, err := p.UserAccessToken(ctx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	list, err := p.userInstallations(ctx, tok.Value)
	if IsStatus(err, http.StatusUnauthorized) {
		p.endUserConnection(ctx, workspaceID, userID, who, tok.Value)
		return nil, ErrReauthorize
	}
	if err != nil {
		return nil, err
	}
	a, err := p.loadApp(ctx)
	if err != nil {
		return nil, err
	}
	wanted := p.appPermissions(ctx, a)
	out := make([]PersonalInstallation, 0, len(list))
	for _, in := range list {
		row := PersonalInstallation{Installation: in.toInstallation(), PendingPermissions: missingPermissions(wanted, in.Permissions),
			ManageURL: p.InstallationManageURL(in.Account.Login, in.Account.Type, in.ID)}
		if in.SuspendedAt == nil {
			var repos ghRepoList
			if err := p.call(ctx, http.MethodGet, fmt.Sprintf("%s/user/installations/%d/repositories?per_page=1", p.api, in.ID), bearer(tok.Value), nil, &repos); err != nil {
				return nil, err
			}
			row.RepositoryCount = repos.TotalCount
		}
		out = append(out, row)
	}
	return out, nil
}

// missingPermissions are the App permissions an installation doesn't have at the wanted level.
func missingPermissions(wanted, granted map[string]string) []string {
	level := map[string]int{"read": 1, "write": 2, "admin": 3}
	out := []string{}
	for k, v := range wanted {
		if level[granted[k]] < level[v] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}
