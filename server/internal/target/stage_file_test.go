package target

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// fakeRemoteLocalKindTarget simulates node.remoteExecutionTarget: its Kind() returns "local"
// (because the remote daemon runs locally on the remote host / Cloud sandbox), yet it is NOT
// *target.LocalTarget so all filesystem writes must go through ExecStream / ExecOnce.
type fakeRemoteLocalKindTarget struct {
	mu           sync.Mutex
	streamCalls  []ExecRequest
	onceCalls    []ExecRequest
	emitNoise    bool
	failStream   bool
	execRealBash bool
}

func (f *fakeRemoteLocalKindTarget) Kind() string { return string(protocol.TargetKindLocal) }
func (f *fakeRemoteLocalKindTarget) CheckHealth(context.Context) HealthStatus {
	return HealthStatus{Healthy: true}
}
func (f *fakeRemoteLocalKindTarget) ProbeHarnesses(context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return nil
}
func (f *fakeRemoteLocalKindTarget) ListFiles(context.Context, string, string, int) ([]string, error) {
	return nil, nil
}
func (f *fakeRemoteLocalKindTarget) ListDirs(context.Context, string, int) ([]protocol.DirEntry, error) {
	return nil, nil
}
func (f *fakeRemoteLocalKindTarget) ListBranches(context.Context, string) (*protocol.BranchList, error) {
	return &protocol.BranchList{}, nil
}
func (f *fakeRemoteLocalKindTarget) GitStatusAndDiff(context.Context, string) (*protocol.GitStatusAndDiff, error) {
	return &protocol.GitStatusAndDiff{}, nil
}
func (f *fakeRemoteLocalKindTarget) EnsureWorktree(context.Context, string, string) (string, error) {
	return "", nil
}

func (f *fakeRemoteLocalKindTarget) ExecOnce(ctx context.Context, req ExecRequest) (*ExecResult, error) {
	f.mu.Lock()
	f.onceCalls = append(f.onceCalls, req)
	real := f.execRealBash
	f.mu.Unlock()
	if !real {
		return &ExecResult{ExitCode: 0}, nil
	}
	cmd := exec.CommandContext(ctx, "sh", "-c", req.Command)
	var out, errBuf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errBuf
	err := cmd.Run()
	code := 0
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		return nil, err
	}
	return &ExecResult{Stdout: out.String(), Stderr: errBuf.String(), ExitCode: code}, nil
}

func (f *fakeRemoteLocalKindTarget) ExecStream(ctx context.Context, req ExecRequest) (*StreamProcess, error) {
	f.mu.Lock()
	f.streamCalls = append(f.streamCalls, req)
	noise := f.emitNoise
	fail := f.failStream
	real := f.execRealBash
	f.mu.Unlock()

	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()

	procCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)

	go func() {
		defer stdoutW.Close()
		defer stderrW.Close()
		defer stdinR.Close()

		if noise {
			// Write substantial chatter BEFORE reading stdin on unbuffered pipes:
			// if the caller does not drain stdout/stderr concurrently, this deadlocks immediately.
			_, _ = stdoutW.Write(bytes.Repeat([]byte("O"), 128*1024))
			_, _ = stderrW.Write(bytes.Repeat([]byte("E"), 128*1024))
		}
		if fail {
			_, _ = stderrW.Write([]byte("disk full on remote sandbox\n"))
			_ = stdinR.CloseWithError(io.ErrClosedPipe)
			done <- errors.New("exit status 1")
			return
		}
		if real {
			cmd := exec.CommandContext(procCtx, req.Command, req.Args...)
			cmd.Stdin = stdinR
			cmd.Stdout = stdoutW
			cmd.Stderr = stderrW
			done <- cmd.Run()
			return
		}
		_, _ = io.Copy(io.Discard, stdinR)
		done <- nil
	}()

	return NewStreamProcess(
		stdoutR,
		stderrR,
		stdinW,
		func() error { return <-done },
		func() error {
			cancel()
			_ = stdinW.Close()
			_ = stdinR.Close()
			return nil
		},
	), nil
}

func TestIsHostLocal(t *testing.T) {
	if !IsHostLocal(NewLocalTarget(t.TempDir(), "", nil)) {
		t.Fatal("expected *LocalTarget to be host-local")
	}
	if IsHostLocal(&fakeRemoteLocalKindTarget{}) {
		t.Fatal("remote target with Kind()==local must NOT be treated as host-local")
	}
	if IsHostLocal(nil) {
		t.Fatal("nil target must not be host-local")
	}
}

func TestWriteFileStreamHostLocalAndCleanup(t *testing.T) {
	ctx := context.Background()
	tgt := NewLocalTarget(t.TempDir(), "", nil)
	parent := filepath.Join(t.TempDir(), "thread-1")
	stageDir := filepath.Join(parent, "stage-a")

	payload := []byte("hello local attachment")
	gotPath, err := WriteFileStream(ctx, tgt, stageDir, "report.txt", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("WriteFileStream local: %v", err)
	}
	if gotPath != filepath.Join(stageDir, "report.txt") {
		t.Fatalf("path = %q", gotPath)
	}
	st, err := os.Stat(stageDir)
	if err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("stage dir mode = %v err=%v, want 0700", st, err)
	}
	fst, err := os.Stat(gotPath)
	if err != nil || fst.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v err=%v, want 0600", fst, err)
	}
	gotBytes, err := os.ReadFile(gotPath)
	if err != nil || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("file bytes = %q err=%v", gotBytes, err)
	}

	if err := RemoveDir(ctx, tgt, stageDir, parent); err != nil {
		t.Fatalf("RemoveDir local: %v", err)
	}
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("expected stageDir removed, err=%v", err)
	}
	if _, err := os.Stat(parent); !os.IsNotExist(err) {
		t.Fatalf("expected empty parent pruned, err=%v", err)
	}
}

func TestWriteFileStreamRemoteConcurrentDrainPermsAndCleanup(t *testing.T) {
	ctx := context.Background()
	remoteRoot := t.TempDir()
	parent := filepath.Join(remoteRoot, "thr-remote")
	stageDir := filepath.Join(parent, "stage-01")

	tgt := &fakeRemoteLocalKindTarget{
		emitNoise:    true,
		execRealBash: true,
	}

	payload := bytes.Repeat([]byte("remote-blob-data-"), 4096)
	gotPath, err := WriteFileStream(ctx, tgt, stageDir, "payload.bin", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("WriteFileStream remote: %v", err)
	}
	if len(tgt.streamCalls) != 1 {
		t.Fatalf("expected 1 ExecStream call, got %d", len(tgt.streamCalls))
	}
	if !strings.Contains(strings.Join(tgt.streamCalls[0].Args, " "), "mkdir -p -m 700") {
		t.Fatalf("remote command missing mkdir -p -m 700: %v", tgt.streamCalls[0].Args)
	}

	st, err := os.Stat(stageDir)
	if err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("remote stage dir perm = %v err=%v, want 0700", st, err)
	}
	fst, err := os.Stat(gotPath)
	if err != nil || fst.Mode().Perm() != 0o600 {
		t.Fatalf("remote file perm = %v err=%v, want 0600", fst, err)
	}
	gotBytes, err := os.ReadFile(gotPath)
	if err != nil || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("remote file bytes mismatch (len=%d want=%d, err=%v)", len(gotBytes), len(payload), err)
	}

	if err := RemoveDir(ctx, tgt, stageDir, parent); err != nil {
		t.Fatalf("RemoveDir remote: %v", err)
	}
	if len(tgt.onceCalls) != 1 {
		t.Fatalf("expected 1 ExecOnce cleanup call, got %d", len(tgt.onceCalls))
	}
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("expected remote stageDir removed, err=%v", err)
	}
	if _, err := os.Stat(parent); !os.IsNotExist(err) {
		t.Fatalf("expected empty remote parent pruned, err=%v", err)
	}
}

func TestWriteFileStreamRemotePropagatesStderrOnFailure(t *testing.T) {
	ctx := context.Background()
	tgt := &fakeRemoteLocalKindTarget{
		emitNoise:  false,
		failStream: true,
	}
	_, err := WriteFileStream(ctx, tgt, "/tmp/ton618-test-fail", "big.bin", bytes.NewReader(bytes.Repeat([]byte("A"), 256*1024)))
	if err == nil || !strings.Contains(err.Error(), "disk full on remote sandbox") {
		t.Fatalf("expected stderr reason in error, got %v", err)
	}
}
