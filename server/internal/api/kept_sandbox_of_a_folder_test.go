package api

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// The sandbox of a thread whose folder still waits for its upload (TON-576) can be opened while it is kept, also from a side
// chat and from a preview. Opening never makes a new one.
func TestOpeningTheKeptSandboxOfAFolder(t *testing.T) {
	f := newGitFolders(t)
	svc, drv := f.cloudWithFake()
	recordAutomations(t, f.srv, f.store)
	cloud, err := f.store.EnsureCloudTarget(f.ctx, f.ws)
	if err != nil {
		t.Fatal(err)
	}
	p := f.create(f.bob, "notes", onlyBobsRepo)
	thread := func(parent string) (th protocol.Thread) {
		t.Helper()
		th, err := f.store.CreateThread(f.ctx, protocol.Thread{WorkspaceID: f.ws, ProjectID: p.ID, TargetID: cloud.ID, RunOn: "cloud", ParentThreadID: parent, CreatedByUserID: f.bob, Title: "t", TitleSource: "user", Harness: protocol.HarnessClaudeCode})
		if err != nil {
			t.Fatal(err)
		}
		return th
	}
	waits := func(th protocol.Thread) protocol.Thread {
		t.Helper()
		if _, err := f.store.UpsertCloudThreadSync(f.ctx, db.CloudThreadSyncRow{ThreadID: th.ID, WorkspaceID: f.ws, ProjectID: p.ID, Mode: "folder", HandoffPending: true, HandoffSourceTargetID: f.mac(f.bob), HandoffSourcePath: p.Cwd}); err != nil {
			t.Fatal(err)
		}
		return th
	}
	preview := func(th protocol.Thread) string {
		t.Helper()
		id := "preview-" + randomHex(12)
		if _, err := f.store.CreateSandboxPreview(f.ctx, db.SandboxPreviewRow{ID: id, WorkspaceID: f.ws, ThreadID: th.ID, OwnerUserID: f.bob, Kind: protocol.SandboxPreviewKindPort, Port: 3000}); err != nil {
			t.Fatal(err)
		}
		return "/api/previews/" + id + "/wake"
	}
	sandboxes := func() (n int) {
		t.Helper()
		if err := f.store.Pool().QueryRow(f.ctx, `SELECT COUNT(*) FROM cloud_sandboxes WHERE workspace_id = $1`, f.ws).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	refused := func(when, path string) {
		t.Helper()
		rec := f.as(f.bob, "POST", path, map[string]any{"source": "manual"})
		var out struct{ Code, Message string }
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if rec.Code != http.StatusConflict || out.Code != "project_device_only" || !strings.Contains(out.Message, "runs only there") {
			t.Errorf("%s: %d %s", when, rec.Code, rec.Body)
		}
	}

	none := waits(thread(""))
	refused("without a sandbox", "/api/threads/"+none.ID+"/sandbox/wake")
	refused("its side chat", "/api/threads/"+thread(none.ID).ID+"/sandbox/wake")
	refused("its preview", preview(none))
	if n := sandboxes(); n != 0 {
		t.Fatalf("%d sandboxes were made", n)
	}

	has := waits(thread(""))
	st, err := svc.Ensure(f.ctx, sandbox.StartRequest{WorkspaceID: f.ws, OwnerUserID: f.bob, ThreadID: has.ID, ProjectID: p.ID, Kind: protocol.CloudSandboxKindThread, SkipAgentBootstrap: true})
	if err != nil {
		t.Fatal(err)
	}
	side := thread(has.ID)
	for when, path := range map[string]string{"the thread": "/api/threads/" + has.ID + "/sandbox/wake", "a side chat": "/api/threads/" + side.ID + "/sandbox/wake", "a preview": preview(has)} {
		if _, err := svc.Pause(f.ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorSystem}, "idle"); err != nil {
			t.Fatal(err)
		}
		if rec := f.as(f.bob, "POST", path, map[string]any{"source": "manual"}); rec.Code != http.StatusOK {
			t.Errorf("%s: %d %s", when, rec.Code, rec.Body)
		}
		if live, err := f.store.GetLiveThreadSandbox(f.ctx, has.ID); err != nil || live.ID != st.Row.ID || live.State != protocol.CloudSandboxRunning {
			t.Errorf("%s: %s is %s, %v", when, live.ID, live.State, err)
		}
	}

	// It is gone at the provider, which only the attempt to open it finds out.
	if _, err := svc.Pause(f.ctx, st.Row.ID, sandbox.Actor{Kind: protocol.CloudActorSystem}, "idle"); err != nil {
		t.Fatal(err)
	}
	drv.Forget(st.Row.ProviderRef)
	refused("its sandbox is gone", "/api/threads/"+has.ID+"/sandbox/wake")
	if n := sandboxes(); n != 1 {
		t.Errorf("%d sandboxes, want the one that is gone", n)
	}
}
