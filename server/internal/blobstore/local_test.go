package blobstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestLocalFSFullInterface(t *testing.T) {
	ctx := context.Background()
	store, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	if store.Kind() != DriverLocal {
		t.Fatalf("Kind() = %q, want %q", store.Kind(), DriverLocal)
	}
	info := store.Info()
	if info.Driver != DriverLocal || info.Provider != DriverLocal || info.Presignable || info.Root == "" {
		t.Fatalf("unexpected Info: %+v", info)
	}
	health := store.Health(ctx)
	if !health.OK || health.Error != "" {
		t.Fatalf("Health failed: %+v", health)
	}

	// Invalid keys rejected.
	for _, bad := range []string{"", "/", "../escape", "a/../b", "a\\b", "a\x00b", "trailing/"} {
		if _, err := store.Put(ctx, bad, strings.NewReader("x")); !errors.Is(err, ErrInvalidKey) {
			t.Fatalf("Put(%q) err = %v, want ErrInvalidKey", bad, err)
		}
	}

	// Put / Get / Head / Exists.
	payload := []byte("0123456789abcdefghij")
	n, err := store.Put(ctx, "docs/hello.txt", bytes.NewReader(payload), WithContentType("text/plain"))
	if err != nil || n != int64(len(payload)) {
		t.Fatalf("Put: n=%d err=%v", n, err)
	}
	if ok, err := store.Exists(ctx, "docs/hello.txt"); err != nil || !ok {
		t.Fatalf("Exists = %v, %v", ok, err)
	}
	meta, err := store.Head(ctx, "docs/hello.txt")
	if err != nil {
		t.Fatalf("Head: %v", err)
	}
	if meta.Size != int64(len(payload)) || meta.Key != "docs/hello.txt" || meta.LastModified.IsZero() {
		t.Fatalf("unexpected Head meta: %+v", meta)
	}

	rc, err := store.Get(ctx, "docs/hello.txt")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	// LocalFS returns a ReadSeeker so http.ServeContent can seek.
	if _, ok := rc.(io.ReadSeeker); !ok {
		t.Fatalf("LocalFS Get should return io.ReadSeeker")
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, payload) {
		t.Fatalf("Get mismatch: %q", got)
	}

	// GetRange: prefix, middle, open-ended, suffix, clamped end, invalid.
	cases := []struct {
		name      string
		rng       ByteRange
		wantBody  string
		wantCR    string
		wantErr   error
	}{
		{"prefix", ByteRange{0, 4}, "01234", "bytes 0-4/20", nil},
		{"middle", ByteRange{10, 14}, "abcde", "bytes 10-14/20", nil},
		{"open-end", ByteRange{15, -1}, "fghij", "bytes 15-19/20", nil},
		{"suffix", ByteRange{-5, -1}, "fghij", "bytes 15-19/20", nil},
		{"clamped", ByteRange{16, 999}, "ghij", "bytes 16-19/20", nil},
		{"oob", ByteRange{20, 25}, "", "", ErrInvalidRange},
		{"inverted", ByteRange{10, 5}, "", "", ErrInvalidRange},
	}
	for _, tc := range cases {
		ro, err := store.GetRange(ctx, "docs/hello.txt", tc.rng)
		if tc.wantErr != nil {
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("GetRange(%s): err=%v want %v", tc.name, err, tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Fatalf("GetRange(%s): %v", tc.name, err)
		}
		b, _ := io.ReadAll(ro.Body)
		_ = ro.Body.Close()
		if string(b) != tc.wantBody || ro.ContentRange != tc.wantCR || ro.Length != int64(len(tc.wantBody)) {
			t.Fatalf("GetRange(%s): body=%q cr=%q len=%d", tc.name, b, ro.ContentRange, ro.Length)
		}
	}

	// PresignGet unsupported on LocalFS.
	if _, err := store.PresignGet(ctx, "docs/hello.txt", PresignOptions{}); !errors.Is(err, ErrPresignUnsupported) {
		t.Fatalf("PresignGet err = %v, want ErrPresignUnsupported", err)
	}

	// Content-addressed PutContentAddressed + dedupe + size limit + immutable Head metadata.
	data := []byte("shared immutable artifact bytes")
	sum := sha256.Sum256(data)
	wantHash := hex.EncodeToString(sum[:])

	res1, err := PutContentAddressed(ctx, store, "drive/ws-1", bytes.NewReader(data), 1024)
	if err != nil {
		t.Fatalf("PutContentAddressed 1: %v", err)
	}
	if res1.Deduplicated || res1.SHA256 != wantHash || res1.Size != int64(len(data)) {
		t.Fatalf("unexpected PutResult 1: %+v", res1)
	}
	if !IsContentAddressedKey(res1.Key) {
		t.Fatalf("key %q should be content-addressed", res1.Key)
	}
	res2, err := PutContentAddressed(ctx, store, "drive/ws-1", bytes.NewReader(data), 1024)
	if err != nil || !res2.Deduplicated || res2.Key != res1.Key {
		t.Fatalf("PutContentAddressed 2 dedupe failed: %+v err=%v", res2, err)
	}
	caMeta, err := store.Head(ctx, res1.Key)
	if err != nil {
		t.Fatalf("Head content-addressed: %v", err)
	}
	if caMeta.CacheControl != ImmutableCacheControl || caMeta.ETag != `"`+wantHash+`"` {
		t.Fatalf("unexpected content-addressed Head: %+v", caMeta)
	}

	if _, err := PutContentAddressed(ctx, store, "drive/ws-1", bytes.NewReader(data), 4); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("maxBytes exceeded: err=%v want ErrTooLarge", err)
	}

	// List prefix matching (directory prefix & partial prefix).
	_, _ = store.Put(ctx, "docs/hello-2.txt", strings.NewReader("2"))
	_, _ = store.Put(ctx, "other/x.txt", strings.NewReader("x"))
	listAll, err := store.List(ctx, "")
	if err != nil || len(listAll) != 4 {
		t.Fatalf("List('') = %v err=%v", listAll, err)
	}
	listDocs, err := store.List(ctx, "docs/hello")
	if err != nil || len(listDocs) != 2 {
		t.Fatalf("List('docs/hello') = %v err=%v", listDocs, err)
	}

	// Delete + idempotent delete + ErrNotFound.
	if err := store.Delete(ctx, "docs/hello.txt"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := store.Delete(ctx, "docs/hello.txt"); err != nil {
		t.Fatalf("idempotent Delete: %v", err)
	}
	if _, err := store.Get(ctx, "docs/hello.txt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after delete: %v", err)
	}
	if _, err := store.Head(ctx, "docs/hello.txt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Head after delete: %v", err)
	}
}

func TestParseHTTPRange(t *testing.T) {
	valid := []struct {
		hdr  string
		want ByteRange
	}{
		{"bytes=0-9", ByteRange{0, 9}},
		{"bytes=100-", ByteRange{100, -1}},
		{"bytes=-50", ByteRange{-50, -1}},
		{"BYTES=0-0", ByteRange{0, 0}},
	}
	for _, tc := range valid {
		got, ok := ParseHTTPRange(tc.hdr)
		if !ok || got != tc.want {
			t.Fatalf("ParseHTTPRange(%q) = %+v, %v; want %+v", tc.hdr, got, ok, tc.want)
		}
	}
	for _, bad := range []string{"", "items=0-5", "bytes=", "bytes=-", "bytes=10-5", "bytes=0-1, 2-3", "bytes=-0", "bytes=abc-def"} {
		if got, ok := ParseHTTPRange(bad); ok {
			t.Fatalf("ParseHTTPRange(%q) unexpectedly succeeded: %+v", bad, got)
		}
	}
}
