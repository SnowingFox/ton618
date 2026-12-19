package blobstore

import (
	"bytes"
	"context"
	"fmt"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrateLocalToS3IdempotentAndResumable(t *testing.T) {
	ctx := context.Background()
	local, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	// Seed local store with a content-addressed attachment, a checkpoint blob, and a legacy attachment.
	caRes, err := PutContentAddressed(ctx, local, "attachments/ws-1", strings.NewReader("same-image-bytes"), 1024)
	if err != nil {
		t.Fatal(err)
	}
	cpHash, err := PutContent(ctx, local, []byte("checkpoint-file-bytes"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := local.Put(ctx, "attachments/ws-1/att-legacy", strings.NewReader("legacy-bytes")); err != nil {
		t.Fatal(err)
	}

	creds := s3Credentials{AccessKeyID: "AK", SecretAccessKey: "SK"}
	fake := newFakeS3Server("mig-bucket", "auto", creds)
	ts := httptest.NewServer(fake)
	defer ts.Close()

	remote, err := NewS3Store(S3Config{
		Endpoint:        ts.URL,
		Region:          "auto",
		Bucket:          "mig-bucket",
		AccessKeyID:     creds.AccessKeyID,
		SecretAccessKey: creds.SecretAccessKey,
		ForcePathStyle:  true,
		HTTPClient:      ts.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. Dry-run plans all 3 keys with 0 PUTs.
	dryRep, err := Migrate(ctx, local, remote, MigrateOptions{DryRun: true, Concurrency: 2})
	if err != nil {
		t.Fatalf("dry-run migrate: %v", err)
	}
	if dryRep.TotalKeys != 3 || dryRep.PlannedKeys != 3 || dryRep.CopiedKeys != 0 || fake.putCount != 0 {
		t.Fatalf("unexpected dry-run report: %+v putCount=%d", dryRep, fake.putCount)
	}

	// 2. Real migration with state file + sha256 verification.
	stateFile := filepath.Join(t.TempDir(), "migrate.state")
	rep1, err := Migrate(ctx, local, remote, MigrateOptions{
		Concurrency:  2,
		VerifySHA256: true,
		StateFile:    stateFile,
	})
	if err != nil {
		t.Fatalf("migrate 1: %v", err)
	}
	if rep1.TotalKeys != 3 || rep1.CopiedKeys != 3 || rep1.SkippedKeys != 0 || fake.putCount != 3 {
		t.Fatalf("unexpected migrate 1 report: %+v putCount=%d", rep1, fake.putCount)
	}

	// Verify content-addressed object got ImmutableCacheControl on S3.
	caMeta, err := remote.Head(ctx, caRes.Key)
	if err != nil || caMeta.CacheControl != ImmutableCacheControl {
		t.Fatalf("remote CA meta mismatch: %+v err=%v", caMeta, err)
	}
	cpMeta, err := remote.Head(ctx, BlobKey(cpHash))
	if err != nil || cpMeta.CacheControl != ImmutableCacheControl {
		t.Fatalf("remote CP meta mismatch: %+v err=%v", cpMeta, err)
	}

	// 3. Resume with the SAME state file: skips all 3 with ZERO remote HEAD and ZERO remote PUT!
	headsBefore := fake.headCount
	putsBefore := fake.putCount
	rep2, err := Migrate(ctx, local, remote, MigrateOptions{
		Concurrency: 2,
		StateFile:   stateFile,
	})
	if err != nil {
		t.Fatalf("migrate 2 (resume): %v", err)
	}
	if rep2.SkippedKeys != 3 || rep2.CopiedKeys != 0 || fake.headCount != headsBefore || fake.putCount != putsBefore {
		t.Fatalf("resume should do 0 HEAD & 0 PUT: rep=%+v heads %d->%d puts %d->%d",
			rep2, headsBefore, fake.headCount, putsBefore, fake.putCount)
	}

	// 4. Idempotent re-run WITHOUT state file: checks remote Exists and skips all 3 with 0 PUTs!
	rep3, err := Migrate(ctx, local, remote, MigrateOptions{Concurrency: 2})
	if err != nil {
		t.Fatalf("migrate 3 (idempotent): %v", err)
	}
	if rep3.SkippedKeys != 3 || rep3.CopiedKeys != 0 || fake.putCount != putsBefore {
		t.Fatalf("idempotent run should do 0 PUT: rep=%+v puts %d->%d", rep3, putsBefore, fake.putCount)
	}

	// 5. Corrupt content-addressed blob is rejected when VerifySHA256=true!
	badKey := ContentKey("attachments/ws-1", strings.Repeat("a", 64))
	if _, err := local.Put(ctx, badKey, bytes.NewReader([]byte("corrupt"))); err != nil {
		t.Fatal(err)
	}
	repBad, err := Migrate(ctx, local, remote, MigrateOptions{VerifySHA256: true, StateFile: stateFile})
	if err == nil || repBad.FailedKeys != 1 {
		t.Fatalf("expected VerifySHA256 failure on corrupt blob, got rep=%+v err=%v", repBad, err)
	}
	if ok, _ := remote.Exists(ctx, badKey); ok {
		t.Fatalf("corrupt blob must not be uploaded to remote")
	}
	_ = local.Delete(ctx, badKey)

	// 6. --delete-source refuses to delete source if destination has mismatched size!
	if _, err := local.Put(ctx, "legacy/mismatch.bin", strings.NewReader("full-original-content")); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.Put(ctx, "legacy/mismatch.bin", strings.NewReader("trunc")); err != nil {
		t.Fatal(err)
	}
	repMismatch, err := Migrate(ctx, local, remote, MigrateOptions{
		Prefix:       "legacy/",
		DeleteSource: true,
		Concurrency:  2,
	})
	if err == nil || repMismatch.FailedKeys != 1 || repMismatch.DeletedKeys != 0 {
		t.Fatalf("expected size-mismatch error without deleting source, got rep=%+v err=%v", repMismatch, err)
	}
	if ok, _ := local.Exists(ctx, "legacy/mismatch.bin"); !ok {
		t.Fatalf("source file must be preserved when destination size mismatches")
	}
	_ = local.Delete(ctx, "legacy/mismatch.bin")

	// 7. --state-file followed by --state-file --delete-source verifies dst and deletes all 3 local copies,
	// and concurrent OnProgress writes to an unsynchronized bytes.Buffer without racing.
	var progressBuf bytes.Buffer
	repDel, err := Migrate(ctx, local, remote, MigrateOptions{
		Concurrency:  8,
		StateFile:    stateFile,
		DeleteSource: true,
		VerifySHA256: true,
		OnProgress: func(p MigrateProgress) {
			fmt.Fprintf(&progressBuf, "%d/%d %s %s\n", p.Done, p.Total, p.Action, p.Key)
		},
	})
	if err != nil {
		t.Fatalf("migrate --state-file --delete-source failed: %v (rep=%+v)", err, repDel)
	}
	if repDel.DeletedKeys != 3 || repDel.FailedKeys != 0 {
		t.Fatalf("expected 3 deleted source files, got %+v", repDel)
	}
	remaining, err := local.List(ctx, "")
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected local store empty after verified delete-source, got %v err=%v", remaining, err)
	}
	if progressBuf.Len() == 0 {
		t.Fatalf("expected OnProgress output")
	}
}
