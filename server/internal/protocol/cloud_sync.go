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
	Skipped []string `json:"skipped,omitempty"` // at most MaxCloudFileNames
	// SkippedCount is the number of all.
	SkippedCount int    `json:"skippedCount,omitempty"`
	Over         string `json:"over,omitempty"`
}

// CloudApplyResult records the outcome of applying a thread's cloud change set back to a device.
type CloudApplyResult struct {
	Files     int      `json:"files"`
	Conflicts []string `json:"conflicts,omitempty"` // at most MaxCloudFileNames
	// ConflictsCount is the number of all.
	ConflictsCount int    `json:"conflictsCount,omitempty"`
	TargetID       string `json:"targetId,omitempty"`
	TargetName     string `json:"targetName,omitempty"`
	AppliedAt      string `json:"appliedAt,omitempty"`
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
	// Git work that a person brought along (TON-372): it goes back to the device with the thread. SavedAt is when the server
	// last stored it, NotSaved why newer work in the sandbox isn't in it.
	Carried  bool   `json:"carried,omitempty"`
	SavedAt  string `json:"savedAt,omitempty"`
	NotSaved string `json:"notSaved,omitempty"`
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

// ProjectLocalWork is returned by GET /api/projects/{id}/local-work (TON-372): what a new cloud thread could bring along from
// the project's folder on the caller's device. Nothing was sent for this answer.
type ProjectLocalWork struct {
	// DeviceID is "" when there is no such folder that the caller may read.
	DeviceID   string `json:"deviceId,omitempty"`
	DeviceName string `json:"deviceName,omitempty"`
	Online     bool   `json:"online"`
	Mode       string `json:"mode,omitempty"` // "git" | "folder" (no Git address: the whole folder is copied)
	Branch     string `json:"branch,omitempty"`
	// Changes is nil when the device did not say it: offline, no answer in time, refused, or a folder.
	Changes *CloudSyncSummary `json:"changes,omitempty"`
	Empty   bool              `json:"empty,omitempty"`   // everything there is on the remote already
	Refused string            `json:"refused,omitempty"` // why the device can't hand it over now, in words
	// NeedsUpdate: ton618 there is too old to hand work over, and Refused says how to update it.
	NeedsUpdate bool `json:"needsUpdate,omitempty"`
	// Source names what this is about: this person, project, device, folder and Git address. A create that asks for the work sends
	// it back, and is refused when any of them has changed.
	Source string `json:"source,omitempty"`
}
