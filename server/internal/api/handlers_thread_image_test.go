package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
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
