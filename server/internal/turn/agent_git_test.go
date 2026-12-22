package turn

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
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

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/githubapp/githubstub"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/testdb"
)

// An agent's git on a shared computer, with real repositories behind the GitHub stand-in: it works as
// its person, what GitHub refuses is understood, and a token GitHub ended costs one failed command.
func TestAgentsGitWorksWithItsPersonsTokens(t *testing.T) {
	g := newGitHubByHTTPS(t)
	refused := func(err error) error { return pushRefusal(cloudsync.PushResult{}, err) }

	w, err := g.clone("private", g.ada)
	if err != nil {
		t.Fatal(err)
	}
	w.commit("main", "README.md")
	if err := w.push("main", nil); err != nil {
		t.Fatal(err)
	}
	if author, err := w.git("log", "-1", "--format=%an <%ae>"); author != "ada-gh <201+ada-gh@users.noreply.github.com>" {
		t.Errorf("the commit is by %q (%v)", author, err)
	}
	w.commit("feat/x", "x.txt")
	if err := w.push("feat/x", g.gh.End); !signInRefusedRe.MatchString(fmt.Sprint(err)) || !gitTokenRefused(err) {
		t.Errorf("GitHub ended the token in between: %v", err)
	}
	if err := w.push("feat/x", nil); err != nil {
		t.Errorf("the same command once more: %v", err)
	}
	w.commit("feat/ci", ".github/workflows/check.yml")
	if err := refused(w.push("feat/ci", nil)); !errors.Is(err, sandbox.ErrNotPushed) || !strings.Contains(err.Error(), "workflow files") {
		t.Errorf("a workflow change: %v", err)
	}

	if w, err = g.clone("shared", g.milo); err != nil {
		t.Fatal(err)
	}
	w.commit("main", "milo.txt")
	if err := refused(w.push("main", nil)); !errors.Is(err, sandbox.ErrNotPushed) || !strings.Contains(err.Error(), "can't push to this repository") {
		t.Errorf("milo may only read: %v", err)
	}
	if _, err := g.clone("private", g.milo); !errors.Is(err, githubapp.ErrRepoUnreachable) {
		t.Errorf("milo has no access: %v", err)
	}
}

// gitHubByHTTPS is the stand-in with real repositories: private and shared (the App is installed for
// both). ada may write to both, milo may read shared.
type gitHubByHTTPS struct {
	t         *testing.T
	gh        *githubstub.GitHub
	app       *githubapp.Platform
	url, ws   string
	ada, milo string
}

// workflowHook answers like GitHub when a push contains a workflow file.
const workflowHook = `#!/bin/sh
while read -r old new ref; do
	if git ls-tree -r --name-only "$new" | grep -q '^\.github/workflows/'; then
		echo 'refusing to allow a GitHub App to create or update workflow ` + "`.github/workflows/check.yml` without `workflows`" + ` permission' >&2
		exit 1
	fi
done
`

func newGitHubByHTTPS(t *testing.T) *gitHubByHTTPS {
	t.Helper()
	g := &gitHubByHTTPS{t: t}
	ctx := t.Context()
	store, err := db.Open(ctx, testdb.DSN(g.t))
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
	for _, name := range []string{"private", "shared"} {
		dir := filepath.Join(root, "checks", name+".git")
		if out, err := exec.Command("git", "init", "-q", "--bare", "-b", "main", dir).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		if err := os.WriteFile(filepath.Join(dir, "hooks", "pre-receive"), []byte(workflowHook), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	gh.SetRepo(githubstub.Repo{FullName: "checks/private", Private: true, Access: map[string]githubstub.Perm{"ada-gh": githubstub.Write}})
	gh.SetRepo(githubstub.Repo{FullName: "checks/shared", Private: true, Access: map[string]githubstub.Perm{"ada-gh": githubstub.Write, "milo-gh": githubstub.Read}})
	gh.SetInstallations(githubstub.Installation{ID: 7, Account: "checks", AccountType: "Organization", Selection: "selected", Repos: []string{"checks/private", "checks/shared"}})
	g.gh, g.url = gh, srv.URL+"/checks"
	g.app = githubapp.New(githubapp.Options{DB: store, Secrets: box, APIBaseURL: srv.URL, WebBaseURL: srv.URL, HTTPClient: srv.Client(), MultiTenant: true,
		App: &githubapp.StaticApp{AppID: 5, Slug: "ton618", ClientID: gh.ClientID, ClientSecret: gh.ClientSecret,
			PrivateKeyPEM: string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(k)}))}})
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
		if err := g.app.SaveUserToken(ctx, g.ws, u.ID, githubapp.GitHubUser{ID: id, Login: login}, githubapp.UserToken{AccessToken: access, RefreshToken: refresh, ExpiresAt: &exp}); err != nil {
			t.Fatal(err)
		}
		return u.ID
	}
	g.ada, g.milo = connect("ada-gh", 201), connect("milo-gh", 202)
	return g
}

func (g *gitHubByHTTPS) credential(person, repo string, write bool) (githubapp.GitHubUser, githubapp.Token, error) {
	who, err := g.app.Person(g.t.Context(), g.ws, person)
	if err != nil {
		return githubapp.GitHubUser{}, githubapp.Token{}, err
	}
	t, err := who.Only(repo, write).Credential(g.t.Context(), "")
	return who.Account(), t, err
}

type workCopy struct {
	g                 *gitHubByHTTPS
	tgt               *target.LocalTarget
	dir, repo, person string
	env               map[string]string
	token             string
}

// clone clones repo the way ton618 does on a shared computer. The copy's git runs the way an agent's
// does there: with gitEnv, and a `ton` that hands out the person's token.
func (g *gitHubByHTTPS) clone(repo, person string) (*workCopy, error) {
	g.t.Helper()
	who, token, err := g.credential(person, "checks/"+repo, false)
	if err != nil {
		return nil, err
	}
	home := g.t.TempDir()
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		g.t.Fatal(err)
	}
	ton := "#!/bin/sh\n[ \"$1 $2\" = 'git-credential get' ] || exit 0\ncat >/dev/null\nprintf 'username=x-access-token\\npassword=%s\\n' \"$CHECK_TOKEN\"\n"
	if err := os.WriteFile(filepath.Join(bin, "ton"), []byte(ton), 0o755); err != nil {
		g.t.Fatal(err)
	}
	base := map[string]string{"HOME": home, "GIT_CONFIG_NOSYSTEM": "1", "PATH": bin + ":" + os.Getenv("PATH"), "GIT_SSL_NO_VERIFY": "1"}
	w := &workCopy{g: g, tgt: target.NewLocalTarget(home, filepath.Join(home, "worktrees"), base), repo: "checks/" + repo, person: person,
		env: gitEnv(PushIdentity{Computer: GitSharedComputer, RepoURL: g.url + "/" + repo + ".git", AuthorName: who.Login, AuthorEmail: githubapp.NoReplyEmail(who.ID, who.Login)}, "")}
	w.dir, err = target.CloneRepoWithProgress(g.t.Context(), w.tgt, target.CloneRequest{RepoURL: g.url + "/" + repo + ".git", Dest: filepath.Join(home, "work"),
		Token: token.Value, Isolated: true, Timeout: time.Minute}, nil)
	return w, err
}

func (w *workCopy) git(args ...string) (string, error) {
	env := map[string]string{"CHECK_TOKEN": w.token}
	for k, v := range w.env {
		env[k] = v
	}
	res, err := w.tgt.ExecOnce(w.g.t.Context(), target.ExecRequest{Command: "git", Args: args, Cwd: w.dir, Env: env, Timeout: time.Minute})
	if err == nil && res.ExitCode != 0 {
		err = fmt.Errorf("git %s: %s", args[0], res.Stderr)
	}
	if res == nil {
		return "", err
	}
	return strings.TrimSpace(res.Stdout), err
}

func (w *workCopy) commit(branch, file string) {
	w.g.t.Helper()
	path := filepath.Join(w.dir, file)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		w.g.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("on: workflow_dispatch\njobs: {}\n"), 0o600); err != nil {
		w.g.t.Fatal(err)
	}
	for _, args := range [][]string{{"checkout", "-q", "-B", branch}, {"add", "."}, {"commit", "-q", "-m", "Add " + file}} {
		if _, err := w.git(args...); err != nil {
			w.g.t.Fatal(err)
		}
	}
}

// push asks for a token the way git does before every command, runs between before git uses it, and
// pushes. It returns git's answer.
func (w *workCopy) push(branch string, between func(token string)) error {
	w.g.t.Helper()
	_, tok, err := w.g.credential(w.person, w.repo, true)
	if err != nil {
		w.g.t.Fatal(err)
	}
	if w.token = tok.Value; between != nil {
		between(tok.Value)
	}
	_, err = w.git("push", "-q", "origin", branch)
	return err
}
