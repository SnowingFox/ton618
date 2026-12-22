package api

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/e2b/e2btest"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

type apiSaver struct {
	mu  sync.Mutex
	err error
}

func (s *apiSaver) SaveWork(context.Context, *sandbox.Started, string) (sandbox.SaveResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return sandbox.SaveResult{State: protocol.CloudSaveNothing}, s.err
}

func (s *apiSaver) set(err error) {
	s.mu.Lock()
	s.err = err
	s.mu.Unlock()
}

// cloudSaveFixture is a cloud thread with a running sandbox (fake provider, recorded) somebody used.
func cloudSaveFixture(t *testing.T) (*sharingFixture, *sandbox.Service, *apiSaver, protocol.Thread, db.CloudSandboxRow) {
	t.Helper()
	f := newSharingFixture(t)
	ctx := f.ctx
	svcID := fmt.Sprintf("svc_save_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true, TickEvery: time.Hour})
	t.Cleanup(drv.Close)
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: svcID,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("not this test's service")
			}
			return drv, nil
		}}})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	saver := &apiSaver{err: errors.New("the sandbox doesn't answer")}
	svc.SetWorkSaver(saver)
	f.srv.SetCloud(svc)
	th := f.thread("workspace", false)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("move to cloud: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/threads/"+th.ID+"/sandbox/wake", nil); rec.Code != http.StatusOK {
		t.Fatalf("wake: %d %s", rec.Code, rec.Body)
	}
	row, err := f.store.GetLiveThreadSandbox(ctx, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	svc.MarkUsed(ctx, row.ID)
	return f, svc, saver, th, row
}

// Moving a thread off the cloud is refused while its sandbox holds files that can't be saved.
func TestMoveToDeviceKeepsThreadWhenSandboxCantBeSaved(t *testing.T) {
	f, _, saver, th, row := cloudSaveFixture(t)
	move := map[string]any{"targetId": "tgt-" + f.teamWS.ID}
	rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, move)
	if rec.Code != http.StatusConflict || codeOf(rec) != errCodeCloudNotSaved || !strings.Contains(rec.Body.String(), "the sandbox doesn't answer") {
		t.Fatalf("move: %d %s", rec.Code, rec.Body)
	}
	if got, _ := f.store.GetThread(f.ctx, th.ID); !isCloudTargetID(got.TargetID) {
		t.Fatalf("the thread moved to %s and left its files behind", got.TargetID)
	}
	saver.set(nil)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, move); rec.Code != http.StatusOK {
		t.Fatalf("move once saved: %d %s", rec.Code, rec.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if got, _ := f.store.GetCloudSandbox(f.ctx, row.ID); got.State == protocol.CloudSandboxKilled {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the sandbox of a moved thread must end")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// End is refused with the reason, keeps the sandbox paused, and deletes it only when asked to.
func TestEndSandboxNeedsDiscardWhenNotSaved(t *testing.T) {
	f, _, _, _, row := cloudSaveFixture(t)
	path := "/api/cloud/sandboxes/" + row.ID + "/kill"
	rec := f.do(f.creatorTok, f.teamWS.ID, "POST", path, map[string]any{})
	if rec.Code != http.StatusConflict || codeOf(rec) != errCodeCloudNotSaved {
		t.Fatalf("end: %d %s", rec.Code, rec.Body)
	}
	if got, _ := f.store.GetCloudSandbox(f.ctx, row.ID); got.State != protocol.CloudSandboxPaused {
		t.Fatalf("state %s, want paused", got.State)
	}
	// Other people on the thread see that files aren't saved, not only its owner.
	var seen protocol.CloudSandbox
	rec = f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/threads/"+row.ThreadID+"/sandbox", nil)
	if _ = json.Unmarshal(rec.Body.Bytes(), &seen); !seen.Unsaved || seen.SaveError == "" || seen.ExpiresAt == "" {
		t.Fatalf("viewer sees %s", rec.Body)
	}
	if rec := f.do(f.viewerTok, f.teamWS.ID, "POST", path, map[string]any{"discard": true}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer discard: %d", rec.Code)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "POST", path, map[string]any{"discard": true}); rec.Code != http.StatusOK {
		t.Fatalf("discard: %d %s", rec.Code, rec.Body)
	}
	if got, _ := f.store.GetCloudSandbox(f.ctx, row.ID); got.State != protocol.CloudSandboxKilled {
		t.Fatalf("state %s, want killed", got.State)
	}
}

// Browsing a sandbox whose files are on their way (or never came) says so instead of listing an
// empty folder.
func TestFilesPanelSaysRestoring(t *testing.T) {
	f, svc, _, th, row := cloudSaveFixture(t)
	list := func() string {
		rec := f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/targets/"+db.CloudTargetID(f.teamWS.ID)+"/files?cwd=/workspace&threadId="+th.ID, nil)
		if rec.Code != http.StatusConflict {
			t.Fatalf("list: %d %s", rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	if _, err := f.store.Pool().Exec(f.ctx, `UPDATE cloud_sandboxes SET files_state = 'restoring' WHERE id = $1`, row.ID); err != nil {
		t.Fatal(err)
	}
	if got := list(); !strings.Contains(got, "Restoring files") {
		t.Fatalf("restoring: %s", got)
	}
	svc.SetFiles(f.ctx, row.ID, protocol.CloudFilesFailed, "", "the folder is gone")
	if got := list(); !strings.Contains(got, "Couldn't restore files: the folder is gone") {
		t.Fatalf("failed: %s", got)
	}
}

// Files of a thread with no project are offered where Cloud changes already are.
func TestWorkspaceFilesDownload(t *testing.T) {
	f := newSharingFixture(t)
	blobs, err := blobstore.NewLocalFS(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	f.srv.blobs = blobs
	th := f.thread("private", false)

	// Pack a staged folder the way a sandbox does.
	dir := filepath.Join(t.TempDir(), "stage")
	for rel, body := range map[string]string{".git/cloud-base.json": "[]", "report.md": "# Findings\n", "site/index.html": "<h1>hi</h1>\n"} {
		writeTestFile(t, dir, rel, body)
	}
	ep := &cloudsync.Endpoint{}
	pull, err := cloudsync.PullFromNode(f.ctx, func(ctx context.Context, q cloudsync.Request) (cloudsync.Response, error) {
		return ep.Handle(ctx, q, true)
	},
		&cloudsync.Uploader{Blobs: blobs, Store: f.store}, cloudsync.PullRequest{WorkspaceID: f.teamWS.ID, ThreadID: th.ID, FolderKey: "workspace",
			NodeReq: cloudsync.Request{Kind: cloudsync.Changes, Dir: dir, Limits: cloudsync.Policy()}})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	if _, err := f.store.SaveCloudWorkspace(f.ctx, db.CloudWorkspaceSave{ThreadID: th.ID, WorkspaceID: f.teamWS.ID, BlobKey: pull.BlobKey, SHA256: pull.ArchiveSHA256,
		Bytes: pull.ArchiveBytes, Summary: pull.Summary, At: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	var meta protocol.ThreadCloudChanges
	rec := f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/threads/"+th.ID+"/cloud-changes", nil)
	if _ = json.Unmarshal(rec.Body.Bytes(), &meta); !meta.Downloadable || meta.Workspace == nil || meta.Workspace.Files != 2 {
		t.Fatalf("cloud-changes: %s", rec.Body)
	}
	rec = f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/threads/"+th.ID+"/cloud-changes/download", nil)
	zr, err := zip.NewReader(bytes.NewReader(rec.Body.Bytes()), int64(rec.Body.Len()))
	if rec.Code != http.StatusOK || err != nil {
		t.Fatalf("zip: %d %v", rec.Code, err)
	}
	names := map[string]bool{}
	for _, zf := range zr.File {
		names[zf.Name] = true
	}
	if !names["workspace/report.md"] || !names["workspace/site/index.html"] {
		t.Fatalf("zip has %v", names)
	}
	rec = f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/threads/"+th.ID+"/cloud-changes/download?format=patch", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "+# Findings") {
		t.Fatalf("patch: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/threads/"+th.ID+"/cloud-changes/download", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("a viewer of a private thread downloaded its files: %d", rec.Code)
	}
	// The sweep keeps files a thread still refers to.
	if _, err := f.srv.CleanupExpiredCloudSync(f.ctx, now); err != nil {
		t.Fatal(err)
	}
	if ok, _ := blobs.Exists(f.ctx, pull.BlobKey); !ok {
		t.Fatal("the retention sweep deleted saved files")
	}
}

func writeTestFile(t *testing.T, root, rel, body string) {
	t.Helper()
	full := filepath.Join(root, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

type apiRestorer struct {
	svc   *sandbox.Service
	hold  chan struct{}
	mu    sync.Mutex
	fail  string
	calls int
}

func (r *apiRestorer) RestoreFiles(ctx context.Context, st *sandbox.Started, _ string) error {
	select {
	case <-r.hold:
	case <-ctx.Done():
		return ctx.Err()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls++
	if r.fail != "" {
		return errors.New(r.fail)
	}
	r.svc.SetFiles(ctx, st.Row.ID, protocol.CloudFilesReady, "/workspace/web", "")
	return nil
}

// A shell says "Restoring files" and opens in the project once it is there; after a failure it says
// why instead of opening on an empty folder, and opening it again retries.
func TestCloudShellWaitsForFiles(t *testing.T) {
	f := newSharingFixture(t)
	ctx := f.ctx
	e2bSrv := e2btest.New(e2btest.Options{APIKey: "k"})
	t.Cleanup(e2bSrv.Close)
	svcID := fmt.Sprintf("svc_files_%d", time.Now().UnixNano())
	raw, _ := json.Marshal(protocol.CloudServiceE2BConfig{APIURL: e2bSrv.URL, SandboxURL: e2bSrv.URL})
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: svcID, Provider: "e2b", Enabled: true, Source: "db", Config: raw, APIKey: "k"}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: svcID, ServerWSURL: "ws://test/ws/nodes", NoPrepare: true,
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderE2B: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("not this test's service")
			}
			return e2b.New(e2b.Config{APIKey: r.APIKey, APIURL: e2bSrv.URL, SandboxURL: e2bSrv.URL})
		}}})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	rst := &apiRestorer{svc: svc, hold: make(chan struct{}), fail: "Couldn't clone web: network error"}
	svc.SetFilesRestorer(rst)
	f.srv.SetCloud(svc)
	ts := httptest.NewServer(f.srv.Router())
	t.Cleanup(ts.Close)
	th := f.thread("workspace", false)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	rec := f.do(f.creatorTok, f.teamWS.ID, "POST", "/api/threads/"+th.ID+"/sandbox/wake", nil)
	var sb protocol.CloudSandbox
	if _ = json.Unmarshal(rec.Body.Bytes(), &sb); rec.Code != http.StatusOK || sb.FilesState != protocol.CloudFilesRestoring {
		t.Fatalf("wake answers before the files are there, and says so: %d %s", rec.Code, rec.Body)
	}
	open := func(wantLast string) []shellControlMsg {
		conn, _, err := dialShellWS(t, ts.URL, "/ws/cloud/sandboxes/"+sb.ID+"/shell", f.creatorTok, f.teamWS.ID)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		_, ctrls := readShellUntil(t, conn, "", 10*time.Second)
		if last := ctrls[len(ctrls)-1]; last.Type != wantLast {
			t.Fatalf("shell ended with %+v, want %s", ctrls, wantLast)
		}
		return ctrls
	}
	go func() {
		time.Sleep(300 * time.Millisecond)
		close(rst.hold)
	}()
	got := open("error")
	if last := got[len(got)-1]; got[0].Stage != "restoring" || last.Code != "files_not_restored" || last.Message != "Couldn't clone web: network error" {
		t.Fatalf("frames %+v", got)
	}
	rst.mu.Lock()
	rst.fail = ""
	rst.mu.Unlock()
	got = open("ready")
	if last := got[len(got)-1]; last.Cwd != "/workspace/web" || rst.calls != 2 {
		t.Fatalf("frames %+v after %d restores", got, rst.calls)
	}
	if row, _ := f.store.GetCloudSandbox(ctx, sb.ID); row.UsedAt == nil {
		t.Fatal("a shell counts as use: its files must be saved")
	}
}
