package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Somebody makes a captain a thread, and nobody uses it for a month. Its files are still there, and it gets them back when it is a
// captain again: the sweep must not take the only copy (TON-611).
func TestTheFilesOfAFormerCaptainStay(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Former captain", Slug: "former-captain-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "owner@former-captain.test", Name: "Owner", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, owner.ID)
	})

	capA, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Cap A", IsCaptain: true, CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]auth.Principal{
		"tok_owner": {Kind: auth.PrincipalUser, SessionID: "s-owner", ClientKind: "web", WorkspaceID: ws.ID, UserID: owner.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
	}
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	srv := NewServer(Dependencies{
		Config:    cfg,
		DB:        store,
		BlobStore: blobs,
		Auth:      fakeResolver{tokens: tokens},
	})
	router := srv.Router()

	putFile := func(capID, relPath string, body []byte) protocol.DriveEntry {
		req := httptest.NewRequest(http.MethodPut, "/api/drive/"+capID+"/files/"+relPath, bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok_owner")
		req.Header.Set("Content-Type", "text/plain")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated && rec.Code != http.StatusOK {
			t.Fatalf("PUT %s/%s: %d %s", capID, relPath, rec.Code, rec.Body.String())
		}
		var up protocol.DriveUploadResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &up)
		return up.Entry
	}

	entry := putFile(capA.ID, "draft.txt", []byte("the only copy of the draft"))
	key := drive.DriveBlobKey(ws.ID, entry.SHA256)
	call := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer tok_owner")
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, r)
		return w
	}
	demote := func() {
		r := call(http.MethodPatch, "/api/bots/"+capA.ID, `{"isCaptain":false}`)
		if r.Code != 200 {
			t.Fatalf("make plain: %d %s", r.Code, r.Body)
		}
		th, err := store.GetThread(ctx, capA.ID)
		if err != nil || th.IsCaptain {
			t.Fatal("not a plain thread", err)
		}
	}
	demote()
	r := call(http.MethodPatch, "/api/threads/"+capA.ID, `{"isCaptain":true}`)
	if r.Code != 200 {
		t.Fatalf("promote: %d %s", r.Code, r.Body)
	}
	r = call(http.MethodGet, "/api/drive/"+capA.ID+"/files/draft.txt", "")
	if r.Code != 200 || r.Body.String() != "the only copy of the draft" {
		t.Fatalf("restore before sweep: %d %s", r.Code, r.Body)
	}
	demote()
	cutoff := time.Now().UTC().AddDate(0, 0, -30)
	if _, err := store.Pool().Exec(ctx, `UPDATE threads SET last_activity_at=$2,updated_at=$2 WHERE id=$1`, capA.ID, cutoff.AddDate(0, 0, -1)); err != nil {
		t.Fatal(err)
	}
	existed, err := blobs.Exists(ctx, key)
	if err != nil || !existed {
		t.Fatalf("setup: %v, %v", existed, err)
	}
	n, err := srv.deleteIdleThreads(ctx, cutoff)
	if err != nil {
		t.Fatal(err)
	}
	exists, err := blobs.Exists(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	_, threadErr := store.GetThread(ctx, capA.ID)
	if n != 0 || !exists || threadErr != nil {
		t.Errorf("%d deleted, its file is there: %v, the thread: %v", n, exists, threadErr)
	}
}
