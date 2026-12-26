package turn_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-369: a project only one person sees, without a saved Git address, stays on its device. A turn
// of a thread that is in the cloud anyway (an older server put it there) ends with the reason before a
// sandbox starts and before anything of the folder is read.
func TestOnlyUserProjectNeverStartsInTheCloud(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)
	local := filepath.Join(t.TempDir(), "secret")
	writeFile(t, local, "secret.md", "stays here\n")
	proj, err := e.pg.CreateProject(ctx, protocol.Project{WorkspaceID: e.wsID, TargetID: e.devTgt.ID, Name: "secret", Cwd: local, DefaultBranch: "main", OnlyUserID: "ada"})
	if err != nil {
		t.Fatal(err)
	}
	th, err := e.pg.CreateThread(ctx, protocol.Thread{WorkspaceID: e.wsID, ProjectID: proj.ID, TargetID: e.cloudTgt.ID, Title: "t", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	if th.Visibility != "private" {
		t.Errorf("the thread is %q", th.Visibility)
	}
	if _, err := e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{ThreadID: th.ID, WorkspaceID: e.wsID, ProjectID: proj.ID, Mode: "folder",
		HandoffPending: true, HandoffSourceTargetID: e.devTgt.ID, HandoffSourceDeviceName: e.devTgt.Name, HandoffSourcePath: local, FolderName: "secret"}); err != nil {
		t.Fatal(err)
	}
	e.mu.Lock()
	e.onTurn = func(harness.TurnRequest) { t.Error("the agent started") }
	e.mu.Unlock()
	rec, err := e.coord.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "go on"})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, th.ID); err != nil {
		t.Fatal(err)
	}
	if rec, err = e.pg.GetTurn(ctx, rec.ID); err != nil || rec.Status != protocol.TurnStatusFailed || !strings.Contains(rec.ErrorMessage, "secret is a folder on one computer and runs only there") {
		t.Errorf("the turn: %s %q %v", rec.Status, rec.ErrorMessage, err)
	}
	var sandboxes, uploads int
	if err := e.pg.Pool().QueryRow(ctx, `SELECT (SELECT COUNT(*) FROM cloud_sandboxes WHERE workspace_id = $1), (SELECT COUNT(*) FROM cloud_sync_uploads WHERE workspace_id = $1)`, e.wsID).Scan(&sandboxes, &uploads); err != nil {
		t.Fatal(err)
	}
	if sandboxes+uploads != 0 {
		t.Errorf("%d sandboxes and %d uploads", sandboxes, uploads)
	}
}
