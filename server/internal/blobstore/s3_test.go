package blobstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeS3Server is an in-process S3-compatible mock verifying SigV4 signatures, path-style and
// virtual-host-style addressing, multipart uploads (with abort tracking), Range reads, Head,
// ListObjectsV2 pagination, presigned GETs, and transient 503 retries.
type fakeS3Server struct {
	mu           sync.Mutex
	bucket       string
	creds        s3Credentials
	region       string
	objects      map[string]*fakeS3Obj
	uploads      map[string]*fakeS3Upload
	aborted      []string
	nextUploadID int
	failNextPut  int
	listPageSize int
	putCount     int
	headCount    int
}

type fakeS3Obj struct {
	data         []byte
	contentType  string
	cacheControl string
	etag         string
	lastModified time.Time
	metadata     map[string]string
}

type fakeS3Upload struct {
	key          string
	contentType  string
	cacheControl string
	metadata     map[string]string
	parts        map[int][]byte
	partETags    map[int]string
}

func newFakeS3Server(bucket, region string, creds s3Credentials) *fakeS3Server {
	return &fakeS3Server{
		bucket:       bucket,
		creds:        creds,
		region:       region,
		objects:      map[string]*fakeS3Obj{},
		uploads:      map[string]*fakeS3Upload{},
		listPageSize: 2, // tiny page size to exercise pagination in unit tests
	}
}

func (f *fakeS3Server) extractBucketAndKey(r *http.Request) (string, string) {
	// Support both virtual-host (<bucket>.host) and path-style (/<bucket>/<key>).
	hostOnly := r.Host
	if i := strings.IndexByte(hostOnly, ':'); i >= 0 {
		hostOnly = hostOnly[:i]
	}
	if strings.HasPrefix(hostOnly, f.bucket+".") {
		return f.bucket, strings.TrimPrefix(r.URL.Path, "/")
	}
	p := strings.TrimPrefix(r.URL.Path, "/")
	b, k, _ := strings.Cut(p, "/")
	return b, k
}

func (f *fakeS3Server) verifyAuth(r *http.Request, body []byte) error {
	// Query-string presigned auth:
	if qSig := r.URL.Query().Get("X-Amz-Signature"); qSig != "" {
		if r.URL.Query().Get("X-Amz-Algorithm") != sigV4Algorithm {
			return fmt.Errorf("bad algorithm")
		}
		if f.creds.SessionToken != "" && r.URL.Query().Get("X-Amz-Security-Token") != f.creds.SessionToken {
			return fmt.Errorf("missing/mismatched session token")
		}
		amzDate := r.URL.Query().Get("X-Amz-Date")
		ts, err := time.Parse("20060102T150405Z", amzDate)
		if err != nil {
			return fmt.Errorf("bad X-Amz-Date: %v", err)
		}
		exp, _ := strconv.Atoi(r.URL.Query().Get("X-Amz-Expires"))
		extra := url.Values{}
		for k, vals := range r.URL.Query() {
			if !strings.HasPrefix(k, "X-Amz-") {
				for _, v := range vals {
					extra.Add(k, v)
				}
			}
		}
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		u := &url.URL{Scheme: scheme, Host: r.Host, Path: r.URL.Path}
		expected := presignGetV4(u, f.creds, f.region, time.Duration(exp)*time.Second, extra, ts)
		ep, _ := url.Parse(expected)
		if ep.Query().Get("X-Amz-Signature") != qSig {
			return fmt.Errorf("presign signature mismatch: got %s want %s", qSig, ep.Query().Get("X-Amz-Signature"))
		}
		return nil
	}

	// Header SigV4 auth:
	gotAuth := r.Header.Get("Authorization")
	if gotAuth == "" {
		return fmt.Errorf("missing Authorization header")
	}
	if f.creds.SessionToken != "" && r.Header.Get("X-Amz-Security-Token") != f.creds.SessionToken {
		return fmt.Errorf("missing/mismatched X-Amz-Security-Token")
	}
	ts, err := time.Parse("20060102T150405Z", r.Header.Get("X-Amz-Date"))
	if err != nil {
		return fmt.Errorf("bad X-Amz-Date: %v", err)
	}
	clone := r.Clone(r.Context())
	clone.URL = &url.URL{
		Scheme:   "http",
		Host:     r.Host,
		Path:     r.URL.Path,
		RawQuery: r.URL.RawQuery,
	}
	clone.Host = r.Host
	payloadHash := sha256HexBytes(body)
	if r.Header.Get("X-Amz-Content-Sha256") != payloadHash {
		return fmt.Errorf("payload sha256 mismatch: hdr=%s actual=%s", r.Header.Get("X-Amz-Content-Sha256"), payloadHash)
	}
	signRequestV4(clone, f.creds, f.region, payloadHash, ts)
	if clone.Header.Get("Authorization") != gotAuth {
		return fmt.Errorf("header sig mismatch:\ngot:  %s\nwant: %s", gotAuth, clone.Header.Get("Authorization"))
	}
	return nil
}

func (f *fakeS3Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	if err := f.verifyAuth(r, body); err != nil {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprintf(w, `<Error><Code>SignatureDoesNotMatch</Code><Message>%s</Message></Error>`, err.Error())
		return
	}

	bkt, key := f.extractBucketAndKey(r)
	if bkt != f.bucket {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`<Error><Code>NoSuchBucket</Code><Message>bucket not found</Message></Error>`))
		return
	}

	f.mu.Lock()
	defer f.mu.Unlock()

	q := r.URL.Query()

	// Bucket-level operations.
	if key == "" {
		switch r.Method {
		case http.MethodHead:
			w.WriteHeader(http.StatusOK)
		case http.MethodGet:
			f.handleList(w, q)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
		return
	}

	// Multipart create: POST /<bucket>/<key>?uploads=
	if r.Method == http.MethodPost && q.Has("uploads") {
		f.nextUploadID++
		uid := fmt.Sprintf("up-%d", f.nextUploadID)
		md := map[string]string{}
		for k, v := range r.Header {
			lk := strings.ToLower(k)
			if strings.HasPrefix(lk, "x-amz-meta-") && len(v) > 0 {
				md[strings.TrimPrefix(lk, "x-amz-meta-")] = v[0]
			}
		}
		f.uploads[uid] = &fakeS3Upload{
			key:          key,
			contentType:  r.Header.Get("Content-Type"),
			cacheControl: r.Header.Get("Cache-Control"),
			metadata:     md,
			parts:        map[int][]byte{},
			partETags:    map[int]string{},
		}
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprintf(w, `<InitiateMultipartUploadResult><UploadId>%s</UploadId></InitiateMultipartUploadResult>`, uid)
		return
	}

	// Multipart upload part: PUT /<bucket>/<key>?partNumber=N&uploadId=ID
	if r.Method == http.MethodPut && q.Get("uploadId") != "" {
		if f.failNextPut > 0 {
			f.failNextPut--
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		up := f.uploads[q.Get("uploadId")]
		if up == nil || up.key != key {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		pn, _ := strconv.Atoi(q.Get("partNumber"))
		cp := append([]byte(nil), body...)
		sum := sha256.Sum256(cp)
		etag := `"` + hex.EncodeToString(sum[:8]) + `"`
		up.parts[pn] = cp
		up.partETags[pn] = etag
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusOK)
		return
	}

	// Multipart complete: POST /<bucket>/<key>?uploadId=ID
	if r.Method == http.MethodPost && q.Get("uploadId") != "" {
		uid := q.Get("uploadId")
		up := f.uploads[uid]
		if up == nil || up.key != key {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var req completeMultipartRequest
		if err := xml.Unmarshal(body, &req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var assembled bytes.Buffer
		for _, p := range req.Parts {
			if up.partETags[p.PartNumber] != p.ETag {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			assembled.Write(up.parts[p.PartNumber])
		}
		finalBytes := assembled.Bytes()
		sum := sha256.Sum256(finalBytes)
		etag := fmt.Sprintf(`"%s-%d"`, hex.EncodeToString(sum[:8]), len(req.Parts))
		f.objects[key] = &fakeS3Obj{
			data:         finalBytes,
			contentType:  up.contentType,
			cacheControl: up.cacheControl,
			etag:         etag,
			lastModified: time.Now().UTC(),
			metadata:     up.metadata,
		}
		delete(f.uploads, uid)
		f.putCount++
		w.Header().Set("Content-Type", "application/xml")
		fmt.Fprintf(w, `<CompleteMultipartUploadResult><ETag>%s</ETag></CompleteMultipartUploadResult>`, etag)
		return
	}

	// Multipart abort: DELETE /<bucket>/<key>?uploadId=ID
	if r.Method == http.MethodDelete && q.Get("uploadId") != "" {
		uid := q.Get("uploadId")
		delete(f.uploads, uid)
		f.aborted = append(f.aborted, uid)
		w.WriteHeader(http.StatusNoContent)
		return
	}

	switch r.Method {
	case http.MethodPut:
		if f.failNextPut > 0 {
			f.failNextPut--
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		md := map[string]string{}
		for k, v := range r.Header {
			lk := strings.ToLower(k)
			if strings.HasPrefix(lk, "x-amz-meta-") && len(v) > 0 {
				md[strings.TrimPrefix(lk, "x-amz-meta-")] = v[0]
			}
		}
		sum := sha256.Sum256(body)
		etag := `"` + hex.EncodeToString(sum[:16]) + `"`
		f.objects[key] = &fakeS3Obj{
			data:         append([]byte(nil), body...),
			contentType:  r.Header.Get("Content-Type"),
			cacheControl: r.Header.Get("Cache-Control"),
			etag:         etag,
			lastModified: time.Now().UTC(),
			metadata:     md,
		}
		f.putCount++
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusOK)

	case http.MethodHead:
		f.headCount++
		obj := f.objects[key]
		if obj == nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeObjHeaders(w, obj, q)
		w.Header().Set("Content-Length", strconv.Itoa(len(obj.data)))
		w.WriteHeader(http.StatusOK)

	case http.MethodGet:
		obj := f.objects[key]
		if obj == nil {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`<Error><Code>NoSuchKey</Code><Message>not found</Message></Error>`))
			return
		}
		writeObjHeaders(w, obj, q)
		if rngHdr := r.Header.Get("Range"); rngHdr != "" {
			rng, ok := ParseHTTPRange(rngHdr)
			if !ok {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			start, end, err := ResolveRange(rng, int64(len(obj.data)))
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
		delete(f.objects, key)
		w.WriteHeader(http.StatusNoContent)

	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

func writeObjHeaders(w http.ResponseWriter, obj *fakeS3Obj, q url.Values) {
	ct := obj.contentType
	if ov := q.Get("response-content-type"); ov != "" {
		ct = ov
	}
	if ct != "" {
		w.Header().Set("Content-Type", ct)
	}
	cc := obj.cacheControl
	if ov := q.Get("response-cache-control"); ov != "" {
		cc = ov
	}
	if cc != "" {
		w.Header().Set("Cache-Control", cc)
	}
	if cd := q.Get("response-content-disposition"); cd != "" {
		w.Header().Set("Content-Disposition", cd)
	}
	if obj.etag != "" {
		w.Header().Set("ETag", obj.etag)
	}
	if !obj.lastModified.IsZero() {
		w.Header().Set("Last-Modified", obj.lastModified.UTC().Format(http.TimeFormat))
	}
	for k, v := range obj.metadata {
		w.Header().Set("X-Amz-Meta-"+k, v)
	}
}

func (f *fakeS3Server) handleList(w http.ResponseWriter, q url.Values) {
	prefix := q.Get("prefix")
	var keys []string
	for k := range f.objects {
		if strings.HasPrefix(k, prefix) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	start := 0
	if tok := q.Get("continuation-token"); tok != "" {
		start, _ = strconv.Atoi(tok)
	}
	pageSize := f.listPageSize
	if pageSize <= 0 {
		pageSize = 100
	}
	end := start + pageSize
	truncated := false
	nextToken := ""
	if end < len(keys) {
		truncated = true
		nextToken = strconv.Itoa(end)
	} else {
		end = len(keys)
	}

	var b strings.Builder
	b.WriteString(`<ListBucketResult>`)
	fmt.Fprintf(&b, `<IsTruncated>%v</IsTruncated>`, truncated)
	if nextToken != "" {
		fmt.Fprintf(&b, `<NextContinuationToken>%s</NextContinuationToken>`, nextToken)
	}
	for _, k := range keys[start:end] {
		fmt.Fprintf(&b, `<Contents><Key>%s</Key></Contents>`, k)
	}
	b.WriteString(`</ListBucketResult>`)
	w.Header().Set("Content-Type", "application/xml")
	_, _ = w.Write([]byte(b.String()))
}

func TestS3StoreFullOperations(t *testing.T) {
	ctx := context.Background()
	creds := s3Credentials{
		AccessKeyID:     "AKIA-TEST-KEY",
		SecretAccessKey: "SECRET-TEST-KEY-123456",
		SessionToken:    "SESSION-TOKEN-XYZ",
	}
	fake := newFakeS3Server("ton618-test", "auto", creds)
	ts := httptest.NewServer(fake)
	defer ts.Close()

	store, err := NewS3Store(S3Config{
		Endpoint:        ts.URL,
		Region:          "auto",
		Bucket:          "ton618-test",
		KeyPrefix:       "env/prod",
		AccessKeyID:     creds.AccessKeyID,
		SecretAccessKey: creds.SecretAccessKey,
		SessionToken:    creds.SessionToken,
		ForcePathStyle:  true,
		HTTPClient:      ts.Client(),
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}
	// Use a small chunk size in unit tests so multipart exercises 3+ parts fast.
	store.partSize = 1024

	if store.Kind() != DriverS3 {
		t.Fatalf("Kind = %q, want %q", store.Kind(), DriverS3)
	}
	info := store.Info()
	if info.Bucket != "ton618-test" || info.Prefix != "env/prod" || !info.Presignable || info.Region != "auto" {
		t.Fatalf("unexpected Info: %+v", info)
	}
	if health := store.Health(ctx); !health.OK || health.Error != "" {
		t.Fatalf("Health failed: %+v", health)
	}

	// 1. Small Put with retry on transient 503 + metadata + Head + Get.
	fake.failNextPut = 1
	small := []byte("hello cloudflare r2 and aws s3!")
	n, err := store.Put(ctx, "docs/greeting.txt", bytes.NewReader(small),
		WithContentType("text/plain"),
		WithCacheControl("private, max-age=60"),
		WithMetadata(map[string]string{"owner": "alice"}),
	)
	if err != nil || n != int64(len(small)) {
		t.Fatalf("Put small: n=%d err=%v", n, err)
	}
	meta, err := store.Head(ctx, "docs/greeting.txt")
	if err != nil {
		t.Fatalf("Head: %v", err)
	}
	if meta.Size != int64(len(small)) || meta.ContentType != "text/plain" ||
		meta.CacheControl != "private, max-age=60" || meta.Metadata["owner"] != "alice" {
		t.Fatalf("unexpected Head meta: %+v", meta)
	}

	rc, err := store.Get(ctx, "docs/greeting.txt")
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	got, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(got, small) {
		t.Fatalf("Get mismatch: %q", got)
	}

	// 2. Content-addressed PutContentAddressed sets ImmutableCacheControl & dedupes on 2nd call.
	caPayload := []byte("content addressed immutable blob")
	res1, err := PutContentAddressed(ctx, store, "attachments/ws-1", bytes.NewReader(caPayload), 1024, WithContentType("image/png"))
	if err != nil || res1.Deduplicated {
		t.Fatalf("PutContentAddressed 1: %+v err=%v", res1, err)
	}
	caMeta, err := store.Head(ctx, res1.Key)
	if err != nil {
		t.Fatalf("Head CA: %v", err)
	}
	if caMeta.CacheControl != ImmutableCacheControl || caMeta.ContentType != "image/png" {
		t.Fatalf("CA headers mismatch: %+v", caMeta)
	}
	putsBefore := fake.putCount
	res2, err := PutContentAddressed(ctx, store, "attachments/ws-1", bytes.NewReader(caPayload), 1024)
	if err != nil || !res2.Deduplicated || fake.putCount != putsBefore {
		t.Fatalf("expected 0-PUT dedupe: res2=%+v err=%v putsBefore=%d after=%d", res2, err, putsBefore, fake.putCount)
	}

	// 3. Streaming Multipart Upload (> partSize: 3.5 parts = 3584 bytes) from unseekable pipe reader.
	big := bytes.Repeat([]byte("ABCDEFGH"), 448) // 3584 bytes -> 4 parts (1024, 1024, 1024, 512)
	pr, pw := io.Pipe()
	go func() {
		_, _ = pw.Write(big)
		_ = pw.Close()
	}()
	written, err := store.Put(ctx, "big/archive.bin", pr, WithContentType("application/octet-stream"))
	if err != nil || written != int64(len(big)) {
		t.Fatalf("Multipart Put: written=%d err=%v", written, err)
	}
	bigRC, err := store.Get(ctx, "big/archive.bin")
	if err != nil {
		t.Fatalf("Get big: %v", err)
	}
	gotBig, _ := io.ReadAll(bigRC)
	_ = bigRC.Close()
	if !bytes.Equal(gotBig, big) {
		t.Fatalf("multipart round-trip mismatch: got len %d want %d", len(gotBig), len(big))
	}

	// 4. Multipart failure triggers AbortMultipartUpload cleanly.
	pr2, pw2 := io.Pipe()
	go func() {
		_, _ = pw2.Write(bytes.Repeat([]byte("X"), 1500))
		_ = pw2.CloseWithError(errors.New("simulated stream abort"))
	}()
	if _, err := store.Put(ctx, "big/broken.bin", pr2); err == nil {
		t.Fatalf("expected error on broken stream")
	}
	if len(fake.aborted) != 1 {
		t.Fatalf("expected AbortMultipartUpload to be called once, got %v", fake.aborted)
	}

	// 5. Range GET (prefix, suffix, invalid).
	ro, err := store.GetRange(ctx, "docs/greeting.txt", ByteRange{Start: 6, End: 15})
	if err != nil {
		t.Fatalf("GetRange: %v", err)
	}
	slice, _ := io.ReadAll(ro.Body)
	_ = ro.Body.Close()
	if string(slice) != "cloudflare" || ro.Meta.Size != int64(len(small)) || ro.Length != 10 {
		t.Fatalf("GetRange mismatch: slice=%q meta=%+v len=%d cr=%q", slice, ro.Meta, ro.Length, ro.ContentRange)
	}
	if _, err := store.GetRange(ctx, "docs/greeting.txt", ByteRange{Start: 9999, End: 10000}); !errors.Is(err, ErrInvalidRange) {
		t.Fatalf("GetRange OOB: err=%v want ErrInvalidRange", err)
	}

	// 6. PresignGet with response overrides fetched by a plain unauthenticated HTTP client!
	presigned, err := store.PresignGet(ctx, "docs/greeting.txt", PresignOptions{
		TTL:                2 * time.Minute,
		ContentType:        "application/octet-stream",
		ContentDisposition: `attachment; filename="greeting.txt"`,
	})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	resp, err := ts.Client().Get(presigned)
	if err != nil {
		t.Fatalf("GET presigned: %v", err)
	}
	presignBody, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !bytes.Equal(presignBody, small) {
		t.Fatalf("presigned GET failed: status=%d body=%q", resp.StatusCode, presignBody)
	}
	if resp.Header.Get("Content-Disposition") != `attachment; filename="greeting.txt"` ||
		resp.Header.Get("Content-Type") != "application/octet-stream" {
		t.Fatalf("presigned response overrides missing: %v", resp.Header)
	}

	// 7. Paginated List with KeyPrefix stripping.
	_, _ = store.Put(ctx, "docs/a.txt", strings.NewReader("a"))
	_, _ = store.Put(ctx, "docs/b.txt", strings.NewReader("b"))
	_, _ = store.Put(ctx, "docs/c.txt", strings.NewReader("c"))
	listed, err := store.List(ctx, "docs/")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	wantListed := []string{"docs/a.txt", "docs/b.txt", "docs/c.txt", "docs/greeting.txt"}
	if strings.Join(listed, ",") != strings.Join(wantListed, ",") {
		t.Fatalf("List('docs/') = %v, want %v", listed, wantListed)
	}

	// 8. Delete + idempotent Delete + Exists=false.
	if err := store.Delete(ctx, "docs/greeting.txt"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if err := store.Delete(ctx, "docs/greeting.txt"); err != nil {
		t.Fatalf("idempotent Delete: %v", err)
	}
	if ok, err := store.Exists(ctx, "docs/greeting.txt"); err != nil || ok {
		t.Fatalf("Exists after delete = %v, %v", ok, err)
	}
}

func TestS3StoreProviderDetectionAndVirtualHost(t *testing.T) {
	r2, err := NewS3Store(S3Config{
		AccountID:       "acct-abc123",
		Bucket:          "my-r2-bucket",
		AccessKeyID:     "k",
		SecretAccessKey: "s",
		ForcePathStyle:  true,
	})
	if err != nil {
		t.Fatalf("NewS3Store R2: %v", err)
	}
	if info := r2.Info(); info.Provider != "r2" || info.Region != "auto" || info.Endpoint != "https://acct-abc123.r2.cloudflarestorage.com" {
		t.Fatalf("unexpected R2 info: %+v", info)
	}

	aws, err := NewS3Store(S3Config{
		Region:          "us-west-2",
		Bucket:          "my-aws-bucket",
		AccessKeyID:     "k",
		SecretAccessKey: "s",
		ForcePathStyle:  false,
	})
	if err != nil {
		t.Fatalf("NewS3Store AWS: %v", err)
	}
	if info := aws.Info(); info.Provider != "s3" || info.Region != "us-west-2" || info.Endpoint != "https://s3.us-west-2.amazonaws.com" {
		t.Fatalf("unexpected AWS info: %+v", info)
	}
	u := aws.buildURL("attachments/ws/file.png", nil)
	if u.Host != "my-aws-bucket.s3.us-west-2.amazonaws.com" || u.Path != "/attachments/ws/file.png" {
		t.Fatalf("virtual-host URL mismatch: %s", u.String())
	}
}

func TestS3StoreNoSuchBucketIsNotErrNotFound(t *testing.T) {
	ctx := context.Background()
	creds := s3Credentials{AccessKeyID: "AK", SecretAccessKey: "SK"}
	fake := newFakeS3Server("real-bucket", "auto", creds)
	ts := httptest.NewServer(fake)
	defer ts.Close()

	wrongBucket, err := NewS3Store(S3Config{
		Endpoint:        ts.URL,
		Region:          "auto",
		Bucket:          "missing-bucket",
		AccessKeyID:     creds.AccessKeyID,
		SecretAccessKey: creds.SecretAccessKey,
		ForcePathStyle:  true,
		HTTPClient:      ts.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := wrongBucket.Get(ctx, "a.txt"); err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "NoSuchBucket") {
		t.Fatalf("Get on missing bucket = %v, want NoSuchBucket error (not ErrNotFound)", err)
	}
	if err := wrongBucket.Delete(ctx, "a.txt"); err == nil || !strings.Contains(err.Error(), "NoSuchBucket") {
		t.Fatalf("Delete on missing bucket = %v, want NoSuchBucket error (not nil)", err)
	}
	if _, err := wrongBucket.Put(ctx, "a.txt", strings.NewReader("hi")); err == nil || !strings.Contains(err.Error(), "NoSuchBucket") {
		t.Fatalf("Put on missing bucket = %v, want NoSuchBucket error", err)
	}
	if _, err := wrongBucket.List(ctx, ""); err == nil || !strings.Contains(err.Error(), "NoSuchBucket") {
		t.Fatalf("List on missing bucket = %v, want NoSuchBucket error", err)
	}
}

func TestS3StoreGetRangeValidationAnd200NonPartial(t *testing.T) {
	ctx := context.Background()
	full := []byte("0123456789abcdefghijABCDEFGHIJ!") // 31 bytes

	type mockResp struct {
		status       int
		contentRange string
		body         []byte
		overrideCL   string
	}
	var next mockResp

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if next.contentRange != "" {
			w.Header().Set("Content-Range", next.contentRange)
		}
		if next.overrideCL != "" {
			w.Header().Set("Content-Length", next.overrideCL)
		} else {
			w.Header().Set("Content-Length", strconv.Itoa(len(next.body)))
		}
		w.WriteHeader(next.status)
		_, _ = w.Write(next.body)
	}))
	defer ts.Close()

	store, err := NewS3Store(S3Config{
		Endpoint:        ts.URL,
		Region:          "auto",
		Bucket:          "range-test",
		AccessKeyID:     "AK",
		SecretAccessKey: "SK",
		ForcePathStyle:  true,
		HTTPClient:      ts.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Upstream responds 200 OK (ignoring Range, even with stray Content-Range):
	//    must return explicit non-partial indicator (ContentRange == "") and full body length.
	next = mockResp{
		status:       http.StatusOK,
		contentRange: "bytes 6-15/31", // stray header on 200 must be ignored
		body:         full,
	}
	ro, err := store.GetRange(ctx, "file.bin", ByteRange{Start: 6, End: 15})
	if err != nil {
		t.Fatalf("GetRange on upstream 200: %v", err)
	}
	got, _ := io.ReadAll(ro.Body)
	_ = ro.Body.Close()
	if ro.ContentRange != "" || ro.Length != int64(len(full)) || ro.Meta.Size != int64(len(full)) || !bytes.Equal(got, full) {
		t.Fatalf("upstream 200 must be non-partial: cr=%q len=%d metaSize=%d body=%q", ro.ContentRange, ro.Length, ro.Meta.Size, got)
	}

	// 2. Valid 206 Partial Content matching inclusive, clamped, open-ended, and suffix ranges.
	validCases := []struct {
		name string
		rng  ByteRange
		cr   string
		body []byte
	}{
		{name: "inclusive", rng: ByteRange{Start: 6, End: 15}, cr: "bytes 6-15/31", body: full[6:16]},
		{name: "clamped", rng: ByteRange{Start: 25, End: 999}, cr: "bytes 25-30/31", body: full[25:31]},
		{name: "open-ended", rng: ByteRange{Start: 20, End: -1}, cr: "bytes 20-30/31", body: full[20:31]},
		{name: "suffix", rng: ByteRange{Start: -5, End: -1}, cr: "bytes 26-30/31", body: full[26:31]},
	}
	for _, tc := range validCases {
		t.Run("valid_"+tc.name, func(t *testing.T) {
			next = mockResp{status: http.StatusPartialContent, contentRange: tc.cr, body: tc.body}
			ro, err := store.GetRange(ctx, "file.bin", tc.rng)
			if err != nil {
				t.Fatalf("GetRange(%s): %v", tc.name, err)
			}
			b, _ := io.ReadAll(ro.Body)
			_ = ro.Body.Close()
			if ro.ContentRange != tc.cr || ro.Length != int64(len(tc.body)) || ro.Meta.Size != 31 || !bytes.Equal(b, tc.body) {
				t.Fatalf("GetRange(%s) mismatch: cr=%q len=%d meta=%+v body=%q", tc.name, ro.ContentRange, ro.Length, ro.Meta, b)
			}
		})
	}

	// 3. Invalid / mismatched 206 Partial Content responses MUST be rejected!
	invalidCases := []struct {
		name string
		rng  ByteRange
		resp mockResp
	}{
		{
			name: "missing Content-Range",
			rng:  ByteRange{Start: 6, End: 15},
			resp: mockResp{status: http.StatusPartialContent, contentRange: "", body: full[6:16]},
		},
		{
			name: "unsatisfied Content-Range syntax",
			rng:  ByteRange{Start: 6, End: 15},
			resp: mockResp{status: http.StatusPartialContent, contentRange: "bytes */31", body: full[6:16]},
		},
		{
			name: "unknown total length",
			rng:  ByteRange{Start: 6, End: 15},
			resp: mockResp{status: http.StatusPartialContent, contentRange: "bytes 6-15/*", body: full[6:16]},
		},
		{
			name: "non-bytes unit",
			rng:  ByteRange{Start: 6, End: 15},
			resp: mockResp{status: http.StatusPartialContent, contentRange: "items 6-15/31", body: full[6:16]},
		},
		{
			name: "reversed span",
			rng:  ByteRange{Start: 6, End: 15},
			resp: mockResp{status: http.StatusPartialContent, contentRange: "bytes 15-6/31", body: full[6:16]},
		},
		{
			name: "end out of total",
			rng:  ByteRange{Start: 6, End: 15},
			resp: mockResp{status: http.StatusPartialContent, contentRange: "bytes 6-31/31", body: full[6:]},
		},
		{
			name: "mismatched slice range",
			rng:  ByteRange{Start: 6, End: 15},
			resp: mockResp{status: http.StatusPartialContent, contentRange: "bytes 0-9/31", body: full[0:10]},
		},
		{
			name: "mismatched Content-Length",
			rng:  ByteRange{Start: 6, End: 15},
			resp: mockResp{status: http.StatusPartialContent, contentRange: "bytes 6-15/31", body: full},
		},
	}
	for _, tc := range invalidCases {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			next = tc.resp
			ro, err := store.GetRange(ctx, "file.bin", tc.rng)
			if err == nil {
				if ro != nil && ro.Body != nil {
					_ = ro.Body.Close()
				}
				t.Fatalf("expected error for invalid 206 (%s), got ro=%+v", tc.name, ro)
			}
		})
	}
}
