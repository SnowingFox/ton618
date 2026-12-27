package githost

import (
	"context"
	"fmt"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// elsewhere is the entry for every address that isn't on the provider. ton618 has no account there and nothing to connect. On
// the person's own computer git signs in by itself. Everywhere else only what is public can be read.
type elsewhere struct{ ask asker }

var _ Host = (*elsewhere)(nil)

func (e *elsewhere) ID() string { return "" }

func (e *elsewhere) Match(RepoRef) bool { return true }

func (e *elsewhere) About(ref RepoRef) Integration {
	host := ref.Host
	if host == "" {
		host = "the Git host"
	}
	return Integration{Name: host, Account: "account on " + host, Words: elsewhereWords}
}

// elsewhereWords never sends anybody to a page: there is none.
func elsewhereWords(a Access, _, _ string, _ bool) (message, fix string) {
	switch a.State {
	case AccessPersonLeft:
		return "", "" // the usual sentence: it names no page either
	case AccessPublic:
		return fmt.Sprintf("%s is public, so it can be cloned. This server can't push to %s", a.Ref.RepoPath, a.About.Name), protocol.CheckoutFixRetry
	}
	return fmt.Sprintf("%s isn't public, and this server has no access to %s. Work on it on your own computer", a.Ref.RepoPath, a.About.Name), protocol.CheckoutFixRetry
}

// Can: whoever wants to push or needs a credential asks for access, and hears why there is none.
func (e *elsewhere) Can(RepoRef) Capabilities {
	return Capabilities{TokenTravels: true, ServerPush: true}
}

func (e *elsewhere) Access(ctx context.Context, in AccessRequest) (Access, error) {
	out := in.Answer()
	out.State = AccessNotConfigured
	public, err := publicOnHost(ctx, e.ask, in.Ref)
	if public {
		out.State = AccessPublic
	}
	return out, err
}

func (e *elsewhere) Account(context.Context, AuthContext, RepoRef) (Account, error) {
	return Account{}, nil
}

func (e *elsewhere) Provider(_ context.Context, _ AuthContext, ref RepoRef) (RepoRef, Provider, error) {
	return ref, nil, fmt.Errorf("%w: %s isn't this server's code provider", ErrHostUnsupported, ref.Host)
}
