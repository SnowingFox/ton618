package sandbox

import (
	"context"
	"errors"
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

	"github.com/SnowingFox/ton618/server/internal/node"
)

// A sandbox's git signs in through the agent: a real git and the real ton618-daemon, against a server
// that asks for a sign-in, set up by what the sandbox runs at every start. git asks for a token at
// every operation, so one that was replaced meanwhile is the one it uses.
func TestSandboxGitSignsInThroughTheAgent(t *testing.T) {
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	dir, err := os.MkdirTemp("/tmp", "ton-git-") // short: a unix socket's path is limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	bin := filepath.Join(dir, "bin")
	if out, err := exec.Command("go", "build", "-o", filepath.Join(bin, "ton618-daemon"), "../../cmd/ton618-daemon").CombinedOutput(); err != nil {
		t.Fatalf("build the daemon: %v\n%s", err, out)
	}

	env := []string{"PATH=" + filepath.Dir(git) + ":/usr/bin:/bin", "HOME=" + dir, "GIT_CONFIG_SYSTEM=" + filepath.Join(dir, "system"), "GIT_TERMINAL_PROMPT=0",
		"GIT_SSL_NO_VERIFY=1", "TON618_DAEMON_SOCK=" + filepath.Join(dir, "d.sock"), "TON618_THREAD_ID=th-1",
		"GIT_AUTHOR_NAME=ada", "GIT_AUTHOR_EMAIL=ada@example.com", "GIT_COMMITTER_NAME=ada", "GIT_COMMITTER_EMAIL=ada@example.com"}
	run := func(cwd, script string, extra ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, "sh", "-c", script)
		cmd.WaitDelay = time.Second
		cmd.Env, cmd.Dir = append(append([]string{}, env...), extra...), cwd
		out, err := cmd.CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	must := func(cwd, script string, extra ...string) string {
		t.Helper()
		out, err := run(cwd, script, extra...)
		if err != nil {
			t.Fatalf("%s: %v\n%s", script, err, out)
		}
		return out
	}

	// Apple's git always has the keychain as a helper. An empty one, before the sandbox's own, drops it:
	// a test must never ask this computer's keychain.
	if err := os.WriteFile(filepath.Join(dir, "no-keychain"), []byte("[credential]\n\thelper =\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "system"), []byte("[include]\n\tpath = "+filepath.Join(dir, "no-keychain")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// The server: a real repository, for whoever signs in with the current token.
	root := filepath.Join(dir, "repos")
	remote := filepath.Join(root, "acme", "api.git")
	must(dir, "git init -q --bare -b main "+remote+" && git -C "+remote+" config http.receivepack true")
	backend := &cgi.Handler{Path: filepath.Join(must(dir, "git --exec-path"), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	var mu sync.Mutex
	current, refuse := "token-1", ""
	var asked []node.CredentialRequestPayload
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, _ := r.BasicAuth()
		mu.Lock()
		ok := user == "x-access-token" && pass == current
		mu.Unlock()
		if !ok {
			w.Header().Set("WWW-Authenticate", `Basic realm="git"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	url := srv.URL + "/acme/api.git"

	// The agent, which asks ton618's server in a sandbox.
	ctx, stop := context.WithCancel(context.Background())
	served := make(chan struct{})
	go func() {
		defer close(served)
		_ = node.ServeDaemonSocketHandlers(ctx, filepath.Join(dir, "d.sock"), node.DaemonSocketHandlers{
			Credential: func(_ context.Context, req node.CredentialRequestPayload) (node.CredentialResultPayload, error) {
				mu.Lock()
				defer mu.Unlock()
				asked = append(asked, req)
				if refuse != "" {
					return node.CredentialResultPayload{}, errors.New(refuse)
				}
				return node.CredentialResultPayload{Username: "x-access-token", Password: current}, nil
			},
		})
	}()
	t.Cleanup(func() { stop(); <-served })
	for i := 0; ; i++ {
		if _, err := os.Stat(filepath.Join(dir, "d.sock")); err == nil {
			break
		} else if i == 100 {
			t.Fatal("the agent's socket never appeared")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// A sandbox from before has the value git can't run. The setup repairs it at the next start.
	must(dir, `git config --system credential.helper "ton618-daemon credential"`)
	out, err := run(dir, "git ls-remote "+url, "PATH="+bin+":/usr/bin:/bin")
	mu.Lock()
	before := len(asked)
	mu.Unlock()
	if err == nil || before != 0 {
		t.Fatalf("the old value works, so this test shows nothing: %s", out)
	}
	for range 2 {
		must(dir, "set -eu\n"+gitCredentialSetup, "PATH="+bin+":"+filepath.Dir(git)+":/usr/bin:/bin")
	}
	if !strings.Contains(prepareScript("", ""), gitCredentialSetup) {
		t.Error("the sandbox's setup script leaves it out")
	}

	// Without the daemon on PATH, as in a turn with a PATH of its own.
	work := filepath.Join(dir, "work")
	must(dir, "git clone -q "+url+" work && git clone -q "+url+" other")
	must(work, "git checkout -q -B main && echo 1 > a && git add a && git commit -qm one && git push -q origin main")
	mu.Lock()
	current = "token-2"
	mu.Unlock()
	must(filepath.Join(dir, "other"), "git fetch -q origin && git checkout -q -B main origin/main && echo 2 > b && git add b && git commit -qm two && git push -q origin main")
	if head := must(dir, "git -C "+remote+" log --format=%s main"); head != "two\none" {
		t.Errorf("the server has %q", head)
	}
	mu.Lock()
	for _, a := range asked {
		if a.Protocol != "https" || a.Path != "acme/api.git" || a.ThreadID != "th-1" {
			t.Errorf("the agent was asked %+v", a)
		}
	}
	if len(asked) < 4 {
		t.Errorf("git asked %d times for two clones, a fetch and two pushes", len(asked))
	}
	refuse = "Ada has to connect GitHub to use acme/api"
	mu.Unlock()
	if out, err := run(work, "git fetch origin"); err == nil || !strings.Contains(out, refuse) {
		t.Errorf("a refusal must reach the person: %v, %q", err, out)
	}
	if out := must(dir, "cat system work/.git/config other/.git/config"); strings.Contains(out, "token-") {
		t.Error("a token was written to disk")
	}
}
