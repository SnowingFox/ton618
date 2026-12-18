package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// Cloud routes and Continue in cloud (TON-203): PATCH runOn=cloud moves a thread to the
// workspace cloud target with its own branch; viewers of a cloud thread can't run git writes
// in its sandbox; a thread's sandbox reads are scoped; operator routes refuse workspace admins.
func TestCloudContinueInCloudAndAccess(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()

	// Cloud off: runOn=cloud is a calm 503.
	th := f.thread("workspace", false)
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusServiceUnavailable || codeOf(rec) != protocol.CloudErrUnavailable {
		t.Fatalf("Cloud off: %d %s", rec.Code, rec.Body)
	}

	// Cloud on: a fake (recorded) service on this database.
	svcID := fmt.Sprintf("svc_api_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true})
	t.Cleanup(drv.Close)
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{ID: svcID, Name: "local", Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`)}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: "api-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
			if r.ID != svcID {
				return nil, errors.New("not this test's service")
			}
			return drv, nil
		}},
		ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example"})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)

	// The viewer can't move someone else's thread; the creator can.
	if rec := f.do(f.viewerTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer moved the thread: %d %s", rec.Code, rec.Body)
	}
	rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"})
	if rec.Code != http.StatusOK {
		t.Fatalf("Continue in cloud: %d %s", rec.Code, rec.Body)
	}
	var moved protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &moved)
	if moved.RunOn != "cloud" || moved.TargetID != db.CloudTargetID(f.teamWS.ID) || !strings.HasPrefix(moved.Branch, "ton618/") {
		t.Fatalf("moved thread: runOn=%q target=%q branch=%q", moved.RunOn, moved.TargetID, moved.Branch)
	}
	// The cloud target never shows in target lists.
	rec = f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/targets", nil)
	if strings.Contains(rec.Body.String(), db.CloudTargetID(f.teamWS.ID)) {
		t.Fatal("GET /targets lists the cloud target")
	}

	// A sandbox for it (running), then the routes.
	st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: f.teamWS.ID, OwnerUserID: f.creator.ID, ThreadID: th.ID, Kind: protocol.CloudSandboxKindThread})
	if err == nil {
		// Recorded fake: no agent ever connects, so Ensure may fail at bootstrap; either way a row exists.
		_ = st
	}
	row, err := f.store.GetLiveThreadSandbox(ctx, th.ID)
	if err != nil {
		rows, _, _ := f.store.ListCloudSandboxes(ctx, db.CloudSandboxFilter{WorkspaceID: f.teamWS.ID, ThreadID: th.ID, Limit: 1})
		if len(rows) == 0 {
			t.Fatalf("no sandbox row: %v", err)
		}
		row = rows[0]
	}
	// Owner: full view; viewer of the workspace thread: state only (no cost).
	rec = f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/cloud/sandboxes/"+row.ID, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"canManage":true`) {
		t.Fatalf("owner detail: %d %s", rec.Code, rec.Body)
	}
	rec = f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/cloud/sandboxes/"+row.ID, nil)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), `"canManage":true`) || strings.Contains(rec.Body.String(), `"events":[{`) {
		t.Fatalf("viewer detail must be state only: %d %s", rec.Code, rec.Body)
	}
	// The viewer can't act on it; another workspace can't see it.
	if rec := f.do(f.viewerTok, f.teamWS.ID, "POST", "/api/cloud/sandboxes/"+row.ID+"/kill", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer killed the sandbox: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.outsideTok, f.otherWS.ID, "GET", "/api/cloud/sandboxes/"+row.ID, nil); rec.Code != http.StatusNotFound {
		t.Fatalf("other workspace saw the sandbox: %d", rec.Code)
	}
	// Git writes in the sandbox through the shared cloud target need write access to the thread.
	path := "/api/targets/" + db.CloudTargetID(f.teamWS.ID) + "/branches?threadId=" + th.ID
	rec = f.do(f.viewerTok, f.teamWS.ID, "DELETE", path, map[string]any{"cwd": "/workspace/x", "branch": "feature", "force": true})
	if codeOf(rec) != "sandbox_not_running" && rec.Code != http.StatusForbidden && rec.Code != http.StatusNotFound {
		t.Fatalf("viewer git write reached the sandbox: %d %s", rec.Code, rec.Body)
	}
	// Operator routes: a workspace admin is not the operator.
	if rec := f.do(f.adminTok, f.teamWS.ID, "GET", "/api/admin/cloud", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("workspace admin reached the operator page: %d %s", rec.Code, rec.Body)
	}
	// GET /api/cloud: enabled, with the service summary and no endpoints or keys.
	rec = f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/cloud", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"enabled":true`) || strings.Contains(rec.Body.String(), "apiKey") {
		t.Fatalf("GET /api/cloud: %d %s", rec.Code, rec.Body)
	}
	// Leaving the cloud ends the sandbox (moved).
	rec = f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"targetId": "tgt-" + f.teamWS.ID})
	if rec.Code != http.StatusOK {
		t.Fatalf("back to the device: %d %s", rec.Code, rec.Body)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		r, _ := f.store.GetCloudSandbox(ctx, row.ID)
		if r.State.Terminal() {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("sandbox still %s after leaving the cloud", r.State)
		}
		time.Sleep(50 * time.Millisecond)
	}
}
