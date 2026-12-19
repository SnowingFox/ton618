package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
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
	mu                  sync.Mutex
	bucket              string
	objects             map[string]miniS3Object
	putCount            int
	getCount            int
	headBktCount        int
	headBucketOK        bool
	failDelete          bool
	ignoreRange         bool
	overrideRangeHeader string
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
			m.headBktCount++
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
		if rngHdr := r.Header.Get("Range"); rngHdr != "" && !m.ignoreRange {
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
			cr := fmt.Sprintf("bytes %d-%d/%d", start, end, len(obj.data))
			if m.overrideRangeHeader != "" {
				cr = m.overrideRangeHeader
			}
			w.Header().Set("Content-Range", cr)
			w.Header().Set("Content-Length", strconv.Itoa(len(slice)))
			w.WriteHeader(http.StatusPartialContent)
			_, _ = w.Write(slice)
			return
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(obj.data)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(obj.data)
	case http.MethodDelete:
		if m.failDelete {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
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

	// When PresignRedirect is disabled (default), even explicit ?presign=1 streams directly (200)
	// and never leaks the S3 endpoint/bucket/access-key via a 302 Location.
	cfgNoPresign := config.Load()
	cfgNoPresign.Storage.PresignRedirect = false
	routerNoPresign := NewServer(Dependencies{Config: cfgNoPresign, DB: store, BlobStore: s3Store}).Router()
	rec = httptest.NewRecorder()
	routerNoPresign.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/attachments/"+pdf.BlobID+"?presign=1", nil))
	if rec.Code != http.StatusOK || rec.Header().Get("Location") != "" || !bytes.Equal(rec.Body.Bytes(), pdfBytes) {
		t.Fatalf("PresignRedirect=false must not redirect ?presign=1: code=%d loc=%q", rec.Code, rec.Header().Get("Location"))
	}

	// Transient S3 DELETE 503 leaves the DB row intact (never permanently orphans the remote blob).
	mock.mu.Lock()
	mock.failDelete = true
	mock.mu.Unlock()
	delReq := httptest.NewRequest(http.MethodDelete, "/api/attachments/"+pdf.BlobID, nil)
	delReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, delReq)
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("DELETE when S3 fails: got %d want 500 (%s)", rec.Code, rec.Body.String())
	}
	if _, err := store.GetUploadedAttachment(ctx, pdf.BlobID); err != nil {
		t.Fatalf("DB row must remain intact for retry when S3 DELETE fails, got err=%v", err)
	}
	mock.mu.Lock()
	mock.failDelete = false
	mock.mu.Unlock()
	delReq2 := httptest.NewRequest(http.MethodDelete, "/api/attachments/"+pdf.BlobID, nil)
	delReq2.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, delReq2)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("retry DELETE after S3 recovers: got %d want 204", rec.Code)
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

	// Provision server operator, a non-operator workspace owner, and a non-admin member in jwt mode.
	operator, opWS, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: "st-op-" + randomHex(4) + "@example.com", Name: "Operator", EmailVerified: true, Provider: "email", ProviderUserID: "st-op-" + randomHex(4),
	})
	if err != nil {
		t.Fatal(err)
	}
	tenantOwner, tenantWS, err := store.ProvisionUserWithPersonalWorkspace(ctx, db.ProvisionUserInput{
		Email: "st-tenant-" + randomHex(4) + "@example.com", Name: "TenantOwner", EmailVerified: true, Provider: "email", ProviderUserID: "st-tenant-" + randomHex(4),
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
	}, operator.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.AddWorkspaceMember(ctx, teamWS.ID, member.ID, "member"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c := context.Background()
		_, _ = store.Pool().Exec(c, `DELETE FROM workspaces WHERE id = ANY($1)`, []string{opWS.ID, tenantWS.ID, memberWS.ID, teamWS.ID})
		_, _ = store.Pool().Exec(c, `DELETE FROM users WHERE id = ANY($1)`, []string{operator.ID, tenantOwner.ID, member.ID})
	})

	cfg := config.Load()
	cfg.AuthMode = "jwt"
	cfg.OfficialGateway.OwnerUserID = operator.ID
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

	// 2. Unauthenticated /api/health?fresh=1 MUST NOT bypass the cache (prevents Class B flood DoS).
	mock.mu.Lock()
	headCountAfterFirst := mock.headBktCount
	mock.mu.Unlock()
	for i := 0; i < 3; i++ {
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health?fresh=1", nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("/api/health?fresh=1 #%d: %d", i, rec.Code)
		}
	}
	mock.mu.Lock()
	headCountAfterFlood := mock.headBktCount
	mock.mu.Unlock()
	if headCountAfterFlood != headCountAfterFirst {
		t.Fatalf("unauthenticated /api/health?fresh=1 bypassed cache: HeadBucket calls %d -> %d", headCountAfterFirst, headCountAfterFlood)
	}

	// 3. /api/admin/storage rejects both a regular member AND a non-operator workspace owner (403).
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

	tenantOwnerToken, _, _, err := authSvc.CreateSessionWithKind(ctx, tenantWS.ID, tenantOwner.ID, "test", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	reqTenantOwner := httptest.NewRequest(http.MethodGet, "/api/admin/storage", nil)
	reqTenantOwner.Header.Set("Authorization", "Bearer "+tenantOwnerToken)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, reqTenantOwner)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("non-operator personal workspace owner /api/admin/storage: got %d want 403", rec.Code)
	}

	// 4. Server operator gets 200 with full metadata (never secrets), and live probe reflects degradation.
	operatorToken, _, _, err := authSvc.CreateSessionWithKind(ctx, teamWS.ID, operator.ID, "test", "desktop")
	if err != nil {
		t.Fatal(err)
	}
	reqOp := httptest.NewRequest(http.MethodGet, "/api/admin/storage", nil)
	reqOp.Header.Set("Authorization", "Bearer "+operatorToken)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, reqOp)
	if rec.Code != http.StatusOK {
		t.Fatalf("operator /api/admin/storage: %d %s", rec.Code, rec.Body.String())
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

	// Operator live probe detects backend outage and updates cached /api/health state to degraded.
	mock.mu.Lock()
	mock.headBucketOK = false
	mock.mu.Unlock()
	reqOp2 := httptest.NewRequest(http.MethodGet, "/api/admin/storage", nil)
	reqOp2.Header.Set("Authorization", "Bearer "+operatorToken)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, reqOp2)
	_ = json.Unmarshal(rec.Body.Bytes(), &st)
	if st.OK || st.Error == "" {
		t.Fatalf("expected degraded operator /api/admin/storage when HeadBucket fails: %+v", st)
	}
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/health", nil))
	_ = json.Unmarshal(rec.Body.Bytes(), &healthResp)
	if healthResp.OK || healthResp.Status != "degraded" || healthResp.Storage.OK {
		t.Fatalf("expected degraded /api/health after backend outage: %+v", healthResp)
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

type hookBlobStore struct {
	blobstore.Store
	onAfterPut  func(key string)
	deleteCount atomic.Int64
}

func (h *hookBlobStore) Put(ctx context.Context, key string, r io.Reader, opts ...blobstore.PutOption) (int64, error) {
	n, err := h.Store.Put(ctx, key, r, opts...)
	if err == nil && h.onAfterPut != nil {
		h.onAfterPut(key)
	}
	return n, err
}

func (h *hookBlobStore) Delete(ctx context.Context, key string) error {
	h.deleteCount.Add(1)
	return h.Store.Delete(ctx, key)
}

func TestAttachmentFailedUploadCleanupUsesBlobLockAndPreservesConcurrentUpload(t *testing.T) {
	store := openAPITestDB(t)
	ctx := context.Background()

	// Subtest 1: Deterministic advisory-lock serialization between concurrent upload and failed-upload cleanup.
	t.Run("cleanup_blocks_on_advisory_lock_and_preserves_committed_upload", func(t *testing.T) {
		base, err := blobstore.NewLocalFS(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		blobs := &hookBlobStore{Store: base}
		srv := NewServer(Dependencies{Config: config.Load(), DB: store, BlobStore: blobs})

		payload := []byte("concurrent-dedupe-race-payload-" + randomHex(8))
		sum := sha256.Sum256(payload)
		digest := hex.EncodeToString(sum[:])
		blobKey := blobstore.ContentKey("attachments/"+db.DefaultWorkspaceID, digest)
		if _, err := base.Put(ctx, blobKey, bytes.NewReader(payload)); err != nil {
			t.Fatal(err)
		}

		inLock := make(chan struct{})
		releaseLock := make(chan struct{})
		uploadDone := make(chan protocol.UploadedAttachment, 1)
		uploadErr := make(chan error, 1)

		go func() {
			rec, err := store.CreateUploadedAttachmentWithBlobLock(ctx, protocol.UploadedAttachment{
				WorkspaceID: db.DefaultWorkspaceID,
				BlobKey:     blobKey,
				Filename:    "winner.txt",
				MimeType:    "text/plain",
				SizeBytes:   int64(len(payload)),
				SHA256:      digest,
			}, func(lockCtx context.Context, existingRefs int64) error {
				close(inLock)
				<-releaseLock
				return nil
			})
			if err != nil {
				uploadErr <- err
				return
			}
			uploadDone <- rec
		}()

		<-inLock

		cleanupDone := make(chan struct{})
		go func() {
			srv.deleteBlobIfUnreferenced(ctx, blobKey)
			close(cleanupDone)
		}()

		// Cleanup MUST block on the shared per-blob advisory lock rather than seeing 0 committed
		// rows and unlinking the blob out from under the concurrent upload.
		select {
		case <-cleanupDone:
			t.Fatalf("deleteBlobIfUnreferenced returned while concurrent upload still held blob lock (deletes=%d)", blobs.deleteCount.Load())
		case <-time.After(60 * time.Millisecond):
		}
		if blobs.deleteCount.Load() != 0 {
			t.Fatalf("expected 0 blob deletes while lock held, got %d", blobs.deleteCount.Load())
		}

		close(releaseLock)
		select {
		case err := <-uploadErr:
			t.Fatalf("concurrent upload failed: %v", err)
		case rec := <-uploadDone:
			t.Cleanup(func() { _ = store.DeleteUploadedAttachment(context.Background(), rec.ID) })
		}
		<-cleanupDone

		if blobs.deleteCount.Load() != 0 {
			t.Fatalf("cleanup must not delete blob after concurrent upload committed reference; deleteCount=%d", blobs.deleteCount.Load())
		}
		rc, err := base.Get(ctx, blobKey)
		if err != nil {
			t.Fatalf("shared blob was lost: %v", err)
		}
		got, _ := io.ReadAll(rc)
		_ = rc.Close()
		if !bytes.Equal(got, payload) {
			t.Fatalf("shared blob bytes mismatch: got %q want %q", got, payload)
		}
	})

	// Subtest 2: End-to-end HTTP upload cancellation race — Upload 1 PUTs, Upload 2 commits the
	// same payload, Upload 1's request cancels before DB insert; Upload 2's blob must survive!
	t.Run("cancelled_http_upload_does_not_delete_concurrent_upload", func(t *testing.T) {
		base, err := blobstore.NewLocalFS(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		payload := []byte("http-cancel-race-payload-" + randomHex(8))
		var (
			router   http.Handler
			cancel1  context.CancelFunc
			upload2  uploadAttachmentResponse
			hookOnce sync.Once
		)
		blobs := &hookBlobStore{
			Store: base,
			onAfterPut: func(key string) {
				hookOnce.Do(func() {
					// While Upload 1 has just finished PUT (before its DB insert), Upload 2 runs
					// with the same payload, deduplicates onto the existing blob, and commits!
					b2, ct2 := buildMultipartUpload(t, "second.txt", "text/plain", payload, map[string]string{"kind": "file"})
					req2 := httptest.NewRequest(http.MethodPost, "/api/attachments/upload", b2)
					req2.Header.Set("Content-Type", ct2)
					req2.Header.Set("X-Requested-With", "XMLHttpRequest")
					rec2 := httptest.NewRecorder()
					router.ServeHTTP(rec2, req2)
					if rec2.Code != http.StatusCreated {
						t.Errorf("concurrent upload 2 failed: %d %s", rec2.Code, rec2.Body.String())
						return
					}
					_ = json.Unmarshal(rec2.Body.Bytes(), &upload2)
					// Now cancel Upload 1 so its DB insert fails and triggers orphan cleanup.
					cancel1()
				})
			},
		}
		router = NewServer(Dependencies{Config: config.Load(), DB: store, BlobStore: blobs}).Router()

		reqCtx, cancel := context.WithCancel(ctx)
		cancel1 = cancel
		defer cancel()
		b1, ct1 := buildMultipartUpload(t, "first.txt", "text/plain", payload, map[string]string{"kind": "file"})
		req1 := httptest.NewRequest(http.MethodPost, "/api/attachments/upload", b1).WithContext(reqCtx)
		req1.Header.Set("Content-Type", ct1)
		req1.Header.Set("X-Requested-With", "XMLHttpRequest")
		rec1 := httptest.NewRecorder()
		router.ServeHTTP(rec1, req1)

		if upload2.BlobID == "" {
			t.Fatalf("expected concurrent upload 2 to commit")
		}
		t.Cleanup(func() { _ = store.DeleteUploadedAttachment(context.Background(), upload2.BlobID) })

		// Upload 2's blob must still be readable and intact!
		getReq := httptest.NewRequest(http.MethodGet, "/api/attachments/"+upload2.BlobID, nil)
		getRec := httptest.NewRecorder()
		router.ServeHTTP(getRec, getReq)
		if getRec.Code != http.StatusOK || !bytes.Equal(getRec.Body.Bytes(), payload) {
			t.Fatalf("upload 2 attachment damaged after upload 1 cleanup: code=%d body=%q", getRec.Code, getRec.Body.String())
		}
	})

	// Subtest 3: Sole failed HTTP upload (no concurrent upload) cleans up its orphan blob.
	t.Run("sole_cancelled_http_upload_cleans_orphan_blob", func(t *testing.T) {
		base, err := blobstore.NewLocalFS(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		payload := []byte("sole-orphan-cancel-payload-" + randomHex(8))
		var (
			cancel1   context.CancelFunc
			storedKey string
			hookOnce  sync.Once
		)
		blobs := &hookBlobStore{
			Store: base,
			onAfterPut: func(key string) {
				hookOnce.Do(func() {
					storedKey = key
					cancel1()
				})
			},
		}
		router := NewServer(Dependencies{Config: config.Load(), DB: store, BlobStore: blobs}).Router()

		reqCtx, cancel := context.WithCancel(ctx)
		cancel1 = cancel
		defer cancel()
		b1, ct1 := buildMultipartUpload(t, "orphan.txt", "text/plain", payload, map[string]string{"kind": "file"})
		req1 := httptest.NewRequest(http.MethodPost, "/api/attachments/upload", b1).WithContext(reqCtx)
		req1.Header.Set("Content-Type", ct1)
		req1.Header.Set("X-Requested-With", "XMLHttpRequest")
		rec1 := httptest.NewRecorder()
		router.ServeHTTP(rec1, req1)

		if storedKey == "" {
			t.Fatalf("expected PUT hook to record blob key")
		}
		if ok, err := base.Exists(ctx, storedKey); err != nil || ok {
			t.Fatalf("expected unreferenced orphan blob %s deleted after failed upload: ok=%v err=%v", storedKey, ok, err)
		}
	})

	// Subtest 4: Deleting an unattached attachment preserves a shared blob referenced by Drive.
	t.Run("delete_attachment_preserves_blob_referenced_by_drive", func(t *testing.T) {
		base, err := blobstore.NewLocalFS(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		router := NewServer(Dependencies{Config: config.Load(), DB: store, BlobStore: base}).Router()

		payload := []byte("shared-with-drive-payload-" + randomHex(8))
		b, ct := buildMultipartUpload(t, "shared.txt", "text/plain", payload, map[string]string{"kind": "file"})
		req := httptest.NewRequest(http.MethodPost, "/api/attachments/upload", b)
		req.Header.Set("Content-Type", ct)
		req.Header.Set("X-Requested-With", "XMLHttpRequest")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated {
			t.Fatalf("upload: %d %s", rec.Code, rec.Body.String())
		}
		var up uploadAttachmentResponse
		if err := json.Unmarshal(rec.Body.Bytes(), &up); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteUploadedAttachment(context.Background(), up.BlobID) })
		row, err := store.GetUploadedAttachment(ctx, up.BlobID)
		if err != nil {
			t.Fatal(err)
		}

		// Create a captain thread and a Drive entry+version referencing the same BlobKey.
		captainID := "cap-blobref-" + randomHex(4)
		_, err = store.CreateThread(ctx, protocol.Thread{
			ID:          captainID,
			WorkspaceID: db.DefaultWorkspaceID,
			TargetID:    db.DefaultLocalTargetID,
			Title:       "Drive Ref Test Captain",
			IsCaptain:   true,
			Harness:     protocol.HarnessClaudeCode,
			ModelKey:    "claude-sonnet-4-5",
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			_, _ = store.Pool().Exec(context.Background(), `DELETE FROM threads WHERE id = $1`, captainID)
		})
		entryID := "drv-e-" + randomHex(6)
		verID := "drv-v-" + randomHex(6)
		if _, err := store.Pool().Exec(ctx, `
			INSERT INTO drive_entries (id, workspace_id, captain_id, path, parent_path, name, kind, sha256, blob_key, size_bytes, mime_type, version)
			VALUES ($1, $2, $3, 'shared.txt', '', 'shared.txt', 'file', $4, $5, $6, 'text/plain', 1)
		`, entryID, db.DefaultWorkspaceID, captainID, row.SHA256, row.BlobKey, row.SizeBytes); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Pool().Exec(ctx, `
			INSERT INTO drive_entry_versions (id, entry_id, workspace_id, captain_id, version, sha256, blob_key, size_bytes, mime_type)
			VALUES ($1, $2, $3, $4, 1, $5, $6, $7, 'text/plain')
		`, verID, entryID, db.DefaultWorkspaceID, captainID, row.SHA256, row.BlobKey, row.SizeBytes); err != nil {
			t.Fatal(err)
		}

		// Deleting the draft attachment removes the attachment row but MUST keep the shared blob.
		delReq := httptest.NewRequest(http.MethodDelete, "/api/attachments/"+up.BlobID, nil)
		delReq.Header.Set("Content-Type", "application/json")
		delRec := httptest.NewRecorder()
		router.ServeHTTP(delRec, delReq)
		if delRec.Code != http.StatusNoContent {
			t.Fatalf("DELETE attachment: got %d want 204 (%s)", delRec.Code, delRec.Body.String())
		}
		if ok, err := base.Exists(ctx, row.BlobKey); err != nil || !ok {
			t.Fatalf("shared blob %s was deleted despite Drive reference: ok=%v err=%v", row.BlobKey, ok, err)
		}
	})
}

func TestAttachmentS3IfRangeAndUpstream200Fallback(t *testing.T) {
	store := openAPITestDB(t)
	mock := newMiniS3Mock("ton618-ifrange-s3")
	ts := httptest.NewServer(mock)
	defer ts.Close()

	s3Store, err := blobstore.NewS3Store(blobstore.S3Config{
		Endpoint:        ts.URL,
		Region:          "auto",
		Bucket:          "ton618-ifrange-s3",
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
	cfg.Storage.PresignRedirect = false
	router := NewServer(Dependencies{Config: cfg, DB: store, BlobStore: s3Store}).Router()

	pngBytes := []byte("\x89PNG\r\n\x1a\n0123456789abcdef") // 24 bytes
	b, ct := buildMultipartUpload(t, "resume.png", "image/png", pngBytes, map[string]string{"kind": "image"})
	upReq := httptest.NewRequest(http.MethodPost, "/api/attachments/upload", b)
	upReq.Header.Set("Content-Type", ct)
	upReq.Header.Set("X-Requested-With", "XMLHttpRequest")
	upRec := httptest.NewRecorder()
	router.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", upRec.Code, upRec.Body.String())
	}
	var up uploadAttachmentResponse
	if err := json.Unmarshal(upRec.Body.Bytes(), &up); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.DeleteUploadedAttachment(context.Background(), up.BlobID) })

	// Capture ETag and Last-Modified from a full GET.
	baseRec := httptest.NewRecorder()
	router.ServeHTTP(baseRec, httptest.NewRequest(http.MethodGet, "/api/attachments/"+up.BlobID, nil))
	if baseRec.Code != http.StatusOK {
		t.Fatalf("initial GET: %d", baseRec.Code)
	}
	etag := baseRec.Header().Get("ETag")
	lastMod := baseRec.Header().Get("Last-Modified")
	if etag == "" || lastMod == "" {
		t.Fatalf("expected ETag and Last-Modified validators, got etag=%q lm=%q", etag, lastMod)
	}
	parsedLM, err := http.ParseTime(lastMod)
	if err != nil {
		t.Fatalf("parse Last-Modified %q: %v", lastMod, err)
	}

	// 1. Matching strong ETag in If-Range returns 206 Partial Content.
	req := httptest.NewRequest(http.MethodGet, "/api/attachments/"+up.BlobID, nil)
	req.Header.Set("Range", "bytes=8-13")
	req.Header.Set("If-Range", etag)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "012345" || rec.Header().Get("Content-Range") != "bytes 8-13/24" {
		t.Fatalf("matching ETag If-Range: code=%d body=%q cr=%q", rec.Code, rec.Body.String(), rec.Header().Get("Content-Range"))
	}

	// 2. Mismatched ETag in If-Range MUST ignore Range and serve full 200 OK (no Content-Range).
	req = httptest.NewRequest(http.MethodGet, "/api/attachments/"+up.BlobID, nil)
	req.Header.Set("Range", "bytes=8-13")
	req.Header.Set("If-Range", `"`+strings.Repeat("0", 64)+`"`)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pngBytes) || rec.Header().Get("Content-Range") != "" {
		t.Fatalf("mismatched ETag If-Range must return 200 full body: code=%d len=%d cr=%q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Range"))
	}

	// 3. Mismatched ETag with an out-of-bounds Range MUST still return full 200 OK (not 416!).
	req = httptest.NewRequest(http.MethodGet, "/api/attachments/"+up.BlobID, nil)
	req.Header.Set("Range", "bytes=999-")
	req.Header.Set("If-Range", `"stale-etag"`)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pngBytes) || rec.Header().Get("Content-Range") != "" {
		t.Fatalf("mismatched If-Range + OOB Range must return 200 full body: code=%d cr=%q", rec.Code, rec.Header().Get("Content-Range"))
	}

	// 4. Weak ETag in If-Range fails strong comparison (RFC 9110 §13.1.5) -> full 200 OK.
	req = httptest.NewRequest(http.MethodGet, "/api/attachments/"+up.BlobID, nil)
	req.Header.Set("Range", "bytes=8-13")
	req.Header.Set("If-Range", "W/"+etag)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pngBytes) || rec.Header().Get("Content-Range") != "" {
		t.Fatalf("weak ETag If-Range must return 200 full body: code=%d cr=%q", rec.Code, rec.Header().Get("Content-Range"))
	}

	// 5. Matching Last-Modified HTTP-date in If-Range returns 206 Partial Content.
	req = httptest.NewRequest(http.MethodGet, "/api/attachments/"+up.BlobID, nil)
	req.Header.Set("Range", "bytes=8-13")
	req.Header.Set("If-Range", lastMod)
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusPartialContent || rec.Body.String() != "012345" {
		t.Fatalf("matching HTTP-date If-Range: code=%d body=%q", rec.Code, rec.Body.String())
	}

	// 6. Mismatched HTTP-date (or unparseable value) in If-Range returns full 200 OK.
	for _, badDate := range []string{
		parsedLM.Add(-10 * time.Second).UTC().Format(http.TimeFormat),
		parsedLM.Add(10 * time.Second).UTC().Format(http.TimeFormat),
		"not-a-valid-http-date",
	} {
		req = httptest.NewRequest(http.MethodGet, "/api/attachments/"+up.BlobID, nil)
		req.Header.Set("Range", "bytes=8-13")
		req.Header.Set("If-Range", badDate)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pngBytes) || rec.Header().Get("Content-Range") != "" {
			t.Fatalf("mismatched date If-Range (%q) must return 200 full body: code=%d cr=%q", badDate, rec.Code, rec.Header().Get("Content-Range"))
		}
	}

	// 7. Upstream S3 ignores Range and responds 200 OK -> handler MUST emit 200 OK (never 206!).
	mock.mu.Lock()
	mock.ignoreRange = true
	mock.mu.Unlock()
	req = httptest.NewRequest(http.MethodGet, "/api/attachments/"+up.BlobID, nil)
	req.Header.Set("Range", "bytes=8-13")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	mock.mu.Lock()
	mock.ignoreRange = false
	mock.mu.Unlock()
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pngBytes) || rec.Header().Get("Content-Range") != "" {
		t.Fatalf("upstream 200 OK must yield 200 full body without Content-Range: code=%d len=%d cr=%q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Range"))
	}

	// 8. Upstream S3 responds 206 with mismatched Content-Range -> rejected (never spliced!).
	mock.mu.Lock()
	mock.overrideRangeHeader = "bytes 0-5/24"
	mock.mu.Unlock()
	req = httptest.NewRequest(http.MethodGet, "/api/attachments/"+up.BlobID, nil)
	req.Header.Set("Range", "bytes=8-13")
	rec = httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	mock.mu.Lock()
	mock.overrideRangeHeader = ""
	mock.mu.Unlock()
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("mismatched upstream 206 Content-Range must fail closed: code=%d cc=%q", rec.Code, rec.Header().Get("Cache-Control"))
	}
}
