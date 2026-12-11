package checkpoint_test

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/checkpoint"
	"github.com/SnowingFox/ton618/server/internal/machineexec"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

type tarEntry struct {
	name string
	body string
	mode int64
	link string
}

func buildTar(t *testing.T, entries []tarEntry) []byte {
	t.Helper()
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, e := range entries {
		h := &tar.Header{Name: e.name, Mode: e.mode, ModTime: time.Unix(1700000000, 0)}
		if h.Mode == 0 {
			h.Mode = 0o644
		}
		switch {
		case e.link != "":
			h.Typeflag, h.Linkname = tar.TypeSymlink, e.link
		case strings.HasSuffix(e.name, "/"):
			h.Typeflag = tar.TypeDir
		default:
			h.Typeflag, h.Size = tar.TypeReg, int64(len(e.body))
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if h.Typeflag == tar.TypeReg {
			_, _ = tw.Write([]byte(e.body))
		}
	}
	_ = tw.Close()
	return buf.Bytes()
}

func sha(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func fixtureTar(t *testing.T, sessionLine string) []byte {
	return buildTar(t, []tarEntry{
		{name: "cp/"}, {name: "cp/version", body: "1"},
		{name: "cp/repos/0/path", body: "/workspace/app"},
		{name: "cp/repos/0/kind", body: "main"},
		{name: "cp/repos/0/worktree_of", body: ""},
		{name: "cp/repos/0/head", body: "abc123"},
		{name: "cp/repos/0/branch", body: "main"},
		{name: "cp/repos/0/remote", body: "https://github.com/acme/app.git"},
		{name: "cp/repos/0/upstream", body: "origin/main"},
		{name: "cp/repos/0/refs", body: "abc123 refs/heads/main\ndef456 refs/heads/feature\n"},
		{name: "cp/repos/0/bundle", body: "BUNDLE"},
		{name: "cp/repos/0/staged.patch", body: "STAGED"},
		{name: "cp/repos/0/unstaged.patch", body: "UNSTAGED"},
		{name: "cp/repos/0/skipped", body: "3000000\t/workspace/app/big.bin\n"},
		{name: "cp/repos/1/path", body: "/workspace/.ton618/worktrees/app/wt"},
		{name: "cp/repos/1/kind", body: "worktree"},
		{name: "cp/repos/1/worktree_of", body: "/workspace/app"},
		{name: "cp/repos/1/head", body: "def456"},
		{name: "cp/repos/1/branch", body: "wt"},
		{name: "cp/scratch.skipped", body: "5000000\t/workspace/scratch/huge.log\n"},
		{name: "workspace/app/notes.txt", body: "notes"},
		{name: "workspace/app/tools/run.sh", body: "#!/bin/sh", mode: 0o755},
		{name: "workspace/app/link", link: "notes.txt"},
		{name: "workspace/.ton618/worktrees/app/wt/new.txt", body: "wt file"},
		{name: "workspace/.ton618/claude/projects/p/s.jsonl", body: sessionLine},
		{name: "workspace/scratch/todo.md", body: "todo"},
	})
}

func newBlobs(t *testing.T) *blobstore.LocalFS {
	t.Helper()
	b, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseCaptureTarBuildsManifest(t *testing.T) {
	ctx := context.Background()
	blobs := newBlobs(t)
	m, err := checkpoint.ParseCaptureTar(ctx, bytes.NewReader(fixtureTar(t, "{}\n")), blobs, "/workspace", checkpoint.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Repos) != 2 {
		t.Fatalf("repos = %+v", m.Repos)
	}
	app, wt := m.Repos[0], m.Repos[1]
	if app.Path != "/workspace/app" || app.Head != "abc123" || app.Branch != "main" || app.Upstream != "origin/main" || app.Remote != "https://github.com/acme/app.git" {
		t.Fatalf("app = %+v", app)
	}
	if app.BundleBlob != sha("BUNDLE") || app.StagedPatchBlob != sha("STAGED") || app.UnstagedPatchBlob != sha("UNSTAGED") || app.StagedPatchSize != 6 {
		t.Fatalf("app blobs = %+v", app)
	}
	if len(app.Refs) != 2 || app.Refs[1] != (checkpoint.Ref{Name: "refs/heads/feature", SHA: "def456"}) {
		t.Fatalf("refs = %+v", app.Refs)
	}
	if len(app.Skipped) != 1 || app.Skipped[0].Path != "big.bin" || app.Skipped[0].Size != 3000000 {
		t.Fatalf("skipped = %+v", app.Skipped)
	}
	wantUntracked := []checkpoint.FileEntry{
		{Path: "link", Mode: 0o644, Link: "notes.txt"},
		{Path: "notes.txt", Mode: 0o644, Blob: sha("notes"), Size: 5},
		{Path: "tools/run.sh", Mode: 0o755, Blob: sha("#!/bin/sh"), Size: 9},
	}
	if len(app.Untracked) != len(wantUntracked) {
		t.Fatalf("untracked = %+v", app.Untracked)
	}
	for i, f := range wantUntracked {
		if app.Untracked[i] != f {
			t.Fatalf("untracked[%d] = %+v want %+v", i, app.Untracked[i], f)
		}
	}
	// A file in a linked worktree under .ton618 belongs to that worktree, not to Claude/scratch.
	if wt.Kind != "worktree" || wt.WorktreeOf != "/workspace/app" || len(wt.Untracked) != 1 || wt.Untracked[0].Path != "new.txt" {
		t.Fatalf("worktree = %+v", wt)
	}
	if len(m.Claude.Files) != 1 || m.Claude.Files[0].Path != ".ton618/claude/projects/p/s.jsonl" {
		t.Fatalf("claude = %+v", m.Claude)
	}
	if len(m.Scratch.Files) != 1 || m.Scratch.Files[0].Path != "scratch/todo.md" || len(m.Scratch.Skipped) != 1 || m.Scratch.Skipped[0].Path != "/workspace/scratch/huge.log" {
		t.Fatalf("scratch = %+v", m.Scratch)
	}
	for _, h := range []string{sha("BUNDLE"), sha("notes"), sha("todo")} {
		if ok, _ := blobs.Exists(ctx, blobstore.BlobKey(h)); !ok {
			t.Fatalf("blob %s not stored", h)
		}
	}
	st := m.Stats()
	if st.FileCount != 6 || st.SizeBytes != int64(len("BUNDLE")+len("STAGED")+len("UNSTAGED")+5+9+7+3+4) {
		t.Fatalf("stats = %+v", st)
	}
}

func TestParseCaptureTarRejectsBadStreams(t *testing.T) {
	ctx := context.Background()
	cases := map[string][]tarEntry{
		"no version":     {{name: "cp/repos/0/path", body: "/workspace/a"}},
		"wrong version":  {{name: "cp/version", body: "9"}},
		"path traversal": {{name: "cp/version", body: "1"}, {name: "workspace/../etc/passwd", body: "x"}},
		"outside ws":     {{name: "cp/version", body: "1"}, {name: "cp/repos/0/path", body: "/etc"}},
		"stray entry":    {{name: "cp/version", body: "1"}, {name: "etc/shadow", body: "x"}},
	}
	for name, entries := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := checkpoint.ParseCaptureTar(ctx, bytes.NewReader(buildTar(t, entries)), newBlobs(t), "/workspace", checkpoint.DefaultLimits()); err == nil {
				t.Fatal("want error")
			}
		})
	}
	// Size limits.
	lim := checkpoint.Limits{MaxFileBytes: 10, MaxClaudeBytes: 4, MaxTotalBytes: 1 << 20}
	_, err := checkpoint.ParseCaptureTar(ctx, bytes.NewReader(fixtureTar(t, "too long for claude")), newBlobs(t), "/workspace", lim)
	if err == nil || !strings.Contains(err.Error(), "Claude session directory") {
		t.Fatalf("claude limit: %v", err)
	}
	lim = checkpoint.Limits{MaxFileBytes: 10, MaxClaudeBytes: 1 << 20, MaxTotalBytes: 20}
	if _, err := checkpoint.ParseCaptureTar(ctx, bytes.NewReader(fixtureTar(t, "{}")), newBlobs(t), "/workspace", lim); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("total limit: %v", err)
	}
}

func TestContentHashIgnoresTimestampsAndIdentity(t *testing.T) {
	m, err := checkpoint.ParseCaptureTar(context.Background(), bytes.NewReader(fixtureTar(t, "{}")), newBlobs(t), "/workspace", checkpoint.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	a := m
	a.MachineID, a.Generation, a.CreatedAt = "m1", 1, time.Now()
	b := m
	b.MachineID, b.Generation, b.CreatedAt = "m1", 7, time.Now().Add(time.Hour)
	if checkpoint.ContentHash(a) != checkpoint.ContentHash(b) {
		t.Fatal("hash must not depend on timestamps or generation")
	}
	c, err := checkpoint.ParseCaptureTar(context.Background(), bytes.NewReader(fixtureTar(t, "{}")), newBlobs(t), "/workspace", checkpoint.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	c.Repos[0].Untracked[1].Blob = sha("changed")
	if checkpoint.ContentHash(a) == checkpoint.ContentHash(c) {
		t.Fatal("hash must change with content")
	}
}

func readTar(t *testing.T, r io.Reader) map[string]tarEntry {
	t.Helper()
	out := map[string]tarEntry{}
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(tr)
		out[h.Name] = tarEntry{name: h.Name, body: string(b), mode: h.Mode, link: h.Linkname}
	}
}

func TestWriteRestoreTar(t *testing.T) {
	ctx := context.Background()
	blobs := newBlobs(t)
	m, err := checkpoint.ParseCaptureTar(ctx, bytes.NewReader(fixtureTar(t, "{}\n")), blobs, "/workspace", checkpoint.DefaultLimits())
	if err != nil {
		t.Fatal(err)
	}
	// Worktrees listed first in the manifest still come after main checkouts in the tar.
	m.Repos[0], m.Repos[1] = m.Repos[1], m.Repos[0]
	var buf bytes.Buffer
	if err := checkpoint.WriteRestoreTar(ctx, &buf, m, blobs); err != nil {
		t.Fatal(err)
	}
	got := readTar(t, &buf)
	want := map[string]string{
		"cp/version":                              "1",
		"cp/repos/0/path":                         "/workspace/app",
		"cp/repos/0/kind":                         "main",
		"cp/repos/0/head":                         "abc123",
		"cp/repos/0/branch":                       "main",
		"cp/repos/0/upstream":                     "origin/main",
		"cp/repos/0/refs":                         "abc123 refs/heads/main\ndef456 refs/heads/feature\n",
		"cp/repos/0/bundle":                       "BUNDLE",
		"cp/repos/0/staged.patch":                 "STAGED",
		"cp/repos/0/unstaged.patch":               "UNSTAGED",
		"cp/repos/1/path":                         "/workspace/.ton618/worktrees/app/wt",
		"cp/repos/1/kind":                         "worktree",
		"cp/repos/1/worktree_of":                  "/workspace/app",
		"files/app/notes.txt":                     "notes",
		"files/app/tools/run.sh":                  "#!/bin/sh",
		"files/.ton618/worktrees/app/wt/new.txt":  "wt file",
		"files/.ton618/claude/projects/p/s.jsonl": "{}\n",
		"files/scratch/todo.md":                   "todo",
	}
	for name, body := range want {
		e, ok := got[name]
		if !ok || e.body != body {
			t.Fatalf("%s = %q (present %v), want %q", name, e.body, ok, body)
		}
	}
	if got["files/app/tools/run.sh"].mode != 0o755 || got["files/app/link"].link != "notes.txt" {
		t.Fatalf("modes/links not preserved: %+v %+v", got["files/app/tools/run.sh"], got["files/app/link"])
	}
	if _, ok := got["cp/repos/1/bundle"]; ok {
		t.Fatal("worktree must not carry a bundle")
	}

	// A corrupt blob fails instead of restoring bad data.
	key := blobstore.BlobKey(sha("notes"))
	if _, err := blobs.Put(ctx, key, strings.NewReader("tampered")); err != nil {
		t.Fatal(err)
	}
	if err := checkpoint.WriteRestoreTar(ctx, io.Discard, m, blobs); err == nil || !strings.Contains(err.Error(), "corrupt") {
		t.Fatalf("want corrupt blob error, got %v", err)
	}
}

// fakeTarget replays a fixture capture tar and records what a restore streams into stdin.
type fakeTarget struct {
	target.ExecutionTarget
	mu       sync.Mutex
	stdout   []byte
	exitCode int
	stderr   string
	calls    int
	stdin    bytes.Buffer
}

func (f *fakeTarget) ExecStream(ctx context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	f.mu.Lock()
	f.calls++
	stdout, code, stderr := f.stdout, f.exitCode, f.stderr
	f.mu.Unlock()
	inR, inW := io.Pipe()
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(&f.stdin, inR)
		close(done)
	}()
	return target.NewStreamProcess(
		io.NopCloser(bytes.NewReader(stdout)),
		io.NopCloser(strings.NewReader(stderr)),
		inW,
		func() error {
			<-done
			if code != 0 {
				return &exitErr{code}
			}
			return nil
		},
		func() error { return inW.Close() },
	), nil
}

type exitErr struct{ code int }

func (e *exitErr) Error() string { return fmt.Sprintf("exit status %d", e.code) }

type recSink struct {
	telemetry.NoopSink
	mu     sync.Mutex
	events []telemetry.Event
}

func (r *recSink) Event(ev telemetry.Event) {
	r.mu.Lock()
	r.events = append(r.events, ev)
	r.mu.Unlock()
}

func (r *recSink) types() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []string
	for _, e := range r.events {
		out = append(out, e.Type)
	}
	return out
}

func TestServiceCaptureSkipsUnchangedAndRestores(t *testing.T) {
	ctx := context.Background()
	blobs := newBlobs(t)
	store := newMemStore()
	sink := &recSink{}
	ft := &fakeTarget{stdout: fixtureTar(t, "{}\n")}
	svc := checkpoint.NewService(store, blobs, machineexec.Func(func(context.Context, machines.Machine) (target.ExecutionTarget, error) {
		return ft, nil
	}), checkpoint.Options{Telemetry: sink})
	m := machines.Machine{ID: "m1", WorkspaceID: "default", Generation: 3}

	cp1, err := svc.Capture(ctx, m, "idle")
	if err != nil {
		t.Fatal(err)
	}
	if cp1.Status != "committed" || cp1.Generation != 3 || cp1.Reason != "idle" || cp1.Format != 2 || cp1.ManifestKey != "" ||
		!strings.HasPrefix(cp1.ObjectKey, "ckpt/m1/") || !strings.HasSuffix(cp1.ObjectKey, "-"+cp1.ContentHash[:12]+".tar.zst") {
		t.Fatalf("cp1 = %+v", cp1)
	}
	if ok, _ := blobs.Exists(ctx, cp1.ObjectKey); !ok {
		t.Fatal("checkpoint object not stored")
	}
	if keys, _ := blobs.List(ctx, ""); len(keys) != 1 {
		t.Fatalf("a v2 checkpoint is one object, store has %v", keys)
	}

	// Same content (new generation, later time): no new row.
	m.Generation = 4
	cp2, err := svc.Capture(ctx, m, "idle")
	if err != nil || cp2.ID != cp1.ID {
		t.Fatalf("unchanged capture: %+v %v", cp2, err)
	}
	// Changed content: a new committed checkpoint becomes Latest.
	ft.stdout = fixtureTar(t, "{\"more\":1}\n")
	cp3, err := svc.Capture(ctx, m, "manual")
	if err != nil || cp3.ID == cp1.ID || cp3.ContentHash == cp1.ContentHash {
		t.Fatalf("changed capture: %+v %v", cp3, err)
	}
	if latest, ok := svc.Latest(ctx, "m1"); !ok || latest.ID != cp3.ID {
		t.Fatalf("latest = %+v %v", latest, ok)
	}
	if list, _ := svc.List(ctx, "m1", 10); len(list) != 2 || list[1].Status != "superseded" {
		t.Fatalf("list = %+v", list)
	}
	// The superseded checkpoint's object is deleted and its row no longer points at it.
	if ok, _ := blobs.Exists(ctx, cp1.ObjectKey); ok {
		t.Fatal("superseded object was not deleted")
	}
	if old := store.row(cp1.ID); old.ObjectKey != "" || old.SupersededAt == nil {
		t.Fatalf("superseded row = %+v", old)
	}
	if _, err := svc.Get(ctx, "nope"); !errors.Is(err, machines.ErrCheckpointNotFound) {
		t.Fatalf("get unknown: %v", err)
	}

	// Restore streams the tar into the script's stdin.
	ft.stdin.Reset()
	if err := svc.Restore(ctx, m, cp3); err != nil {
		t.Fatal(err)
	}
	got := readTar(t, bytes.NewReader(ft.stdin.Bytes()))
	if got["files/.ton618/claude/projects/p/s.jsonl"].body != "{\"more\":1}\n" || got["cp/repos/0/bundle"].body != "BUNDLE" {
		t.Fatalf("restore tar = %v", got)
	}

	// A failing capture script surfaces its message and records checkpoint.failed.
	ft.exitCode, ft.stderr, ft.stdout = 3, "checkpoint: the checkpoint would be 600 MB, over the 512 MB limit\n", nil
	if _, err := svc.Capture(ctx, m, "idle"); err == nil || !strings.Contains(err.Error(), "over the 512 MB limit") {
		t.Fatalf("failing capture: %v", err)
	}
	ft.stderr = "restore: commit abc of /workspace/app is neither in the checkpoint nor on its remote\n"
	if err := svc.Restore(ctx, m, cp3); err == nil || !strings.Contains(err.Error(), "neither in the checkpoint") {
		t.Fatalf("failing restore: %v", err)
	}
	types := strings.Join(sink.types(), ",")
	for _, want := range []string{telemetry.EventCheckpointCommitted, telemetry.EventCheckpointRestored, telemetry.EventCheckpointFailed, telemetry.EventCheckpointRestoreFailed} {
		if !strings.Contains(types, want) {
			t.Fatalf("missing %s in %s", want, types)
		}
	}
	// Restore refuses non-committed checkpoints.
	if err := svc.Restore(ctx, m, machines.Checkpoint{ID: "x", Status: "failed", Kind: machines.CheckpointPortable}); err == nil {
		t.Fatal("restoring a failed checkpoint must fail")
	}
}

// The embedded scripts must at least parse (bash -n) on every machine that runs tests.
func TestEmbeddedScriptsParse(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash not available")
	}
	for name, script := range map[string]string{"capture": checkpoint.CaptureScript(), "restore": checkpoint.RestoreScript()} {
		cmd := exec.Command(bash, "-n")
		cmd.Stdin = strings.NewReader(script)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s.sh: %v\n%s", name, err, out)
		}
	}
}
