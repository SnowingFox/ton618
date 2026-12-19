package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func seedFolderChangeSet(t *testing.T, ctx context.Context, store *db.DB, blobs *blobstore.LocalFS, wsID, projID, threadID, ownerID string) (baseKey, chgKey string) {
	t.Helper()
	src := filepath.Join(t.TempDir(), "notes")
	sb := filepath.Join(t.TempDir(), "sb-notes")
	if err := os.MkdirAll(src, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "README.md"), []byte("before\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(src, "remove.txt"), []byte("bye\n"), 0600); err != nil {
		t.Fatal(err)
	}

	ep := &cloudsync.Endpoint{}
	uploader := &cloudsync.Uploader{Blobs: blobs, Store: store}
	basePull, err := cloudsync.PullFromNode(ctx, func(c context.Context, q cloudsync.Request) (cloudsync.Response, error) {
		return ep.Handle(c, q, false)
	}, uploader, cloudsync.PullRequest{
		WorkspaceID: wsID, ProjectID: projID, ThreadID: threadID, UserID: ownerID, FolderKey: "primary",
		NodeReq: cloudsync.Request{Kind: cloudsync.Folder, Dir: src, Limits: cloudsync.Policy()},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cloudsync.PushToNode(ctx, func(c context.Context, q cloudsync.Request) (cloudsync.Response, error) {
		return ep.Handle(c, q, true)
	}, blobs, basePull.BlobKey, "", cloudsync.Request{Kind: cloudsync.Folder, Dir: sb, Limits: cloudsync.Policy()}); err != nil {
		t.Fatal(err)
	}
	// Make sandbox edits.
	if err := os.WriteFile(filepath.Join(sb, "README.md"), []byte("after from cloud\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(sb, "remove.txt"))
	chgPull, err := cloudsync.PullFromNode(ctx, func(c context.Context, q cloudsync.Request) (cloudsync.Response, error) {
		return ep.Handle(c, q, true)
	}, uploader, cloudsync.PullRequest{
		WorkspaceID: wsID, ProjectID: projID, ThreadID: threadID, UserID: ownerID, FolderKey: "changes",
		NodeReq: cloudsync.Request{Kind: cloudsync.Changes, Dir: sb, Limits: cloudsync.Policy()},
	})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	exp := now.Add(db.DefaultCloudSyncRetention)
	if _, _, err := store.UpsertCloudFolderCopy(ctx, db.CloudFolderCopyRow{
		WorkspaceID: wsID, ProjectID: projID, FolderKey: "primary", FolderName: "notes",
		OwnerUserID: ownerID, ThreadID: threadID, SourceDeviceName: "Studio Mac",
		ManifestHash: basePull.Summary.ManifestHash, BlobKey: basePull.BlobKey,
		ArchiveSHA256: basePull.ArchiveSHA256, ArchiveBytes: basePull.ArchiveBytes,
		Summary: basePull.Summary, CreatedAt: now, LastUsedAt: now, ExpiresAt: exp,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertCloudThreadSync(ctx, db.CloudThreadSyncRow{
		ThreadID: threadID, WorkspaceID: wsID, ProjectID: projID, Mode: "folder",
		FolderName: "notes", BaseBlobKey: basePull.BlobKey, BaseSHA256: basePull.ArchiveSHA256,
		BaseSummary: basePull.Summary, BaseUploadedAt: &now, BaseSourceDeviceName: "Studio Mac",
		ChangesetBlobKey: chgPull.BlobKey, ChangesetSHA256: chgPull.ArchiveSHA256,
		ChangesetBytes: chgPull.ArchiveBytes, ChangesetSummary: chgPull.Summary,
		ChangesetAt: &now, ExpiresAt: &exp,
	}); err != nil {
		t.Fatal(err)
	}
	return basePull.BlobKey, chgPull.BlobKey
}

func TestCloudSyncDownloadVisibilityAndTurnTokenIsolation(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	blobs, err := blobstore.NewLocalFS(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	f.srv.blobs = blobs
	f.srv.coordinator.SetBlobStore(blobs)

	projA, err := f.store.CreateProject(ctx, protocol.Project{
		WorkspaceID: f.teamWS.ID, Name: "proj-a", TargetID: "tgt-" + f.teamWS.ID, Cwd: "/tmp/proj-a",
	})
	if err != nil {
		t.Fatal(err)
	}
	projB, err := f.store.CreateProject(ctx, protocol.Project{
		WorkspaceID: f.teamWS.ID, Name: "proj-b", TargetID: "tgt-" + f.teamWS.ID, Cwd: "/tmp/proj-b",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Private thread in projA shared with editor (NOT viewer or outsider).
	thA := f.thread("private", false)
	thA.ProjectID = projA.ID
	thA.EditorUserIDs = []string{f.editor.ID}
	if thA, err = f.store.UpdateThread(ctx, thA); err != nil {
		t.Fatal(err)
	}
	if thA, err = f.store.SetThreadEditors(ctx, thA.ID, []string{f.editor.ID}); err != nil {
		t.Fatal(err)
	}
	thB := f.thread("workspace", false)
	thB.ProjectID = projB.ID
	if thB, err = f.store.UpdateThread(ctx, thB); err != nil {
		t.Fatal(err)
	}

	seedFolderChangeSet(t, ctx, f.store, blobs, f.teamWS.ID, projA.ID, thA.ID, f.creator.ID)
	seedFolderChangeSet(t, ctx, f.store, blobs, f.teamWS.ID, projB.ID, thB.ID, f.creator.ID)

	// Creator can inspect metadata and download both ZIP and Patch while offline (no sandbox running!).
	rec := f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/threads/"+thA.ID+"/cloud-changes", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("creator cloud-changes: %d %s", rec.Code, rec.Body)
	}
	var meta protocol.ThreadCloudChanges
	_ = json.Unmarshal(rec.Body.Bytes(), &meta)
	if !meta.HasChanges || !meta.Downloadable || meta.Summary == nil || meta.Summary.Files != 2 {
		t.Fatalf("unexpected cloud-changes meta: %+v", meta)
	}

	zipRec := f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/threads/"+thA.ID+"/cloud-changes/download?format=zip", nil)
	if zipRec.Code != http.StatusOK {
		t.Fatalf("creator download zip: %d %s", zipRec.Code, zipRec.Body)
	}
	if zipRec.Header().Get("X-Content-Type-Options") != "nosniff" || zipRec.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("missing security headers: %v", zipRec.Header())
	}
	zr, err := zip.NewReader(bytes.NewReader(zipRec.Body.Bytes()), int64(zipRec.Body.Len()))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	entries := map[string]bool{}
	for _, zf := range zr.File {
		entries[zf.Name] = true
	}
	if !entries["files/README.md"] || !entries["deleted.txt"] || !entries["changes.patch"] {
		t.Fatalf("unexpected zip entries: %v", entries)
	}

	patchRec := f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/threads/"+thA.ID+"/cloud-changes/download?format=patch", nil)
	if patchRec.Code != http.StatusOK || !strings.Contains(patchRec.Body.String(), "+after from cloud") {
		t.Fatalf("creator download patch: %d %s", patchRec.Code, patchRec.Body)
	}

	// Editor on the private thread can download.
	if rec := f.do(f.editorTok, f.teamWS.ID, "GET", "/api/threads/"+thA.ID+"/cloud-changes/download", nil); rec.Code != http.StatusOK {
		t.Fatalf("editor download: %d %s", rec.Code, rec.Body)
	}

	// Viewer who cannot see private threadA -> 404 on metadata and download.
	if rec := f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/threads/"+thA.ID+"/cloud-changes", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("viewer saw private cloud-changes: %d", rec.Code)
	}
	if rec := f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/threads/"+thA.ID+"/cloud-changes/download", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("viewer downloaded private thread changes: %d", rec.Code)
	}

	// Outsider in another workspace -> 404.
	if rec := f.do(f.outsideTok, f.otherWS.ID, "GET", "/api/threads/"+thB.ID+"/cloud-changes/download", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("outsider downloaded other workspace changes: %d", rec.Code)
	}

	// Turn token scoped to thA (projA):
	// - CAN read thA's own changes & projA's folder copy
	// - CANNOT read thB's changes/download or projB's folder copy!
	// - CANNOT POST /apply
	turnTokA, err := f.authn.IssueTurnTokenForUser(ctx, f.teamWS.ID, f.creator.ID, thA.ID, "tu-"+randomHex(4), "", "", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if rec := f.do(turnTokA, f.teamWS.ID, "GET", "/api/threads/"+thA.ID+"/cloud-changes", nil); rec.Code != http.StatusOK {
		t.Fatalf("turn token own thread cloud-changes: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(turnTokA, f.teamWS.ID, "GET", "/api/projects/"+projA.ID+"/cloud-folder-copy", nil); rec.Code != http.StatusOK {
		t.Fatalf("turn token own project folder copy: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(turnTokA, f.teamWS.ID, "GET", "/api/threads/"+thB.ID+"/cloud-changes/download", nil); rec.Code == http.StatusOK {
		t.Fatalf("turn token downloaded OTHER thread's changes: %d", rec.Code)
	}
	if rec := f.do(turnTokA, f.teamWS.ID, "GET", "/api/projects/"+projB.ID+"/cloud-folder-copy", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("turn token read OTHER project's folder copies: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(turnTokA, f.teamWS.ID, "POST", "/api/threads/"+thA.ID+"/cloud-changes/apply", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("turn token called apply: %d", rec.Code)
	}
}

func TestCloudSyncRetentionSweepDeletesExpiredAfter7Days(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	blobs, err := blobstore.NewLocalFS(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	f.srv.blobs = blobs

	proj, err := f.store.CreateProject(ctx, protocol.Project{
		WorkspaceID: f.teamWS.ID, Name: "retention-proj", TargetID: "tgt-" + f.teamWS.ID, Cwd: "/tmp/ret",
	})
	if err != nil {
		t.Fatal(err)
	}
	th := f.thread("workspace", false)
	th.ProjectID = proj.ID
	th, _ = f.store.UpdateThread(ctx, th)

	baseKey, chgKey := seedFolderChangeSet(t, ctx, f.store, blobs, f.teamWS.ID, proj.ID, th.ID, f.creator.ID)

	// Sweep before 7 days: nothing deleted.
	if _, err := f.srv.CleanupExpiredCloudSync(ctx, time.Now().UTC().Add(6*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if ok, _ := blobs.Exists(ctx, baseKey); !ok {
		t.Fatal("base blob deleted before 7-day retention")
	}
	if ok, _ := blobs.Exists(ctx, chgKey); !ok {
		t.Fatal("changeset blob deleted before 7-day retention")
	}

	// Sweep after 7 days: rows & blobs deleted!
	n, err := f.srv.CleanupExpiredCloudSync(ctx, time.Now().UTC().Add(8*24*time.Hour))
	if err != nil || n == 0 {
		t.Fatalf("expected cleanup after 7 days: n=%d err=%v", n, err)
	}
	if ok, _ := blobs.Exists(ctx, baseKey); ok {
		t.Fatal("expired base blob was not deleted")
	}
	if ok, _ := blobs.Exists(ctx, chgKey); ok {
		t.Fatal("expired changeset blob was not deleted")
	}
}

func TestCloudSyncExplicitHandoffAndPersonalDeviceGuard(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	cloudOn(t, f)

	// Creator's personal device target.
	personalNode := "dev-personal-" + randomHex(4)
	if _, err := f.store.UpsertNode(ctx, protocol.NodeInfo{
		ID: personalNode, WorkspaceID: f.teamWS.ID, Name: "Creator Mac",
		Kind: "device", OwnerUserID: f.creator.ID, Access: "personal", Status: protocol.NodeStatusOnline,
	}); err != nil {
		t.Fatal(err)
	}
	personalTgt, err := f.store.CreateTarget(ctx, protocol.ExecutionTarget{
		ID: db.DeviceTargetID(personalNode), WorkspaceID: f.teamWS.ID, NodeID: personalNode,
		Name: "Creator Mac", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline,
	})
	if err != nil {
		t.Fatal(err)
	}
	proj, err := f.store.CreateProject(ctx, protocol.Project{
		WorkspaceID: f.teamWS.ID, Name: "personal-notes", TargetID: personalTgt.ID, Cwd: "/Users/creator/notes",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Editor moving a thread on Creator's personal device to Cloud must NOT queue a handoff from Creator's Mac!
	th1 := f.thread("workspace", false)
	th1.ProjectID, th1.TargetID, th1.Cwd = proj.ID, personalTgt.ID, proj.Cwd
	th1, _ = f.store.UpdateThread(ctx, th1)
	th1, _ = f.store.SetThreadEditors(ctx, th1.ID, []string{f.editor.ID})
	if rec := f.do(f.editorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th1.ID, map[string]any{"runOn": "cloud", "carryLocal": true}); rec.Code != http.StatusOK {
		t.Fatalf("editor move to cloud: %d %s", rec.Code, rec.Body)
	}
	if _, err := f.store.GetCloudThreadSync(ctx, th1.ID); err != db.ErrNotFound {
		t.Fatalf("editor must not queue handoff from creator's personal device: err=%v", err)
	}

	// 2. Creator explicitly opting out (carryLocal: false) must NOT queue a handoff.
	th2 := f.thread("workspace", false)
	th2.ProjectID, th2.TargetID, th2.Cwd = proj.ID, personalTgt.ID, proj.Cwd
	th2, _ = f.store.UpdateThread(ctx, th2)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th2.ID, map[string]any{"runOn": "cloud", "carryLocal": false}); rec.Code != http.StatusOK {
		t.Fatalf("creator move opt-out: %d %s", rec.Code, rec.Body)
	}
	if _, err := f.store.GetCloudThreadSync(ctx, th2.ID); err != db.ErrNotFound {
		t.Fatalf("carryLocal=false must not queue handoff: err=%v", err)
	}

	// 3. Creator clicking Continue in cloud (explicit handoff) queues handoff_pending cleanly!
	th3 := f.thread("workspace", false)
	th3.ProjectID, th3.TargetID, th3.Cwd = proj.ID, personalTgt.ID, proj.Cwd
	th3, _ = f.store.UpdateThread(ctx, th3)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th3.ID, map[string]any{"runOn": "cloud", "carryLocal": true}); rec.Code != http.StatusOK {
		t.Fatalf("creator move to cloud: %d %s", rec.Code, rec.Body)
	}
	ts, err := f.store.GetCloudThreadSync(ctx, th3.ID)
	if err != nil || !ts.HandoffPending || ts.Mode != "folder" || ts.HandoffSourceTargetID != personalTgt.ID || ts.HandoffRequestedBy != f.creator.ID {
		t.Fatalf("unexpected handoff state: %+v err=%v", ts, err)
	}
}
