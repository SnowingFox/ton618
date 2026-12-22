package githubapp_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// personalFixture is one GitHub stub and one database that several servers can share, as they do
// during a hot reload.
type personalFixture struct {
	t     *testing.T
	ctx   context.Context
	store *db.DB
	gh    *githubstub.GitHub
	url   string
	pem   string
	ws    string
}

func newPersonalFixture(t *testing.T) *personalFixture {
	t.Helper()
	f := &personalFixture{t: t, ctx: context.Background(), store: openDB(t), ws: "pers-" + uuid.NewString()[:8]}
	if _, err := f.store.CreateWorkspace(f.ctx, protocol.Workspace{ID: f.ws, Slug: f.ws, Name: f.ws}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, f.ws) })
	k, pemText := newKey(t)
	f.gh, f.pem = githubstub.New(&k.PublicKey), pemText
	srv := httptest.NewServer(f.gh.Handler())
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

// server is one server process: its own memory, the shared database and GitHub.
func (f *personalFixture) server() *githubapp.Platform {
	return githubapp.New(githubapp.Options{DB: f.store, Secrets: mustBox(f.t), APIBaseURL: f.url, WebBaseURL: f.url, MultiTenant: true,
		App: &githubapp.StaticApp{AppID: 1, Slug: "stub-app", ClientID: f.gh.ClientID, ClientSecret: f.gh.ClientSecret, PrivateKeyPEM: f.pem}})
}

// connect creates a ton618 person and connects their GitHub account with a token of this lifetime.
func (f *personalFixture) connect(login string, id int64, ttl time.Duration) string {
	f.t.Helper()
	uid := login + "-" + f.ws
	if _, err := f.store.Pool().Exec(f.ctx, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, $4, 'member')`,
		uid, f.ws, uid+"@example.com", login); err != nil {
		f.t.Fatal(err)
	}
	f.gh.AddUser(login, id)
	access, refresh := f.gh.IssueUserToken(login, ttl)
	exp, rexp := time.Now().Add(ttl), time.Now().Add(180*24*time.Hour)
	if err := f.server().SaveUserToken(f.ctx, f.ws, uid, githubapp.GitHubUser{ID: id, Login: login},
		githubapp.UserToken{AccessToken: access, RefreshToken: refresh, ExpiresAt: &exp, RefreshExpiresAt: &rexp}); err != nil {
		f.t.Fatal(err)
	}
	return uid
}

// A refresh token works once. During a hot reload two server processes run side by side, and both
// may need the same person's token at the same moment: they must share one refresh, not spend the
// token twice and sign the person out.
func TestTwoServersShareOneTokenRefresh(t *testing.T) {
	f := newPersonalFixture(t)
	uid := f.connect("ada", 101, time.Minute) // inside the refresh margin
	f.gh.SetRepo(githubstub.Repo{FullName: "acme/api", Private: true, Access: map[string]githubstub.Perm{"ada": githubstub.Write}})
	f.gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization"})
	f.gh.HoldRefreshes(2, 500*time.Millisecond)

	servers := []*githubapp.Platform{f.server(), f.server()}
	values, errs := make([]string, len(servers)), make([]error, len(servers))
	var wg sync.WaitGroup
	for i, p := range servers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tok, _, err := p.UserAccessToken(f.ctx, f.ws, uid)
			values[i], errs[i] = tok.Value, err
		}()
	}
	wg.Wait()

	for i := range servers {
		if errs[i] != nil {
			t.Errorf("server %d: %v", i, errs[i])
		} else if st := f.gh.Allowed(values[i], "acme/api", githubstub.Write, "contents"); st != http.StatusOK {
			t.Errorf("server %d got a token GitHub answers with %d", i, st)
		}
	}
	if n := f.gh.Refreshes(); n != 1 {
		t.Errorf("refresh requests = %d, want 1", n)
	}
	conn, err := f.server().UserConnectionStatus(f.ctx, f.ws, uid)
	if err != nil || conn == nil || conn.Stale {
		t.Errorf("the person must stay connected: %+v %v", conn, err)
	}
}
