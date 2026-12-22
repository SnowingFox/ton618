package turn_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Cloud work is never lost with its sandbox (TON-362).

// expireSandbox puts a running sandbox past its idle deadline.
func (e *cloudSyncEnv) expireSandbox(t *testing.T, id string) {
	t.Helper()
	past := time.Now().Add(-time.Minute)
	pp := &past
	if _, err := e.pg.TransitionCloudSandbox(context.Background(), id, -1, "", db.CloudSandboxPatch{ExpiresAt: &pp}, nil); err != nil {
		t.Fatal(err)
	}
}

func (e *cloudSyncEnv) live(t *testing.T, threadID string) db.CloudSandboxRow {
	t.Helper()
	row, err := e.pg.GetLiveThreadSandbox(context.Background(), threadID)
	if err != nil {
		t.Fatalf("live sandbox: %v", err)
	}
	return row
}

func (e *cloudSyncEnv) runTurn(t *testing.T, threadID, msg string, fn func(harness.TurnRequest)) {
	t.Helper()
	e.mu.Lock()
	e.onTurn = fn
	e.mu.Unlock()
	if _, err := e.coord.StartTurn(context.Background(), threadID, turn.StartTurnInput{Message: msg}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(context.Background(), threadID); err != nil {
		t.Fatal(err)
	}
}

// wipeSandboxDisk empties the test sandbox's disk (a killed sandbox's files are gone).
func (e *cloudSyncEnv) wipeSandboxDisk(t *testing.T) {
	t.Helper()
	ents, err := os.ReadDir(e.sbHome)
	if err != nil {
		t.Fatal(err)
	}
	for _, ent := range ents {
		if err := os.RemoveAll(filepath.Join(e.sbHome, ent.Name())); err != nil {
			t.Fatal(err)
		}
	}
}

// The proven loss: a cloud thread with no git remote and no uploaded folder. The agent's files
// must survive the idle kill and be back in the next sandbox.
func TestCloudSaveNoRemoteNoUploadSurvivesIdleKill(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)
	th, err := e.pg.CreateThread(ctx, protocol.Thread{WorkspaceID: e.wsID, TargetID: e.cloudTgt.ID, Title: "Notes", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	e.runTurn(t, th.ID, "write a report", func(req harness.TurnRequest) {
		writeFile(t, req.Cwd, "report.md", "# Findings\n")
		writeFile(t, req.Cwd, "site/index.html", "<h1>hi</h1>\n")
	})
	first := e.live(t, th.ID)
	e.expireSandbox(t, first.ID)
	e.svc.Reconcile(ctx)
	if got, _ := e.pg.GetCloudSandbox(ctx, first.ID); got.State != protocol.CloudSandboxKilled {
		t.Fatalf("saved sandbox should end: %s", got.State)
	}
	e.wipeSandboxDisk(t)

	var report, page string
	e.runTurn(t, th.ID, "continue", func(req harness.TurnRequest) {
		b, _ := os.ReadFile(filepath.Join(req.Cwd, "report.md"))
		p, _ := os.ReadFile(filepath.Join(req.Cwd, "site/index.html"))
		report, page = string(b), string(p)
	})
	if report != "# Findings\n" || page != "<h1>hi</h1>\n" {
		t.Fatalf("files written in the first sandbox are gone: report=%q page=%q", report, page)
	}
}

func (e *cloudSyncEnv) thread(t *testing.T, projectID, branch string) protocol.Thread {
	t.Helper()
	th, err := e.pg.CreateThread(context.Background(), protocol.Thread{WorkspaceID: e.wsID, ProjectID: projectID, TargetID: e.cloudTgt.ID, Branch: branch,
		Title: "Cloud save", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	return th
}

// folderThread is a cloud thread on a folder project whose copy (notes.md) is on the server.
func (e *cloudSyncEnv) folderThread(t *testing.T) protocol.Thread {
	t.Helper()
	ctx := context.Background()
	local := filepath.Join(t.TempDir(), "notes")
	writeFile(t, local, "notes.md", "from the device\n")
	proj, err := e.pg.CreateProject(ctx, protocol.Project{WorkspaceID: e.wsID, TargetID: e.devTgt.ID, Name: "notes", Cwd: local})
	if err != nil {
		t.Fatal(err)
	}
	th := e.thread(t, proj.ID, "")
	if _, err := e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{ThreadID: th.ID, WorkspaceID: e.wsID, ProjectID: proj.ID, Mode: "folder",
		HandoffPending: true, HandoffSourceTargetID: e.devTgt.ID, HandoffSourceDeviceName: e.devTgt.Name, HandoffSourcePath: local, FolderName: "notes"}); err != nil {
		t.Fatal(err)
	}
	return th
}

// openShell wakes the thread's sandbox the way a shell or desktop does and waits for its files.
func (e *cloudSyncEnv) openShell(t *testing.T, threadID string) (db.CloudSandboxRow, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	row, err := e.svc.WakeForThread(ctx, sandbox.StartRequest{WorkspaceID: e.wsID, ThreadID: threadID}, sandbox.Actor{Kind: protocol.CloudActorUser, ID: "u1"})
	if err != nil {
		t.Fatalf("wake: %v", err)
	}
	if row.FilesState != protocol.CloudFilesRestoring && row.FilesState != protocol.CloudFilesReady {
		t.Fatalf("files state right after the wake = %q", row.FilesState)
	}
	ready, err := e.svc.WaitFiles(ctx, row.ID)
	if err == nil {
		e.svc.MarkUsed(ctx, row.ID)
	}
	return ready, err
}

func (e *cloudSyncEnv) endIdle(t *testing.T, id string, want protocol.CloudSandboxState) db.CloudSandboxRow {
	t.Helper()
	e.expireSandbox(t, id)
	for range 3 {
		e.svc.Reconcile(context.Background())
	}
	row, err := e.pg.GetCloudSandbox(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	if row.State != want {
		t.Fatalf("sandbox is %s (%s: %s), want %s", row.State, row.SaveState, row.SaveError, want)
	}
	return row
}

// Opening a shell brings the project back; a file made there with no turn at all survives the idle
// kill, next to what the thread had saved before.
func TestCloudShellOnlyWakeRestoresAndSaves(t *testing.T) {
	e := newCloudSyncEnv(t)
	th := e.folderThread(t)
	e.runTurn(t, th.ID, "edit", func(req harness.TurnRequest) { writeFile(t, req.Cwd, "turn.md", "from a turn\n") })
	e.endIdle(t, e.live(t, th.ID).ID, protocol.CloudSandboxKilled)
	e.wipeSandboxDisk(t)

	row, err := e.openShell(t, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(row.CheckoutPath, "/notes") || readFileStr(t, row.CheckoutPath, "notes.md") != "from the device\n" || readFileStr(t, row.CheckoutPath, "turn.md") != "from a turn\n" {
		t.Fatalf("shell opened without the project at %q", row.CheckoutPath)
	}
	writeFile(t, row.CheckoutPath, "shell.md", "typed in a terminal\n")
	writeFile(t, e.sbHome, "beside.txt", "next to the project\n")
	e.endIdle(t, row.ID, protocol.CloudSandboxKilled)
	e.wipeSandboxDisk(t)

	again, err := e.openShell(t, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		filepath.Join(again.CheckoutPath, "shell.md"): "typed in a terminal\n",
		filepath.Join(again.CheckoutPath, "turn.md"):  "from a turn\n",
		filepath.Join(e.sbHome, "beside.txt"):         "next to the project\n",
	} {
		if got, _ := os.ReadFile(path); string(got) != want {
			t.Fatalf("%s = %q, want %q", path, got, want)
		}
	}
	// Opened, looked at, closed: nothing to save, and no failure anywhere.
	last := e.endIdle(t, again.ID, protocol.CloudSandboxKilled)
	evs, _ := e.pg.ListCloudSandboxEvents(context.Background(), last.ID, 0, 100)
	for _, ev := range evs {
		if ev.Type == protocol.CloudEventWIPFailed || ev.Type == protocol.CloudEventRestoreFailed {
			t.Fatalf("event %s %v", ev.Type, ev.Data)
		}
	}
}

// A shell in a thread with no project keeps its files too: repositories made there, dotfiles of
// the workspace excluded only by the ignore rules, secrets never uploaded.
func TestCloudShellFilesWithoutTurnProjectOrRemote(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)
	th := e.thread(t, "", "")
	row, err := e.openShell(t, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, e.sbHome, "a b/ü.txt", "odd name\n")
	writeFile(t, e.sbHome, "id_rsa", "secret\n")
	writeFile(t, e.sbHome, "node_modules/x/index.js", "ignored\n")
	writeFile(t, e.sbHome, "app/main.go", "package main\n")
	runGit(t, filepath.Join(e.sbHome, "app"), "init", "-q")
	runGit(t, filepath.Join(e.sbHome, "app"), "add", ".")
	runGit(t, filepath.Join(e.sbHome, "app"), "commit", "-qm", "first")
	writeFile(t, e.sbHome, "app/.gitignore", "*.log\n")
	writeFile(t, e.sbHome, "app/debug.log", "ignored\n")
	writeFile(t, e.sbHome, "app/new.go", "package main // new\n")
	if err := os.Symlink("/etc/passwd", filepath.Join(e.sbHome, "link")); err != nil {
		t.Fatal(err)
	}
	ended := e.endIdle(t, row.ID, protocol.CloudSandboxKilled)
	if ended.SaveState != protocol.CloudSaveSaved {
		t.Fatalf("save state %q %q", ended.SaveState, ended.SaveError)
	}
	sync, err := e.pg.GetCloudThreadSync(ctx, th.ID)
	if err != nil || sync.WorkspaceSummary.Files != 4 || sync.WorkspaceSummary.Secrets != 1 {
		t.Fatalf("saved %+v err=%v, want 4 files and 1 secret left out", sync.WorkspaceSummary, err)
	}
	e.wipeSandboxDisk(t)
	if _, err := e.openShell(t, th.ID); err != nil {
		t.Fatal(err)
	}
	for rel, want := range map[string]string{"a b/ü.txt": "odd name\n", "app/main.go": "package main\n", "app/new.go": "package main // new\n"} {
		if got := readFileStr(t, e.sbHome, rel); got != want {
			t.Fatalf("%s = %q", rel, got)
		}
	}
	for _, rel := range []string{"id_rsa", "node_modules", "app/debug.log", "link"} {
		if _, err := os.Lstat(filepath.Join(e.sbHome, rel)); !os.IsNotExist(err) {
			t.Fatalf("%s must not come back", rel)
		}
	}
	ents, _ := os.ReadDir(filepath.Join(e.sbHome, ".ton618"))
	for _, ent := range ents {
		if strings.HasPrefix(ent.Name(), "save-") || strings.HasPrefix(ent.Name(), "restore-") {
			t.Fatalf("left behind: %s", ent.Name())
		}
	}
}

// A git project: the branch is pushed as before, and what no push can carry is kept next to it.
func TestCloudSaveGitProjectFromShell(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)
	// Where real sandboxes keep worktrees: a path uploads never take, so it needs its own handling.
	e.resolver.sandbox.(*syncNodeRuntime).tgt.(*machineShellTarget).worktrees = filepath.Join(e.sbHome, ".ton618", "worktrees")
	remote := bareRemote(t)
	proj, err := e.pg.CreateProject(ctx, protocol.Project{WorkspaceID: e.wsID, Name: "web", RepoURL: remote, DefaultBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	th := e.thread(t, proj.ID, "ton/fix")
	row, err := e.openShell(t, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, row.CheckoutPath, "wip.txt", "uncommitted\n")
	writeFile(t, row.CheckoutPath, "vendored/lib.c", "int x;\n")
	runGit(t, filepath.Join(row.CheckoutPath, "vendored"), "init", "-q")
	writeFile(t, e.sbHome, "scratch.md", "beside the checkout\n")
	e.endIdle(t, row.ID, protocol.CloudSandboxKilled)
	if got := runGit(t, remote, "show", "ton/fix:wip.txt"); got != "uncommitted" {
		t.Fatalf("pushed wip.txt = %q", got)
	}
	e.wipeSandboxDisk(t)
	row, err = e.openShell(t, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if readFileStr(t, row.CheckoutPath, "wip.txt") != "uncommitted\n" || readFileStr(t, row.CheckoutPath, "vendored/lib.c") != "int x;\n" || readFileStr(t, e.sbHome, "scratch.md") != "beside the checkout\n" {
		t.Fatal("files next to the pushed branch are gone")
	}
	// The remote refuses the push: the files are kept on the server instead.
	if err := os.WriteFile(filepath.Join(remote, "hooks", "pre-receive"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, row.CheckoutPath, "second.txt", "not pushed\n")
	e.endIdle(t, row.ID, protocol.CloudSandboxKilled)
	e.wipeSandboxDisk(t)
	row, err = e.openShell(t, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(row.CheckoutPath, "second.txt")); string(got) != "not pushed\n" {
		t.Fatalf("second.txt = %q: a refused push lost it", got)
	}
}

// Files that can't be brought back are said so: no shell on an empty folder, no save over the good
// copy, and opening it again tries again.
func TestCloudRestoreFailureIsVisibleAndHarmless(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)
	th := e.folderThread(t)
	e.runTurn(t, th.ID, "edit", func(req harness.TurnRequest) { writeFile(t, req.Cwd, "turn.md", "keep me\n") })
	e.endIdle(t, e.live(t, th.ID).ID, protocol.CloudSandboxKilled)
	e.wipeSandboxDisk(t)
	before, err := e.pg.GetCloudThreadSync(ctx, th.ID)
	if err != nil {
		t.Fatal(err)
	}

	blocker := filepath.Join(e.sbHome, "notes") // the folder can't be unpacked over a file
	writeFile(t, e.sbHome, "notes", "in the way")
	row, err := e.openShell(t, th.ID)
	if !errors.Is(err, sandbox.ErrFilesNotRestored) || row.FilesState != protocol.CloudFilesFailed || !strings.Contains(err.Error(), "Couldn't unpack folder") {
		t.Fatalf("restore: state=%s err=%v", row.FilesState, err)
	}
	if v := e.svc.View(row); v.FilesError == "" {
		t.Fatalf("the view has no reason: %+v", v)
	}
	// Ending it now must not replace the saved copy with this broken sandbox.
	e.svc.MarkUsed(ctx, row.ID)
	e.endIdle(t, row.ID, protocol.CloudSandboxKilled)
	after, err := e.pg.GetCloudThreadSync(ctx, th.ID)
	if err != nil || after.ChangesetBlobKey != before.ChangesetBlobKey || after.ChangesetBlobKey == "" {
		t.Fatalf("changes %q -> %q (err %v)", before.ChangesetBlobKey, after.ChangesetBlobKey, err)
	}

	row, err = e.openShell(t, th.ID)
	if err == nil {
		t.Fatal("still in the way: must fail again")
	}
	if err := os.Remove(blocker); err != nil {
		t.Fatal(err)
	}
	row, err = e.openShell(t, th.ID)
	if err != nil || readFileStr(t, row.CheckoutPath, "turn.md") != "keep me\n" {
		t.Fatalf("retry on the same sandbox: %v", err)
	}
}

// A save that can't work keeps the sandbox paused with its disk, and waking it saves after all.
func TestCloudSaveFailureKeepsSandbox(t *testing.T) {
	e := newCloudSyncEnv(t)
	t.Setenv("TON618_CLOUD_FOLDER_MAX_FILE_BYTES", "1000")
	th := e.thread(t, "", "")
	row, err := e.openShell(t, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, e.sbHome, "big.bin", strings.Repeat("x", 2000))
	writeFile(t, e.sbHome, "small.txt", "small\n")
	paused := e.endIdle(t, row.ID, protocol.CloudSandboxPaused)
	v := e.svc.View(paused)
	if !v.Unsaved || !strings.Contains(v.SaveError, "big.bin") || paused.ExpiresAt == nil {
		t.Fatalf("view %+v", v)
	}
	// What could be saved is there already.
	if s, _ := e.pg.GetCloudThreadSync(context.Background(), th.ID); s.WorkspaceSummary.Files != 1 {
		t.Fatalf("saved %+v", s.WorkspaceSummary)
	}
	again, err := e.openShell(t, th.ID)
	if err != nil || again.ID != row.ID {
		t.Fatalf("waking it opened %s (err %v), want the same sandbox", again.ID, err)
	}
	if err := os.Remove(filepath.Join(e.sbHome, "big.bin")); err != nil {
		t.Fatal(err)
	}
	e.endIdle(t, row.ID, protocol.CloudSandboxKilled)
}

// Deleting the project leaves its cloud threads their files.
func TestCloudFilesSurviveProjectDelete(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)
	th := e.folderThread(t)
	row, err := e.openShell(t, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, row.CheckoutPath, "late.md", "typed just before\n")
	if err := e.svc.SaveThread(ctx, th.ID); err != nil { // what the delete handler does first
		t.Fatal(err)
	}
	if err := e.pg.DeleteProject(ctx, th.ProjectID); err != nil {
		t.Fatal(err)
	}
	e.endIdle(t, row.ID, protocol.CloudSandboxKilled)
	e.wipeSandboxDisk(t)
	row, err = e.openShell(t, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if readFileStr(t, row.CheckoutPath, "late.md") != "typed just before\n" || readFileStr(t, row.CheckoutPath, "notes.md") != "from the device\n" {
		t.Fatal("the thread lost its files with its project")
	}
}

// A name the archive can't hold is reported, in the workspace and in a folder copy.
func TestCloudSaveOddFileNames(t *testing.T) {
	e := newCloudSyncEnv(t)
	for _, th := range []protocol.Thread{e.thread(t, "", ""), e.folderThread(t)} {
		row, err := e.openShell(t, th.ID)
		if err != nil {
			t.Fatal(err)
		}
		dir := row.CheckoutPath
		if dir == "" {
			dir = e.sbHome
		}
		writeFile(t, dir, "log 10:25.md", "minutes\n")
		paused := e.endIdle(t, row.ID, protocol.CloudSandboxPaused)
		if !strings.Contains(paused.SaveError, "10:25.md") {
			t.Fatalf("save error %q", paused.SaveError)
		}
		e.wipeSandboxDisk(t)
	}
}

// A turn and a shell opening the same thread at once restore the files once.
func TestCloudTurnAndShellRestoreOnce(t *testing.T) {
	ctx := context.Background()
	for i := range 3 {
		e := newCloudSyncEnv(t)
		th := e.folderThread(t)
		var cwd string
		e.mu.Lock()
		e.onTurn = func(req harness.TurnRequest) { cwd = req.Cwd; writeFile(t, req.Cwd, "turn.md", "turn\n") }
		e.mu.Unlock()
		done := make(chan error, 1)
		go func() {
			_, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "go"})
			done <- err
		}()
		row, err := e.openShell(t, th.ID)
		if err != nil {
			t.Fatalf("run %d: shell: %v", i, err)
		}
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if err := e.coord.WaitThreadIdle(ctx, th.ID); err != nil {
			t.Fatal(err)
		}
		live := e.live(t, th.ID)
		if live.ID != row.ID || cwd != row.CheckoutPath || readFileStr(t, cwd, "notes.md") != "from the device\n" {
			t.Fatalf("run %d: turn in %q, shell in %q", i, cwd, row.CheckoutPath)
		}
		restored := 0
		evs, _ := e.pg.ListCloudSandboxEvents(ctx, live.ID, 0, 100)
		for _, ev := range evs {
			if ev.Type == protocol.CloudEventFilesRestored {
				restored++
			}
		}
		if restored != 1 {
			t.Fatalf("run %d: files restored %d times", i, restored)
		}
	}
}
