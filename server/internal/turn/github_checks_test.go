package turn

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githubapp"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// gitHubChecks are the things personal Git access (TON-371) relies on and GitHub doesn't document.
// They run against the stand-in on every test run, and against the real GitHub with
// scripts/github-live-check.sh.
//
// Ada owns the organization. Milo has read access to private-both only.
// The App is installed for private-a and private-both, and not for public.
type gitHubChecks struct {
	t     *testing.T
	store *db.DB
	// platform returns a new client, which has cached no token yet.
	platform  func() *githubapp.Platform
	web, org  string
	ws        string // a workspace both are in
	ada, milo string // user ids
	gitEnv    map[string]string
}

// anyTokenRe is wider than what transcripts are scrubbed with: a report must not show a new format.
var anyTokenRe = regexp.MustCompile(`\b(gh[a-z]|github_pat)_\S+`)

// why is an error's text without anything that looks like a token.
func why(err error) string {
	if err == nil {
		return "it worked"
	}
	s := strings.Join(strings.Fields(anyTokenRe.ReplaceAllString(err.Error(), "<token>")), " ")
	return s[:min(len(s), 300)]
}

func (g *gitHubChecks) check(ok bool, what, otherwise string) {
	g.t.Helper()
	if ok {
		g.t.Logf("CHECK yes  %s", what)
		return
	}
	g.t.Errorf("CHECK NO   %s (%s)", what, otherwise)
}

func (g *gitHubChecks) url(repo string) string { return g.web + "/" + g.org + "/" + repo + ".git" }

func (g *gitHubChecks) token(p *githubapp.Platform, user, repo string, write bool) (string, githubapp.GitHubUser, error) {
	tok, who, err := p.ScopedUserToken(g.t.Context(), g.ws, user, g.org+"/"+repo, write)
	return tok.Value, who, err
}

// workCopy is a clone the way ton618 makes one on a shared computer, and its git the way an agent's
// turn runs there: gitEnv, with a `ton` that hands out token.
type workCopy struct {
	g     *gitHubChecks
	tgt   *target.LocalTarget
	dir   string
	env   map[string]string
	token string
}

func (g *gitHubChecks) clone(repo, token string, who githubapp.GitHubUser) (*workCopy, error) {
	g.t.Helper()
	home := g.t.TempDir()
	bin := filepath.Join(home, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		g.t.Fatal(err)
	}
	ton := "#!/bin/sh\n[ \"$1 $2\" = 'git-credential get' ] || exit 0\ncat >/dev/null\nprintf 'username=x-access-token\\npassword=%s\\n' \"$CHECK_TOKEN\"\n"
	if err := os.WriteFile(filepath.Join(bin, "ton"), []byte(ton), 0o755); err != nil {
		g.t.Fatal(err)
	}
	base := map[string]string{"HOME": home, "GIT_CONFIG_NOSYSTEM": "1", "PATH": bin + ":" + os.Getenv("PATH")}
	for k, v := range g.gitEnv {
		base[k] = v
	}
	w := &workCopy{g: g, tgt: target.NewLocalTarget(home, filepath.Join(home, "worktrees"), base), token: token,
		env: gitEnv(PushIdentity{Computer: GitSharedComputer, RepoURL: g.url(repo), AuthorName: who.Login, AuthorEmail: githubapp.NoReplyEmail(who.ID, who.Login)}, "")}
	var err error
	w.dir, err = target.CloneRepoWithProgress(g.t.Context(), w.tgt, target.CloneRequest{RepoURL: g.url(repo), Dest: filepath.Join(home, repo),
		Token: token, Isolated: true, Timeout: time.Minute}, nil)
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

// commit adds file on branch.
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
			w.g.t.Fatal(why(err))
		}
	}
}

func (w *workCopy) push(branch string) error {
	_, err := w.git("push", "-q", "origin", branch)
	return err
}

func refusal(err error) error { return pushRefusal(cloudsync.PushResult{}, err) }

func (g *gitHubChecks) run() {
	g.t.Helper()
	p, ctx := g.platform(), g.t.Context()
	run := "check-" + time.Now().UTC().Format("0102-150405")

	adaToken, ada, err := g.token(p, g.ada, "private-a", true)
	if err != nil {
		g.t.Fatalf("CHECK NO   Ada gets a token for private-a (%s)", why(err))
	}
	miloToken, milo, err := g.token(p, g.milo, "private-both", false)
	if err != nil {
		g.t.Fatalf("CHECK NO   Milo gets a token for private-both (%s)", why(err))
	}
	if ada.ID == milo.ID {
		g.t.Fatal("CHECK NO   Ada and Milo are two GitHub accounts (both connected the same one)")
	}

	// 1. Ada's own work.
	w, err := g.clone("private-a", adaToken, ada)
	g.check(err == nil, "Ada clones a private repository", why(err))
	if err == nil {
		if _, err := w.git("rev-parse", "HEAD"); err != nil { // the first run: the repository is empty
			w.commit("main", "README.md")
			g.check(w.push("main") == nil, "Ada's first push creates main", "refused")
		}
		w.commit(run, run+".txt")
		err = w.push(run)
		g.check(err == nil, "Ada pushes a branch", why(err))
		author, _ := w.git("log", "-1", "--format=%an <%ae>")
		g.check(author == ada.Login+" <"+githubapp.NoReplyEmail(ada.ID, ada.Login)+">", "the commit is Ada's", author)
		pr, err := p.CreatePull(ctx, adaToken, g.org+"/private-a", githubapp.CreatePullInput{Head: run, Base: "main", Title: "Check " + run})
		g.check(err == nil && strings.EqualFold(pr.Author, ada.Login), "the pull request is opened by Ada", "author "+pr.Author+", "+why(err))

		w.commit(run+"-workflow", ".github/workflows/check.yml")
		err = w.push(run + "-workflow")
		said := refusal(err)
		g.check(errors.Is(said, sandbox.ErrNotPushed) && strings.Contains(said.Error(), "workflow files"),
			"GitHub refuses a workflow change, and ton618 understands its answer", why(err))
	}

	// 2. Milo may read one repository and must not learn about the other.
	w, err = g.clone("private-both", miloToken, milo)
	g.check(err == nil, "Milo clones the repository open to Milo", why(err))
	if err == nil {
		if tok, _, err := g.token(p, g.milo, "private-both", true); err == nil {
			w.token = tok
		}
		w.commit(run+"-milo", "milo.txt")
		err = w.push(run + "-milo")
		g.check(errors.Is(refusal(err), sandbox.ErrNotPushed), "GitHub refuses Milo's push, and ton618 understands its answer", why(err))
	}
	_, _, err = g.token(p, g.milo, "private-a", false)
	g.check(errors.Is(err, githubapp.ErrRepoUnreachable), "Milo gets no token for the other private repository", why(err))
	hidden, err := p.CheckRepoAccess(ctx, g.ws, g.milo, g.org+"/private-a")
	g.check(err == nil && hidden.State != githubapp.AccessOK && hidden.State != githubapp.AccessPublicOnly && !hidden.Certain,
		"Milo isn't told that it exists", fmt.Sprintf("%s, certain %v, %s", hidden.State, hidden.Certain, why(err)))

	// 3. A public repository without the App: read only, also for its owner.
	open, err := p.CheckRepoAccess(ctx, g.ws, g.ada, g.org+"/public")
	g.check(err == nil && open.State == githubapp.AccessPublicOnly, "a public repository without the App is read only", string(open.State)+", "+why(err))
	_, err = g.clone("public", "", ada)
	g.check(err == nil, "it is cloned without any login", why(err))

	// 4. GitHub ends a person's oldest tokens at some number of them.
	for range 12 {
		if _, _, err := g.token(g.platform(), g.ada, "private-both", true); err != nil {
			g.t.Fatalf("CHECK NO   Ada gets many tokens (%s)", why(err))
		}
	}
	_, err = p.RepoInfo(ctx, adaToken, g.org+"/private-a")
	g.check(err == nil, "a token still works after 12 newer ones", why(err))

	// 5. A refresh in the middle of a turn. ton618 asks for a new token then, so both answers are fine.
	if _, err := g.store.Pool().Exec(ctx, `UPDATE user_github_tokens SET expires_at = NOW() - INTERVAL '1 minute' WHERE user_id = $1`, g.ada); err != nil {
		g.t.Fatal(err)
	}
	fresh, _, err := g.token(p, g.ada, "private-a", true)
	g.check(err == nil && fresh != adaToken, "Ada's connection refreshes by itself", why(err))
	_, err = p.RepoInfo(ctx, fresh, g.org+"/private-a")
	g.check(err == nil, "the token after the refresh works", why(err))
	_, err = p.RepoInfo(ctx, adaToken, g.org+"/private-a")
	g.t.Logf("CHECK info a token from before the refresh: %s", why(err))
}

// requested runs after Milo asked an organization for the App.
func (g *gitHubChecks) requested(ctx context.Context) {
	g.t.Helper()
	p := g.platform()
	who, err := p.UserConnectionStatus(ctx, g.ws, g.milo)
	if err != nil || who == nil {
		g.t.Fatal(why(err))
	}
	list, err := p.InstallRequests(ctx, who.GitHubID)
	g.check(err == nil && len(list) > 0 && list[0].Account != "", "ton618 sees that Milo asked for the App", fmt.Sprintf("%d requests, %s", len(list), why(err)))
}

// revoked runs after Milo revoked the App on GitHub.
func (g *gitHubChecks) revoked(ctx context.Context) {
	g.t.Helper()
	a, err := g.platform().CheckRepoAccess(ctx, g.ws, g.milo, g.org+"/private-both")
	g.check(err == nil && a.State == githubapp.AccessReconnect, "ton618 notices that Milo revoked it and asks for a new connection", string(a.State)+", "+why(err))
}
