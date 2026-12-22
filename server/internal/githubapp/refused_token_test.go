package githubapp_test

import (
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
)

// GitHub documents that it ends a person's older tokens beyond ten, and that a refresh ends the old
// user token. It doesn't say whether tokens limited to one repository count, or survive the refresh.
// Every token ton618 hands out has to work either way, and the person has to stay connected.
func TestHandedOutTokensWorkWhateverGitHubEnds(t *testing.T) {
	for name, kinder := range map[string]githubstub.Kinder{
		"a refresh ends them": {},
		"a refresh doesn't":   {ScopedOutliveRefresh: true, RefreshOutlivesToken: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPersonalFixture(t)
			f.gh.Kinder = kinder
			f.gh.LimitTokens(10)
			f.gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization"})
			const repos = 14
			for i := range repos {
				f.gh.SetRepo(githubstub.Repo{FullName: fmt.Sprintf("acme/r%d", i), Private: true, Access: map[string]githubstub.Perm{"ada": githubstub.Write}})
			}
			uid := f.connect("ada", 101, time.Hour)
			p := f.server()
			for round := range 3 {
				if round == 1 {
					f.expire(uid)
				}
				for i := range repos {
					repo := fmt.Sprintf("acme/r%d", i)
					tok, who, err := p.ScopedUserToken(f.ctx, f.ws, uid, repo, true)
					if err != nil {
						t.Fatalf("round %d, %s: %v", round, repo, err)
					}
					if st := f.gh.Allowed(tok.Value, repo, githubstub.Write, "contents"); st != http.StatusOK || f.gh.Owner(tok.Value) != "ada" || who.Login != "ada" {
						t.Fatalf("round %d, %s: GitHub answers %d to a token of %q", round, repo, st, f.gh.Owner(tok.Value))
					}
				}
			}
			if conn, err := p.UserConnectionStatus(f.ctx, f.ws, uid); err != nil || conn == nil || conn.Stale {
				t.Errorf("the person must stay connected: %+v %v", conn, err)
			}
		})
	}
}

// A working token is used again, so that ton618 isn't what reaches the limit.
func TestAWorkingTokenIsUsedAgain(t *testing.T) {
	f := newPersonalFixture(t)
	f.gh.SetRepo(githubstub.Repo{FullName: "acme/api", Private: true, Access: map[string]githubstub.Perm{"ada": githubstub.Write}})
	f.gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization"})
	uid := f.connect("ada", 101, time.Hour)
	p := f.server()
	first, _, err := p.ScopedUserToken(f.ctx, f.ws, uid, "acme/api", true)
	if err != nil {
		t.Fatal(err)
	}
	again, _, err := p.ScopedUserToken(f.ctx, f.ws, uid, "acme/api", true)
	if err != nil || again.Value != first.Value || len(f.gh.ScopedRequests()) != 1 {
		t.Errorf("a second request made another token (%d requests, %v)", len(f.gh.ScopedRequests()), err)
	}
	f.gh.End(first.Value)
	fresh, _, err := p.ScopedUserToken(f.ctx, f.ws, uid, "acme/api", true)
	if err != nil || fresh.Value == first.Value || f.gh.Allowed(fresh.Value, "acme/api", githubstub.Write, "contents") != http.StatusOK {
		t.Errorf("a token GitHub ended was handed out again: %v", err)
	}
}

// Someone who connects another account never gets a token of the one before, also from a server that
// remembers it (two run side by side during a deploy).
func TestATokenBelongsToTheConnectedAccount(t *testing.T) {
	f := newPersonalFixture(t)
	f.gh.SetRepo(githubstub.Repo{FullName: "acme/api", Private: true, Access: map[string]githubstub.Perm{"ada": githubstub.Write, "ada-work": githubstub.Write}})
	f.gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization"})
	uid := f.connect("ada", 101, time.Hour)
	remembers := f.server()
	if _, _, err := remembers.ScopedUserToken(f.ctx, f.ws, uid, "acme/api", true); err != nil {
		t.Fatal(err)
	}
	f.gh.AddUser("ada-work", 102)
	access, refresh := f.gh.IssueUserToken("ada-work", time.Hour)
	exp := time.Now().Add(time.Hour)
	if err := f.server().SaveUserToken(f.ctx, f.ws, uid, githubapp.GitHubUser{ID: 102, Login: "ada-work"}, githubapp.UserToken{AccessToken: access, RefreshToken: refresh, ExpiresAt: &exp}); err != nil {
		t.Fatal(err)
	}
	tok, who, err := remembers.ScopedUserToken(f.ctx, f.ws, uid, "acme/api", true)
	if err != nil || who.Login != "ada-work" || f.gh.Owner(tok.Value) != "ada-work" {
		t.Errorf("got a token of %q as %q: %v", f.gh.Owner(tok.Value), who.Login, err)
	}
}

// When GitHub ended the person's own token, it is renewed. Only when GitHub refuses that too do they
// have to connect again.
func TestAnEndedUserTokenIsRenewedOnce(t *testing.T) {
	ask := map[string]func(*personalFixture, *githubapp.Platform, string) error{
		"token": func(f *personalFixture, p *githubapp.Platform, uid string) error {
			_, _, err := p.ScopedUserToken(f.ctx, f.ws, uid, "acme/api", true)
			return err
		},
		"access": func(f *personalFixture, p *githubapp.Platform, uid string) error {
			a, err := p.CheckRepoAccess(f.ctx, f.ws, uid, "acme/api")
			if err == nil && a.State == githubapp.AccessReconnect {
				err = githubapp.ErrReauthorize
			}
			return err
		},
		"installations": func(f *personalFixture, p *githubapp.Platform, uid string) error {
			_, err := p.PersonalInstallations(f.ctx, f.ws, uid)
			return err
		},
		"repositories": func(f *personalFixture, p *githubapp.Platform, uid string) error {
			_, err := p.PersonalRepos(f.ctx, f.ws, uid, 0)
			return err
		},
	}
	for name, do := range ask {
		for _, renews := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, renews %v", name, renews), func(t *testing.T) {
				f := newPersonalFixture(t)
				f.gh.Kinder.RefreshOutlivesToken = renews
				f.gh.SetRepo(githubstub.Repo{FullName: "acme/api", Private: true, Access: map[string]githubstub.Perm{"ada": githubstub.Write}})
				f.gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization"})
				uid := f.connect("ada", 101, time.Hour)
				p := f.server()
				tok, _, err := p.UserAccessToken(f.ctx, f.ws, uid)
				if err != nil {
					t.Fatal(err)
				}
				f.gh.End(tok.Value)
				err = do(f, p, uid)
				conn, cerr := p.UserConnectionStatus(f.ctx, f.ws, uid)
				if cerr != nil || conn == nil {
					t.Fatal(cerr)
				}
				if renews && (err != nil || conn.Stale) {
					t.Errorf("a renewable connection ended: %v, stale %v", err, conn.Stale)
				}
				if !renews && (!errors.Is(err, githubapp.ErrReauthorize) || !conn.Stale) {
					t.Errorf("want a clear reconnect: %v, stale %v", err, conn.Stale)
				}
			})
		}
	}
}

// A limit on requests, or an App secret GitHub refuses, says nothing about the person.
func TestALimitIsNotMissingAccess(t *testing.T) {
	for name, answer := range map[string]struct {
		status int
		body   string
	}{
		"primary limit":   {http.StatusForbidden, `{"message":"API rate limit exceeded for user ID 101."}`},
		"secondary limit": {http.StatusForbidden, `{"message":"You have exceeded a secondary rate limit. Please wait a few minutes before you try again."}`},
		"429":             {http.StatusTooManyRequests, `{"message":"Too many requests"}`},
		"App secret":      {http.StatusUnauthorized, `{"message":"Bad credentials"}`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newPersonalFixture(t)
			f.gh.SetRepo(githubstub.Repo{FullName: "acme/api", Private: true, Access: map[string]githubstub.Perm{"ada": githubstub.Write}})
			f.gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization"})
			uid := f.connect("ada", 101, time.Hour)
			f.gh.Answer("POST /applications/"+f.gh.ClientID+"/token/scoped", answer.status, answer.body)
			p := f.server()
			_, _, err := p.ScopedUserToken(f.ctx, f.ws, uid, "acme/api", true)
			if err == nil || errors.Is(err, githubapp.ErrRepoUnreachable) || errors.Is(err, githubapp.ErrReauthorize) {
				t.Errorf("reported as the person's problem: %v", err)
			}
			if conn, err := p.UserConnectionStatus(f.ctx, f.ws, uid); err != nil || conn == nil || conn.Stale || f.gh.Refreshes() != 0 {
				t.Errorf("the connection changed: %+v %v, %d refreshes", conn, err, f.gh.Refreshes())
			}
		})
	}
}

// expire makes the stored user token look expired, so that the next use refreshes it.
func (f *personalFixture) expire(uid string) {
	f.t.Helper()
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE user_github_tokens SET expires_at = NOW() - INTERVAL '1 minute' WHERE user_id = $1`, uid); err != nil {
		f.t.Fatal(err)
	}
}
