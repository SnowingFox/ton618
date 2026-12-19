package db_test

import (
	"context"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestListThreadIDsInDirHasNoRowCap(t *testing.T) {
	store := openTestDB(t)
	ctx := context.Background()

	root := "/tmp/galaxia-dir-test-" + uuid.NewString()[:8]
	wt := root + "-wt/feat-a"
	mk := func(cwd, worktree string, archived bool) string {
		t.Helper()
		thr, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID,
			Cwd: cwd, WorktreePath: worktree, Archived: archived,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thr.ID) })
		return thr.ID
	}

	// More threads in the worktree than the old 500-row ListThreads cap.
	want := map[string]bool{}
	for i := 0; i < 510; i++ {
		want[mk(root, wt, false)] = true
	}
	want[mk(root, wt+"/sub/dir", false)] = true // nested cwd inside the worktree
	mk(root, wt, true)                          // archived: ignored
	mk(root, wt+"-2", false)                    // sibling with a shared prefix: not inside
	mk(root, "", false)                         // main checkout: not inside the worktree

	got, err := store.ListThreadIDsInDir(ctx, db.DefaultWorkspaceID, db.DefaultLocalTargetID, wt+"/")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(want) {
		t.Fatalf("want %d threads in %s, got %d", len(want), wt, len(got))
	}
	for _, id := range got {
		if !want[id] {
			t.Fatalf("unexpected thread %s", id)
		}
	}

	// Without a worktree the thread's cwd is its effective directory.
	main, err := store.ListThreadIDsInDir(ctx, db.DefaultWorkspaceID, db.DefaultLocalTargetID, root)
	if err != nil || len(main) != 1 {
		t.Fatalf("main checkout threads: %v %v", main, err)
	}
	// Other targets never match.
	other, err := store.ListThreadIDsInDir(ctx, db.DefaultWorkspaceID, "no-such-target", wt)
	if err != nil || len(other) != 0 {
		t.Fatalf("other target: %v %v", other, err)
	}
	if empty, _ := store.ListThreadIDsInDir(ctx, db.DefaultWorkspaceID, db.DefaultLocalTargetID, " "); len(empty) != 0 {
		t.Fatalf("blank dir should match nothing: %v", strings.Join(empty, ","))
	}
}
