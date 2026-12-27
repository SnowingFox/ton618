package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// TestServiceAPIKeyCannotAccessOtherUsersDraftAttachments verifies TON-275:
// workspace service API keys (kind="service", empty UserID) must fail closed on GET, DELETE,
// and turn-attach of another member's unattached draft, in BOTH jwt and local auth modes,
// while still accessing/deleting their own service-created drafts and workspace-visible threads.
func TestServiceAPIKeyCannotAccessOtherUsersDraftAttachments(t *testing.T) {
	for _, authMode := range []string{"jwt", "local"} {
		t.Run("auth_"+authMode, func(t *testing.T) {
			store := openAPITestDB(t)
			ctx := context.Background()
			blobs, err := blobstore.NewLocalFS(t.TempDir())
			if err != nil {
				t.Fatalf("NewLocalFS: %v", err)
			}

			alice, wsA, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
				Email:          "ton275-alice-" + randomHex(4) + "@example.com",
				Name:           "Alice",
				EmailVerified:  true,
				Provider:       "email",
				ProviderUserID: "ton275-alice-" + randomHex(4),
			})
			if err != nil {
				t.Fatalf("provision alice: %v", err)
			}
			t.Cleanup(func() {
				c := context.Background()
				_, _ = store.Pool().Exec(c, `DELETE FROM uploaded_attachments WHERE workspace_id = $1`, wsA.ID)
				_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, wsA.ID)
				_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = $1`, alice.ID)
			})

			nodeID := "node-ton275-" + randomHex(4)
			_, _ = store.UpsertNode(ctx, protocol.NodeInfo{
				ID: nodeID, WorkspaceID: wsA.ID, Name: "Test Node", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline,
			})
			tgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{
				ID: "tgt-ton275-" + randomHex(4), WorkspaceID: wsA.ID, NodeID: nodeID, Name: "Target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline,
			})
			if err != nil {
				t.Fatalf("create target: %v", err)
			}

			cfg := config.Load()
			cfg.AuthMode = authMode
			kvMem := kv.NewMemory()
			authSvc := auth.NewService(store, kvMem, cfg, auth.Options{
				LocalWorkspaceID: wsA.ID,
				LocalUserID:      alice.ID,
			})
			authSvc.SetSessionStore(store)
			hub := node.NewNodeHub(wsA.ID, nil)
			hub.RegisterEmbedded(node.NewEmbeddedLocalNode(nodeID, wsA.ID, "", t.TempDir()))
			reg := harness.NewRegistry(nil)
			reg.Register(&captureAttachmentRunner{done: make(chan harness.TurnRequest, 4)})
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
			srv.workspaceID = wsA.ID
			srv.userID = alice.ID
			router := srv.Router()

			aliceOwner := auth.Principal{
				Kind:        auth.PrincipalUser,
				WorkspaceID: wsA.ID,
				UserID:      alice.ID,
				Role:        auth.RoleOwner,
				Scopes:      []auth.Scope{auth.ScopeAll},
			}
			aliceKey, err := authSvc.CreateAPIKey(ctx, aliceOwner, auth.CreateAPIKeyInput{
				Name:   "alice-user-key",
				Kind:   "user",
				Scopes: []auth.Scope{auth.ScopeAll},
			})
			if err != nil {
				t.Fatalf("CreateAPIKey user: %v", err)
			}
			serviceKey, err := authSvc.CreateAPIKey(ctx, aliceOwner, auth.CreateAPIKeyInput{
				Name:   "workspace-service-key",
				Kind:   "service",
				Scopes: []auth.Scope{auth.ScopeAll},
			})
			if err != nil {
				t.Fatalf("CreateAPIKey service: %v", err)
			}

			upload := func(bearer, filename string, data []byte) uploadAttachmentResponse {
				t.Helper()
				body, ct := buildMultipartUpload(t, filename, "text/plain", data, map[string]string{"kind": "file"})
				req := httptest.NewRequest(http.MethodPost, "/api/attachments/upload", body)
				req.Header.Set("Content-Type", ct)
				req.Header.Set("Authorization", "Bearer "+bearer)
				rec := httptest.NewRecorder()
				router.ServeHTTP(rec, req)
				if rec.Code != http.StatusCreated {
					t.Fatalf("upload %s: status=%d body=%s", filename, rec.Code, rec.Body.String())
				}
				var out uploadAttachmentResponse
				if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
					t.Fatalf("decode upload: %v", err)
				}
				return out
			}

			// Alice uploads a private unattached draft.
			aliceDraft := upload(aliceKey.Secret, "alice-secret-draft.txt", []byte("alice draft contents"))

			// 1. Service API key MUST NOT download Alice's unattached draft (404).
			req := httptest.NewRequest(http.MethodGet, "/api/attachments/"+aliceDraft.BlobID, nil)
			req.Header.Set("Authorization", "Bearer "+serviceKey.Secret)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("service key GET alice's draft: got %d want 404 (%s)", rec.Code, rec.Body.String())
			}

			// 2. Service API key MUST NOT delete Alice's unattached draft (404).
			req = httptest.NewRequest(http.MethodDelete, "/api/attachments/"+aliceDraft.BlobID, nil)
			req.Header.Set("Authorization", "Bearer "+serviceKey.Secret)
			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("service key DELETE alice's draft: got %d want 404 (%s)", rec.Code, rec.Body.String())
			}

			// 3. Service API key MUST NOT attach Alice's unattached draft to a workspace thread (400).
			svcThread, err := store.CreateThread(ctx, protocol.Thread{
				WorkspaceID: wsA.ID,
				TargetID:    tgt.ID,
				Title:       "Service Thread",
				Visibility:  "workspace",
				Harness:     protocol.HarnessClaudeCode,
			})
			if err != nil {
				t.Fatalf("create thread: %v", err)
			}
			turnBody, _ := json.Marshal(map[string]any{
				"message": "steal alice draft",
				"attachments": []map[string]any{
					{"id": "att-steal", "blobId": aliceDraft.BlobID, "kind": "file", "name": "alice-secret-draft.txt"},
				},
			})
			req = httptest.NewRequest(http.MethodPost, "/api/threads/"+svcThread.ID+"/turns", bytes.NewReader(turnBody))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+serviceKey.Secret)
			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("service key attach alice's draft: got %d want 400 (%s)", rec.Code, rec.Body.String())
			}

			// 4. Alice's draft must still exist and remain downloadable by Alice.
			req = httptest.NewRequest(http.MethodGet, "/api/attachments/"+aliceDraft.BlobID, nil)
			req.Header.Set("Authorization", "Bearer "+aliceKey.Secret)
			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Body.String() != "alice draft contents" {
				t.Fatalf("alice GET own draft: status=%d body=%q", rec.Code, rec.Body.String())
			}

			// 5. Service API key CAN upload, download, and delete its OWN service-scoped draft (row.UserID == "").
			svcDraft := upload(serviceKey.Secret, "svc-own.txt", []byte("service own draft"))
			req = httptest.NewRequest(http.MethodGet, "/api/attachments/"+svcDraft.BlobID, nil)
			req.Header.Set("Authorization", "Bearer "+serviceKey.Secret)
			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK || rec.Body.String() != "service own draft" {
				t.Fatalf("service key GET own draft: status=%d body=%q", rec.Code, rec.Body.String())
			}
			req = httptest.NewRequest(http.MethodDelete, "/api/attachments/"+svcDraft.BlobID, nil)
			req.Header.Set("Authorization", "Bearer "+serviceKey.Secret)
			rec = httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			if rec.Code != http.StatusNoContent {
				t.Fatalf("service key DELETE own draft: got %d want 204 (%s)", rec.Code, rec.Body.String())
			}
		})
	}
}

// TestThreadAndCaptainDeleteCleansAttachmentsAndWorkspaceQuota verifies TON-276:
//   - Deleting a thread deletes its attached uploaded_attachments rows and unreferenced blobs,
//     while keeping blobs still referenced by another thread or Captain Drive.
//   - Deleting a captain deletes attachments on the captain (and its Drive entries sharing the
//     same blob_key), unblocking blob GC so 0 bytes leak.
//   - POST /api/attachments/upload enforces the per-workspace storage quota (including under
//     concurrent uploads), allows deduplicated re-uploads, and reclaims quota on thread deletion.
//   - CleanupOrphanAttachments sweeps dangling uploaded_attachments whose thread is already gone.
func TestThreadAndCaptainDeleteCleansAttachmentsAndWorkspaceQuota(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "TON276 Quota WS",
		Slug: "ton276-" + randomHex(4),
	})
	if err != nil {
		t.Fatalf("create workspace: %v", err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM uploaded_attachments WHERE workspace_id = $1`, ws.ID)
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})

	nodeID := "node-ton276-" + randomHex(4)
	_, _ = store.UpsertNode(ctx, protocol.NodeInfo{
		ID: nodeID, WorkspaceID: ws.ID, Name: "Local", Kind: "daemon", Access: "shared", Status: protocol.NodeStatusOnline,
	})
	tgt, err := store.CreateTarget(ctx, protocol.ExecutionTarget{
		ID: "tgt-ton276-" + randomHex(4), WorkspaceID: ws.ID, NodeID: nodeID, Name: "Target", Kind: protocol.TargetKindLocal, Status: protocol.TargetStatusOnline,
	})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}

	// Small 1000-byte workspace attachment quota to exercise enforcement & reclamation precisely.
	cfg := config.Load()
	cfg.AuthMode = "local"
	cfg.AttachmentQuotaBytes = 1000

	hub := node.NewNodeHub(ws.ID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(nodeID, ws.ID, "", t.TempDir()))
	srv := NewServer(Dependencies{
		Config:    cfg,
		DB:        store,
		BlobStore: blobs,
		NodeHub:   hub,
	})
	srv.workspaceID = ws.ID
	srv.userID = db.DefaultUserID
	router := srv.Router()

	upload := func(filename string, data []byte) *httptest.ResponseRecorder {
		t.Helper()
		body, ct := buildMultipartUpload(t, filename, "application/octet-stream", data, map[string]string{"kind": "file"})
		req := httptest.NewRequest(http.MethodPost, "/api/attachments/upload", body)
		req.Header.Set("Content-Type", ct)
		req.Header.Set(WorkspaceHeader, ws.ID)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	delReq := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodDelete, path, nil)
		req.Header.Set(WorkspaceHeader, ws.ID)
		req.Header.Set("Origin", "http://127.0.0.1:8618") // a person in the browser
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	decodeUpload := func(rec *httptest.ResponseRecorder) uploadAttachmentResponse {
		t.Helper()
		if rec.Code != http.StatusCreated {
			t.Fatalf("expected 201 upload, got %d body=%s", rec.Code, rec.Body.String())
		}
		var out uploadAttachmentResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("decode upload: %v", err)
		}
		return out
	}

	// 1. Quota enforcement: 600 bytes OK, duplicate 600 bytes OK (dedup), distinct 500 bytes rejected (413 quota_exceeded).
	dataA := bytes.Repeat([]byte("A"), 600)
	upA := decodeUpload(upload("a.bin", dataA))
	upADup := decodeUpload(upload("a-copy.bin", dataA))

	dataB := bytes.Repeat([]byte("B"), 500)
	recOver := upload("b-over.bin", dataB)
	if recOver.Code != http.StatusRequestEntityTooLarge || codeOf(recOver) != "quota_exceeded" {
		t.Fatalf("over-quota upload: got %d (%s), want 413 quota_exceeded", recOver.Code, recOver.Body.String())
	}

	// 2. Attach upA to thr1 and upADup to thr2; delete thr1 -> row deleted, shared blob stays!
	// Then delete thr2 -> shared blob deleted and quota reclaimed!
	thr1, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: ws.ID, TargetID: tgt.ID, Title: "T1", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	thr2, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: ws.ID, TargetID: tgt.ID, Title: "T2", Harness: protocol.HarnessClaudeCode})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkUploadedAttachmentAttached(ctx, upA.BlobID, thr1.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.MarkUploadedAttachmentAttached(ctx, upADup.BlobID, thr2.ID); err != nil {
		t.Fatal(err)
	}
	rowA, err := store.GetUploadedAttachment(ctx, upA.BlobID)
	if err != nil {
		t.Fatal(err)
	}

	// Delete thr1 via HTTP.
	delRec := delReq("/api/threads/" + thr1.ID)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE thr1: got %d %s", delRec.Code, delRec.Body.String())
	}
	if _, err := store.GetUploadedAttachment(ctx, upA.BlobID); err != db.ErrNotFound {
		t.Fatalf("expected upA row removed with thr1, got %v", err)
	}
	if exists, _ := blobs.Exists(ctx, rowA.BlobKey); !exists {
		t.Fatalf("shared blob %s must remain while thr2 still references it", rowA.BlobKey)
	}

	// Delete thr2 via HTTP -> now 0 refs remain -> blob deleted AND quota reclaimed!
	delRec = delReq("/api/threads/" + thr2.ID)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE thr2: got %d %s", delRec.Code, delRec.Body.String())
	}
	if _, err := store.GetUploadedAttachment(ctx, upADup.BlobID); err != db.ErrNotFound {
		t.Fatalf("expected upADup row removed with thr2, got %v", err)
	}
	if exists, _ := blobs.Exists(ctx, rowA.BlobKey); exists {
		t.Fatalf("expected blob %s deleted from blobstore once last referencing thread deleted", rowA.BlobKey)
	}

	// 3. After reclamation, 500-byte dataB upload now succeeds!
	upB := decodeUpload(upload("b-now-ok.bin", dataB))
	rowB, err := store.GetUploadedAttachment(ctx, upB.BlobID)
	if err != nil {
		t.Fatal(err)
	}

	// 4. Captain deletion with shared attachment + Captain Drive entry (TON-239):
	// both uploaded_attachments and drive_entries reference rowB.BlobKey; deleting the captain via
	// DELETE /api/bots/{id} must remove BOTH and delete the underlying blob from storage!
	capBot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: tgt.ID, Title: "Cap-TON276",
		Harness: protocol.HarnessClaudeCode, IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MarkUploadedAttachmentAttached(ctx, upB.BlobID, capBot.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := srv.drive.SaveOwnerBlobRef(ctx, drive.SaveOwnerBlobRefInput{
		WorkspaceID: ws.ID,
		CaptainID:   capBot.ID,
		Filename:    "b-now-ok.bin",
		MimeType:    "application/octet-stream",
		SizeBytes:   int64(len(dataB)),
		SHA256:      rowB.SHA256,
		BlobKey:     rowB.BlobKey,
		Author:      db.DriveAuthor{Kind: "user", ID: db.DefaultUserID, Name: "Owner"},
	}); err != nil {
		t.Fatalf("SaveOwnerBlobRef: %v", err)
	}

	delRec = delReq("/api/bots/" + capBot.ID)
	if delRec.Code != http.StatusNoContent {
		t.Fatalf("DELETE captain: got %d %s", delRec.Code, delRec.Body.String())
	}
	if _, err := store.GetUploadedAttachment(ctx, upB.BlobID); err != db.ErrNotFound {
		t.Fatalf("expected captain attachment row deleted, got %v", err)
	}
	if exists, _ := blobs.Exists(ctx, rowB.BlobKey); exists {
		t.Fatalf("shared captain Drive + attachment blob %s leaked after captain deletion!", rowB.BlobKey)
	}

	// 5. Concurrent uploads race against workspace quota (1000 bytes): at most 3 distinct 300-byte uploads succeed!
	const nWorkers = 6
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		created int
		over    int
	)
	for i := 0; i < nWorkers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			payload := bytes.Repeat([]byte{byte('0' + idx)}, 300)
			rec := upload(fmt.Sprintf("race-%d.bin", idx), payload)
			mu.Lock()
			switch rec.Code {
			case http.StatusCreated:
				created++
			case http.StatusRequestEntityTooLarge:
				over++
			}
			mu.Unlock()
		}(i)
	}
	wg.Wait()
	if created != 3 || over != 3 {
		t.Fatalf("concurrent quota race: created=%d over=%d, want 3 created and 3 rejected (quota=1000, item=300)", created, over)
	}

	// 6. CleanupOrphanAttachments sweeps dangling rows whose thread_id no longer exists in threads.
	danglingKey := "attachments/" + ws.ID + "/dangling-" + randomHex(4)
	if _, err := blobs.Put(ctx, danglingKey, bytes.NewReader([]byte("dangling-bytes"))); err != nil {
		t.Fatal(err)
	}
	danglingRow, err := store.CreateUploadedAttachment(ctx, protocol.UploadedAttachment{
		WorkspaceID: ws.ID,
		BlobKey:     danglingKey,
		Filename:    "ghost.bin",
		MimeType:    "application/octet-stream",
		SizeBytes:   14,
		ThreadID:    "thr-already-deleted-" + randomHex(4),
		AttachedAt:  time.Now().UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		t.Fatal(err)
	}
	cleaned, err := srv.CleanupOrphanAttachments(ctx, 24*time.Hour)
	if err != nil {
		t.Fatalf("CleanupOrphanAttachments: %v", err)
	}
	if cleaned < 1 {
		t.Fatalf("expected dangling attachment cleaned, got %d", cleaned)
	}
	if _, err := store.GetUploadedAttachment(ctx, danglingRow.ID); err != db.ErrNotFound {
		t.Fatalf("expected dangling row removed, got %v", err)
	}
	if exists, _ := blobs.Exists(ctx, danglingKey); exists {
		t.Fatalf("expected dangling blob %s deleted from storage", danglingKey)
	}
}
