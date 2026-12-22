package githubapp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync/atomic"
)

// ErrAccountChanged: the person connected another GitHub account while something was being done with
// the one before. It stops there, and never goes on as the new one.
var ErrAccountChanged = errors.New("your GitHub account changed, try again")

// ErrOutcomeUnknown: a change was sent and GitHub didn't say whether it was made (a timeout, a lost
// connection, a 5xx). It is never sent again by itself.
var ErrOutcomeUnknown = errors.New("github didn't say whether this worked")

// Person is GitHub as one ton618 person: as everything their account reaches, or (Only) as that
// account for one repository. Every request to GitHub for a person goes through its send, and no
// other code holds their token, except where git needs one (Credential).
//
// The account is fixed when the work starts. The token isn't: each request takes the current one, so
// a renewed token is there for every later and every waiting request.
type Person struct {
	p                   *Platform
	workspaceID, userID string
	account             GitHubUser
	repo                string // "owner/name" ("" = everything the account reaches)
	write               bool

	left *atomic.Int32 // how many new repository tokens it may still make (nil = no limit)

	anonymous bool   // nobody: a public repository
	signingIn string // the token of a sign-in that isn't stored yet
}

// Person starts work as the GitHub account userID connected. ErrNoUserToken when they have none.
func (p *Platform) Person(ctx context.Context, workspaceID, userID string) (*Person, error) {
	account, err := p.connectedAccount(ctx, userID)
	if err != nil {
		return nil, err
	}
	return &Person{p: p, workspaceID: workspaceID, userID: userID, account: account}, nil
}

// SignedIn is the account that just signed in with t.
func (p *Platform) SignedIn(t UserToken) *Person { return &Person{p: p, signingIn: t.AccessToken} }

// Public reads a public repository as nobody.
func (p *Platform) Public(ownerRepo string) *Person {
	return &Person{p: p, repo: ownerRepo, anonymous: true}
}

// Only is the person limited to one repository: to read it, or with write to push and open pull
// requests too. Nothing else, whatever else their account may do.
func (x *Person) Only(ownerRepo string, write bool) *Person {
	c := *x
	c.repo, c.write = ownerRepo, write
	return &c
}

// AtMost is the person for one question about their access: together, everything asked through it
// makes at most n new tokens for a repository, whatever GitHub answers.
func (x *Person) AtMost(n int32) *Person {
	c := *x
	c.left = &atomic.Int32{}
	c.left.Store(n)
	return &c
}

// Account is the GitHub account this works as.
func (x *Person) Account() GitHubUser { return x.account }

// token is the one to send now, other than dead: a token GitHub refused ("" = none).
func (x *Person) token(ctx context.Context, dead string) (Token, error) {
	switch {
	case x.anonymous:
		return Token{}, nil
	case x.signingIn != "" && dead == "":
		return Token{Value: x.signingIn}, nil
	case x.signingIn != "":
		return Token{}, ErrReauthorize
	case x.repo != "":
		return x.repoToken(ctx, dead)
	}
	return x.accountToken(ctx, dead)
}

func (x *Person) accountToken(ctx context.Context, dead string) (Token, error) {
	t, account, err := x.p.userAccessToken(ctx, x.workspaceID, x.userID, dead)
	if account.ID != 0 && account.ID != x.account.ID {
		return Token{}, ErrAccountChanged
	}
	return t, err
}

// send asks GitHub as the person. Only a 401 is answered with a second request, with a new token:
// GitHub did nothing then. After a timeout or a 5xx it may have, so those are never repeated. A
// second 401 is ErrReauthorize.
func (x *Person) send(ctx context.Context, method, path string, body, out any) error {
	_, err := x.sendWith(ctx, method, path, body, out)
	return err
}

// sendWith is send, and returns the token GitHub was asked with last (none when it refused two).
func (x *Person) sendWith(ctx context.Context, method, path string, body, out any) (Token, error) {
	t, err := x.token(ctx, "")
	if err != nil {
		return Token{}, err
	}
	err = x.ask(ctx, t, method, path, body, out)
	if x.anonymous || !IsStatus(err, http.StatusUnauthorized) {
		return t, err
	}
	if t, err = x.token(ctx, t.Value); err != nil {
		return Token{}, err
	}
	if err = x.ask(ctx, t, method, path, body, out); !IsStatus(err, http.StatusUnauthorized) {
		return t, err
	}
	if x.repo != "" {
		x.p.forgetScopedToken(t.Value)
	} else {
		x.p.endUserConnection(ctx, x.workspaceID, x.userID, x.account, t.Value)
	}
	return Token{}, ErrReauthorize
}

func (x *Person) ask(ctx context.Context, t Token, method, path string, body, out any) error {
	err := x.p.call(ctx, method, x.p.api+path, bearer(t.Value), body, out)
	var answered *APIError
	if err != nil && method != http.MethodGet && (!errors.As(err, &answered) || answered.Status >= 500) {
		return fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
	}
	return err
}

// bearer is the Authorization value for a person's token ("" = an anonymous request).
func bearer(token string) string {
	if token == "" {
		return ""
	}
	return "Bearer " + token
}

// Ready reports whether the person can work with their repository now, by the check git's token gets.
func (x *Person) Ready(ctx context.Context) error {
	_, err := x.Credential(ctx, "")
	return err
}

// Credential is the token for git, the only one that leaves this type: git can't renew it, so GitHub
// is asked first whether it accepts it for the repository. A token it refuses (401, 403 or 404) is
// replaced once, and the new one is asked about too. A second refusal is ErrTokenRefused, and nothing
// is given out. refused is a token git was refused with ("" = none): that was the first refusal.
func (x *Person) Credential(ctx context.Context, refused string) (Token, error) {
	path, err := repoPath(x.repo)
	if err != nil {
		return Token{}, err
	}
	t, err := x.token(ctx, refused)
	if err != nil {
		return Token{}, err
	}
	replaced := refused != ""
	for {
		err = x.ask(ctx, t, http.MethodGet, path, nil, nil)
		if !IsStatus(err, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound) {
			break
		}
		if replaced {
			x.p.forgetScopedToken(t.Value)
			return Token{}, ErrTokenRefused
		}
		if t, err = x.token(ctx, t.Value); err != nil {
			return Token{}, err
		}
		replaced = true
	}
	if err != nil && replaced {
		return Token{}, err // a new token is given out only when GitHub accepted it
	}
	// Otherwise a GitHub that can't be asked says nothing about the token: git asks it next.
	if account, err := x.p.connectedAccount(ctx, x.userID); err != nil {
		return Token{}, err
	} else if account.ID != x.account.ID {
		return Token{}, ErrAccountChanged
	}
	return t, nil
}

// User is GET /user.
func (x *Person) User(ctx context.Context) (GitHubUser, error) {
	u, _, err := x.whoAmI(ctx)
	return u, err
}

func (x *Person) whoAmI(ctx context.Context) (GitHubUser, Token, error) {
	var u GitHubUser
	t, err := x.sendWith(ctx, http.MethodGet, "/user", nil, &u)
	switch {
	case err != nil:
	case u.ID == 0 || u.Login == "":
		err = errors.New("github /user returned no account")
	case x.account.ID != 0 && u.ID != x.account.ID:
		err = ErrAccountChanged
	}
	return u, t, err
}

// PrimaryEmail returns the account's primary verified email ("" when the app may not read emails or
// none is verified).
func (x *Person) PrimaryEmail(ctx context.Context) string {
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := x.send(ctx, http.MethodGet, "/user/emails", nil, &emails); err != nil {
		return ""
	}
	for _, e := range emails {
		if e.Primary && e.Verified {
			return e.Email
		}
	}
	return ""
}

// OrgMember reports whether the account is an active member of org (nil = nobody is).
func (x *Person) OrgMember(ctx context.Context, org string) bool {
	if x == nil {
		return false
	}
	var m struct {
		State string `json:"state"`
	}
	err := x.send(ctx, http.MethodGet, "/user/memberships/orgs/"+url.PathEscape(org), nil, &m)
	return err == nil && m.State == "active"
}
