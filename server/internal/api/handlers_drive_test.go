package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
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
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestDriveAPIUploadVersioningCacheHeadersAndAuthz(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Drive API WS", Slug: "drive-api-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	otherWS, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Other Drive WS", Slug: "other-drive-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = ANY($1)`, []string{ws.ID, otherWS.ID})
	})

	creator, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "creator@drive.test", Name: "Creator", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	editor, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "editor@drive.test", Name: "Editor", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	viewer, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "viewer@drive.test", Name: "Viewer", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	outsider, err := store.CreateUser(ctx, protocol.User{WorkspaceID: otherWS.ID, Email: "outsider@drive.test", Name: "Outsider", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}

	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        db.DefaultLocalTargetID,
		Title:           "Alpha Captain",
		IsCaptain:       true,
		Visibility:      "workspace",
		CreatedByUserID: creator.ID,
		EditorUserIDs:   []string{editor.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	privateBot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        db.DefaultLocalTargetID,
		Title:           "Private Captain",
		IsCaptain:       true,
		Visibility:      "private",
		CreatedByUserID: creator.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	crew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        db.DefaultLocalTargetID,
		Title:           "Crew Thread",
		CaptainID:       bot.ID,
		CreatedByUserID: creator.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	otherCrew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        db.DefaultLocalTargetID,
		Title:           "Other Crew",
		CaptainID:       privateBot.ID,
		CreatedByUserID: creator.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	tokens := map[string]auth.Principal{
		"tok_creator":   {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: creator.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
		"tok_editor":    {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: editor.ID, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}},
		"tok_viewer":    {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: viewer.ID, Role: auth.RoleMember, Scopes: []auth.Scope{auth.ScopeAll}},
		"tok_outsider":  {Kind: auth.PrincipalUser, WorkspaceID: otherWS.ID, UserID: outsider.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
		"ton_tt_bot":    {Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, ThreadID: bot.ID, TurnID: "tu-bot"},
		"ton_tt_crew":   {Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, ThreadID: crew.ID, TurnID: "tu-crew"},
		"ton_tt_other":  {Kind: auth.PrincipalTurn, WorkspaceID: ws.ID, ThreadID: otherCrew.ID, TurnID: "tu-other"},
	}

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	router := NewServer(Dependencies{
		Config:    cfg,
		DB:        store,
		BlobStore: blobs,
		Auth:      fakeResolver{tokens: tokens},
	}).Router()

	doReq := func(tok, method, targetURL string, body io.Reader, contentType string, headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, targetURL, body)
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	uploadMultipart := func(tok, captainID, pathVal, filename string, data []byte) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		if pathVal != "" {
			_ = mw.WriteField("path", pathVal)
		}
		fw, err := mw.CreateFormFile("file", filename)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write(data)
		_ = mw.Close()
		return doReq(tok, http.MethodPost, "/api/drive/"+captainID+"/upload", &buf, mw.FormDataContentType(), nil)
	}

	// 1. Crew turn token uploads a PNG image to its captain's Drive -> 201 Created, authorKind=agent.
	png1 := []byte("\x89PNG\r\n\x1a\nrender-v1")
	rec := uploadMultipart("ton_tt_crew", bot.ID, "renders/home screen.png", "home screen.png", png1)
	if rec.Code != http.StatusCreated {
		t.Fatalf("crew upload: %d %s", rec.Code, rec.Body)
	}
	var up1 protocol.DriveUploadResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &up1); err != nil {
		t.Fatal(err)
	}
	if up1.Entry.Version != 1 || up1.Entry.AuthorKind != "agent" || up1.Entry.ThreadID != crew.ID {
		t.Fatalf("unexpected upload metadata: %+v", up1.Entry)
	}

	// 2. Foreign crew turn token cannot write to bot's Drive -> 403 Forbidden.
	if rec := uploadMultipart("ton_tt_other", bot.ID, "renders/hack.png", "hack.png", png1); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for foreign crew write, got %d %s", rec.Code, rec.Body)
	}

	// 3. Workspace viewer can read, cannot write (403 read-only).
	rec = doReq("tok_viewer", http.MethodGet, up1.Entry.URL, nil, "", nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("viewer get image: %d ct=%q body=%s", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
	etag1 := rec.Header().Get("ETag")
	if etag1 == "" || rec.Header().Get("Cache-Control") != cacheRevalidatePrivate {
		t.Fatalf("unexpected cache headers: etag=%q cc=%q", etag1, rec.Header().Get("Cache-Control"))
	}
	if rec := doReq("tok_viewer", http.MethodGet, up1.Entry.URL, nil, "", map[string]string{"If-None-Match": etag1}); rec.Code != http.StatusNotModified {
		t.Fatalf("expected 304 Not Modified, got %d", rec.Code)
	}
	if rec := uploadMultipart("tok_viewer", bot.ID, "renders/nope.png", "nope.png", png1); rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer write, got %d", rec.Code)
	}

	// 4. Outsider from another workspace gets 404.
	if rec := doReq("tok_outsider", http.MethodGet, up1.Entry.URL, nil, "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-workspace read, got %d", rec.Code)
	}
	// Viewer cannot see creator's private captain Drive -> 404.
	if rec := doReq("tok_viewer", http.MethodGet, "/api/drive/"+privateBot.ID+"/summary", nil, "", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for private captain drive, got %d", rec.Code)
	}

	// 5. Editor uploads v2 via PUT raw body; ?v=1 stays immutable with v1 bytes!
	png2 := []byte("\x89PNG\r\n\x1a\nrender-v2-updated")
	rec = doReq("tok_editor", http.MethodPut, up1.Entry.URL+"?note=retina", bytes.NewReader(png2), "image/png", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("editor PUT v2: %d %s", rec.Code, rec.Body)
	}
	var up2 protocol.DriveUploadResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &up2)
	if up2.Entry.Version != 2 || up2.Entry.AuthorKind != "user" || up2.Entry.AuthorID != editor.ID {
		t.Fatalf("unexpected v2 metadata: %+v", up2.Entry)
	}

	// Plain ?v=1 revalidates (safe across delete + recreate); ?v=1&sha=<matching> is immutable.
	recV1 := doReq("tok_creator", http.MethodGet, up1.Entry.URL+"?v=1", nil, "", nil)
	if recV1.Code != http.StatusOK || !bytes.Equal(recV1.Body.Bytes(), png1) || recV1.Header().Get("Cache-Control") != cacheRevalidatePrivate {
		t.Fatalf("plain v1 fetch: code=%d cc=%q len=%d", recV1.Code, recV1.Header().Get("Cache-Control"), recV1.Body.Len())
	}
	recV1Pinned := doReq("tok_creator", http.MethodGet, up1.Entry.URL+"?v=1&sha="+up1.Entry.SHA256, nil, "", nil)
	if recV1Pinned.Code != http.StatusOK || !bytes.Equal(recV1Pinned.Body.Bytes(), png1) || recV1Pinned.Header().Get("Cache-Control") != cacheImmutablePrivate {
		t.Fatalf("digest-pinned v1 fetch: code=%d cc=%q len=%d", recV1Pinned.Code, recV1Pinned.Header().Get("Cache-Control"), recV1Pinned.Body.Len())
	}

	// 6. XSS safety: HTML files are never served as text/html; SVG carries sandbox CSP; ?download=1 forces attachment.
	rec = uploadMultipart("tok_creator", bot.ID, "reports/poc.html", "poc.html", []byte("<script>alert(1)</script>"))
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload html: %d %s", rec.Code, rec.Body)
	}
	recHTML := doReq("tok_creator", http.MethodGet, "/api/drive/"+bot.ID+"/files/reports/poc.html", nil, "", nil)
	if recHTML.Code != http.StatusOK || strings.Contains(recHTML.Header().Get("Content-Type"), "text/html") || !strings.Contains(recHTML.Header().Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("unsafe html headers: ct=%q csp=%q", recHTML.Header().Get("Content-Type"), recHTML.Header().Get("Content-Security-Policy"))
	}
	recDL := doReq("tok_creator", http.MethodGet, up1.Entry.URL+"?download=1", nil, "", nil)
	if !strings.Contains(recDL.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("expected attachment disposition on download=1, got %q", recDL.Header().Get("Content-Disposition"))
	}

	// 7. Summary, entries, stat, restore, move, delete all work cleanly.
	recSum := doReq("tok_creator", http.MethodGet, "/api/drive/"+bot.ID+"/summary", nil, "", nil)
	if recSum.Code != http.StatusOK {
		t.Fatalf("summary: %d %s", recSum.Code, recSum.Body)
	}
	var sum protocol.DriveSummary
	_ = json.Unmarshal(recSum.Body.Bytes(), &sum)
	if sum.FileCount != 2 || len(sum.Recent) != 2 {
		t.Fatalf("unexpected summary: %+v", sum)
	}

	recRestore := doReq("tok_creator", http.MethodPost, "/api/drive/"+bot.ID+"/restore",
		strings.NewReader(`{"path":"renders/home screen.png","version":1}`), "application/json", nil)
	if recRestore.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", recRestore.Code, recRestore.Body)
	}
	var restored protocol.DriveEntry
	_ = json.Unmarshal(recRestore.Body.Bytes(), &restored)
	if restored.Version != 3 || restored.SHA256 != up1.Entry.SHA256 {
		t.Fatalf("unexpected restored entry: %+v", restored)
	}

	recDel := doReq("ton_tt_bot", http.MethodDelete, "/api/drive/"+bot.ID+"/files/reports/poc.html", nil, "", nil)
	if recDel.Code != http.StatusOK {
		t.Fatalf("captain delete: %d %s", recDel.Code, recDel.Body)
	}

	// 8. Filenames with characters JS encodeURIComponent encodes (`:`, `+`, `@`) round-trip cleanly.
	specialBytes := []byte("\x89PNG\r\n\x1a\nspecial-chars")
	recSpec := uploadMultipart("tok_creator", bot.ID, "renders/shot 10:30+v1@2x.png", "shot 10:30+v1@2x.png", specialBytes)
	if recSpec.Code != http.StatusCreated {
		t.Fatalf("upload special filename: %d %s", recSpec.Code, recSpec.Body)
	}
	encodedSpecialURL := "/api/drive/" + bot.ID + "/files/renders/shot%2010%3A30%2Bv1%402x.png"
	recSpecGet := doReq("tok_creator", http.MethodGet, encodedSpecialURL, nil, "", nil)
	if recSpecGet.Code != http.StatusOK || !bytes.Equal(recSpecGet.Body.Bytes(), specialBytes) {
		t.Fatalf("GET encoded special filename: %d body=%q", recSpecGet.Code, recSpecGet.Body.String())
	}
	recSpecDel := doReq("tok_creator", http.MethodDelete, encodedSpecialURL, nil, "", nil)
	if recSpecDel.Code != http.StatusOK {
		t.Fatalf("DELETE encoded special filename: %d %s", recSpecDel.Code, recSpecDel.Body)
	}

	// 9. Literal `%` in filenames + trailing multipart fields (`file` sent BEFORE `path` & `note`).
	var trailBuf bytes.Buffer
	trailMW := multipart.NewWriter(&trailBuf)
	fw, err := trailMW.CreateFormFile("file", "100% done.md")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write([]byte("# 100% done\n"))
	_ = trailMW.WriteField("path", "reports/100% done.md")
	_ = trailMW.WriteField("note", "trailing-fields-ok")
	_ = trailMW.Close()
	recTrail := doReq("tok_creator", http.MethodPost, "/api/drive/"+bot.ID+"/upload", &trailBuf, trailMW.FormDataContentType(), nil)
	if recTrail.Code != http.StatusCreated {
		t.Fatalf("trailing multipart fields upload: %d %s", recTrail.Code, recTrail.Body)
	}
	var trailUp protocol.DriveUploadResponse
	_ = json.Unmarshal(recTrail.Body.Bytes(), &trailUp)
	if trailUp.Entry.Path != "reports/100% done.md" {
		t.Fatalf("expected trailing path to apply, got %q", trailUp.Entry.Path)
	}
	recPctGet := doReq("tok_creator", http.MethodGet, "/api/drive/"+bot.ID+"/files/reports/100%25%20done.md", nil, "", nil)
	if recPctGet.Code != http.StatusOK || recPctGet.Body.String() != "# 100% done\n" {
		t.Fatalf("GET literal percent filename: %d %q", recPctGet.Code, recPctGet.Body.String())
	}
}

// Finding #9: Browser cookie sessions can upload multipart files to /api/drive/{captainId}/upload
// when carrying a valid X-Ton618-CSRF token and are rejected without it or on cross-site/traversal paths.
func TestDriveCookieSessionMultipartUploadCSRF(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Drive CSRF WS", Slug: "drive-csrf-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	user, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "cookie@drive.test", Name: "Cookie User", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddWorkspaceMember(ctx, ws.ID, user.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = $1`, user.ID)
	})

	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID:     ws.ID,
		TargetID:        db.DefaultLocalTargetID,
		Title:           "Cookie Captain",
		IsCaptain:       true,
		CreatedByUserID: user.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	kvMem := kv.NewMemory()
	authSvc := auth.NewService(store, kvMem, cfg, auth.Options{})
	authSvc.SetSessionStore(store)

	router := NewServer(Dependencies{
		Config:    cfg,
		DB:        store,
		BlobStore: blobs,
		Auth:      authSvc,
		KV:        kvMem,
	}).Router()

	cookieTok, sid, _, err := authSvc.CreateSessionWithKind(ctx, ws.ID, user.ID, "test", "web")
	if err != nil {
		t.Fatalf("CreateSessionWithKind: %v", err)
	}
	csrfTok := authSvc.CSRFTokenForSession(sid)

	makeUpload := func(pathURL string, headers map[string]string) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("path", "docs/note.md")
		fw, err := mw.CreateFormFile("file", "note.md")
		if err != nil {
			t.Fatal(err)
		}
		_, _ = fw.Write([]byte("# Cookie Upload\n"))
		_ = mw.Close()

		req := httptest.NewRequest(http.MethodPost, pathURL, &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req.Header.Set("Origin", "http://127.0.0.1:5178")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.AddCookie(&http.Cookie{Name: auth.SessionCookie, Value: cookieTok})
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. Without CSRF header -> 403 csrf_rejected.
	if rec := makeUpload("/api/drive/"+bot.ID+"/upload", nil); rec.Code != http.StatusForbidden {
		t.Fatalf("cookie upload without CSRF: got %d want 403 (%s)", rec.Code, rec.Body.String())
	}
	// 2. With invalid CSRF header -> 403 csrf_rejected.
	if rec := makeUpload("/api/drive/"+bot.ID+"/upload", map[string]string{auth.CSRFHeader: "bad-token"}); rec.Code != http.StatusForbidden {
		t.Fatalf("cookie upload with bad CSRF: got %d want 403 (%s)", rec.Code, rec.Body.String())
	}
	// 3. With cross-site Sec-Fetch-Site even with valid CSRF -> 403 csrf_rejected.
	if rec := makeUpload("/api/drive/"+bot.ID+"/upload", map[string]string{auth.CSRFHeader: csrfTok, "Sec-Fetch-Site": "cross-site"}); rec.Code != http.StatusForbidden {
		t.Fatalf("cross-site cookie upload: got %d want 403 (%s)", rec.Code, rec.Body.String())
	}
	// 4. Multi-segment /api/drive/a/b/upload is NOT allowlisted -> 403 csrf_rejected.
	if rec := makeUpload("/api/drive/"+bot.ID+"/extra/upload", map[string]string{auth.CSRFHeader: csrfTok}); rec.Code != http.StatusForbidden {
		t.Fatalf("extra-segment multipart upload: got %d want 403 (%s)", rec.Code, rec.Body.String())
	}
	// 5. Valid cookie session + valid CSRF header -> 201 Created!
	if rec := makeUpload("/api/drive/"+bot.ID+"/upload", map[string]string{auth.CSRFHeader: csrfTok}); rec.Code != http.StatusCreated {
		t.Fatalf("valid cookie multipart upload: got %d want 201 (%s)", rec.Code, rec.Body.String())
	}
}

// fakeRemoteBlobStore wraps a LocalFS store while presenting Kind()="s3" so handlers_drive.go
// exercises the remote GetRange + If-Range code path.
type fakeRemoteBlobStore struct {
	blobstore.Store
	omitContentRange bool
}

func (f *fakeRemoteBlobStore) Kind() string { return blobstore.DriverS3 }

func (f *fakeRemoteBlobStore) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	rc, err := f.Store.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	// Hide io.ReadSeeker just like S3Store.Get does.
	return struct {
		io.Reader
		io.Closer
	}{Reader: rc, Closer: rc}, nil
}

func (f *fakeRemoteBlobStore) GetRange(ctx context.Context, key string, rng blobstore.ByteRange) (*blobstore.RangeObject, error) {
	ro, err := f.Store.GetRange(ctx, key, rng)
	if err != nil {
		return nil, err
	}
	if f.omitContentRange {
		_ = ro.Body.Close()
		rc, err := f.Get(ctx, key)
		if err != nil {
			return nil, err
		}
		meta, _ := f.Store.Head(ctx, key)
		return &blobstore.RangeObject{
			Body:         rc,
			Meta:         meta,
			Length:       meta.Size,
			ContentRange: "",
		}, nil
	}
	return ro, nil
}

// Finding #16: Remote Range requests honor If-Range (strong ETag or exact Last-Modified) and
// only emit 206 Partial Content when GetRange returns a validated non-empty Content-Range.
func TestDriveRemoteRangeAndIfRange(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	localBlobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	remoteBlobs := &fakeRemoteBlobStore{Store: localBlobs}

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Drive Range WS", Slug: "drive-range-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Range Captain", IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]auth.Principal{
		"tok_owner": {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: "u-owner", Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
	}
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	router := NewServer(Dependencies{
		Config:    cfg,
		DB:        store,
		BlobStore: remoteBlobs,
		Auth:      fakeResolver{tokens: tokens},
	}).Router()

	payload := []byte("0123456789abcdefghij")
	putReq := httptest.NewRequest(http.MethodPut, "/api/drive/"+bot.ID+"/files/data.bin", bytes.NewReader(payload))
	putReq.Header.Set("Authorization", "Bearer tok_owner")
	putReq.Header.Set("Content-Type", "application/octet-stream")
	putRec := httptest.NewRecorder()
	router.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusCreated {
		t.Fatalf("PUT data.bin: %d %s", putRec.Code, putRec.Body.String())
	}

	// Fetch headers first to grab current strong ETag & Last-Modified.
	getFull := func(headers map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/drive/"+bot.ID+"/files/data.bin", nil)
		req.Header.Set("Authorization", "Bearer tok_owner")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	baseRec := getFull(nil)
	etag := baseRec.Header().Get("ETag")
	lastMod := baseRec.Header().Get("Last-Modified")
	if etag == "" || lastMod == "" {
		t.Fatalf("expected ETag and Last-Modified headers, got etag=%q lm=%q", etag, lastMod)
	}

	// 1. Matching strong If-Range -> 206 Partial Content with requested 5 bytes.
	rec := getFull(map[string]string{"Range": "bytes=0-4", "If-Range": etag})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "01234" || rec.Header().Get("Content-Range") == "" {
		t.Fatalf("matching strong If-Range: code=%d cr=%q body=%q", rec.Code, rec.Header().Get("Content-Range"), rec.Body.String())
	}

	// 2. Stale/mismatched If-Range ETag -> 200 OK with full payload (never splices versions!).
	rec = getFull(map[string]string{"Range": "bytes=0-4", "If-Range": `"0000000000000000000000000000000000000000000000000000000000000000"`})
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Fatalf("mismatched If-Range ETag: expected 200 full body, got code=%d body=%q", rec.Code, rec.Body.String())
	}

	// 3. Weak If-Range ETag -> RFC 9110 §13.1.5 requires strong comparison -> 200 OK full payload.
	rec = getFull(map[string]string{"Range": "bytes=0-4", "If-Range": "W/" + etag})
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Fatalf("weak If-Range ETag: expected 200 full body, got code=%d body=%q", rec.Code, rec.Body.String())
	}

	// 4. Matching Last-Modified If-Range -> 206 Partial Content.
	rec = getFull(map[string]string{"Range": "bytes=5-9", "If-Range": lastMod})
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "56789" {
		t.Fatalf("matching date If-Range: code=%d body=%q", rec.Code, rec.Body.String())
	}

	// 5. Stale HTTP-date If-Range -> 200 OK full payload.
	staleDate := time.Now().UTC().Add(-2 * time.Hour).Format(http.TimeFormat)
	rec = getFull(map[string]string{"Range": "bytes=5-9", "If-Range": staleDate})
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Fatalf("stale date If-Range: expected 200 full body, got code=%d body=%q", rec.Code, rec.Body.String())
	}

	// 6. Upstream GetRange returns empty Content-Range (200 fallback) -> serve 200 OK, NEVER 206!
	remoteBlobs.omitContentRange = true
	rec = getFull(map[string]string{"Range": "bytes=0-4"})
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), payload) || rec.Header().Get("Content-Range") != "" {
		t.Fatalf("empty ContentRange from upstream: expected 200 full body without Content-Range, got code=%d cr=%q body=%q", rec.Code, rec.Header().Get("Content-Range"), rec.Body.String())
	}
}

// Finding #19: Deleting a captain (via DELETE /api/bots/{id} or DELETE /api/threads/{id})
// garbage-collects all unique Drive blobs while preserving blobs still referenced by another captain.
func TestDeleteCaptainCleansUpUniqueDriveBlobs(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Delete Captain WS", Slug: "drive-delcap-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "owner@delcap.test", Name: "Owner", Role: "owner"})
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
	capB, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Cap B", IsCaptain: true, CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	capC, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Cap C", IsCaptain: true, CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	tokens := map[string]auth.Principal{
		"tok_owner": {Kind: auth.PrincipalUser, SessionID: "s-owner", ClientKind: "web", WorkspaceID: ws.ID, UserID: owner.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
	}
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	router := NewServer(Dependencies{
		Config:    cfg,
		DB:        store,
		BlobStore: blobs,
		Auth:      fakeResolver{tokens: tokens},
	}).Router()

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

	sharedBytes := []byte("shared-between-A-and-B")
	onlyAv1 := putFile(capA.ID, "unique.txt", []byte("only-in-A-v1"))
	onlyAv2 := putFile(capA.ID, "unique.txt", []byte("only-in-A-v2"))
	sharedA := putFile(capA.ID, "shared.txt", sharedBytes)
	_ = putFile(capB.ID, "shared.txt", sharedBytes)
	onlyC := putFile(capC.ID, "only-c.txt", []byte("only-in-C"))

	keyAv1 := drive.DriveBlobKey(ws.ID, onlyAv1.SHA256)
	keyAv2 := drive.DriveBlobKey(ws.ID, onlyAv2.SHA256)
	keyShared := drive.DriveBlobKey(ws.ID, sharedA.SHA256)
	keyC := drive.DriveBlobKey(ws.ID, onlyC.SHA256)
	for _, k := range []string{keyAv1, keyAv2, keyShared, keyC} {
		if exists, _ := blobs.Exists(ctx, k); !exists {
			t.Fatalf("expected blob %s to exist before captain delete", k)
		}
	}

	// Delete Cap A via DELETE /api/bots/{id}.
	delA := httptest.NewRequest(http.MethodDelete, "/api/bots/"+capA.ID, nil)
	delA.Header.Set("Authorization", "Bearer tok_owner")
	recA := httptest.NewRecorder()
	router.ServeHTTP(recA, delA)
	if recA.Code != http.StatusNoContent {
		t.Fatalf("DELETE /api/bots/%s: %d %s", capA.ID, recA.Code, recA.Body.String())
	}

	if exists, _ := blobs.Exists(ctx, keyAv1); exists {
		t.Fatalf("expected Cap A unique v1 blob %s to be GC'd on bot delete", keyAv1)
	}
	if exists, _ := blobs.Exists(ctx, keyAv2); exists {
		t.Fatalf("expected Cap A unique v2 blob %s to be GC'd on bot delete", keyAv2)
	}
	if exists, _ := blobs.Exists(ctx, keyShared); !exists {
		t.Fatalf("expected shared blob %s to remain because Cap B still references it", keyShared)
	}

	// Delete Cap C via DELETE /api/threads/{id}.
	delC := httptest.NewRequest(http.MethodDelete, "/api/threads/"+capC.ID, nil)
	delC.Header.Set("Authorization", "Bearer tok_owner")
	recC := httptest.NewRecorder()
	router.ServeHTTP(recC, delC)
	if recC.Code != http.StatusNoContent {
		t.Fatalf("DELETE /api/threads/%s: %d %s", capC.ID, recC.Code, recC.Body.String())
	}
	if exists, _ := blobs.Exists(ctx, keyC); exists {
		t.Fatalf("expected Cap C unique blob %s to be GC'd on thread delete", keyC)
	}
}

// Finding #21: Delete + recreate restarts version numbering at v=1; plain ?v=1 must revalidate
// and only ?v=N&sha=<verified-sha256> receives immutable caching.
func TestDriveVersionCacheControlAfterDeleteRecreate(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Drive Cache WS", Slug: "drive-cache-" + strings.ToLower(t.Name())})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Cache Captain", IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tokens := map[string]auth.Principal{
		"tok_owner": {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: "u-owner", Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
	}
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	router := NewServer(Dependencies{
		Config:    cfg,
		DB:        store,
		BlobStore: blobs,
		Auth:      fakeResolver{tokens: tokens},
	}).Router()

	do := func(method, u string, body io.Reader, ct string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, u, body)
		req.Header.Set("Authorization", "Bearer tok_owner")
		if ct != "" {
			req.Header.Set("Content-Type", ct)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Upload initial v1.
	rec1 := do(http.MethodPut, "/api/drive/"+bot.ID+"/files/logo.png", bytes.NewReader([]byte("\x89PNG\r\n\x1a\nfirst")), "image/png")
	if rec1.Code != http.StatusCreated {
		t.Fatalf("PUT v1: %d %s", rec1.Code, rec1.Body.String())
	}
	var up1 protocol.DriveUploadResponse
	_ = json.Unmarshal(rec1.Body.Bytes(), &up1)

	// Plain ?v=1 MUST revalidate (not 1-year immutable).
	getPlain := do(http.MethodGet, up1.Entry.URL+"?v=1", nil, "")
	if getPlain.Code != http.StatusOK || getPlain.Header().Get("Cache-Control") != cacheRevalidatePrivate {
		t.Fatalf("plain ?v=1 cache-control: code=%d cc=%q", getPlain.Code, getPlain.Header().Get("Cache-Control"))
	}
	// ?v=1&sha=<matching> gets immutable cache control.
	getPinned := do(http.MethodGet, up1.Entry.URL+"?v=1&sha="+up1.Entry.SHA256, nil, "")
	if getPinned.Code != http.StatusOK || getPinned.Header().Get("Cache-Control") != cacheImmutablePrivate {
		t.Fatalf("sha-pinned ?v=1 cache-control: code=%d cc=%q", getPinned.Code, getPinned.Header().Get("Cache-Control"))
	}

	// Delete and recreate at the same path with new bytes -> version restarts at v=1 with new SHA.
	if delRec := do(http.MethodDelete, up1.Entry.URL, nil, ""); delRec.Code != http.StatusOK {
		t.Fatalf("DELETE: %d %s", delRec.Code, delRec.Body.String())
	}
	newBytes := []byte("\x89PNG\r\n\x1a\nsecond-recreated")
	rec2 := do(http.MethodPut, "/api/drive/"+bot.ID+"/files/logo.png", bytes.NewReader(newBytes), "image/png")
	if rec2.Code != http.StatusCreated {
		t.Fatalf("recreate PUT v1: %d %s", rec2.Code, rec2.Body.String())
	}
	var up2 protocol.DriveUploadResponse
	_ = json.Unmarshal(rec2.Body.Bytes(), &up2)

	// Plain ?v=1 returns new bytes and revalidates; stale ?v=1&sha=<old-sha> also revalidates (never immutable).
	getRecreated := do(http.MethodGet, up2.Entry.URL+"?v=1", nil, "")
	if getRecreated.Code != http.StatusOK || !bytes.Equal(getRecreated.Body.Bytes(), newBytes) || getRecreated.Header().Get("Cache-Control") != cacheRevalidatePrivate {
		t.Fatalf("recreated plain ?v=1: code=%d cc=%q body=%q", getRecreated.Code, getRecreated.Header().Get("Cache-Control"), getRecreated.Body.String())
	}
	getStaleSha := do(http.MethodGet, up2.Entry.URL+"?v=1&sha="+up1.Entry.SHA256, nil, "")
	if getStaleSha.Code != http.StatusOK || getStaleSha.Header().Get("Cache-Control") != cacheRevalidatePrivate {
		t.Fatalf("stale sha ?v=1: expected cacheRevalidatePrivate, got code=%d cc=%q", getStaleSha.Code, getStaleSha.Header().Get("Cache-Control"))
	}
	// Version list URL carries ?v=1&sha=<up2.Entry.SHA256>.
	verRec := do(http.MethodGet, "/api/drive/"+bot.ID+"/versions?path=logo.png", nil, "")
	if verRec.Code != http.StatusOK || !strings.Contains(verRec.Body.String(), "sha="+up2.Entry.SHA256) {
		t.Fatalf("expected versions response to include verified sha token, got %d %s", verRec.Code, verRec.Body.String())
	}
}

// Findings #6 & #23 (API guards): private captain crew visibility guards and folder move >512B 400 error.
func TestDrivePrivateCaptainCrewGuardsAndOverlongMoveHTTP(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{
		Name: "Vis Guard WS", Slug: "drive-vis-" + strings.ToLower(t.Name()), AllowPrivateThreads: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	owner, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "owner@vis.test", Name: "Owner", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "other@vis.test", Name: "Other", Role: "member"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddWorkspaceMember(ctx, ws.ID, owner.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	if err := store.AddWorkspaceMember(ctx, ws.ID, other.ID, "member"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM users WHERE id = ANY($1)`, []string{owner.ID, other.ID})
	})

	privCap, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Private Cap",
		IsCaptain: true, Visibility: "private", CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	wsThread, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Workspace Thread",
		Visibility: "workspace", CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	privCrew, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Private Crew",
		CaptainID: privCap.ID, Visibility: "private", CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	tokens := map[string]auth.Principal{
		"tok_owner": {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: owner.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
	}
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	router := NewServer(Dependencies{
		Config: cfg, DB: store, BlobStore: blobs, Auth: fakeResolver{tokens: tokens},
	}).Router()

	doJSON := func(method, u, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, u, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok_owner")
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// Recruiting a workspace-visible thread into a private captain is rejected (409).
	if rec := doJSON(http.MethodPost, "/api/captains/"+privCap.ID+"/crew", `{"threadId":"`+wsThread.ID+`"}`); rec.Code != http.StatusConflict {
		t.Fatalf("recruit workspace thread into private captain: expected 409, got %d %s", rec.Code, rec.Body.String())
	}
	// Widening a private captain's crew thread to workspace visibility is rejected (409).
	if rec := doJSON(http.MethodPatch, "/api/threads/"+privCrew.ID, `{"visibility":"workspace"}`); rec.Code != http.StatusConflict {
		t.Fatalf("widen private crew visibility: expected 409, got %d %s", rec.Code, rec.Body.String())
	}
	// Adding an editor who cannot read the private captain is rejected (409).
	if rec := doJSON(http.MethodPatch, "/api/threads/"+privCrew.ID, `{"editorUserIds":["`+other.ID+`"]}`); rec.Code != http.StatusConflict {
		t.Fatalf("add non-captain editor to private crew: expected 409, got %d %s", rec.Code, rec.Body.String())
	}

	// Finding #23: HTTP move that pushes a descendant over 512 bytes returns 400 invalid_path.
	deepPath := "f/" + strings.Repeat("a", 200) + "/" + strings.Repeat("b", 200) + ".txt"
	putReq := httptest.NewRequest(http.MethodPut, "/api/drive/"+privCap.ID+"/files/"+deepPath, strings.NewReader("hi"))
	putReq.Header.Set("Authorization", "Bearer tok_owner")
	putReq.Header.Set("Content-Type", "text/plain")
	putRec := httptest.NewRecorder()
	router.ServeHTTP(putRec, putReq)
	if putRec.Code != http.StatusCreated {
		t.Fatalf("PUT deep path: %d %s", putRec.Code, putRec.Body.String())
	}
	moveRec := doJSON(http.MethodPost, "/api/drive/"+privCap.ID+"/move", `{"from":"f","to":"`+strings.Repeat("x", 150)+`"}`)
	if moveRec.Code != http.StatusBadRequest {
		t.Fatalf("overlong folder move: expected 400 invalid_path, got %d %s", moveRec.Code, moveRec.Body.String())
	}
}
