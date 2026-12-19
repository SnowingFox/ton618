package blobstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

type s3LiveCreds struct {
	AccountID       string `json:"accountId"`
	Bucket          string `json:"bucket"`
	Endpoint        string `json:"endpoint"`
	Region          string `json:"region"`
	AccessKeyID     string `json:"accessKeyId"`
	SecretAccessKey string `json:"secretAccessKey"`
	SessionToken    string `json:"sessionToken"`
	ForcePathStyle  *bool  `json:"forcePathStyle,omitempty"`
}

// TestS3LiveCompatible exercises the S3Store driver end-to-end against any real S3-compatible
// server (MinIO, AWS S3, Cloudflare R2) when TON618_S3_LIVE_CREDS_FILE points to a 0600 JSON
// credentials file outside the repo. Skips cleanly during normal offline test runs.
func TestS3LiveCompatible(t *testing.T) {
	credsFile := strings.TrimSpace(os.Getenv("TON618_S3_LIVE_CREDS_FILE"))
	if credsFile == "" {
		t.Skip("set TON618_S3_LIVE_CREDS_FILE to run live S3-compatible integration tests")
	}
	runS3LiveSuite(t, credsFile, "")
}

// TestS3LiveCloudflareR2 exercises the S3Store driver end-to-end against a real Cloudflare R2
// bucket when TON618_R2_LIVE_CREDS_FILE points to a 0600 JSON credentials file outside the repo.
// Skips cleanly during normal offline unit test runs.
func TestS3LiveCloudflareR2(t *testing.T) {
	credsFile := strings.TrimSpace(os.Getenv("TON618_R2_LIVE_CREDS_FILE"))
	if credsFile == "" {
		t.Skip("set TON618_R2_LIVE_CREDS_FILE to run live Cloudflare R2 integration tests")
	}
	runS3LiveSuite(t, credsFile, "r2")
}

func runS3LiveSuite(t *testing.T, credsFile, expectedProvider string) {
	t.Helper()
	raw, err := os.ReadFile(credsFile)
	if err != nil {
		t.Fatalf("read creds file: %v", err)
	}
	var c s3LiveCreds
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatalf("parse creds file: %v", err)
	}

	forcePathStyle := true
	if c.ForcePathStyle != nil {
		forcePathStyle = *c.ForcePathStyle
	}
	prefix := "live-test-" + time.Now().UTC().Format("20060102-150405")
	store, err := NewS3Store(S3Config{
		AccountID:       c.AccountID,
		Endpoint:        c.Endpoint,
		Region:          c.Region,
		Bucket:          c.Bucket,
		KeyPrefix:       prefix,
		AccessKeyID:     c.AccessKeyID,
		SecretAccessKey: c.SecretAccessKey,
		SessionToken:    c.SessionToken,
		ForcePathStyle:  forcePathStyle,
		PartSizeBytes:   MinS3PartSizeBytes, // 5 MiB so a 6 MiB payload exercises real 2-part multipart
	})
	if err != nil {
		t.Fatalf("NewS3Store: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	// Always remove every test object created under our prefix.
	t.Cleanup(func() {
		cleanCtx, cleanCancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cleanCancel()
		if keys, listErr := store.List(cleanCtx, ""); listErr == nil {
			for _, k := range keys {
				_ = store.Delete(cleanCtx, k)
			}
		}
	})

	// 1. Health check (HeadBucket).
	health := store.Health(ctx)
	if !health.OK {
		t.Fatalf("Health failed: %s (provider=%s latency=%dms)", health.Error, health.Info.Provider, health.LatencyMS)
	}
	if health.Info.Driver != DriverS3 || !health.Info.Presignable {
		t.Fatalf("unexpected ProviderInfo: %+v", health.Info)
	}
	if expectedProvider != "" && health.Info.Provider != expectedProvider {
		t.Fatalf("Provider = %q, want %q", health.Info.Provider, expectedProvider)
	}
	t.Logf("Health OK: provider=%s region=%s latency=%dms", health.Info.Provider, health.Info.Region, health.LatencyMS)

	// 2. Small Put + Head + Get + Metadata.
	small := []byte("ton618 live S3/R2 integration test payload 0123456789!")
	n, err := store.Put(ctx, "docs/hello.txt", bytes.NewReader(small),
		WithContentType("text/plain; charset=utf-8"),
		WithCacheControl("private, max-age=300"),
		WithMetadata(map[string]string{"suite": "ton221"}),
	)
	if err != nil || n != int64(len(small)) {
		t.Fatalf("Put small: n=%d err=%v", n, err)
	}
	meta, err := store.Head(ctx, "docs/hello.txt")
	if err != nil {
		t.Fatalf("Head small: %v", err)
	}
	if meta.Size != int64(len(small)) || !strings.HasPrefix(meta.ContentType, "text/plain") ||
		meta.CacheControl != "private, max-age=300" || meta.Metadata["suite"] != "ton221" {
		t.Fatalf("unexpected Head meta: %+v", meta)
	}
	rc, err := store.Get(ctx, "docs/hello.txt")
	if err != nil {
		t.Fatalf("Get small: %v", err)
	}
	got, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || !bytes.Equal(got, small) {
		t.Fatalf("Get small mismatch: err=%v len=%d", err, len(got))
	}
	t.Logf("Put / Head / Get / Metadata OK")

	// 3. Content-addressed dedupe + immutable Cache-Control.
	caBytes := []byte("immutable-content-addressed-blob-v1")
	ca1, err := PutContentAddressed(ctx, store, "attachments/ws-live", bytes.NewReader(caBytes), 1024, WithContentType("image/png"))
	if err != nil || ca1.Deduplicated {
		t.Fatalf("PutContentAddressed 1: %+v err=%v", ca1, err)
	}
	caMeta, err := store.Head(ctx, ca1.Key)
	if err != nil {
		t.Fatalf("Head CA: %v", err)
	}
	if caMeta.CacheControl != ImmutableCacheControl || caMeta.ContentType != "image/png" {
		t.Fatalf("CA headers mismatch: ct=%q cc=%q", caMeta.ContentType, caMeta.CacheControl)
	}
	ca2, err := PutContentAddressed(ctx, store, "attachments/ws-live", bytes.NewReader(caBytes), 1024)
	if err != nil || !ca2.Deduplicated || ca2.Key != ca1.Key {
		t.Fatalf("PutContentAddressed 2 dedupe failed: %+v err=%v", ca2, err)
	}
	t.Logf("PutContentAddressed + dedupe + immutable Cache-Control OK")

	// 4. Range GETs (prefix, middle, open-ended, suffix, out-of-bounds 416).
	rangeCases := []struct {
		name    string
		rng     ByteRange
		want    []byte
		wantErr error
	}{
		{"prefix", ByteRange{0, 5}, small[:6], nil},
		{"middle", ByteRange{7, 10}, small[7:11], nil},
		{"open-end", ByteRange{len64(small) - 10, -1}, small[len(small)-10:], nil},
		{"suffix", ByteRange{-11, -1}, small[len(small)-11:], nil},
		{"oob", ByteRange{99999, 100005}, nil, ErrInvalidRange},
	}
	for _, tc := range rangeCases {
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
		gotSlice, readErr := io.ReadAll(ro.Body)
		_ = ro.Body.Close()
		if readErr != nil || !bytes.Equal(gotSlice, tc.want) {
			t.Fatalf("GetRange(%s): err=%v got=%q want=%q", tc.name, readErr, gotSlice, tc.want)
		}
	}
	t.Logf("GetRange (prefix/middle/open/suffix/416) OK")

	// 5. Presigned GET URL fetched via unauthenticated HTTP client with response overrides.
	signedURL, err := store.PresignGet(ctx, "docs/hello.txt", PresignOptions{
		TTL:                2 * time.Minute,
		ContentType:        "application/octet-stream",
		ContentDisposition: `attachment; filename="s3-download.txt"`,
	})
	if err != nil {
		t.Fatalf("PresignGet: %v", err)
	}
	plainClient := &http.Client{Timeout: 30 * time.Second}
	presignResp, err := plainClient.Get(signedURL)
	if err != nil {
		t.Fatalf("GET presigned URL: %v", err)
	}
	presignBody, err := io.ReadAll(presignResp.Body)
	_ = presignResp.Body.Close()
	if err != nil || presignResp.StatusCode != http.StatusOK || !bytes.Equal(presignBody, small) {
		t.Fatalf("presigned GET failed: status=%d err=%v bodyLen=%d", presignResp.StatusCode, err, len(presignBody))
	}
	if gotCD := presignResp.Header.Get("Content-Disposition"); !strings.Contains(gotCD, "s3-download.txt") {
		t.Fatalf("presigned Content-Disposition not honored: %q", gotCD)
	}
	if gotCT := presignResp.Header.Get("Content-Type"); gotCT != "application/octet-stream" {
		t.Fatalf("presigned Content-Type not honored: %q", gotCT)
	}
	t.Logf("PresignGet + unauthenticated fetch + response overrides OK")

	// 6. Real Streaming Multipart Upload (> 5 MiB: 6 MiB payload via unseekable pipe -> 2 parts).
	const multipartBytes = 6 * 1024 * 1024
	bigData := make([]byte, multipartBytes)
	if _, err := rand.Read(bigData); err != nil {
		t.Fatalf("rand.Read: %v", err)
	}
	wantSum := sha256.Sum256(bigData)

	pr, pw := io.Pipe()
	go func() {
		_, writeErr := pw.Write(bigData)
		_ = pw.CloseWithError(writeErr)
	}()
	mpWritten, err := store.Put(ctx, "big/multipart-6mb.bin", pr,
		WithContentType("application/octet-stream"),
		WithCacheControl(ImmutableCacheControl),
	)
	if err != nil || mpWritten != multipartBytes {
		t.Fatalf("Multipart Put 6 MiB: written=%d err=%v", mpWritten, err)
	}
	mpMeta, err := store.Head(ctx, "big/multipart-6mb.bin")
	if err != nil || mpMeta.Size != multipartBytes {
		t.Fatalf("Multipart Head: meta=%+v err=%v", mpMeta, err)
	}
	mpRC, err := store.Get(ctx, "big/multipart-6mb.bin")
	if err != nil {
		t.Fatalf("Multipart Get: %v", err)
	}
	hasher := sha256.New()
	gotN, err := io.Copy(hasher, mpRC)
	_ = mpRC.Close()
	if err != nil || gotN != multipartBytes {
		t.Fatalf("Multipart Get read: n=%d err=%v", gotN, err)
	}
	if hex.EncodeToString(hasher.Sum(nil)) != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("Multipart round-trip SHA-256 mismatch!")
	}
	t.Logf("Streaming Multipart Upload (6 MiB, 2 parts) + SHA-256 verify OK")

	// 7. LocalFS -> S3 Migration (first run copies, second run skips all).
	localSrc, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := PutContentAddressed(ctx, localSrc, "migrated/ws-live", strings.NewReader("migrated-blob-1"), 1024); err != nil {
		t.Fatal(err)
	}
	if _, err := PutContentAddressed(ctx, localSrc, "migrated/ws-live", strings.NewReader("migrated-blob-2"), 1024); err != nil {
		t.Fatal(err)
	}
	mig1, err := Migrate(ctx, localSrc, store, MigrateOptions{Prefix: "migrated/", VerifySHA256: true, Concurrency: 2})
	if err != nil || mig1.CopiedKeys != 2 || mig1.SkippedKeys != 0 {
		t.Fatalf("Migrate 1 failed: %+v err=%v", mig1, err)
	}
	mig2, err := Migrate(ctx, localSrc, store, MigrateOptions{Prefix: "migrated/", Concurrency: 2})
	if err != nil || mig2.CopiedKeys != 0 || mig2.SkippedKeys != 2 {
		t.Fatalf("Migrate 2 (idempotent) failed: %+v err=%v", mig2, err)
	}
	t.Logf("LocalFS -> S3 Migrate + idempotent re-run OK")

	// 8. List & Delete verification.
	keys, err := store.List(ctx, "")
	if err != nil || len(keys) < 5 {
		t.Fatalf("List: len=%d keys=%v err=%v", len(keys), keys, err)
	}
	if err := store.Delete(ctx, "docs/hello.txt"); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if ok, err := store.Exists(ctx, "docs/hello.txt"); err != nil || ok {
		t.Fatalf("Exists after Delete = %v, %v", ok, err)
	}
	if _, err := store.Get(ctx, "docs/hello.txt"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("Get after Delete: err=%v want ErrNotFound", err)
	}
	if err := store.Delete(ctx, "docs/hello.txt"); err != nil {
		t.Fatalf("idempotent Delete: %v", err)
	}
	t.Logf("List & Delete OK (%d objects listed before cleanup)", len(keys))
}

func len64(b []byte) int64 { return int64(len(b)) }
