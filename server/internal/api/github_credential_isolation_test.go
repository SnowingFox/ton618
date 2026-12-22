package api

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// 1. A turn token gets a token only for its own thread's project repository. Another repository
// in the same installation, a fork, a sibling, another host and path tricks are 403 and mint
// nothing.
func TestIsolationCredentialOnlyForOwnProjectRepo(t *testing.T) {
	f := newIsoFixture(t)
	_, _, tok := f.liveThread(f.wsA, f.project(f.wsA, "https://github.com/acme/api.git"), f.alice, nil)
	for _, repo := range []string{
		"acme/web",                   // same installation, another repository
		"alice/api", "acme-fork/api", // forks
		"acme/api-v2", "acme/apis", "acme/a", // siblings
		"gitlab.com/acme/api", "https://gitlab.com/acme/api.git", "https://evil.example/acme/api", // other hosts
		"acme/api/../web", "acme/web/../api", "acme/./api", "acme/api/tree/main", "/acme//api", "acme/api?x=1",
		"https://github.com/acme/api.git/../web", "acme", "", "../../acme/api", "acme/api\nacme/web",
	} {
		before := f.gh.mintCount()
		rec := f.credential(tok, repo)
		if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "repo_mismatch") {
			t.Fatalf("repo %q: want 403 repo_mismatch, got %d %s", repo, rec.Code, rec.Body)
		}
		if f.gh.mintCount() != before {
			t.Fatalf("repo %q minted a token", repo)
		}
	}
	if rec := f.credential(tok, "acme/api"); rec.Code != http.StatusOK || f.gh.mintCount() != 1 {
		t.Fatalf("own repository (control): %d %s, mints=%d", rec.Code, rec.Body, f.gh.mintCount())
	}
}

// 2. The mint asks GitHub for exactly one repository with the minimum permissions: contents and
// pull_requests write, metadata read (plus issues for PR comments, checks/statuses read) and
// never workflows, administration, actions or members, even though the app has them.
func TestIsolationMintRequestsOneRepoMinimumPermissions(t *testing.T) {
	f := newIsoFixture(t)
	_, _, tok := f.liveThread(f.wsA, f.project(f.wsA, "git@github.com:ACME/Api.git"), f.alice, nil)
	if rec := f.credential(tok, "acme/api"); rec.Code != http.StatusOK {
		t.Fatalf("mint: %d %s", rec.Code, rec.Body)
	}
	f.gh.mu.Lock()
	defer f.gh.mu.Unlock()
	if len(f.gh.mints) != 1 {
		t.Fatalf("want one access_tokens request, got %d", len(f.gh.mints))
	}
	got := f.gh.mints[0]
	want := map[string]any{
		"repositories": []any{"Api"},
		"permissions": map[string]any{
			"contents": "write", "pull_requests": "write", "metadata": "read",
			"issues": "write", "checks": "read", "statuses": "read",
		},
	}
	if !reflect.DeepEqual(got, want) {
		raw, _ := json.Marshal(got)
		t.Fatalf("access_tokens body = %s, want %v", raw, want)
	}
	perms := got["permissions"].(map[string]any)
	for _, never := range []string{"workflows", "administration", "actions", "members", "secrets"} {
		if _, ok := perms[never]; ok {
			t.Fatalf("mint asked for %q", never)
		}
	}
}

// 3. Refused: a finished turn, a cancelled turn, a turn that is no longer the thread's live turn,
// another workspace's thread naming this repository, another member's thread (its own token
// can't reach a teammate's repo), and a captain's or crew's token for a different thread.
func TestIsolationCredentialRefusedOutsideTheLiveTurn(t *testing.T) {
	f := newIsoFixture(t)
	api := f.project(f.wsA, "https://github.com/acme/api.git")
	web := f.project(f.wsA, "https://github.com/acme/web.git")
	refuse := func(name, tok, repo string, code int, reason string) {
		t.Helper()
		before := f.gh.mintCount()
		rec := f.credential(tok, repo)
		if rec.Code != code || !strings.Contains(rec.Body.String(), reason) {
			t.Fatalf("%s: want %d %s, got %d %s", name, code, reason, rec.Code, rec.Body)
		}
		if f.gh.mintCount() != before {
			t.Fatalf("%s minted a token", name)
		}
	}

	thread, turnID, tok := f.liveThread(f.wsA, api, f.alice, nil)
	mustExecAPI(t, f.store, `UPDATE turns SET status = 'completed', completed_at = NOW() WHERE id = $1`, turnID)
	refuse("finished turn", tok, "acme/api", http.StatusForbidden, "turn_ended")
	mustExecAPI(t, f.store, `UPDATE turns SET status = 'cancelled' WHERE id = $1`, turnID)
	refuse("cancelled turn", tok, "acme/api", http.StatusForbidden, "turn_ended")
	mustExecAPI(t, f.store, `UPDATE turns SET status = 'running', completed_at = NULL WHERE id = $1`, turnID)
	f.peer.live[thread] = "a-newer-turn"
	refuse("superseded turn", tok, "acme/api", http.StatusForbidden, "turn_ended")
	delete(f.peer.live, thread)
	refuse("nothing running on the thread", tok, "acme/api", http.StatusForbidden, "turn_ended")

	// Another workspace: carol's thread in B names alice's repository (B has no project on it and
	// no installation): refused, and her token never reaches A's installation.
	otherWS := f.project(f.wsB, "https://github.com/acme/api.git")
	_, _, carolTok := f.liveThread(f.wsB, otherWS, f.carol, nil)
	refuse("another workspace", carolTok, "acme/api", http.StatusConflict, "device_identity")
	refuse("another workspace, other repo", carolTok, "acme/web", http.StatusForbidden, "repo_mismatch")

	// Another member's thread: bob's turn works on acme/web; it can't get alice's acme/api.
	_, _, bobTok := f.liveThread(f.wsA, web, f.bob, nil)
	refuse("another member's repository", bobTok, "acme/api", http.StatusForbidden, "repo_mismatch")

	// A captain and its crew: each token covers only its own thread's project repository; a
	// captain can't borrow a crew's repo and a crew can't borrow its captain's.
	captain, _, capTok := f.liveThread(f.wsA, web, f.alice, func(th *protocol.Thread) { th.IsCaptain = true })
	_, _, crewTok := f.liveThread(f.wsA, api, f.alice, func(th *protocol.Thread) { th.CaptainID = captain })
	refuse("captain asking for its crew's repo", capTok, "acme/api", http.StatusForbidden, "repo_mismatch")
	refuse("crew asking for its captain's repo", crewTok, "acme/web", http.StatusForbidden, "repo_mismatch")

	// People never get one, even the workspace owner.
	sess, _, _, err := f.authSvc.CreateSessionWithKind(f.ctx, f.wsA, f.alice, "test", "cli")
	if err != nil {
		t.Fatal(err)
	}
	refuse("a person's session", sess, "acme/api", http.StatusForbidden, "forbidden")

	// Controls: each live token still works for its own repository.
	for name, c := range map[string][2]string{"crew": {crewTok, "acme/api"}, "captain": {capTok, "acme/web"}, "bob": {bobTok, "acme/web"}} {
		if rec := f.credential(c[0], c[1]); rec.Code != http.StatusOK {
			t.Fatalf("%s control: %d %s", name, rec.Code, rec.Body)
		}
	}
}

// 4. Past 30 mints a minute a turn gets 429 and GitHub is asked for nothing more.
func TestIsolationRateLimitMintsNothingMore(t *testing.T) {
	f := newIsoFixture(t)
	_, _, tok := f.liveThread(f.wsA, f.project(f.wsA, "https://github.com/acme/api.git"), f.alice, nil)
	for i := 0; i < credentialMintBurst; i++ {
		if rec := f.credential(tok, "acme/api"); rec.Code != http.StatusOK {
			t.Fatalf("mint %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	// The server caches an installation token per repository, so GitHub sees one mint for many
	// grants; the audit's "allowed" rows count every token handed out.
	allowed := func() int {
		n := 0
		for _, a := range f.sink.audits("github.credential") {
			if a.Outcome == "allowed" {
				n++
			}
		}
		return n
	}
	calls := func() int { f.gh.mu.Lock(); defer f.gh.mu.Unlock(); return len(f.gh.calls) }
	handed, ghCalls := allowed(), calls()
	if handed != credentialMintBurst {
		t.Fatalf("allowed grants = %d, want %d", handed, credentialMintBurst)
	}
	for i := 0; i < 5; i++ {
		rec := f.credential(tok, "acme/api")
		if rec.Code != http.StatusTooManyRequests || !strings.Contains(rec.Body.String(), "rate_limited") ||
			strings.Contains(rec.Body.String(), "password") || tokenPattern.MatchString(rec.Body.String()) {
			t.Fatalf("over the limit: %d %s", rec.Code, rec.Body)
		}
	}
	if allowed() != handed || calls() != ghCalls {
		t.Fatalf("over the limit handed out a token or reached GitHub: grants %d→%d, calls %d→%d", handed, allowed(), ghCalls, calls())
	}
	// Another turn has its own budget (the limit is per turn, not per repository).
	_, _, other := f.liveThread(f.wsA, f.project(f.wsA, "https://github.com/acme/api.git"), f.alice, nil)
	if rec := f.credential(other, "acme/api"); rec.Code != http.StatusOK {
		t.Fatalf("another turn: %d %s", rec.Code, rec.Body)
	}
}

// 5. Audit rows, telemetry and the server log never carry token material (allowed and refused).
func TestIsolationNoTokenInAuditOrLogs(t *testing.T) {
	var logBuf bytes.Buffer
	var logMu sync.Mutex
	prev, prevFlags := log.Writer(), log.Flags()
	log.SetOutput(writerFunc(func(p []byte) (int, error) { logMu.Lock(); defer logMu.Unlock(); return logBuf.Write(p) }))
	t.Cleanup(func() { log.SetOutput(prev); log.SetFlags(prevFlags) })

	f := newIsoFixture(t)
	_, turnID, tok := f.liveThread(f.wsA, f.project(f.wsA, "https://github.com/acme/api.git"), f.alice, nil)
	for i := 0; i < 3; i++ {
		if rec := f.credential(tok, "acme/api"); rec.Code != http.StatusOK {
			t.Fatalf("mint: %d %s", rec.Code, rec.Body)
		}
	}
	f.credential(tok, "acme/web")
	mustExecAPI(t, f.store, `UPDATE turns SET status = 'completed' WHERE id = $1`, turnID)
	f.credential(tok, "acme/api")

	allowed, denied := 0, 0
	for _, a := range f.sink.audits("github.credential") {
		if a.Outcome == "allowed" {
			allowed++
		} else {
			denied++
		}
	}
	if allowed != 3 || denied != 2 {
		t.Fatalf("audit rows: allowed=%d denied=%d", allowed, denied)
	}
	f.sink.mu.Lock()
	everything, _ := json.Marshal(f.sink.all)
	f.sink.mu.Unlock()
	logMu.Lock()
	logs := logBuf.String()
	logMu.Unlock()
	f.gh.mu.Lock()
	minted := append([]string(nil), f.gh.minted...)
	f.gh.mu.Unlock()
	for _, where := range []struct{ name, text string }{{"telemetry/audit", string(everything)}, {"server log", logs}} {
		if m := tokenPattern.FindString(where.text); m != "" {
			t.Fatalf("%s carries token material %q", where.name, m)
		}
		for _, tokv := range minted {
			if strings.Contains(where.text, tokv) || strings.Contains(where.text, tokv[4:]) {
				t.Fatalf("%s carries a minted token", where.name)
			}
		}
	}
	if len(minted) == 0 {
		t.Fatal("nothing was minted: the scan proved nothing")
	}
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(p []byte) (int, error) { return w(p) }

// launchCapture runs one real turn launch through the coordinator (route preflight, project
// lookup, push identity) on a temp HOME and returns the harness request it would start.
func (f *isoFixture) launchCapture(t *testing.T, ws, projectID, cwd string) harness.TurnRequest {
	t.Helper()
	calls := make(chan harness.TurnRequest, 1)
	reg := harness.NewRegistry(nil)
	reg.Register(&envCaptureRunner{calls: calls})
	if _, err := os.Stat(filepath.Join(cwd, ".git")); err != nil {
		isolatedGit(t, cwd, "init", "-q") // a project thread starts only in a Git repository (TON-367)
	}
	hub := newIsoHub(t, ws)
	coord := turn.NewCoordinator(f.store, hub.hub, reg, nil, func(context.Context, string, string, string) turn.RouteInfo {
		return turn.RouteInfo{RouteKind: protocol.RouteKindBYOK, Meta: harness.RouteMeta{RouteID: "byok-iso", BaseURL: "https://llm.example", APIKey: "sk-iso", ProviderModelID: "claude-opus-5-5"}}
	})
	coord.SetPushIdentitySource(f.srv.pushIdentityFor)
	coord.SetTurnTokenIssuer(f.authSvc) // the helper authenticates with the turn's own token (M2)
	f.lastCoord = coord
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		coord.Shutdown(c)
	})
	th, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: ws, ProjectID: projectID, TargetID: hub.targetID, Cwd: cwd, Title: "launch",
		CreatedByUserID: f.alice, Harness: protocol.HarnessClaudeCode, ModelKey: "claude-opus-5-5", RouteID: "byok-iso", Visibility: "workspace"})
	if err != nil {
		t.Fatal(err)
	}
	f.lastThread = th.ID
	if _, err := coord.StartTurn(f.ctx, th.ID, turn.StartTurnInput{Message: "push", UserID: f.alice}); err != nil {
		t.Fatalf("start turn: %v", err)
	}
	select {
	case req := <-calls:
		return req
	case <-time.After(20 * time.Second):
		t.Fatal("the turn never reached the harness")
	}
	return harness.TurnRequest{}
}

// 6. The launch env exposes no token, only the helper command, and nothing is written to disk.
// The launch mints nothing (tokens are minted only when git asks), the env holds no credential,
// HOME and the checkout gain no files, and git with that env never hands the token to a storing
// helper: `git credential approve` with git's own credential-store configured globally leaves no
// ~/.git-credentials (control: the same approve without the turn env writes one).
func TestIsolationLaunchEnvHasNoTokenAndWritesNothing(t *testing.T) {
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	f := newIsoFixture(t)
	home, repo := t.TempDir(), t.TempDir()
	currentTonOnPath(t)
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte("[credential]\n\thelper = store\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	isolatedGit(t, repo, "init", "-q")
	before := snapshotFiles(t, home, repo)
	req := f.launchCapture(t, f.wsA, f.project(f.wsA, "https://github.com/acme/api.git"), repo)

	gcp := req.ExtraEnv["GIT_CONFIG_PARAMETERS"]
	if !strings.Contains(gcp, "credential.https://github.com/acme/api.git.helper=!ton git-credential") || req.ExtraEnv[turn.GitIdentityEnv] == "" {
		t.Fatalf("App helper not configured: %+v", req.ExtraEnv)
	}
	if n := f.gh.mintCount(); n != 0 {
		t.Fatalf("launching a turn minted %d tokens (the helper mints on demand only)", n)
	}
	for k, v := range req.ExtraEnv {
		if tokenPattern.MatchString(v) || strings.Contains(v, "x-access-token") || strings.Contains(strings.ToLower(k), "github_token") || k == "GH_TOKEN" {
			t.Fatalf("launch env %s carries a GitHub credential: %q", k, v)
		}
	}
	if tokenPattern.MatchString(req.SystemInstructions) {
		t.Fatal("system instructions carry token material")
	}
	if after := snapshotFiles(t, home, repo); !reflect.DeepEqual(before, after) {
		t.Fatalf("launch wrote files: before=%v after=%v", before, after)
	}

	approve := func(withTurnEnv bool, home string) {
		t.Helper()
		cmd := exec.Command(gitBin, "credential", "approve")
		cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0"}
		if withTurnEnv {
			for k, v := range req.ExtraEnv {
				cmd.Env = append(cmd.Env, k+"="+v)
			}
		}
		cmd.Stdin = strings.NewReader("protocol=https\nhost=github.com\npath=acme/api.git\nusername=x-access-token\npassword=ghs_isoTESTtokenNEVERstored0000000000\n\n")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git credential approve: %v %s", err, out)
		}
	}
	approve(true, home)
	if _, err := os.Stat(filepath.Join(home, ".git-credentials")); !os.IsNotExist(err) {
		t.Fatal("with the turn env, git stored the token in ~/.git-credentials")
	}
	if after := snapshotFiles(t, home, repo); !reflect.DeepEqual(before, after) {
		t.Fatalf("git with the turn env wrote files: before=%v after=%v", before, after)
	}
	control := t.TempDir()
	_ = os.WriteFile(filepath.Join(control, ".gitconfig"), []byte("[credential]\n\thelper = store\n"), 0o644)
	approve(false, control)
	if _, err := os.Stat(filepath.Join(control, ".git-credentials")); err != nil {
		t.Fatalf("control: without the turn env git's store helper should write ~/.git-credentials: %v", err)
	}
}

// 7. Device git mode and GitLab projects never configure the helper (so `ton git-credential` is
// never invoked by git) and the endpoint refuses them without calling GitHub.
func TestIsolationDeviceModeAndGitLabNeverUseTheEndpoint(t *testing.T) {
	f := newIsoFixture(t)
	t.Setenv("HOME", t.TempDir())
	// A current `ton` on PATH, so only the setting / host (not the older-CLI probe) decides.
	currentTonOnPath(t)
	gitlab := f.project(f.wsA, "https://gitlab.com/acme/api.git")
	req := f.launchCapture(t, f.wsA, gitlab, t.TempDir())
	if v := req.ExtraEnv["GIT_CONFIG_PARAMETERS"]; strings.Contains(v, "git-credential") || req.ExtraEnv[turn.GitIdentityEnv] != "" {
		t.Fatalf("GitLab project got the App helper: %+v", req.ExtraEnv)
	}
	_, _, glTok := f.liveThread(f.wsA, gitlab, f.alice, nil)
	if rec := f.credential(glTok, "acme/api"); rec.Code != http.StatusForbidden {
		t.Fatalf("GitLab project asking for a GitHub repo: %d %s", rec.Code, rec.Body)
	}

	mustExecAPI(t, f.store, `UPDATE workspaces SET pr_identity = 'device' WHERE id = $1`, f.wsA)
	api := f.project(f.wsA, "https://github.com/acme/api.git")
	req = f.launchCapture(t, f.wsA, api, t.TempDir())
	if v := req.ExtraEnv["GIT_CONFIG_PARAMETERS"]; strings.Contains(v, "git-credential") || req.ExtraEnv[turn.GitIdentityEnv] != "" || req.ExtraEnv["GIT_AUTHOR_NAME"] != "" {
		t.Fatalf("device mode got the App helper: %+v", req.ExtraEnv)
	}
	_, _, tok := f.liveThread(f.wsA, api, f.alice, nil)
	if rec := f.credential(tok, "acme/api"); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "device_identity") {
		t.Fatalf("device mode: %d %s", rec.Code, rec.Body)
	}
	if n := f.gh.mintCount(); n != 0 {
		t.Fatalf("device mode / GitLab minted %d tokens", n)
	}
	// Control: back to Automatic, the same project's launch does get the helper.
	mustExecAPI(t, f.store, `UPDATE workspaces SET pr_identity = NULL WHERE id = $1`, f.wsA)
	if req = f.launchCapture(t, f.wsA, api, t.TempDir()); !strings.Contains(req.ExtraEnv["GIT_CONFIG_PARAMETERS"], "git-credential") {
		t.Fatalf("control: Automatic with the App should configure the helper: %+v", req.ExtraEnv)
	}
}

// currentTonOnPath puts a `ton` that answers like a current CLI first on PATH (the launch probe
// passes; get/store/erase read stdin and print nothing).
func currentTonOnPath(t *testing.T) {
	t.Helper()
	bin := t.TempDir()
	stub := "#!/bin/sh\ncase \"$2\" in probe) exit 0;; *) cat >/dev/null; exit 0;; esac\n"
	if err := os.WriteFile(filepath.Join(bin, "ton"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// snapshotFiles lists every file under the roots with its size (a write or a new file changes it).
func snapshotFiles(t *testing.T, roots ...string) map[string]int64 {
	t.Helper()
	out := map[string]int64{}
	for _, root := range roots {
		_ = filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
			if err == nil && !info.IsDir() {
				out[p] = info.Size()
				if b, rerr := os.ReadFile(p); rerr == nil && tokenPattern.Match(b) {
					t.Fatalf("%s holds token material", p)
				}
			}
			return nil
		})
	}
	return out
}
