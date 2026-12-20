package turn

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// remoteLocalKindTurnTarget simulates node.remoteExecutionTarget (Kind() == "local") for
// Cloud sandboxes, Workstreams, and paired remote devices.
type remoteLocalKindTurnTarget struct {
	mu           sync.Mutex
	stagedWrites map[string][]byte
	cleanupCmds  []string
}

func (r *remoteLocalKindTurnTarget) Kind() string { return string(protocol.TargetKindLocal) }
func (r *remoteLocalKindTurnTarget) CheckHealth(context.Context) target.HealthStatus {
	return target.HealthStatus{Healthy: true}
}
func (r *remoteLocalKindTurnTarget) ProbeHarnesses(context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return nil
}
func (r *remoteLocalKindTurnTarget) ListFiles(context.Context, string, string, int) ([]string, error) {
	return nil, nil
}
func (r *remoteLocalKindTurnTarget) ListDirs(context.Context, string, int) ([]protocol.DirEntry, error) {
	return nil, nil
}
func (r *remoteLocalKindTurnTarget) ListBranches(context.Context, string) (*protocol.BranchList, error) {
	return &protocol.BranchList{}, nil
}
func (r *remoteLocalKindTurnTarget) GitStatusAndDiff(context.Context, string) (*protocol.GitStatusAndDiff, error) {
	return &protocol.GitStatusAndDiff{}, nil
}
func (r *remoteLocalKindTurnTarget) EnsureWorktree(context.Context, string, string) (string, error) {
	return "", nil
}

func (r *remoteLocalKindTurnTarget) ExecOnce(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	r.mu.Lock()
	r.cleanupCmds = append(r.cleanupCmds, req.Command)
	r.mu.Unlock()
	return &target.ExecResult{ExitCode: 0}, nil
}

func (r *remoteLocalKindTurnTarget) ExecStream(_ context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()
	done := make(chan error, 1)

	go func() {
		defer stdoutW.Close()
		defer stderrW.Close()
		defer stdinR.Close()
		// Emit output concurrently on unbuffered pipes to prove materializeBlobOnTarget drains stdout/stderr.
		_, _ = stdoutW.Write(bytes.Repeat([]byte("S"), 64*1024))
		_, _ = stderrW.Write(bytes.Repeat([]byte("W"), 64*1024))
		data, err := io.ReadAll(stdinR)
		r.mu.Lock()
		if r.stagedWrites == nil {
			r.stagedWrites = map[string][]byte{}
		}
		r.stagedWrites[strings.Join(req.Args, " ")] = data
		r.mu.Unlock()
		done <- err
	}()

	return target.NewStreamProcess(
		stdoutR,
		stderrR,
		stdinW,
		func() error { return <-done },
		func() error {
			_ = stdinW.Close()
			_ = stdinR.Close()
			return nil
		},
	), nil
}

func TestMaterializeBlobOnTargetRemoteLocalKindDoesNotLeakToServerTmp(t *testing.T) {
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	payload := []byte("confidential quarterly spreadsheet bytes")
	blobKey := "attachments/ws-1/sha-demo"
	if _, err := blobs.Put(ctx, blobKey, bytes.NewReader(payload)); err != nil {
		t.Fatalf("blobs.Put: %v", err)
	}
	row := protocol.UploadedAttachment{
		ID:          "att-remote-1234567890",
		WorkspaceID: "ws-1",
		BlobKey:     blobKey,
		Filename:    "Q4 Report.csv",
		MimeType:    "text/csv",
		SizeBytes:   int64(len(payload)),
	}

	// 1. Remote target reporting Kind() == "local" MUST stream via ExecStream and NEVER write to server /tmp.
	remote := &remoteLocalKindTurnTarget{}
	remotePath, cleanupRemote, err := materializeBlobOnTarget(ctx, blobs, row, "thr-cloud-1", remote)
	if err != nil {
		t.Fatalf("materializeBlobOnTarget remote: %v", err)
	}
	if !strings.HasPrefix(remotePath, "/tmp/ton618-attachments/thr-cloud-1/") {
		t.Fatalf("unexpected remotePath: %q", remotePath)
	}
	if _, err := os.Stat(remotePath); !os.IsNotExist(err) {
		t.Fatalf("remote attachment leaked onto server host disk at %s", remotePath)
	}
	if len(remote.stagedWrites) != 1 {
		t.Fatalf("expected 1 ExecStream write on remote target, got %d", len(remote.stagedWrites))
	}
	for cmd, data := range remote.stagedWrites {
		if strings.Contains(cmd, "mkdir -p") {
			t.Fatalf("remote staging must NOT use mkdir -p (YM-255-1): %s", cmd)
		}
		if !strings.Contains(cmd, "O_NOFOLLOW") || !strings.Contains(cmd, "mkdir -m 700") || !strings.Contains(cmd, filepath.Base(remotePath)) {
			t.Fatalf("remote staging command missing no-follow/0700 or target file: %s", cmd)
		}
		if !bytes.Equal(data, payload) {
			t.Fatalf("remote staged bytes mismatch: got %q want %q", data, payload)
		}
	}
	cleanupRemote(ctx)
	cleanupRemote(ctx) // idempotent
	if len(remote.cleanupCmds) != 1 || !strings.Contains(remote.cleanupCmds[0], "rm -rf -- ") || !strings.Contains(remote.cleanupCmds[0], filepath.Base(filepath.Dir(remotePath))) {
		t.Fatalf("expected single remote rm -rf cleanup for %s, got %v", filepath.Dir(remotePath), remote.cleanupCmds)
	}

	// 2. Host-local *target.LocalTarget writes with 0700/0600 perms and cleans up cleanly.
	localTgt := target.NewLocalTarget(t.TempDir(), "", nil)
	localPath, cleanupLocal, err := materializeBlobOnTarget(ctx, blobs, row, "thr-local-1", localTgt)
	if err != nil {
		t.Fatalf("materializeBlobOnTarget local: %v", err)
	}
	gotBytes, err := os.ReadFile(localPath)
	if err != nil || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("local staged bytes = %q err=%v", gotBytes, err)
	}
	if st, err := os.Stat(filepath.Dir(localPath)); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("local stage dir perm = %v err=%v, want 0700", st, err)
	}
	cleanupLocal(ctx)
	if _, err := os.Stat(filepath.Dir(localPath)); !os.IsNotExist(err) {
		t.Fatalf("expected local staged dir removed after cleanup, err=%v", err)
	}
}

func TestTurnResourcesCleanupRunsLIFOAndLateAddRunsImmediately(t *testing.T) {
	var order []string
	res := &turnResources{}
	res.addCleanup(func(context.Context) { order = append(order, "sandbox-lease") })
	res.addCleanup(func(context.Context) { order = append(order, "codex-auth") })
	res.addCleanup(func(context.Context) { order = append(order, "staged-attachments") })

	res.release("completed", "")
	want := []string{"staged-attachments", "codex-auth", "sandbox-lease"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("cleanup order = %v, want LIFO %v", order, want)
	}

	lateRan := false
	res.addCleanup(func(context.Context) { lateRan = true })
	if !lateRan {
		t.Fatal("cleanup registered after release must run immediately instead of leaking")
	}
}

func TestMaterializeBlobOnTargetRejectsSymlinkedThreadDir(t *testing.T) {
	ctx := context.Background()
	blobs, err := blobstore.NewLocalFS(t.TempDir())
	if err != nil {
		t.Fatalf("NewLocalFS: %v", err)
	}
	blobKey := "attachments/ws-1/sha-sym"
	if _, err := blobs.Put(ctx, blobKey, strings.NewReader("secret-attachment")); err != nil {
		t.Fatal(err)
	}
	row := protocol.UploadedAttachment{
		ID:          "att-sym-1",
		WorkspaceID: "ws-1",
		BlobKey:     blobKey,
		Filename:    "doc.txt",
		MimeType:    "text/plain",
		SizeBytes:   17,
	}

	// Isolate TMPDIR so the test never collides with real /tmp state while exercising os.TempDir().
	fakeTmp := t.TempDir()
	t.Setenv("TMPDIR", fakeTmp)
	victim := t.TempDir()
	keep := filepath.Join(victim, "keep.txt")
	if err := os.WriteFile(keep, []byte("untouched"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Case 1: Pre-created symlink at <TMPDIR>/ton618-attachments -> victim.
	if err := os.Symlink(victim, filepath.Join(fakeTmp, "ton618-attachments")); err != nil {
		t.Fatal(err)
	}
	localTgt := target.NewLocalTarget(t.TempDir(), "", nil)
	if _, _, err := materializeBlobOnTarget(ctx, blobs, row, "thr-sym-root", localTgt); err == nil || !strings.Contains(err.Error(), "symlinks") {
		t.Fatalf("expected symlink rejection on root ton618-attachments symlink, got %v", err)
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 1 || entries[0].Name() != "keep.txt" {
		t.Fatalf("victim dir mutated via root symlink: %v", entries)
	}

	// Case 2: Real root dir, pre-created symlink at <TMPDIR>/ton618-attachments/thr-sym-child -> victim.
	_ = os.Remove(filepath.Join(fakeTmp, "ton618-attachments"))
	if err := os.Mkdir(filepath.Join(fakeTmp, "ton618-attachments"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, filepath.Join(fakeTmp, "ton618-attachments", "thr-sym-child")); err != nil {
		t.Fatal(err)
	}
	if _, _, err := materializeBlobOnTarget(ctx, blobs, row, "thr-sym-child", localTgt); err == nil || !strings.Contains(err.Error(), "symlinks") {
		t.Fatalf("expected symlink rejection on thread dir symlink, got %v", err)
	}
	if entries, _ := os.ReadDir(victim); len(entries) != 1 || entries[0].Name() != "keep.txt" {
		t.Fatalf("victim dir mutated via thread dir symlink: %v", entries)
	}
}
