package machines

import "time"

// ThreadInfo is what the machines overview shows about the thread a sandbox runs
// (per-thread sandboxes: one live sandbox per cloud thread, machines.thread_id).
type ThreadInfo struct {
	ID             string
	Title          string
	ProjectID      string
	Archived       bool
	LastActivityAt time.Time
	// CheckpointExpiresAt is threads.checkpoint_expires_at when retention recorded it.
	CheckpointExpiresAt *time.Time
}

// SharedMachineThread is a thread still pointing at a cloud machine another thread owns (left
// over from shared machines; see migration 022). The startup pass gives each its own sandbox.
type SharedMachineThread struct {
	ThreadID    string
	WorkspaceID string
	ProjectID   string
	OwnerUserID string
	MachineID   string
	Size        string
	Provider    string
}
