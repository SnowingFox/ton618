package githubapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/githttp"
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
	who, err := p.Person(ctx, workspaceID, userID)
	if errors.Is(err, ErrNoUserToken) {
		owner, _, _ := SplitRepo(ownerRepo)
		return p.accessWithoutAccount(ctx, RepoAccess{Owner: owner}, ownerRepo, err)
	}
	if err != nil {
		return RepoAccess{}, err
	}
	return who.CheckAccess(ctx, ownerRepo)
}

// CheckAccess is CheckRepoAccess as an account that is fixed already.
func (x *Person) CheckAccess(ctx context.Context, ownerRepo string) (RepoAccess, error) {
	owner, _, err := SplitRepo(ownerRepo)
	if err != nil {
		return RepoAccess{}, err
	}
	path, err := repoPath(ownerRepo)
	if err != nil {
		return RepoAccess{}, err
	}
	out := RepoAccess{Owner: owner, Login: x.account.Login}
	var g ghRepo
	err = x.send(ctx, http.MethodGet, path, nil, &g)
	if errors.Is(err, ErrNoUserToken) || errors.Is(err, ErrReauthorize) {
		return x.p.accessWithoutAccount(ctx, out, ownerRepo, err)
	}
	if err == nil {
		out.Repo, out.Certain = repoFrom(g, 0), true
		// A private repository answers only when both reach it. A public one always answers: the
		// scoped token says whether the App is there.
		out.State, out.CanPush = AccessOK, g.Permissions.Push
		if !g.Private {
			if serr := x.Only(ownerRepo, false).Ready(ctx); errors.Is(serr, ErrRepoUnreachable) {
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
	installs, err := x.installations(ctx)
	if err != nil {
		return out, err
	}
	// Someone always sees installations on their own account, so there the answer is certain.
	out.State, out.Certain = AccessAppMissing, strings.EqualFold(owner, x.account.Login)
	for _, in := range installs {
		if !strings.EqualFold(in.Account.Login, owner) {
			continue
		}
		out.ManageURL = x.p.InstallationManageURL(in.Account.Login, in.Account.Type, in.ID)
		switch {
		case in.SuspendedAt != nil:
			out.State, out.Certain = AccessAppSuspended, true
		case in.RepositorySelection == "selected":
			out.State, out.Certain = AccessNotIncluded, false
		default:
			out.State, out.Certain = AccessNone, false
		}
	}
	if out.State == AccessAppMissing && !out.Certain && x.p.installRequested(ctx, x.account.ID, owner) {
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
	a, err := githttp.Ask(ctx, p.http, fmt.Sprintf("%s/%s/%s.git/info/refs?service=git-upload-pack", p.web,
		url.PathEscape(owner), url.PathEscape(strings.TrimSuffix(name, ".git"))), "", "")
	if err != nil || a.Status == http.StatusOK {
		return a.Git, err
	}
	err = &APIError{Status: a.Status, Path: "/" + ownerRepo, Limited: a.Limited, Until: a.Until, Nobody: true}
	if IsStatus(err, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound) {
		return false, nil
	}
	return false, err
}

// userInstallation is an installation as a user token lists it.
type userInstallation struct {
	ghInstallation
	Permissions map[string]string `json:"permissions"`
}

// installations lists the App's installations the person can see.
func (x *Person) installations(ctx context.Context) ([]userInstallation, error) {
	out := []userInstallation{}
	for page := 1; page <= 10; page++ {
		var list struct {
			TotalCount    int                `json:"total_count"`
			Installations []userInstallation `json:"installations"`
		}
		if err := x.send(ctx, http.MethodGet, fmt.Sprintf("/user/installations?per_page=100&page=%d", page), nil, &list); err != nil {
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
	who, err := p.Person(ctx, workspaceID, userID)
	if err != nil {
		return nil, err
	}
	return who.personalInstallations(ctx)
}

func (x *Person) personalInstallations(ctx context.Context) ([]PersonalInstallation, error) {
	p := x.p
	list, err := x.installations(ctx)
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
			if err := x.send(ctx, http.MethodGet, fmt.Sprintf("/user/installations/%d/repositories?per_page=1", in.ID), nil, &repos); err != nil {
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
