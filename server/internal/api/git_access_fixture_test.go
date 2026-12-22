package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// gitPeople is one workspace whose members differ in what they reach (TON-371): ada pushes to
// acme/api, bob only reads it, eve is connected without access, and dan never connected. On
// gitlab.example.com ada and eve have saved tokens; only ada's reaches team/app.
type gitPeople struct {
	t       *testing.T
	ctx     context.Context
	store   *db.DB
	gh      *githubstub.GitHub
	sink    *isoTelemetrySink
	srv     *Server
	router  http.Handler
	authSvc *auth.Service
	coord   *turn.Coordinator
	ws      string
	ada     string
	bob     string
	eve     string
	dan     string
}

const (
	adaGitLabToken = "glpat-ada-0123456789"
	eveGitLabToken = "glpat-eve-0123456789"
)

func newGitPeople(t *testing.T) *gitPeople {
	t.Helper()
	store := openAPITestDB(t)
	sfx := uuid.NewString()[:8]
	f := &gitPeople{t: t, ctx: context.Background(), store: store, sink: &isoTelemetrySink{}, ws: "gp-" + sfx,
		ada: "ada-" + sfx, bob: "bob-" + sfx, eve: "eve-" + sfx, dan: "dan-" + sfx}
	mustExecAPI(t, store, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $1, $1)`, f.ws)
	people := map[string]string{f.ada: "Ada", f.bob: "Bob", f.eve: "Eve", f.dan: "Dan"}
	ids := make([]string, 0, len(people))
	for id, name := range people {
		ids = append(ids, id)
		role := "member"
		if id == f.ada {
			role = "owner"
		}
		mustExecAPI(t, store, `INSERT INTO users (id, workspace_id, email, name, role) VALUES ($1, $2, $3, $4, $5)`, id, f.ws, id+"@example.com", name, role)
		if err := store.AddWorkspaceMember(f.ctx, f.ws, id, role); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, ids)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, f.ws)
	})

	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemText := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))
	f.gh = githubstub.New(&k.PublicKey)
	ghSrv := httptest.NewServer(f.gh.Handler())
	t.Cleanup(ghSrv.Close)
	box, err := grants.NewSecretBox(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	store.SetSecretSealer(box)
	platform := githubapp.New(githubapp.Options{DB: store, Secrets: box, APIBaseURL: ghSrv.URL, WebBaseURL: ghSrv.URL, Telemetry: f.sink, MultiTenant: true,
		App: &githubapp.StaticApp{AppID: 5, Slug: "ton618", ClientID: f.gh.ClientID, ClientSecret: f.gh.ClientSecret, PrivateKeyPEM: pemText}})

	cfg := config.Load()
	cfg.AuthMode, cfg.PublicURL, cfg.AllowedOrigins = "jwt", "", ""
	f.authSvc = auth.NewService(store, kv.NewMemory(), cfg, auth.Options{})
	f.coord = turn.NewCoordinator(store, node.NewNodeHub(f.ws, nil), harness.NewRegistry(nil), nil, nil)
	f.srv = NewServer(Dependencies{Config: cfg, DB: store, Auth: f.authSvc, KV: kv.NewMemory(), GitHub: platform, Coordinator: f.coord, Telemetry: f.sink})
	f.router = f.srv.Router()

	gl := httptest.NewServer(http.HandlerFunc(gitLabStub))
	t.Cleanup(gl.Close)
	f.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{GitHub: platform, Store: store,
		Policy: githost.DialPolicy{AllowAllForTests: true}, GitLabBaseURLOverride: func(string) string { return gl.URL }}))

	for login, p := range map[string]struct {
		user string
		id   int64
	}{"ada-gh": {f.ada, 201}, "bob-gh": {f.bob, 202}, "eve-gh": {f.eve, 203}} {
		f.gh.AddUser(login, p.id)
		access, refresh := f.gh.IssueUserToken(login, 8*time.Hour)
		exp := time.Now().Add(8 * time.Hour)
		if err := platform.SaveUserToken(f.ctx, f.ws, p.user, githubapp.GitHubUser{ID: p.id, Login: login},
			githubapp.UserToken{AccessToken: access, RefreshToken: refresh, ExpiresAt: &exp}); err != nil {
			t.Fatal(err)
		}
	}
	f.gh.SetRepo(githubstub.Repo{FullName: "acme/api", Private: true, Access: map[string]githubstub.Perm{"ada-gh": githubstub.Write, "bob-gh": githubstub.Read}})
	f.gh.SetRepo(githubstub.Repo{FullName: "open/tool"})
	f.gh.SetInstallations(githubstub.Installation{ID: 7, Account: "acme", AccountType: "Organization"})
	for user, tok := range map[string]string{f.ada: adaGitLabToken, f.eve: eveGitLabToken} {
		if _, err := store.SaveUserGitHostToken(f.ctx, db.GitHostTokenRow{UserID: user, Host: "gitlab.example.com", HostKind: "gitlab",
			TokenKind: "pat", AccessToken: tok}); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// gitLabStub is gitlab.example.com: team/app is private and only ada's token reaches it;
// team/open is public.
func gitLabStub(w http.ResponseWriter, r *http.Request) {
	tok := r.Header.Get("PRIVATE-TOKEN")
	if _, pass, ok := r.BasicAuth(); ok {
		tok = pass
	}
	switch {
	case strings.Contains(r.URL.Path, "team/open"), tok == adaGitLabToken:
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusUnauthorized)
	}
}

// noAppToken fails the test when an App installation token was minted at any point.
func (f *gitPeople) noAppToken() {
	f.t.Helper()
	for _, c := range f.gh.Calls() {
		if strings.HasSuffix(c, "/access_tokens") {
			f.t.Errorf("an App installation token stood in for a person: %s", c)
		}
	}
}
