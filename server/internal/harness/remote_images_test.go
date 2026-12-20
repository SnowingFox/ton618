package harness_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// remoteLocalKindImageTarget simulates RemoteDaemonNode.Target (Kind() == "local") without
// touching the server's local filesystem — all staged images are captured strictly from ExecStream.
type remoteLocalKindImageTarget struct {
	mu           sync.Mutex
	stagedFiles  map[string][]byte
	cleanedCmds  []string
	streamCalls  []target.ExecRequest
	execHandler  func(ctx context.Context, req target.ExecRequest, stdin io.Reader, stdout, stderr io.Writer) error
}

func (r *remoteLocalKindImageTarget) Kind() string { return string(protocol.TargetKindLocal) }
func (r *remoteLocalKindImageTarget) CheckHealth(context.Context) target.HealthStatus {
	return target.HealthStatus{Healthy: true}
}
func (r *remoteLocalKindImageTarget) ProbeHarnesses(context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return nil
}
func (r *remoteLocalKindImageTarget) ListFiles(context.Context, string, string, int) ([]string, error) {
	return nil, nil
}
func (r *remoteLocalKindImageTarget) ListDirs(context.Context, string, int) ([]protocol.DirEntry, error) {
	return nil, nil
}
func (r *remoteLocalKindImageTarget) ListBranches(context.Context, string) (*protocol.BranchList, error) {
	return &protocol.BranchList{}, nil
}
func (r *remoteLocalKindImageTarget) GitStatusAndDiff(context.Context, string) (*protocol.GitStatusAndDiff, error) {
	return &protocol.GitStatusAndDiff{}, nil
}
func (r *remoteLocalKindImageTarget) EnsureWorktree(context.Context, string, string) (string, error) {
	return "", nil
}

func (r *remoteLocalKindImageTarget) ExecOnce(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	r.mu.Lock()
	r.cleanedCmds = append(r.cleanedCmds, req.Command)
	r.mu.Unlock()
	return &target.ExecResult{ExitCode: 0}, nil
}

func (r *remoteLocalKindImageTarget) ExecStream(ctx context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	r.mu.Lock()
	r.streamCalls = append(r.streamCalls, req)
	h := r.execHandler
	r.mu.Unlock()

	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	stderrR, stderrW := io.Pipe()
	done := make(chan error, 1)

	go func() {
		defer stdoutW.Close()
		defer stderrW.Close()
		defer stdinR.Close()
		if req.Command == "sh" && len(req.Args) == 2 && req.Args[0] == "-c" {
			data, err := io.ReadAll(stdinR)
			r.mu.Lock()
			if r.stagedFiles == nil {
				r.stagedFiles = map[string][]byte{}
			}
			r.stagedFiles[req.Args[1]] = data
			r.mu.Unlock()
			done <- err
			return
		}
		if h != nil {
			done <- h(ctx, req, stdinR, stdoutW, stderrW)
			return
		}
		_, _ = io.Copy(io.Discard, stdinR)
		done <- nil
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

func TestWriteTempImageFilesOnTargetRemoteVsHostLocal(t *testing.T) {
	ctx := context.Background()
	att := btwImageAttachment()
	rawPNG, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(btwTestPNG, "data:image/png;base64,"))
	if err != nil {
		t.Fatal(err)
	}

	// 1. Remote target reporting Kind() == "local" MUST stage via ExecStream and NEVER create files on server /tmp.
	remote := &remoteLocalKindImageTarget{}
	paths, cleanup, err := harness.WriteTempImageFilesOnTarget(ctx, remote, []protocol.TurnAttachment{att})
	if err != nil {
		t.Fatalf("WriteTempImageFilesOnTarget remote: %v", err)
	}
	if len(paths) != 1 || !strings.HasPrefix(paths[0], "/tmp/ton618-img-") {
		t.Fatalf("unexpected remote paths: %v", paths)
	}
	if _, statErr := os.Stat(paths[0]); !os.IsNotExist(statErr) {
		t.Fatalf("remote image MUST NOT exist on server host filesystem at %s", paths[0])
	}
	if len(remote.stagedFiles) != 1 {
		t.Fatalf("expected 1 ExecStream stage call on remote target, got %d", len(remote.stagedFiles))
	}
	for cmd, data := range remote.stagedFiles {
		if strings.Contains(cmd, "mkdir -p") {
			t.Fatalf("remote image staging must NOT use mkdir -p (YM-255-1): %s", cmd)
		}
		if !strings.Contains(cmd, "O_NOFOLLOW") || !strings.Contains(cmd, "mkdir -m 700") || !strings.Contains(cmd, filepath.Base(paths[0])) {
			t.Fatalf("unexpected remote stage command: %s", cmd)
		}
		if !bytes.Equal(data, rawPNG) {
			t.Fatalf("staged remote image bytes mismatch: got %d want %d", len(data), len(rawPNG))
		}
	}
	cleanup()
	// Calling cleanup twice is idempotent (only 1 remote rm -rf RPC).
	cleanup()
	if len(remote.cleanedCmds) != 1 || !strings.Contains(remote.cleanedCmds[0], "rm -rf -- ") || !strings.Contains(remote.cleanedCmds[0], filepath.Base(filepath.Dir(paths[0]))) {
		t.Fatalf("expected single remote rm -rf cleanup for %s, got %v", filepath.Dir(paths[0]), remote.cleanedCmds)
	}

	// 2. Host-local *target.LocalTarget writes to local OS temp dir and cleans up cleanly.
	localTgt := target.NewLocalTarget(t.TempDir(), "", nil)
	localPaths, localCleanup, err := harness.WriteTempImageFilesOnTarget(ctx, localTgt, []protocol.TurnAttachment{att})
	if err != nil {
		t.Fatalf("WriteTempImageFilesOnTarget local: %v", err)
	}
	if len(localPaths) != 1 {
		t.Fatalf("expected 1 local path, got %v", localPaths)
	}
	got, err := os.ReadFile(localPaths[0])
	if err != nil || !bytes.Equal(got, rawPNG) {
		t.Fatalf("local temp image read mismatch: err=%v len=%d", err, len(got))
	}
	localCleanup()
	if _, err := os.Stat(filepath.Dir(localPaths[0])); !os.IsNotExist(err) {
		t.Fatalf("expected local temp image dir removed, err=%v", err)
	}
}

func TestCodexAndOpenCodeFallbackStageImagesOnRemoteTarget(t *testing.T) {
	ctx := context.Background()
	att := btwImageAttachment()

	t.Run("codex exec fallback", func(t *testing.T) {
		var seenCodexArgs []string
		remote := &remoteLocalKindImageTarget{
			execHandler: func(_ context.Context, req target.ExecRequest, _ io.Reader, stdout, _ io.Writer) error {
				if req.Command == "codex" {
					seenCodexArgs = append([]string(nil), req.Args...)
					_, _ = io.WriteString(stdout, `{"type":"item.completed","item":{"type":"agent_message","text":"done"}}`+"\n")
				}
				return nil
			},
		}
		runner := harness.NewCodexRunner(nil)
		// Pass a non-app-server target: app-server handshake fails immediately on empty stdout and
		// falls back to `codex exec`, which stages the image via ExecStream on remote and cleans up!
		active, err := runner.StartTurn(ctx, remote, harness.TurnRequest{
			ThreadID:    "thr-codex-remote",
			TurnID:      "turn-1",
			Prompt:      "inspect image",
			Attachments: []protocol.TurnAttachment{att},
		}, harness.Callbacks{})
		if err != nil {
			t.Fatalf("Codex StartTurn: %v", err)
		}
		if _, err := active.Wait(); err != nil {
			t.Fatalf("Codex Wait: %v", err)
		}
		if len(remote.stagedFiles) != 1 {
			t.Fatalf("expected 1 remote image staged for codex exec, got %d", len(remote.stagedFiles))
		}
		foundFlag := false
		for i, a := range seenCodexArgs {
			if a == "-i" && i+1 < len(seenCodexArgs) && strings.HasPrefix(seenCodexArgs[i+1], "/tmp/ton618-img-") {
				foundFlag = true
				if _, err := os.Stat(seenCodexArgs[i+1]); !os.IsNotExist(err) {
					t.Fatalf("codex remote image leaked onto server host disk at %s", seenCodexArgs[i+1])
				}
			}
		}
		if !foundFlag {
			t.Fatalf("codex exec missing remote -i flag: %v", seenCodexArgs)
		}
		if len(remote.cleanedCmds) != 1 {
			t.Fatalf("expected remote image cleanup after codex turn end, got %v", remote.cleanedCmds)
		}
	})

	t.Run("opencode run fallback", func(t *testing.T) {
		var seenOpenCodeArgs []string
		remote := &remoteLocalKindImageTarget{
			execHandler: func(_ context.Context, req target.ExecRequest, _ io.Reader, stdout, _ io.Writer) error {
				if req.Command == "opencode" {
					seenOpenCodeArgs = append([]string(nil), req.Args...)
					_, _ = io.WriteString(stdout, `{"type":"text","part":{"text":"done"}}`+"\n")
				}
				return nil
			},
		}
		runner := harness.NewOpenCodeRunner(nil)
		active, err := runner.StartTurn(ctx, remote, harness.TurnRequest{
			ThreadID:    "thr-opencode-remote",
			TurnID:      "turn-2",
			Prompt:      "inspect image",
			Attachments: []protocol.TurnAttachment{att},
		}, harness.Callbacks{})
		if err != nil {
			t.Fatalf("OpenCode StartTurn: %v", err)
		}
		if _, err := active.Wait(); err != nil {
			t.Fatalf("OpenCode Wait: %v", err)
		}
		if len(remote.stagedFiles) != 1 {
			t.Fatalf("expected 1 remote image staged for opencode run, got %d", len(remote.stagedFiles))
		}
		foundFlag := false
		for i, a := range seenOpenCodeArgs {
			if a == "-f" && i+1 < len(seenOpenCodeArgs) && strings.HasPrefix(seenOpenCodeArgs[i+1], "/tmp/ton618-img-") {
				foundFlag = true
				if _, err := os.Stat(seenOpenCodeArgs[i+1]); !os.IsNotExist(err) {
					t.Fatalf("opencode remote image leaked onto server host disk at %s", seenOpenCodeArgs[i+1])
				}
			}
		}
		if !foundFlag {
			t.Fatalf("opencode run missing remote -f flag: %v", seenOpenCodeArgs)
		}
		if len(remote.cleanedCmds) != 1 {
			t.Fatalf("expected remote image cleanup after opencode turn end, got %v", remote.cleanedCmds)
		}
	})
}
