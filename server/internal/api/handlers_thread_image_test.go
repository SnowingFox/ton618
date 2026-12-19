package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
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

func TestSanitizeThreadImagePath(t *testing.T) {
	ok := map[string]string{
		"/tmp/shot.png":              "/tmp/shot.png",
		"file:///tmp/a/../shot.PNG":  "/tmp/shot.PNG",
		"~/Desktop/logo.svg":         "~/Desktop/logo.svg",
		"~/../etc/x.jpg":             "~/etc/x.jpg",
		"docs/img/diagram.webp":      "docs/img/diagram.webp",
		"./out/frame 01.jpeg":        "out/frame 01.jpeg",
		"/Users/me/预览 图.gif":         "/Users/me/预览 图.gif",
		"  /tmp/padded.avif  ":       "/tmp/padded.avif",
		"../sibling/preview.png":     "../sibling/preview.png",
		"/private/tmp/x/preview.ico": "/private/tmp/x/preview.ico",
	}
	for in, want := range ok {
		got, valid := sanitizeThreadImagePath(in)
		if !valid || got != want {
			t.Fatalf("sanitizeThreadImagePath(%q) = %q,%v; want %q,true", in, got, valid, want)
		}
	}
	for _, in := range []string{"", "/etc/passwd", "/tmp/notes.txt", "/tmp/x.png\x00.sh", "/tmp/a\nb.png", "~", "image"} {
		if got, valid := sanitizeThreadImagePath(in); valid {
			t.Fatalf("sanitizeThreadImagePath(%q) accepted as %q", in, got)
		}
	}
}

func TestThreadImagePathExpr(t *testing.T) {
	cases := map[[2]string]string{
		{"/repo", "/tmp/a.png"}:     `'/tmp/a.png'`,
		{"/repo", "~/a b.png"}:      `"$HOME/"'a b.png'`,
		{"/repo", "img/a.png"}:      `'/repo'/'img/a.png'`,
		{"~/work", "img/it's.png"}:  `"$HOME/"'work'/'img/it'\''s.png'`,
		{"/re po", "../x/shot.png"}: `'/re po'/'../x/shot.png'`,
	}
	for in, want := range cases {
		if got := threadImagePathExpr(in[0], in[1]); got != want {
			t.Fatalf("threadImagePathExpr(%q,%q) = %s; want %s", in[0], in[1], got, want)
		}
	}
}

func TestHandleGetThreadImageEndpoint(t *testing.T) {
	store := openAPITestDB(t)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", ""))
	router := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: hub}).Router()

	dir := t.TempDir()
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDRfake-binary\x00\xff")
	if err := os.MkdirAll(filepath.Join(dir, "img"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "img", "shot one.png"), png, 0o600); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	svg := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"/>`)
	if err := os.WriteFile(filepath.Join(outside, "logo.svg"), svg, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	thr, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: dir})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thr.ID) })

	get := func(p string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/threads/"+thr.ID+"/image?"+url.Values{"path": {p}}.Encode(), nil))
		return rec
	}

	// Relative to the thread cwd, binary-safe.
	rec := get("img/shot one.png")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" || rec.Body.String() != string(png) {
		t.Fatalf("relative png: status=%d type=%q len=%d body=%q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.Len(), rec.Body.String())
	}

	// Absolute path outside the cwd (agents write to /tmp), with a locked-down CSP for SVG.
	rec = get("file://" + filepath.Join(outside, "logo.svg"))
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/svg+xml" || rec.Body.String() != string(svg) {
		t.Fatalf("absolute svg: status=%d type=%q body=%q", rec.Code, rec.Header().Get("Content-Type"), rec.Body.String())
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox") {
		t.Fatalf("expected sandbox CSP on image response, got %q", csp)
	}

	if rec = get(filepath.Join(dir, "missing.png")); rec.Code != http.StatusNotFound {
		t.Fatalf("missing image: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec = get("/etc/passwd"); rec.Code != http.StatusBadRequest {
		t.Fatalf("non-image path should be rejected, got %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/threads/00000000-0000-0000-0000-000000000000/image?path=/tmp/a.png", nil))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown thread: status=%d body=%s", rec.Code, rec.Body.String())
	}
}

func TestHandleGetThreadImageCloudSandboxAndDriveFallback(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	srv := NewServer(Dependencies{Config: config.Load(), DB: store, BlobStore: blobs, NodeHub: hub})

	svcID := fmt.Sprintf("svc_img_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true})
	t.Cleanup(drv.Close)
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "img-fake", Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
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
		Store: store, Config: scfg, Scope: "img-test",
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

	cloudTgt, err := store.EnsureCloudTarget(ctx, db.DefaultWorkspaceID)
	if err != nil {
		t.Fatal(err)
	}
	capThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    cloudTgt.ID,
		Title:       "Cloud Captain",
		IsCaptain:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), capThread.ID) })

	sbDir := t.TempDir()
	livePNG := []byte("\x89PNG\r\n\x1a\nlive-sandbox-shot")
	if err := os.WriteFile(filepath.Join(sbDir, "live.png"), livePNG, 0o600); err != nil {
		t.Fatal(err)
	}

	// Create a live running cloud sandbox row and register its embedded sandbox node.
	sbID := sandbox.NewSandboxID()
	now := time.Now().UTC()
	_, err = store.CreateCloudSandbox(ctx, db.CloudSandboxRow{
		ID: sbID, RequestID: sandbox.NewRequestID(), WorkspaceID: db.DefaultWorkspaceID,
		Kind: string(protocol.CloudSandboxKindThread), ThreadID: capThread.ID,
		ServiceID: svcID, Provider: "fake", State: protocol.CloudSandboxRunning,
		RequestedAt: now, StartedAt: &now,
	}, db.CloudEventRow{Type: protocol.CloudEventCreated, ToState: string(protocol.CloudSandboxRunning), ActorKind: protocol.CloudActorSystem})
	if err != nil {
		t.Fatal(err)
	}
	// Transition explicitly to running in case CreateCloudSandbox defaults state to requested.
	_, _ = store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET state = 'running' WHERE id = $1`, sbID)

	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(sandbox.NodeIDFor(sbID), db.DefaultWorkspaceID, "", ""))

	// 1. Running cloud sandbox serves inline image (200 OK instead of the old 503 node_offline bug!).
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/threads/"+capThread.ID+"/image?"+url.Values{"path": {filepath.Join(sbDir, "live.png")}}.Encode(), nil))
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), livePNG) {
		t.Fatalf("running cloud sandbox image: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// 2. After idle reclaim (sandbox killed), ordinary sandbox paths return 409 sandbox_not_running (not 503),
	//    while /workspace/.drive/... paths fall back cleanly to Captain Drive (200 OK)!
	drivePNG := []byte("\x89PNG\r\n\x1a\nsurvived-reclaim-via-drive")
	if _, _, err := srv.drive.PutFile(ctx, drive.PutFileInput{
		WorkspaceID: db.DefaultWorkspaceID,
		CaptainID:   capThread.ID,
		Path:        "renders/hero.png",
		Author:      db.DriveAuthor{Kind: "agent", ID: capThread.ID, Name: "TH-1", ThreadID: capThread.ID},
		Body:        bytes.NewReader(drivePNG),
	}); err != nil {
		t.Fatal(err)
	}
	_, _ = store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET state = 'killed', ended_at = NOW() WHERE id = $1`, sbID)

	recGone := httptest.NewRecorder()
	router.ServeHTTP(recGone, httptest.NewRequest(http.MethodGet, "/api/threads/"+capThread.ID+"/image?"+url.Values{"path": {filepath.Join(sbDir, "live.png")}}.Encode(), nil))
	if recGone.Code != http.StatusConflict {
		t.Fatalf("reclaimed sandbox ordinary image: expected 409, got %d %s", recGone.Code, recGone.Body.String())
	}

	recSurvived := httptest.NewRecorder()
	router.ServeHTTP(recSurvived, httptest.NewRequest(http.MethodGet, "/api/threads/"+capThread.ID+"/image?"+url.Values{"path": {"/workspace/.drive/renders/hero.png"}}.Encode(), nil))
	if recSurvived.Code != http.StatusOK || !bytes.Equal(recSurvived.Body.Bytes(), drivePNG) {
		t.Fatalf("reclaimed sandbox .drive fallback: status=%d body=%s", recSurvived.Code, recSurvived.Body.String())
	}
}

// Finding #6: Live sandbox image requests inside `.drive` enforce the captain's own visibility
// BEFORE reading from the running sandbox (never only in offline fallback).
func TestHandleGetThreadImagePrivateCaptainDriveBlockedOnLiveSandbox(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "Img Priv WS", Slug: "img-priv-" + strings.ToLower(t.Name()), AllowPrivateThreads: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "owner@imgpriv.test", Name: "Owner", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "viewer@imgpriv.test", Name: "Viewer", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = ANY($1)`, []string{owner.ID, viewer.ID})
	})

	hub := node.NewNodeHub(ws.ID, nil)
	tokens := map[string]auth.Principal{
		"tok_owner":  {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: owner.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
		"tok_viewer": {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: viewer.ID, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}},
	}
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	srv := NewServer(Dependencies{
		Config: cfg, DB: store, BlobStore: blobs, NodeHub: hub, Auth: fakeResolver{tokens: tokens},
	})

	svcID := fmt.Sprintf("svc_img_priv_%d", time.Now().UnixNano())
	drv := fake.New(fake.Options{Record: true})
	t.Cleanup(drv.Close)
	if _, err := store.UpsertCloudService(ctx, db.CloudServiceRow{
		ID: svcID, Name: "img-priv-fake", Provider: "fake", Enabled: true, Source: "db", Config: json.RawMessage(`{}`),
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
		Store: store, Config: scfg, Scope: "img-priv-test",
		Factories: map[sandbox.ProviderID]sandbox.DriverFactory{
			sandbox.ProviderFake: func(r db.CloudServiceRow) (sandbox.Driver, error) { return drv, nil },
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
	sbRoot := t.TempDir()
	driveSub := filepath.Join(sbRoot, ".drive", "renders")
	if err := os.MkdirAll(driveSub, 0o755); err != nil {
		t.Fatal(err)
	}
	secretPNG := []byte("\x89PNG\r\n\x1a\nprivate-captain-drive-secret")
	publicPNG := []byte("\x89PNG\r\n\x1a\ncrew-thread-public")
	if err := os.WriteFile(filepath.Join(driveSub, "secret.png"), secretPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sbRoot, "public.png"), publicPNG, 0o600); err != nil {
		t.Fatal(err)
	}

	privCap, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: cloudTgt.ID, Title: "Private Captain",
		IsCaptain: true, Visibility: "private", CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a workspace-visible crew thread belonging to the private captain with a running sandbox.
	sharedCrew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: cloudTgt.ID, Title: "Shared Crew",
		CaptainID: privCap.ID, Visibility: "workspace", CreatedByUserID: owner.ID, Cwd: sbRoot,
	})
	if err != nil {
		t.Fatal(err)
	}

	sbID := sandbox.NewSandboxID()
	now := time.Now().UTC()
	if _, err := store.CreateCloudSandbox(ctx, db.CloudSandboxRow{
		ID: sbID, RequestID: sandbox.NewRequestID(), WorkspaceID: ws.ID,
		Kind: string(protocol.CloudSandboxKindThread), ThreadID: sharedCrew.ID,
		ServiceID: svcID, Provider: "fake", State: protocol.CloudSandboxRunning,
		RequestedAt: now, StartedAt: &now,
	}, db.CloudEventRow{Type: protocol.CloudEventCreated, ToState: string(protocol.CloudSandboxRunning), ActorKind: protocol.CloudActorSystem}); err != nil {
		t.Fatal(err)
	}
	_, _ = store.Pool().Exec(ctx, `UPDATE cloud_sandboxes SET state = 'running' WHERE id = $1`, sbID)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(sandbox.NodeIDFor(sbID), ws.ID, "", ""))

	getImg := func(tok, imgPath string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/threads/"+sharedCrew.ID+"/image?"+url.Values{"path": {imgPath}}.Encode(), nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Viewer cannot read the private captain, so ANY .drive path (absolute, relative, or traversal)
	// MUST be rejected with 404 BEFORE reading live from the running sandbox!
	for _, p := range []string{
		filepath.Join(sbRoot, ".drive", "renders", "secret.png"),
		".drive/renders/secret.png",
		"sub/../.drive/renders/secret.png",
	} {
		if rec := getImg("tok_viewer", p); rec.Code != http.StatusNotFound {
			t.Fatalf("viewer live sandbox .drive read (%q): expected 404, got %d body=%q", p, rec.Code, rec.Body.String())
		}
	}
	// Non-.drive images on the workspace-visible crew thread remain readable by viewer.
	if rec := getImg("tok_viewer", filepath.Join(sbRoot, "public.png")); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), publicPNG) {
		t.Fatalf("viewer live sandbox non-.drive read: status=%d body=%q", rec.Code, rec.Body.String())
	}
	// Owner of the private captain CAN read the .drive image from the live sandbox.
	if rec := getImg("tok_owner", filepath.Join(sbRoot, ".drive", "renders", "secret.png")); rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), secretPNG) {
		t.Fatalf("owner live sandbox .drive read: status=%d body=%q", rec.Code, rec.Body.String())
	}
}
