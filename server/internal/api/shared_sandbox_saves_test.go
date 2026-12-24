package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/cgi"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/githost"
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

const savesToken = "glpat-shared-saves-0123456789"

// savedDisk is a shared sandbox with real checkouts of two threads, the real saver, and a Git host that only the server can
// reach: in the sandbox, origin leads nowhere and there is no credential.
type savedDisk struct {
	*sharedDisk
	remote, root      string
	ownerDir, joinDir string
	pushes            atomic.Int32
	onPush            func(w http.ResponseWriter, r *http.Request, next http.Handler)
	onRead            func() // once, when the server reads the repository: the first check is over then
	mayPush           atomic.Bool
}

func (d *savedDisk) git(dir string, args ...string) string {
	d.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		d.t.Fatalf("git %q: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (d *savedDisk) write(dir, name, text string) {
	d.t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
		d.t.Fatal(err)
	}
}

// at is a file on a branch at the Git host, "" when it isn't there.
func (d *savedDisk) at(branch, name string) string {
	out, err := exec.Command("git", "-C", d.remote, "show", "refs/heads/"+branch+":"+name).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

func newSavedDisk(t *testing.T) *savedDisk {
	t.Helper()
	d := &savedDisk{sharedDisk: newSharedDisk(t, "https://gitlab.example.com/team/app.git")}
	d.mayPush.Store(true)
	ctx := t.Context()
	base := t.TempDir()
	d.remote, d.root = filepath.Join(base, "team", "app.git"), filepath.Join(base, "workspace")
	if err := errors.Join(os.MkdirAll(filepath.Dir(d.remote), 0o755), os.MkdirAll(d.root, 0o755)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", d.root) // where the test's own computer looks for its workspace
	d.git(base, "init", "-q", "--bare", "-b", "main", d.remote)
	d.git(d.remote, "config", "http.receivepack", "true")
	d.git(d.remote, "config", "uploadpack.allowFilter", "true")
	clone := filepath.Join(d.root, "app")
	d.git(base, "clone", "-q", d.remote, clone)
	d.write(clone, "app.txt", "v1\n")
	d.git(clone, "add", "-A")
	d.git(clone, "commit", "-qm", "first")
	d.git(clone, "push", "-q", "origin", "HEAD:refs/heads/main")
	d.ownerDir, d.joinDir = filepath.Join(d.root, ".worktrees", "a"), filepath.Join(d.root, ".worktrees", "b")
	d.git(clone, "worktree", "add", "-q", "-b", "ton/a", d.ownerDir)
	d.git(clone, "worktree", "add", "-q", "-b", "ton/b", d.joinDir)
	d.git(clone, "remote", "set-url", "origin", "https://nobody.invalid/team/app.git")

	backend := &cgi.Handler{Path: filepath.Join(d.git(base, "--exec-path"), "git-http-backend"), Env: []string{"GIT_PROJECT_ROOT=" + base, "GIT_HTTP_EXPORT_ALL=1", "REMOTE_USER=t"}}
	host := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, secret, _ := r.BasicAuth(); secret != savesToken {
			w.Header().Set("WWW-Authenticate", `Basic realm="host"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		write := strings.HasSuffix(r.URL.Path, "/git-receive-pack")
		if change := d.onRead; change != nil && !write {
			d.onRead = nil
			change()
		}
		if write || r.URL.Query().Get("service") == "git-receive-pack" {
			if !d.mayPush.Load() {
				w.WriteHeader(http.StatusForbidden)
				return
			}
		}
		if write {
			d.pushes.Add(1)
			if d.onPush != nil {
				d.onPush(w, r, backend)
				return
			}
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(host.Close)
	d.srv.SetGitHosts(githost.NewRegistry(githost.RegistryOptions{Store: d.store, Policy: githost.DialPolicy{AllowAllForTests: true}, GitLabBaseURLOverride: func(string) string { return host.URL }}))
	box, err := grants.NewSecretBox(bytes.Repeat([]byte{7}, 32))
	if err != nil {
		t.Fatal(err)
	}
	d.store.SetSecretSealer(box)
	if _, err := d.store.SaveUserGitHostToken(ctx, db.GitHostTokenRow{UserID: d.creator.ID, Host: "gitlab.example.com", HostKind: "gitlab", TokenKind: "pat", AccessToken: savesToken, AllowSandbox: true}); err != nil {
		t.Fatal(err)
	}
	coord := turn.NewCoordinator(d.store, d.srv.nodeHub, harness.NewRegistry(nil), nil, nil)
	d.srv.coordinator = coord
	d.srv.wireCloneTokenSources()
	coord.SetCloud(d.svc, d.srv.CloudRepoInfo)
	d.srv.nodeHub.RegisterEmbedded(node.NewEmbeddedLocalNode(sandbox.NodeIDFor(d.st.Row.ID), d.teamWS.ID, "", ""))
	d.sql(`UPDATE threads SET branch = 'ton/a', worktree_path = $2, cwd = $3 WHERE id = $1`, d.owner.ID, d.ownerDir, clone)
	d.sql(`UPDATE threads SET branch = 'ton/b', worktree_path = $2, cwd = $3 WHERE id = $1`, d.joined.ID, d.joinDir, clone)
	if err := d.srv.bindEverybody(ctx, d.st.Row.ID); err != nil {
		t.Fatal(err)
	}
	d.sql(`UPDATE cloud_sandboxes SET use_count = 1 WHERE id = $1`, d.st.Row.ID)
	return d
}

// ensure starts the sandbox of a thread, like its next turn does.
func (d *savedDisk) ensure(th protocol.Thread) (*sandbox.Started, error) {
	return d.svc.Ensure(d.t.Context(), sandbox.StartRequest{WorkspaceID: d.teamWS.ID, OwnerUserID: d.creator.ID, ThreadID: th.ID, ProjectID: th.ProjectID,
		Kind: protocol.CloudSandboxKindThread, SkipAgentBootstrap: true})
}

func (d *savedDisk) member(threadID string) db.CloudMember {
	d.t.Helper()
	all, err := d.store.CloudSandboxMembers(d.t.Context(), d.st.Row.ID)
	if err != nil {
		d.t.Fatal(err)
	}
	for _, m := range all {
		if m.ThreadID == threadID {
			return m
		}
	}
	d.t.Fatalf("%s is no member", threadID)
	return db.CloudMember{}
}

// turnOf holds the sandbox for a turn of a thread, until the end of the test.
func (d *savedDisk) turnOf(threadID string, side bool) {
	d.t.Helper()
	ctx := context.Background()
	rec, err := d.store.CreateTurn(ctx, protocol.TurnRecord{ID: "tu-" + randomHex(6), ThreadID: threadID, UserMessage: "work", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusRunning})
	if err != nil {
		d.t.Fatal(err)
	}
	hold := d.svc.HoldChecked
	if side {
		hold = d.svc.HoldSideChecked
	}
	release, err := hold(ctx, &sandbox.Started{Row: d.row()}, rec.ID, rec.ID)
	if err != nil {
		d.t.Fatal(err)
	}
	d.t.Cleanup(func() { release(ctx) })
}

// TH-2829's first finding: a thread that may no longer share the disk moves out with its work, while the other one works.
func TestAThreadThatMayNoLongerShareMovesOutWithItsWork(t *testing.T) {
	d := newSavedDisk(t)
	d.write(d.joinDir, "draft.md", "of b\n")
	d.write(d.ownerDir, "draft.md", "of a\n")
	d.turnOf(d.owner.ID, false)
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.joined.ID)
	st, err := d.ensure(d.joined)
	if err != nil {
		t.Fatalf("its next turn: %v", err)
	}
	if st.Row.ID == d.st.Row.ID {
		t.Error("it still works on the shared disk")
	}
	if got := d.at("ton/b", "draft.md"); got != "of b\n" {
		t.Errorf("its work at the Git host is %q", got)
	}
	if got := d.at("ton/a", "draft.md"); got != "" {
		t.Errorf("the other thread's draft was published too: %q", got)
	}
	if m := d.member(d.joined.ID); m.LeftAt == nil || m.SavedAt == nil {
		t.Errorf("it left %v, saved %v", m.LeftAt, m.SavedAt)
	}
	if r := d.row(); r.State != protocol.CloudSandboxRunning || r.ThreadID != d.owner.ID || r.BusyHolder == "" {
		t.Errorf("the other thread's turn lost its sandbox: %s of %s, held by %q", r.State, r.ThreadID, r.BusyHolder)
	}
}

// TH-2829's second finding: work that a thread left behind is saved once nothing stands against it any more.
func TestWorkLeftBehindIsSavedLater(t *testing.T) {
	d := newSavedDisk(t)
	ctx := t.Context()
	d.write(d.joinDir, "report.md", "of b\n")
	d.mayPush.Store(false)
	d.svc.EndThread(ctx, d.joined.ID, protocol.CloudEndMoved)
	if m := d.member(d.joined.ID); m.LeftAt == nil || m.SavedAt != nil {
		t.Fatalf("after a refused push it left %v, saved %v", m.LeftAt, m.SavedAt)
	}
	d.mayPush.Store(true)
	d.svc.EndThread(ctx, d.owner.ID, protocol.CloudEndMoved)
	if got := d.at("ton/b", "report.md"); got != "of b\n" {
		t.Errorf("the work left behind is %q", got)
	}
	if r := d.row(); r.SaveOutcome != db.CloudSaveSaved {
		t.Errorf("the disk is %q: %s", r.SaveOutcome, r.Error)
	}
	if m := d.member(d.joined.ID); m.SavedAt == nil {
		t.Error("the work left behind doesn't count as saved")
	}
}

// What stops a save, and that the work stays then.
func TestAServerSaveAsksWhatHoldsNow(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(d *savedDisk)
		says   string
		later  func(d *savedDisk) // after that it works ("" = never)
	}{
		"the person lost the right to push": {func(d *savedDisk) { d.sql(`DELETE FROM user_git_host_tokens WHERE user_id = $1`, d.creator.ID) }, "gitlab.example.com", nil},
		"the project has another repository": {func(d *savedDisk) {
			d.sql(`UPDATE projects SET repo_url = 'https://gitlab.example.com/team/other.git' WHERE id = $1`, d.joined.ProjectID)
		}, "another project, repository or branch", nil},
		"the thread has another branch": {func(d *savedDisk) { d.sql(`UPDATE threads SET branch = 'ton/c' WHERE id = $1`, d.joined.ID) }, "another project, repository or branch",
			func(d *savedDisk) { d.sql(`UPDATE threads SET branch = 'ton/b' WHERE id = $1`, d.joined.ID) }},
		"nobody noted where the work belongs": {func(d *savedDisk) {
			d.sql(`UPDATE cloud_sandbox_members SET branch = '', repo = '' WHERE thread_id = $1`, d.joined.ID)
		}, "nobody noted", nil},
		"the person of the disk is not in the workspace any more": {func(d *savedDisk) { d.sql(`DELETE FROM workspace_members WHERE user_id = $1`, d.creator.ID) }, "", nil},
	} {
		t.Run(name, func(t *testing.T) {
			d := newSavedDisk(t)
			d.write(d.joinDir, "draft.md", "of b\n")
			tc.change(d)
			d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.joined.ID)
			_, err := d.ensure(d.joined)
			if !errors.Is(err, sandbox.ErrWorkElsewhere) || !strings.Contains(err.Error(), tc.says) {
				t.Errorf("its next turn: %v", err)
			}
			if d.pushes.Load() != 0 || d.at("ton/b", "app.txt") != "" {
				t.Error("something was pushed")
			}
			if m := d.member(d.joined.ID); m.LeftAt != nil {
				t.Error("it left without its work")
			}
			if got, _ := os.ReadFile(filepath.Join(d.joinDir, "draft.md")); string(got) != "of b\n" {
				t.Errorf("the work on the disk is %q", got)
			}
			if tc.later != nil {
				tc.later(d)
				if _, err := d.ensure(d.joined); err != nil || d.at("ton/b", "draft.md") != "of b\n" {
					t.Errorf("a retry: %v", err)
				}
			}
		})
	}
}

// While a read-only side chat reads in the sandbox, on any server, the server writes nothing for anybody there.
func TestNoServerSaveWhileASideChatReads(t *testing.T) {
	d := newSavedDisk(t)
	ctx := t.Context()
	d.write(d.joinDir, "draft.md", "of b\n")
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.joined.ID)
	hold := db.CloudHold{SandboxID: d.st.Row.ID, Server: "second", Number: 1, Holder: "tu-side", Side: true}
	if _, err := d.store.TakeCloudHold(ctx, hold, true); err != nil {
		t.Fatal(err)
	}
	// Its server shows every 10 seconds that it is alive. Here nobody does, and the step below can take longer than a hold counts.
	d.sql(`UPDATE cloud_sandbox_holds SET seen_at = clock_timestamp() + INTERVAL '10 minutes' WHERE sandbox_id = $1 AND side`, d.st.Row.ID)
	if _, err := d.ensure(d.joined); !errors.Is(err, sandbox.ErrWorkElsewhere) || d.pushes.Load() != 0 {
		t.Errorf("during the side chat: %v, %d pushes", err, d.pushes.Load())
	}
	if _, _, err := d.store.GiveBackCloudHold(ctx, hold, db.CloudSandboxPatch{}); err != nil {
		t.Fatal(err)
	}
	// One that comes right after the server has begun to write waits until that is over.
	var during error
	d.onPush = func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		_, during = d.store.TakeCloudHold(context.Background(), hold, true)
		next.ServeHTTP(w, r)
	}
	if _, err := d.ensure(d.joined); err != nil || d.at("ton/b", "draft.md") != "of b\n" {
		t.Errorf("after the side chat: %v", err)
	}
	if !errors.Is(during, db.ErrCloudPublishing) {
		t.Errorf("a side chat gets in while the server writes: %v", during)
	}
	if _, err := d.store.TakeCloudHold(ctx, hold, true); err != nil {
		t.Errorf("a side chat after that: %v", err)
	}
}

// A lost answer of the Git host is looked up, and a second try writes nothing new.
func TestAServerSaveLooksUpALostAnswer(t *testing.T) {
	d := newSavedDisk(t)
	d.write(d.joinDir, "draft.md", "of b\n")
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.joined.ID)
	d.onPush = func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		next.ServeHTTP(httptest.NewRecorder(), r)
		c, _, _ := w.(http.Hijacker).Hijack()
		_ = c.Close()
	}
	if _, err := d.ensure(d.joined); err != nil || d.at("ton/b", "draft.md") != "of b\n" || d.pushes.Load() != 1 {
		t.Errorf("%v, %d pushes", err, d.pushes.Load())
	}
}

// What a command in the sandbox may ask for stays as it was: nothing for a thread that left or may no longer be there.
func TestCommandsGetNoCredentialFromAServerSave(t *testing.T) {
	d := newSavedDisk(t)
	id := node.NodeIdentity{NodeID: sandbox.NodeIDFor(d.st.Row.ID), Kind: "sandbox", MachineID: d.st.Row.ID, WorkspaceID: d.teamWS.ID}
	ask := func(threadID string) error {
		_, err := d.srv.brokerCredential(id, node.CredentialRequestPayload{Protocol: "https", Host: "gitlab.example.com", Path: "team/app.git", Action: "write", ThreadID: threadID})
		return err
	}
	if err := ask(d.joined.ID); err != nil {
		t.Fatalf("a member that works there: %v", err)
	}
	d.write(d.joinDir, "draft.md", "of b\n")
	d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.joined.ID)
	var during []error
	d.onPush = func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		during = append(during, ask(d.joined.ID))
		next.ServeHTTP(w, r)
	}
	if _, err := d.ensure(d.joined); err != nil {
		t.Fatal(err)
	}
	if len(during) != 1 || during[0] == nil {
		t.Errorf("during the save a command gets a credential for that thread: %v", during)
	}
	if err := ask(d.joined.ID); err == nil {
		t.Error("after it left, a command gets a credential for that thread")
	}
}

// TH-2784's case: b's draft can't be pushed. Then nothing that shares its disk is deleted, everybody still gets at the disk,
// and after the draft is out of the way and saved, the same deletion works.
func TestNoThreadIsDeletedWhileWorkIsOnlyOnTheSharedDisk(t *testing.T) {
	d := newSavedDisk(t)
	scratch := filepath.Join(d.root, ".worktrees", "scratch")
	d.git(d.joinDir, "worktree", "add", "-q", "--detach", scratch)
	d.write(scratch, "draft.md", "of b\n")
	d.write(d.joinDir, "report.md", "of b\n")
	captainOf, project := "/api/bots/"+d.owner.CaptainID, "/api/projects/"+d.owner.ProjectID
	remove := func(path string) (int, string) {
		rec := d.do(d.creatorTok, d.teamWS.ID, http.MethodDelete, path, nil)
		return rec.Code, rec.Body.String()
	}
	save := func() (int, string) {
		rec := d.do(d.creatorTok, d.teamWS.ID, http.MethodPost, "/api/cloud/sandboxes/"+d.st.Row.ID+"/save", map[string]any{})
		return rec.Code, rec.Body.String()
	}
	refused := func(when string) {
		t.Helper()
		for _, path := range []string{"/api/threads/" + d.owner.ID, "/api/threads/" + d.joined.ID, captainOf, project} {
			if code, body := remove(path); code != http.StatusConflict || !strings.Contains(body, `"shared_sandbox_unsaved"`) || !strings.Contains(body, d.joined.ID) || !strings.Contains(body, "Save it now") {
				t.Errorf("%s: DELETE %s = %d %s", when, path, code, body)
			}
		}
		for _, th := range []protocol.Thread{d.owner, d.joined} {
			if fits, err := d.store.CloudDiskFits(t.Context(), d.st.Row.ID, th.ID); err != nil || !fits {
				t.Errorf("%s: %s no longer gets at the disk: %v", when, th.Title, err)
			}
		}
	}
	refused("before any save")
	if code, body := save(); code != http.StatusConflict || !strings.Contains(body, "not saved") && !strings.Contains(body, "everything is saved") {
		t.Errorf("a save with the draft: %d %s", code, body)
	}
	if got := d.at("ton/b", "report.md"); got != "of b\n" {
		t.Errorf("the report was not saved: %q", got)
	}
	refused("the draft can't be saved")
	if code, body := remove("/api/threads/" + d.owner.ID + "?save=1"); code != http.StatusConflict || !strings.Contains(body, `"shared_sandbox_unsaved"`) || strings.Contains(body, "Save it now") {
		t.Errorf("a deletion that can't save the draft: %d %s", code, body)
	}
	d.git(d.joinDir, "worktree", "remove", "--force", scratch)
	if code, body := save(); code != http.StatusOK {
		t.Fatalf("a save without the draft: %d %s", code, body)
	}
	if r := d.row(); r.State != protocol.CloudSandboxPaused || r.SaveOutcome != db.CloudSaveSaved {
		t.Fatalf("after the save it is %s, %q", r.State, r.SaveOutcome)
	}
	// The remote loses the only branch with the report right after that save (TH-2784's case for TON-430).
	d.git(d.remote, "update-ref", "-d", "refs/heads/ton/b")
	refused("the save was not made for this deletion")
	if code, body := remove("/api/threads/" + d.owner.ID + "?save=1"); code != http.StatusNoContent && code != http.StatusOK {
		t.Fatalf("saved for this deletion: %d %s", code, body)
	}
	if got := d.at("ton/b", "report.md"); got != "of b\n" {
		t.Errorf("the thread is deleted, and the remote has no report: %q", got)
	}
	if r := d.row(); r.State != protocol.CloudSandboxPaused || r.ThreadID != d.joined.ID {
		t.Errorf("the disk of the other thread is %s, of %s", r.State, r.ThreadID)
	}
	// The other thread can't stay on that disk. It takes its work along, and the disk ends instead of keeping a place (TH-2829).
	d.write(d.joinDir, "later.md", "of b\n")
	own, err := d.ensure(d.joined)
	if err != nil || own.Row.ID == d.st.Row.ID {
		t.Fatalf("the next turn of the other thread: %v", err)
	}
	if got := d.at("ton/b", "later.md"); got != "of b\n" {
		t.Errorf("it left without its work: %q", got)
	}
	if r := d.row(); r.State != protocol.CloudSandboxKilled || r.EndPermit != db.CloudPermitMoved {
		t.Errorf("the old disk is %s, permit %q", r.State, r.EndPermit)
	}
}

// The disk that the last thread leaves can have the only copy of what a deleted thread made: the remote lost its branch after
// the save for the deletion. Then the disk stays, and the thread moves out all the same.
func TestADiskWithTheOnlyCopyOfADeletedThreadStays(t *testing.T) {
	for name, lost := range map[string]bool{"the remote still has it": false, "the remote lost it": true} {
		t.Run(name, func(t *testing.T) {
			d := newSavedDisk(t)
			d.write(d.ownerDir, "report.md", "of a\n")
			d.write(d.joinDir, "notes.md", "of b\n")
			rec := d.do(d.creatorTok, d.teamWS.ID, http.MethodDelete, "/api/threads/"+d.owner.ID+"?save=1", nil)
			if rec.Code >= 300 || d.at("ton/a", "report.md") != "of a\n" {
				t.Fatalf("setup: %d %s", rec.Code, rec.Body)
			}
			if lost {
				d.git(d.remote, "update-ref", "-d", "refs/heads/ton/a")
			}
			own, err := d.ensure(d.joined)
			if err != nil || own.Row.ID == d.st.Row.ID || d.at("ton/b", "notes.md") != "of b\n" {
				t.Fatalf("the next turn of the other thread: %v", err)
			}
			r := d.row()
			if ended := r.State == protocol.CloudSandboxKilled; ended == lost || (r.EndPermit != "") == lost {
				t.Errorf("the old disk is %s, permit %q, save %q", r.State, r.EndPermit, r.SaveOutcome)
			}
			if lost && d.git(d.ownerDir, "show", "ton/a:report.md") != "of a" {
				t.Error("the only copy is gone")
			}
		})
	}
}

// A save takes minutes. Who can't delete the thread any more when it is over deletes nothing, and reads no title.
func TestASaveBeforeADeletionAsksForTheRightAgain(t *testing.T) {
	d := newSavedDisk(t)
	d.write(d.joinDir, "report.md", "of b\n")
	d.onPush = func(w http.ResponseWriter, r *http.Request, next http.Handler) {
		next.ServeHTTP(w, r)
		d.sql(`DELETE FROM workspace_members WHERE workspace_id = $1 AND user_id = $2`, d.teamWS.ID, d.creator.ID)
	}
	rec := d.do(d.creatorTok, d.teamWS.ID, http.MethodDelete, "/api/threads/"+d.owner.ID+"?save=1", nil)
	if rec.Code != http.StatusNotFound || strings.Contains(rec.Body.String(), d.joined.Title) || strings.Contains(rec.Body.String(), d.joined.ID) {
		t.Errorf("after they left the workspace: %d %s", rec.Code, rec.Body)
	}
	if d.pushes.Load() == 0 {
		t.Error("setup: nothing was pushed")
	}
	if _, err := d.store.GetThread(t.Context(), d.owner.ID); err != nil {
		t.Errorf("the thread is gone: %v", err)
	}
}

// What changes after the first check stops the save right before its write (TH-2784's finding in #442). The claim is given
// back, so that the next save and a side chat don't wait for it.
func TestAServerSaveAsksAgainRightBeforeItWrites(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(d *savedDisk)
		says   string
	}{
		"the thread has another branch": {func(d *savedDisk) { d.sql(`UPDATE threads SET branch = 'ton/c' WHERE id = $1`, d.joined.ID) }, "another project, repository or branch"},
		"the project has another repository": {func(d *savedDisk) {
			d.sql(`UPDATE projects SET repo_url = 'https://gitlab.example.com/team/other.git' WHERE id = $1`, d.joined.ProjectID)
		}, "another project, repository or branch"},
		"the person lost the right to push": {func(d *savedDisk) { d.sql(`DELETE FROM user_git_host_tokens WHERE user_id = $1`, d.creator.ID) }, "gitlab.example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			d := newSavedDisk(t)
			d.write(d.joinDir, "draft.md", "of b\n")
			d.sql(`UPDATE threads SET visibility = 'private', editor_user_ids = '{}' WHERE id = $1`, d.joined.ID)
			changed := false
			d.onRead = func() { changed = true; tc.change(d) }
			if _, err := d.ensure(d.joined); !errors.Is(err, sandbox.ErrWorkElsewhere) || !strings.Contains(err.Error(), tc.says) {
				t.Errorf("its next turn: %v", err)
			}
			if !changed || d.pushes.Load() != 0 || d.at("ton/b", "app.txt") != "" {
				t.Errorf("changed during the save %v, %d pushes", changed, d.pushes.Load())
			}
			if m := d.member(d.joined.ID); m.LeftAt != nil {
				t.Error("it left without its work")
			}
			if _, err := d.store.ClaimCloudPublish(t.Context(), d.st.Row.ID, time.Second); err != nil {
				t.Errorf("the refused save still has its claim: %v", err)
			}
		})
	}
}

// A project can switch its default while the worker is receiving the pack.
// Check the actual project default immediately before permitting publication.
func TestNothingIsPushedToABranchThatHasBecomeTheDefault(t *testing.T) {
	d := newSavedDisk(t)
	ctx := t.Context()
	b, err := (sharedSaves{d.srv}).OpenSave(ctx, d.st.Row.ID, d.joined, turn.SharedSave{})
	if err != nil || b.Branch == b.Default {
		t.Fatal("setup", err)
	}
	d.sql("UPDATE projects SET default_branch=$2 WHERE id=$1", d.joined.ProjectID, b.Branch)
	project, err := d.store.GetProject(ctx, d.joined.ProjectID)
	if err != nil || project.DefaultBranch != b.Branch {
		t.Fatal("setup", err)
	}
	done, err := b.MayWrite(ctx)
	if done != nil {
		done()
	}
	if err == nil {
		t.Errorf("write approved for %s, now the project's default branch", b.Branch)
	}
}
