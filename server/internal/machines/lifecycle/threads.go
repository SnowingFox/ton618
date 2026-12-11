package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/machines"
)

// Per-thread sandboxes: every cloud thread runs on its own machine (machines.thread_id). A
// sandbox is created with its thread, reused when the thread switches back to cloud, and
// deleted when the thread is archived or deleted; the thread's checkpoint outlives it.

// ThreadStore is the thread side of per-thread sandboxes (implemented by *db.DB). It is
// optional: a Store without it (unit-test fakes) skips the startup pass and thread details.
type ThreadStore interface {
	// GetMachineByThread returns the thread's live sandbox (machines.ErrMachineNotFound if none).
	GetMachineByThread(ctx context.Context, threadID string) (machines.Machine, error)
	// ListThreadsOnForeignMachines lists threads still pointing at another thread's machine.
	ListThreadsOnForeignMachines(ctx context.Context) ([]machines.SharedMachineThread, error)
	// MoveThreadToSandbox points a thread at its sandbox's target and machine id.
	MoveThreadToSandbox(ctx context.Context, threadID, targetID, machineID string) error
	// ThreadInfos returns title, project, last activity and checkpoint expiry by thread id.
	ThreadInfos(ctx context.Context, ids []string) (map[string]machines.ThreadInfo, error)
}

const (
	// sandboxNameMax caps a sandbox name taken from its thread's title.
	sandboxNameMax = 60
	// DefaultSandboxName names a sandbox whose thread has no title yet.
	DefaultSandboxName = "Cloud sandbox"
)

// ThreadSandboxName is the machine name of a thread's sandbox: the thread title, truncated,
// or "Cloud sandbox" for untitled threads.
func ThreadSandboxName(title string) string {
	t := strings.Join(strings.Fields(title), " ")
	if t == "" || t == "New Thread" || t == "New Bot" || t == "New Captain" {
		return DefaultSandboxName
	}
	if utf8.RuneCountInString(t) > sandboxNameMax {
		r := []rune(t)
		t = strings.TrimSpace(string(r[:sandboxNameMax-1])) + "…"
	}
	return t
}

func (c *Controller) threadStore() (ThreadStore, bool) {
	ts, ok := c.store.(ThreadStore)
	return ts, ok
}

// SandboxSize picks a new sandbox's size: the requested size when given (Create validates
// it), else the project's environment size when the provider offers it, else "" (Create's
// default: Large, or the largest the provider fits).
func (c *Controller) SandboxSize(requested, projectSize, provider string) string {
	if s := strings.TrimSpace(requested); s != "" {
		return s
	}
	size, ok := machines.SizeByID(strings.TrimSpace(projectSize))
	if !ok {
		return ""
	}
	provID := machines.ProviderID(strings.TrimSpace(provider))
	if provID == "" {
		provID = c.defaultProvider()
	}
	prov, err := c.reg.Get(provID)
	if err != nil || !prov.Capabilities().Fits(size) {
		return ""
	}
	return size.ID
}

// ThreadSandbox returns the thread's live sandbox, if it has one.
func (c *Controller) ThreadSandbox(ctx context.Context, threadID string) (machines.Machine, bool, error) {
	ts, ok := c.threadStore()
	if !ok || strings.TrimSpace(threadID) == "" {
		return machines.Machine{}, false, nil
	}
	m, err := ts.GetMachineByThread(ctx, threadID)
	if isNotFound(err) {
		return machines.Machine{}, false, nil
	}
	if err != nil {
		return machines.Machine{}, false, err
	}
	return m, true, nil
}

// EnsureThreadSandbox returns the thread's own sandbox, creating a sleeping one bound to it
// (in.ThreadID) when it has none. created reports whether a new one was made.
func (c *Controller) EnsureThreadSandbox(ctx context.Context, in CreateInput) (d MachineDetail, created bool, err error) {
	if strings.TrimSpace(in.ThreadID) == "" {
		return MachineDetail{}, false, fmt.Errorf("%w: a sandbox needs its thread", ErrInvalidInput)
	}
	if m, ok, err := c.ThreadSandbox(ctx, in.ThreadID); err != nil {
		return MachineDetail{}, false, err
	} else if ok && m.State == machines.StateDeleting {
		// Still bound until the delete finishes (one live sandbox per thread).
		return MachineDetail{}, false, fmt.Errorf("%w: the thread's sandbox is being deleted; try again in a moment", ErrMachineBusy)
	} else if ok {
		d, err := c.Detail(ctx, m.ID, false)
		return d, false, err
	}
	in.Start = false
	d, err = c.Create(ctx, in)
	return d, err == nil, err
}

// DeleteThreadSandbox deletes the thread's sandbox (instance and disk) in the background; its
// checkpoint is kept for retention. It never touches another thread's machine. It reports the
// machine being deleted ("" when the thread has none).
func (c *Controller) DeleteThreadSandbox(ctx context.Context, threadID string) string {
	m, ok, err := c.ThreadSandbox(ctx, threadID)
	if err != nil {
		c.log.Printf("machines: sandbox of thread %s: %v", threadID, err)
		return ""
	}
	if !ok || m.ThreadID != threadID {
		return ""
	}
	c.mu.Lock()
	if c.runCtx.Err() != nil {
		c.mu.Unlock()
		return ""
	}
	c.wg.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.wg.Done()
		dctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Minute)
		defer cancel()
		stop := context.AfterFunc(c.runCtx, cancel)
		defer stop()
		if err := c.Delete(dctx, m.ID); err != nil {
			c.log.Printf("machines: delete sandbox %s of thread %s: %v", m.ID, threadID, err)
			return
		}
		c.log.Printf("machines: deleted sandbox %s of thread %s", m.ID, threadID)
	}()
	return m.ID
}

// EnsureThreadSandboxes gives every thread still running on another thread's machine (left
// over from shared machines, migration 023) its own sleeping sandbox of the same size,
// provider and project, and moves the thread onto it. It runs once at server start and
// reports how many threads moved.
func (c *Controller) EnsureThreadSandboxes(ctx context.Context) (int, error) {
	ts, ok := c.threadStore()
	if !ok {
		return 0, nil
	}
	list, err := ts.ListThreadsOnForeignMachines(ctx)
	if err != nil {
		return 0, err
	}
	if len(list) == 0 {
		return 0, nil
	}
	ids := make([]string, 0, len(list))
	for _, r := range list {
		ids = append(ids, r.ThreadID)
	}
	infos, err := ts.ThreadInfos(ctx, ids)
	if err != nil {
		return 0, err
	}
	moved, seen := 0, map[string]bool{}
	var errs []error
	for _, r := range list {
		if ctx.Err() != nil {
			return moved, ctx.Err()
		}
		if seen[r.ThreadID] {
			continue
		}
		seen[r.ThreadID] = true
		in := CreateInput{
			WorkspaceID: r.WorkspaceID, OwnerUserID: r.OwnerUserID, ProjectID: r.ProjectID,
			Name: ThreadSandboxName(infos[r.ThreadID].Title), Size: r.Size, Provider: r.Provider, ThreadID: r.ThreadID,
		}
		d, _, err := c.EnsureThreadSandbox(ctx, in)
		if errors.Is(err, ErrInvalidInput) {
			// The old machine's provider or size is gone: fall back to the defaults.
			in.Size, in.Provider = "", ""
			d, _, err = c.EnsureThreadSandbox(ctx, in)
		}
		if err != nil {
			errs = append(errs, fmt.Errorf("thread %s: %w", r.ThreadID, err))
			continue
		}
		if err := ts.MoveThreadToSandbox(ctx, r.ThreadID, d.TargetID, d.ID); err != nil {
			errs = append(errs, fmt.Errorf("move thread %s: %w", r.ThreadID, err))
			continue
		}
		c.log.Printf("machines: thread %s moved off machine %s onto its own sandbox %s", r.ThreadID, r.MachineID, d.ID)
		moved++
	}
	return moved, errors.Join(errs...)
}

// attachThreads fills the thread fields of sandbox details: the thread's title and last
// activity, its current checkpoint and when that checkpoint expires.
func (c *Controller) attachThreads(ctx context.Context, ds []MachineDetail) {
	ts, ok := c.threadStore()
	ids := make([]string, 0, len(ds))
	for _, d := range ds {
		if d.ThreadID != "" {
			ids = append(ids, d.ThreadID)
		}
	}
	var infos map[string]machines.ThreadInfo
	if ok && len(ids) > 0 {
		var err error
		if infos, err = ts.ThreadInfos(ctx, ids); err != nil {
			c.log.Printf("machines: thread infos: %v", err)
		}
	}
	for i := range ds {
		d := &ds[i]
		if d.ThreadID == "" {
			continue
		}
		info, known := infos[d.ThreadID]
		if known {
			d.ThreadTitle = info.Title
			d.ThreadLastActivityAt = timePtr(info.LastActivityAt)
		}
		cp, has := c.cps.Latest(ctx, machines.CheckpointKey(d.Machine))
		if !has {
			continue
		}
		d.Checkpoint = &cp
		switch {
		case known && info.CheckpointExpiresAt != nil:
			d.CheckpointExpiresAt = info.CheckpointExpiresAt
		case cp.ExpiresAt != nil:
			d.CheckpointExpiresAt = cp.ExpiresAt
		case known && c.policy.CheckpointTTL > 0:
			d.CheckpointExpiresAt = timePtr(info.LastActivityAt.Add(c.policy.CheckpointTTL).UTC())
		}
	}
}
