package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/realtime"
)

// TestDriveUpdatedRealtimeScopedToPrivateCaptain (TON-270):
// drive.updated broadcasts on /ws/events must scope private captain activity strictly to the
// captain's creator and editors (via ScopeToThread) and fail closed when the captain lookup fails
// or a private captain has no identifiable owner. Workspace-visible captains continue broadcasting
// to all workspace members.
func TestDriveUpdatedRealtimeScopedToPrivateCaptain(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "Drive WS Leak Test", Slug: "drive-ws-leak-" + randomHex(4), Kind: "team",
		DefaultThreadVisibility: "workspace", AllowPrivateThreads: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})

	creator, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "creator-" + randomHex(4) + "@drive.test", Name: "Creator", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	editor, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "editor-" + randomHex(4) + "@drive.test", Name: "Editor", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "viewer-" + randomHex(4) + "@drive.test", Name: "Viewer", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = ANY($1)`, []string{creator.ID, editor.ID, viewer.ID})
	})

	privateBot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        db.DefaultLocalTargetID,
		Title:           "Private Captain",
		IsCaptain:       true,
		Visibility:      "private",
		CreatedByUserID: creator.ID,
		EditorUserIDs:   []string{editor.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	ownerlessPrivateBot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID,
		TargetID:    db.DefaultLocalTargetID,
		Title:       "Ownerless Private Captain",
		IsCaptain:   true,
		Visibility:  "private",
	})
	if err != nil {
		t.Fatal(err)
	}
	workspaceBot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        db.DefaultLocalTargetID,
		Title:           "Workspace Captain",
		IsCaptain:       true,
		Visibility:      "workspace",
		CreatedByUserID: creator.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Config{AuthMode: "jwt", PublicURL: "https://ton618.example.com"}
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	hub := realtime.NewHub(store)
	t.Cleanup(hub.Close)
	srv := NewServer(Dependencies{Config: cfg, DB: store, BlobStore: blobs, Auth: authSvc, KV: kvMem, RealtimeHub: hub})
	router := srv.Router()

	mintSess := func(uid string) string {
		t.Helper()
		tok, _, _, err := authSvc.CreateSessionWithKind(ctx, ws.ID, uid, "test", "desktop")
		if err != nil {
			t.Fatalf("session %s: %v", uid, err)
		}
		return tok
	}
	creatorTok := mintSess(creator.ID)
	editorTok := mintSess(editor.ID)
	viewerTok := mintSess(viewer.ID)

	ts := httptest.NewServer(router)
	t.Cleanup(ts.Close)

	dialEvents := func(tok string) *websocket.Conn {
		t.Helper()
		u := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws/events?workspaceId=" + ws.ID + "&token=" + tok
		conn, _, err := (&websocket.Dialer{HandshakeTimeout: 5 * time.Second}).Dial(u, nil)
		if err != nil {
			t.Fatalf("dial /ws/events: %v", err)
		}
		t.Cleanup(func() { _ = conn.Close() })
		return conn
	}
	readFrame := func(conn *websocket.Conn) map[string]any {
		t.Helper()
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		var msg map[string]any
		if err := conn.ReadJSON(&msg); err != nil {
			t.Fatalf("read ws frame: %v", err)
		}
		return msg
	}
	barrier := func(name string, conn *websocket.Conn, tag string) {
		t.Helper()
		if err := conn.WriteJSON(map[string]string{"type": "ping", "ts": tag}); err != nil {
			t.Fatalf("ping %s/%s: %v", name, tag, err)
		}
		msg := readFrame(conn)
		if msg["type"] != "pong" || msg["ts"] != tag {
			t.Fatalf("SECURITY VIOLATION: %s received unexpected WS frame before barrier %s: %v", name, tag, msg)
		}
	}

	creatorConn := dialEvents(creatorTok)
	editorConn := dialEvents(editorTok)
	viewerConn := dialEvents(viewerTok)
	barrier("creator", creatorConn, "ready")
	barrier("editor", editorConn, "ready")
	barrier("viewer", viewerConn, "ready")

	// 1. Mutate private captain's Drive via HTTP PUT (full path through drive.Service.OnChanged).
	putReq := httptest.NewRequest(http.MethodPut, "/api/drive/"+privateBot.ID+"/files/secret.txt", strings.NewReader("classified"))
	putReq.Header.Set("Authorization", "Bearer "+creatorTok)
	putReq.Header.Set("X-Workspace-ID", ws.ID)
	putReq.Header.Set("Content-Type", "text/plain")
	putRec := httptest.NewRecorder()
	router.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusCreated {
		t.Fatalf("put private drive file: %d %s", putRec.Code, putRec.Body.String())
	}

	// Creator and editor MUST receive drive.updated for privateBot.
	if msg := readFrame(creatorConn); msg["type"] != protocol.DriveUpdatedEvent || msg["threadId"] != privateBot.ID {
		t.Fatalf("creator expected drive.updated for %s, got %v", privateBot.ID, msg)
	}
	if msg := readFrame(editorConn); msg["type"] != protocol.DriveUpdatedEvent || msg["threadId"] != privateBot.ID {
		t.Fatalf("editor expected drive.updated for %s, got %v", privateBot.ID, msg)
	}
	// Non-editor workspace member MUST receive ZERO frames for privateBot.
	barrier("viewer", viewerConn, "after-private-drive-put")

	// 2. Fail closed on missing captain and on ownerless private captain.
	srv.broadcastDriveUpdated(ws.ID, "missing-captain-id")
	srv.broadcastDriveUpdated(ws.ID, ownerlessPrivateBot.ID)
	barrier("creator", creatorConn, "after-fail-closed")
	barrier("editor", editorConn, "after-fail-closed")
	barrier("viewer", viewerConn, "after-fail-closed")

	// 3. Workspace-visible captain Drive mutation MUST still broadcast to all workspace members.
	wsPutReq := httptest.NewRequest(http.MethodPut, "/api/drive/"+workspaceBot.ID+"/files/public.txt", strings.NewReader("shared"))
	wsPutReq.Header.Set("Authorization", "Bearer "+creatorTok)
	wsPutReq.Header.Set("X-Workspace-ID", ws.ID)
	wsPutReq.Header.Set("Content-Type", "text/plain")
	wsPutRec := httptest.NewRecorder()
	router.ServeHTTP(wsPutRec, wsPutReq)
	if wsPutRec.Code != http.StatusCreated {
		t.Fatalf("put workspace drive file: %d %s", wsPutRec.Code, wsPutRec.Body.String())
	}
	for name, conn := range map[string]*websocket.Conn{"creator": creatorConn, "editor": editorConn, "viewer": viewerConn} {
		if msg := readFrame(conn); msg["type"] != protocol.DriveUpdatedEvent || msg["threadId"] != workspaceBot.ID {
			t.Fatalf("%s expected drive.updated for workspace bot %s, got %v", name, workspaceBot.ID, msg)
		}
	}
}
