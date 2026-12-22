package turn

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// workflowHook answers like GitHub when a push contains a workflow file.
const workflowHook = `#!/bin/sh
while read -r old new ref; do
	if git ls-tree -r --name-only "$new" | grep -q '^\.github/workflows/'; then
		echo 'refusing to allow a GitHub App to create or update workflow ` + "`.github/workflows/check.yml` without `workflows`" + ` permission' >&2
		exit 1
	fi
done
`

// The checks for the real GitHub, against the stand-in with real repositories behind it.
func TestGitHubChecks(t *testing.T) {
	ctx := t.Context()
	store, err := db.Open(ctx, testdb.DSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	box, err := grants.NewSecretBox(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	gh := githubstub.New(&k.PublicKey)
	root := t.TempDir()
	execPath, err := exec.Command("git", "--exec-path").Output()
	if err != nil {
		t.Fatal(err)
	}
	backend := &cgi.Handler{Path: filepath.Join(strings.TrimSpace(string(execPath)), "git-http-backend"),
		Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=git"}}
	api := gh.Handler()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		repo, op, isGit := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), ".git/")
		if !isGit {
			api.ServeHTTP(w, r)
			return
		}
		need := githubstub.Read
		if op == "git-receive-pack" || r.URL.Query().Get("service") == "git-receive-pack" {
			need = githubstub.Write
		}
		_, value, _ := r.BasicAuth()
		st := gh.Allowed(value, repo, need, "contents")
		if value == "" && st != http.StatusOK {
			w.Header().Set("WWW-Authenticate", `Basic realm="GitHub"`)
			st = http.StatusUnauthorized
		}
		if st != http.StatusOK {
			w.WriteHeader(st)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	for _, name := range []string{"private-a", "private-both", "public"} {
		dir := filepath.Join(root, "checks", name+".git")
		if out, err := exec.Command("git", "init", "-q", "--bare", "-b", "main", dir).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if err := os.WriteFile(filepath.Join(dir, "hooks", "pre-receive"), []byte(workflowHook), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gh.SetRepo(githubstub.Repo{FullName: "checks/private-a", Private: true, Access: map[string]githubstub.Perm{"ada-gh": githubstub.Write}})
	gh.SetRepo(githubstub.Repo{FullName: "checks/private-both", Private: true, Access: map[string]githubstub.Perm{"ada-gh": githubstub.Write, "milo-gh": githubstub.Read}})
	gh.SetRepo(githubstub.Repo{FullName: "checks/public", Access: map[string]githubstub.Perm{"ada-gh": githubstub.Write}})
	gh.SetInstallations(githubstub.Installation{ID: 7, Account: "checks", AccountType: "Organization", Selection: "selected", Repos: []string{"checks/private-a", "checks/private-both"}})
	gh.SetInstallRequests(githubstub.InstallRequest{Account: "elsewhere", Requester: "milo-gh"})

	g := &gitHubChecks{t: t, store: store, web: srv.URL, org: "checks", gitEnv: map[string]string{"GIT_SSL_NO_VERIFY": "1"},
		platform: func() *githubapp.Platform {
			return githubapp.New(githubapp.Options{DB: store, Secrets: box, APIBaseURL: srv.URL, WebBaseURL: srv.URL, HTTPClient: srv.Client(), MultiTenant: true,
				App: &githubapp.StaticApp{AppID: 5, Slug: "ton618", ClientID: gh.ClientID, ClientSecret: gh.ClientSecret,
					PrivateKeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))}})
		}}
	connect := func(login string, id int64) string {
		t.Helper()
		u, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{Email: uuid.NewString() + "@example.com", Name: login,
			EmailVerified: true, Provider: "email", ProviderUserID: uuid.NewString()})
		if err != nil {
			t.Fatal(err)
		}
		if g.ws == "" {
			g.ws = ws.ID
		}
		gh.AddUser(login, id)
		access, refresh := gh.IssueUserToken(login, 8*time.Hour)
		exp := time.Now().Add(8 * time.Hour)
		if err := g.platform().SaveUserToken(ctx, g.ws, u.ID, githubapp.GitHubUser{ID: id, Login: login}, githubapp.UserToken{AccessToken: access, RefreshToken: refresh, ExpiresAt: &exp}); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	g.ada, g.milo = connect("ada-gh", 201), connect("milo-gh", 202)
	g.run()
	g.requested(ctx)
	gh.Revoke("milo-gh")
	g.revoked(ctx)
}
