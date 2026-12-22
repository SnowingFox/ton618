package githubapp_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
)

// adasRepo is ada, connected, with write access to acme/api. ada-work is her other GitHub account.
func adasRepo(t *testing.T) (*personalFixture, string) {
	t.Helper()
	f := newPersonalFixture(t)
	f.gh.Kinder.RefreshOutlivesToken = true
	f.gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization"})
	f.gh.SetRepo(githubstub.Repo{FullName: "acme/api", Private: true, Access: map[string]githubstub.Perm{"ada": githubstub.Write, "ada-work": githubstub.Write}})
	return f, f.connect("ada", 101, time.Hour)
}

// intercept puts before in front of the fixture's GitHub. It returns true when it answered itself.
func (f *personalFixture) intercept(before func(http.ResponseWriter, *http.Request) bool) {
	f.t.Helper()
	next := f.gh.Handler()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !before(w, r) {
			next.ServeHTTP(w, r)
		}
	}))
	f.t.Cleanup(srv.Close)
	f.url = srv.URL
}

func (f *personalFixture) person(p *githubapp.Platform, uid string) *githubapp.Person {
	f.t.Helper()
	x, err := p.Person(f.ctx, f.ws, uid)
	if err != nil {
		f.t.Fatal(err)
	}
	return x
}

func (f *personalFixture) count(call string) int {
	n := 0
	for _, c := range f.gh.Calls() {
		if c == call {
			n++
		}
	}
	return n
}

// requests are the ways ton618 asks GitHub as a person, each more than once or in several steps.
var requests = map[string]func(context.Context, *githubapp.Person, *githubapp.Platform, string, string) error{
	"branches": func(ctx context.Context, x *githubapp.Person, _ *githubapp.Platform, _, _ string) error {
		def, list, err := x.Only("acme/api", false).RepoBranches(ctx)
		if err == nil && (def != "main" || len(list) != 2) {
			err = fmt.Errorf("got %s and %v", def, list)
		}
		return err
	},
	"repository picker": func(ctx context.Context, _ *githubapp.Person, p *githubapp.Platform, ws, uid string) error {
		rows, err := p.PersonalRepos(ctx, ws, uid, 0)
		if err == nil && len(rows) != 1 {
			err = fmt.Errorf("got %d repositories", len(rows))
		}
		return err
	},
	"installation counts": func(ctx context.Context, _ *githubapp.Person, p *githubapp.Platform, ws, uid string) error {
		rows, err := p.PersonalInstallations(ctx, ws, uid)
		if err == nil && (len(rows) != 1 || rows[0].RepositoryCount != 1) {
			err = fmt.Errorf("got %+v", rows)
		}
		return err
	},
	"token for git": func(ctx context.Context, x *githubapp.Person, _ *githubapp.Platform, _, _ string) error {
		_, err := x.Only("acme/api", true).Credential(ctx, "")
		return err
	},
	"pull request": func(ctx context.Context, x *githubapp.Person, _ *githubapp.Platform, _, _ string) error {
		_, err := x.Only("acme/api", true).CreatePull(ctx, githubapp.CreatePullInput{Head: "feat/x", Base: "main", Title: "x"})
		return err
	},
}

// GitHub may end a token between any two requests. Whatever ton618 is doing goes on, with one renewal.
func TestATokenMayEndBeforeAnyRequest(t *testing.T) {
	for name, do := range requests {
		// How many requests it takes, so that the token can end before each of them.
		f, uid := adasRepo(t)
		p := f.server()
		if err := do(f.ctx, f.person(p, uid), p, f.ws, uid); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		steps := len(f.gh.Calls())
		for at := range steps {
			t.Run(fmt.Sprintf("%s, before request %d", name, at+1), func(t *testing.T) {
				f, uid := adasRepo(t)
				var mu sync.Mutex
				seen, renewals := 0, 0
				f.intercept(func(_ http.ResponseWriter, r *http.Request) bool {
					mu.Lock()
					defer mu.Unlock()
					if r.URL.Path == "/login/oauth/access_token" {
						renewals++
						return false
					}
					if seen++; seen == at+1 {
						f.gh.LimitTokens(1) // a token of another server ends all of this one's
						_, _ = f.gh.IssueUserToken("ada", time.Hour)
						f.gh.LimitTokens(0)
					}
					return false
				})
				p := f.server()
				if err := do(f.ctx, f.person(p, uid), p, f.ws, uid); err != nil {
					t.Error(err)
				}
				if conn, err := p.UserConnectionStatus(f.ctx, f.ws, uid); err != nil || conn == nil || conn.Stale || renewals > 1 {
					t.Errorf("connection %+v %v, %d renewals", conn, err, renewals)
				}
			})
		}
	}
}

// Requests that were on their way when GitHub ended the token all go on, and share one new token.
func TestWaitingRequestsShareOneNewToken(t *testing.T) {
	const waiting = 6
	for name, userToo := range map[string]bool{"repository token": false, "user token too": true} {
		t.Run(name, func(t *testing.T) {
			f, uid := adasRepo(t)
			arrived, ended := make(chan struct{}, 10*waiting), make(chan struct{})
			f.intercept(func(_ http.ResponseWriter, r *http.Request) bool {
				if r.URL.Path == "/repos/acme/api/pulls" {
					arrived <- struct{}{}
					<-ended // the first ones all carry the old token
				}
				return false
			})
			p := f.server()
			x := f.person(p, uid).Only("acme/api", false)
			tok, err := x.Credential(f.ctx, "")
			if err != nil {
				t.Fatal(err)
			}
			parent, _, err := p.UserAccessToken(f.ctx, f.ws, uid)
			if err != nil {
				t.Fatal(err)
			}
			errs := make(chan error, waiting)
			for range waiting {
				go func() { _, err := x.RepoPulls(f.ctx, "open", 5); errs <- err }()
			}
			for range waiting {
				<-arrived
			}
			f.gh.End(tok.Value)
			renewals := 0
			if userToo {
				f.gh.End(parent.Value)
				renewals = 1
			}
			close(ended)
			for range waiting {
				if err := <-errs; err != nil {
					t.Error(err)
				}
			}
			if f.gh.Refreshes() != renewals || len(f.gh.ScopedRequests()) != 2 {
				t.Errorf("%d renewals (want %d) and %d repository tokens (want 2) for %d requests", f.gh.Refreshes(), renewals, len(f.gh.ScopedRequests()), waiting)
			}
		})
	}
}

// The account is fixed when the work starts. If the person connects another one meanwhile, the work
// stops, whatever it is and wherever it is: nothing is done as the new account under the old name.
func TestWorkStopsWhenTheAccountChanges(t *testing.T) {
	for name, do := range requests {
		f, uid := adasRepo(t)
		p := f.server()
		x := f.person(p, uid)
		if err := do(f.ctx, x, p, f.ws, uid); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		steps := len(f.gh.Calls())
		for at := range steps {
			t.Run(fmt.Sprintf("%s, before request %d", name, at+1), func(t *testing.T) {
				f, uid := adasRepo(t)
				var mu sync.Mutex
				seen, afterwards := 0, []string{}
				f.intercept(func(_ http.ResponseWriter, r *http.Request) bool {
					mu.Lock()
					defer mu.Unlock()
					if owner := f.gh.Owner(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")); owner == "ada-work" {
						afterwards = append(afterwards, r.Method+" "+r.URL.Path)
					}
					if seen++; seen == at+1 {
						f.gh.Revoke("ada")
						f.gh.AddUser("ada-work", 102)
						access, refresh := f.gh.IssueUserToken("ada-work", time.Hour)
						exp := time.Now().Add(time.Hour)
						if err := f.server().SaveUserToken(f.ctx, f.ws, uid, githubapp.GitHubUser{ID: 102, Login: "ada-work"},
							githubapp.UserToken{AccessToken: access, RefreshToken: refresh, ExpiresAt: &exp}); err != nil {
							t.Error(err)
						}
					}
					return false
				})
				p := f.server()
				x := f.person(p, uid)
				if err := do(f.ctx, x, p, f.ws, uid); !errors.Is(err, githubapp.ErrAccountChanged) {
					t.Errorf("err = %v, want ErrAccountChanged", err)
				}
				if len(afterwards) != 0 {
					t.Errorf("work of ada went on as ada-work: %v", afterwards)
				}
				if x.Account().Login != "ada" {
					t.Errorf("the work is now %s's", x.Account().Login)
				}
				// The next one starts as the new account, which stays connected.
				if err := do(f.ctx, f.person(p, uid), p, f.ws, uid); err != nil {
					t.Errorf("the new account: %v", err)
				}
			})
		}
	}
}

// The new account's own problem is never reported as the old one's.
func TestAChangedAccountIsSaidEvenWhenItsTokenIsDead(t *testing.T) {
	f, uid := adasRepo(t)
	p := f.server()
	x := f.person(p, uid)
	f.gh.AddUser("ada-work", 102)
	gone := time.Now().Add(-time.Minute)
	if err := p.SaveUserToken(f.ctx, f.ws, uid, githubapp.GitHubUser{ID: 102, Login: "ada-work"}, githubapp.UserToken{AccessToken: "ghu_gone", RefreshToken: "ghr_gone", ExpiresAt: &gone}); err != nil {
		t.Fatal(err)
	}
	if _, err := x.Only("acme/api", true).Credential(f.ctx, ""); !errors.Is(err, githubapp.ErrAccountChanged) {
		t.Errorf("err = %v, want ErrAccountChanged", err)
	}
}

// GitHub did nothing when it answers 401, so a change is sent once more. After anything else it may
// have made the change: it is never sent again, and the error says so.
func TestAChangeIsSentAgainOnlyAfterA401(t *testing.T) {
	writes := map[string]func(context.Context, *githubapp.Person) error{
		"POST /repos/acme/api/pulls": func(ctx context.Context, x *githubapp.Person) error {
			_, err := x.CreatePull(ctx, githubapp.CreatePullInput{Head: "feat/x", Base: "main", Title: "x"})
			return err
		},
		"PUT /repos/acme/api/pulls/1/merge": func(ctx context.Context, x *githubapp.Person) error {
			_, err := x.MergePull(ctx, 1, "squash")
			return err
		},
		"PATCH /repos/acme/api/pulls/1": func(ctx context.Context, x *githubapp.Person) error {
			_, err := x.UpdatePullBase(ctx, 1, "main")
			return err
		},
	}
	drop := func(w http.ResponseWriter) {
		if c, _, err := w.(http.Hijacker).Hijack(); err == nil {
			_ = c.Close()
		}
	}
	status := func(code int, body string) func(http.ResponseWriter) {
		return func(w http.ResponseWriter) { w.WriteHeader(code); _, _ = w.Write([]byte(body)) }
	}
	for name, c := range map[string]struct {
		answer func(http.ResponseWriter)
		sent   int
		is     error
	}{
		"401":             {status(401, `{"message":"Bad credentials"}`), 2, githubapp.ErrReauthorize},
		"500":             {status(500, ""), 1, githubapp.ErrOutcomeUnknown},
		"502":             {status(502, `{"message":"Server Error"}`), 1, githubapp.ErrOutcomeUnknown},
		"504":             {status(504, ""), 1, githubapp.ErrOutcomeUnknown},
		"lost connection": {drop, 1, githubapp.ErrOutcomeUnknown},
		"timeout":         {nil, 1, githubapp.ErrOutcomeUnknown},
		"403":             {status(403, `{"message":"Resource not accessible by integration"}`), 1, nil},
		"429":             {status(429, `{"message":"Too many requests"}`), 1, nil},
	} {
		for call, do := range writes {
			t.Run(name+" "+call, func(t *testing.T) {
				f, uid := adasRepo(t)
				var mu sync.Mutex
				sent := 0
				stop := make(chan struct{})
				f.intercept(func(w http.ResponseWriter, r *http.Request) bool {
					if r.Method+" "+r.URL.Path != call {
						return false
					}
					mu.Lock()
					sent++
					mu.Unlock()
					if c.answer == nil {
						<-stop
						return true
					}
					c.answer(w)
					return true
				})
				t.Cleanup(func() { close(stop) })
				x := f.person(f.server(), uid).Only("acme/api", true)
				if err := x.Ready(f.ctx); err != nil {
					t.Fatal(err)
				}
				ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
				if c.answer == nil {
					ctx, cancel = context.WithTimeout(f.ctx, 150*time.Millisecond)
				}
				defer cancel()
				err := do(ctx, x)
				if err == nil || (c.is != nil && !errors.Is(err, c.is)) || (c.is == nil && errors.Is(err, githubapp.ErrOutcomeUnknown)) {
					t.Errorf("err = %v, want %v", err, c.is)
				}
				mu.Lock()
				defer mu.Unlock()
				if sent != c.sent {
					t.Errorf("sent %d times, want %d", sent, c.sent)
				}
			})
		}
	}
}
