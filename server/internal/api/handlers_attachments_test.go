package api

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

type captureAttachmentRunner struct {
	mu                sync.Mutex
	reqs              []harness.TurnRequest
	materializedFiles map[string][]byte
	done              chan harness.TurnRequest
}

func (r *captureAttachmentRunner) ID() protocol.HarnessID { return protocol.HarnessClaudeCode }

func (r *captureAttachmentRunner) StartTurn(_ context.Context, _ target.ExecutionTarget, req harness.TurnRequest, _ harness.Callbacks) (harness.ActiveTurn, error) {
	r.mu.Lock()
	r.reqs = append(r.reqs, req)
	if r.materializedFiles == nil {
		r.materializedFiles = map[string][]byte{}
	}
	for _, att := range req.Attachments {
		if att.Kind == "file" && att.Path != "" {
			if raw, err := os.ReadFile(att.Path); err == nil {
				r.materializedFiles[att.Path] = raw
			}
		}
	}
	r.mu.Unlock()
	select {
	case r.done <- req:
	default:
	}
	return &instantActiveTurn{}, nil
}

type instantActiveTurn struct{}

func (t *instantActiveTurn) Steer(context.Context, string) error { return nil }
func (t *instantActiveTurn) Cancel(context.Context) error        { return nil }
func (t *instantActiveTurn) Wait() (*harness.TurnOutcome, error) {
	return &harness.TurnOutcome{StopReason: "end_turn", FinalText: "ok"}, nil
}

func buildMultipartUpload(t *testing.T, filename, mimeType string, content []byte, extraFields map[string]string) (*bytes.Buffer, string) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	for k, v := range extraFields {
		if err := mw.WriteField(k, v); err != nil {
			t.Fatalf("WriteField %s: %v", k, err)
		}
	}
	hdr := make(textproto.MIMEHeader)
	hdr.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename=%q`, filename))
	if mimeType != "" {
		hdr.Set("Content-Type", mimeType)
	}
	part, err := mw.CreatePart(hdr)
	if err != nil {
		t.Fatalf("CreatePart: %v", err)
	}
	if _, err := part.Write(content); err != nil {
		t.Fatalf("part.Write: %v", err)
	}
	if err := mw.Close(); err != nil {
		t.Fatalf("multipart close: %v", err)
	}
	return &buf, mw.FormDataContentType()
}

func TestAttachmentUploadAuthCSRFAndWorkspaceIsolation(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}

	userA, wsA, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email:          "att-alice-" + randomHex(4) + "@example.com",
		Name:           "Alice",
		EmailVerified:  true,
		Provider:       "email",
		ProviderUserID: "att-alice-" + randomHex(4),
	})
	if err != nil {
		t.Fatalf("provision alice: %v", err)
	}
	userB, wsB, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email:          "att-bob-" + randomHex(4) + "@example.com",
		Name:           "Bob",
		EmailVerified:  true,
		Provider:       "email",
		ProviderUserID: "att-bob-" + randomHex(4),
	})
	if err != nil {
		t.Fatalf("provision bob: %v", err)
	}
	teamWS, err := store.CreateWorkspaceWithOwner(ctx, protocol.Workspace{
		Name:                    "Att Team",
		Slug:                    db.MakeWorkspaceSlug("att-team"),
		Kind:                    "team",
		DefaultThreadVisibility: "workspace",
		AllowPrivateThreads:     true,
	}, userA.ID)
	if err != nil {
		t.Fatalf("create team workspace: %v", err)
	}
	if err := store.AddWorkspaceMember(ctx, teamWS.ID, userB.ID, "member"); err != nil {
		t.Fatalf("add bob to team: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM uploaded_attachments WHERE workspace_id = ANY($1)`, []string{wsA.ID, wsB.ID, teamWS.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{wsA.ID, wsB.ID, teamWS.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{userA.ID, userB.ID})
	})

	for _, wsID := range []string{wsA.ID, wsB.ID, teamWS.ID} {
		nodeID := "node-att-" + wsID
		_, _ = store.UpsertNode(ctx, protocol.NodeInfo{
			ID: nodeID, WorkspaceID: wsID, Name: "Test Node", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline,
		})
		_, _ = store.CreateTarget(ctx, protocol.ExecutionTarget{
			ID: "tgt-att-" + wsID, WorkspaceID: wsID, NodeID: nodeID, Name: "Target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline,
		})
	}

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)

	hub := node.NewNodeHub(wsA.ID, nil)
	reg := harness.NewRegistry(nil)
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	coord.SetBlobStore(blobs)

	srv := NewServer(Dependencies{
		Config:      cfg,
		DB:          store,
		BlobStore:   blobs,
		NodeHub:     hub,
		Coordinator: coord,
		Auth:        authSvc,
		KV:          kvMem,
	})
	router := srv.Router()

	// 1. Unauthenticated upload -> 401
	body, ct := buildMultipartUpload(t, "secret.bin", "application/octet-stream", []byte("nope"), nil)
	req := httptest.NewRequest(http.MethodPost, "/api/attachments/upload", body)
	req.Header.Set("Content-Type", ct)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated upload: got %d want 401 (%s)", rec.Code, rec.Body.String())
	}

	// Mint browser cookie sessions for Alice (wsA) and Bob (wsB).
	aliceCookieTok, aliceSID, _, err := authSvc.CreateSessionWithKind(ctx, wsA.ID, userA.ID, "test", "web")
	if err != nil {
		t.Fatalf("alice session: %v", err)
	}
	aliceCSRF := authSvc.CSRFTokenForSession(aliceSID)

	bobBearerTok, _, _, err := authSvc.CreateSessionWithKind(ctx, wsB.ID, userB.ID, "test", "desktop")
	if err != nil {
		t.Fatalf("bob session: %v", err)
	}

	// 2. CSRF checks on cookie-authenticated multipart upload:
	// 2a. Missing X-Ton618-CSRF -> 403
	body, ct = buildMultipartUpload(t, "report.pdf", "application/pdf", []byte("%PDF-1.4"), nil)
	req = httptest.NewRequest(http.MethodPost, "/api/attachments/upload", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Origin", "http://127.0.0.1:5178")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: aliceCookieTok})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cookie multipart without CSRF token: got %d want 403 (%s)", rec.Code, rec.Body.String())
	}

	// 2b. Cross-site multipart even WITH CSRF token -> 403
	body, ct = buildMultipartUpload(t, "report.pdf", "application/pdf", []byte("%PDF-1.4"), nil)
	req = httptest.NewRequest(http.MethodPost, "/api/attachments/upload", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set(auth.CSRFHeader, aliceCSRF)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: aliceCookieTok})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site multipart: got %d want 403 (%s)", rec.Code, rec.Body.String())
	}

	// 2c. Valid cookie + CSRF token + same-origin -> 201 Created
	dmgPayload := bytes.Repeat([]byte("DMG-PAYLOAD-"), 512)
	body, ct = buildMultipartUpload(t, "Aside-2.0.14-universal-arm64.dmg", "application/x-apple-diskimage", dmgPayload, map[string]string{"kind": "file"})
	req = httptest.NewRequest(http.MethodPost, "/api/attachments/upload", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Origin", "http://127.0.0.1:5178")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("X-Requested-With", "XMLHttpRequest")
	req.Header.Set(auth.CSRFHeader, aliceCSRF)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: aliceCookieTok})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("valid cookie multipart upload: got %d want 201 (%s)", rec.Code, rec.Body.String())
	}
	var aliceUpload uploadAttachmentResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &aliceUpload); err != nil {
		t.Fatalf("decode upload response: %v", err)
	}
	if aliceUpload.BlobID == "" || aliceUpload.Kind != "file" || aliceUpload.Size != int64(len(dmgPayload)) || aliceUpload.Name != "Aside-2.0.14-universal-arm64.dmg" {
		t.Fatalf("unexpected upload response: %+v", aliceUpload)
	}

	// 3. Cross-workspace isolation: Bob in wsB CANNOT read, delete, or attach Alice's wsA blob!
	// 3a. GET /api/attachments/{id} -> 404
	req = httptest.NewRequest(http.MethodGet, "/api/attachments/"+aliceUpload.BlobID, nil)
	req.Header.Set("Authorization", "Bearer "+bobBearerTok)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cross-workspace GET attachment: got %d want 404 (%s)", rec.Code, rec.Body.String())
	}

	// 3b. DELETE /api/attachments/{id} -> 404
	req = httptest.NewRequest(http.MethodDelete, "/api/attachments/"+aliceUpload.BlobID, nil)
	req.Header.Set("Authorization", "Bearer "+bobBearerTok)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("cross-workspace DELETE attachment: got %d want 404 (%s)", rec.Code, rec.Body.String())
	}

	// 3c. POST /api/threads/{bobThread}/turns referencing Alice's wsA blobId -> 400 (never cross-workspace theft!)
	bobThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     wsB.ID,
		TargetID:        "tgt-att-" + wsB.ID,
		CreatedByUserID: userB.ID,
		Visibility:      "workspace",
		Harness:         protocol.HarnessClaudeCode,
		ModelKey:        "claude-sonnet-4-5",
	})
	if err != nil {
		t.Fatalf("CreateThread bob: %v", err)
	}
	stealBody := fmt.Sprintf(`{"message":"steal","attachments":[{"id":"steal-1","blobId":%q,"kind":"file","name":"stolen.dmg"}]}`, aliceUpload.BlobID)
	req = httptest.NewRequest(http.MethodPost, "/api/threads/"+bobThread.ID+"/turns", strings.NewReader(stealBody))
	req.Header.Set("Authorization", "Bearer "+bobBearerTok)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("cross-workspace turn attach: got %d want 400 (%s)", rec.Code, rec.Body.String())
	}

	// 4. Same-workspace draft isolation: Alice uploads draft in teamWS; Bob (member of teamWS) cannot attach Alice's unattached draft!
	body, ct = buildMultipartUpload(t, "alice-draft.txt", "text/plain", []byte("alice private draft"), nil)
	req = httptest.NewRequest(http.MethodPost, "/api/attachments/upload", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Origin", "http://127.0.0.1:5178")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set(auth.CSRFHeader, aliceCSRF)
	req.Header.Set(WorkspaceHeader, teamWS.ID)
	req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: aliceCookieTok})
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("alice team upload: got %d want 201 (%s)", rec.Code, rec.Body.String())
	}
	var teamDraft uploadAttachmentResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &teamDraft)

	teamThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     teamWS.ID,
		TargetID:        "tgt-att-" + teamWS.ID,
		CreatedByUserID: userB.ID,
		Visibility:      "workspace",
		Harness:         protocol.HarnessClaudeCode,
		ModelKey:        "claude-sonnet-4-5",
	})
	if err != nil {
		t.Fatalf("CreateThread team: %v", err)
	}
	stealDraftBody := fmt.Sprintf(`{"message":"steal draft","attachments":[{"id":"s2","blobId":%q,"kind":"file","name":"alice-draft.txt"}]}`, teamDraft.BlobID)
	req = httptest.NewRequest(http.MethodPost, "/api/threads/"+teamThread.ID+"/turns", strings.NewReader(stealDraftBody))
	req.Header.Set("Authorization", "Bearer "+bobBearerTok)
	req.Header.Set(WorkspaceHeader, teamWS.ID)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("cross-user unattached draft attach: got %d want 400 (%s)", rec.Code, rec.Body.String())
	}

	// 5. Over-limit upload rejection (>95 MB cap for Cloudflare 100 MB headroom) -> 413
	if MaxUploadedAttachmentBytes != 95*1024*1024 {
		t.Fatalf("MaxUploadedAttachmentBytes = %d want %d (95 MiB)", MaxUploadedAttachmentBytes, 95*1024*1024)
	}
	req = httptest.NewRequest(http.MethodPost, "/api/attachments/upload", strings.NewReader("x"))
	req.ContentLength = MaxUploadedAttachmentBytes + (2 << 20)
	req.Header.Set("Content-Type", "multipart/form-data; boundary=abc")
	req.Header.Set("Authorization", "Bearer "+bobBearerTok)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("over-limit upload: got %d want 413 (%s)", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "95 MB") {
		t.Fatalf("expected 413 body to mention 95 MB limit, got %s", rec.Body.String())
	}

	// 6. Read-only API key cannot upload -> 403 insufficient_scope; threads scope key -> 201
	bobOwner := auth.Principal{
		Kind:        auth.PrincipalUser,
		WorkspaceID: wsB.ID,
		UserID:      userB.ID,
		Role:        auth.RoleOwner,
		Scopes:      []auth.Scope{auth.ScopeAll},
	}
	readCreated, err := authSvc.CreateAPIKey(ctx, bobOwner, auth.CreateAPIKeyInput{
		Name: "ro", Scopes: []auth.Scope{auth.ScopeRead},
	})
	if err != nil {
		t.Fatalf("CreateAPIKey ro: %v", err)
	}
	body, ct = buildMultipartUpload(t, "k.txt", "text/plain", []byte("hi"), nil)
	req = httptest.NewRequest(http.MethodPost, "/api/attachments/upload", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Authorization", "Bearer "+readCreated.Secret)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("read-only key upload: got %d want 403 (%s)", rec.Code, rec.Body.String())
	}

	threadsCreated, err := authSvc.CreateAPIKey(ctx, bobOwner, auth.CreateAPIKeyInput{
		Name: "thr", Scopes: []auth.Scope{auth.ScopeThreads},
	})
	if err != nil {
		t.Fatalf("CreateAPIKey threads: %v", err)
	}
	body, ct = buildMultipartUpload(t, "k.txt", "text/plain", []byte("hi"), nil)
	req = httptest.NewRequest(http.MethodPost, "/api/attachments/upload", body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Authorization", "Bearer "+threadsCreated.Secret)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("threads-scope key upload: got %d want 201 (%s)", rec.Code, rec.Body.String())
	}
}

func TestAttachmentUploadTurnSendHydrationServingAndOrphanCleanup(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}

	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	embedded := node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, t.TempDir(), t.TempDir())
	hub.RegisterEmbedded(embedded)

	runner := &captureAttachmentRunner{done: make(chan harness.TurnRequest, 4)}
	reg := harness.NewRegistry(nil)
	reg.Register(runner)

	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	coord.SetBlobStore(blobs)

	srv := NewServer(Dependencies{
		Config:      config.Load(),
		DB:          store,
		BlobStore:   blobs,
		NodeHub:     hub,
		Coordinator: coord,
	})
	router := srv.Router()

	thr, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID,
		TargetID:    db.DefaultLocalTargetID,
		Cwd:         t.TempDir(),
		Title:       "Blob Attachment Turn Test",
		Harness:     protocol.HarnessClaudeCode,
		ModelKey:    "claude-sonnet-4-5",
		// No Magpie gateway runs in this test: since TON-144 a magpie route without one fails
		// before launch, so the turn uses the default route (this test is about attachments).
		RouteID: "",
	})
	if err != nil {
		t.Fatalf("CreateThread: %v", err)
	}
	t.Cleanup(func() {
		_ = store.DeleteThread(context.Background(), thr.ID)
	})

	// 1. Upload a PNG image, a large binary file, and an HTML file (for XSS download header verification).
	pngBytes, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")
	binBytes := bytes.Repeat([]byte("LARGE-FILE-CHUNK-0123456789"), 2048)
	htmlBytes := []byte("<html><body><script>alert('xss')</script></body></html>")

	uploadOne := func(name, mimeType string, data []byte, kind string) uploadAttachmentResponse {
		t.Helper()
		b, ct := buildMultipartUpload(t, name, mimeType, data, map[string]string{"kind": kind})
		req := httptest.NewRequest(http.MethodPost, "/api/attachments/upload", b)
		req.Header.Set("Content-Type", ct)
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("upload %s: status=%d body=%s", name, rec.Code, rec.Body.String())
		}
		var out uploadAttachmentResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode %s: %v", name, err)
		}
		t.Cleanup(func() { _ = store.DeleteUploadedAttachment(context.Background(), out.BlobID) })
		return out
	}

	upImg := uploadOne("shot.png", "image/png", pngBytes, "image")
	upFile := uploadOne("Aside-2.0.14-universal-arm64.dmg", "application/x-apple-diskimage", binBytes, "file")
	upHTML := uploadOne("evil.html", "text/html", htmlBytes, "file")

	// 2. Send turn referencing uploaded blobIds (ZERO Base64 in JSON payload!).
	turnPayload := map[string]any{
		"message": "Inspect these uploaded files",
		"attachments": []map[string]any{
			{"id": "client-img-1", "blobId": upImg.BlobID, "kind": "image", "name": "shot.png"},
			{"id": "client-dmg-1", "blobId": upFile.BlobID, "kind": "file", "name": "Aside-2.0.14-universal-arm64.dmg"},
			{"id": "client-html-1", "blobId": upHTML.BlobID, "kind": "file", "name": "evil.html"},
		},
	}
	payloadBytes, _ := json.Marshal(turnPayload)
	req := httptest.NewRequest(http.MethodPost, "/api/threads/"+thr.ID+"/turns", bytes.NewReader(payloadBytes))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /turns with blob refs: status=%d body=%s", rec.Code, rec.Body.String())
	}

	// Wait for harness to receive the hydrated TurnRequest.
	var gotReq harness.TurnRequest
	select {
	case gotReq = <-runner.done:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for harness StartTurn")
	}
	if err := coord.WaitThreadIdle(ctx, thr.ID); err != nil {
		t.Fatalf("WaitThreadIdle: %v", err)
	}

	// 3. Verify harness received hydrated inline base64 for image AND materialized file path on disk!
	if len(gotReq.Attachments) != 3 {
		t.Fatalf("expected 3 attachments in harness req, got %d", len(gotReq.Attachments))
	}
	if !strings.HasPrefix(gotReq.Attachments[0].DataURL, "data:image/png;base64,") {
		t.Fatalf("expected harness image attachment to be hydrated to base64 dataUrl, got %q", gotReq.Attachments[0].DataURL)
	}
	if gotReq.Attachments[1].Path == "" {
		t.Fatalf("expected large file attachment to be materialized on local target, got empty Path")
	}
	runner.mu.Lock()
	matBytes, found := runner.materializedFiles[gotReq.Attachments[1].Path]
	runner.mu.Unlock()
	if !found {
		t.Fatalf("materialized file %s was not readable during harness StartTurn", gotReq.Attachments[1].Path)
	}
	if !bytes.Equal(matBytes, binBytes) {
		t.Fatalf("materialized file bytes mismatch: got %d bytes want %d", len(matBytes), len(binBytes))
	}
	// TON-265: once the turn completes, staged temp attachment files must be cleaned up (zero /tmp leak).
	if _, err := os.Stat(gotReq.Attachments[1].Path); !os.IsNotExist(err) {
		t.Fatalf("expected materialized file %s cleaned up after turn completion, stat err=%v", gotReq.Attachments[1].Path, err)
	}

	// 4. Verify persisted TurnRecord in Postgres has NO inline base64, only blobId + compact URL!
	turns, err := store.ListTurns(ctx, thr.ID)
	if err != nil || len(turns) != 1 {
		t.Fatalf("ListTurns: err=%v len=%d", err, len(turns))
	}
	persistedImg := turns[0].Attachments[0]
	if persistedImg.BlobID != upImg.BlobID || strings.HasPrefix(persistedImg.DataURL, "data:") {
		t.Fatalf("expected compact URL & blobId in Postgres for image, got %+v", persistedImg)
	}
	wantImgURL := fmt.Sprintf("/api/threads/%s/attachments/client-img-1", thr.ID)
	if persistedImg.DataURL != wantImgURL {
		t.Fatalf("persisted image DataURL = %q want %q", persistedImg.DataURL, wantImgURL)
	}
	if turns[0].Attachments[1].DataURL != "" {
		t.Fatalf("expected empty dataUrl for persisted file attachment, got %q", turns[0].Attachments[1].DataURL)
	}

	// 5. Verify GET /api/threads/{id}/attachments/{attachmentId} streams both inline image and safe-download file!
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, wantImgURL, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET thread image attachment: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if gotCT := rec.Header().Get("Content-Type"); gotCT != "image/png" {
		t.Fatalf("image Content-Type = %q want image/png", gotCT)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header on image")
	}
	if !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Fatalf("served PNG bytes mismatch")
	}

	// HTML attachment must NEVER execute inline (XSS defense: octet-stream + attachment + sandbox CSP).
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, fmt.Sprintf("/api/threads/%s/attachments/client-html-1", thr.ID), nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET thread html attachment: status=%d body=%s", rec.Code, rec.Body.String())
	}
	if gotCT := rec.Header().Get("Content-Type"); gotCT != "application/octet-stream" {
		t.Fatalf("html attachment Content-Type = %q want application/octet-stream", gotCT)
	}
	if !strings.Contains(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("html attachment must force Content-Disposition: attachment, got %q", rec.Header().Get("Content-Disposition"))
	}
	if rec.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Fatalf("html attachment missing CSP sandbox, got %q", rec.Header().Get("Content-Security-Policy"))
	}
	if !bytes.Equal(rec.Body.Bytes(), htmlBytes) {
		t.Fatalf("served HTML bytes mismatch")
	}

	// 6. Deleting an already-attached blob is refused with 409 Conflict.
	delReq := httptest.NewRequest(http.MethodDelete, "/api/attachments/"+upImg.BlobID, nil)
	delReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, delReq)
	if rec.Code != http.StatusConflict {
		t.Fatalf("DELETE attached blob: got %d want 409 (%s)", rec.Code, rec.Body.String())
	}

	// 7. Deleting an unattached draft succeeds (204) and removes blob from disk.
	draft := uploadOne("draft-delete.txt", "text/plain", []byte("bye"), "file")
	draftRow, err := store.GetUploadedAttachment(ctx, draft.BlobID)
	if err != nil {
		t.Fatalf("GetUploadedAttachment draft: %v", err)
	}
	delReq = httptest.NewRequest(http.MethodDelete, "/api/attachments/"+draft.BlobID, nil)
	delReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, delReq)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE draft blob: got %d want 204 (%s)", rec.Code, rec.Body.String())
	}
	if exists, _ := blobs.Exists(ctx, draftRow.BlobKey); exists {
		t.Fatalf("expected deleted draft blob %s to be removed from blobstore", draftRow.BlobKey)
	}

	// 8. Orphan cleanup TTL (24h): removes old unattached upload, keeps fresh draft & attached blobs.
	oldOrphan := uploadOne("old-orphan.bin", "application/octet-stream", []byte("stale"), "file")
	freshDraft := uploadOne("fresh-draft.bin", "application/octet-stream", []byte("fresh"), "file")
	oldRow, _ := store.GetUploadedAttachment(ctx, oldOrphan.BlobID)
	if _, err := store.Pool().Exec(ctx, `UPDATE uploaded_attachments SET created_at = NOW() - INTERVAL '25 hours' WHERE id = $1`, oldOrphan.BlobID); err != nil {
		t.Fatalf("backdate orphan: %v", err)
	}
	cleaned, err := srv.CleanupOrphanAttachments(ctx, 24*time.Hour)
	if err != nil {
		t.Fatalf("CleanupOrphanAttachments: %v", err)
	}
	if cleaned < 1 {
		t.Fatalf("expected at least 1 cleaned orphan, got %d", cleaned)
	}
	if _, err := store.GetUploadedAttachment(ctx, oldOrphan.BlobID); err != db.ErrNotFound {
		t.Fatalf("expected old orphan DB row removed, got err=%v", err)
	}
	if exists, _ := blobs.Exists(ctx, oldRow.BlobKey); exists {
		t.Fatalf("expected old orphan blob %s removed from disk", oldRow.BlobKey)
	}
	if _, err := store.GetUploadedAttachment(ctx, freshDraft.BlobID); err != nil {
		t.Fatalf("expected fresh draft to survive cleanup, got err=%v", err)
	}
	if _, err := store.GetUploadedAttachment(ctx, upFile.BlobID); err != nil {
		t.Fatalf("expected attached blob to survive cleanup, got err=%v", err)
	}

	// 9. Backwards compatibility: legacy inline dataUrl attachment (no blobId) still sends cleanly!
	inlinePayload := map[string]any{
		"message": "Legacy inline image",
		"attachments": []map[string]any{
			{
				"id":       "legacy-img-1",
				"kind":     "image",
				"name":     "inline.png",
				"mimeType": "image/png",
				"dataUrl":  "data:image/png;base64," + base64.StdEncoding.EncodeToString(pngBytes),
			},
		},
	}
	inlineBytes, _ := json.Marshal(inlinePayload)
	req = httptest.NewRequest(http.MethodPost, "/api/threads/"+thr.ID+"/turns", bytes.NewReader(inlineBytes))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("legacy inline dataUrl turn: status=%d body=%s", rec.Code, rec.Body.String())
	}
	select {
	case inlineReq := <-runner.done:
		if len(inlineReq.Attachments) != 1 || !strings.HasPrefix(inlineReq.Attachments[0].DataURL, "data:image/png;base64,") {
			t.Fatalf("unexpected legacy harness attachments: %+v", inlineReq.Attachments)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for legacy turn")
	}
	_ = coord.WaitThreadIdle(ctx, thr.ID)
}

func TestCSRFMultipartOnAmbientLocalOwner(t *testing.T) {
	f := newListenerFixtureWith(t, config.LocalTrustLoopback)
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	// Verify ambient local-owner cookie multipart WITHOUT X-Requested-With is refused by CSRF.
	b, ct := buildMultipartUpload(t, "form.txt", "text/plain", []byte("evil form"), nil)
	req := httptest.NewRequest(http.MethodPost, "/api/attachments/upload", b)
	req.RemoteAddr = "127.0.0.1:40000"
	req.Host = "127.0.0.1:8661"
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Origin", "http://127.0.0.1:5178")
	req.AddCookie(&http.Cookie{Name: auth.LocalSecretCookie, Value: f.localSecret})
	rec := httptest.NewRecorder()
	f.main.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("browser multipart without X-Requested-With: got %d want 403 (%s)", rec.Code, rec.Body.String())
	}

	// Non-upload endpoint with multipart + X-Requested-With must STILL be rejected by CSRF!
	b2, ct2 := buildMultipartUpload(t, "x.txt", "text/plain", []byte("x"), nil)
	req2 := httptest.NewRequest(http.MethodPost, "/api/api-keys", b2)
	req2.RemoteAddr = "127.0.0.1:40000"
	req2.Host = "127.0.0.1:8661"
	req2.Header.Set("Content-Type", ct2)
	req2.Header.Set("Origin", "http://127.0.0.1:5178")
	req2.Header.Set("X-Requested-With", "XMLHttpRequest")
	req2.AddCookie(&http.Cookie{Name: auth.LocalSecretCookie, Value: f.localSecret})
	rec2 := httptest.NewRecorder()
	f.main.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusForbidden {
		t.Fatalf("multipart on non-upload route: got %d want 403 (%s)", rec2.Code, rec2.Body.String())
	}

	// With X-Requested-With on /api/attachments/upload, CSRF passes (reaches handler -> 503 because fixture has no blobstore, NOT 403!).
	_ = blobs
	b3, ct3 := buildMultipartUpload(t, "ok.txt", "text/plain", []byte("ok"), nil)
	req3 := httptest.NewRequest(http.MethodPost, "/api/attachments/upload", b3)
	req3.RemoteAddr = "127.0.0.1:40000"
	req3.Host = "127.0.0.1:8661"
	req3.Header.Set("Content-Type", ct3)
	req3.Header.Set("Origin", "http://127.0.0.1:5178")
	req3.Header.Set("X-Requested-With", "XMLHttpRequest")
	req3.AddCookie(&http.Cookie{Name: auth.LocalSecretCookie, Value: f.localSecret})
	rec3 := httptest.NewRecorder()
	f.main.ServeHTTP(rec3, req3)
	if rec3.Code == http.StatusForbidden {
		t.Fatalf("legitimate XHR multipart should pass CSRF, got 403 (%s)", rec3.Body.String())
	}
	_, _ = io.Copy(io.Discard, rec3.Body)
}

// TON-87: an image that reaches POST /turns, /steer, /btw or /edit as a URL (the compact
// /api/threads/{id}/attachments/{attId} URL a stored message carries, an /api/attachments/{id}
// URL, or a browser blob: URL) instead of a blobId is resolved by the server, or refused with a
// clear "could not be loaded" error. It never reaches the base64 decoder, and a URL naming
// another thread is never honored.
func TestImageReferenceRecoveryOnEverySendPath(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, t.TempDir(), t.TempDir()))
	runner := &captureAttachmentRunner{done: make(chan harness.TurnRequest, 8)}
	reg := harness.NewRegistry(nil)
	reg.Register(runner)
	coord := turn.NewCoordinator(store, hub, reg, nil, nil)
	coord.SetBlobStore(blobs)
	router := NewServer(Dependencies{Config: config.Load(), DB: store, BlobStore: blobs, NodeHub: hub, Coordinator: coord}).Router()

	newThread := func(title string) protocol.Thread {
		thr, err := store.CreateThread(ctx, protocol.Thread{
			WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: t.TempDir(),
			Title: title, Harness: protocol.HarnessClaudeCode, ModelKey: "claude-sonnet-5-5",
		})
		if err != nil {
			t.Fatalf("CreateThread: %v", err)
		}
		t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thr.ID) })
		return thr
	}
	thr := newThread("TON-87 image refs")
	other := newThread("TON-87 other thread")

	pngBytes, _ := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")
	upload := func() uploadAttachmentResponse {
		b, ct := buildMultipartUpload(t, "image.png", "image/png", pngBytes, map[string]string{"kind": "image"})
		req := httptest.NewRequest(http.MethodPost, "/api/attachments/upload", b)
		req.Header.Set("Content-Type", ct)
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
		}
		var out uploadAttachmentResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		t.Cleanup(func() { _ = store.DeleteUploadedAttachment(context.Background(), out.BlobID) })
		return out
	}
	post := func(path string, body any) *httptest.ResponseRecorder {
		raw, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(raw))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	nextReq := func(what string) harness.TurnRequest {
		t.Helper()
		select {
		case r := <-runner.done:
			return r
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: harness never started", what)
		}
		return harness.TurnRequest{}
	}
	assertInlinePNG := func(what string, atts []protocol.TurnAttachment) {
		t.Helper()
		if len(atts) != 1 || !strings.HasPrefix(atts[0].DataURL, "data:image/png;base64,") {
			t.Fatalf("%s: harness got %+v, want one inline PNG", what, atts)
		}
		img, err := harness.DecodeImageAttachment(atts[0])
		if err != nil || !bytes.Equal(img.Bytes, pngBytes) {
			t.Fatalf("%s: decoded bytes mismatch (%v)", what, err)
		}
	}

	// 1. Normal send: blobId + the absolute URL the client used for the preview.
	up := upload()
	rec := post("/api/threads/"+thr.ID+"/turns", map[string]any{
		"message": "describe", "attachments": []map[string]any{{"id": "c-1", "blobId": up.BlobID, "kind": "image", "name": "image.png", "mimeType": "image/png", "dataUrl": "http://127.0.0.1:8618" + up.URL}},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("send with blobId: %d %s", rec.Code, rec.Body.String())
	}
	assertInlinePNG("send with blobId", nextReq("send with blobId").Attachments)
	_ = coord.WaitThreadIdle(ctx, thr.ID)
	compact := fmt.Sprintf("/api/threads/%s/attachments/c-1", thr.ID)

	// 2. Re-sending the stored message: compact URL, no blobId (byte 21 is the "-" after the
	// thread id's first 8 hex chars in exactly this URL).
	rec = post("/api/threads/"+thr.ID+"/turns", map[string]any{
		"message": "again", "attachments": []map[string]any{{"id": "c-1", "kind": "image", "name": "image.png", "mimeType": "image/png", "dataUrl": compact}},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("send compact URL: %d %s", rec.Code, rec.Body.String())
	}
	assertInlinePNG("send compact URL", nextReq("send compact URL").Attachments)
	_ = coord.WaitThreadIdle(ctx, thr.ID)

	// 3. /api/attachments/{id} URL without blobId recovers the blob id from the URL.
	up2 := upload()
	rec = post("/api/threads/"+thr.ID+"/turns", map[string]any{
		"message": "url only", "attachments": []map[string]any{{"id": "c-2", "kind": "image", "name": "image.png", "mimeType": "image/png", "dataUrl": up2.URL}},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("send /api/attachments URL: %d %s", rec.Code, rec.Body.String())
	}
	assertInlinePNG("send /api/attachments URL", nextReq("send /api/attachments URL").Attachments)
	_ = coord.WaitThreadIdle(ctx, thr.ID)

	// 4. Edit a stored message keeping its image (stub, and compact URL without blobId).
	turns, _ := store.ListTurns(ctx, thr.ID)
	first := turns[0]
	for i, kept := range []map[string]any{
		{"id": "c-1", "kind": "image", "name": "image.png", "mimeType": "image/png"},
		{"id": "c-1", "kind": "image", "name": "image.png", "mimeType": "image/png", "dataUrl": compact},
	} {
		turns, _ = store.ListTurns(ctx, thr.ID)
		_ = first
		rec = post(fmt.Sprintf("/api/threads/%s/turns/%s/edit", thr.ID, turns[0].ID), map[string]any{"message": "edited", "attachments": []map[string]any{kept}})
		if rec.Code != http.StatusCreated {
			t.Fatalf("edit #%d: %d %s", i, rec.Code, rec.Body.String())
		}
		assertInlinePNG(fmt.Sprintf("edit #%d", i), nextReq("edit").Attachments)
		_ = coord.WaitThreadIdle(ctx, thr.ID)
	}

	// 5. Unresolvable references are refused clearly, never with a base64 error.
	for name, dataURL := range map[string]string{
		"browser blob: URL":           "blob:http://127.0.0.1:5178/3f2a9c1b-1234",
		"unknown compact attachment":  fmt.Sprintf("/api/threads/%s/attachments/does-not-exist", thr.ID),
		"another thread's attachment": fmt.Sprintf("/api/threads/%s/attachments/c-1", other.ID),
	} {
		for _, path := range []string{"/api/threads/" + thr.ID + "/turns", "/api/threads/" + thr.ID + "/steer", "/api/threads/" + thr.ID + "/btw"} {
			body := map[string]any{"message": "x", "text": "x", "question": "x", "attachments": []map[string]any{{"id": "z", "kind": "image", "name": "image.png", "mimeType": "image/png", "dataUrl": dataURL}}}
			rec = post(path, body)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "could not be loaded") || strings.Contains(rec.Body.String(), "base64") {
				t.Fatalf("%s on %s: %d %s, want 400 'could not be loaded'", name, path, rec.Code, rec.Body.String())
			}
		}
	}

	// 6. Another thread can't borrow this thread's stored image via its compact URL.
	rec = post("/api/threads/"+other.ID+"/turns", map[string]any{
		"message": "steal", "attachments": []map[string]any{{"id": "c-1", "kind": "image", "name": "image.png", "mimeType": "image/png", "dataUrl": compact}},
	})
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("cross-thread compact URL: %d %s, want 400", rec.Code, rec.Body.String())
	}
}
