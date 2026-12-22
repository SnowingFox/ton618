package target

import (
	"context"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// gitHTTPS serves a real repository over https and lets in only the given password ("" = public).
type gitHTTPS struct {
	url    string
	remote string
	mu     sync.Mutex
	seen   []string
}

func newGitHTTPS(t *testing.T, password string) *gitHTTPS {
	t.Helper()
	root := t.TempDir()
	g := &gitHTTPS{remote: filepath.Join(root, "acme", "api.git")}
	git(t, root, "init", "-q", "--bare", "-b", "main", g.remote)
	backend := filepath.Join(strings.TrimSpace(git(t, root, "--exec-path")), "git-http-backend")
	h := &cgi.Handler{Path: backend, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, pass, _ := r.BasicAuth()
		g.mu.Lock()
		g.seen = append(g.seen, pass)
		g.mu.Unlock()
		if password != "" && pass != password {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	g.url = srv.URL + "/acme/api.git"
	return g
}

func (g *gitHTTPS) commit(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main", ".")
	if _, err := os.Stat(filepath.Join(g.remote, "refs", "heads", "main")); err == nil {
		git(t, dir, "pull", "-q", g.remote, "main")
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", ".")
	git(t, dir, "-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", name)
	git(t, dir, "push", "-q", g.remote, "main")
	return strings.TrimSpace(git(t, dir, "rev-parse", "HEAD"))
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

// sharedComputer is a home whose own git login (a saved helper) reaches everything and leaves a
// trace whenever it is asked.
func sharedComputer(t *testing.T, ownerPassword string) (ExecutionTarget, string) {
	t.Helper()
	home := t.TempDir()
	asked := filepath.Join(home, "asked")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_SSL_NO_VERIFY", "1")
	helper := "!f() { echo \"$1\" >> '" + asked + "'; test \"$1\" = get && printf 'username=owner\\npassword=" + ownerPassword + "\\n'; }; f"
	git(t, home, "config", "--global", "credential.helper", helper)
	return NewLocalTarget(home, home, nil), asked
}

func TestPersonsTokenClonesAndFetchesOnASharedComputer(t *testing.T) {
	const token = "ghu_person_0123456789"
	g := newGitHTTPS(t, token)
	first := g.commit(t, "one")
	tgt, asked := sharedComputer(t, "the-computers-own-login")
	ctx := context.Background()
	dest := filepath.Join(t.TempDir(), "api")
	if _, err := CloneRepoWithProgress(ctx, tgt, CloneRequest{RepoURL: g.url, Dest: dest, Username: "x-access-token", Token: token, Isolated: true}, nil); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(git(t, dest, "rev-parse", "HEAD")); got != first {
		t.Fatalf("cloned %s, want %s", got, first)
	}
	second := g.commit(t, "two")
	cred := GitCredential{Token: token, Isolated: true}
	res, err := FetchWithCredential(ctx, tgt, dest, g.url, cred, 30*time.Second)
	if err != nil || res.ExitCode != 0 {
		t.Fatalf("fetch: %v %+v", err, res)
	}
	if got := strings.TrimSpace(git(t, dest, "rev-parse", "origin/main")); got != second {
		t.Errorf("origin/main = %s, want %s", got, second)
	}
	if _, err := os.Stat(asked); !os.IsNotExist(err) {
		t.Error("the computer's own login was asked, or was given the person's token to keep")
	}
	config, _ := os.ReadFile(filepath.Join(dest, ".git", "config"))
	fetchHead, _ := os.ReadFile(filepath.Join(dest, ".git", "FETCH_HEAD"))
	if strings.Contains(string(config)+string(fetchHead), token) || strings.Contains(string(config), "insteadOf") {
		t.Errorf("the checkout keeps the token or a rewrite:\n%s\n%s", config, fetchHead)
	}
}

// Without access the computer's own login must not answer, even though it could.
func TestSharedComputersLoginNeverStandsIn(t *testing.T) {
	const ownerLogin = "the-computers-own-login"
	g := newGitHTTPS(t, ownerLogin)
	g.commit(t, "one")
	tgt, asked := sharedComputer(t, ownerLogin)
	ctx := context.Background()
	for name, cred := range map[string]GitCredential{"no token": {Isolated: true}, "a token without access": {Token: "ghu_someone_else", Isolated: true}} {
		dest := filepath.Join(t.TempDir(), "api")
		if _, err := CloneRepoWithProgress(ctx, tgt, CloneRequest{RepoURL: g.url, Dest: dest, Token: cred.Token, Isolated: true}, nil); err == nil {
			t.Errorf("%s: cloned with the computer's login", name)
		}
	}
	if _, err := os.Stat(asked); !os.IsNotExist(err) {
		t.Error("the computer's own login was asked")
	}
	// On the person's own computer that login is theirs and keeps working.
	dest := filepath.Join(t.TempDir(), "api")
	if _, err := CloneRepoWithProgress(ctx, tgt, CloneRequest{RepoURL: g.url, Dest: dest}, nil); err != nil {
		t.Errorf("own computer: %v", err)
	}
}

func TestPublicRepositoryClonesWithoutAnyLogin(t *testing.T) {
	g := newGitHTTPS(t, "")
	g.commit(t, "one")
	tgt, asked := sharedComputer(t, "the-computers-own-login")
	// A rewrite that would send the address elsewhere on this computer.
	git(t, t.TempDir(), "config", "--global", "url.https://127.0.0.1:1/.insteadOf", strings.TrimSuffix(g.url, "acme/api.git"))
	dest := filepath.Join(t.TempDir(), "api")
	if _, err := CloneRepoWithProgress(context.Background(), tgt, CloneRequest{RepoURL: g.url, Dest: dest, Isolated: true}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(asked); !os.IsNotExist(err) {
		t.Error("the computer's own login was asked")
	}
	for _, p := range g.seen {
		if p != "" {
			t.Errorf("a login was sent for a public repository")
		}
	}
}
