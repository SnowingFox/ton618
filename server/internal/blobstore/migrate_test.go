package blobstore

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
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

func TestMigrateRejectsAliasedAndNestedLocalRoots(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	srcDir := filepath.Join(parent, "src")
	src, err := NewLocalFS(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := src.Put(ctx, "attachments/ws-1/att-only", strings.NewReader("precious-bytes")); err != nil {
		t.Fatal(err)
	}

	aliasDir := filepath.Join(parent, "src-alias")
	if err := os.Symlink(srcDir, aliasDir); err != nil {
		t.Fatal(err)
	}
	aliasStore, err := NewLocalFS(aliasDir)
	if err != nil {
		t.Fatal(err)
	}

	nestedDstDir := filepath.Join(srcDir, "sub")
	nestedDst, err := NewLocalFS(nestedDstDir)
	if err != nil {
		t.Fatal(err)
	}

	parentStore, err := NewLocalFS(parent)
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name string
		s, d Store
	}{
		{name: "same store", s: src, d: src},
		{name: "symlink alias dst", s: src, d: aliasStore},
		{name: "symlink alias src", s: aliasStore, d: src},
		{name: "dst inside src", s: src, d: nestedDst},
		{name: "src inside dst", s: src, d: parentStore},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep, err := Migrate(ctx, tc.s, tc.d, MigrateOptions{DeleteSource: true, VerifySHA256: true})
			if err == nil {
				t.Fatalf("expected error for %s, got nil (rep=%+v)", tc.name, rep)
			}
			if rep.DeletedKeys != 0 {
				t.Fatalf("expected 0 deleted keys for %s, got %+v", tc.name, rep)
			}
			ok, err := src.Exists(ctx, "attachments/ws-1/att-only")
			if err != nil || !ok {
				t.Fatalf("source object must remain intact after rejected migration (%s): ok=%v err=%v", tc.name, ok, err)
			}
		})
	}
}

func TestMigrateLegacyEqualLengthDifferentBytesRefusesDelete(t *testing.T) {
	ctx := context.Background()
	local, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	creds := s3Credentials{AccessKeyID: "AK", SecretAccessKey: "SK"}
	fake := newFakeS3Server("legacy-bucket", "auto", creds)
	ts := httptest.NewServer(fake)
	defer ts.Close()

	remote, err := NewS3Store(S3Config{
		Endpoint:        ts.URL,
		Region:          "auto",
		Bucket:          "legacy-bucket",
		AccessKeyID:     creds.AccessKeyID,
		SecretAccessKey: creds.SecretAccessKey,
		ForcePathStyle:  true,
		HTTPClient:      ts.Client(),
	})
	if err != nil {
		t.Fatal(err)
	}

	const legacyKey = "attachments/ws-1/att-legacy-eqlen"
	srcBytes := []byte("AAAA-original-16")
	badDstBytes := []byte("BBBB-corrupt!-16")
	if len(srcBytes) != len(badDstBytes) {
		t.Fatalf("test setup requires equal lengths")
	}
	if _, err := local.Put(ctx, legacyKey, bytes.NewReader(srcBytes)); err != nil {
		t.Fatal(err)
	}
	if _, err := remote.Put(ctx, legacyKey, bytes.NewReader(badDstBytes)); err != nil {
		t.Fatal(err)
	}

	// 1. Existing-in-destination path with DeleteSource + VerifySHA256 must fail closed and keep source.
	repExisting, err := Migrate(ctx, local, remote, MigrateOptions{
		DeleteSource: true,
		VerifySHA256: true,
	})
	if err == nil || repExisting.FailedKeys != 1 || repExisting.DeletedKeys != 0 {
		t.Fatalf("expected sha256 mismatch failure for equal-length legacy key, got rep=%+v err=%v", repExisting, err)
	}
	rc, err := local.Get(ctx, legacyKey)
	if err != nil {
		t.Fatalf("source legacy key must be preserved: %v", err)
	}
	gotSrc, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !bytes.Equal(gotSrc, srcBytes) {
		t.Fatalf("source legacy bytes changed: %q", gotSrc)
	}

	// 2. Resumed state-file path must also verify both source and destination SHA-256 before deleting.
	stateFile := filepath.Join(t.TempDir(), "resume.state")
	// First run without --delete-source records the existing key in a bound state file.
	if _, err := Migrate(ctx, local, remote, MigrateOptions{
		StateFile:    stateFile,
		VerifySHA256: true,
	}); err != nil {
		t.Fatalf("seed state file: %v", err)
	}
	repResumed, err := Migrate(ctx, local, remote, MigrateOptions{
		StateFile:    stateFile,
		DeleteSource: true,
		VerifySHA256: true,
	})
	if err == nil || repResumed.FailedKeys != 1 || repResumed.DeletedKeys != 0 {
		t.Fatalf("resumed equal-length legacy key must fail closed, got rep=%+v err=%v", repResumed, err)
	}
	if ok, _ := local.Exists(ctx, legacyKey); !ok {
		t.Fatalf("source legacy key must be preserved when resumed dst bytes differ")
	}

	// 3. Once destination holds matching bytes, DeleteSource + VerifySHA256 succeeds and deletes source.
	if _, err := remote.Put(ctx, legacyKey, bytes.NewReader(srcBytes)); err != nil {
		t.Fatal(err)
	}
	repOK, err := Migrate(ctx, local, remote, MigrateOptions{
		StateFile:    stateFile,
		DeleteSource: true,
		VerifySHA256: true,
	})
	if err != nil || repOK.DeletedKeys != 1 || repOK.FailedKeys != 0 {
		t.Fatalf("expected verified legacy delete to succeed, got rep=%+v err=%v", repOK, err)
	}
	if ok, _ := local.Exists(ctx, legacyKey); ok {
		t.Fatalf("expected source legacy key deleted after matching sha256 verification")
	}
}

func TestMigrateCheckpointStateBindingAndLegacyRevalidation(t *testing.T) {
	ctx := context.Background()
	parent := t.TempDir()
	srcDir := filepath.Join(parent, "src")
	local, err := NewLocalFS(srcDir)
	if err != nil {
		t.Fatal(err)
	}
	const key = "attachments/ws-1/att-checkpoint"
	payload := []byte("checkpoint-payload-bytes")
	if _, err := local.Put(ctx, key, bytes.NewReader(payload)); err != nil {
		t.Fatal(err)
	}

	creds := s3Credentials{AccessKeyID: "AK", SecretAccessKey: "SK"}
	fakeA := newFakeS3Server("bucket-a", "auto", creds)
	tsA := httptest.NewServer(fakeA)
	defer tsA.Close()

	fakeB := newFakeS3Server("bucket-b", "auto", creds)
	tsB := httptest.NewServer(fakeB)
	defer tsB.Close()

	newS3 := func(ts *httptest.Server, bucket, prefix string) *S3Store {
		t.Helper()
		st, err := NewS3Store(S3Config{
			Endpoint:        ts.URL,
			Region:          "auto",
			Bucket:          bucket,
			KeyPrefix:       prefix,
			AccessKeyID:     creds.AccessKeyID,
			SecretAccessKey: creds.SecretAccessKey,
			ForcePathStyle:  true,
			HTTPClient:      ts.Client(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return st
	}

	dstA := newS3(tsA, "bucket-a", "")
	dstAPrefix := newS3(tsA, "bucket-a", "v2")
	dstB := newS3(tsB, "bucket-b", "")

	// 1. Copy to bucket A with a bound state file.
	stateFile := filepath.Join(t.TempDir(), "bound.state")
	rep1, err := Migrate(ctx, local, dstA, MigrateOptions{StateFile: stateFile, VerifySHA256: true})
	if err != nil || rep1.CopiedKeys != 1 {
		t.Fatalf("migrate to bucket A failed: rep=%+v err=%v", rep1, err)
	}

	// 2. Reusing stateFile against empty bucket B MUST fail with a mismatch error (never silently skip!).
	if repB, err := Migrate(ctx, local, dstB, MigrateOptions{StateFile: stateFile}); err == nil {
		t.Fatalf("expected mismatch error reusing bucket-a state file for bucket-b, got rep=%+v", repB)
	}
	if ok, _ := dstB.Exists(ctx, key); ok {
		t.Fatalf("mismatched state file must fail before writing to bucket B")
	}

	// 3. Reusing stateFile against bucket A with a different KeyPrefix MUST also fail!
	if repPref, err := Migrate(ctx, local, dstAPrefix, MigrateOptions{StateFile: stateFile}); err == nil {
		t.Fatalf("expected mismatch error reusing state file with changed destination prefix, got rep=%+v", repPref)
	}

	// 4. Reusing stateFile with a different source directory MUST fail!
	otherSrc, err := NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if repSrc, err := Migrate(ctx, otherSrc, dstA, MigrateOptions{StateFile: stateFile}); err == nil {
		t.Fatalf("expected mismatch error reusing state file with different source dir, got rep=%+v", repSrc)
	}

	// 5. Reusing stateFile with a symlinked parent path to the SAME source dir and SAME bucket A succeeds (0 HEAD, 0 PUT).
	parentLink := filepath.Join(t.TempDir(), "parent-link")
	if err := os.Symlink(parent, parentLink); err != nil {
		t.Fatal(err)
	}
	localViaLink, err := NewLocalFS(filepath.Join(parentLink, "src"))
	if err != nil {
		t.Fatal(err)
	}
	headsBefore := fakeA.headCount
	putsBefore := fakeA.putCount
	repResume, err := Migrate(ctx, localViaLink, dstA, MigrateOptions{StateFile: stateFile})
	if err != nil || repResume.SkippedKeys != 1 || fakeA.headCount != headsBefore || fakeA.putCount != putsBefore {
		t.Fatalf("expected fast resume via canonicalized symlinked source: rep=%+v err=%v heads %d->%d puts %d->%d",
			repResume, err, headsBefore, fakeA.headCount, putsBefore, fakeA.putCount)
	}

	// 6. Legacy headerless state file:
	//    (a) against empty bucket B -> revalidates, sees key missing, copies instead of silently skipping!
	legacyState := filepath.Join(t.TempDir(), "legacy.state")
	if err := os.WriteFile(legacyState, []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repLegB, err := Migrate(ctx, local, dstB, MigrateOptions{StateFile: legacyState, VerifySHA256: true})
	if err != nil || repLegB.CopiedKeys != 1 || repLegB.SkippedKeys != 0 {
		t.Fatalf("legacy state against empty bucket B should copy missing key, got rep=%+v err=%v", repLegB, err)
	}
	if ok, _ := dstB.Exists(ctx, key); !ok {
		t.Fatalf("expected key copied to bucket B when absent despite legacy state file")
	}

	//    (b) against bucket B now holding valid bytes -> revalidates hash and skips with 0 PUTs!
	putsB := fakeB.putCount
	repLegB2, err := Migrate(ctx, local, dstB, MigrateOptions{StateFile: legacyState, VerifySHA256: true})
	if err != nil || repLegB2.SkippedKeys != 1 || repLegB2.CopiedKeys != 0 || fakeB.putCount != putsB {
		t.Fatalf("legacy state against populated matching bucket B should skip with 0 PUTs, got rep=%+v err=%v puts %d->%d",
			repLegB2, err, putsB, fakeB.putCount)
	}

	//    (c) against bucket B with equal-length corrupted bytes -> revalidation fails closed!
	corrupt := bytes.Repeat([]byte("Z"), len(payload))
	if _, err := dstB.Put(ctx, key, bytes.NewReader(corrupt)); err != nil {
		t.Fatal(err)
	}
	repLegCorrupt, err := Migrate(ctx, local, dstB, MigrateOptions{StateFile: legacyState, VerifySHA256: true})
	if err == nil || repLegCorrupt.FailedKeys != 1 || repLegCorrupt.SkippedKeys != 0 {
		t.Fatalf("legacy state revalidation must fail on corrupted dst bytes, got rep=%+v err=%v", repLegCorrupt, err)
	}
}
