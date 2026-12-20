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

type driveRetireAPIFixture struct {
	store    *db.DB
	blobs    *failingDriveBlobStore
	hub      *node.NodeHub
	cloudSvc *sandbox.Service
	srv      *Server
	router   http.Handler
	ws       protocol.Workspace
	alice    protocol.User
	bob      protocol.User
	cloudTgt protocol.ExecutionTarget
	svcID    string
}

func newDriveRetireAPIFixture(t *testing.T) *driveRetireAPIFixture {
	t.Helper()
	store := openAPITestDB(t)
	ctx := context.Background()
	localBlobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	blobs := &failingDriveBlobStore{Store: localBlobs}
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "Drive Retire Fixture WS",
		Slug: fmt.Sprintf("drive-retire-fix-%d", time.Now().UnixNano()),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	alice, err := store.CreateUser(ctx, protocol.User{
		WorkspaceID: ws.ID,
		Email:       fmt.Sprintf("alice-%d@drive-retire.test", time.Now().UnixNano()),
		Name:        "Alice",
		Role:        "owner",
	})
	if err != nil {
		t.Fatal(err)
	}
	bob, err := store.CreateUser(ctx, protocol.User{
		WorkspaceID: ws.ID,
		Email:       fmt.Sprintf("bob-%d@drive-retire.test", time.Now().UnixNano()),
		Name:        "Bob",
		Role:        "member",
	})
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]auth.Principal{
		"tok_alice": {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: alice.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
		"tok_bob":   {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: bob.ID, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}},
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
		Store: store, Config: scfg, Scope: "drive-retire-fix-test",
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
	cloudTgt, err := store.EnsureCloudTarget(ctx, ws.ID)
	if err != nil {
		t.Fatal(err)
	}
	return &driveRetireAPIFixture{
		store: store, blobs: blobs, hub: hub, cloudSvc: cloudSvc,
		srv: srv, router: srv.Router(), ws: ws, alice: alice, bob: bob,
		cloudTgt: cloudTgt, svcID: svcID,
	}
}

func (f *driveRetireAPIFixture) attachRunningSandbox(t *testing.T, threadID string) (sbID, driveDir string) {
	t.Helper()
	ctx := context.Background()
	sbRoot := t.TempDir()
	driveDir = filepath.Join(sbRoot, drive.SandboxDriveDirName)
	if err := os.MkdirAll(driveDir, 0o755); err != nil {
		t.Fatal(err)
	}
	th, err := f.store.GetThread(ctx, threadID)
	if err != nil {
		t.Fatal(err)
	}
	th.Cwd = sbRoot
	if _, err := f.store.UpdateThread(ctx, th); err != nil {
		t.Fatal(err)
	}
	sbID = sandbox.NewSandboxID()
	now := time.Now().UTC()
	if _, err := f.store.CreateCloudSandbox(ctx, db.CloudSandboxRow{
		ID: sbID, RequestID: sandbox.NewRequestID(), WorkspaceID: f.ws.ID,
		Kind: string(protocol.CloudSandboxKindThread), ThreadID: threadID,
		ServiceID: f.svcID, Provider: "fake", State: protocol.CloudSandboxRunning,
		RequestedAt: now, StartedAt: &now,
	}, db.CloudEventRow{Type: protocol.CloudEventCreated, ToState: string(protocol.CloudSandboxRunning), ActorKind: protocol.CloudActorSystem}); err != nil {
		t.Fatal(err)
	}
	_, _ = f.store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET state = 'running' WHERE id = $1`, sbID)
	f.hub.RegisterEmbedded(node.NewEmbeddedLocalNode(sandbox.NodeIDFor(sbID), f.ws.ID, "", ""))
	return sbID, driveDir
}

func (f *driveRetireAPIFixture) doAlice(method, urlPath, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, urlPath, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer tok_alice")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	f.router.ServeHTTP(rec, req)
	return rec
}

// TON-274: Tightening a captain's visibility (workspace -> private) or removing an editor must
// immediately retire/clear /workspace/.drive on running wider-visibility crew sandboxes while
// leaving still-allowed crew sandboxes intact.
func TestCaptainVisibilityTightenRetiresWiderCrewSandboxMirrors(t *testing.T) {
	f := newDriveRetireAPIFixture(t)
	ctx := context.Background()

	capThread, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.ws.ID, TargetID: f.cloudTgt.ID, Title: "Private Target Captain",
		IsCaptain: true, Visibility: "workspace", CreatedByUserID: f.alice.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := f.srv.drive.PutFile(ctx, drive.PutFileInput{
		WorkspaceID: f.ws.ID, CaptainID: capThread.ID, Path: "secret.txt",
		Author: db.DriveAuthor{Kind: "user", ID: f.alice.ID, Name: "Alice"},
		Body:   strings.NewReader("captain-private-secret"),
	}); err != nil {
		t.Fatal(err)
	}

	crewWS, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.ws.ID, TargetID: f.cloudTgt.ID, Title: "Workspace Crew",
		CaptainID: capThread.ID, Visibility: "workspace", CreatedByUserID: f.alice.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	crewBob, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.ws.ID, TargetID: f.cloudTgt.ID, Title: "Bob Shared Crew",
		CaptainID: capThread.ID, Visibility: "private", CreatedByUserID: f.alice.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if crewBob, err = f.store.SetThreadEditors(ctx, crewBob.ID, []string{f.bob.ID}); err != nil {
		t.Fatal(err)
	}
	crewAliceOnly, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.ws.ID, TargetID: f.cloudTgt.ID, Title: "Alice Only Crew",
		CaptainID: capThread.ID, Visibility: "private", CreatedByUserID: f.alice.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	_, dirWS := f.attachRunningSandbox(t, crewWS.ID)
	_, dirBob := f.attachRunningSandbox(t, crewBob.ID)
	_, dirAlice := f.attachRunningSandbox(t, crewAliceOnly.ID)

	for _, dir := range []string{dirWS, dirBob, dirAlice} {
		if err := os.WriteFile(filepath.Join(dir, "secret.txt"), []byte("captain-private-secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, ".ton618-sync.json"), []byte(`{"captainId":"`+capThread.ID+`","files":{}}`), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Step 1: Restrict captain from workspace -> private (with Bob as editor).
	rec := f.doAlice(http.MethodPatch, "/api/threads/"+capThread.ID, fmt.Sprintf(`{"visibility":"private","editorUserIds":[%q]}`, f.bob.ID))
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH captain visibility->private: got %d %s", rec.Code, rec.Body.String())
	}
	if entries, err := os.ReadDir(dirWS); err != nil || len(entries) != 0 {
		t.Fatalf("workspace crew sandbox .drive must be cleared when captain becomes private; got %d entries err=%v", len(entries), err)
	}
	if _, err := os.Stat(filepath.Join(dirBob, "secret.txt")); err != nil {
		t.Fatalf("Bob-shared crew sandbox should remain intact while Bob is still an editor: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dirAlice, "secret.txt")); err != nil {
		t.Fatalf("Alice-only crew sandbox should remain intact: %v", err)
	}

	// Step 2: Remove Bob from captain's editors -> Bob-shared crew sandbox MUST now be cleared too.
	rec = f.doAlice(http.MethodPatch, "/api/threads/"+capThread.ID, `{"editorUserIds":[]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH captain remove editor: got %d %s", rec.Code, rec.Body.String())
	}
	if entries, err := os.ReadDir(dirBob); err != nil || len(entries) != 0 {
		t.Fatalf("Bob-shared crew sandbox .drive must be cleared when Bob is removed from captain editors; got %d entries err=%v", len(entries), err)
	}
	if _, err := os.Stat(filepath.Join(dirAlice, "secret.txt")); err != nil {
		t.Fatalf("Alice-only crew sandbox should still remain intact: %v", err)
	}
}

// TON-277 #3: Demoting a cloud captain via PATCH /api/captains/{id} or /api/bots/{id} must run
// requireRetireThreadDriveMirror (aborting with 502 on outage, flushing + clearing on recovery).
func TestCaptainDemotionViaCaptainAndBotRoutesRetiresDriveMirror(t *testing.T) {
	for _, routePrefix := range []string{"/api/captains/", "/api/bots/"} {
		t.Run(strings.Trim(routePrefix, "/"), func(t *testing.T) {
			f := newDriveRetireAPIFixture(t)
			ctx := context.Background()

			capThread, err := f.store.CreateThread(ctx, protocol.Thread{
				WorkspaceID: f.ws.ID, TargetID: f.cloudTgt.ID, Title: "Cloud Captain",
				IsCaptain: true, CreatedByUserID: f.alice.ID,
			})
			if err != nil {
				t.Fatal(err)
			}
			_, driveDir := f.attachRunningSandbox(t, capThread.ID)
			unsavedPath := filepath.Join(driveDir, "captain-secret.txt")
			if err := os.WriteFile(unsavedPath, []byte("private-captain-artifact"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(driveDir, ".ton618-sync.json"), []byte(`{"captainId":"`+capThread.ID+`","files":{}}`), 0o600); err != nil {
				t.Fatal(err)
			}

			// Storage outage -> 502 drive_flush_failed, captain stays IsCaptain=true, file preserved.
			f.blobs.failPut.Store(true)
			rec := f.doAlice(http.MethodPatch, routePrefix+capThread.ID, `{"isCaptain":false}`)
			if rec.Code != http.StatusBadGateway || codeOf(rec) != "drive_flush_failed" {
				t.Fatalf("%s demote during outage: got %d %s; want 502 drive_flush_failed", routePrefix, rec.Code, rec.Body.String())
			}
			got, err := f.store.GetThread(ctx, capThread.ID)
			if err != nil || !got.IsCaptain {
				t.Fatalf("captain must remain IsCaptain=true after failed flush: got=%v err=%v", got.IsCaptain, err)
			}
			if _, err := os.Stat(unsavedPath); err != nil {
				t.Fatalf("unsaved file lost on failed demote flush: %v", err)
			}

			// Storage recovers -> flushes file to Drive, clears .drive, demotes captain.
			f.blobs.failPut.Store(false)
			rec = f.doAlice(http.MethodPatch, routePrefix+capThread.ID, `{"isCaptain":false}`)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s demote after recovery: got %d %s", routePrefix, rec.Code, rec.Body.String())
			}
			if _, err := f.srv.drive.LookupFileMeta(ctx, capThread.ID, "captain-secret.txt", 0); err != nil {
				t.Fatalf("expected captain-secret.txt flushed to Drive before demotion: %v", err)
			}
			if entries, err := os.ReadDir(driveDir); err != nil || len(entries) != 0 {
				t.Fatalf("expected .drive cleared on captain demotion, got %d entries err=%v", len(entries), err)
			}
			got, err = f.store.GetThread(ctx, capThread.ID)
			if err != nil || got.IsCaptain {
				t.Fatalf("expected captain demoted to IsCaptain=false, got=%v err=%v", got.IsCaptain, err)
			}
		})
	}
}

// TON-277 #2: Reassigning, detaching, or demoting a thread with an active turn must return
// 409 thread_running without racing or clearing /workspace/.drive.
func TestActiveTurnBlocksReassignDetachAndDemoteWith409(t *testing.T) {
	f := newDriveRetireAPIFixture(t)
	ctx := context.Background()

	capA, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.ws.ID, TargetID: f.cloudTgt.ID, Title: "Captain A", IsCaptain: true, CreatedByUserID: f.alice.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	capB, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.ws.ID, TargetID: f.cloudTgt.ID, Title: "Captain B", IsCaptain: true, CreatedByUserID: f.alice.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	crew, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.ws.ID, TargetID: f.cloudTgt.ID, Title: "Busy Crew", CaptainID: capA.ID, CreatedByUserID: f.alice.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	crewSBID, crewDir := f.attachRunningSandbox(t, crew.ID)
	capSBID, capDir := f.attachRunningSandbox(t, capA.ID)
	if err := os.WriteFile(filepath.Join(crewDir, "in-progress.txt"), []byte("writing"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(capDir, "cap-in-progress.txt"), []byte("writing"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Acquire active sandbox turn leases so hasActiveTurnOrSideTurn reports busy.
	crewRow, err := f.store.GetCloudSandbox(ctx, crewSBID)
	if err != nil {
		t.Fatalf("GetCloudSandbox crew: %v", err)
	}
	releaseCrew, err := f.cloudSvc.HoldChecked(ctx, &sandbox.Started{Row: crewRow}, "turn-crew-active", "turn-crew-active")
	if err != nil {
		t.Fatalf("HoldChecked crew: %v", err)
	}
	defer releaseCrew(context.Background())

	capRow, err := f.store.GetCloudSandbox(ctx, capSBID)
	if err != nil {
		t.Fatalf("GetCloudSandbox cap: %v", err)
	}
	releaseCap, err := f.cloudSvc.HoldChecked(ctx, &sandbox.Started{Row: capRow}, "turn-cap-active", "turn-cap-active")
	if err != nil {
		t.Fatalf("HoldChecked cap: %v", err)
	}
	defer releaseCap(context.Background())

	cases := []struct {
		name, method, path, body string
	}{
		{"recruit", http.MethodPost, "/api/captains/" + capB.ID + "/crew", `{"threadId":"` + crew.ID + `"}`},
		{"detach", http.MethodDelete, "/api/captains/" + capA.ID + "/crew/" + crew.ID, ""},
		{"patch-reassign", http.MethodPatch, "/api/threads/" + crew.ID, `{"captainId":"` + capB.ID + `"}`},
		{"patch-thread-demote", http.MethodPatch, "/api/threads/" + capA.ID, `{"isCaptain":false}`},
		{"patch-captain-demote", http.MethodPatch, "/api/captains/" + capA.ID, `{"isCaptain":false}`},
		{"patch-bot-demote", http.MethodPatch, "/api/bots/" + capA.ID, `{"isCaptain":false}`},
	}
	for _, tc := range cases {
		rec := f.doAlice(tc.method, tc.path, tc.body)
		if rec.Code != http.StatusConflict || codeOf(rec) != "thread_running" {
			t.Fatalf("%s while active: got %d %s; want 409 thread_running", tc.name, rec.Code, rec.Body.String())
		}
	}
	if _, err := os.Stat(filepath.Join(crewDir, "in-progress.txt")); err != nil {
		t.Fatalf("crew .drive file touched during 409: %v", err)
	}
	if _, err := os.Stat(filepath.Join(capDir, "cap-in-progress.txt")); err != nil {
		t.Fatalf("captain .drive file touched during 409: %v", err)
	}
}

// TON-277 #1 (API): Recruiting a standalone cloud thread that has unsaved local files in
// /workspace/.drive (no captain manifest) must abort with 502 drive_flush_failed and preserve
// the local files instead of deleting them.
func TestStandaloneRecruitPreservesUnsavedDriveFiles(t *testing.T) {
	f := newDriveRetireAPIFixture(t)
	ctx := context.Background()

	capA, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.ws.ID, TargetID: f.cloudTgt.ID, Title: "Captain A", IsCaptain: true, CreatedByUserID: f.alice.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	standalone, err := f.store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: f.ws.ID, TargetID: f.cloudTgt.ID, Title: "Standalone", CreatedByUserID: f.alice.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, driveDir := f.attachRunningSandbox(t, standalone.ID)
	localFile := filepath.Join(driveDir, "unsaved-local.md")
	if err := os.WriteFile(localFile, []byte("do-not-delete-me"), 0o600); err != nil {
		t.Fatal(err)
	}

	rec := f.doAlice(http.MethodPost, "/api/captains/"+capA.ID+"/crew", `{"threadId":"`+standalone.ID+`"}`)
	if rec.Code != http.StatusBadGateway || codeOf(rec) != "drive_flush_failed" {
		t.Fatalf("recruit standalone with unsaved .drive files: got %d %s; want 502 drive_flush_failed", rec.Code, rec.Body.String())
	}
	gotBody, err := os.ReadFile(localFile)
	if err != nil || string(gotBody) != "do-not-delete-me" {
		t.Fatalf("standalone local file deleted on recruit: err=%v got=%q", err, string(gotBody))
	}
	gotThread, err := f.store.GetThread(ctx, standalone.ID)
	if err != nil || gotThread.CaptainID != "" {
		t.Fatalf("standalone thread captainId mutated on failed recruit: got=%q err=%v", gotThread.CaptainID, err)
	}
}
