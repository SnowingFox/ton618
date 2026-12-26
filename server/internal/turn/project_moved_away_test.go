package turn

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A project leaves its computer. A thread that worked in its folder there goes on in it, with everything that isn't committed.
// A thread that never did gets a clone, also when it names that path: on another computer that is somebody else's folder
// (TON-509).
func TestAThreadStaysInTheFolderItWorkedIn(t *testing.T) {
	for name, c := range map[string]struct {
		firstTurn string // the computer of the project while the thread's first turn runs, "" = there is none
		movedTo   string // "" = the cloud
		subfolder bool
		stays     bool
	}{
		"to the cloud":                               {firstTurn: "laptop", stays: true},
		"to the cloud, from a folder in it":          {firstTurn: "laptop", subfolder: true, stays: true},
		"to another computer, with the same path":    {firstTurn: "laptop", movedTo: "desktop", stays: true},
		"to the cloud, before the first turn":        {},
		"to the cloud, from another computer":        {firstTurn: "desktop"},
		"from another computer to a third, one path": {firstTurn: "desktop", movedTo: "tower"},
	} {
		t.Run(name, func(t *testing.T) {
			store, gt, run, coord := setupDeviceThread(t, newRemoteRepo(t))
			close(gt.gate)
			run.session = "session-1"
			home, err := filepath.EvalSymlinks(gt.home)
			if err != nil {
				t.Fatal(err)
			}
			folder := filepath.Join(home, "dev", "web")
			works := folder
			if c.subfolder {
				works = filepath.Join(folder, "sub")
			}
			if err := os.MkdirAll(works, 0o755); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("git", "-C", folder, "init", "-q").CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if err := os.WriteFile(filepath.Join(works, "not-committed.txt"), []byte("work"), 0o600); err != nil {
				t.Fatal(err)
			}
			th, p := store.threads["thr"], store.projects["p1"]
			th.Cwd, p.Cwd = works, folder
			store.threads["thr"] = th
			next := func(computer string) (cwd string, seesTheWork bool) {
				t.Helper()
				p.TargetID = computer
				store.projects["p1"] = p
				if _, err := coord.StartTurn(context.Background(), "thr", StartTurnInput{Message: "go on"}); err != nil {
					t.Fatal(err)
				}
				if err := coord.WaitThreadIdle(context.Background(), "thr"); err != nil {
					t.Fatal(err)
				}
				run.mu.Lock()
				defer run.mu.Unlock()
				if len(run.cwds) == 0 {
					t.Fatalf("no agent started: %+v", store.statuses)
				}
				cwd = run.cwds[len(run.cwds)-1]
				_, err := os.Stat(filepath.Join(cwd, "not-committed.txt"))
				return cwd, err == nil
			}
			if c.firstTurn != "" {
				if cwd, sees := next(c.firstTurn); sees != (c.firstTurn == "laptop") {
					t.Fatalf("before the move it works in %s, sees the work: %v", cwd, sees)
				}
			}
			if cwd, sees := next(c.movedTo); sees != c.stays {
				t.Errorf("after the move it works in %s, sees the work: %v, want %v", cwd, sees, c.stays)
			}
			fresh := protocol.Thread{ID: "new", WorkspaceID: "ws", ProjectID: "p1", TargetID: "laptop", Harness: protocol.HarnessClaudeCode}
			if got, err := coord.ThreadFolder(context.Background(), fresh, store.targets["laptop"], nil); err != nil || got.Cwd == folder {
				t.Errorf("a new thread works in %+v, %v", got, err)
			}
			side := fresh
			side.ID, side.ParentThreadID = "side", "thr"
			if got, err := coord.ThreadFolder(context.Background(), side, store.targets["laptop"], nil); err != nil || (got.Cwd == folder) != c.stays {
				t.Errorf("its side thread works in %+v, %v", got, err)
			}
		})
	}
}
