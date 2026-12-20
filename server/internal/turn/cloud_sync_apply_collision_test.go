package turn_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-302: ApplyCloudChangesToDevice must not abort mid-apply on a local directory/symlink leaf
// collision or create endless .cloud.2/.cloud.3 duplicates across retries when an unsafe parent
// blocks apply.
func TestApplyCloudChangesCollisionNoRetryLoop(t *testing.T) {
	ctx := context.Background()
	e := newCloudSyncEnv(t)

	seedSync := func(t *testing.T, localDir string, editSandbox func(sbDir string)) protocol.Thread {
		t.Helper()
		sbDir := filepath.Join(t.TempDir(), "sb")
		proj, err := e.pg.CreateProject(ctx, protocol.Project{
			WorkspaceID: e.wsID, TargetID: e.devTgt.ID, Name: "collision-proj-" + t.Name(), Cwd: localDir,
		})
		if err != nil {
			t.Fatal(err)
		}
		th, err := e.pg.CreateThread(ctx, protocol.Thread{
			WorkspaceID: e.wsID, ProjectID: proj.ID, TargetID: e.devTgt.ID, Cwd: localDir,
			Title: "Collision Test", TitleSource: "user", Harness: protocol.HarnessClaudeCode,
		})
		if err != nil {
			t.Fatal(err)
		}
		ep := &cloudsync.Endpoint{}
		uploader := &cloudsync.Uploader{Blobs: e.blobs, Store: e.pg}
		basePull, err := cloudsync.PullFromNode(ctx, func(c context.Context, q cloudsync.Request) (cloudsync.Response, error) {
			return ep.Handle(c, q, false)
		}, uploader, cloudsync.PullRequest{
			WorkspaceID: e.wsID, ProjectID: proj.ID, ThreadID: th.ID, FolderKey: "primary",
			NodeReq: cloudsync.Request{Kind: cloudsync.Folder, Dir: localDir, Limits: cloudsync.Policy()},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := cloudsync.PushToNode(ctx, func(c context.Context, q cloudsync.Request) (cloudsync.Response, error) {
			return ep.Handle(c, q, true)
		}, e.blobs, basePull.BlobKey, "", cloudsync.Request{Kind: cloudsync.Folder, Dir: sbDir, Limits: cloudsync.Policy()}); err != nil {
			t.Fatal(err)
		}
		editSandbox(sbDir)
		chgPull, err := cloudsync.PullFromNode(ctx, func(c context.Context, q cloudsync.Request) (cloudsync.Response, error) {
			return ep.Handle(c, q, true)
		}, uploader, cloudsync.PullRequest{
			WorkspaceID: e.wsID, ProjectID: proj.ID, ThreadID: th.ID, FolderKey: "changes",
			NodeReq: cloudsync.Request{Kind: cloudsync.Changes, Dir: sbDir, Limits: cloudsync.Policy()},
		})
		if err != nil {
			t.Fatal(err)
		}
		now := time.Now().UTC()
		exp := now.Add(db.DefaultCloudSyncRetention)
		if _, err := e.pg.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{
			ThreadID: th.ID, WorkspaceID: e.wsID, ProjectID: proj.ID, Mode: "folder",
			FolderName: "proj", BaseBlobKey: basePull.BlobKey, BaseSHA256: basePull.ArchiveSHA256,
			BaseSummary: basePull.Summary, BaseUploadedAt: &now, BaseSourceTargetID: e.devTgt.ID,
			BaseSourcePath: localDir, BaseSourceDeviceName: e.devTgt.Name,
			ChangesetBlobKey: chgPull.BlobKey, ChangesetSHA256: chgPull.ArchiveSHA256,
			ChangesetBytes: chgPull.ArchiveBytes, ChangesetSummary: chgPull.Summary,
			ChangesetAt: &now, ExpiresAt: &exp, PendingReturnTargetID: e.devTgt.ID,
		}); err != nil {
			t.Fatal(err)
		}
		return th
	}

	t.Run("local directory leaf collision succeeds once and clears pending target", func(t *testing.T) {
		localDir := filepath.Join(t.TempDir(), "local-leaf")
		writeFile(t, localDir, "a.txt", "base-a\n")
		writeFile(t, localDir, "b.txt", "base-b\n")
		th := seedSync(t, localDir, func(sbDir string) {
			writeFile(t, sbDir, "a.txt", "cloud-a\n")
			writeFile(t, sbDir, "b.txt", "cloud-b\n")
		})
		// Locally edit a.txt and replace b.txt with a directory.
		writeFile(t, localDir, "a.txt", "local-a\n")
		_ = os.Remove(filepath.Join(localDir, "b.txt"))
		writeFile(t, localDir, "b.txt/local.txt", "keep\n")

		res, applied, err := e.coord.ApplyCloudChangesToDevice(ctx, th, "", e.devTgt.ID, localDir)
		if err != nil || !applied || res == nil {
			t.Fatalf("ApplyCloudChangesToDevice failed: applied=%v res=%+v err=%v", applied, res, err)
		}
		if got := strings.Join(res.Conflicts, ","); got != "a.txt.cloud,b.txt.cloud" {
			t.Fatalf("conflicts = %q, want a.txt.cloud,b.txt.cloud", got)
		}
		row, err := e.pg.GetCloudThreadSync(ctx, th.ID)
		if err != nil || row.PendingReturnTargetID != "" || row.ChangesetAppliedAt == nil {
			t.Fatalf("expected PendingReturnTargetID cleared and ChangesetAppliedAt set, got %+v err=%v", row, err)
		}
		if readFileStr(t, localDir, "b.txt/local.txt") != "keep\n" || readFileStr(t, localDir, "b.txt.cloud") != "cloud-b\n" {
			t.Fatal("directory leaf or .cloud copy mismatch")
		}
		if _, err := os.Lstat(filepath.Join(localDir, "a.txt.cloud.2")); !os.IsNotExist(err) {
			t.Fatal("unexpected a.txt.cloud.2")
		}
	})

	t.Run("unsafe symlink parent fails cleanly before mutating earlier entries across retries", func(t *testing.T) {
		localDir := filepath.Join(t.TempDir(), "local-parent")
		outsideDir := t.TempDir()
		writeFile(t, localDir, "a.txt", "base-a\n")
		th := seedSync(t, localDir, func(sbDir string) {
			writeFile(t, sbDir, "a.txt", "cloud-a\n")
			writeFile(t, sbDir, "sub/file.txt", "cloud-sub\n")
		})
		writeFile(t, localDir, "a.txt", "local-a\n")
		if err := os.Symlink(outsideDir, filepath.Join(localDir, "sub")); err != nil {
			t.Fatal(err)
		}

		for attempt := 1; attempt <= 3; attempt++ {
			_, applied, err := e.coord.ApplyCloudChangesToDevice(ctx, th, "", e.devTgt.ID, localDir)
			if err == nil || applied {
				t.Fatalf("attempt %d: expected error on unsafe symlink parent, applied=%v err=%v", attempt, applied, err)
			}
			for _, name := range []string{"a.txt.cloud", "a.txt.cloud.2", "a.txt.cloud.3"} {
				if _, err := os.Lstat(filepath.Join(localDir, name)); !os.IsNotExist(err) {
					t.Fatalf("attempt %d: partial apply leaked %s", attempt, name)
				}
			}
		}

		// Once the symlink obstacle is removed, the queued apply succeeds cleanly on the first try.
		if err := os.Remove(filepath.Join(localDir, "sub")); err != nil {
			t.Fatal(err)
		}
		res, applied, err := e.coord.ApplyCloudChangesToDevice(ctx, th, "", e.devTgt.ID, localDir)
		if err != nil || !applied || res == nil {
			t.Fatalf("retry after removing symlink parent failed: applied=%v res=%+v err=%v", applied, res, err)
		}
		if res.Files != 1 || strings.Join(res.Conflicts, ",") != "a.txt.cloud" {
			t.Fatalf("unexpected apply result after recovery: %+v", res)
		}
		if readFileStr(t, localDir, "sub/file.txt") != "cloud-sub\n" || readFileStr(t, localDir, "a.txt.cloud") != "cloud-a\n" {
			t.Fatal("recovered files mismatch")
		}
	})
}
