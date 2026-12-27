package jobs

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

const (
	maxRetainedJobs = 64
	maxJobLogLines  = 40
	installTimeout  = 10 * time.Minute
)

// Store abstracts ExecutionTarget persistence needed by the background job manager (satisfied by *db.DB).
type Store interface {
	GetTarget(ctx context.Context, id string) (protocol.ExecutionTarget, error)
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

// Manager tracks asynchronous background jobs (harness auto-installs) in a thread-safe
// in-memory ring and broadcasts lifecycle & progress events over realtime.Hub.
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
	rt, err := node.ResolveTargetNode(m.nodes, tgtCfg)
	if err != nil {
		return protocol.BackgroundJob{}, fmt.Errorf("target %s: device is offline: %w", tgtCfg.ID, err)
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

func appendJobLog(j *protocol.BackgroundJob, line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	if len(line) > 400 {
		line = textcut.Start(line, 400) + "..."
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

func nowRFC3339() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}
