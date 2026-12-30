package githubapp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
)

// Reading a public repository that ton618 has no token for (TON-632). GitHub counts requests: 5,000 an hour for a person's
// account or an installation of the App, and 60 for everybody together who asks from this server without one. So the person's
// account asks first, then the App, and nobody only when there is neither.

// publicReader is the App's token for one piece of work, looked for once.
type publicReader struct {
	once sync.Once
	app  Token
}

// Public reads a public repository for userID, who has no account that works. workspaceID "" is nobody's.
func (p *Platform) Public(workspaceID, userID, ownerRepo string) *Person {
	return &Person{p: p, workspaceID: workspaceID, userID: userID, repo: ownerRepo, public: &publicReader{}}
}

// Public is the person reading a public repository where the App isn't, with their account.
func (x *Person) Public(ownerRepo string) *Person {
	c := *x
	c.repo, c.write, c.left, c.public = ownerRepo, false, nil, &publicReader{}
	return &c
}

// OnlyPublic: this reads what everybody may read of a public repository. GraphQL, which needs an account, isn't asked with it.
func (x *Person) OnlyPublic() bool { return x.public != nil }

func (x *Person) sendPublic(ctx context.Context, method, path string, body, out any) error {
	if method != http.MethodGet {
		return x.ask(ctx, Token{}, method, path, body, out) // no account and no App changes something through this
	}
	nobody := x.account.ID == 0
	if !nobody {
		err := x.askAsAccount(ctx, method, path, body, out)
		switch {
		case errors.Is(err, ErrNoUserToken), errors.Is(err, ErrReauthorize), IsStatus(err, http.StatusUnauthorized):
			nobody = true
		case !IsStatus(err, http.StatusForbidden): // an organization can refuse an account what it shows everybody
			return err
		}
	}
	x.public.once.Do(func() { x.public.app = x.p.publicAppToken(ctx, x.workspaceID, x.repo) })
	err := error(nil)
	if t := x.public.app; t.Value != "" {
		if err = x.ask(ctx, t, method, path, body, out); !IsStatus(err, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound) {
			return withoutAccount(err, nobody)
		}
	}
	return withoutAccount(x.ask(ctx, Token{}, method, path, body, out), nobody)
}

// askAsAccount asks with the account's own token, which reads every public repository. A 401 is answered with a new one, once.
func (x *Person) askAsAccount(ctx context.Context, method, path string, body, out any) error {
	t, err := x.accountToken(ctx, "")
	if err != nil {
		return err
	}
	if err = x.ask(ctx, t, method, path, body, out); !IsStatus(err, http.StatusUnauthorized) {
		return err
	}
	if t, err = x.accountToken(ctx, t.Value); err != nil {
		return err
	}
	return x.ask(ctx, t, method, path, body, out)
}

// withoutAccount notes on a request limit that an account of the person's own would help.
func withoutAccount(err error, nobody bool) error {
	var refused *APIError
	if errors.As(err, &refused) && refused.Limited {
		refused.Nobody = nobody
	}
	return err
}

// publicAppToken is a token of the App's installation in the workspace, empty when it has none. It may read nothing but
// metadata: GitHub shows it what is public and refuses the code of every private repository, so the App never stands in for a
// person who has no access.
func (p *Platform) publicAppToken(ctx context.Context, workspaceID, ownerRepo string) Token {
	if workspaceID == "" || p.db == nil {
		return Token{}
	}
	list, err := p.Installations(ctx, workspaceID)
	if err != nil {
		return Token{}
	}
	owner, _, _ := strings.Cut(ownerRepo, "/")
	var use *Installation
	for i := range list {
		if in := &list[i]; in.SuspendedAt == nil && (use == nil || strings.EqualFold(in.Account, owner)) {
			use = in
		}
	}
	if use == nil {
		return Token{}
	}
	t, err := p.InstallationToken(ctx, use.ID, nil, map[string]string{"metadata": "read"})
	if err != nil {
		return Token{}
	}
	return t
}
