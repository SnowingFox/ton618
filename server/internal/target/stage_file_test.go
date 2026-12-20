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
	forceNoPy3   bool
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
	noPy3 := f.forceNoPy3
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
			args := append([]string(nil), req.Args...)
			if noPy3 && len(args) == 2 && args[0] == "-c" {
				// Simulate a minimal container without python3 so the POSIX sh fallback runs end-to-end.
				args[1] = strings.Replace(args[1], "command -v python3 >/dev/null 2>&1", "false", 1)
			}
			cmd := exec.CommandContext(procCtx, req.Command, args...)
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
	base := t.TempDir()
	subs := []string{"ton618-attachments", "thread-1", "stage-a"}

	payload := []byte("hello local attachment")
	gotPath, err := WriteFileStreamUnder(ctx, tgt, base, subs, "report.txt", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("WriteFileStreamUnder local: %v", err)
	}
	stageDir := filepath.Join(base, "ton618-attachments", "thread-1", "stage-a")
	parent := filepath.Join(base, "ton618-attachments", "thread-1")
	if gotPath != filepath.Join(stageDir, "report.txt") {
		t.Fatalf("path = %q", gotPath)
	}
	for _, d := range []string{filepath.Join(base, "ton618-attachments"), parent, stageDir} {
		st, err := os.Stat(d)
		if err != nil || st.Mode().Perm() != 0o700 {
			t.Fatalf("dir %s mode = %v err=%v, want 0700", d, st, err)
		}
	}
	fst, err := os.Stat(gotPath)
	if err != nil || fst.Mode().Perm() != 0o600 {
		t.Fatalf("file mode = %v err=%v, want 0600", fst, err)
	}
	gotBytes, err := os.ReadFile(gotPath)
	if err != nil || !bytes.Equal(gotBytes, payload) {
		t.Fatalf("file bytes = %q err=%v", gotBytes, err)
	}

	if err := RemoveDirUnder(ctx, tgt, base, subs, true); err != nil {
		t.Fatalf("RemoveDirUnder local: %v", err)
	}
	if _, err := os.Stat(stageDir); !os.IsNotExist(err) {
		t.Fatalf("expected stageDir removed, err=%v", err)
	}
	if _, err := os.Stat(parent); !os.IsNotExist(err) {
		t.Fatalf("expected empty parent pruned, err=%v", err)
	}
}

func TestWriteFileStreamRemoteConcurrentDrainPermsAndCleanup(t *testing.T) {
	for _, mode := range []struct {
		name  string
		noPy3 bool
	}{
		{name: "python3_nofollow", noPy3: false},
		{name: "posix_sh_fallback", noPy3: true},
	} {
		t.Run(mode.name, func(t *testing.T) {
			ctx := context.Background()
			base := t.TempDir()
			subs := []string{"ton618-attachments", "thr-remote", "stage-01"}
			parent := filepath.Join(base, "ton618-attachments", "thr-remote")
			stageDir := filepath.Join(parent, "stage-01")

			tgt := &fakeRemoteLocalKindTarget{
				emitNoise:    true,
				execRealBash: true,
				forceNoPy3:   mode.noPy3,
			}

			payload := bytes.Repeat([]byte("remote-blob-data-"), 4096)
			gotPath, err := WriteFileStreamUnder(ctx, tgt, base, subs, "payload.bin", bytes.NewReader(payload))
			if err != nil {
				t.Fatalf("WriteFileStreamUnder remote (%s): %v", mode.name, err)
			}
			if len(tgt.streamCalls) != 1 {
				t.Fatalf("expected 1 ExecStream call, got %d", len(tgt.streamCalls))
			}
			script := strings.Join(tgt.streamCalls[0].Args, " ")
			if strings.Contains(script, "mkdir -p") {
				t.Fatalf("remote staging must NOT use mkdir -p (YM-255-1): %s", script)
			}
			if !strings.Contains(script, "O_NOFOLLOW") || !strings.Contains(script, "mkdir -m 700") {
				t.Fatalf("remote staging missing no-follow/0700 guards: %s", script)
			}

			for _, d := range []string{filepath.Join(base, "ton618-attachments"), parent, stageDir} {
				st, err := os.Stat(d)
				if err != nil || st.Mode().Perm() != 0o700 {
					t.Fatalf("remote dir %s perm = %v err=%v, want 0700", d, st, err)
				}
			}
			fst, err := os.Stat(gotPath)
			if err != nil || fst.Mode().Perm() != 0o600 {
				t.Fatalf("remote file perm = %v err=%v, want 0600", fst, err)
			}
			gotBytes, err := os.ReadFile(gotPath)
			if err != nil || !bytes.Equal(gotBytes, payload) {
				t.Fatalf("remote file bytes mismatch (len=%d want=%d, err=%v)", len(gotBytes), len(payload), err)
			}

			if err := RemoveDirUnder(ctx, tgt, base, subs, true); err != nil {
				t.Fatalf("RemoveDirUnder remote: %v", err)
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
		})
	}
}

func TestWriteFileStreamRemotePropagatesStderrOnFailure(t *testing.T) {
	ctx := context.Background()
	tgt := &fakeRemoteLocalKindTarget{
		emitNoise:  false,
		failStream: true,
	}
	_, err := WriteFileStreamUnder(ctx, tgt, "/tmp", []string{"ton618-test-fail"}, "big.bin", bytes.NewReader(bytes.Repeat([]byte("A"), 256*1024)))
	if err == nil || !strings.Contains(err.Error(), "disk full on remote sandbox") {
		t.Fatalf("expected stderr reason in error, got %v", err)
	}
}

// TestWriteFileStreamUnderRejectsSymlinkedParentDirs verifies YM-255-1 across local (os.Root +
// O_NOFOLLOW) and remote (python3 -I O_NOFOLLOW AND POSIX sh fallback): pre-created symlinks at
// the staging root (ton618-attachments), thread parent directory, stage directory, or destination
// file — including relative symlinks inside baseDir — must all fail closed with ErrSymlinkRejected
// and NEVER write, overwrite, or delete anything outside the staging root.
func TestWriteFileStreamUnderRejectsSymlinkedParentDirs(t *testing.T) {
	ctx := context.Background()

	targets := []struct {
		name string
		mk   func(t *testing.T) ExecutionTarget
	}{
		{name: "local_os_root", mk: func(t *testing.T) ExecutionTarget { return NewLocalTarget(t.TempDir(), "", nil) }},
		{name: "remote_python3", mk: func(*testing.T) ExecutionTarget { return &fakeRemoteLocalKindTarget{execRealBash: true} }},
		{name: "remote_posix_sh", mk: func(*testing.T) ExecutionTarget { return &fakeRemoteLocalKindTarget{execRealBash: true, forceNoPy3: true} }},
	}

	for _, tg := range targets {
		t.Run(tg.name, func(t *testing.T) {
			execTgt := tg.mk(t)

			// 1. Pre-created symlink at root `ton618-attachments` pointing to an outside victim dir.
			t.Run("root_symlink_outside", func(t *testing.T) {
				base := t.TempDir()
				victim := t.TempDir()
				sentinel := filepath.Join(victim, "keep.txt")
				if err := os.WriteFile(sentinel, []byte("precious"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(victim, filepath.Join(base, "ton618-attachments")); err != nil {
					t.Fatal(err)
				}
				subs := []string{"ton618-attachments", "thr-1", "stage-1"}
				if _, err := WriteFileStreamUnder(ctx, execTgt, base, subs, "pwn.txt", strings.NewReader("evil")); !errors.Is(err, ErrSymlinkRejected) {
					t.Fatalf("expected ErrSymlinkRejected on root symlink, got %v", err)
				}
				if entries, _ := os.ReadDir(victim); len(entries) != 1 || entries[0].Name() != "keep.txt" {
					t.Fatalf("victim directory mutated through root symlink: %v", entries)
				}
				if err := RemoveDirUnder(ctx, execTgt, base, subs, true); !errors.Is(err, ErrSymlinkRejected) {
					t.Fatalf("RemoveDirUnder on root symlink: want ErrSymlinkRejected, got %v", err)
				}
				if got, err := os.ReadFile(sentinel); err != nil || string(got) != "precious" {
					t.Fatalf("victim sentinel damaged after RemoveDirUnder: %q err=%v", got, err)
				}
			})

			// 2. Pre-created RELATIVE symlink inside baseDir (tests that os.Root relative-symlink
			// following is blocked by explicit Lstat + O_NOFOLLOW).
			t.Run("root_relative_symlink_inside_base", func(t *testing.T) {
				base := t.TempDir()
				victim := filepath.Join(base, "victim-inside-base")
				if err := os.Mkdir(victim, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("victim-inside-base", filepath.Join(base, "ton618-attachments")); err != nil {
					t.Fatal(err)
				}
				subs := []string{"ton618-attachments", "thr-rel", "stage-1"}
				if _, err := WriteFileStreamUnder(ctx, execTgt, base, subs, "pwn.txt", strings.NewReader("evil")); !errors.Is(err, ErrSymlinkRejected) {
					t.Fatalf("expected ErrSymlinkRejected on relative root symlink, got %v", err)
				}
				if entries, _ := os.ReadDir(victim); len(entries) != 0 {
					t.Fatalf("relative symlink target inside base mutated: %v", entries)
				}
			})

			// 3. Pre-created symlink at `<threadDir>` (`ton618-attachments/thr-1` -> outside victim).
			t.Run("thread_dir_symlink", func(t *testing.T) {
				base := t.TempDir()
				victim := t.TempDir()
				victimStage := filepath.Join(victim, "stage-1")
				if err := os.Mkdir(victimStage, 0o700); err != nil {
					t.Fatal(err)
				}
				victimFile := filepath.Join(victimStage, "target.txt")
				if err := os.WriteFile(victimFile, []byte("original-content"), 0o600); err != nil {
					t.Fatal(err)
				}
				rootDir := filepath.Join(base, "ton618-attachments")
				if err := os.Mkdir(rootDir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(victim, filepath.Join(rootDir, "thr-1")); err != nil {
					t.Fatal(err)
				}
				subs := []string{"ton618-attachments", "thr-1", "stage-1"}
				if _, err := WriteFileStreamUnder(ctx, execTgt, base, subs, "target.txt", strings.NewReader("overwritten")); !errors.Is(err, ErrSymlinkRejected) {
					t.Fatalf("expected ErrSymlinkRejected on threadDir symlink, got %v", err)
				}
				if got, err := os.ReadFile(victimFile); err != nil || string(got) != "original-content" {
					t.Fatalf("victim file overwritten through threadDir symlink! got=%q err=%v", got, err)
				}
				if err := RemoveDirUnder(ctx, execTgt, base, subs, true); !errors.Is(err, ErrSymlinkRejected) {
					t.Fatalf("RemoveDirUnder on threadDir symlink: want ErrSymlinkRejected, got %v", err)
				}
				if got, err := os.ReadFile(victimFile); err != nil || string(got) != "original-content" {
					t.Fatalf("victim file deleted through RemoveDirUnder! got=%q err=%v", got, err)
				}
			})

			// 4. Pre-created symlink at destination file inside stageDir.
			t.Run("dest_file_symlink", func(t *testing.T) {
				base := t.TempDir()
				victimFile := filepath.Join(t.TempDir(), "host.conf")
				if err := os.WriteFile(victimFile, []byte("keep-host"), 0o600); err != nil {
					t.Fatal(err)
				}
				stageDir := filepath.Join(base, "ton618-attachments", "thr-dst", "stage-1")
				if err := os.MkdirAll(stageDir, 0o700); err != nil {
					t.Fatal(err)
				}
				_ = os.Chmod(filepath.Join(base, "ton618-attachments"), 0o700)
				_ = os.Chmod(filepath.Join(base, "ton618-attachments", "thr-dst"), 0o700)
				_ = os.Chmod(stageDir, 0o700)
				if err := os.Symlink(victimFile, filepath.Join(stageDir, "report.txt")); err != nil {
					t.Fatal(err)
				}
				subs := []string{"ton618-attachments", "thr-dst", "stage-1"}
				if _, err := WriteFileStreamUnder(ctx, execTgt, base, subs, "report.txt", strings.NewReader("clobbered")); !errors.Is(err, ErrSymlinkRejected) {
					t.Fatalf("expected ErrSymlinkRejected on dest file symlink, got %v", err)
				}
				if got, err := os.ReadFile(victimFile); err != nil || string(got) != "keep-host" {
					t.Fatalf("victim host file mutated! got=%q err=%v", got, err)
				}
			})
		})
	}
}
