package turn_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TON-593: a repository project created with empty TargetID and Cwd runs turns both in Cloud
// and on a local machine, cloning the repository on first run in each place.
func TestRepoProjectWithoutTargetRunsInCloudAndOnLocalMachine(t *testing.T) {
	ctx := context.Background()
	remote := bareRemote(t)
	e := newCodeEnv(t, protocol.Project{Name: "web", RepoURL: remote, DefaultBranch: "main"}, nil)
	if e.proj.TargetID != "" || e.proj.Cwd != "" {
		t.Fatalf("project = %+v, want empty targetId and cwd", e.proj)
	}

	// 1. Run in Cloud: clones inside the sandbox.
	e.wantRunning(e.send())
	if _, err := os.Stat(filepath.Join(e.cwds[0], ".git")); err != nil {
		t.Fatalf("cloud turn had no git clone in %q: %v", e.cwds[0], err)
	}

	// 2. Run on a local machine: clones on first run into the machine's workbench.
	localTh, err := e.pg.CreateThread(ctx, protocol.Thread{
		WorkspaceID: e.wsID,
		ProjectID:   e.proj.ID,
		TargetID:    e.devTgt.ID,
		RunOn:       "target",
		Title:       "Local",
		TitleSource: "user",
		Harness:     protocol.HarnessClaudeCode,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.coord.StartTurn(ctx, localTh.ID, turn.StartTurnInput{Message: "go local"}); err != nil {
		t.Fatal(err)
	}
	if err := e.coord.WaitThreadIdle(ctx, localTh.ID); err != nil {
		t.Fatal(err)
	}
	if len(e.cwds) != 2 {
		t.Fatalf("expected 2 agent runs (cloud + local), got %d (%v)", len(e.cwds), e.cwds)
	}
	if _, err := os.Stat(filepath.Join(e.cwds[1], ".git")); err != nil {
		t.Fatalf("local turn had no git clone in %q: %v", e.cwds[1], err)
	}
	if e.cwds[1] == e.cwds[0] {
		t.Errorf("local turn reused cloud cwd %q", e.cwds[1])
	}
}
