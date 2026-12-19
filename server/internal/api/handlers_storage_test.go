package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/kv"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// miniS3Mock is a lightweight S3 HTTP server for API-level attachment & health integration tests.
type miniS3Mock struct {
	mu           sync.Mutex
	bucket       string
	objects      map[string]miniS3Object
	putCount     int
	getCount     int
	headBucketOK bool
}

type miniS3Object struct {
	data         []byte
	contentType  string
	cacheControl string
}

func newMiniS3Mock(bucket string) *miniS3Mock {
	return &miniS3Mock{
		bucket:       bucket,
		objects:      map[string]miniS3Object{},
		headBucketOK: true,
	}
}

func (m *miniS3Mock) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/")
	bkt, key, _ := strings.Cut(p, "/")
	if bkt != m.bucket {
		w.WriteHeader(http.StatusNotFound)
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if key == "" {
		if r.Method == http.MethodHead {
			if m.headBucketOK {
				w.WriteHeader(http.StatusOK)
			} else {
				w.WriteHeader(http.StatusServiceUnavailable)
			}
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`<ListBucketResult><IsTruncated>false</IsTruncated></ListBucketResult>`))
		return
	}

	switch r.Method {
	case http.MethodPut:
		body, _ := io.ReadAll(r.Body)
		m.objects[key] = miniS3Object{
			data:         body,
			contentType:  r.Header.Get("Content-Type"),
			cacheControl: r.Header.Get("Cache-Control"),
		}
		m.putCount++
		w.Header().Set("ETag", `"mock-etag"`)
		w.WriteHeader(http.StatusOK)
	case http.MethodHead:
		obj, ok := m.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", obj.contentType)
		w.Header().Set("Cache-Control", obj.cacheControl)
		w.Header().Set("Content-Length", strconv.Itoa(len(obj.data)))
		w.WriteHeader(http.StatusOK)
	case http.MethodGet:
		obj, ok := m.objects[key]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		m.getCount++
		ct := obj.contentType
		if ov := r.URL.Query().Get("response-content-type"); ov != "" {
			ct = ov
		}
		w.Header().Set("Content-Type", ct)
		if cd := r.URL.Query().Get("response-content-disposition"); cd != "" {
			w.Header().Set("Content-Disposition", cd)
		}
		if rngHdr := r.Header.Get("Range"); rngHdr != "" {
			rng, ok := blobstore.ParseHTTPRange(rngHdr)
			if !ok {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			start, end, err := blobstore.ResolveRange(rng, int64(len(obj.data)))
			if err != nil {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			slice := obj.data[start : end+1]
			w.Header().Set("Content-Range", fmt.Sprintf("bytes %d-%d/%d", start, end, len(obj.data)))
			w.Header().Set("Content-Length", strconv.Itoa(len(slice)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(slice)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(obj.data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(obj.data)
	case http.MethodDelete:
		delete(m.objects, key)
		w.WriteHeader(http.StatusNoContent)
	}
}

func TestAttachmentsContentAddressedDedupeAndRefCount(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	router := NewServer(Dependencies{Config: config.Load(), DB: store, BlobStore: blobs}).Router()

	upload := func(name string, content []byte) uploadAttachmentResponse {
		t.Helper()
		b, ct := buildMultipartUpload(t, name, "text/plain", content, map[string]string{"kind": "file"})
		req := httptest.NewRequest(http.MethodPost, "/api/attachments/upload", b)
		req.Header.Set("Content-Type", ct)
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("upload %s: status=%d body=%s", name, rec.Code, rec.Body.String())
		}
		var out uploadAttachmentResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteUploadedAttachment(context.Background(), out.BlobID) })
		return out
	}

	payload := []byte("deduplicated-payload-content-v1")
	first := upload("copy-1.txt", payload)
	second := upload("copy-2.txt", payload)

	row1, err := store.GetUploadedAttachment(ctx, first.BlobID)
	if err != nil {
		t.Fatal(err)
	}
	row2, err := store.GetUploadedAttachment(ctx, second.BlobID)
	if err != nil {
		t.Fatal(err)
	}
	if row1.BlobKey != row2.BlobKey {
		t.Fatalf("expected identical content-addressed BlobKey, got %q vs %q", row1.BlobKey, row2.BlobKey)
	}
	if !blobstore.IsContentAddressedKey(row1.BlobKey) {
		t.Fatalf("expected content-addressed key, got %q", row1.BlobKey)
	}

	// Deleting first draft MUST NOT delete shared blob while second still references it.
	del1 := httptest.NewRequest(http.MethodDelete, "/api/attachments/"+first.BlobID, nil)
	del1.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, del1)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete 1: %d %s", rec.Code, rec.Body.String())
	}
	if ok, _ := blobs.Exists(ctx, row1.BlobKey); !ok {
		t.Fatalf("shared blob %s was deleted while second attachment still referenced it", row1.BlobKey)
	}

	// Second attachment still serves intact bytes.
	get2 := httptest.NewRequest(http.MethodGet, "/api/attachments/"+second.BlobID, nil)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, get2)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), payload) {
		t.Fatalf("GET second after deleting first: %d %q", rec.Code, rec.Body.String())
	}

	// Deleting the final draft removes the blob cleanly.
	del2 := httptest.NewRequest(http.MethodDelete, "/api/attachments/"+second.BlobID, nil)
	del2.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, del2)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("delete 2: %d", rec.Code)
	}
	if ok, _ := blobs.Exists(ctx, row1.BlobKey); ok {
		t.Fatalf("expected unreferenced blob %s to be deleted after last draft removal", row1.BlobKey)
	}
}

func TestAttachmentsBackedByS3RangeHeadDedupeAndPresign(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	mock := newMiniS3Mock("ton618-att-s3")
	ts := httptest.NewServer(mock)
	defer ts.Close()

	s3Store, err := blobstore.NewS3Store(blobstore.S3Config{
		Endpoint:        ts.URL,
		Region:          "auto",
		Bucket:          "ton618-att-s3",
		KeyPrefix:       "blobs",
		AccessKeyID:     "AK-TEST",
		SecretAccessKey: "SK-TEST",
		ForcePathStyle:  true,
		HTTPClient:      ts.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	cfg := config.Load()
	cfg.Storage.PresignTTL = 2 * time.Minute
	cfg.Storage.PresignRedirect = true
	router := NewServer(Dependencies{Config: cfg, DB: store, BlobStore: s3Store}).Router()

	upload := func(name, mimeType string, content []byte, kind string) uploadAttachmentResponse {
		t.Helper()
		b, ct := buildMultipartUpload(t, name, mimeType, content, map[string]string{"kind": kind})
		req := httptest.NewRequest(http.MethodPost, "/api/attachments/upload", b)
		req.Header.Set("Content-Type", ct)
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("upload %s: %d %s", name, rec.Code, rec.Body.String())
		}
		var out uploadAttachmentResponse
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		t.Cleanup(func() { _ = store.DeleteUploadedAttachment(context.Background(), out.BlobID) })
		return out
	}

	pngBytes := []byte("\x89PNG\r\n\x1a\n0123456789abcdef")
	up1 := upload("shot.png", "image/png", pngBytes, "image")
	up2 := upload("shot-dup.png", "image/png", pngBytes, "image")
	if mock.putCount != 1 {
		t.Fatalf("expected S3 dedupe to perform 1 PUT for 2 identical uploads, got %d", mock.putCount)
	}
	row1, _ := store.GetUploadedAttachment(ctx, up1.BlobID)
	storedObj := mock.objects["blobs/"+row1.BlobKey]
	if storedObj.cacheControl != blobstore.ImmutableCacheControl || storedObj.contentType != "image/png" {
		t.Fatalf("unexpected S3 object headers: ct=%q cc=%q", storedObj.contentType, storedObj.cacheControl)
	}

	// Inline PNG stays streamed (CSP-safe 'self') even when PresignRedirect=true!
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/attachments/"+up1.BlobID, nil))
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pngBytes) {
		t.Fatalf("GET S3 png: %d len=%d", rec.Code, rec.Body.Len())
	}
	etag := rec.Header().Get("ETag")

	// 304 Not Modified skips S3 GET completely!
	getsBefore := mock.getCount
	req304 := httptest.NewRequest(http.MethodGet, "/api/attachments/"+up2.BlobID, nil)
	req304.Header.Set("If-None-Match", etag)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req304)
	if rec.Code != http.StatusNotModified || mock.getCount != getsBefore {
		t.Fatalf("expected 304 with 0 S3 GETs, got code=%d gets %d->%d", rec.Code, getsBefore, mock.getCount)
	}

	// HEAD request returns Content-Length with empty body.
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodHead, "/api/attachments/"+up1.BlobID, nil))
	if rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != strconv.Itoa(len(pngBytes)) {
		t.Fatalf("HEAD S3: code=%d body=%d cl=%q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"))
	}

	// Range GET on S3 returns 206 Partial Content; out-of-bounds returns 416 no-store.
	reqRange := httptest.NewRequest(http.MethodGet, "/api/attachments/"+up1.BlobID, nil)
	reqRange.Header.Set("Range", "bytes=8-13")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, reqRange)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "012345" || rec.Header().Get("Content-Range") != "bytes 8-13/24" {
		t.Fatalf("Range S3: code=%d body=%q cr=%q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Range"))
	}

	reqBadRange := httptest.NewRequest(http.MethodGet, "/api/attachments/"+up1.BlobID, nil)
	reqBadRange.Header.Set("Range", "bytes=999-")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, reqBadRange)
	if rec.Code != http.StatusRequestedRangeNotSatisfiable || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Bad range S3: code=%d cc=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}

	// Non-image PDF with PresignRedirect=true redirects 302 with no-store to a valid presigned URL!
	pdfBytes := []byte("%PDF-1.4 presigned download")
	pdf := upload("report.pdf", "application/pdf", pdfBytes, "file")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/attachments/"+pdf.BlobID, nil))
	if rec.Code != http.StatusFound || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Presign redirect PDF: code=%d cc=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	loc := rec.Header().Get("Location")
	if !strings.Contains(loc, "X-Amz-Signature=") || !strings.Contains(loc, "response-content-disposition=") {
		t.Fatalf("unexpected presigned redirect Location: %q", loc)
	}
	presignResp, err := ts.Client().Get(loc)
	if err != nil {
		t.Fatalf("GET presigned Location: %v", err)
	}
	gotPDF, _ := io.ReadAll(presignResp.Body)
	_ = presignResp.Body.Close()
	if presignResp.StatusCode != http.StatusOK || !bytes.Equal(gotPDF, pdfBytes) {
		t.Fatalf("presigned target fetch failed: status=%d body=%q", presignResp.StatusCode, gotPDF)
	}
}

func TestStorageHealthAndAdminStorageEndpoint(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()
	mock := newMiniS3Mock("secret-bucket-name")
	ts := httptest.NewServer(mock)
	defer ts.Close()

	s3Store, err := blobstore.NewS3Store(blobstore.S3Config{
		Endpoint:        ts.URL,
		Region:          "auto",
		Bucket:          "secret-bucket-name",
		KeyPrefix:       "tenanted",
		AccessKeyID:     "AK-TOPSECRET",
		SecretAccessKey: "SK-TOPSECRET",
		ForcePathStyle:  true,
		HTTPClient:      ts.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Provision a non-admin member in jwt mode to test /api/admin/storage RBAC.
	owner, ws, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: "st-owner-" + randomHex(4) + "@example.com", Name: "Owner", EmailVerified: true, Provider: "email", ProviderUserID: "st-owner-" + randomHex(4),
	})
	if err != nil {
		t.Fatal(err)
	}
	member, memberWS, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: "st-member-" + randomHex(4) + "@example.com", Name: "Member", EmailVerified: true, Provider: "email", ProviderUserID: "st-member-" + randomHex(4),
	})
	if err != nil {
		t.Fatal(err)
	}
	teamWS, err := store.CreateWorkspaceWithOwner(ctx, protocol.Workspace{
		Name: "Storage Team", Slug: db.MakeWorkspaceSlug("storage-team"), Kind: "team",
	}, owner.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddWorkspaceMember(ctx, teamWS.ID, member.ID, "member"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{ws.ID, memberWS.ID, teamWS.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{owner.ID, member.ID})
	})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	authSvc := auth.NewService(store, kv.NewMemory(), cfg, auth.Options{})
	authSvc.SetSessionStore(store)
	router := NewServer(Dependencies{Config: cfg, DB: store, BlobStore: s3Store, Auth: authSvc}).Router()

	// 1. Public /api/health reports storage ok without leaking bucket/secrets/endpoint.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/api/health: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, secret := range []string{"secret-bucket-name", "AK-TOPSECRET", "SK-TOPSECRET", ts.URL} {
		if strings.Contains(body, secret) {
			t.Fatalf("/api/health leaked %q: %s", secret, body)
		}
	}
	var healthResp struct {
		OK      bool   `json:"ok"`
		Status  string `json:"status"`
		Storage struct {
			OK          bool   `json:"ok"`
			Driver      string `json:"driver"`
			Provider    string `json:"provider"`
			Presignable bool   `json:"presignable"`
		} `json:"storage"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &healthResp); err != nil {
		t.Fatal(err)
	}
	if !healthResp.OK || !healthResp.Storage.OK || healthResp.Storage.Driver != "s3" || !healthResp.Storage.Presignable {
		t.Fatalf("unexpected /api/health payload: %+v", healthResp)
	}

	// 2. When backend degrades, /api/health?fresh=1 reports degraded.
	mock.mu.Lock()
	mock.headBucketOK = false
	mock.mu.Unlock()
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health?fresh=1", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &healthResp)
	if healthResp.OK || healthResp.Status != "degraded" || healthResp.Storage.OK {
		t.Fatalf("expected degraded /api/health when HeadBucket fails: %+v", healthResp)
	}
	mock.mu.Lock()
	mock.headBucketOK = true
	mock.mu.Unlock()

	// 3. /api/admin/storage rejects non-admin member (403) and serves admin (200) without secrets.
	memberToken, _, _, err := authSvc.CreateSessionWithKind(ctx, teamWS.ID, member.ID, "test", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	reqMember := httptest.NewRequest(http.MethodGet, "/api/admin/storage", nil)
	reqMember.Header.Set("Authorization", "Bearer "+memberToken)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, reqMember)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-admin /api/admin/storage: got %d want 403", rec.Code)
	}

	ownerToken, _, _, err := authSvc.CreateSessionWithKind(ctx, teamWS.ID, owner.ID, "test", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	reqOwner := httptest.NewRequest(http.MethodGet, "/api/admin/storage", nil)
	reqOwner.Header.Set("Authorization", "Bearer "+ownerToken)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, reqOwner)
	if rec.Code != http.StatusOK {
		t.Fatalf("admin /api/admin/storage: %d %s", rec.Code, rec.Body.String())
	}
	adminBody := rec.Body.String()
	for _, secret := range []string{"AK-TOPSECRET", "SK-TOPSECRET"} {
		if strings.Contains(adminBody, secret) {
			t.Fatalf("/api/admin/storage leaked secret %q", secret)
		}
	}
	var st adminStorageStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatal(err)
	}
	if !st.Configured || !st.OK || st.Driver != "s3" || st.Bucket != "secret-bucket-name" || st.Prefix != "tenanted" {
		t.Fatalf("unexpected /api/admin/storage response: %+v", st)
	}
}

func TestLocalStorageHealthDegradesWhenRootMissing(t *testing.T) {
	dir := t.TempDir()
	blobs, err := blobstore.NewLocalFS(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	h := blobs.Health(context.Background())
	if h.OK || h.Error == "" {
		t.Fatalf("expected LocalFS Health to fail when root removed, got %+v", h)
	}
}
