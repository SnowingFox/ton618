package protocol

// Cloud sync (TON-213): client-facing types for non-git folder copies, git bundle overlays,
// sandbox change sets, and Continue-on-device apply outcomes. Exact mirrors live in
// packages/core/protocol/cloud.ts.

// CloudSyncSummary describes what a folder upload, git overlay, or change set carried.
type CloudSyncSummary struct {
	Files   int      `json:"files"`
	Commits int      `json:"commits,omitempty"`
	Secrets int      `json:"secrets,omitempty"`
	Bytes   int64    `json:"bytes"`
	Skipped []string `json:"skipped,omitempty"`
	Over    string   `json:"over,omitempty"`
}

// CloudApplyResult records the outcome of applying a thread's cloud change set back to a device.
type CloudApplyResult struct {
	Files      int      `json:"files"`
	Conflicts  []string `json:"conflicts,omitempty"`
	TargetID   string   `json:"targetId,omitempty"`
	TargetName string   `json:"targetName,omitempty"`
	AppliedAt  string   `json:"appliedAt,omitempty"`
}

// ThreadCloudChanges is returned by GET /api/threads/{id}/cloud-changes (and included as
// download availability in the Cloud popover ⋯ menu).
type ThreadCloudChanges struct {
	ThreadID              string            `json:"threadId"`
	Mode                  string            `json:"mode,omitempty"` // "" | "folder" | "git_overlay"
	HasChanges            bool              `json:"hasChanges"`
	Downloadable          bool              `json:"downloadable"`
	PendingApply          bool              `json:"pendingApply,omitempty"`
	PendingReturnTargetID string            `json:"pendingReturnTargetId,omitempty"`
	FolderName            string            `json:"folderName,omitempty"`
	SourceDeviceName      string            `json:"sourceDeviceName,omitempty"`
	BaseUploadedAt        string            `json:"baseUploadedAt,omitempty"`
	ChangesetAt           string            `json:"changesetAt,omitempty"`
	ChangesetBytes        int64             `json:"changesetBytes,omitempty"`
	Summary               *CloudSyncSummary `json:"summary,omitempty"`
	LastApply             *CloudApplyResult `json:"lastApply,omitempty"`
	ExpiresAt             string            `json:"expiresAt,omitempty"`
	// Files saved from the sandbox's workspace outside the project (TON-362); part of the same
	// download, under workspace/ in the ZIP.
	Workspace   *CloudSyncSummary `json:"workspace,omitempty"`
	WorkspaceAt string            `json:"workspaceAt,omitempty"`
}

// CloudFolderCopyInfo is returned by GET /api/projects/{id}/cloud-folder-copy.
type CloudFolderCopyInfo struct {
	ID               string            `json:"id"`
	ProjectID        string            `json:"projectId"`
	FolderKey        string            `json:"folderKey"`
	FolderName       string            `json:"folderName"`
	SourceDeviceName string            `json:"sourceDeviceName,omitempty"`
	ArchiveBytes     int64             `json:"archiveBytes"`
	Summary          *CloudSyncSummary `json:"summary,omitempty"`
	CreatedAt        string            `json:"createdAt"`
	LastUsedAt       string            `json:"lastUsedAt"`
	ExpiresAt        string            `json:"expiresAt"`
}
