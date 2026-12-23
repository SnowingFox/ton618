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

// The first turn writes report.csv, and the server copies it. What the second turn does decides about that copy
// (TON-449): it goes only when the folder is as it was, not when the work became something that no copy takes.
func TestAnOlderFolderCopyStaysWhenWorkIsLeftOut(t *testing.T) {
	remove := func(t *testing.T, dir string) {
		if err := os.Remove(filepath.Join(dir, "report.csv")); err != nil {
			t.Error(err)
		}
	}
	for name, tc := range map[string]struct {
		second func(t *testing.T, dir string)
		keeps  bool
		named  string // in what the person reads
	}{
		"the change is undone":         {remove, false, ""},
		"undone, and there is a .env":  {func(t *testing.T, d string) { remove(t, d); writeFile(t, d, ".env", "A=1") }, false, "Not copied: .env"},
		"undone, and there is a build": {func(t *testing.T, d string) { remove(t, d); writeFile(t, d, "build/app.js", "x") }, false, "Not copied: build/app.js"},
		"it grew over the limit":       {func(t *testing.T, d string) { writeFile(t, d, "report.csv", strings.Repeat("x", 2000)) }, true, "Not copied: report.csv"},
		"it got a name that can't go":  {func(t *testing.T, d string) { remove(t, d); writeFile(t, d, "report 10:30.csv", "x") }, true, "Not copied: report 10:30.csv"},
		"it became a link to somewhere": {func(t *testing.T, d string) {
			remove(t, d)
			_ = os.Symlink("/etc/hosts", filepath.Join(d, "report.csv"))
		}, true, "Not copied: report.csv"},
		"another file changed beside it": {func(t *testing.T, d string) { writeFile(t, d, "b.txt", "x") }, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TON618_CLOUD_FOLDER_MAX_FILE_BYTES", "1000")
			ctx, e := context.Background(), newCloudSyncEnv(t)
			local := filepath.Join(t.TempDir(), "notes")
			writeFile(t, local, "keep.txt", "unchanged\n")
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
			first := run(func(t *testing.T, d string) { writeFile(t, d, "report.csv", "work") })
			if first.ChangesetBlobKey == "" || first.ChangesetSummary.Files != 1 {
				t.Fatalf("the first copy: %+v", first.ChangesetSummary)
			}
			second := run(tc.second)
			if kept := second.ChangesetBlobKey != ""; kept != tc.keeps {
				t.Errorf("a copy is there: %v, want %v (%+v)", kept, tc.keeps, second.ChangesetSummary)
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
		})
	}
}
