package turn_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Two turns in a copied folder. The copy on the server is always about the folder as it is now, and the person reads what
// it doesn't have (TON-449). It goes back to their device, so an older one must not: it would undo there what the second
// turn did (TH-2784).
func TestAFolderCopyNamesWhatItLeftOut(t *testing.T) {
	remove := func(t *testing.T, dir, name string) {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Error(err)
		}
	}
	report := func(t *testing.T, d string) { writeFile(t, d, "report.csv", "work") }
	deleted := func(t *testing.T, d string) { remove(t, d, "draft.md") }
	restored := func(t *testing.T, d string) { writeFile(t, d, "draft.md", "keep this version\n") }
	for name, tc := range map[string]struct {
		first, second func(t *testing.T, dir string)
		files         int    // in the second copy
		named         string // in what the person reads
	}{
		"the change is undone":         {report, func(t *testing.T, d string) { remove(t, d, "report.csv") }, 0, ""},
		"undone, and there is a .env":  {report, func(t *testing.T, d string) { remove(t, d, "report.csv"); writeFile(t, d, ".env", "A=1") }, 0, "Not copied: .env"},
		"undone, and there is a build": {report, func(t *testing.T, d string) { remove(t, d, "report.csv"); writeFile(t, d, "build/app.js", "x") }, 0, "Not copied: build/app.js"},
		"it grew over the limit":       {report, func(t *testing.T, d string) { writeFile(t, d, "report.csv", strings.Repeat("x", 2000)) }, 0, "Not copied: report.csv"},
		"it grew beside a new file": {report, func(t *testing.T, d string) {
			writeFile(t, d, "report.csv", strings.Repeat("x", 2000))
			writeFile(t, d, "notes.txt", "new")
		}, 1, "Not copied: report.csv"},
		"it got a name that can't go": {report, func(t *testing.T, d string) { remove(t, d, "report.csv"); writeFile(t, d, "report 10:30.csv", "x") }, 0, "Not copied: report 10:30.csv"},
		"it became a link": {report, func(t *testing.T, d string) {
			remove(t, d, "report.csv")
			_ = os.Symlink("keep.txt", filepath.Join(d, "report.csv"))
		}, 0, "Not copied: report.csv"},
		"another file changed beside it":                    {report, func(t *testing.T, d string) { writeFile(t, d, "b.txt", "x") }, 2, ""},
		"a deletion is undone beside a file over the limit": {deleted, func(t *testing.T, d string) { restored(t, d); writeFile(t, d, "big.csv", strings.Repeat("x", 2000)) }, 0, "Not copied: big.csv"},
		"a deletion is undone beside a link": {deleted, func(t *testing.T, d string) {
			restored(t, d)
			_ = os.Symlink("keep.txt", filepath.Join(d, "link"))
		}, 0, "Not copied: link"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TON618_CLOUD_FOLDER_MAX_FILE_BYTES", "1000")
			ctx, e := context.Background(), newCloudSyncEnv(t)
			e.foldersInTheCloud(true)
			local := filepath.Join(t.TempDir(), "notes")
			writeFile(t, local, "keep.txt", "unchanged\n")
			writeFile(t, local, "draft.md", "keep this version\n")
			proj, err := e.pg.CreateProject(ctx, protocol.Project{WorkspaceID: e.wsID, TargetID: e.devTgt.ID, Name: "notes", Cwd: local})
			if err != nil {
				t.Fatal(err)
			}
			th, err := e.pg.CreateThread(ctx, protocol.Thread{WorkspaceID: e.wsID, ProjectID: proj.ID, TargetID: e.cloudTgt.ID, Title: "Folder", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{ThreadID: th.ID, WorkspaceID: e.wsID, ProjectID: proj.ID, Mode: "folder", HandoffPending: true,
				HandoffSourceTargetID: e.devTgt.ID, HandoffSourceDeviceName: e.devTgt.Name, HandoffSourcePath: local, FolderName: "notes"}); err != nil {
				t.Fatal(err)
			}
			run := func(change func(t *testing.T, dir string)) db.CloudThreadSyncRow {
				t.Helper()
				e.onTurn = func(req harness.TurnRequest) { change(t, req.Cwd) }
				if _, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "go"}); err != nil {
					t.Fatal(err)
				}
				if err := e.coord.WaitThreadIdle(ctx, th.ID); err != nil {
					t.Fatal(err)
				}
				row, err := e.pg.GetCloudThreadSync(ctx, th.ID)
				if err != nil {
					t.Fatal(err)
				}
				return row
			}
			first := run(tc.first)
			if first.ChangesetBlobKey == "" || first.ChangesetSummary.Files != 1 {
				t.Fatalf("the first copy: %+v", first.ChangesetSummary)
			}
			second := run(tc.second)
			if (second.ChangesetBlobKey != "") != (tc.files > 0) || second.ChangesetSummary.Files != tc.files {
				t.Errorf("the second copy: %q, %+v, want %d files", second.ChangesetBlobKey, second.ChangesetSummary, tc.files)
			}
			live, err := e.pg.GetLiveThreadSandbox(ctx, th.ID)
			if err != nil {
				t.Fatal(err)
			}
			r, _ := e.svc.Kill(ctx, live.ID, seenNow(t, e.pg, live.ID), sandbox.Actor{Kind: protocol.CloudActorUser}, protocol.CloudEndRequest)
			if r.State != protocol.CloudSandboxPaused || r.SaveOutcome != db.CloudSaveUnproven {
				t.Fatalf("the End: %s, %q, want it kept", r.State, r.SaveOutcome)
			}
			if tc.named == "" && strings.Contains(r.Error, "Not copied") || !strings.Contains(r.Error, tc.named) {
				t.Errorf("the person reads %q, want %q", r.Error, tc.named)
			}
			if _, _, err := e.coord.ApplyCloudChangesToDevice(ctx, th, "", e.devTgt.ID, local); err != nil {
				t.Fatal(err)
			}
			if got := readFileStr(t, local, "draft.md"); got != "keep this version\n" {
				t.Errorf("Continue on device: draft.md is %q", got)
			}
		})
	}
}
