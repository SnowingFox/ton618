package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/sandbox/providers/fake"
)

type failingDriveBlobStore struct {
	blobstore.Store
	failPut atomic.Bool
}

func (f *failingDriveBlobStore) Put(ctx context.Context, key string, r io.Reader, opts ...blobstore.PutOption) (int64, error) {
	if f.failPut.Load() {
		return 0, errors.New("simulated storage outage during retire flush")
	}
	return f.Store.Put(ctx, key, r, opts...)
}

// Recheck finding #1 (API): Reassigning (recruit or PATCH) or detaching a cloud crew thread when
// flushing its running sandbox's .drive mirror fails MUST abort with 502 drive_flush_failed,
// preserve the previous captain binding, and keep unsaved local files intact until retry succeeds.
func TestCaptainReassignAndDetachAbortOnDriveFlushFailure(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	localBlobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	blobs := &failingDriveBlobStore{Store: localBlobs}
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "Drive Retire API WS",
		Slug: "drive-retire-api-" + fmt.Sprintf("%d", time.Now().UnixNano()),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	owner, err := store.CreateUser(ctx, protocol.User{
		WorkspaceID: ws.ID,
		Email:       fmt.Sprintf("owner-%d@drive-retire.test", time.Now().UnixNano()),
		Name:        "Owner",
		Role:        "owner",
	})
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]auth.Principal{
		"tok_owner": {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: owner.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
	}
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	srv := NewServer(Dependencies{
		Config:    cfg,
		DB:        store,
		BlobStore: blobs,
		NodeHub:   hub,
		Auth:      fakeResolver{tokens: tokens},
	})

	svcID := fmt.Sprintf("svc_retire_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true})
	t.Cleanup(drv.Close)
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: svcID, Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
	}, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_sandboxes WHERE service_id = $1`, svcID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM cloud_services WHERE id = $1`, svcID)
	})
	scfg, _ := sandbox.LoadConfig(func(string) string { return "" })
	scfg.Provider = "e2b"
	cloudSvc := sandbox.New(sandbox.Options{
		Store: store, Config: scfg, Scope: "drive-retire-api-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) {
				if r.ID != svcID {
					return nil, errors.New("wrong service")
				}
				return drv, nil
			},
		},
		ServerWSURL: "ws://test/ws/nodes", ServerBaseURL: "https://cloud.example",
	})
	if err := cloudSvc.LoadServices(ctx); err != nil {
		t.Fatal(err)
	}
	srv.SetCloud(cloudSvc)
	router := srv.Router()

	cloudTgt, err := store.EnsureCloudTarget(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	capA, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: cloudTgt.ID, Title: "Captain A", IsCaptain: true, CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	capB, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: cloudTgt.ID, Title: "Captain B", IsCaptain: true, CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	sbRoot := t.TempDir()
	driveDir := filepath.Join(sbRoot, drive.SandboxDriveDirName)
	if err := os.MkdirAll(driveDir, 0o755); err != nil {
		t.Fatal(err)
	}
	crew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: cloudTgt.ID, Title: "Crew 1", CaptainID: capA.ID, Cwd: sbRoot, CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	sbID := sandbox.NewSandboxID()
	now := time.Now().UTC()
	if _, err := store.CreateCloudSandbox(ctx, db.CloudSandboxRow{
		ID: sbID, RequestID: sandbox.NewRequestID(), WorkspaceID: ws.ID,
		Kind: string(protocol.CloudSandboxKindThread), ThreadID: crew.ID,
		ServiceID: svcID, Provider: "fake", State: protocol.CloudSandboxRunning,
		RequestedAt: now, StartedAt: &now,
	}, db.CloudEventRow{Type: protocol.CloudEventCreated, ToState: string(protocol.CloudSandboxRunning), ActorKind: protocol.CloudActorSystem}); err != nil {
		t.Fatal(err)
	}
	_, _ = store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET state = 'running' WHERE id = $1`, sbID)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(sandbox.NodeIDFor(sbID), ws.ID, "", ""))

	// Write an unsaved local file in the running sandbox's .drive mirror bound to capA.
	unsavedFile := filepath.Join(driveDir, "report.txt")
	unsavedBody := "unsaved-captain-a-report"
	if err := os.WriteFile(unsavedFile, []byte(unsavedBody), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(driveDir, ".ton618-sync.json"), []byte(`{"captainId":"`+capA.ID+`","files":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	doJSON := func(method, urlPath, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, urlPath, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok_owner")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Outage active: recruit, detach, and PATCH captainId MUST all fail with 502 drive_flush_failed,
	// leaving crew bound to capA and report.txt preserved on disk.
	blobs.failPut.Store(true)
	for _, tc := range []struct {
		name, method, path, body string
	}{
		{"recruit", http.MethodPost, "/api/captains/" + capB.ID + "/crew", `{"threadId":"` + crew.ID + `"}`},
		{"detach", http.MethodDelete, "/api/captains/" + capA.ID + "/crew/" + crew.ID, ""},
		{"patch", http.MethodPatch, "/api/threads/" + crew.ID, `{"captainId":"` + capB.ID + `"}`},
	} {
		rec := doJSON(tc.method, tc.path, tc.body)
		if rec.Code != http.StatusBadGateway || codeOf(rec) != "drive_flush_failed" {
			t.Fatalf("%s during storage outage: got %d %s, want 502 drive_flush_failed", tc.name, rec.Code, rec.Body.String())
		}
		gotThread, err := store.GetThread(ctx, crew.ID)
		if err != nil || gotThread.CaptainID != capA.ID {
			t.Fatalf("%s mutated captainId on failed flush: got=%q want=%q err=%v", tc.name, gotThread.CaptainID, capA.ID, err)
		}
		gotFile, err := os.ReadFile(unsavedFile)
		if err != nil || string(gotFile) != unsavedBody {
			t.Fatalf("%s lost unsaved local file: err=%v got=%q", tc.name, err, string(gotFile))
		}
	}

	// Once storage recovers, recruiting into capB flushes report.txt to capA, clears .drive, and reassigns.
	blobs.failPut.Store(false)
	rec := doJSON(http.MethodPost, "/api/captains/"+capB.ID+"/crew", `{"threadId":"`+crew.ID+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("recruit after recovery: got %d %s", rec.Code, rec.Body.String())
	}
	if _, err := srv.drive.LookupFileMeta(ctx, capA.ID, "report.txt", 0); err != nil {
		t.Fatalf("expected report.txt flushed to capA on recovery: %v", err)
	}
	if _, err := srv.drive.LookupFileMeta(ctx, capB.ID, "report.txt", 0); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("report.txt must not leak into capB, err=%v", err)
	}
	if entries, err := os.ReadDir(driveDir); err != nil || len(entries) != 0 {
		t.Fatalf("expected .drive cleared after successful flush, got %d entries err=%v", len(entries), err)
	}
	gotThread, err := store.GetThread(ctx, crew.ID)
	if err != nil || gotThread.CaptainID != capB.ID {
		t.Fatalf("expected crew reassigned to capB, got %q err=%v", gotThread.CaptainID, err)
	}
}
