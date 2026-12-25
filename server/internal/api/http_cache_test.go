package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/connectors"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// TON-93: what the browser may keep, per route.

func cacheGet(t *testing.T, h http.Handler, path string, hdr map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// assertNotCached fails when an error response could be stored or carries validators.
func assertNotCached(t *testing.T, what string, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code < 400 {
		t.Fatalf("%s: want an error status, got %d", what, rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("%s: %d error Cache-Control = %q, want no-store", what, rec.Code, cc)
	}
	for _, k := range []string{"ETag", "Last-Modified", "Content-Disposition"} {
		if v := rec.Header().Get(k); v != "" {
			t.Fatalf("%s: %d error kept %s = %q", what, rec.Code, k, v)
		}
	}
}

func assert304(t *testing.T, what string, rec *httptest.ResponseRecorder, wantCC string) {
	t.Helper()
	if rec.Code != http.StatusNotModified {
		t.Fatalf("%s: want 304, got %d (%s)", what, rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Fatalf("%s: 304 with a body of %d bytes", what, rec.Body.Len())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != wantCC {
		t.Fatalf("%s: 304 Cache-Control = %q, want %q", what, cc, wantCC)
	}
	if rec.Header().Get("ETag") == "" {
		t.Fatalf("%s: 304 without ETag", what)
	}
	for _, k := range []string{"Content-Type", "Content-Length", "Content-Disposition"} {
		if v := rec.Header().Get(k); v != "" {
			t.Fatalf("%s: 304 carries %s = %q", what, k, v)
		}
	}
}

func TestRequestNotModified(t *testing.T) {
	mod := time.Date(2026, 12, 14, 10, 0, 0, 500, time.UTC)
	etag := `"abc"`
	cases := []struct {
		name string
		hdr  map[string]string
		want bool
	}{
		{"no validators", nil, false},
		{"exact", map[string]string{"If-None-Match": `"abc"`}, true},
		{"weak compare", map[string]string{"If-None-Match": `W/"abc"`}, true},
		{"list", map[string]string{"If-None-Match": `"x", "abc"`}, true},
		{"star", map[string]string{"If-None-Match": `*`}, true},
		{"mismatch", map[string]string{"If-None-Match": `"zzz"`}, false},
		{"ims equal", map[string]string{"If-Modified-Since": mod.Format(http.TimeFormat)}, true},
		{"ims later", map[string]string{"If-Modified-Since": mod.Add(time.Hour).Format(http.TimeFormat)}, true},
		{"ims earlier", map[string]string{"If-Modified-Since": mod.Add(-time.Hour).Format(http.TimeFormat)}, false},
		// If-None-Match wins over If-Modified-Since (RFC 9110 13.2.2).
		{"inm mismatch beats ims", map[string]string{"If-None-Match": `"zzz"`, "If-Modified-Since": mod.Add(time.Hour).Format(http.TimeFormat)}, false},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		for k, v := range tc.hdr {
			req.Header.Set(k, v)
		}
		if got := requestNotModified(req, etag, mod); got != tc.want {
			t.Errorf("%s: got %v want %v", tc.name, got, tc.want)
		}
	}
	post := httptest.NewRequest(http.MethodPost, "/", nil)
	post.Header.Set("If-None-Match", etag)
	if requestNotModified(post, etag, mod) {
		t.Error("POST must never be answered 304")
	}
}

func TestErrorResponsesAreNeverStored(t *testing.T) {
	rec := httptest.NewRecorder()
	setCacheHeaders(rec, cacheImmutablePrivate, `"abc"`, time.Now())
	rec.Header().Set("Content-Disposition", "attachment")
	writeError(rec, http.StatusNotFound, "not_found", "gone")
	assertNotCached(t, "writeError after cache headers", rec)

	// Unauthenticated API call in jwt mode: 401, never stored.
	cfg := config.Load()
	cfg.AuthMode = "jwt"
	router := NewServer(Dependencies{Config: cfg}).Router()
	assertNotCached(t, "401 attachment", cacheGet(t, router, "/api/attachments/att-x", nil))
	assertNotCached(t, "401 thread image", cacheGet(t, router, "/api/threads/t/image?path=/tmp/a.png", nil))

}

// TON-365: without a rule, Chrome wrote every JSON answer to its disk cache, whole chats included,
// and never used the copy. A handler that names its own rule keeps it.
func TestJSONAnswersStayOffTheDisk(t *testing.T) {
	for name, write := range map[string]func(http.ResponseWriter){
		"writeJSON":    func(w http.ResponseWriter) { writeJSON(w, http.StatusOK, map[string]bool{"ok": true}) },
		"writeRawJSON": func(w http.ResponseWriter) { writeRawJSON(w, http.StatusOK, json.RawMessage(`{"ok":true}`)) },
	} {
		plain := httptest.NewRecorder()
		write(plain)
		if cc := plain.Header().Get("Cache-Control"); cc != cacheNoStore {
			t.Errorf("%s: Cache-Control = %q, want %q", name, cc, cacheNoStore)
		}
		own := httptest.NewRecorder()
		own.Header().Set("Cache-Control", "public, max-age=300")
		write(own)
		if cc := own.Header().Get("Cache-Control"); cc != "public, max-age=300" {
			t.Errorf("%s: the handler's own rule became %q", name, cc)
		}
	}
	router := NewServer(Dependencies{Config: config.Load()}).Router()
	if cc := cacheGet(t, router, "/api/health", nil).Header().Get("Cache-Control"); cc != cacheNoStore {
		t.Errorf("an API route: Cache-Control = %q, want %q", cc, cacheNoStore)
	}
}

// TON-383: Chrome holds a response with Clear-Site-Data until its cache is cleared (3 to 16 s
// measured), so signing out never carries it. A request of its own, which no page waits for, does.
func TestCacheClearingIsItsOwnRequest(t *testing.T) {
	router := NewServer(Dependencies{Config: config.Load()}).Router()
	post := func(path, site string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, nil)
		req.Header.Set("Content-Type", "application/json")
		if site != "" {
			req.Header.Set("Sec-Fetch-Site", site)
		}
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}
	// A page loaded before this change doesn't send the second request: its logout still clears.
	if old := post("/api/auth/logout", "same-origin"); old.Code != http.StatusOK || old.Header().Get("Clear-Site-Data") != `"cache"` {
		t.Fatalf("logout of an older page: %d %v", old.Code, old.Header())
	}
	out := post("/api/auth/logout?cache=separate", "same-origin")
	if out.Code != http.StatusOK || out.Header().Get("Clear-Site-Data") != "" || out.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("logout: %d, Clear-Site-Data %q, Cache-Control %q", out.Code, out.Header().Get("Clear-Site-Data"), out.Header().Get("Cache-Control"))
	}
	clear := post("/api/auth/clear-cache", "same-origin")
	if clear.Code != http.StatusNoContent || clear.Header().Get("Clear-Site-Data") != `"cache"` || clear.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("clear-cache: %d %v", clear.Code, clear.Header())
	}
	// Another site must not be able to empty this origin's cache.
	if rec := post("/api/auth/clear-cache", "cross-site"); rec.Code != http.StatusForbidden || rec.Header().Get("Clear-Site-Data") != "" {
		t.Fatalf("cross-site clear-cache: %d %v", rec.Code, rec.Header())
	}
}

func TestSPAStaticCaching(t *testing.T) {
	dist := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dist, "assets"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"index.html":           "<!doctype html><title>app</title>",
		"favicon.svg":          "<svg/>",
		"assets/index-AbC1.js": "console.log(1)",
	} {
		if err := os.WriteFile(filepath.Join(dist, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h := spaHandler(dist)
	for _, tc := range []struct{ path, want string }{
		{"/assets/index-AbC1.js", "public, max-age=31536000, immutable"},
		{"/favicon.svg", "no-cache"},
		{"/", "no-cache"},
		{"/threads/123", "no-cache"},
	} {
		rec := cacheGet(t, h, tc.path, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d", tc.path, rec.Code)
		}
		if cc := rec.Header().Get("Cache-Control"); cc != tc.want {
			t.Fatalf("%s: Cache-Control = %q, want %q", tc.path, cc, tc.want)
		}
	}
	// index.html revalidates by Last-Modified.
	first := cacheGet(t, h, "/new", nil)
	if lm := first.Header().Get("Last-Modified"); lm == "" {
		t.Fatal("index without Last-Modified")
	} else if rec := cacheGet(t, h, "/new", map[string]string{"If-Modified-Since": lm}); rec.Code != http.StatusNotModified {
		t.Fatalf("index revalidation: %d", rec.Code)
	}
	assertNotCached(t, "spa /api 404", cacheGet(t, h, "/api/nope", nil))
}

func TestUploadedAttachmentCaching(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	router := NewServer(Dependencies{Config: config.Load(), DB: store, BlobStore: blobs}).Router()

	thr, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Cache"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thr.ID) })

	put := func(name, mimeType string, data []byte, threadID string) protocol.UploadedAttachment {
		t.Helper()
		id := "att-cache-" + randomHex(6)
		key := "attachments/" + db.DefaultWorkspaceID + "/" + id
		if _, err := blobs.Put(ctx, key, bytes.NewReader(data)); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		row, err := store.CreateUploadedAttachment(ctx, protocol.UploadedAttachment{
			ID: id, WorkspaceID: db.DefaultWorkspaceID, UserID: db.DefaultUserID, BlobKey: key,
			Filename: name, MimeType: mimeType, SizeBytes: int64(len(data)), SHA256: hex.EncodeToString(sum[:]),
		})
		if err != nil {
			t.Fatal(err)
		}
		if threadID != "" {
			if err := store.MarkUploadedAttachmentAttached(ctx, id, threadID); err != nil {
				t.Fatal(err)
			}
		}
		t.Cleanup(func() { _ = store.DeleteUploadedAttachment(context.Background(), id) })
		return row
	}

	png := []byte("\x89PNG\r\n\x1a\nimmutable-bytes")
	img := put("shot.png", "image/png", png, thr.ID)
	pdf := put("report.pdf", "application/pdf", []byte("%PDF-1.4 hello"), "")
	pngSum := sha256.Sum256(png)
	wantETag := `"` + hex.EncodeToString(pngSum[:]) + `"`

	for _, path := range []string{"/api/attachments/" + img.ID, "/api/threads/" + thr.ID + "/attachments/" + img.ID} {
		rec := cacheGet(t, router, path, nil)
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), png) {
			t.Fatalf("%s: %d len=%d", path, rec.Code, rec.Body.Len())
		}
		if cc := rec.Header().Get("Cache-Control"); cc != "private, max-age=31536000, immutable" {
			t.Fatalf("%s: Cache-Control = %q", path, cc)
		}
		if et := rec.Header().Get("ETag"); et != wantETag {
			t.Fatalf("%s: ETag = %q, want %q", path, et, wantETag)
		}
		if rec.Header().Get("Last-Modified") == "" || rec.Header().Get("Content-Type") != "image/png" || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("%s: headers %v", path, rec.Header())
		}
		if rec.Header().Get("Content-Disposition") != "" {
			t.Fatalf("%s: inline image got Content-Disposition", path)
		}

		// Forced reload: the ETag (and a weak copy of it) gets an empty 304.
		assert304(t, path, cacheGet(t, router, path, map[string]string{"If-None-Match": wantETag}), cacheImmutablePrivate)
		assert304(t, path+" weak", cacheGet(t, router, path, map[string]string{"If-None-Match": "W/" + wantETag}), cacheImmutablePrivate)
		assert304(t, path+" ims", cacheGet(t, router, path, map[string]string{"If-Modified-Since": rec.Header().Get("Last-Modified")}), cacheImmutablePrivate)
		if r := cacheGet(t, router, path, map[string]string{"If-None-Match": `"other"`}); r.Code != http.StatusOK {
			t.Fatalf("%s: mismatched ETag got %d", path, r.Code)
		}
	}

	// Range (resuming a download) works through ServeContent.
	rng := cacheGet(t, router, "/api/attachments/"+img.ID, map[string]string{"Range": "bytes=0-3"})
	if rng.Code != http.StatusPartialContent || rng.Body.String() != string(png[:4]) {
		t.Fatalf("range: %d %q", rng.Code, rng.Body.String())
	}
	assertNotCached(t, "416 range", cacheGet(t, router, "/api/attachments/"+img.ID, map[string]string{"Range": "bytes=999-"}))

	// Non-images keep the TON-85 download headers, and the same caching.
	rec := cacheGet(t, router, "/api/attachments/"+pdf.ID, nil)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/octet-stream" ||
		rec.Header().Get("Content-Security-Policy") != "sandbox" || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("pdf headers: %d %v", rec.Code, rec.Header())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != cacheImmutablePrivate {
		t.Fatalf("pdf Cache-Control = %q", cc)
	}

	// The 304 is answered before the blob is read: it holds even after the blob is gone.
	if err := blobs.Delete(ctx, img.BlobKey); err != nil {
		t.Fatal(err)
	}
	assert304(t, "304 without blob read", cacheGet(t, router, "/api/attachments/"+img.ID, map[string]string{"If-None-Match": wantETag}), cacheImmutablePrivate)
	assertNotCached(t, "missing blob", cacheGet(t, router, "/api/attachments/"+img.ID, nil))
	assertNotCached(t, "unknown attachment", cacheGet(t, router, "/api/attachments/att-nope-"+randomHex(4), nil))
	assertNotCached(t, "unknown thread attachment", cacheGet(t, router, "/api/threads/"+thr.ID+"/attachments/att-nope", nil))
}

func TestLegacyInlineThreadAttachmentCaching(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	router := NewServer(Dependencies{Config: config.Load(), DB: store}).Router()

	png := []byte("\x89PNG\r\n\x1a\nlegacy")
	thr, err := store.CreateThread(ctx, protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Legacy"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thr.ID) })
	if _, err := store.CreateTurn(ctx, protocol.TurnRecord{
		ThreadID: thr.ID, UserMessage: "look", Harness: protocol.HarnessClaudeCode, Status: protocol.TurnStatusCompleted,
		Attachments: []protocol.TurnAttachment{{ID: "att-legacy", Kind: "image", MimeType: "image/png", DataURL: "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)}},
	}); err != nil {
		t.Fatal(err)
	}

	path := "/api/threads/" + thr.ID + "/attachments/att-legacy"
	rec := cacheGet(t, router, path, nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), png) {
		t.Fatalf("legacy: %d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != cacheImmutablePrivate {
		t.Fatalf("legacy Cache-Control = %q", cc)
	}
	sum := sha256.Sum256(png)
	if et := rec.Header().Get("ETag"); et != `"`+hex.EncodeToString(sum[:])+`"` {
		t.Fatalf("legacy ETag = %q", et)
	}
	assert304(t, "legacy", cacheGet(t, router, path, map[string]string{"If-None-Match": rec.Header().Get("ETag")}), cacheImmutablePrivate)
}

func TestThreadImageNegotiatedCaching(t *testing.T) {
	store := openAPITestDB(t)
	hub := node.NewNodeHub(db.DefaultWorkspaceID, nil)
	hub.RegisterEmbedded(node.NewEmbeddedLocalNode(db.DefaultLocalNodeID, db.DefaultWorkspaceID, "", ""))
	router := NewServer(Dependencies{Config: config.Load(), DB: store, NodeHub: hub}).Router()

	dir := t.TempDir()
	file := filepath.Join(dir, "shot.png")
	v1 := []byte("\x89PNG\r\n\x1a\nversion-one")
	if err := os.WriteFile(file, v1, 0o600); err != nil {
		t.Fatal(err)
	}
	thr, err := store.CreateThread(context.Background(), protocol.Thread{WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: dir})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), thr.ID) })
	path := "/api/threads/" + thr.ID + "/image?" + url.Values{"path": {"shot.png"}}.Encode()

	rec := cacheGet(t, router, path, nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), v1) {
		t.Fatalf("image: %d", rec.Code)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "private, no-cache" {
		t.Fatalf("image Cache-Control = %q", cc)
	}
	sum := sha256.Sum256(v1)
	etag := `"` + hex.EncodeToString(sum[:]) + `"`
	if got := rec.Header().Get("ETag"); got != etag {
		t.Fatalf("image ETag = %q, want full sha256 %q", got, etag)
	}
	if rec.Header().Get("Last-Modified") == "" || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "sandbox") || rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("image headers: %v", rec.Header())
	}

	// Unchanged file: 304, decided on the device (no image bytes in the reply).
	assert304(t, "image etag", cacheGet(t, router, path, map[string]string{"If-None-Match": etag}), cacheRevalidatePrivate)
	assert304(t, "image ims", cacheGet(t, router, path, map[string]string{"If-Modified-Since": rec.Header().Get("Last-Modified")}), cacheRevalidatePrivate)
	// A tag that is not a sha256 never reaches the device shell and just misses.
	if r := cacheGet(t, router, path, map[string]string{"If-None-Match": `"$(touch /tmp/x)"`}); r.Code != http.StatusOK {
		t.Fatalf("garbage etag: %d", r.Code)
	}

	// The agent rewrites the file under the same path: the old ETag now gets the new bytes.
	v2 := []byte("\x89PNG\r\n\x1a\nversion-two-longer")
	if err := os.WriteFile(file, v2, 0o600); err != nil {
		t.Fatal(err)
	}
	rec = cacheGet(t, router, path, map[string]string{"If-None-Match": etag})
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), v2) || rec.Header().Get("ETag") == etag {
		t.Fatalf("changed image: %d etag=%s body=%q", rec.Code, rec.Header().Get("ETag"), rec.Body.String())
	}

	assertNotCached(t, "missing image", cacheGet(t, router, "/api/threads/"+thr.ID+"/image?path=nope.png", nil))
	assertNotCached(t, "bad path", cacheGet(t, router, "/api/threads/"+thr.ID+"/image?path=/etc/passwd", nil))
}

// countingLark counts downloads so the test can prove a 304 never calls Lark.
type countingLark struct {
	apiFakeLark
	downloads atomic.Int32
	res       connectors.LarkResource
}

func (f *countingLark) Resource(context.Context, string, string, string) (connectors.LarkResource, error) {
	f.downloads.Add(1)
	return f.res, nil
}

func TestConversationFileCaching(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	lark := &countingLark{res: connectors.LarkResource{Data: []byte("<html>hi</html>"), FileName: "page.html", MimeType: "text/html"}}
	mgr := connectors.NewManager(connectors.Deps{
		Store:      store,
		Sender:     nopSender{},
		Logger:     log.New(io.Discard, "", 0),
		NewLarkAPI: func(protocol.LarkConnectorConfig) connectors.LarkAPI { return lark },
		NewLarkStream: func(protocol.LarkConnectorConfig, func(context.Context, *larkim.P2MessageReceiveV1) error, connectors.LarkStreamHooks) connectors.LarkStream {
			return blockingStream{}
		},
	})
	t.Cleanup(func() {
		c, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		mgr.Close(c)
	})
	router := NewServer(Dependencies{Config: config.Load(), DB: store, Connectors: mgr}).Router()

	bot, err := store.CreateThread(ctx, protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Title: "Cache Bot",
		Harness: protocol.HarnessClaudeCode, IsCaptain: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteThread(context.Background(), bot.ID) })
	conn, err := store.CreateConnector(ctx, protocol.Connector{
		WorkspaceID: db.DefaultWorkspaceID, Kind: protocol.ConnectorKindLark, Name: "Lark", BotID: bot.ID,
		Lark: &protocol.LarkConnectorConfig{AppID: "cli_cache_" + randomHex(4), AppSecret: "s"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteConnector(context.Background(), conn.ID) })
	conv, err := store.UpsertExternalConversation(ctx, protocol.ExternalConversation{
		ConnectorID: conn.ID, ExternalKey: "lark:oc_cache_" + randomHex(4), ThreadID: bot.ID,
		Meta: protocol.ExternalConversationMeta{ChatID: "oc_cache", ChatType: "p2p", ReplyToMessageID: "om_1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Files download only for messages logged in the conversation (TON-133 L8).
	_, _ = store.AddConversationMessage(ctx, protocol.ConversationMessage{ConversationID: conv.ID, Direction: "in", ExternalID: "lark:om_1"})

	path := "/api/connectors/conversations/" + conv.ID + "/files/file_v3_abc?messageId=om_1"
	rec := cacheGet(t, router, path, nil)
	if rec.Code != http.StatusOK || rec.Body.String() != "<html>hi</html>" {
		t.Fatalf("file: %d %s", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != cacheImmutablePrivate {
		t.Fatalf("file Cache-Control = %q", cc)
	}
	etag := rec.Header().Get("ETag")
	if etag == "" || rec.Header().Get("Content-Security-Policy") != "sandbox" || rec.Header().Get("X-Content-Type-Options") != "nosniff" ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Fatalf("file headers: %v", rec.Header())
	}
	before := lark.downloads.Load()
	assert304(t, "conversation file", cacheGet(t, router, path, map[string]string{"If-None-Match": etag}), cacheImmutablePrivate)
	if lark.downloads.Load() != before {
		t.Fatal("a 304 must not download the file from Lark again")
	}
	assertNotCached(t, "unknown conversation", cacheGet(t, router, "/api/connectors/conversations/nope/files/file_v3_abc", nil))
}

// The device itself answers "not modified": no image bytes leave it on a revalidation.
func TestReadTargetImageDecidesOnDevice(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "a.png")
	data := []byte("\x89PNG\r\n\x1a\ndevice-side")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	tgt := target.NewLocalTarget(dir, t.TempDir(), nil)
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	expr := threadImagePathExpr(dir, "a.png")

	img, status, _, msg := readTargetImage(context.Background(), tgt, expr, imageConditions{digests: []string{"00" + digest[2:], digest}})
	if status != http.StatusOK || !img.notModified || img.data != nil || img.digest != digest || img.modtime.IsZero() {
		t.Fatalf("match: status=%d msg=%s img=%+v", status, msg, img)
	}
	img, status, _, _ = readTargetImage(context.Background(), tgt, expr, imageConditions{since: time.Now().Add(time.Hour)})
	if status != http.StatusOK || !img.notModified {
		t.Fatalf("if-modified-since: status=%d img=%+v", status, img)
	}
	img, status, _, _ = readTargetImage(context.Background(), tgt, expr, imageConditions{})
	if status != http.StatusOK || img.notModified || !bytes.Equal(img.data, data) || img.digest != digest {
		t.Fatalf("unconditional: status=%d notModified=%v len=%d", status, img.notModified, len(img.data))
	}
}
