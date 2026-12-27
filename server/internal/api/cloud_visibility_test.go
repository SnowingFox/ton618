package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// cloudOn wires a fake (recorded) cloud service into the fixture's server.
func cloudOn(t *testing.T, f *sharingFixture) *sandbox.Service {
	t.Helper()
	ctx := context.Background()
	svcID := fmt.Sprintf("svc_vis_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true})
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
	svc := sandbox.New(sandbox.Options{Store: f.store, Config: cfg, Scope: "api-vis-test",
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
	return svc
}

// TON-209 (captain check 1): a project's thread in the cloud runs in /workspace (the
// coordinator writes that sandbox path to thread.cwd); moving it back to the device must run in
// the device folder again, never /workspace.
func TestCloudThreadBackToDeviceRunsInItsFolder(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	cloudOn(t, f)
	proj, err := f.store.CreateProject(ctx, protocol.Project{WorkspaceID: f.teamWS.ID, Name: "ton618-folder", TargetID: "tgt-" + f.teamWS.ID, Cwd: "/Users/someone/ton618", RepoURL: "https://github.com/acme/web.git"})
	if err != nil {
		t.Fatal(err)
	}
	th := f.thread("workspace", false)
	th.ProjectID, th.Cwd = proj.ID, proj.Cwd
	if th, err = f.store.UpdateThread(ctx, th); err != nil {
		t.Fatal(err)
	}
	if rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"runOn": "cloud"}); rec.Code != http.StatusOK {
		t.Fatalf("Continue in cloud: %d %s", rec.Code, rec.Body)
	}
	// What a cloud turn leaves behind (coordinator: cwd = the sandbox path).
	cloudTh, _ := f.store.GetThread(ctx, th.ID)
	if cloudTh.Cwd == proj.Cwd {
		t.Fatalf("a cloud thread must not keep the device folder as its cwd: %q", cloudTh.Cwd)
	}
	cloudTh.Cwd = protocol.MachineWorkspaceRoot
	if _, err := f.store.UpdateThread(ctx, cloudTh); err != nil {
		t.Fatal(err)
	}
	rec := f.do(f.creatorTok, f.teamWS.ID, "PATCH", "/api/threads/"+th.ID, map[string]any{"targetId": "tgt-" + f.teamWS.ID})
	if rec.Code != http.StatusOK {
		t.Fatalf("back to the device: %d %s", rec.Code, rec.Body)
	}
	var back protocol.Thread
	_ = json.Unmarshal(rec.Body.Bytes(), &back)
	if back.Cwd != proj.Cwd || back.WorktreePath != "" || back.RunOn == "cloud" {
		t.Fatalf("back on the device: cwd %q worktree %q runOn %q, want the folder %q", back.Cwd, back.WorktreePath, back.RunOn, proj.Cwd)
	}
}

// GET /threads/{id}/cloud-usage counts every sandbox the thread used and returns the newest
// (ended ones too); viewers get no cost. PATCH /cloud/default-size is admin-only and on the ladder.
func TestThreadCloudUsageAndDefaultSize(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()
	svc := cloudOn(t, f)
	th := f.thread("workspace", false)
	for i := 0; i < 2; i++ {
		st, err := svc.Ensure(ctx, sandbox.StartRequest{WorkspaceID: f.teamWS.ID, OwnerUserID: f.creator.ID, ThreadID: th.ID, Kind: protocol.CloudSandboxKindThread})
		id := ""
		if err == nil {
			id = st.Row.ID
		} else if live, lerr := f.store.GetLiveThreadSandbox(ctx, th.ID); lerr == nil {
			id = live.ID
		}
		if id != "" {
			_, _ = svc.Kill(ctx, id, seenNow(t, f.store, id), sandbox.Actor{Kind: protocol.CloudActorPolicy}, protocol.CloudEndIdle)
		}
	}
	rec := f.do(f.creatorTok, f.teamWS.ID, "GET", "/api/threads/"+th.ID+"/cloud-usage", nil)
	var u protocol.CloudThreadUsage
	_ = json.Unmarshal(rec.Body.Bytes(), &u)
	if rec.Code != http.StatusOK || u.Sandboxes != 2 || u.Latest == nil || u.Latest.State != protocol.CloudSandboxKilled || !u.ShowsCost {
		t.Fatalf("owner usage: %d %+v", rec.Code, u)
	}
	rec = f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/threads/"+th.ID+"/cloud-usage", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &u)
	if rec.Code != http.StatusOK || u.ShowsCost || u.CostMicros != 0 {
		t.Fatalf("viewer usage must hide cost: %d %+v", rec.Code, u)
	}

	if rec := f.do(f.viewerTok, f.teamWS.ID, "PATCH", "/api/cloud/default-size", map[string]any{"size": "xlarge"}); rec.Code != http.StatusForbidden {
		t.Fatalf("viewer set the default size: %d %s", rec.Code, rec.Body)
	}
	if rec := f.do(f.adminTok, f.teamWS.ID, "PATCH", "/api/cloud/default-size", map[string]any{"size": "giant"}); rec.Code != http.StatusUnprocessableEntity {
		t.Fatalf("unknown size: %d %s", rec.Code, rec.Body)
	}
	rec = f.do(f.adminTok, f.teamWS.ID, "PATCH", "/api/cloud/default-size", map[string]any{"size": "xlarge"})
	var cfg protocol.CloudConfig
	_ = json.Unmarshal(rec.Body.Bytes(), &cfg)
	if rec.Code != http.StatusOK || cfg.DefaultSize != "xlarge" || cfg.WorkspaceDefaultSize != "xlarge" {
		t.Fatalf("admin set: %d %s", rec.Code, rec.Body)
	}
	rec = f.do(f.viewerTok, f.teamWS.ID, "GET", "/api/cloud", nil)
	cfg = protocol.CloudConfig{}
	_ = json.Unmarshal(rec.Body.Bytes(), &cfg)
	if cfg.DefaultSize != "xlarge" || cfg.CanSetDefaultSize {
		t.Fatalf("viewer config: %s", rec.Body)
	}
}
