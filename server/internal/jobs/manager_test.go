package jobs_test

import (
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/jobs"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

type memJobStore struct {
	mu      sync.Mutex
	targets map[string]protocol.ExecutionTarget
}

func newMemJobStore() *memJobStore {
	return &memJobStore{
		targets: map[string]protocol.ExecutionTarget{
			"local-target": {
				ID:         "local-target",
				WorkspaceID: "default",
				NodeID:     "local-node",
				Name:       "Local Machine",
				Kind:       protocol.TargetKindLocal,
				Status:     protocol.TargetStatusOnline,
				DefaultCwd: "/tmp",
			},
		},
	}
}

func (s *memJobStore) GetTarget(_ context.Context, id string) (protocol.ExecutionTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.targets[id]
	if !ok {
		return protocol.ExecutionTarget{}, errors.New("not found")
	}
	return t, nil
}

func (s *memJobStore) CreateTarget(_ context.Context, t protocol.ExecutionTarget) (protocol.ExecutionTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t.ID == "" {
		t.ID = uuid.NewString()
	}
	s.targets[t.ID] = t
	return t, nil
}

func (s *memJobStore) UpdateTargetProbe(_ context.Context, id string, status protocol.TargetStatus, probeErr string, harnesses []protocol.HarnessProbeInfo) (protocol.ExecutionTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.targets[id]
	if !ok {
		return protocol.ExecutionTarget{}, errors.New("not found")
	}
	t.Status = status
	t.Error = probeErr
	t.Harnesses = harnesses
	s.targets[id] = t
	return t, nil
}

type fakeJobTarget struct {
	execOnceFn   func(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error)
	execStreamFn func(ctx context.Context, req target.ExecRequest, stdout, stderr io.Writer) error
	probes       map[protocol.HarnessID]protocol.HarnessProbeInfo
}

func (t *fakeJobTarget) Kind() string { return "local" }
func (t *fakeJobTarget) CheckHealth(context.Context) target.HealthStatus {
	return target.HealthStatus{Healthy: true}
}
func (t *fakeJobTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if t.execOnceFn != nil {
		return t.execOnceFn(ctx, req)
	}
	return &target.ExecResult{ExitCode: 0}, nil
}
func (t *fakeJobTarget) ExecStream(ctx context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	outR, outW := io.Pipe()
	errR, errW := io.Pipe()
	inR, inW := io.Pipe()
	done := make(chan struct{})
	var waitErr error
	go func() {
		defer close(done)
		defer outW.Close()
		defer errW.Close()
		defer inR.Close()
		if t.execStreamFn != nil {
			waitErr = t.execStreamFn(ctx, req, outW, errW)
		}
	}()
	return target.NewStreamProcess(outR, errR, inW, func() error {
		<-done
		return waitErr
	}, func() error {
		_ = inW.Close()
		<-done
		return nil
	}), nil
}
func (t *fakeJobTarget) ProbeHarnesses(context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return t.probes
}
func (t *fakeJobTarget) ListFiles(context.Context, string, string, int) ([]string, error) { return nil, nil }
func (t *fakeJobTarget) ListDirs(context.Context, string, int) ([]protocol.DirEntry, error) {
	return nil, nil
}
func (t *fakeJobTarget) ListBranches(context.Context, string) (*protocol.BranchList, error) {
	return &protocol.BranchList{}, nil
}
func (t *fakeJobTarget) GitStatusAndDiff(context.Context, string) (*protocol.GitStatusAndDiff, error) {
	return &protocol.GitStatusAndDiff{}, nil
}
func (t *fakeJobTarget) EnsureWorktree(context.Context, string, string) (string, error) {
	return "", nil
}

type fakeJobNode struct {
	tgt target.ExecutionTarget
}

func (n *fakeJobNode) Info() protocol.NodeInfo {
	return protocol.NodeInfo{ID: "local-node", Name: "Local Machine", Status: protocol.NodeStatusOnline}
}
func (n *fakeJobNode) Target(protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	return n.tgt, nil
}
func (n *fakeJobNode) ReadFile(context.Context, string) ([]byte, error)          { return nil, nil }
func (n *fakeJobNode) HTTPGetLocal(context.Context, string) ([]byte, int, error) { return nil, 0, nil }
func (n *fakeJobNode) ProxyHTTP(context.Context, node.ProxyHTTPRequest) (*node.ProxyHTTPResponse, error) {
	return nil, errors.New("unused")
}
func (n *fakeJobNode) DiscoverSSH(context.Context) ([]protocol.SSHConfigHost, error) { return nil, nil }
func (n *fakeJobNode) DiscoverDocker(context.Context) ([]protocol.DockerContainerInfo, error) {
	return nil, nil
}

type fakeNodeResolver struct {
	rt node.NodeRuntime
}

func (r fakeNodeResolver) GetNode(string) (node.NodeRuntime, bool) { return r.rt, true }
func (r fakeNodeResolver) DefaultNode() (node.NodeRuntime, bool)   { return r.rt, true }

type recordingBroadcaster struct {
	mu     sync.Mutex
	events []protocol.WorkspaceEvent
}

func (b *recordingBroadcaster) BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent) {
	b.mu.Lock()
	b.events = append(b.events, ev)
	b.mu.Unlock()
}

func TestJobsManagerHarnessInstallStreamsAndReprobes(t *testing.T) {
	store := newMemJobStore()
	broadcaster := &recordingBroadcaster{}

	var seenCmd string
	tgt := &fakeJobTarget{
		execStreamFn: func(_ context.Context, req target.ExecRequest, stdout, stderr io.Writer) error {
			seenCmd = strings.Join(append([]string{req.Command}, req.Args...), " ")
			_, _ = io.WriteString(stdout, "npm downloading @openai/codex\n")
			_, _ = io.WriteString(stderr, "added 42 packages in 2s\n")
			return nil
		},
		probes: map[protocol.HarnessID]protocol.HarnessProbeInfo{
			protocol.HarnessCodex: {
				Harness:   protocol.HarnessCodex,
				Installed: true,
				Version:   "0.99.0",
			},
		},
	}

	mgr := jobs.NewManager(jobs.Dependencies{
		Store:       store,
		Nodes:       fakeNodeResolver{rt: &fakeJobNode{tgt: tgt}},
		Broadcaster: broadcaster,
		WorkspaceID: "default",
	})
	defer mgr.Close()

	job, err := mgr.StartHarnessInstall(context.Background(), "local-target", protocol.HarnessCodex)
	if err != nil {
		t.Fatalf("StartHarnessInstall failed: %v", err)
	}
	if job.Kind != "harness_install" || job.Harness != "codex" || job.Status != "running" {
		t.Fatalf("unexpected initial job: %+v", job)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	doneJob, err := mgr.Wait(ctx, job.ID)
	if err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	if doneJob.Status != "completed" || doneJob.Progress != 100 || doneJob.Stage != "Ready" {
		t.Fatalf("unexpected completed job: %+v", doneJob)
	}
	if !strings.Contains(seenCmd, "npm install -g @openai/codex") {
		t.Fatalf("unexpected install command: %q", seenCmd)
	}

	updatedTarget, _ := store.GetTarget(context.Background(), "local-target")
	if len(updatedTarget.Harnesses) != 1 || !updatedTarget.Harnesses[0].Installed || updatedTarget.Harnesses[0].Version != "0.99.0" {
		t.Fatalf("expected target harnesses updated after install, got %+v", updatedTarget.Harnesses)
	}

	broadcaster.mu.Lock()
	defer broadcaster.mu.Unlock()
	var sawStarted, sawProgress, sawTargetStatus, sawCompleted bool
	for _, ev := range broadcaster.events {
		switch ev.Type {
		case "job.started":
			sawStarted = true
		case "job.progress":
			sawProgress = true
		case "target.status":
			sawTargetStatus = true
		case "job.completed":
			sawCompleted = true
		}
	}
	if !sawStarted || !sawProgress || !sawTargetStatus || !sawCompleted {
		t.Fatalf("missing workspace events: started=%v progress=%v target=%v completed=%v",
			sawStarted, sawProgress, sawTargetStatus, sawCompleted)
	}
}

func TestJobsManagerCloudDevboxProvisionTemplateAndDocker(t *testing.T) {
	// 1. Docker-available path
	store := newMemJobStore()
	broadcaster := &recordingBroadcaster{}
	var dockerRunArgs []string
	dockerTgt := &fakeJobTarget{
		execOnceFn: func(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
			if req.Command == "docker" && len(req.Args) > 0 && req.Args[0] == "info" {
				return &target.ExecResult{Stdout: "27.0.0\n", ExitCode: 0}, nil
			}
			if req.Command == "docker" && len(req.Args) > 0 && req.Args[0] == "run" {
				dockerRunArgs = append([]string(nil), req.Args...)
				return &target.ExecResult{Stdout: "abcdef1234567890\n", ExitCode: 0}, nil
			}
			return &target.ExecResult{ExitCode: 0}, nil
		},
		execStreamFn: func(_ context.Context, req target.ExecRequest, stdout, _ io.Writer) error {
			_, _ = io.WriteString(stdout, "Pulling from library/node\nStatus: Downloaded newer image\n")
			return nil
		},
		probes: map[protocol.HarnessID]protocol.HarnessProbeInfo{
			protocol.HarnessClaudeCode: {Harness: protocol.HarnessClaudeCode, Installed: true, Version: "2.2.0"},
		},
	}

	mgr := jobs.NewManager(jobs.Dependencies{
		Store:       store,
		Nodes:       fakeNodeResolver{rt: &fakeJobNode{tgt: dockerTgt}},
		Broadcaster: broadcaster,
		WorkspaceID: "default",
	})
	defer mgr.Close()

	job, err := mgr.StartCloudDevboxProvision(context.Background(), "My Sandbox", "node:22-bookworm", "", "")
	if err != nil {
		t.Fatalf("StartCloudDevboxProvision failed: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	doneJob, err := mgr.Wait(ctx, job.ID)
	if err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	if doneJob.Status != "completed" || doneJob.Progress != 100 || doneJob.TargetID == "" {
		t.Fatalf("unexpected devbox job result: %+v", doneJob)
	}

	created, err := store.GetTarget(context.Background(), doneJob.TargetID)
	if err != nil || created.Kind != protocol.TargetKindDocker || created.Docker == nil || created.Docker.ContainerID != "abcdef123456" {
		t.Fatalf("expected created docker devbox target, got %+v err=%v", created, err)
	}
	if created.Env["IS_SANDBOX"] != "1" {
		t.Fatalf("expected IS_SANDBOX=1 on provisioned docker target, got env=%+v", created.Env)
	}
	joinedRun := strings.Join(dockerRunArgs, " ")
	if !strings.Contains(joinedRun, "--add-host host.docker.internal:host-gateway") {
		t.Fatalf("expected --add-host host.docker.internal:host-gateway in docker run args, got %q", joinedRun)
	}
	if len(mgr.List()) != 1 {
		t.Fatalf("expected 1 job in manager list, got %d", len(mgr.List()))
	}

	// 2. Fallback managed template path when Docker is unavailable
	noDockerTgt := &fakeJobTarget{
		execOnceFn: func(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
			if req.Command == "docker" && len(req.Args) > 0 && req.Args[0] == "info" {
				return &target.ExecResult{ExitCode: 1, Stderr: "docker daemon not running"}, nil
			}
			if req.Shell && strings.Contains(req.Command, "mkdir -p") {
				return &target.ExecResult{Stdout: "/tmp/ton618-sandbox-template\n", ExitCode: 0}, nil
			}
			return &target.ExecResult{ExitCode: 0}, nil
		},
	}
	mgr2 := jobs.NewManager(jobs.Dependencies{
		Store:       store,
		Nodes:       fakeNodeResolver{rt: &fakeJobNode{tgt: noDockerTgt}},
		Broadcaster: broadcaster,
		WorkspaceID: "default",
	})
	defer mgr2.Close()

	job2, err := mgr2.StartCloudDevboxProvision(context.Background(), "Template Devbox", "ubuntu:24.04", "", "")
	if err != nil {
		t.Fatalf("StartCloudDevboxProvision template failed: %v", err)
	}
	doneJob2, err := mgr2.Wait(ctx, job2.ID)
	if err != nil || doneJob2.Status != "completed" || doneJob2.TargetID == "" {
		t.Fatalf("unexpected template devbox job result: %+v err=%v", doneJob2, err)
	}
	created2, err := store.GetTarget(context.Background(), doneJob2.TargetID)
	if err != nil || created2.DefaultCwd != "/tmp/ton618-sandbox-template" || created2.Env["TON618_DEVBOX_MODE"] != "template" {
		t.Fatalf("unexpected template devbox target: %+v err=%v", created2, err)
	}
}

func TestJobsManagerDockerDevboxTonCLIInstall(t *testing.T) {
	// 1. Valid ESM JS bundle with runtime + transitive dependencies is staged and copied into /opt/ton618-cli & linked to /usr/local/bin/ton.
	t.Run("installs portable node bundle with dependencies", func(t *testing.T) {
		cliRoot := t.TempDir()
		if err := os.MkdirAll(filepath.Join(cliRoot, "dist"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(cliRoot, "node_modules", "dep-a"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(cliRoot, "node_modules", "dep-b"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cliRoot, "package.json"), []byte(`{"name":"@ton618/cli","type":"module","dependencies":{"dep-a":"^1.0.0","@ton618/core":"workspace:*"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cliRoot, "node_modules", "dep-a", "package.json"), []byte(`{"name":"dep-a","type":"module","main":"index.js","dependencies":{"dep-b":"^1.0.0"}}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cliRoot, "node_modules", "dep-a", "index.js"), []byte(`import { tag } from "dep-b"; export const msg = "ok-" + tag;`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cliRoot, "node_modules", "dep-b", "package.json"), []byte(`{"name":"dep-b","type":"module","main":"index.js"}`), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cliRoot, "node_modules", "dep-b", "index.js"), []byte(`export const tag = "v1";`), 0o644); err != nil {
			t.Fatal(err)
		}
		cliEntry := filepath.Join(cliRoot, "dist", "cli.js")
		if err := os.WriteFile(cliEntry, []byte("#!/usr/bin/env node\nimport { msg } from \"dep-a\";\nconsole.log(msg);\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TON618_CLI_PATH", cliEntry)

		var sawCopy, sawLink bool
		var stagedNodeOutput string
		store := newMemJobStore()
		dockerTgt := &fakeJobTarget{
			execOnceFn: func(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
				if req.Command == "docker" && len(req.Args) > 0 {
					switch req.Args[0] {
					case "info":
						return &target.ExecResult{Stdout: "27.0.0\n", ExitCode: 0}, nil
					case "run":
						return &target.ExecResult{Stdout: "fedcba654321\n", ExitCode: 0}, nil
					case "cp":
						sawCopy = true
						srcDir := strings.TrimSuffix(req.Args[1], "/.")
						// Verify staged directory contains dist/cli.js, package.json, and both direct + transitive deps.
						for _, rel := range []string{"dist/cli.js", "package.json", "node_modules/dep-a/index.js", "node_modules/dep-b/index.js"} {
							if _, err := os.Stat(filepath.Join(srcDir, rel)); err != nil {
								return &target.ExecResult{ExitCode: 1, Stderr: "missing staged file " + rel}, nil
							}
						}
						// If node is installed on the test machine, verify the staged bundle executes cleanly in isolation.
						if nodePath, err := exec.LookPath("node"); err == nil {
							out, runErr := exec.Command(nodePath, filepath.Join(srcDir, "dist", "cli.js"), "--version").CombinedOutput()
							if runErr != nil {
								return &target.ExecResult{ExitCode: 1, Stderr: string(out)}, nil
							}
							stagedNodeOutput = strings.TrimSpace(string(out))
						}
						return &target.ExecResult{ExitCode: 0}, nil
					case "exec":
						joined := strings.Join(req.Args, " ")
						if strings.Contains(joined, "/usr/local/bin/ton") {
							sawLink = true
						}
						return &target.ExecResult{ExitCode: 0}, nil
					}
				}
				return &target.ExecResult{ExitCode: 0}, nil
			},
		}

		mgr := jobs.NewManager(jobs.Dependencies{
			Store:       store,
			Nodes:       fakeNodeResolver{rt: &fakeJobNode{tgt: dockerTgt}},
			WorkspaceID: "default",
		})
		defer mgr.Close()

		job, err := mgr.StartCloudDevboxProvision(context.Background(), "CLI Sandbox", "node:22-bookworm", "", "")
		if err != nil {
			t.Fatalf("StartCloudDevboxProvision failed: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		doneJob, err := mgr.Wait(ctx, job.ID)
		if err != nil || doneJob.Status != "completed" {
			t.Fatalf("expected completed job, got %+v err=%v", doneJob, err)
		}
		if !sawCopy || !sawLink {
			t.Fatalf("expected docker cp (%v) and /usr/local/bin/ton link (%v) to run", sawCopy, sawLink)
		}
		if stagedNodeOutput != "" && stagedNodeOutput != "ok-v1" {
			t.Fatalf("expected staged node execution to output ok-v1, got %q", stagedNodeOutput)
		}
	})

	// 2. Native Mach-O binary is rejected so macOS binaries are never copied into Linux containers.
	t.Run("rejects native Mach-O binary", func(t *testing.T) {
		dir := t.TempDir()
		machoPath := filepath.Join(dir, "ton")
		if err := os.WriteFile(machoPath, []byte{0xcf, 0xfa, 0xed, 0xfe, 0x0c, 0x00, 0x00, 0x01}, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TON618_CLI_PATH", machoPath)

		var sawCopy bool
		store := newMemJobStore()
		dockerTgt := &fakeJobTarget{
			execOnceFn: func(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
				if req.Command == "docker" && len(req.Args) > 0 {
					switch req.Args[0] {
					case "info":
						return &target.ExecResult{Stdout: "27.0.0\n", ExitCode: 0}, nil
					case "run":
						return &target.ExecResult{Stdout: "112233445566\n", ExitCode: 0}, nil
					case "cp":
						sawCopy = true
					}
				}
				return &target.ExecResult{ExitCode: 0}, nil
			},
		}

		mgr := jobs.NewManager(jobs.Dependencies{
			Store:       store,
			Nodes:       fakeNodeResolver{rt: &fakeJobNode{tgt: dockerTgt}},
			WorkspaceID: "default",
		})
		defer mgr.Close()

		job, err := mgr.StartCloudDevboxProvision(context.Background(), "Binary Guard", "node:22-bookworm", "", "")
		if err != nil {
			t.Fatalf("StartCloudDevboxProvision failed: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		doneJob, err := mgr.Wait(ctx, job.ID)
		if err != nil || doneJob.Status != "completed" {
			t.Fatalf("expected completed job, got %+v err=%v", doneJob, err)
		}
		if sawCopy {
			t.Fatalf("must not copy native Mach-O binary into Docker container")
		}
	})

	// 3. Failure during docker cp is strictly non-fatal and provisioning still succeeds.
	t.Run("docker cp failure is non-fatal", func(t *testing.T) {
		dir := t.TempDir()
		scriptPath := filepath.Join(dir, "cli.js")
		if err := os.WriteFile(scriptPath, []byte("#!/usr/bin/env node\nconsole.log('ok');\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("TON618_CLI_PATH", scriptPath)

		store := newMemJobStore()
		dockerTgt := &fakeJobTarget{
			execOnceFn: func(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
				if req.Command == "docker" && len(req.Args) > 0 {
					switch req.Args[0] {
					case "info":
						return &target.ExecResult{Stdout: "27.0.0\n", ExitCode: 0}, nil
					case "run":
						return &target.ExecResult{Stdout: "665544332211\n", ExitCode: 0}, nil
					case "cp":
						return &target.ExecResult{ExitCode: 1, Stderr: "cp error"}, nil
					}
				}
				return &target.ExecResult{ExitCode: 0}, nil
			},
		}

		mgr := jobs.NewManager(jobs.Dependencies{
			Store:       store,
			Nodes:       fakeNodeResolver{rt: &fakeJobNode{tgt: dockerTgt}},
			WorkspaceID: "default",
		})
		defer mgr.Close()

		job, err := mgr.StartCloudDevboxProvision(context.Background(), "NonFatal CLI", "node:22-bookworm", "", "")
		if err != nil {
			t.Fatalf("StartCloudDevboxProvision failed: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		doneJob, err := mgr.Wait(ctx, job.ID)
		if err != nil || doneJob.Status != "completed" || doneJob.TargetID == "" {
			t.Fatalf("expected non-fatal completion despite docker cp failure, got %+v err=%v", doneJob, err)
		}
	})

	// 4. If the repository's real apps/cli/dist/cli.js and node are present, verify the staged copy runs standalone.
	t.Run("stages real repo apps/cli/dist/cli.js standalone", func(t *testing.T) {
		repoCLI, err := filepath.Abs(filepath.Join("..", "..", "..", "apps", "cli", "dist", "cli.js"))
		if err != nil {
			t.Skip("cannot resolve repo CLI path")
		}
		if _, err := os.Stat(repoCLI); err != nil {
			t.Skip("apps/cli/dist/cli.js not built")
		}
		nodePath, err := exec.LookPath("node")
		if err != nil {
			t.Skip("node not installed")
		}
		t.Setenv("TON618_CLI_PATH", repoCLI)

		var versionOut string
		store := newMemJobStore()
		dockerTgt := &fakeJobTarget{
			execOnceFn: func(_ context.Context, req target.ExecRequest) (*target.ExecResult, error) {
				if req.Command == "docker" && len(req.Args) > 0 {
					switch req.Args[0] {
					case "info":
						return &target.ExecResult{Stdout: "27.0.0\n", ExitCode: 0}, nil
					case "run":
						return &target.ExecResult{Stdout: "998877665544\n", ExitCode: 0}, nil
					case "cp":
						srcDir := strings.TrimSuffix(req.Args[1], "/.")
						out, runErr := exec.Command(nodePath, filepath.Join(srcDir, "dist", "cli.js"), "--version").CombinedOutput()
						if runErr != nil {
							return &target.ExecResult{ExitCode: 1, Stderr: string(out)}, nil
						}
						versionOut = strings.TrimSpace(string(out))
						return &target.ExecResult{ExitCode: 0}, nil
					}
				}
				return &target.ExecResult{ExitCode: 0}, nil
			},
		}

		mgr := jobs.NewManager(jobs.Dependencies{
			Store:       store,
			Nodes:       fakeNodeResolver{rt: &fakeJobNode{tgt: dockerTgt}},
			WorkspaceID: "default",
		})
		defer mgr.Close()

		job, err := mgr.StartCloudDevboxProvision(context.Background(), "Real CLI Check", "node:22-bookworm", "", "")
		if err != nil {
			t.Fatalf("StartCloudDevboxProvision failed: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		doneJob, err := mgr.Wait(ctx, job.ID)
		if err != nil || doneJob.Status != "completed" {
			t.Fatalf("expected completed job, got %+v err=%v", doneJob, err)
		}
		if !strings.HasPrefix(versionOut, "ton ") {
			t.Fatalf("expected staged real ton CLI to run standalone and print version, got %q (logs: %v)", versionOut, doneJob.Logs)
		}
	})
}
