package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// inspectingBlobStore wraps a real Store and records the live temp files inside tmpDir while
// Put() is executing so tests can catch double-spooling directly.
type inspectingBlobStore struct {
	blobstore.Store
	tmpDir string

	mu            sync.Mutex
	maxDriveSpool int
	seenPrefixes  []string
}

func (s *inspectingBlobStore) Put(ctx context.Context, key string, r io.Reader, opts ...blobstore.PutOption) (int64, error) {
	entries, err := os.ReadDir(s.tmpDir)
	if err == nil {
		count := 0
		s.mu.Lock()
		for _, e := range entries {
			name := e.Name()
			if strings.HasPrefix(name, "ton618-drive-") {
				count++
				s.seenPrefixes = append(s.seenPrefixes, name)
			}
		}
		if count > s.maxDriveSpool {
			s.maxDriveSpool = count
		}
		s.mu.Unlock()
	}
	return s.Store.Put(ctx, key, r, opts...)
}

// TON-303: multipart Drive uploads must spool only ONCE to TMPDIR (never double-spooling both
// ton618-drive-mp-* and ton618-drive-upload-*), and >255-byte CJK/emoji filenames must truncate
// cleanly on UTF-8 boundaries instead of failing Postgres with SQLSTATE 22021.
func TestHandleUploadDriveFileSingleSpoolAndLongUTF8Filename(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	localBlobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	spoolDir := t.TempDir()
	t.Setenv("TMPDIR", spoolDir)

	blobs := &inspectingBlobStore{Store: localBlobs, tmpDir: spoolDir}

	ws, err := store.CreateWorkspace(ctx, protocol.Workspace{Name: "Drive Spool WS", Slug: "drive-spool-" + randomHex(4)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = store.Pool().Exec(context.Background(), `DELETE FROM workspaces WHERE id = $1`, ws.ID)
	})
	owner, err := store.CreateUser(ctx, protocol.User{WorkspaceID: ws.ID, Email: "owner-" + randomHex(4) + "@spool.test", Name: "Owner", Role: "owner"})
	if err != nil {
		t.Fatal(err)
	}
	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: ws.ID, TargetID: db.DefaultLocalTargetID, Title: "Spool Captain",
		IsCaptain: true, Visibility: "workspace", CreatedByUserID: owner.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	srv := NewServer(Dependencies{
		Config:    cfg,
		DB:        store,
		BlobStore: blobs,
		Auth: fakeResolver{tokens: map[string]auth.Principal{
			"tok_owner": {Kind: auth.PrincipalUser, WorkspaceID: ws.ID, UserID: owner.ID, Role: auth.RoleOwner, Scopes: []auth.Scope{auth.ScopeAll}},
		}},
		KV: kv.NewMemory(),
	})
	router := srv.Router()

	upload := func(filename string, content []byte, trailingFields map[string]string) *httptest.ResponseRecorder {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		fw, err := mw.CreateFormFile("file", filename)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fw.Write(content); err != nil {
			t.Fatal(err)
		}
		// Trailing fields after file exercise full multipart reading before PutFile.
		for k, v := range trailingFields {
			if err := mw.WriteField(k, v); err != nil {
				t.Fatal(err)
			}
		}
		if err := mw.Close(); err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/drive/"+bot.ID+"/upload", &body)
		req.Header.Set("Authorization", "Bearer tok_owner")
		req.Header.Set("Content-Type", mw.FormDataContentType())
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	// 1. Single-spool check with trailing path and note fields.
	payload := bytes.Repeat([]byte("drive-single-spool-payload\n"), 2048)
	rec := upload("report.txt", payload, map[string]string{"path": "reports/single.txt", "note": "single spool"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload failed: %d %s", rec.Code, rec.Body)
	}
	blobs.mu.Lock()
	maxSpool := blobs.maxDriveSpool
	seen := append([]string(nil), blobs.seenPrefixes...)
	blobs.mu.Unlock()
	if maxSpool != 1 {
		t.Fatalf("expected exactly 1 Drive spool file during blobs.Put, saw max=%d files=%v", maxSpool, seen)
	}
	leftovers, err := os.ReadDir(spoolDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(leftovers) != 0 {
		t.Fatalf("leaked spool files after upload: %d", len(leftovers))
	}

	// 2. >255-byte CJK and emoji filenames (no explicit path field -> uses SanitizeFilename(part.FileName()))
	//    must persist cleanly in Postgres without SQLSTATE 22021.
	for _, tc := range []struct {
		name     string
		filename string
		payload  string
	}{
		{"long cjk", "a" + strings.Repeat("中", 90) + ".txt", "cjk-body"},
		{"long emoji", strings.Repeat("🔥", 70) + ".md", "emoji-body"},
	} {
		rec := upload(tc.filename, []byte(tc.payload), nil)
		if rec.Code != http.StatusCreated {
			t.Fatalf("%s upload failed: %d %s", tc.name, rec.Code, rec.Body)
		}
		var resp protocol.DriveUploadResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
			t.Fatalf("%s decode response: %v", tc.name, err)
		}
		if !utf8.ValidString(resp.Entry.Path) || len(resp.Entry.Path) > 255 {
			t.Fatalf("%s persisted invalid path: %q (len=%d)", tc.name, resp.Entry.Path, len(resp.Entry.Path))
		}
	}
}
