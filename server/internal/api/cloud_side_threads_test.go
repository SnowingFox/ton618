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
	"github.com/SnowingFox/ton618/server/internal/grants"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

// TON-217 API & security tests:
//   - GET /api/threads/{sideId}/sandbox, /cloud-usage, and /api/cloud/sandboxes?threadId={sideId}
//     resolve to the parent thread's sandbox (checking caller visibility & state-only scoping);
//   - PATCH /api/threads/{parentId} moving parent off Cloud while its sandbox is held by a side
//     thread is blocked with 409 thread_running; once released, moving parent off Cloud succeeds
//     and syncs side thread runtime/target;
//   - Deleting a side thread never kills the parent's cloud sandbox;
//   - Sandbox node credential frames allow main thread write, refuse side thread write, and clamp
//     side thread empty-action requests to read-only.
func TestCloudSideThreadAPIEndpointsRuntimeSwitchAndCredentials(t *testing.T) {
	f := newSharingFixture(t)
	ctx := context.Background()

	svcID := fmt.Sprintf("svc_api_side_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true})
	t.Cleanup(drv.Close)
	if _, err := f.store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = f.store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	cfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	cfg.Provider = "e2b"
	svc := sandbox.New(sandbox.Options{
		Store: f.store, Config: cfg, Scope: "api-side-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != svcID {
					return nil, errors.New("not this test's service")
				}
				return drv, nil
			},
		},
		ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example",
	})
	if err := svc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	f.srv.SetCloud(svc)

	// Create a project pinned to github.com/acme/widgets, move main thread to Cloud, then create a side thread beside it.
	proj, err := f.store.CreateProject(ctx, protocol.Project{
		WorkspaceID: f.teamWS.ID, Name: "Widgets " + randomHex(3), TargetID: "tgt-" + f.teamWS.ID,
		Cwd: "/srv/widgets", RepoURL: "https://github.com/acme/widgets.git", DefaultBranch: "main",
		CreatedByUserID: f.creator.ID,
	})
	if err != nil {
		t.Fatalf("create project: %v", err)
	}
	parent := f.thread("workspace", false)
	parent.ProjectID = proj.ID
	if parent, err = f.store.UpdateThread(ctx, parent); err != nil {
		t.Fatalf("attach project to parent thread: %v", err)
	}
	rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodPatch, "/api/threads/"+parent.ID, map[string]any{"runOn": "cloud"})
	if rec.Code != http.StatusOK {
		t.Fatalf("Continue in cloud: %d %s", rec.Code, rec.Body)
	}
	rec = f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, "/api/threads/"+parent.ID+"/side-threads", map[string]any{})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create side thread: %d %s", rec.Code, rec.Body)
	}
	side := decodeBody[protocol.Thread](t, rec)

	// Start a sandbox owned by parent.
	st, err := svc.Ensure(ctx, sandbox.StartRequest{
		WorkspaceID: f.teamWS.ID, OwnerUserID: f.creator.ID, ThreadID: parent.ID, ProjectID: proj.ID, Kind: protocol.CloudSandboxKindThread,
	})
	if err != nil {
		t.Fatalf("Ensure parent sandbox: %v", err)
	}
	row := st.Row

	// 1. GET /api/threads/{sideId}/sandbox resolves to parent's sandbox for owner, viewer (state-only), 404 for outsider.
	rec = f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, "/api/threads/"+side.ID+"/sandbox", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("creator GET side/sandbox: %d %s", rec.Code, rec.Body)
	}
	gotSB := decodeBody[protocol.CloudSandbox](t, rec)
	if gotSB.ID != row.ID || gotSB.ThreadID != parent.ID {
		t.Fatalf("side/sandbox returned %+v, want id=%s threadId=%s", gotSB, row.ID, parent.ID)
	}
	rec = f.do(f.viewerTok, f.teamWS.ID, http.MethodGet, "/api/threads/"+side.ID+"/sandbox", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer GET side/sandbox: %d %s", rec.Code, rec.Body)
	}
	viewerSB := decodeBody[protocol.CloudSandbox](t, rec)
	if viewerSB.ID != row.ID || viewerSB.ProviderRef != "" {
		t.Fatalf("viewer side/sandbox should be state-only: %+v", viewerSB)
	}
	if rec := f.do(f.outsideTok, f.otherWS.ID, http.MethodGet, "/api/threads/"+side.ID+"/sandbox", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("outsider GET side/sandbox: %d, want 404", rec.Code)
	}

	// 2. GET /api/threads/{sideId}/cloud-usage resolves to parent's sandboxes (showsCost respects viewer role).
	rec = f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, "/api/threads/"+side.ID+"/cloud-usage", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("creator GET side/cloud-usage: %d %s", rec.Code, rec.Body)
	}
	ownerUsage := decodeBody[protocol.CloudThreadUsage](t, rec)
	if ownerUsage.Sandboxes != 1 || !ownerUsage.ShowsCost || ownerUsage.Latest == nil || ownerUsage.Latest.ID != row.ID {
		t.Fatalf("creator side/cloud-usage = %+v", ownerUsage)
	}
	rec = f.do(f.viewerTok, f.teamWS.ID, http.MethodGet, "/api/threads/"+side.ID+"/cloud-usage", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("viewer GET side/cloud-usage: %d %s", rec.Code, rec.Body)
	}
	viewerUsage := decodeBody[protocol.CloudThreadUsage](t, rec)
	if viewerUsage.Sandboxes != 1 || viewerUsage.ShowsCost || viewerUsage.Latest == nil || viewerUsage.Latest.ID != row.ID {
		t.Fatalf("viewer side/cloud-usage = %+v", viewerUsage)
	}

	// 3. GET /api/cloud/sandboxes?threadId={sideId} resolves to parent's sandboxes.
	rec = f.do(f.creatorTok, f.teamWS.ID, http.MethodGet, "/api/cloud/sandboxes?threadId="+side.ID, nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), row.ID) {
		t.Fatalf("list sandboxes by side threadId: %d %s", rec.Code, rec.Body)
	}

	// 3b. POST /api/threads/{sideId}/sandbox/wake resolves to the parent sandbox owner and never
	//     creates a second billed sandbox keyed to the side thread (FL-20 CR #29).
	rec = f.do(f.viewerTok, f.teamWS.ID, http.MethodPost, "/api/threads/"+side.ID+"/sandbox/wake", map[string]any{})
	if rec.Code != http.StatusForbidden {
		t.Fatalf("viewer side wake: got %d %s, want 403", rec.Code, rec.Body)
	}
	rec = f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, "/api/threads/"+side.ID+"/sandbox/wake", map[string]any{})
	if rec.Code != http.StatusOK {
		t.Fatalf("creator side wake: got %d %s, want 200", rec.Code, rec.Body)
	}
	woke := decodeBody[protocol.CloudSandbox](t, rec)
	if woke.ID != row.ID || woke.ThreadID != parent.ID {
		t.Fatalf("side wake returned %+v, want parent sandbox id=%s threadId=%s", woke, row.ID, parent.ID)
	}
	if _, err := f.store.GetLiveThreadSandbox(ctx, side.ID); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("side thread must not own a separate sandbox row, err=%v", err)
	}

	// 4. Node credential enforcement on sandbox node:
	//    - main thread write -> allowed with main thread principal;
	//    - side thread write -> DENIED;
	//    - side thread default/empty action -> clamped to ActionRead with parent thread principal;
	//    - unrelated thread -> thread principal dropped.
	broker := &fakeBroker{}
	f.srv.grants = broker
	sbIdentity := node.NodeIdentity{NodeID: sandbox.NodeIDFor(row.ID), WorkspaceID: f.teamWS.ID, Kind: "sandbox", MachineID: row.ID}
	frame := func(p node.CredentialRequestPayload) node.Frame {
		raw, _ := json.Marshal(p)
		return node.Frame{ID: "f1", Type: node.FrameCredential, Payload: raw}
	}
	// Main write: allowed.
	broker.last = grants.Request{}
	if _, err := f.srv.HandleNodeFrame(sbIdentity, frame(node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "acme/widgets.git", Purpose: "git-credential", ThreadID: parent.ID, Action: "write",
	})); err != nil {
		t.Fatalf("main thread write credential failed: %v", err)
	}
	if broker.last.Action != grants.ActionWrite {
		t.Fatalf("main action = %s, want write", broker.last.Action)
	}
	// Side non-read actions (write, empty, unknown) MUST fail closed before hitting the broker.
	for _, action := range []string{"write", "WRITE", "", "unknown"} {
		broker.last = grants.Request{}
		if _, err := f.srv.HandleNodeFrame(sbIdentity, frame(node.CredentialRequestPayload{
			Protocol: "https", Host: "github.com", Path: "acme/widgets.git", Purpose: "git-credential", ThreadID: side.ID, Action: action,
		})); err == nil {
			t.Fatalf("side thread %q credential must be refused", action)
		}
		if broker.last.Connector != "" {
			t.Fatalf("side thread %q request must not reach broker: %+v", action, broker.last)
		}
	}
	// Main thread empty/unknown action also fails closed before hitting the broker.
	for _, action := range []string{"", "admin"} {
		broker.last = grants.Request{}
		if _, err := f.srv.HandleNodeFrame(sbIdentity, frame(node.CredentialRequestPayload{
			Protocol: "https", Host: "github.com", Path: "acme/widgets.git", Purpose: "git-credential", ThreadID: parent.ID, Action: action,
		})); err == nil {
			t.Fatalf("main thread %q credential must fail closed", action)
		}
		if broker.last.Connector != "" {
			t.Fatalf("main thread %q request must not reach broker: %+v", action, broker.last)
		}
	}
	// Side explicit read action succeeds with ActionRead.
	broker.last = grants.Request{}
	if _, err := f.srv.HandleNodeFrame(sbIdentity, frame(node.CredentialRequestPayload{
		Protocol: "https", Host: "github.com", Path: "acme/widgets.git", Purpose: "git-credential", ThreadID: side.ID, Action: "read",
	})); err != nil {
		t.Fatalf("side thread read credential failed: %v", err)
	}
	if broker.last.Action != grants.ActionRead {
		t.Fatalf("side thread read action = %s, want read", broker.last.Action)
	}

	// 5. Moving parent off Cloud or archiving parent while a side thread holds the sandbox lease
	//    is blocked with 409 thread_running!
	releaseSide := svc.HoldSide(ctx, st, "trn_side_active", "trn_side_active")
	rec = f.do(f.creatorTok, f.teamWS.ID, http.MethodPatch, "/api/threads/"+parent.ID, map[string]any{"targetId": "tgt-" + f.teamWS.ID})
	if rec.Code != http.StatusConflict || codeOf(rec) != "thread_running" {
		releaseSide(ctx)
		t.Fatalf("move parent off Cloud while side holds sandbox: %d %s, want 409 thread_running", rec.Code, rec.Body)
	}
	rec = f.do(f.creatorTok, f.teamWS.ID, http.MethodPatch, "/api/threads/"+parent.ID, map[string]any{"archived": true})
	if rec.Code != http.StatusConflict || codeOf(rec) != "thread_running" {
		releaseSide(ctx)
		t.Fatalf("archive parent while side holds sandbox: %d %s, want 409 thread_running", rec.Code, rec.Body)
	}
	releaseSide(ctx)

	// 5b. A stale DB busy_holder left over after a server crash (no in-process lease) must NOT lock
	//     out runtime switching.
	stale := "trn_crashed"
	if _, err := f.store.TransitionCloudSandbox(ctx, row.ID, -1, "", db.CloudSandboxPatch{BusyHolder: &stale}, nil); err != nil {
		t.Fatalf("seed stale busy_holder: %v", err)
	}

	// 6. Deleting a second side thread never kills the parent's sandbox.
	rec = f.do(f.creatorTok, f.teamWS.ID, http.MethodPost, "/api/threads/"+parent.ID+"/side-threads", map[string]any{})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create side2: %d %s", rec.Code, rec.Body)
	}
	side2 := decodeBody[protocol.Thread](t, rec)
	if rec := f.do(f.creatorTok, f.teamWS.ID, http.MethodDelete, "/api/threads/"+side2.ID, nil); rec.Code != http.StatusNoContent {
		t.Fatalf("delete side2: %d %s", rec.Code, rec.Body)
	}
	time.Sleep(80 * time.Millisecond)
	if afterDel, err := f.store.GetCloudSandbox(ctx, row.ID); err != nil || afterDel.State != protocol.CloudSandboxRunning {
		t.Fatalf("deleting side thread ended parent's sandbox: %+v err=%v", afterDel, err)
	}

	// 7. Once idle, moving parent off Cloud succeeds AND syncs remaining side thread's target to the device.
	rec = f.do(f.creatorTok, f.teamWS.ID, http.MethodPatch, "/api/threads/"+parent.ID, map[string]any{"targetId": "tgt-" + f.teamWS.ID})
	if rec.Code != http.StatusOK {
		t.Fatalf("move parent off Cloud when idle: %d %s", rec.Code, rec.Body)
	}
	syncedSide, err := f.store.GetThread(ctx, side.ID)
	if err != nil {
		t.Fatalf("reload side thread: %v", err)
	}
	if syncedSide.TargetID != "tgt-"+f.teamWS.ID {
		t.Fatalf("side thread targetId after parent moved = %q, want tgt-%s", syncedSide.TargetID, f.teamWS.ID)
	}
}
