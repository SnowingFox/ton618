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

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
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
	if rec := doReq("tok_viewer", http.MethodGet, up1.Entry.URL, nil, "", nil); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/png" {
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

	recV1 := doReq("tok_creator", http.MethodGet, up1.Entry.URL+"?v=1", nil, "", nil)
	if recV1.Code != http.StatusOK || !bytes.Equal(recV1.Body.Bytes(), png1) || recV1.Header().Get("Cache-Control") != cacheImmutablePrivate {
		t.Fatalf("pinned v1 fetch: code=%d cc=%q len=%d", recV1.Code, recV1.Header().Get("Cache-Control"), recV1.Body.Len())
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
