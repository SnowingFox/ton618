package api

import (
	"context"
	"log"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Per-thread sandboxes: every cloud thread runs on its own machine. A sandbox is created with
// its thread (POST /api/threads runOn "cloud") or when the thread moves to cloud (PATCH runOn
// "cloud"), and deleted when the thread is archived or deleted. Its checkpoint is kept.

const errMachineIDOnCreate = `machineId is no longer supported: every cloud thread gets its own sandbox (use runOn: "cloud")`

// projectSandboxSize is the size in the project's environment spec ("" without one). It reads
// the stored environment only: listing never creates a default environment here.
func (s *Server) projectSandboxSize(ctx context.Context, projectID string) string {
	if s.db == nil || strings.TrimSpace(projectID) == "" {
		return ""
	}
	env, err := s.db.GetEnvironmentByProject(ctx, projectID)
	if err != nil {
		return ""
	}
	return env.Spec.Size
}

// createThreadSandbox gives a thread its own sleeping sandbox (reusing the one it already has):
// size from the request, else the project environment, else Large (or the largest the provider
// fits). It wakes on the thread's first turn.
func (s *Server) createThreadSandbox(ctx context.Context, th protocol.Thread, size, provider, ownerUserID string) (lifecycle.MachineDetail, error) {
	if ownerUserID == "" {
		ownerUserID = th.CreatedByUserID
	}
	size = s.machines.SandboxSize(size, s.projectSandboxSize(ctx, th.ProjectID), provider)
	d, _, err := s.machines.EnsureThreadSandbox(ctx, lifecycle.CreateInput{
		WorkspaceID: th.WorkspaceID,
		OwnerUserID: ownerUserID,
		Name:        lifecycle.ThreadSandboxName(th.Title),
		ProjectID:   th.ProjectID,
		Size:        strings.TrimSpace(size),
		Provider:    strings.TrimSpace(provider),
		ThreadID:    th.ID,
	})
	return d, err
}

// deleteThreadSandbox deletes a thread's own sandbox in the background (archive and delete of
// the thread). Best effort: failures are logged and the reconciler collects what is left.
func (s *Server) deleteThreadSandbox(ctx context.Context, threadID string) {
	if s.machines == nil || strings.TrimSpace(threadID) == "" {
		return
	}
	if id := s.machines.DeleteThreadSandbox(ctx, threadID); id != "" {
		log.Printf("threads: deleting sandbox %s of thread %s", id, threadID)
	}
}
