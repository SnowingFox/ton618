package jobs

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const (
	maxRetainedJobs = 64
	maxJobLogLines  = 40
	installTimeout  = 10 * time.Minute
	devboxTimeout   = 10 * time.Minute
)

// Store abstracts ExecutionTarget persistence needed by the background job manager (satisfied by *db.DB).
type Store interface {
	GetTarget(ctx context.Context, id string) (protocol.ExecutionTarget, error)
	CreateTarget(ctx context.Context, t protocol.ExecutionTarget) (protocol.ExecutionTarget, error)
	UpdateTargetProbe(ctx context.Context, id string, status protocol.TargetStatus, probeErr string, harnesses []protocol.HarnessProbeInfo) (protocol.ExecutionTarget, error)
}

// NodeResolver locates a live NodeRuntime for target operations (satisfied by *node.NodeHub).
type NodeResolver interface {
	GetNode(id string) (node.NodeRuntime, bool)
	DefaultNode() (node.NodeRuntime, bool)
}

// Broadcaster pushes live job & target status events to `/ws/events` clients (satisfied by *realtime.Hub).
type Broadcaster interface {
	BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent)
}

// Dependencies holds collaborators for constructing a jobs.Manager.
type Dependencies struct {
	Store       Store
	Nodes       NodeResolver
	Broadcaster Broadcaster
	WorkspaceID string
}

type jobEntry struct {
	job  protocol.BackgroundJob
	done chan struct{}
}

// Manager tracks asynchronous background jobs (harness auto-installs, cloud devbox provisioning)
// in a thread-safe in-memory ring and broadcasts lifecycle & progress events over realtime.Hub.
type Manager struct {
	store       Store
	nodes       NodeResolver
	broadcaster Broadcaster
	workspaceID string

	rootCtx    context.Context
	rootCancel context.CancelFunc

	mu    sync.RWMutex
	order []string
	jobs  map[string]*jobEntry
}

// NewManager constructs a background job Manager.
func NewManager(deps Dependencies) *Manager {
	wsID := strings.TrimSpace(deps.WorkspaceID)
	if wsID == "" {
		wsID = "default"
	}
	rootCtx, rootCancel := context.WithCancel(context.Background())
	return &Manager{
		store:       deps.Store,
		nodes:       deps.Nodes,
		broadcaster: deps.Broadcaster,
		workspaceID: wsID,
		rootCtx:     rootCtx,
		rootCancel:  rootCancel,
		order:       make([]string, 0, maxRetainedJobs),
		jobs:        make(map[string]*jobEntry, maxRetainedJobs),
	}
}

// Close cancels all running background jobs during server shutdown.
func (m *Manager) Close() {
	if m.rootCancel != nil {
		m.rootCancel()
	}
}

// List returns snapshots of all active and recent jobs, newest first.
func (m *Manager) List() []protocol.BackgroundJob {
	m.mu.RLock()
	defer m.mu.RUnlock()

	out := make([]protocol.BackgroundJob, 0, len(m.order))
	for i := len(m.order) - 1; i >= 0; i-- {
		if entry, ok := m.jobs[m.order[i]]; ok {
			out = append(out, cloneJob(entry.job))
		}
	}
	return out
}

// Get returns a snapshot of a single job by ID.
func (m *Manager) Get(id string) (protocol.BackgroundJob, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	entry, ok := m.jobs[id]
	if !ok {
		return protocol.BackgroundJob{}, false
	}
	return cloneJob(entry.job), true
}

// Wait blocks until the specified job completes or ctx expires.
func (m *Manager) Wait(ctx context.Context, id string) (protocol.BackgroundJob, error) {
	m.mu.RLock()
	entry, ok := m.jobs[id]
	m.mu.RUnlock()
	if !ok {
		return protocol.BackgroundJob{}, fmt.Errorf("job %q not found", id)
	}
	select {
	case <-entry.done:
		job, _ := m.Get(id)
		return job, nil
	case <-ctx.Done():
		return protocol.BackgroundJob{}, ctx.Err()
	}
}

// HarnessInstallScript returns the shell install script for a supported CLI harness.
func HarnessInstallScript(harnessID protocol.HarnessID) (string, string, error) {
	switch harnessID {
	case protocol.HarnessClaudeCode:
		return `if command -v npm >/dev/null 2>&1; then npm install -g @anthropic-ai/claude-code; else curl -fsSL https://claude.ai/install.sh | bash; fi`,
			"Claude Code", nil
	case protocol.HarnessCodex:
		return `npm install -g @openai/codex`,
			"Codex", nil
	case protocol.HarnessOpenCode:
		return `if command -v bun >/dev/null 2>&1; then bun install -g opencode-ai; elif command -v npm >/dev/null 2>&1; then npm install -g opencode-ai; else curl -fsSL https://opencode.ai/install | bash; fi`,
			"OpenCode", nil
	default:
		return "", "", fmt.Errorf("unsupported harness %q", harnessID)
	}
}

// StartHarnessInstall launches a background job to install a coding CLI harness on targetID,
// streaming stdout/stderr progress and automatically re-probing harnesses upon completion.
func (m *Manager) StartHarnessInstall(ctx context.Context, targetID string, harnessID protocol.HarnessID) (protocol.BackgroundJob, error) {
	if m.store == nil {
		return protocol.BackgroundJob{}, errors.New("job store is not configured")
	}
	script, displayName, err := HarnessInstallScript(harnessID)
	if err != nil {
		return protocol.BackgroundJob{}, err
	}

	tgtCfg, err := m.store.GetTarget(ctx, targetID)
	if err != nil {
		return protocol.BackgroundJob{}, err
	}
	rt, ok := m.resolveNode(tgtCfg.NodeID)
	if !ok {
		return protocol.BackgroundJob{}, fmt.Errorf("node %s is offline", tgtCfg.NodeID)
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		return protocol.BackgroundJob{}, fmt.Errorf("build execution target: %w", err)
	}

	now := nowRFC3339()
	job := protocol.BackgroundJob{
		ID:        uuid.NewString(),
		Kind:      "harness_install",
		Title:     "Install " + displayName,
		Subtitle:  tgtCfg.Name,
		TargetID:  tgtCfg.ID,
		Harness:   string(harnessID),
		Status:    "running",
		Progress:  10,
		Stage:     "Preparing installer",
		Logs:      []string{},
		StartedAt: now,
	}
	entry := m.registerJob(job)
	m.broadcastJob("job.started", job)

	go m.runHarnessInstall(entry, tgtCfg, execTarget, displayName, script)
	return cloneJob(job), nil
}

func (m *Manager) runHarnessInstall(
	entry *jobEntry,
	tgtCfg protocol.ExecutionTarget,
	execTarget target.ExecutionTarget,
	displayName string,
	script string,
) {
	defer close(entry.done)

	runCtx, cancel := context.WithTimeout(m.rootCtx, installTimeout)
	defer cancel()

	m.updateJob(entry.job.ID, func(j *protocol.BackgroundJob) {
		j.Progress = 30
		j.Stage = "Installing " + displayName
		appendJobLog(j, "$ sh -c "+script)
	}, true)

	proc, err := execTarget.ExecStream(runCtx, target.ExecRequest{
		Command: "sh",
		Args:    []string{"-c", script},
		Cwd:     tgtCfg.DefaultCwd,
		Env:     tgtCfg.Env,
	})
	if err != nil {
		m.failJob(entry.job.ID, "Install failed", "failed to start installer: "+err.Error())
		return
	}
	if proc.Stdin != nil {
		_ = proc.Stdin.Close()
	}

	var pipeWG sync.WaitGroup
	var logCount int
	var logMu sync.Mutex
	var lastBroadcast time.Time

	consume := func(r io.ReadCloser) {
		defer pipeWG.Done()
		if r == nil {
			return
		}
		defer r.Close()
		scanner := bufio.NewScanner(r)
		scanner.Buffer(make([]byte, 16*1024), 512*1024)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				continue
			}
			logMu.Lock()
			logCount++
			count := logCount
			shouldBroadcast := time.Since(lastBroadcast) >= 150*time.Millisecond || count <= 3
			if shouldBroadcast {
				lastBroadcast = time.Now()
			}
			logMu.Unlock()

			m.updateJob(entry.job.ID, func(j *protocol.BackgroundJob) {
				appendJobLog(j, line)
				if j.Progress < 60 {
					next := 30 + count*3
					if next > 60 {
						next = 60
					}
					if next > j.Progress {
						j.Progress = next
					}
				}
				if stage := inferInstallStage(line); stage != "" {
					j.Stage = stage
				}
			}, shouldBroadcast)
		}
	}

	pipeWG.Add(2)
	go consume(proc.Stdout)
	go consume(proc.Stderr)

	waitErr := proc.Wait()
	pipeWG.Wait()

	if waitErr != nil {
		m.failJob(entry.job.ID, "Install failed", waitErr.Error())
		return
	}

	// Re-probe target harnesses immediately so UI gets fresh version + auth state.
	m.updateJob(entry.job.ID, func(j *protocol.BackgroundJob) {
		j.Progress = 85
		j.Stage = "Probing harnesses"
		appendJobLog(j, "Installer exited 0; probing installed harnesses...")
	}, true)

	probeCtx, cancelProbe := context.WithTimeout(m.rootCtx, 25*time.Second)
	harnessMap := execTarget.ProbeHarnesses(probeCtx)
	harnesses := protocol.HarnessMapToSlice(harnessMap)
	updatedTarget, probeErr := m.store.UpdateTargetProbe(probeCtx, tgtCfg.ID, protocol.TargetStatusOnline, "", harnesses)
	cancelProbe()

	if probeErr == nil && m.broadcaster != nil {
		cp := updatedTarget
		m.broadcaster.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type:     "target.status",
			TargetID: updatedTarget.ID,
			Status:   string(updatedTarget.Status),
			Target:   &cp,
		})
	}

	m.completeJob(entry.job.ID, "Ready", tgtCfg.ID, displayName+" installed successfully")
}

// StartCloudDevboxProvision launches a background job to provision a sandboxed Docker devbox
// (or register a managed sandbox template when Docker is unavailable), updating DB & broadcasting events.
func (m *Manager) StartCloudDevboxProvision(ctx context.Context, name, image, repoURL, branch string) (protocol.BackgroundJob, error) {
	if m.store == nil {
		return protocol.BackgroundJob{}, errors.New("job store is not configured")
	}

	name = strings.TrimSpace(name)
	if name == "" {
		name = "Cloud Devbox " + uuid.NewString()[:6]
	}
	image = strings.TrimSpace(image)
	if image == "" {
		image = "node:22-bookworm"
	}
	repoURL = strings.TrimSpace(repoURL)
	branch = strings.TrimSpace(branch)

	rt, ok := m.resolveNode("")
	if !ok {
		return protocol.BackgroundJob{}, errors.New("no online host node available for provisioning")
	}
	nodeInfo := rt.Info()
	hostTarget, err := rt.Target(protocol.ExecutionTarget{
		ID:     nodeInfo.ID,
		NodeID: nodeInfo.ID,
		Kind:   protocol.TargetKindLocal,
	})
	if err != nil {
		return protocol.BackgroundJob{}, fmt.Errorf("build host target: %w", err)
	}

	now := nowRFC3339()
	job := protocol.BackgroundJob{
		ID:        uuid.NewString(),
		Kind:      "cloud_devbox",
		Title:     "Provision " + name,
		Subtitle:  image,
		Status:    "running",
		Progress:  10,
		Stage:     "Pulling image",
		Logs:      []string{},
		StartedAt: now,
	}
	entry := m.registerJob(job)
	m.broadcastJob("job.started", job)

	go m.runCloudDevboxProvision(entry, rt, hostTarget, nodeInfo.ID, name, image, repoURL, branch)
	return cloneJob(job), nil
}

func (m *Manager) runCloudDevboxProvision(
	entry *jobEntry,
	rt node.NodeRuntime,
	hostTarget target.ExecutionTarget,
	nodeID, name, image, repoURL, branch string,
) {
	defer close(entry.done)

	runCtx, cancel := context.WithTimeout(m.rootCtx, devboxTimeout)
	defer cancel()

	slug := sanitizeSlug(name)
	containerName := fmt.Sprintf("ton618-devbox-%s-%s", slug, uuid.NewString()[:6])

	// Check whether Docker daemon is reachable on the host node.
	dockerCheckCtx, cancelCheck := context.WithTimeout(runCtx, 5*time.Second)
	dockerInfoRes, dockerInfoErr := hostTarget.ExecOnce(dockerCheckCtx, target.ExecRequest{
		Command: "docker",
		Args:    []string{"info", "--format", "{{.ServerVersion}}"},
		Timeout: 5 * time.Second,
	})
	cancelCheck()
	dockerAvailable := dockerInfoErr == nil && dockerInfoRes != nil && dockerInfoRes.ExitCode == 0

	if dockerAvailable {
		m.runDockerDevboxProvision(runCtx, entry, rt, hostTarget, nodeID, name, containerName, image, repoURL, branch)
		return
	}

	m.runTemplateDevboxProvision(runCtx, entry, hostTarget, nodeID, name, containerName, image, repoURL, branch)
}

func (m *Manager) runDockerDevboxProvision(
	ctx context.Context,
	entry *jobEntry,
	rt node.NodeRuntime,
	hostTarget target.ExecutionTarget,
	nodeID, name, containerName, image, repoURL, branch string,
) {
	// Stage 1: Pull image
	m.updateJob(entry.job.ID, func(j *protocol.BackgroundJob) {
		j.Progress = 20
		j.Stage = "Pulling image"
		appendJobLog(j, "$ docker pull "+image)
	}, true)

	if err := m.streamCommandLogs(ctx, entry.job.ID, hostTarget, target.ExecRequest{
		Command: "docker",
		Args:    []string{"pull", image},
	}, 20, 40); err != nil {
		m.failJob(entry.job.ID, "Pull failed", "docker pull failed: "+err.Error())
		return
	}

	// Stage 2: Create sandbox container
	m.updateJob(entry.job.ID, func(j *protocol.BackgroundJob) {
		j.Progress = 45
		j.Stage = "Creating sandbox"
		appendJobLog(j, "Starting sandbox container "+containerName)
	}, true)

	runRes, err := hostTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "docker",
		Args: []string{
			"run", "-d",
			"--name", containerName,
			"--workdir", "/workspace",
			"--add-host", "host.docker.internal:host-gateway",
			"--label", "ton618.managed=true",
			image,
			"sleep", "infinity",
		},
		Timeout: 60 * time.Second,
	})
	if err != nil || runRes == nil || runRes.ExitCode != 0 {
		msg := "docker run failed"
		if err != nil {
			msg = err.Error()
		} else if runRes != nil && strings.TrimSpace(runRes.Stderr) != "" {
			msg = strings.TrimSpace(runRes.Stderr)
		}
		m.failJob(entry.job.ID, "Sandbox creation failed", msg)
		return
	}
	containerID := strings.TrimSpace(strings.Split(runRes.Stdout, "\n")[0])
	if len(containerID) > 12 {
		containerID = containerID[:12]
	}

	// Stage 3: Configure workspace
	workdir := "/workspace"
	m.updateJob(entry.job.ID, func(j *protocol.BackgroundJob) {
		j.Progress = 65
		j.Stage = "Configuring workspace"
		appendJobLog(j, "Container "+containerID+" running; preparing /workspace")
	}, true)

	setupScript := "mkdir -p /workspace"
	if repoURL != "" {
		cloneArgs := "git clone --depth 1 "
		if branch != "" {
			cloneArgs += "-b " + target.ShellQuote(branch) + " "
		}
		setupScript += fmt.Sprintf(" && if command -v git >/dev/null 2>&1; then %s%s /workspace/repo; fi", cloneArgs, target.ShellQuote(repoURL))
		workdir = "/workspace/repo"
	}
	cfgRes, _ := hostTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "docker",
		Args:    []string{"exec", containerName, "sh", "-lc", setupScript},
		Timeout: 120 * time.Second,
	})
	if cfgRes != nil && cfgRes.ExitCode != 0 {
		workdir = "/workspace"
		m.updateJob(entry.job.ID, func(j *protocol.BackgroundJob) {
			appendJobLog(j, "Workspace setup note: "+strings.TrimSpace(cfgRes.Stderr))
		}, false)
	}

	m.installTonCLIInDocker(ctx, entry.job.ID, hostTarget, containerName)

	created, err := m.store.CreateTarget(ctx, protocol.ExecutionTarget{
		WorkspaceID: m.workspaceID,
		NodeID:      nodeID,
		Name:        name,
		Kind:        protocol.TargetKindDocker,
		Status:      protocol.TargetStatusProbing,
		DefaultCwd:  workdir,
		Docker: &protocol.DockerTargetConfig{
			ContainerID:   containerID,
			ContainerName: containerName,
			Image:         image,
			Workdir:       workdir,
		},
		Env: map[string]string{
			"TON618_MANAGED_DEVBOX": "true",
			"TON618_DEVBOX_IMAGE":   image,
			"IS_SANDBOX":            "1",
		},
	})
	if err != nil {
		m.failJob(entry.job.ID, "Save target failed", err.Error())
		return
	}

	// Stage 4: Probe harnesses
	m.updateJob(entry.job.ID, func(j *protocol.BackgroundJob) {
		j.TargetID = created.ID
		j.Progress = 85
		j.Stage = "Probing harnesses"
		appendJobLog(j, "Probing coding harnesses in sandbox...")
	}, true)

	var harnesses []protocol.HarnessProbeInfo
	if execTarget, err := rt.Target(created); err == nil {
		probeCtx, cancelProbe := context.WithTimeout(ctx, 20*time.Second)
		harnesses = protocol.HarnessMapToSlice(execTarget.ProbeHarnesses(probeCtx))
		cancelProbe()
	}

	updated, err := m.store.UpdateTargetProbe(ctx, created.ID, protocol.TargetStatusOnline, "", harnesses)
	if err == nil {
		created = updated
	}
	m.broadcastTargetStatus(created)
	m.completeJob(entry.job.ID, "Ready", created.ID, "Cloud Devbox "+name+" is ready")
}

func (m *Manager) runTemplateDevboxProvision(
	ctx context.Context,
	entry *jobEntry,
	hostTarget target.ExecutionTarget,
	nodeID, name, containerName, image, repoURL, branch string,
) {
	// Stage 1: Pulling image (managed template mode)
	m.updateJob(entry.job.ID, func(j *protocol.BackgroundJob) {
		j.Progress = 25
		j.Stage = "Pulling image"
		appendJobLog(j, "Docker daemon unavailable; registering managed sandbox template for "+image)
	}, true)

	// Stage 2: Creating sandbox directory
	sandboxDir := "$HOME/.ton618/sandboxes/" + containerName
	m.updateJob(entry.job.ID, func(j *protocol.BackgroundJob) {
		j.Progress = 50
		j.Stage = "Creating sandbox"
		appendJobLog(j, "Creating managed sandbox workspace "+containerName)
	}, true)

	resolvedDir := ""
	if res, err := hostTarget.ExecOnce(ctx, target.ExecRequest{
		Command: fmt.Sprintf(`mkdir -p "$HOME/.ton618/sandboxes/%s" && cd "$HOME/.ton618/sandboxes/%s" && pwd -P`, containerName, containerName),
		Shell:   true,
		Timeout: 10 * time.Second,
	}); err == nil && res != nil && res.ExitCode == 0 {
		resolvedDir = strings.TrimSpace(res.Stdout)
	}
	if resolvedDir == "" {
		resolvedDir = sandboxDir
	}

	// Stage 3: Configuring workspace
	m.updateJob(entry.job.ID, func(j *protocol.BackgroundJob) {
		j.Progress = 70
		j.Stage = "Configuring workspace"
		appendJobLog(j, "Workspace prepared at "+resolvedDir)
	}, true)

	if repoURL != "" {
		cloneCmd := "git clone --depth 1 "
		if branch != "" {
			cloneCmd += "-b " + target.ShellQuote(branch) + " "
		}
		cloneCmd += target.ShellQuote(repoURL) + " " + target.ShellQuote(resolvedDir+"/repo")
		if res, err := hostTarget.ExecOnce(ctx, target.ExecRequest{
			Command: cloneCmd,
			Shell:   true,
			Timeout: 90 * time.Second,
		}); err == nil && res != nil && res.ExitCode == 0 {
			resolvedDir = resolvedDir + "/repo"
			m.updateJob(entry.job.ID, func(j *protocol.BackgroundJob) {
				appendJobLog(j, "Cloned repository into "+resolvedDir)
			}, false)
		} else {
			m.updateJob(entry.job.ID, func(j *protocol.BackgroundJob) {
				appendJobLog(j, "Skipped repo clone (check network/auth for "+repoURL+")")
			}, false)
		}
	}

	created, err := m.store.CreateTarget(ctx, protocol.ExecutionTarget{
		WorkspaceID: m.workspaceID,
		NodeID:      nodeID,
		Name:        name,
		Kind:        protocol.TargetKindLocal,
		Status:      protocol.TargetStatusProbing,
		DefaultCwd:  resolvedDir,
		Docker: &protocol.DockerTargetConfig{
			ContainerName: containerName,
			Image:         image,
			Workdir:       resolvedDir,
		},
		Env: map[string]string{
			"TON618_MANAGED_DEVBOX": "true",
			"TON618_DEVBOX_MODE":    "template",
			"TON618_DEVBOX_IMAGE":   image,
		},
	})
	if err != nil {
		m.failJob(entry.job.ID, "Save target failed", err.Error())
		return
	}

	// Stage 4: Probing harnesses
	m.updateJob(entry.job.ID, func(j *protocol.BackgroundJob) {
		j.TargetID = created.ID
		j.Progress = 85
		j.Stage = "Probing harnesses"
		appendJobLog(j, "Probing available coding harnesses...")
	}, true)

	probeCtx, cancelProbe := context.WithTimeout(ctx, 20*time.Second)
	harnesses := protocol.HarnessMapToSlice(hostTarget.ProbeHarnesses(probeCtx))
	cancelProbe()

	updated, err := m.store.UpdateTargetProbe(ctx, created.ID, protocol.TargetStatusOnline, "", harnesses)
	if err == nil {
		created = updated
	}
	m.broadcastTargetStatus(created)
	m.completeJob(entry.job.ID, "Ready", created.ID, "Managed Devbox "+name+" is ready")
}

func (m *Manager) streamCommandLogs(
	ctx context.Context,
	jobID string,
	execTarget target.ExecutionTarget,
	req target.ExecRequest,
	startPct, endPct int,
) error {
	proc, err := execTarget.ExecStream(ctx, req)
	if err != nil {
		return err
	}
	if proc.Stdin != nil {
		_ = proc.Stdin.Close()
	}

	var wg sync.WaitGroup
	var mu sync.Mutex
	lines := 0
	var lastEmit time.Time

	pump := func(r io.ReadCloser) {
		defer wg.Done()
		if r == nil {
			return
		}
		defer r.Close()
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 16*1024), 256*1024)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" {
				continue
			}
			mu.Lock()
			lines++
			n := lines
			emit := time.Since(lastEmit) >= 150*time.Millisecond
			if emit {
				lastEmit = time.Now()
			}
			mu.Unlock()

			m.updateJob(jobID, func(j *protocol.BackgroundJob) {
				appendJobLog(j, line)
				if j.Progress < endPct {
					p := startPct + n*2
					if p > endPct {
						p = endPct
					}
					if p > j.Progress {
						j.Progress = p
					}
				}
			}, emit)
		}
	}

	wg.Add(2)
	go pump(proc.Stdout)
	go pump(proc.Stderr)

	waitErr := proc.Wait()
	wg.Wait()
	return waitErr
}

func (m *Manager) registerJob(job protocol.BackgroundJob) *jobEntry {
	entry := &jobEntry{
		job:  cloneJob(job),
		done: make(chan struct{}),
	}
	m.mu.Lock()
	defer m.mu.Unlock()

	if len(m.order) >= maxRetainedJobs {
		evictIdx := 0
		for i, id := range m.order {
			if e, ok := m.jobs[id]; ok && e.job.Status != "running" {
				evictIdx = i
				break
			}
		}
		evictID := m.order[evictIdx]
		delete(m.jobs, evictID)
		m.order = append(m.order[:evictIdx], m.order[evictIdx+1:]...)
	}
	m.jobs[job.ID] = entry
	m.order = append(m.order, job.ID)
	return entry
}

func (m *Manager) updateJob(id string, mutate func(j *protocol.BackgroundJob), broadcast bool) {
	m.mu.Lock()
	entry, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	mutate(&entry.job)
	snap := cloneJob(entry.job)
	m.mu.Unlock()

	if broadcast {
		m.broadcastJob("job.progress", snap)
	}
}

func (m *Manager) completeJob(id, stage, targetID, finalLog string) {
	now := nowRFC3339()
	m.mu.Lock()
	entry, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	entry.job.Status = "completed"
	entry.job.Progress = 100
	entry.job.Stage = stage
	if targetID != "" {
		entry.job.TargetID = targetID
	}
	entry.job.CompletedAt = now
	if finalLog != "" {
		appendJobLog(&entry.job, finalLog)
	}
	snap := cloneJob(entry.job)
	m.mu.Unlock()

	m.broadcastJob("job.completed", snap)
}

func (m *Manager) failJob(id, stage, errMsg string) {
	now := nowRFC3339()
	m.mu.Lock()
	entry, ok := m.jobs[id]
	if !ok {
		m.mu.Unlock()
		return
	}
	entry.job.Status = "failed"
	entry.job.Stage = stage
	entry.job.Error = errMsg
	entry.job.CompletedAt = now
	appendJobLog(&entry.job, "ERROR: "+errMsg)
	snap := cloneJob(entry.job)
	m.mu.Unlock()

	m.broadcastJob("job.failed", snap)
}

func (m *Manager) broadcastJob(evType string, job protocol.BackgroundJob) {
	if m.broadcaster == nil {
		return
	}
	cp := cloneJob(job)
	m.broadcaster.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		Type:     evType,
		TargetID: cp.TargetID,
		Status:   cp.Status,
		Job:      &cp,
	})
}

func (m *Manager) broadcastTargetStatus(tgt protocol.ExecutionTarget) {
	if m.broadcaster == nil {
		return
	}
	cp := tgt
	m.broadcaster.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		Type:     "target.status",
		TargetID: tgt.ID,
		Status:   string(tgt.Status),
		Target:   &cp,
	})
}

func (m *Manager) resolveNode(nodeID string) (node.NodeRuntime, bool) {
	if m.nodes == nil {
		return nil, false
	}
	if strings.TrimSpace(nodeID) != "" {
		if rt, ok := m.nodes.GetNode(nodeID); ok {
			return rt, true
		}
	}
	return m.nodes.DefaultNode()
}

func appendJobLog(j *protocol.BackgroundJob, line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	if len(line) > 400 {
		line = line[:400] + "..."
	}
	j.Logs = append(j.Logs, line)
	if len(j.Logs) > maxJobLogLines {
		j.Logs = append([]string(nil), j.Logs[len(j.Logs)-maxJobLogLines:]...)
	}
}

func cloneJob(j protocol.BackgroundJob) protocol.BackgroundJob {
	cp := j
	if j.Logs != nil {
		cp.Logs = append([]string(nil), j.Logs...)
	} else {
		cp.Logs = []string{}
	}
	return cp
}

func inferInstallStage(line string) string {
	lower := strings.ToLower(line)
	switch {
	case strings.Contains(lower, "download") || strings.Contains(lower, "fetch") || strings.Contains(lower, "pull"):
		return "Downloading packages"
	case strings.Contains(lower, "added ") || strings.Contains(lower, "installed") || strings.Contains(lower, "link"):
		return "Linking CLI binary"
	case strings.Contains(lower, "npm") || strings.Contains(lower, "bun") || strings.Contains(lower, "resolving"):
		return "Installing packages"
	default:
		return ""
	}
}

func sanitizeSlug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if r == '-' || r == '_' || r == ' ' {
			b.WriteByte('-')
		}
		if b.Len() >= 24 {
			break
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "sandbox"
	}
	return res
}

func nowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

const (
	dockerTonCLIInstallDir = "/opt/ton618-cli"
	dockerTonCLIBinPath    = "/usr/local/bin/ton"
	maxTonCLIScriptBytes   = 32 * 1024 * 1024
)

type tonCLIPackageJSON struct {
	Name         string            `json:"name"`
	Type         string            `json:"type"`
	Dependencies map[string]string `json:"dependencies"`
}

// installTonCLIInDocker copies a portable host Node.js `ton` CLI bundle into the
// sandbox container and links `/usr/local/bin/ton`. Failures are strictly non-fatal.
func (m *Manager) installTonCLIInDocker(
	ctx context.Context,
	jobID string,
	hostTarget target.ExecutionTarget,
	containerName string,
) {
	bundlePath := resolveHostTonCLIBundle()
	if bundlePath == "" {
		return
	}

	stageDir, err := stageTonCLIBundle(bundlePath)
	if err != nil {
		m.updateJob(jobID, func(j *protocol.BackgroundJob) {
			appendJobLog(j, "Skipped ton CLI install (optional): "+err.Error())
		}, false)
		return
	}
	defer os.RemoveAll(stageDir)

	mkRes, mkErr := hostTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "docker",
		Args:    []string{"exec", containerName, "mkdir", "-p", dockerTonCLIInstallDir},
		Timeout: 15 * time.Second,
	})
	if mkErr != nil || mkRes == nil || mkRes.ExitCode != 0 {
		m.updateJob(jobID, func(j *protocol.BackgroundJob) {
			appendJobLog(j, "Skipped ton CLI install (optional): failed to prepare "+dockerTonCLIInstallDir)
		}, false)
		return
	}

	cpRes, cpErr := hostTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "docker",
		Args:    []string{"cp", stageDir + "/.", containerName + ":" + dockerTonCLIInstallDir},
		Timeout: 30 * time.Second,
	})
	if cpErr != nil || cpRes == nil || cpRes.ExitCode != 0 {
		m.updateJob(jobID, func(j *protocol.BackgroundJob) {
			appendJobLog(j, "Skipped ton CLI install (optional): failed to copy CLI bundle into sandbox")
		}, false)
		return
	}

	linkCmd := fmt.Sprintf(
		"chmod +x %s/dist/cli.js && ln -sf %s/dist/cli.js %s && %s --version >/dev/null 2>&1 || { rm -f %s; rm -rf %s; exit 1; }",
		dockerTonCLIInstallDir,
		dockerTonCLIInstallDir,
		dockerTonCLIBinPath,
		dockerTonCLIBinPath,
		dockerTonCLIBinPath,
		dockerTonCLIInstallDir,
	)
	linkRes, linkErr := hostTarget.ExecOnce(ctx, target.ExecRequest{
		Command: "docker",
		Args:    []string{"exec", containerName, "sh", "-lc", linkCmd},
		Timeout: 15 * time.Second,
	})
	if linkErr != nil || linkRes == nil || linkRes.ExitCode != 0 {
		m.updateJob(jobID, func(j *protocol.BackgroundJob) {
			appendJobLog(j, "Skipped ton CLI install (optional): sandbox verification failed")
		}, false)
		return
	}

	m.updateJob(jobID, func(j *protocol.BackgroundJob) {
		appendJobLog(j, "Installed ton CLI at "+dockerTonCLIBinPath)
	}, false)
}

func resolveHostTonCLIBundle() string {
	if explicit := strings.TrimSpace(os.Getenv("TON618_CLI_PATH")); explicit != "" {
		if resolved, ok := isPortableNodeScript(explicit); ok {
			return resolved
		}
		return ""
	}

	var candidates []string
	if wd, err := os.Getwd(); err == nil && wd != "" {
		cur := wd
		for i := 0; i < 4; i++ {
			candidates = append(candidates, filepath.Join(cur, "apps", "cli", "dist", "cli.js"))
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}
	if exe, err := os.Executable(); err == nil && exe != "" {
		if realExe, rErr := filepath.EvalSymlinks(exe); rErr == nil {
			exe = realExe
		}
		cur := filepath.Dir(exe)
		for i := 0; i < 5; i++ {
			candidates = append(candidates, filepath.Join(cur, "apps", "cli", "dist", "cli.js"))
			parent := filepath.Dir(cur)
			if parent == cur {
				break
			}
			cur = parent
		}
	}
	if lookedUp, err := exec.LookPath("ton"); err == nil && lookedUp != "" {
		candidates = append(candidates, lookedUp)
	}

	seen := make(map[string]struct{}, len(candidates))
	for _, cand := range candidates {
		if _, dup := seen[cand]; dup {
			continue
		}
		seen[cand] = struct{}{}
		if resolved, ok := isPortableNodeScript(cand); ok {
			return resolved
		}
	}
	return ""
}

// isPortableNodeScript verifies that path resolves to a regular, non-binary Node.js
// JavaScript entrypoint (rejecting native Mach-O/ELF binaries and host shell wrappers).
func isPortableNodeScript(path string) (string, bool) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false
	}
	resolved, err = filepath.Abs(resolved)
	if err != nil {
		return "", false
	}
	info, err := os.Stat(resolved)
	if err != nil || !info.Mode().IsRegular() || info.Size() == 0 || info.Size() > maxTonCLIScriptBytes {
		return "", false
	}

	f, err := os.Open(resolved)
	if err != nil {
		return "", false
	}
	defer f.Close()

	var header [512]byte
	n, err := f.Read(header[:])
	if err != nil && !errors.Is(err, io.EOF) {
		return "", false
	}
	sample := header[:n]
	if len(sample) == 0 || hasBinaryMagic(sample) {
		return "", false
	}

	firstLine := string(sample)
	if idx := strings.IndexByte(firstLine, '\n'); idx >= 0 {
		firstLine = firstLine[:idx]
	}
	firstLine = strings.TrimSpace(firstLine)
	if strings.HasPrefix(firstLine, "#!") {
		return resolved, strings.Contains(strings.ToLower(firstLine), "node")
	}

	switch strings.ToLower(filepath.Ext(resolved)) {
	case ".js", ".mjs", ".cjs":
		return resolved, true
	default:
		return "", false
	}
}

func hasBinaryMagic(sample []byte) bool {
	if bytes.IndexByte(sample, 0) >= 0 {
		return true
	}
	if len(sample) >= 4 {
		switch {
		case bytes.Equal(sample[:4], []byte{0x7f, 'E', 'L', 'F'}): // ELF
			return true
		case bytes.Equal(sample[:4], []byte{0xcf, 0xfa, 0xed, 0xfe}), // Mach-O 64 LE
			bytes.Equal(sample[:4], []byte{0xfe, 0xed, 0xfa, 0xcf}), // Mach-O 64 BE
			bytes.Equal(sample[:4], []byte{0xce, 0xfa, 0xed, 0xfe}), // Mach-O 32 LE
			bytes.Equal(sample[:4], []byte{0xfe, 0xed, 0xfa, 0xce}), // Mach-O 32 BE
			bytes.Equal(sample[:4], []byte{0xca, 0xfe, 0xba, 0xbe}), // Fat Mach-O BE
			bytes.Equal(sample[:4], []byte{0xbe, 0xba, 0xfe, 0xca}): // Fat Mach-O LE
			return true
		}
	}
	return false
}

func stageTonCLIBundle(bundlePath string) (string, error) {
	rawScript, err := os.ReadFile(bundlePath)
	if err != nil {
		return "", err
	}

	stageDir, err := os.MkdirTemp("", "ton618-cli-stage-*")
	if err != nil {
		return "", err
	}
	cleanupOnErr := true
	defer func() {
		if cleanupOnErr {
			_ = os.RemoveAll(stageDir)
		}
	}()

	distDir := filepath.Join(stageDir, "dist")
	if err := os.MkdirAll(distDir, 0o755); err != nil {
		return "", err
	}
	if !bytes.HasPrefix(rawScript, []byte("#!")) {
		rawScript = append([]byte("#!/usr/bin/env node\n"), rawScript...)
	}
	if err := os.WriteFile(filepath.Join(distDir, "cli.js"), rawScript, 0o755); err != nil {
		return "", err
	}

	pkgDir, pkgMeta := findTonCLIPackageRoot(bundlePath)
	if pkgMeta != nil {
		stagedPkg := map[string]any{
			"name":    "@ton618/cli",
			"private": true,
		}
		if pkgMeta.Type != "" {
			stagedPkg["type"] = pkgMeta.Type
		}
		pkgBytes, err := json.Marshal(stagedPkg)
		if err != nil {
			return "", err
		}
		if err := os.WriteFile(filepath.Join(stageDir, "package.json"), pkgBytes, 0o644); err != nil {
			return "", err
		}
		if len(pkgMeta.Dependencies) > 0 {
			if err := stageNodeDependencies(pkgDir, pkgMeta.Dependencies, filepath.Join(stageDir, "node_modules")); err != nil {
				return "", err
			}
		}
	} else if strings.EqualFold(filepath.Ext(bundlePath), ".mjs") {
		if err := os.WriteFile(filepath.Join(stageDir, "package.json"), []byte(`{"type":"module"}`), 0o644); err != nil {
			return "", err
		}
	}

	cleanupOnErr = false
	return stageDir, nil
}

func findTonCLIPackageRoot(bundlePath string) (string, *tonCLIPackageJSON) {
	dir := filepath.Dir(bundlePath)
	candidates := []string{dir}
	switch strings.ToLower(filepath.Base(dir)) {
	case "dist", "bin", "build":
		candidates = append(candidates, filepath.Dir(dir))
	}
	for _, cand := range candidates {
		raw, err := os.ReadFile(filepath.Join(cand, "package.json"))
		if err != nil {
			continue
		}
		var meta tonCLIPackageJSON
		if json.Unmarshal(raw, &meta) == nil {
			return cand, &meta
		}
	}
	return "", nil
}

func stageNodeDependencies(rootPkgDir string, rootDeps map[string]string, destNodeModules string) error {
	type depItem struct {
		name    string
		fromDir string
	}
	queue := make([]depItem, 0, len(rootDeps))
	for name, ver := range rootDeps {
		if strings.HasPrefix(strings.TrimSpace(ver), "workspace:") {
			continue
		}
		queue = append(queue, depItem{name: name, fromDir: rootPkgDir})
	}
	if len(queue) == 0 {
		return nil
	}

	resolved := make(map[string]string)
	for len(queue) > 0 {
		item := queue[0]
		queue = queue[1:]
		if _, seen := resolved[item.name]; seen {
			continue
		}
		pkgPath := resolveNodePackageDir(item.name, item.fromDir)
		if pkgPath == "" {
			continue
		}
		resolved[item.name] = pkgPath

		raw, err := os.ReadFile(filepath.Join(pkgPath, "package.json"))
		if err != nil {
			continue
		}
		var sub tonCLIPackageJSON
		if json.Unmarshal(raw, &sub) == nil {
			for depName, depVer := range sub.Dependencies {
				if strings.HasPrefix(strings.TrimSpace(depVer), "workspace:") {
					continue
				}
				if _, seen := resolved[depName]; !seen {
					queue = append(queue, depItem{name: depName, fromDir: pkgPath})
				}
			}
		}
	}

	for name, srcDir := range resolved {
		if strings.Contains(name, "..") || filepath.IsAbs(name) {
			return fmt.Errorf("invalid dependency name %q", name)
		}
		dstDir := filepath.Join(destNodeModules, filepath.FromSlash(name))
		if err := copyPureJSDepDir(srcDir, dstDir); err != nil {
			return fmt.Errorf("stage dependency %q: %w", name, err)
		}
	}
	return nil
}

func resolveNodePackageDir(pkgName, startDir string) string {
	rel := filepath.FromSlash(pkgName)
	cur := startDir
	for {
		cand := filepath.Join(cur, "node_modules", rel)
		if info, err := os.Stat(filepath.Join(cand, "package.json")); err == nil && !info.IsDir() {
			if realPath, err := filepath.EvalSymlinks(cand); err == nil {
				return realPath
			}
			return cand
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}

func copyPureJSDepDir(srcDir, dstDir string) error {
	return filepath.WalkDir(srcDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(srcDir, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dstDir, 0o755)
		}
		name := d.Name()
		if d.IsDir() {
			if name == "node_modules" || name == ".git" {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dstDir, rel), 0o755)
		}
		if strings.EqualFold(filepath.Ext(name), ".node") {
			return fmt.Errorf("native addon %s is not portable across architectures", name)
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dstDir, rel), data, 0o644)
	})
}
