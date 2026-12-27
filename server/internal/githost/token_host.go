package githost

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/netguard"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// tokenHosts is the entry for GitLab and every other https host: the person saves a token for it. It matches everything, so
// it is the last one.
type tokenHosts struct {
	gitlab  *GitLabProvider
	generic *GenericGitProvider
	store   TokenStore
	ask     asker
}

var (
	_ Host       = (*tokenHosts)(nil)
	_ DetectHost = (*tokenHosts)(nil)
	_ LoginHost  = (*tokenHosts)(nil)
)

func (t *tokenHosts) ID() string { return "git_hosts" }

func (t *tokenHosts) Match(RepoRef) bool { return true }

func (t *tokenHosts) About(ref RepoRef) Integration {
	host := ref.Host
	if host == "" {
		host = "the Git host"
	}
	out := Integration{Name: host, Account: "account on " + host, Page: "Settings → Account → Integrations", Fix: protocol.CheckoutFixConnectGitLab, Tokens: true}
	if ref.Host == "gitlab.com" {
		out.YourName = "GitLab"
	}
	out.Button = protocol.FixButton{Label: "Connect " + out.nameFor(true), Page: "/settings/account/integrations/gitlab"}
	return out
}

func (t *tokenHosts) Can(RepoRef) Capabilities {
	return Capabilities{TokenTravels: true, Snapshots: true, ServerPush: true}
}

// Provider refines the kind of the host with the saved token of the acting person, so that a self-hosted "code.example.org"
// that was saved as GitLab is known as one, although its name doesn't say so.
func (t *tokenHosts) Provider(ctx context.Context, auth AuthContext, ref RepoRef) (RepoRef, Provider, error) {
	if t.store != nil && auth.ActingUserID != "" {
		row, err := t.store.GetUserGitHostToken(ctx, auth.ActingUserID, ref.Host)
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			return ref, nil, err
		}
		switch HostKind(row.HostKind) {
		case HostGitLab:
			ref.HostKind, ref.APIBaseURL = HostGitLab, APIBaseURLFor(ref.Host, HostGitLab)
			return ref, t.gitlab, nil
		case HostGeneric: // a token for a plain Git host: clone, fetch and push only
			ref.HostKind = HostGeneric
			return ref, t.generic, nil
		}
	}
	if ref.HostKind == HostGitLab {
		return ref, t.gitlab, nil
	}
	return ref, nil, fmt.Errorf("%w: %s is not recognized as GitHub or GitLab (save a host token or probe it as GitLab-compatible)", ErrHostUnsupported, ref.Host)
}

// Access is the person's saved token.
func (t *tokenHosts) Access(ctx context.Context, in AccessRequest) (Access, error) {
	out := in.Answer()
	ref, prov, err := t.Provider(ctx, in.AuthContext, in.Ref)
	if err == nil {
		out.Ref = ref
		var cred GitCredential
		if cred, err = prov.GitCredentials(ctx, ref, in.AuthContext); err == nil {
			// A saved token says nothing about this repository. On the person's own computer git
			// finds out by itself, and may have another login for it.
			if in.ForSandbox {
				out.State, err = t.askWith(ctx, ref, cred)
			} else {
				out.State = AccessOK
			}
			if err != nil {
				return out, err
			}
			if out.State == AccessOK {
				if !in.API {
					out.Username, out.Token = cred.Username, cred.Secret
				}
				if cred.ExpiresAt != nil {
					out.ExpiresAt = *cred.ExpiresAt
				}
				return out, nil
			}
		}
	}
	switch {
	case err == nil: // the host refused the token for this repository
	case errors.Is(err, ErrSandboxTokenNotAllowed):
		out.State = AccessNotForShared
	case errors.Is(err, ErrAuthRequired), errors.Is(err, ErrHostUnsupported):
		out.State = AccessNotConnected
		if t.expired(ctx, in.ActingUserID, out.Ref.Host) {
			out.State = AccessReconnect
		}
	default:
		return out, err
	}
	public, err := publicOnHost(ctx, t.ask, out.Ref)
	if public {
		out.State = AccessPublic
	}
	return out, err
}

// askWith asks a host for the repository with the person's token, the way git does: that also
// works for a token without API access. A host this server may not reach or can't find (a private
// network) is left to git on the computer that can. An error means the host didn't answer.
func (t *tokenHosts) askWith(ctx context.Context, ref RepoRef, cred GitCredential) (AccessState, error) {
	err := t.ask(ctx, ref, cred.Username, cred.Secret)
	switch {
	case errors.Is(err, ErrBlockedRedirect):
		return AccessNone, nil // another host answers for this address, and the token isn't for that one
	case err == nil, outOfReach(err):
		return AccessOK, nil
	case IsAPIStatus(err, http.StatusUnauthorized):
		return AccessReconnect, nil
	case IsAPIStatus(err, http.StatusForbidden, http.StatusNotFound):
		return AccessNone, nil
	}
	return "", err
}

// outOfReach: this server may not reach the host, or can't find it.
func outOfReach(err error) bool {
	var dns *net.DNSError
	return errors.Is(err, ErrBlockedHost) || errors.Is(err, netguard.ErrBlockedAddress) || errors.As(err, &dns) && dns.IsNotFound
}

// publicOnHost asks a host, without credentials, whether it lets anyone read ref. An error means
// the host didn't answer; one this server may not reach or can't find has nothing public for it.
func publicOnHost(ctx context.Context, ask asker, ref RepoRef) (bool, error) {
	if ask == nil {
		return false, nil
	}
	err := ask(ctx, ref, "", "")
	var refused *APIError
	switch {
	case err == nil:
		return true, nil
	case errors.As(err, &refused) && !TemporaryStatus(refused.StatusCode), outOfReach(err):
		return false, nil
	}
	return false, err
}

// TemporaryStatus: an answer that says "later", not "no".
func TemporaryStatus(status int) bool {
	return status == http.StatusRequestTimeout || status == http.StatusTooEarly || status == http.StatusTooManyRequests || status >= http.StatusInternalServerError
}

func (t *tokenHosts) expired(ctx context.Context, personID, host string) bool {
	row, err := t.saved(ctx, personID, host)
	return err == nil && row.ExpiresAt != nil && !time.Now().Before(*row.ExpiresAt)
}

// saved is the person's row for a host, db.ErrNotFound when there is none.
func (t *tokenHosts) saved(ctx context.Context, personID, host string) (db.GitHostTokenRow, error) {
	if t.store == nil || personID == "" {
		return db.GitHostTokenRow{}, db.ErrNotFound
	}
	return t.store.GetUserGitHostToken(ctx, personID, host)
}

func (t *tokenHosts) Account(ctx context.Context, auth AuthContext, ref RepoRef) (Account, error) {
	row, err := t.saved(ctx, auth.ActingUserID, ref.Host)
	if errors.Is(err, db.ErrNotFound) {
		return Account{}, nil
	}
	if err != nil {
		return Account{}, err
	}
	out := Account{Login: row.AccountLogin, Connected: row.AllowSandbox, Version: fmt.Sprintf("%s:%d", row.ID, row.UpdatedAt.UnixNano())}
	if row.AccountLogin != "" && row.AccountEmail != "" {
		out.Name, out.Email = row.AccountLogin, row.AccountEmail
	}
	return out, nil
}

func (t *tokenHosts) Login(ctx context.Context, auth AuthContext, ref RepoRef) (Login, error) {
	row, err := t.saved(ctx, auth.ActingUserID, ref.Host)
	if errors.Is(err, db.ErrNotFound) {
		return Login{}, nil
	}
	if err != nil {
		return Login{}, err
	}
	out := Login{Kind: HostKind(row.HostKind)}
	if strings.TrimSpace(row.AccessToken) == "" || row.ExpiresAt != nil && time.Now().After(*row.ExpiresAt) {
		return out, nil
	}
	out.Username, out.Secret = GitUsernameFor(TokenKind(row.TokenKind), row.GitUsername), row.AccessToken
	out.Account, out.ForShared = row.AccountLogin, row.AllowSandbox
	return out, nil
}

// Detect: when probe is true and the host isn't saved as GitLab already, it is asked whether it is one.
func (t *tokenHosts) Detect(ctx context.Context, auth AuthContext, ref RepoRef, probe bool) (DetectResult, error) {
	res := DetectResult{Ref: ref}
	var savedTok string
	var savedKind TokenKind
	if row, err := t.saved(ctx, auth.ActingUserID, ref.Host); err == nil {
		if row.HostKind != "" {
			res.Ref.HostKind = HostKind(row.HostKind)
			res.Ref.APIBaseURL = APIBaseURLFor(ref.Host, res.Ref.HostKind)
		}
		if row.ExpiresAt == nil || !time.Now().UTC().After(*row.ExpiresAt) {
			res.HasToken, res.TokenHost, res.AccountLogin, res.CloudReady = true, row.Host, row.AccountLogin, true
			savedTok, savedKind = row.AccessToken, TokenKind(row.TokenKind)
		}
	}
	if res.Ref.HostKind == HostGitLab && res.Ref.Host == "gitlab.com" {
		// Public gitlab.com repos can run in cloud even before saving a token; private ones need a token.
		res.CloudReady = true
	}
	if !probe {
		return res, nil
	}
	// M2b: never send a plain/generic HTTPS Git token to GitLab's /api/v4/version endpoint.
	probeTok := ""
	if res.Ref.HostKind == HostGitLab {
		probeTok = savedTok
	}
	pr, err := t.gitlab.ProbeHost(ctx, ref.Host, probeTok, savedKind)
	switch {
	case errors.Is(err, ErrBlockedHost):
		return DetectResult{}, err
	case err == nil:
		res.Probe = &pr
		if pr.Detected {
			res.Ref.HostKind, res.Ref.APIBaseURL = pr.HostKind, pr.APIBaseURL
		}
	}
	return res, nil
}
