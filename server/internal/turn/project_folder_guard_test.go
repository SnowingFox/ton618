package turn

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// TON-367: a thread with a project runs in that project's folder or not at all. It never falls
// back to the device's default folder or the home folder.

// ListProjectCheckouts returns the recorded paths, like *db.DB.
func (s *checkoutTestStore) ListProjectCheckouts(_ context.Context, ids []string) ([]db.ProjectCheckoutRow, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []db.ProjectCheckoutRow
	for key, path := range s.paths {
		project, tgt, _ := strings.Cut(key, "/")
		for _, id := range ids {
			if id == project {
				out = append(out, db.ProjectCheckoutRow{ProjectID: project, TargetID: tgt, Path: path})
			}
		}
	}
	return out, nil
}

// setupFolderProject is a folder project (no repository address) that lives on Studio Mac, and a
// thread for it on MacBook: what the owner had after pairing the same Mac under a new id.
func setupFolderProject(t *testing.T) (*checkoutTestStore, *gatedTarget, *promptRunner, *Coordinator) {
	t.Helper()
	requireGit(t)
	store, gt, run, c := setupDeviceThread(t, "")
	close(gt.gate)
	laptop := store.targets["laptop"]
	laptop.DefaultCwd = gt.home
	store.targets["laptop"] = laptop
	store.targets["studio"] = protocol.ExecutionTarget{ID: "studio", NodeID: "studio-node", Name: "Studio Mac", Kind: protocol.TargetKindLocal}
	store.projects["p1"] = protocol.Project{ID: "p1", WorkspaceID: "ws", Name: "web", TargetID: "studio", Cwd: "/Users/someone/dev/web"}
	thr := store.threads["thr"]
	thr.CreatedByUserID = "ada"
	store.threads["thr"] = thr
	c.SetSenderDeviceCheck(func(context.Context, protocol.Thread, string) bool { return true })
	return store, gt, run, c
}

func setThread(store *checkoutTestStore, change func(*protocol.Thread)) {
	store.mu.Lock()
	defer store.mu.Unlock()
	thr := store.threads["thr"]
	change(&thr)
	store.threads["thr"] = thr
}

func gitRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(t.TempDir(), "web")
	runGit(t, filepath.Dir(repo), "init", "--initial-branch=main", repo)
	runGit(t, repo, "commit", "--allow-empty", "-m", "init")
	repo, _ = filepath.EvalSymlinks(repo)
	return repo
}

// refusedTurn runs one turn and returns its error line; it fails the test if the agent started.
func refusedTurn(t *testing.T, store *checkoutTestStore, run *promptRunner, c *Coordinator) string {
	t.Helper()
	runTurnAndWait(t, c, "hi")
	run.mu.Lock()
	started := append([]string(nil), run.cwds...)
	run.mu.Unlock()
	if len(started) != 0 {
		t.Fatalf("the agent started in %q; it must not start at all", started)
	}
	turns, _ := store.ListTurns(context.Background(), "thr")
	if len(turns) != 1 || turns[0].Status != protocol.TurnStatusFailed || turns[0].ErrorCode != ErrorCodeCheckoutFailed {
		t.Fatalf("turns = %+v, want one that failed with %s", turns, ErrorCodeCheckoutFailed)
	}
	thr, _ := store.GetThread(context.Background(), "thr")
	if thr.CheckoutStatus == nil || thr.CheckoutStatus.Phase != protocol.CheckoutPhaseError || thr.CheckoutStatus.Error != turns[0].ErrorMessage {
		t.Fatalf("thread status = %+v, want the turn's reason %q", thr.CheckoutStatus, turns[0].ErrorMessage)
	}
	return turns[0].ErrorMessage
}

func wantInLine(t *testing.T, line string, parts ...string) {
	t.Helper()
	for _, p := range parts {
		if !strings.Contains(line, p) {
			t.Fatalf("reason = %q, want it to contain %q", line, p)
		}
	}
}

// The owner's case: the project is bound to another device, the thread has no folder here.
func TestProjectOnAnotherComputerDoesNotStartInHome(t *testing.T) {
	store, _, run, c := setupFolderProject(t)
	wantInLine(t, refusedTurn(t, store, run, c), "web", "Studio Mac", "MacBook", "Projects", "Add a machine")
}

// The thread still names the other computer's path, which doesn't exist here.
func TestProjectPathFromAnotherComputerDoesNotStart(t *testing.T) {
	for _, cwd := range []string{"/Users/someone/dev/web", "/Users/someone/dev/web/sub"} {
		store, _, run, c := setupFolderProject(t)
		setThread(store, func(th *protocol.Thread) { th.Cwd = cwd })
		wantInLine(t, refusedTurn(t, store, run, c), "Studio Mac", "Add a machine")
	}
}

// A device the person can't use is never named (it may be a teammate's own computer).
func TestProjectOnSomeoneElsesComputerIsNotNamed(t *testing.T) {
	store, _, run, c := setupFolderProject(t)
	c.SetSenderDeviceCheck(func(_ context.Context, th protocol.Thread, _ string) bool { return th.TargetID != "studio" })
	line := refusedTurn(t, store, run, c)
	wantInLine(t, line, "MacBook", "Add a machine")
	if strings.Contains(line, "Studio Mac") || strings.Contains(line, "/Users/someone") {
		t.Fatalf("reason names a device the person can't use: %q", line)
	}
}

// After Projects → Add a machine the same thread runs in the folder recorded here.
func TestProjectConnectedHereStartsInItsFolder(t *testing.T) {
	store, _, run, c := setupFolderProject(t)
	refusedTurn(t, store, run, c)
	repo := gitRepo(t)
	store.paths["p1/laptop"] = repo
	if _, err := c.RetryCheckout(context.Background(), "thr", StartTurnInput{}); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if err := c.WaitThreadIdle(context.Background(), "thr"); err != nil {
		t.Fatal(err)
	}
	if got := lastCwd(run); got != repo {
		t.Fatalf("cwd = %q, want the folder recorded on this device %q", got, repo)
	}
}

// A project folder in no Git repository is refused with the reason.
func TestPlainProjectFolderDoesNotStart(t *testing.T) {
	store, _, run, c := setupFolderProject(t)
	plain := t.TempDir()
	store.projects["p1"] = protocol.Project{ID: "p1", WorkspaceID: "ws", Name: "web", TargetID: "laptop", Cwd: plain}
	wantInLine(t, refusedTurn(t, store, run, c), "web", "MacBook", "Git repository")
}

// A project folder that was deleted is refused too, and the reason is not "no Git repository".
func TestMissingProjectFolderDoesNotStart(t *testing.T) {
	store, _, run, c := setupFolderProject(t)
	gone := filepath.Join(t.TempDir(), "gone")
	store.projects["p1"] = protocol.Project{ID: "p1", WorkspaceID: "ws", Name: "web", TargetID: "laptop", Cwd: gone}
	line := refusedTurn(t, store, run, c)
	wantInLine(t, line, gone, "MacBook")
	if strings.Contains(line, "Git repository") {
		t.Fatalf("a missing folder is reported as a Git problem: %q", line)
	}
}

// The repository itself, a subfolder of it and a damaged checkout all start where they are.
func TestGitProjectFoldersStart(t *testing.T) {
	repo := gitRepo(t)
	sub := filepath.Join(repo, "apps", "web")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	damaged := t.TempDir()
	if err := os.WriteFile(filepath.Join(damaged, ".git"), []byte("gitdir: /nowhere\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for name, cwd := range map[string]string{"root": repo, "subfolder": sub, "damaged": damaged} {
		t.Run(name, func(t *testing.T) {
			store, _, run, c := setupFolderProject(t)
			store.projects["p1"] = protocol.Project{ID: "p1", WorkspaceID: "ws", Name: "web", TargetID: "laptop", Cwd: cwd}
			runTurnAndWait(t, c, "hi")
			if got := lastCwd(run); got != cwd {
				t.Fatalf("cwd = %q, want %q", got, cwd)
			}
		})
	}
}

// A home folder kept in Git (dotfiles) is still the home folder.
func TestProjectThreadInAGitHomeFolderDoesNotStart(t *testing.T) {
	store, gt, run, c := setupFolderProject(t)
	runGit(t, gt.home, "init", "--initial-branch=main")
	store.projects["p1"] = protocol.Project{ID: "p1", WorkspaceID: "ws", Name: "web", TargetID: "laptop", Cwd: gitRepo(t)}
	home := gt.home + "/."
	setThread(store, func(th *protocol.Thread) { th.Cwd = home })
	wantInLine(t, refusedTurn(t, store, run, c), "MacBook", "home folder")
}

// noHomeTarget runs commands without HOME, as a bare service or container may.
type noHomeTarget struct{ target.ExecutionTarget }

func (noHomeTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	cmd := exec.CommandContext(ctx, "sh", "-c", req.Command)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "GIT_CONFIG_NOSYSTEM=1"}
	out, err := cmd.Output()
	return &target.ExecResult{Stdout: string(out)}, err
}

// Without HOME there is no home folder to refuse: a repository still counts.
func TestProjectFolderCheckWithoutHome(t *testing.T) {
	requireGit(t)
	if err := checkProjectFolder(context.Background(), noHomeTarget{}, protocol.ExecutionTarget{Name: "box"}, protocol.Project{Name: "web"}, gitRepo(t)); err != nil {
		t.Fatalf("a repository was refused without HOME: %v", err)
	}
}

// A thread an older version left in the default folder moves to the project's own folder.
func TestThreadStoredInTheDefaultFolderMovesToTheProject(t *testing.T) {
	store, gt, run, c := setupFolderProject(t)
	repo := gitRepo(t)
	store.projects["p1"] = protocol.Project{ID: "p1", WorkspaceID: "ws", Name: "web", TargetID: "laptop", Cwd: repo}
	setThread(store, func(th *protocol.Thread) { th.Cwd = gt.home })
	runTurnAndWait(t, c, "hi")
	if got := lastCwd(run); got != repo {
		t.Fatalf("cwd = %q, want the project's folder %q", got, repo)
	}
}

// Threads without a project keep the device's default folder.
func TestThreadWithoutProjectKeepsDefaultFolder(t *testing.T) {
	store, gt, run, c := setupFolderProject(t)
	setThread(store, func(th *protocol.Thread) { th.ProjectID = "" })
	runTurnAndWait(t, c, "hi")
	if got := lastCwd(run); got != gt.home {
		t.Fatalf("cwd = %q, want the default folder %q", got, gt.home)
	}
}

// A captain and an integration thread run in their own (non-Git) folder, whatever the project.
func TestCaptainAndIntegrationThreadsKeepTheirFolder(t *testing.T) {
	for name, change := range map[string]func(*protocol.Thread){
		"captain":     func(th *protocol.Thread) { th.IsCaptain = true },
		"integration": func(th *protocol.Thread) { th.IntegrationBotID = "archived-bot" },
	} {
		t.Run(name, func(t *testing.T) {
			store, gt, run, c := setupFolderProject(t)
			home := filepath.Join(gt.home, ".ton618", "bots", "cap")
			if err := os.MkdirAll(home, 0o755); err != nil {
				t.Fatal(err)
			}
			setThread(store, func(th *protocol.Thread) { change(th); th.Cwd, th.BotHome = home, home })
			runTurnAndWait(t, c, "hi")
			if got := lastCwd(run); got != home {
				t.Fatalf("cwd = %q, want its own folder %q", got, home)
			}
		})
	}
}

// /btw follows the same rules: refused with the reason, never asked from the default folder.
func TestBtwFollowsTheProjectFolderRules(t *testing.T) {
	store, gt, _, c := setupFolderProject(t)
	ask := func() string {
		t.Helper()
		_, err := c.AskBtw(context.Background(), "thr", "what is this?", nil)
		var folder *ProjectFolderError
		if !errors.As(err, &folder) {
			t.Fatalf("btw error = %v, want a ProjectFolderError", err)
		}
		return folder.Error()
	}
	wantInLine(t, ask(), "Studio Mac", "Add a machine")
	store.projects["p1"] = protocol.Project{ID: "p1", WorkspaceID: "ws", Name: "web", TargetID: "laptop", Cwd: t.TempDir()}
	wantInLine(t, ask(), "Git repository")
	gt.mu.Lock()
	defer gt.mu.Unlock()
	for _, call := range gt.calls {
		if call.Command == "claude" {
			t.Fatalf("the agent CLI ran for a refused side question: %+v", call)
		}
	}
}

// Out-of-band work resolves the folder a turn would use, and nothing when the project isn't here.
func TestAuxRequestNeverUsesTheDefaultFolderForAProject(t *testing.T) {
	store, gt, _, c := setupFolderProject(t)
	ctx := context.Background()
	thr, _ := store.GetThread(ctx, "thr")
	if tgt, cwd, _ := c.BuildAuxTurnRequest(ctx, thr); tgt != nil {
		t.Fatalf("aux request for a project that isn't here runs in %q", cwd)
	}
	repo := gitRepo(t)
	store.paths["p1/laptop"] = repo
	if tgt, cwd, _ := c.BuildAuxTurnRequest(ctx, thr); tgt == nil || cwd != repo {
		t.Fatalf("aux cwd = %q, want the folder recorded here %q", cwd, repo)
	}
	thr.ProjectID = ""
	if tgt, cwd, _ := c.BuildAuxTurnRequest(ctx, thr); tgt == nil || cwd != gt.home {
		t.Fatalf("aux cwd without a project = %q, want the default folder %q", cwd, gt.home)
	}
}
