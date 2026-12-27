package db_test

import (
	"context"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// The thread that an issue had before is deleted at the moment when its new thread is taken back (TON-571). With a parent issue
// of the same thread, the two must not wait for each other.
func TestTakeBackThreadWhileTheFormerThreadIsDeleted(t *testing.T) {
	store := openTestDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	thread := func(title string) string {
		th, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: title, Harness: protocol.HarnessClaudeCode, Status: protocol.ThreadStatusIdle})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1`, th.ID) })
		return th.ID
	}
	for name, tc := range map[string]struct{ parent, deleted bool }{
		"the deletion goes through": {false, true}, "the deletion is undone": {false, false},
		"with a parent, the deletion goes through": {true, true}, "with a parent, the deletion is undone": {true, false},
	} {
		t.Run(name, func(t *testing.T) {
			former, fresh := thread("Former"), thread("New")
			issueOf := func(parent string) protocol.Issue {
				issue, err := store.CreateIssue(ctx, protocol.Issue{WorkspaceID: db.DefaultWorkspaceID, Title: "Work", Status: protocol.IssueStatusTodo, AssignedThreadID: former, ParentIssueID: parent})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _, _ = store.Pool().Exec(context.Background(), `DELETE FROM issues WHERE id = $1`, issue.ID) })
				return issue
			}
			parent := ""
			if tc.parent {
				parent = issueOf("").ID
			}
			issue := issueOf(parent)
			linked, undo := store.LinkIssueToNewThread(ctx, db.DefaultWorkspaceID, issue.ID, fresh, "")
			if linked == nil || linked.AssignedThreadID != fresh {
				t.Fatalf("the issue has no new thread: %+v", linked)
			}

			deletion, err := store.Pool().Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = deletion.Rollback(context.Background()) }()
			var pid int
			if err := deletion.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
				t.Fatal(err)
			}
			// DeleteThreadTree in two steps: the issues of the thread, then the thread.
			remove := func() {
				if _, err := deletion.Exec(ctx, `DELETE FROM threads WHERE id = $1`, former); err != nil {
					t.Fatalf("delete the former thread: %v", err)
				}
			}
			if _, err := deletion.Exec(ctx, `SELECT 1 FROM issues WHERE assigned_thread_id = $1 FOR NO KEY UPDATE`, former); err != nil {
				t.Fatal(err)
			}
			if !tc.parent {
				remove() // nothing else to wait for
			}
			done := make(chan error, 1)
			go func() {
				_, err := store.TakeBackThread(ctx, fresh, undo)
				done <- err
			}()
			for waits := false; !waits; time.Sleep(5 * time.Millisecond) {
				if err := store.Pool().QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1 = ANY(pg_blocking_pids(pid)))`, pid).Scan(&waits); err != nil {
					t.Fatalf("the take-back doesn't wait for the deletion: %v", err)
				}
			}
			if tc.parent {
				remove()
			}
			want, end := former, deletion.Rollback
			if tc.deleted {
				want, end = "", deletion.Commit
			}
			if err := end(ctx); err != nil {
				t.Fatal(err)
			}
			if err := <-done; err != nil {
				t.Fatalf("take back: %v", err)
			}
			got, err := store.GetIssue(ctx, db.DefaultWorkspaceID, issue.ID)
			if err != nil || got.AssignedThreadID != want || got.Status != protocol.IssueStatusTodo {
				t.Errorf("issue: thread %q, status %s, %v; want thread %q", got.AssignedThreadID, got.Status, err, want)
			}
			if _, err := store.GetThread(ctx, fresh); err == nil {
				t.Error("the empty thread is still there")
			}
		})
	}
}
