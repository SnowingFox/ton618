package checkpoint_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/checkpoint"
	"github.com/SnowingFox/ton618/server/internal/machineexec"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const stagedPatch = `diff --git a/a.txt b/a.txt
index 1111111..2222222 100644
--- a/a.txt
+++ b/a.txt
@@ -1,2 +1,2 @@
 one
-two
+TWO
diff --git a/old.txt b/old.txt
deleted file mode 100644
index 3333333..0000000
--- a/old.txt
+++ /dev/null
@@ -1 +0,0 @@
-gone
`

// unstagedPatch touches a.txt again (counted once) and b.txt; its content has a line that looks
// like a header but is a removed line.
const unstagedPatch = `diff --git a/a.txt b/a.txt
index 2222222..4444444 100644
--- a/a.txt
+++ b/a.txt
@@ -2 +2,2 @@
 TWO
+five
diff --git a/b.txt b/b.txt
index 5555555..6666666 100644
--- a/b.txt
+++ b/b.txt
@@ -1 +1 @@
-diff --git a/fake b/fake
+alpha
`

func summaryFixtureTar(t *testing.T, session string) []byte {
	return buildTar(t, []tarEntry{
		{name: "cp/"}, {name: "cp/version", body: "1"},
		{name: "cp/repos/0/path", body: "/workspace/app"},
		{name: "cp/repos/0/kind", body: "main"},
		{name: "cp/repos/0/head", body: "head0"},
		{name: "cp/repos/0/branch", body: "main"},
		{name: "cp/repos/0/remote", body: "https://github.com/acme/app.git"},
		{name: "cp/repos/0/upstream", body: "origin/main"},
		{name: "cp/repos/0/base", body: "base0\n"},
		{name: "cp/repos/0/unpushed_count", body: "3\n"},
		{name: "cp/repos/0/refs", body: "head0 refs/heads/main\n"},
		{name: "cp/repos/0/bundle", body: "BUNDLE"},
		{name: "cp/repos/0/staged.patch", body: stagedPatch},
		{name: "cp/repos/0/unstaged.patch", body: unstagedPatch},
		{name: "cp/repos/0/skipped", body: "3000000\t/workspace/app/big.bin\n"},
		{name: "cp/repos/1/path", body: "/workspace/.ton618/worktrees/app/wt"},
		{name: "cp/repos/1/kind", body: "worktree"},
		{name: "cp/repos/1/worktree_of", body: "/workspace/app"},
		{name: "cp/repos/1/head", body: "wthead"},
		{name: "cp/repos/1/branch", body: "wt"},
		{name: "cp/repos/1/base", body: "base0"},
		{name: "cp/repos/1/unpushed_count", body: "2"},
		{name: "cp/scratch.skipped", body: "5000000\t/workspace/scratch/huge.log\n"},
		{name: "workspace/app/notes.txt", body: "notes"},
		{name: "workspace/app/dup.txt", body: "notes"}, // same content: stored once in the object
		{name: "workspace/app/tools/run.sh", body: "#!/bin/sh", mode: 0o755},
		{name: "workspace/app/link", link: "notes.txt"},
		{name: "workspace/.ton618/worktrees/app/wt/new.txt", body: "wt file"},
		{name: "workspace/.ton618/claude/projects/p/s.jsonl", body: session},
		{name: "workspace/scratch/todo.md", body: "todo"},
		{name: "workspace/notes.md", body: "top"},
	})
}

type svcEnv struct {
	svc   *checkpoint.Service
	store *memStore
	blobs *blobstore.LocalFS
	ft    *fakeTarget
	sink  *recSink
	now   time.Time
}

func newSvcEnv(t *testing.T, stdout []byte) *svcEnv {
	t.Helper()
	e := &svcEnv{store: newMemStore(), blobs: newBlobs(t), ft: &fakeTarget{stdout: stdout}, sink: &recSink{},
		now: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	e.svc = checkpoint.NewService(e.store, e.blobs, machineexec.Func(func(context.Context, machines.Machine) (target.ExecutionTarget, error) {
		return e.ft, nil
	}), checkpoint.Options{Telemetry: e.sink, Now: func() time.Time { return e.now }, TempDir: t.TempDir()})
	return e
}

func objectEntries(t *testing.T, blobs blobstore.Store, key string) map[string]tarEntry {
	t.Helper()
	rc, err := blobs.Get(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	zr, err := zstd.NewReader(rc)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	return readTar(t, zr)
}

func TestCaptureV2WritesOneObjectWithSummary(t *testing.T) {
	ctx := context.Background()
	e := newSvcEnv(t, summaryFixtureTar(t, "{}\n"))
	m := machines.Machine{ID: "m1", ThreadID: "thread-1", WorkspaceID: "default", Generation: 2, Metadata: map[string]string{"envVersion": "7"}}

	cp, err := e.svc.Capture(ctx, m, machines.CheckpointReasonTurn)
	if err != nil {
		t.Fatal(err)
	}
	wantKey := fmt.Sprintf("ckpt/thread-1/%013d-%s.tar.zst", e.now.UnixMilli(), cp.ContentHash[:12])
	if cp.Format != 2 || cp.ObjectKey != wantKey || cp.ThreadID != "thread-1" || cp.Reason != "turn" || cp.Status != "committed" {
		t.Fatalf("cp = %+v (want key %s)", cp, wantKey)
	}
	if cp.BaseCommit != "base0" || cp.EnvVersion != 7 {
		t.Fatalf("base/env = %q %d", cp.BaseCommit, cp.EnvVersion)
	}
	keys, _ := e.blobs.List(ctx, "")
	if len(keys) != 1 || keys[0] != wantKey {
		t.Fatalf("stored keys = %v", keys)
	}
	info, _ := e.blobs.ListInfo(ctx, "ckpt/")
	if cp.SizeBytes != info[0].Size || cp.FileCount != 8 {
		t.Fatalf("size %d (object %d), files %d", cp.SizeBytes, info[0].Size, cp.FileCount)
	}

	s := cp.Summary
	if s == nil || len(s.Repos) != 2 {
		t.Fatalf("summary = %+v", s)
	}
	app, wt := s.Repos[0], s.Repos[1]
	if app.Path != "/workspace/app" || app.Branch != "main" || app.Head != "head0" || app.UnpushedCommits != 3 || app.ChangedFiles != 3 || app.UntrackedFiles != 4 {
		t.Fatalf("app summary = %+v", app)
	}
	if wt.UnpushedCommits != 2 || wt.ChangedFiles != 0 || wt.UntrackedFiles != 1 {
		t.Fatalf("worktree summary = %+v", wt)
	}
	if s.WorkspaceFiles != 2 || s.SessionBytes != 3 || s.SkippedFiles != 2 {
		t.Fatalf("summary totals = %+v", s)
	}
	if exp := e.store.threadExpiry("thread-1"); exp == nil || !exp.Equal(e.now.Add(7*24*time.Hour)) {
		t.Fatalf("thread checkpoint expiry = %v", exp)
	}

	// The object: manifest.json first, then every distinct blob once.
	entries := objectEntries(t, e.blobs, cp.ObjectKey)
	var man checkpoint.Manifest
	if err := json.Unmarshal([]byte(entries["manifest.json"].body), &man); err != nil {
		t.Fatal(err)
	}
	if man.Version != 2 || man.ThreadID != "thread-1" || man.MachineID != "m1" || len(man.Repos) != 2 || man.Repos[0].Base != "base0" {
		t.Fatalf("manifest = %+v", man)
	}
	if entries["blobs/"+sha("notes")].body != "notes" || entries["blobs/"+sha(stagedPatch)].body != stagedPatch {
		t.Fatalf("object entries: %v", keysOf(entries))
	}
	// manifest + bundle, 2 patches, notes (notes.txt and dup.txt share it), run.sh, new.txt,
	// s.jsonl, todo.md, notes.md; the symlink has no blob.
	if len(entries) != 1+9 {
		t.Fatalf("object has %d entries: %v", len(entries), keysOf(entries))
	}
	if loaded, err := e.svc.LoadManifest(ctx, cp); err != nil || loaded.Repos[0].UnpushedCommits != 3 {
		t.Fatalf("LoadManifest = %+v %v", loaded.Repos, err)
	}
}

func keysOf(m map[string]tarEntry) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func TestCaptureV2RestoreRoundTrip(t *testing.T) {
	ctx := context.Background()
	e := newSvcEnv(t, summaryFixtureTar(t, "{\"s\":1}\n"))
	m := machines.Machine{ID: "m1", ThreadID: "t1", Generation: 1}
	cp, err := e.svc.Capture(ctx, m, "manual")
	if err != nil {
		t.Fatal(err)
	}
	// A new sandbox of the same thread restores it.
	m2 := machines.Machine{ID: "m2", ThreadID: "t1", Generation: 1}
	latest, ok := e.svc.Latest(ctx, machines.CheckpointKey(m2))
	if !ok || latest.ID != cp.ID {
		t.Fatalf("latest = %+v %v", latest, ok)
	}
	e.ft.stdin.Reset()
	if err := e.svc.Restore(ctx, m2, latest); err != nil {
		t.Fatal(err)
	}
	got := readTar(t, bytes.NewReader(e.ft.stdin.Bytes()))
	want := map[string]string{
		"cp/version":                              "1",
		"cp/repos/0/path":                         "/workspace/app",
		"cp/repos/0/head":                         "head0",
		"cp/repos/0/base":                         "base0",
		"cp/repos/0/bundle":                       "BUNDLE",
		"cp/repos/0/staged.patch":                 stagedPatch,
		"cp/repos/0/unstaged.patch":               unstagedPatch,
		"cp/repos/1/kind":                         "worktree",
		"cp/repos/1/base":                         "base0",
		"files/app/notes.txt":                     "notes",
		"files/app/dup.txt":                       "notes",
		"files/app/tools/run.sh":                  "#!/bin/sh",
		"files/.ton618/worktrees/app/wt/new.txt":  "wt file",
		"files/.ton618/claude/projects/p/s.jsonl": "{\"s\":1}\n",
		"files/scratch/todo.md":                   "todo",
		"files/notes.md":                          "top",
	}
	for name, body := range want {
		if e, ok := got[name]; !ok || e.body != body {
			t.Fatalf("%s = %q (present %v), want %q", name, e.body, ok, body)
		}
	}
	if got["files/app/tools/run.sh"].mode != 0o755 || got["files/app/link"].link != "notes.txt" {
		t.Fatalf("modes/links: %+v %+v", got["files/app/tools/run.sh"], got["files/app/link"])
	}
}

func TestCaptureV2UnchangedWritesNothing(t *testing.T) {
	ctx := context.Background()
	e := newSvcEnv(t, summaryFixtureTar(t, "{}\n"))
	m := machines.Machine{ID: "m1", ThreadID: "t1", Generation: 1}
	cp1, err := e.svc.Capture(ctx, m, "turn")
	if err != nil {
		t.Fatal(err)
	}
	// Same content later, on another sandbox and generation of the same thread.
	e.now = e.now.Add(time.Hour)
	cp2, err := e.svc.Capture(ctx, machines.Machine{ID: "m2", ThreadID: "t1", Generation: 5}, "idle")
	if err != nil || cp2.ID != cp1.ID {
		t.Fatalf("unchanged capture: %+v %v", cp2, err)
	}
	if keys, _ := e.blobs.List(ctx, ""); len(keys) != 1 {
		t.Fatalf("unchanged capture wrote an object: %v", keys)
	}
	if rows, _ := e.svc.List(ctx, "t1", 10); len(rows) != 1 {
		t.Fatalf("rows = %d", len(rows))
	}
}

func TestCaptureV2SupersedesV1AndKeepsSharedBlobs(t *testing.T) {
	ctx := context.Background()
	e := newSvcEnv(t, fixtureTar(t, "{\"v\":2}\n"))
	// A format-1 checkpoint of thread t1: blobs in the shared store and a JSON manifest.
	man, err := checkpoint.ParseCaptureTar(ctx, bytes.NewReader(fixtureTar(t, "{\"v\":1}\n")), e.blobs, "/workspace", checkpoint.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	man.Version, man.MachineID = checkpoint.ManifestVersionV1, "m-old"
	mkey := checkpoint.ManifestKey("m-old", "cp-v1")
	body, _ := json.Marshal(man)
	if _, err := e.blobs.Put(ctx, mkey, bytes.NewReader(body)); err != nil {
		t.Fatal(err)
	}
	v1 := machines.Checkpoint{ID: "cp-v1", MachineID: "m-old", ThreadID: "t1", Kind: machines.CheckpointPortable, Format: 1,
		ManifestKey: mkey, ContentHash: "v1hash", Status: "committed", CreatedAt: e.now.Add(-time.Hour)}
	e.store.put(v1)

	// The v1 checkpoint still restores.
	m := machines.Machine{ID: "m1", ThreadID: "t1", Generation: 1}
	latest, ok := e.svc.Latest(ctx, "t1")
	if !ok || latest.ID != "cp-v1" {
		t.Fatalf("latest = %+v", latest)
	}
	e.ft.stdin.Reset()
	if err := e.svc.Restore(ctx, m, latest); err != nil {
		t.Fatal(err)
	}
	got := readTar(t, bytes.NewReader(e.ft.stdin.Bytes()))
	if got["files/.ton618/claude/projects/p/s.jsonl"].body != "{\"v\":1}\n" || got["cp/repos/0/bundle"].body != "BUNDLE" {
		t.Fatalf("v1 restore tar = %v", keysOf(got))
	}

	// A v2 capture supersedes it: the manifest goes, the shared content-addressed blobs stay.
	cp, err := e.svc.Capture(ctx, m, "sleep")
	if err != nil {
		t.Fatal(err)
	}
	old := e.store.row("cp-v1")
	if old.Status != "superseded" || old.ManifestKey != "" {
		t.Fatalf("v1 row = %+v", old)
	}
	if ok, _ := e.blobs.Exists(ctx, mkey); ok {
		t.Fatal("v1 manifest was not deleted")
	}
	if ok, _ := e.blobs.Exists(ctx, blobstore.BlobKey(sha("BUNDLE"))); !ok {
		t.Fatal("shared v1 blobs must not be deleted")
	}
	if ok, _ := e.blobs.Exists(ctx, cp.ObjectKey); !ok {
		t.Fatal("v2 object missing")
	}
}

type failingPuts struct {
	*blobstore.LocalFS
}

func (f failingPuts) PutIfAbsent(context.Context, string, io.Reader) (int64, error) {
	return 0, errors.New("r2 is down")
}

func TestCaptureV2FailedUploadMarksRowFailed(t *testing.T) {
	ctx := context.Background()
	store := newMemStore()
	ft := &fakeTarget{stdout: fixtureTar(t, "{}\n")}
	svc := checkpoint.NewService(store, failingPuts{newBlobs(t)}, machineexec.Func(func(context.Context, machines.Machine) (target.ExecutionTarget, error) {
		return ft, nil
	}), checkpoint.Options{})
	if _, err := svc.Capture(ctx, machines.Machine{ID: "m1", ThreadID: "t1"}, "turn"); err == nil || !strings.Contains(err.Error(), "r2 is down") {
		t.Fatalf("capture: %v", err)
	}
	rows, _ := svc.List(ctx, "t1", 10)
	if len(rows) != 1 || rows[0].Status != "failed" {
		t.Fatalf("rows = %+v", rows)
	}
	if _, ok := svc.Latest(ctx, "t1"); ok {
		t.Fatal("a failed checkpoint is not the latest")
	}
}

func TestReadArchiveRejectsTampering(t *testing.T) {
	ctx := context.Background()
	e := newSvcEnv(t, fixtureTar(t, "{}\n"))
	cp, err := e.svc.Capture(ctx, machines.Machine{ID: "m1", ThreadID: "t1"}, "manual")
	if err != nil {
		t.Fatal(err)
	}
	// Overwrite the object with one whose blob content does not match its name.
	entries := objectEntries(t, e.blobs, cp.ObjectKey)
	var buf bytes.Buffer
	zw, _ := zstd.NewWriter(&buf)
	var tes []tarEntry
	tes = append(tes, tarEntry{name: "manifest.json", body: entries["manifest.json"].body})
	for name, en := range entries {
		if name == "manifest.json" {
			continue
		}
		body := en.body
		if name == "blobs/"+sha("notes") {
			body = "NOTES"
		}
		tes = append(tes, tarEntry{name: name, body: body})
	}
	_, _ = zw.Write(buildTar(t, tes))
	_ = zw.Close()
	if _, err := e.blobs.Put(ctx, cp.ObjectKey, &buf); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Restore(ctx, machines.Machine{ID: "m2", ThreadID: "t1"}, cp); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("tampered object: %v", err)
	}
}

func TestObjectKeyTime(t *testing.T) {
	at := time.Date(2026, 12, 12, 8, 30, 0, 123e6, time.UTC)
	key := checkpoint.ObjectKey("thread/../x", at, "0123456789abcdef")
	if key != fmt.Sprintf("ckpt/thread_.._x/%013d-0123456789ab.tar.zst", at.UnixMilli()) {
		t.Fatalf("key = %s", key)
	}
	if got, ok := checkpoint.ObjectKeyTime(key); !ok || !got.Equal(at) {
		t.Fatalf("key time = %v %v", got, ok)
	}
	for _, bad := range []string{"ckpt/t/junk.tar.zst", "blobs/sha256/ab/cd", "ckpt/t/x-y.tar.zst"} {
		if _, ok := checkpoint.ObjectKeyTime(bad); ok {
			t.Fatalf("%s must not parse", bad)
		}
	}
}

// --- retention ---

func TestRetentionExpiresUnusedAndDeletedThreads(t *testing.T) {
	ctx := context.Background()
	e := newSvcEnv(t, summaryFixtureTar(t, "{}\n"))
	ttl := 7 * 24 * time.Hour
	e.store.setThread("t-old", e.now.Add(-8*24*time.Hour))
	e.store.setThread("t-new", e.now.Add(-time.Hour))

	old, err := e.svc.Capture(ctx, machines.Machine{ID: "m-old", ThreadID: "t-old"}, "sleep")
	if err != nil {
		t.Fatal(err)
	}
	e.ft.stdout = summaryFixtureTar(t, "{\"new\":1}\n")
	fresh, err := e.svc.Capture(ctx, machines.Machine{ID: "m-new", ThreadID: "t-new"}, "sleep")
	if err != nil {
		t.Fatal(err)
	}
	// Threads that are gone: one deleted long ago, one recently (kept for the grace period).
	for _, r := range []struct{ id, thread string }{{"cp-gone", "t-gone"}, {"cp-gone-recent", "t-gone-recent"}} {
		created := e.now.Add(-8 * 24 * time.Hour)
		if r.id == "cp-gone-recent" {
			created = e.now.Add(-24 * time.Hour)
		}
		key := checkpoint.ObjectKey(r.thread, created, sha(r.id))
		if _, err := e.blobs.Put(ctx, key, strings.NewReader(r.id)); err != nil {
			t.Fatal(err)
		}
		e.store.put(machines.Checkpoint{ID: r.id, ThreadID: r.thread, Kind: machines.CheckpointPortable, Format: 2,
			ObjectKey: key, Status: "committed", CreatedAt: created})
	}
	goneKey, recentKey := e.store.row("cp-gone").ObjectKey, e.store.row("cp-gone-recent").ObjectKey

	res := e.svc.RunRetention(ctx, e.now, ttl)
	if res.Expired != 2 || len(res.Errors) != 0 {
		t.Fatalf("result = %+v", res)
	}
	for _, id := range []string{old.ID, "cp-gone"} {
		row := e.store.row(id)
		if row.Status != "expired" || row.ExpiredAt == nil || row.ObjectKey != "" {
			t.Fatalf("%s = %+v", id, row)
		}
	}
	for _, key := range []string{old.ObjectKey, goneKey} {
		if ok, _ := e.blobs.Exists(ctx, key); ok {
			t.Fatalf("expired object %s still stored", key)
		}
	}
	if e.store.threadExpiry("t-old") != nil {
		t.Fatal("thread checkpoint expiry not cleared")
	}
	if row := e.store.row(fresh.ID); row.Status != "committed" {
		t.Fatalf("active thread's checkpoint = %+v", row)
	}
	if ok, _ := e.blobs.Exists(ctx, recentKey); !ok || e.store.row("cp-gone-recent").Status != "committed" {
		t.Fatal("a recently deleted thread keeps its checkpoint for the grace period")
	}
	if _, ok := e.svc.Latest(ctx, "t-old"); ok {
		t.Fatal("an expired checkpoint is not restorable")
	}
	expiredEvents := 0
	for _, typ := range e.sink.types() {
		if typ == checkpoint.EventCheckpointExpired {
			expiredEvents++
		}
	}
	if expiredEvents != 2 {
		t.Fatalf("checkpoint.expired events = %d", expiredEvents)
	}
}

func TestRetentionDeletesLeftoverSupersededObjects(t *testing.T) {
	ctx := context.Background()
	e := newSvcEnv(t, nil)
	mk := func(id string, age time.Duration, status string) string {
		created := e.now.Add(-age)
		key := checkpoint.ObjectKey("t1", created, sha(id))
		if _, err := e.blobs.Put(ctx, key, strings.NewReader(id)); err != nil {
			t.Fatal(err)
		}
		e.store.put(machines.Checkpoint{ID: id, ThreadID: "t1", Kind: machines.CheckpointPortable, Format: 2, ObjectKey: key, Status: status, CreatedAt: created})
		return key
	}
	e.store.setThread("t1", e.now)
	oldKey := mk("cp-superseded", 2*time.Hour, "superseded")
	failedKey := mk("cp-failed", 3*time.Hour, "failed")
	youngKey := mk("cp-young", 10*time.Minute, "superseded")
	liveKey := mk("cp-live", 3*time.Hour, "committed")

	res := e.svc.RunRetention(ctx, e.now, 7*24*time.Hour)
	if res.Superseded != 2 || res.Expired != 0 {
		t.Fatalf("result = %+v", res)
	}
	for _, key := range []string{oldKey, failedKey} {
		if ok, _ := e.blobs.Exists(ctx, key); ok {
			t.Fatalf("%s not deleted", key)
		}
	}
	if e.store.row("cp-superseded").ObjectKey != "" || e.store.row("cp-superseded").Status != "superseded" {
		t.Fatalf("row = %+v", e.store.row("cp-superseded"))
	}
	for _, key := range []string{youngKey, liveKey} {
		if ok, _ := e.blobs.Exists(ctx, key); !ok {
			t.Fatalf("%s must be kept", key)
		}
	}
}

func TestRetentionOrphanSweepGraceAndLiveKeys(t *testing.T) {
	ctx := context.Background()
	e := newSvcEnv(t, nil)
	// Objects are written now (their mtime); the clock is 100h ahead, so mtimes look old and the
	// time in the key decides for keys that carry one.
	e.now = time.Now().UTC().Add(100 * time.Hour)
	put := func(key string) {
		if _, err := e.blobs.Put(ctx, key, strings.NewReader(key)); err != nil {
			t.Fatal(err)
		}
	}
	oldOrphan := checkpoint.ObjectKey("t-x", e.now.Add(-72*time.Hour), sha("a"))
	youngOrphan := checkpoint.ObjectKey("t-x", e.now.Add(-time.Hour), sha("b"))
	liveOld := checkpoint.ObjectKey("t-live", e.now.Add(-72*time.Hour), sha("c"))
	junk := "ckpt/t-x/junk.bin"
	v1Blob := blobstore.BlobKey(sha("shared"))
	for _, k := range []string{oldOrphan, youngOrphan, liveOld, junk, v1Blob} {
		put(k)
	}
	e.store.setThread("t-live", e.now)
	e.store.put(machines.Checkpoint{ID: "cp-live", ThreadID: "t-live", Kind: machines.CheckpointPortable, Format: 2, ObjectKey: liveOld,
		Status: "committed", CreatedAt: e.now.Add(-72 * time.Hour)})

	res := e.svc.RunRetention(ctx, e.now, 7*24*time.Hour)
	if !res.Swept || res.Orphans != 2 || len(res.Errors) != 0 {
		t.Fatalf("result = %+v", res)
	}
	for k, want := range map[string]bool{oldOrphan: false, junk: false, youngOrphan: true, liveOld: true, v1Blob: true} {
		if ok, _ := e.blobs.Exists(ctx, k); ok != want {
			t.Fatalf("%s exists=%v, want %v", k, ok, want)
		}
	}
	// The sweep runs at most once a day.
	put(oldOrphan)
	if res := e.svc.RunRetention(ctx, e.now.Add(time.Hour), 7*24*time.Hour); res.Swept || res.Orphans != 0 {
		t.Fatalf("second pass within a day = %+v", res)
	}
	if res := e.svc.RunRetention(ctx, e.now.Add(25*time.Hour), 7*24*time.Hour); !res.Swept || res.Orphans != 1 {
		t.Fatalf("next day = %+v", res)
	}
}
