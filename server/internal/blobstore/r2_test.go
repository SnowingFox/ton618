package blobstore_test

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
)

// fakeS3 is a path-style S3 server for one bucket: PUT (with If-None-Match: *), GET, HEAD,
// DELETE and ListObjectsV2 with continuation tokens. Like R2 it rejects requests carrying the
// SDK's default flexible checksums.
type fakeS3 struct {
	t        *testing.T
	bucket   string
	pageSize int

	mu       sync.Mutex
	objects  map[string]fakeObject
	requests []string
}

type fakeObject struct {
	body    []byte
	modTime time.Time
}

func newFakeS3(t *testing.T, bucket string) (*fakeS3, *httptest.Server) {
	f := &fakeS3{t: t, bucket: bucket, pageSize: 2, objects: map[string]fakeObject{}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, srv
}

func (f *fakeS3) put(key, body string, mod time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = fakeObject{body: []byte(body), modTime: mod}
}

func (f *fakeS3) log() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.requests...)
}

func s3Error(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>%s</Message></Error>`, code, code)
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.Header.Get("Authorization"), "AWS4-HMAC-SHA256 ") {
		s3Error(w, http.StatusForbidden, "AccessDenied")
		return
	}
	// R2 rejected the SDK's default CRC32 request checksums.
	if r.Header.Get("X-Amz-Sdk-Checksum-Algorithm") != "" || r.Header.Get("X-Amz-Trailer") != "" ||
		r.Header.Get("X-Amz-Checksum-Crc32") != "" || strings.Contains(r.Header.Get("Content-Encoding"), "aws-chunked") {
		s3Error(w, http.StatusNotImplemented, "NotImplemented")
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/")
	bucket, key, _ := strings.Cut(path, "/")
	if bucket != f.bucket {
		s3Error(w, http.StatusNotFound, "NoSuchBucket")
		return
	}
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+key)
	f.mu.Unlock()

	switch {
	case r.Method == http.MethodGet && key == "" && r.URL.Query().Get("list-type") == "2":
		f.list(w, r)
	case r.Method == http.MethodPut:
		body, err := io.ReadAll(r.Body)
		if err != nil {
			s3Error(w, http.StatusBadRequest, "IncompleteBody")
			return
		}
		if cl := r.Header.Get("Content-Length"); cl == "" || cl != strconv.Itoa(len(body)) {
			s3Error(w, http.StatusLengthRequired, "MissingContentLength")
			return
		}
		f.mu.Lock()
		_, exists := f.objects[key]
		if exists && r.Header.Get("If-None-Match") == "*" {
			f.mu.Unlock()
			s3Error(w, http.StatusPreconditionFailed, "PreconditionFailed")
			return
		}
		f.objects[key] = fakeObject{body: body, modTime: time.Now().UTC()}
		f.mu.Unlock()
		w.Header().Set("ETag", `"etag"`)
		w.WriteHeader(http.StatusOK)
	case r.Method == http.MethodGet || r.Method == http.MethodHead:
		f.mu.Lock()
		obj, ok := f.objects[key]
		f.mu.Unlock()
		if !ok {
			if r.Method == http.MethodHead {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			s3Error(w, http.StatusNotFound, "NoSuchKey")
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(obj.body)))
		w.Header().Set("Last-Modified", obj.modTime.Format(http.TimeFormat))
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodGet {
			_, _ = w.Write(obj.body)
		}
	case r.Method == http.MethodDelete:
		f.mu.Lock()
		delete(f.objects, key)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		s3Error(w, http.StatusMethodNotAllowed, "MethodNotAllowed")
	}
}

type listResult struct {
	XMLName               xml.Name `xml:"ListBucketResult"`
	Name                  string   `xml:"Name"`
	Prefix                string   `xml:"Prefix"`
	KeyCount              int      `xml:"KeyCount"`
	MaxKeys               int      `xml:"MaxKeys"`
	IsTruncated           bool     `xml:"IsTruncated"`
	ContinuationToken     string   `xml:"ContinuationToken,omitempty"`
	NextContinuationToken string   `xml:"NextContinuationToken,omitempty"`
	Contents              []listObject
}

type listObject struct {
	XMLName      xml.Name `xml:"Contents"`
	Key          string   `xml:"Key"`
	LastModified string   `xml:"LastModified"`
	Size         int      `xml:"Size"`
	ETag         string   `xml:"ETag"`
}

func (f *fakeS3) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	prefix, token := q.Get("prefix"), q.Get("continuation-token")
	f.mu.Lock()
	var keys []string
	for k := range f.objects {
		if strings.HasPrefix(k, prefix) && k > token {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	res := listResult{Name: f.bucket, Prefix: prefix, MaxKeys: f.pageSize, ContinuationToken: token}
	if len(keys) > f.pageSize {
		res.IsTruncated = true
		keys = keys[:f.pageSize]
		res.NextContinuationToken = keys[len(keys)-1]
	}
	for _, k := range keys {
		o := f.objects[k]
		res.Contents = append(res.Contents, listObject{Key: k, LastModified: o.modTime.Format(time.RFC3339), Size: len(o.body), ETag: `"etag"`})
	}
	f.mu.Unlock()
	res.KeyCount = len(res.Contents)
	w.Header().Set("Content-Type", "application/xml")
	_ = xml.NewEncoder(w).Encode(res)
}

func newR2(t *testing.T, srv *httptest.Server) *blobstore.R2 {
	t.Helper()
	r2, err := blobstore.NewR2(context.Background(), config.R2Config{
		AccessKeyID: "AKIATEST", SecretAccessKey: "secret", Bucket: "ckpts", Endpoint: srv.URL,
	})
	if err != nil {
		t.Fatal(err)
	}
	return r2
}

func TestR2PutGetExistsDelete(t *testing.T) {
	ctx := context.Background()
	fake, srv := newFakeS3(t, "ckpts")
	r2 := newR2(t, srv)
	if r2.Kind() != "r2" || !strings.Contains(blobstore.Describe(r2), "ckpts") {
		t.Fatalf("kind/describe = %s / %s", r2.Kind(), blobstore.Describe(r2))
	}

	// A seekable body and a plain (unseekable) reader both upload with their length.
	if n, err := r2.Put(ctx, "ckpt/t1/a.tar.zst", strings.NewReader("hello")); err != nil || n != 5 {
		t.Fatalf("put seekable: %d %v", n, err)
	}
	if n, err := r2.Put(ctx, "ckpt/t1/b.tar.zst", io.MultiReader(strings.NewReader("wor"), strings.NewReader("ld"))); err != nil || n != 5 {
		t.Fatalf("put stream: %d %v", n, err)
	}
	rc, err := r2.Get(ctx, "ckpt/t1/b.tar.zst")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(b) != "world" {
		t.Fatalf("get = %q", b)
	}
	if ok, err := r2.Exists(ctx, "ckpt/t1/a.tar.zst"); err != nil || !ok {
		t.Fatalf("exists: %v %v", ok, err)
	}
	if ok, err := r2.Exists(ctx, "ckpt/t1/missing"); err != nil || ok {
		t.Fatalf("exists missing: %v %v", ok, err)
	}
	if _, err := r2.Get(ctx, "ckpt/t1/missing"); !errors.Is(err, blobstore.ErrNotFound) {
		t.Fatalf("get missing: %v", err)
	}
	if err := r2.Delete(ctx, "ckpt/t1/a.tar.zst"); err != nil {
		t.Fatal(err)
	}
	if err := r2.Delete(ctx, "ckpt/t1/a.tar.zst"); err != nil {
		t.Fatalf("delete twice: %v", err)
	}
	if ok, _ := r2.Exists(ctx, "ckpt/t1/a.tar.zst"); ok {
		t.Fatal("deleted object still exists")
	}
	if _, err := r2.Put(ctx, "../escape", strings.NewReader("x")); err == nil {
		t.Fatal("key with .. must be refused")
	}
	if len(fake.log()) == 0 {
		t.Fatal("no requests recorded")
	}
}

func TestR2PutIfAbsent(t *testing.T) {
	ctx := context.Background()
	_, srv := newFakeS3(t, "ckpts")
	r2 := newR2(t, srv)
	var cp blobstore.ConditionalPutter = r2
	if _, err := cp.PutIfAbsent(ctx, "ckpt/t/1.tar.zst", strings.NewReader("first")); err != nil {
		t.Fatal(err)
	}
	if _, err := cp.PutIfAbsent(ctx, "ckpt/t/1.tar.zst", bytes.NewReader([]byte("second"))); !errors.Is(err, blobstore.ErrExists) {
		t.Fatalf("second create: want ErrExists (412), got %v", err)
	}
	rc, err := r2.Get(ctx, "ckpt/t/1.tar.zst")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(b) != "first" {
		t.Fatalf("object overwritten: %q", b)
	}
}

func TestR2ListPaginates(t *testing.T) {
	ctx := context.Background()
	fake, srv := newFakeS3(t, "ckpts")
	r2 := newR2(t, srv)
	old := time.Now().Add(-72 * time.Hour).UTC().Truncate(time.Second)
	for i := 0; i < 5; i++ {
		fake.put(fmt.Sprintf("ckpt/t%d/x.tar.zst", i), strings.Repeat("x", i), old)
	}
	fake.put("blobs/sha256/ab/cd", "blob", old)
	keys, err := r2.List(ctx, "ckpt/")
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 5 || keys[0] != "ckpt/t0/x.tar.zst" || keys[4] != "ckpt/t4/x.tar.zst" {
		t.Fatalf("keys = %v", keys)
	}
	infos, err := r2.ListInfo(ctx, "ckpt/t3")
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || infos[0].Size != 3 || !infos[0].ModTime.Equal(old) {
		t.Fatalf("infos = %+v", infos)
	}
	lists := 0
	for _, r := range fake.log() {
		if r == "GET " {
			lists++
		}
	}
	if lists < 3 {
		t.Fatalf("5 keys at 2 per page need 3 list calls, saw %d", lists)
	}
}

func TestNewR2Validates(t *testing.T) {
	_, err := blobstore.NewR2(context.Background(), config.R2Config{Bucket: "b"})
	if err == nil || !strings.Contains(err.Error(), "TON618_R2_ACCESS_KEY_ID") || !strings.Contains(err.Error(), "TON618_R2_ACCOUNT_ID") {
		t.Fatalf("want missing-field error, got %v", err)
	}
	if _, err := blobstore.NewR2(context.Background(), config.R2Config{AccountID: "acct", AccessKeyID: "a", SecretAccessKey: "s", Bucket: "b"}); err != nil {
		t.Fatalf("valid config: %v", err)
	}
}

func TestOpenSelectsDriver(t *testing.T) {
	ctx := context.Background()
	s, err := blobstore.Open(ctx, config.Config{BlobDir: t.TempDir()})
	if err != nil || s.Kind() != "local" {
		t.Fatalf("default driver: %v %v", s, err)
	}
	s, err = blobstore.Open(ctx, config.Config{BlobDriver: "r2", R2: config.R2Config{AccountID: "acct", AccessKeyID: "a", SecretAccessKey: "s", Bucket: "b"}})
	if err != nil || s.Kind() != "r2" || !strings.Contains(blobstore.Describe(s), "https://acct.r2.cloudflarestorage.com") {
		t.Fatalf("r2 driver: %v %v", s, err)
	}
	if _, err := blobstore.Open(ctx, config.Config{BlobDriver: "r2"}); err == nil {
		t.Fatal("r2 without credentials must fail")
	}
	if _, err := blobstore.Open(ctx, config.Config{BlobDriver: "s4"}); err == nil {
		t.Fatal("unknown driver must fail")
	}
}

func TestLocalFSPutIfAbsentAndListInfo(t *testing.T) {
	ctx := context.Background()
	l, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if n, err := l.PutIfAbsent(ctx, "ckpt/t/1.tar.zst", strings.NewReader("first")); err != nil || n != 5 {
		t.Fatalf("create: %d %v", n, err)
	}
	if _, err := l.PutIfAbsent(ctx, "ckpt/t/1.tar.zst", strings.NewReader("second")); !errors.Is(err, blobstore.ErrExists) {
		t.Fatalf("second create: %v", err)
	}
	rc, err := l.Get(ctx, "ckpt/t/1.tar.zst")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	if string(b) != "first" {
		t.Fatalf("overwritten: %q", b)
	}
	infos, err := l.ListInfo(ctx, "ckpt/")
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) != 1 || infos[0].Key != "ckpt/t/1.tar.zst" || infos[0].Size != 5 || time.Since(infos[0].ModTime) > time.Minute {
		t.Fatalf("infos = %+v", infos)
	}
	// No temp files left behind by the refused write.
	keys, _ := l.List(ctx, "")
	if len(keys) != 1 {
		t.Fatalf("keys = %v", keys)
	}
	if infos, err := l.ListInfo(ctx, "nothing/"); err != nil || len(infos) != 0 {
		t.Fatalf("missing prefix: %v %v", infos, err)
	}
}
