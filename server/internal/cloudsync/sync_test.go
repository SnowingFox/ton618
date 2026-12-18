package cloudsync

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
)

func put(t *testing.T, d, p, s string) {
	t.Helper()
	p = filepath.Join(d, p)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0600); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, d, p string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(d, p))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func run(t *testing.T, d string, args ...string) string {
	t.Helper()
	v, e := (git{ctx: t.Context(), dir: d}).cmd(args...)
	if e != nil {
		t.Fatalf("%v: %v", args, e)
	}
	return v
}

func TestPackerFilesOnlyIgnoresSecretsAndCaps(t *testing.T) {
	dir := t.TempDir()
	l := Policy()
	l.FileBytes = 64

	// Regular files, default ignores, nested git repo (the tar directory trap!), .gitignore & .galaxiaignore.
	for _, p := range []string{
		"src/file.txt",
		"src/credential.go", // code file: must NOT be flagged as secret
		"src/id_helper.go",  // code file: must NOT be flagged as secret
		".env.example",      // template: allowed
		"logs/a.log",
		"logs/ok.log",
		"node_modules/pkg/index.js",
		".venv/lib/site.py",
		"venv/bin/python",
		"dist/bundle.js",
		"build/out.o",
		".next/cache/x",
		"target/debug/app",
		".cache/foo",
		".DS_Store",
		"__pycache__/a.cpython-312.pyc",
		"mod.pyc",
		"src/skip.me",
		"extra/ignored.txt",
		"nested/big.dat",
	} {
		put(t, dir, p, "x")
	}
	put(t, dir, ".gitignore", "logs/*\n!logs/ok.log\n")
	put(t, dir, "src/.gitignore", "*.me\n")
	put(t, dir, ".galaxiaignore", "extra/\n")
	put(t, dir, "large.bin", strings.Repeat("x", 65))
	// Nested git repository: ls-files emits "nested/", packer must NEVER recurse into it or pass dirs to tar.
	run(t, filepath.Join(dir, "nested"), "init", "-q")

	denied := []string{
		".env",
		".ENV.local",
		"src/a.pem",
		"x.KEY",
		"id_rsa",
		"id_ed25519",
		"id_private",
		".npmrc",
		".pypirc",
		".netrc",
		"credentials.json",
		".aws/config",
	}
	for _, p := range denied {
		put(t, dir, p, "secret-value")
	}
	if err := os.Symlink(".env", filepath.Join(dir, "link-to-env")); err != nil {
		t.Fatal(err)
	}

	var b bytes.Buffer
	var s Summary
	if err := pack(t.Context(), dir, nil, l, &s, &b); err != nil {
		t.Fatal(err)
	}
	if s.Secrets != len(denied) {
		t.Fatalf("secrets = %d, want %d (summary=%+v)", s.Secrets, len(denied), s)
	}
	if !reflect.DeepEqual(s.Skipped, []string{"large.bin"}) {
		t.Fatalf("skipped = %v, want [large.bin]", s.Skipped)
	}
	if s.ManifestHash == "" {
		t.Fatal("expected non-empty ManifestHash")
	}

	zr, err := zstd.NewReader(&b)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	var paths []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeReg {
			t.Fatalf("non-regular tar entry: %+v", h)
		}
		paths = append(paths, h.Name)
	}
	want := "manifest.json,files/.env.example,files/.galaxiaignore,files/.gitignore,files/logs/ok.log,files/src/.gitignore,files/src/credential.go,files/src/file.txt,files/src/id_helper.go"
	if got := strings.Join(paths, ","); got != want {
		t.Fatalf("tar paths:\ngot:  %s\nwant: %s", got, want)
	}

	// Over file cap and over byte cap: nothing written, clear remediation message.
	for _, policy := range []Limits{{Files: 2, Bytes: 1024, FileBytes: 64}, {Files: 100, Bytes: 10, FileBytes: 64}} {
		s = Summary{}
		b.Reset()
		if err := pack(t.Context(), dir, nil, policy, &s, &b); err == nil || b.Len() > 0 || !strings.Contains(s.Over, ".gitignore") {
			t.Fatalf("over cap %+v: err=%v buf=%d over=%q", policy, err, b.Len(), s.Over)
		}
	}
}

func TestPolicyEnvOverrides(t *testing.T) {
	env := map[string]string{
		"GALAXIA_CLOUD_FOLDER_MAX_FILES":      "5000",
		"GALAXIA_CLOUD_FOLDER_MAX_BYTES":      "104857600",
		"GALAXIA_CLOUD_FOLDER_MAX_FILE_BYTES": "5242880",
	}
	got := PolicyFrom(func(k string) string { return env[k] })
	if got.Files != 5000 || got.Bytes != 104857600 || got.FileBytes != 5242880 {
		t.Fatalf("unexpected policy: %+v", got)
	}
	def := PolicyFrom(func(string) string { return "" })
	if def.Files != DefaultMaxFiles || def.Bytes != DefaultMaxBytes || def.FileBytes != DefaultMaxFileBytes {
		t.Fatalf("unexpected defaults: %+v", def)
	}
}

func TestChunkedUploadResume(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	// Create incompressible random data large enough to span 4 parts of 64 KiB each.
	raw := make([]byte, 220*1024)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "blob.dat"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "notes.txt", "hello world\n")

	blobs, err := blobstore.NewLocalFS(filepath.Join(t.TempDir(), "blobs"))
	if err != nil {
		t.Fatal(err)
	}
	store := NewMemoryUploadStore()
	uploader := &Uploader{Blobs: blobs, Store: store, PartSize: 64 << 10}
	ep := &Endpoint{}

	// Attempt 1: fail after reading into part 2 (after part 0 and part 1 are persisted).
	failAfterReads := 2
	readCount := 0
	flakyCall := func(ctx context.Context, req Request) (Response, error) {
		if req.Action == "read" && req.Offset >= 128<<10 {
			readCount++
			if readCount <= failAfterReads {
				return Response{}, errors.New("simulated device disconnect")
			}
		}
		return ep.Handle(ctx, req, false)
	}

	pullReq := PullRequest{
		WorkspaceID: "ws-1",
		ProjectID:   "proj-1",
		ThreadID:    "th-1",
		UserID:      "u-1",
		FolderKey:   "primary",
		NodeReq:     Request{Kind: Folder, Dir: dir, Limits: Policy()},
	}
	if _, err := PullFromNode(ctx, flakyCall, uploader, pullReq); err == nil {
		t.Fatal("expected first attempt to fail mid-upload")
	}

	// Attempt 2: reconnect — parts 0 and 1 must be resumed without re-reading offsets < 128 KiB!
	var readOffsets []int64
	resumedCall := func(ctx context.Context, req Request) (Response, error) {
		if req.Action == "read" {
			readOffsets = append(readOffsets, req.Offset)
		}
		return ep.Handle(ctx, req, false)
	}
	res, err := PullFromNode(ctx, resumedCall, uploader, pullReq)
	if err != nil {
		t.Fatalf("resumed upload failed: %v", err)
	}
	if res.ResumedParts < 2 {
		t.Fatalf("expected >= 2 resumed parts, got resumed=%d uploaded=%d", res.ResumedParts, res.UploadedParts)
	}
	for _, off := range readOffsets {
		if off < 128<<10 {
			t.Fatalf("re-read already uploaded offset %d after resume", off)
		}
	}

	// Final assembled archive restores cleanly and matches source byte-for-byte.
	rc, err := blobs.Get(ctx, res.BlobKey)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	sbDir := filepath.Join(t.TempDir(), "restored")
	if err := restore(ctx, sbDir, rc, Policy()); err != nil {
		t.Fatalf("restore assembled archive: %v", err)
	}
	gotBlob, err := os.ReadFile(filepath.Join(sbDir, "blob.dat"))
	if err != nil || !bytes.Equal(gotBlob, raw) {
		t.Fatalf("restored blob mismatch: err=%v len=%d", err, len(gotBlob))
	}
	if read(t, sbDir, "notes.txt") != "hello world\n" {
		t.Fatal("notes.txt mismatch")
	}
	// Temporary part blobs must be cleaned up after completion.
	leftParts, err := blobs.List(ctx, "cloud-sync/uploads")
	if err != nil || len(leftParts) != 0 {
		t.Fatalf("expected part blobs cleaned, left=%v err=%v", leftParts, err)
	}
}

func TestFolderRoundTripBaselineRebuildConflictsZipAndPatch(t *testing.T) {
	ctx := t.Context()
	local := t.TempDir()
	sb1 := filepath.Join(t.TempDir(), "sb1")
	sb2 := filepath.Join(t.TempDir(), "sb2")
	l := Policy()

	for _, p := range []string{"README.md", "a.txt", "gone.txt", "keep_del_conflict.txt", "run.sh"} {
		put(t, local, p, "base line\n")
	}
	var orig, delta1, delta2 bytes.Buffer
	if err := pack(ctx, local, nil, l, &Summary{}, &orig); err != nil {
		t.Fatal(err)
	}
	// Sandbox 1 unpacks base + initializes sandbox-only git baseline commit.
	if err := restore(ctx, sb1, bytes.NewReader(orig.Bytes()), l); err != nil {
		t.Fatal(err)
	}
	if run(t, sb1, "status", "--porcelain") != "" || run(t, sb1, "log", "-1", "--format=%s") != "Cloud folder baseline" {
		t.Fatal("sandbox 1 baseline not clean")
	}
	if _, err := os.Stat(filepath.Join(local, ".git")); !os.IsNotExist(err) {
		t.Fatal("device folder must never gain .git")
	}

	// Turn 1 edits in sandbox 1.
	put(t, sb1, "README.md", "cloud edit 1\n")
	put(t, sb1, "a.txt", "changed in turn 1\n")
	put(t, sb1, "sub/new.txt", "added\n")
	put(t, sb1, ".env", "should-never-escape")
	if err := os.Chmod(filepath.Join(sb1, "run.sh"), 0700); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(sb1, "gone.txt"))
	_ = os.Remove(filepath.Join(sb1, "keep_del_conflict.txt"))
	run(t, sb1, "commit", "-qam", "agent turn 1")

	base1, err := baseline(sb1)
	if err != nil {
		t.Fatal(err)
	}
	if err = pack(ctx, sb1, base1, l, &Summary{}, &delta1); err != nil {
		t.Fatal(err)
	}

	// Sandbox 1 dies; Sandbox 2 starts fresh from base + delta1!
	if err := restoreWithChanges(ctx, sb2, bytes.NewReader(orig.Bytes()), bytes.NewReader(delta1.Bytes()), l); err != nil {
		t.Fatalf("restoreWithChanges: %v", err)
	}
	if read(t, sb2, "README.md") != "cloud edit 1\n" || read(t, sb2, "sub/new.txt") != "added\n" {
		t.Fatal("sandbox 2 did not receive turn 1 changes")
	}
	if _, err := os.Stat(filepath.Join(sb2, "gone.txt")); !os.IsNotExist(err) {
		t.Fatal("sandbox 2 did not apply turn 1 deletion")
	}
	// Turn 2 edits in sandbox 2 -> delta2 is STILL cumulative against original base!
	put(t, sb2, "README.md", "cloud edit 2\n")
	base2, err := baseline(sb2)
	if err != nil {
		t.Fatal(err)
	}
	if err = pack(ctx, sb2, base2, l, &Summary{}, &delta2); err != nil {
		t.Fatal(err)
	}

	// Meanwhile on the device, user edited README.md and keep_del_conflict.txt, and already has README.md.cloud.
	put(t, local, "README.md", "local edit\n")
	put(t, local, "README.md.cloud", "earlier cloud copy\n")
	put(t, local, "keep_del_conflict.txt", "local edits to deleted file\n")

	res, err := apply(ctx, local, bytes.NewReader(delta2.Bytes()), bytes.NewReader(orig.Bytes()), l)
	if err != nil {
		t.Fatal(err)
	}
	// Unchanged files applied: a.txt, gone.txt (deleted), run.sh (chmod), sub/new.txt = 4 files.
	// Conflicts: README.md.cloud.2, keep_del_conflict.txt.cloud = 2 conflicts.
	if res.Files != 4 {
		t.Fatalf("applied files = %d, want 4 (%+v)", res.Files, res)
	}
	if got := strings.Join(res.Conflicts, ","); got != "README.md.cloud.2,keep_del_conflict.txt.cloud" {
		t.Fatalf("conflicts = %q", got)
	}
	if read(t, local, "README.md") != "local edit\n" || read(t, local, "README.md.cloud") != "earlier cloud copy\n" || read(t, local, "README.md.cloud.2") != "cloud edit 2\n" {
		t.Fatal("conflict handling clobbered local or prior .cloud file")
	}
	if read(t, local, "keep_del_conflict.txt") != "local edits to deleted file\n" || !strings.Contains(read(t, local, "keep_del_conflict.txt.cloud"), "Cloud deleted") {
		t.Fatal("delete conflict did not keep local file or write .cloud note")
	}
	if read(t, local, "a.txt") != "changed in turn 1\n" || read(t, local, "sub/new.txt") != "added\n" {
		t.Fatal("clean edits not applied")
	}
	if _, err := os.Stat(filepath.Join(local, "gone.txt")); !os.IsNotExist(err) {
		t.Fatal("clean deletion failed")
	}
	if st, _ := os.Stat(filepath.Join(local, "run.sh")); st.Mode()&0100 == 0 {
		t.Fatal("executable bit lost")
	}
	if _, err := os.Stat(filepath.Join(local, ".env")); !os.IsNotExist(err) {
		t.Fatal("secret file leaked back to device")
	}

	// Download changes: ZIP (files/ + deleted.txt + changes.patch) and standalone Patch.
	var z bytes.Buffer
	if err = Zip(&z, bytes.NewReader(orig.Bytes()), bytes.NewReader(delta2.Bytes()), l); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(z.Bytes()), int64(z.Len()))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, f := range zr.File {
		names[f.Name] = true
	}
	for _, want := range []string{"files/README.md", "files/a.txt", "files/run.sh", "files/sub/new.txt", "deleted.txt", "changes.patch"} {
		if !names[want] {
			t.Fatalf("missing %s in zip entries %v", want, names)
		}
	}

	var patch bytes.Buffer
	if err = Patch(&patch, bytes.NewReader(orig.Bytes()), bytes.NewReader(delta2.Bytes()), l); err != nil {
		t.Fatal(err)
	}
	pStr := patch.String()
	for _, want := range []string{
		"diff --git a/README.md b/README.md",
		"-base line",
		"+cloud edit 2",
		"diff --git a/sub/new.txt b/sub/new.txt",
		"new file mode 100644",
		"diff --git a/gone.txt b/gone.txt",
		"deleted file mode 100644",
	} {
		if !strings.Contains(pStr, want) {
			t.Fatalf("patch missing %q:\n%s", want, pStr)
		}
	}
}

func TestGitBundleOverlayAndLinkedWorktree(t *testing.T) {
	d := t.TempDir()
	run(t, d, "init", "-q", "-b", "main")
	put(t, d, "a.txt", "base\n")
	put(t, d, "gone.txt", "x\n")
	put(t, d, ".gitignore", "ignored.txt\n")
	run(t, d, "add", ".")
	run(t, d, "commit", "-qm", "base")
	base := run(t, d, "rev-parse", "HEAD")
	run(t, d, "update-ref", "refs/remotes/origin/main", base)

	// Sandbox clone with a linked worktree on a new cloud branch galaxia/topic-xyz (while device is on main!).
	sbMain := filepath.Join(t.TempDir(), "sb-main")
	sbWT := filepath.Join(t.TempDir(), "sb-wt")
	run(t, d, "clone", "-q", d, sbMain)
	run(t, sbMain, "worktree", "add", "-q", "-b", "galaxia/topic-xyz", sbWT, "origin/main")

	// Device stays on main with 1 unpushed commit + staged + unstaged + untracked + >2 MB untracked + secret.
	put(t, d, "a.txt", "committed\n")
	run(t, d, "commit", "-qam", "local only")
	put(t, d, "a.txt", "index\n")
	put(t, d, "added.txt", "added\n")
	put(t, d, ".env", "secret=1\n")
	run(t, d, "add", ".")
	put(t, d, "a.txt", "work\n")
	put(t, d, "ignored.txt", "ignored\n")
	put(t, d, "untracked.txt", "untracked\n")
	put(t, d, "huge.bin", strings.Repeat("x", DefaultGitUntrackedMaxBytes+1))
	_ = os.Remove(filepath.Join(d, "gone.txt"))

	beforeIdx := read(t, d, ".git/index")
	beforeRefs := run(t, d, "show-ref")

	packReq := Request{Kind: Git, Default: "main", Branch: "main", Limits: Policy()}
	file := filepath.Join(t.TempDir(), "local.bundle")
	var s Summary
	if err := bundle(context.Background(), d, file, packReq, &s); err != nil {
		t.Fatal(err)
	}
	// Deterministic synthetic commit timestamps yield identical ManifestHash on retry (resumable upload).
	var sRetry Summary
	if err := bundle(context.Background(), d, file+".retry", packReq, &sRetry); err != nil {
		t.Fatal(err)
	}
	if s.ManifestHash == "" || s.ManifestHash != sRetry.ManifestHash {
		t.Fatalf("non-deterministic git overlay ManifestHash: %q vs %q", s.ManifestHash, sRetry.ManifestHash)
	}
	// Self-contained GitPatch produces a unified diff covering committed + staged + unstaged + untracked.
	patchFile := filepath.Join(t.TempDir(), "local.patch")
	if err := bundle(context.Background(), d, patchFile, Request{Kind: GitPatch, Default: "main", Branch: "main", Base: base, Limits: Policy()}, &Summary{}); err != nil {
		t.Fatalf("GitPatch failed: %v", err)
	}
	patchStr, err := os.ReadFile(patchFile)
	if err != nil || !strings.Contains(string(patchStr), "work") || !strings.Contains(string(patchStr), "untracked") {
		t.Fatalf("unexpected GitPatch content: err=%v body=%s", err, string(patchStr))
	}
	if s.Commits != 1 || s.Files != 4 || s.Secrets != 1 || strings.Join(s.Skipped, ",") != "huge.bin" || s.Base != base {
		t.Fatalf("unexpected bundle summary: %+v", s)
	}
	if beforeIdx != read(t, d, ".git/index") || beforeRefs != run(t, d, "show-ref") {
		t.Fatal("device index or refs were mutated")
	}

	// Apply onto the sandbox linked worktree on galaxia/topic-xyz!
	applyReq := Request{Kind: Git, Branch: "galaxia/topic-xyz", Limits: Policy()}
	if err := overlay(t.Context(), sbWT, file, applyReq); err != nil {
		t.Fatalf("overlay into linked worktree: %v", err)
	}
	if run(t, sbWT, "symbolic-ref", "--short", "HEAD") != "galaxia/topic-xyz" {
		t.Fatal("sandbox worktree branch changed")
	}
	if run(t, sbWT, "rev-parse", "HEAD") != run(t, d, "rev-parse", "HEAD") {
		t.Fatal("unpushed commit not preserved")
	}
	if run(t, sbWT, "show", ":a.txt") != "index" || read(t, sbWT, "a.txt") != "work\n" || read(t, sbWT, "untracked.txt") != "untracked\n" {
		t.Fatal("staged/unstaged/untracked state mismatch")
	}
	if st := run(t, sbWT, "status", "--porcelain"); st != "MM a.txt\nA  added.txt\n D gone.txt\n?? untracked.txt" {
		t.Fatalf("porcelain status:\n%s", st)
	}
	if _, err := os.Stat(filepath.Join(sbWT, ".env")); !os.IsNotExist(err) {
		t.Fatal("secret leaked into sandbox")
	}

	// Secret committed then deleted in intermediate unpushed history must refuse the entire bundle.
	run(t, d, "commit", "-qm", "unsafe")
	run(t, d, "rm", "-q", ".env")
	run(t, d, "commit", "-qm", "removed")
	if err := bundle(t.Context(), d, file+"2", packReq, &Summary{}); err == nil {
		t.Fatal("expected refusal for secret in intermediate commit")
	}
}

func TestEndpointDirectionAndPathGuards(t *testing.T) {
	ep := &Endpoint{}
	dir := t.TempDir()
	// Device must refuse receive(Folder), receive(Git), pack(Changes).
	for _, req := range []Request{
		{Action: "receive", Kind: Folder, Dir: dir},
		{Action: "receive", Kind: Git, Dir: dir, Branch: "main"},
		{Action: "pack", Kind: Changes, Dir: dir},
	} {
		if _, err := ep.Handle(t.Context(), req, false); err == nil {
			t.Fatalf("device accepted forbidden request %+v", req)
		}
	}
	// Sandbox must refuse pack(Folder), receive(Changes).
	for _, req := range []Request{
		{Action: "pack", Kind: Folder, Dir: dir},
		{Action: "receive", Kind: Changes, Dir: dir},
	} {
		if _, err := ep.Handle(t.Context(), req, true); err == nil {
			t.Fatalf("sandbox accepted forbidden request %+v", req)
		}
	}
	// rootDir refuses /, relative path, and symlink folder.
	sym := filepath.Join(t.TempDir(), "sym")
	if err := os.Symlink(dir, sym); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"/", "relative/path", sym, dir + "/../escape"} {
		if _, err := ep.Handle(t.Context(), Request{Action: "pack", Kind: Folder, Dir: bad}, false); err == nil {
			t.Fatalf("accepted unsafe dir %q", bad)
		}
	}
}

// TON-187: pre-rename .ton618 directories are still denied as secrets and a root .ton618ignore is
// still honoured alongside .galaxiaignore during folder upload.
func TestPackerPreRenameSecretDirAndIgnoreFile(t *testing.T) {
	if !IsSecretPath(".ton618/local-secret") || !IsSecretPath(".galaxia/local-secret") || !IsSecretPath("sub/.ton618/daemon.json") {
		t.Fatal("both .galaxia and pre-rename .ton618 paths must be denied as secrets")
	}
	dir := t.TempDir()
	put(t, dir, "keep.txt", "ok")
	put(t, dir, "old-ignored/skip.txt", "skip")
	put(t, dir, ".ton618ignore", "old-ignored/\n")
	put(t, dir, ".ton618/local-secret", "secret")

	var b bytes.Buffer
	var s Summary
	if err := pack(t.Context(), dir, nil, Policy(), &s, &b); err != nil {
		t.Fatal(err)
	}
	if s.Secrets != 1 {
		t.Fatalf("secrets = %d, want 1", s.Secrets)
	}
	zr, err := zstd.NewReader(&b)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	tr := tar.NewReader(zr)
	var paths []string
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, h.Name)
	}
	if got := strings.Join(paths, ","); got != "manifest.json,files/.ton618ignore,files/keep.txt" {
		t.Fatalf("archive = %s", got)
	}
}
