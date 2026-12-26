package protocol

// Sandbox Previews (TON-253). Mirrors packages/core/protocol/previews.ts.
//
// An agent turn explicitly exposes either:
//   - a live HTTP service port inside its Cloud sandbox (`kind: "port"`), or
//   - a static HTML artifact snapshot (`kind: "html"`), stored in blob storage so it keeps working
//     even after the sandbox sleeps or is reclaimed.
//
// Every preview is served at `<domain>/sandbox-preview/<id>` with strict opaque-origin CSP
// isolation (`Content-Security-Policy: sandbox ...` without `allow-same-origin`).

// SandboxPreviewKind identifies what a preview serves.
type SandboxPreviewKind string

const (
	SandboxPreviewKindPort SandboxPreviewKind = "port"
	SandboxPreviewKindHTML SandboxPreviewKind = "html"
)

// SandboxPreviewVisibility controls who can view an awake preview URL.
// Even when visibility is "link", ONLY the preview owner can wake a sleeping machine.
type SandboxPreviewVisibility string

const (
	SandboxPreviewVisibilityLink      SandboxPreviewVisibility = "link"
	SandboxPreviewVisibilityWorkspace SandboxPreviewVisibility = "workspace"
	SandboxPreviewVisibilityPrivate   SandboxPreviewVisibility = "private"
)

// DefaultSandboxPreviewVisibility is who can open a preview when nobody says it: a port is for the people who can open its
// thread, a file for everybody with the link.
func DefaultSandboxPreviewVisibility(kind SandboxPreviewKind) SandboxPreviewVisibility {
	if kind == SandboxPreviewKindPort {
		return SandboxPreviewVisibilityWorkspace
	}
	return SandboxPreviewVisibilityLink
}

// SandboxPreviewState is the viewer-facing liveness state of a preview.
type SandboxPreviewState string

const (
	SandboxPreviewStateAwake   SandboxPreviewState = "awake"
	SandboxPreviewStateAsleep  SandboxPreviewState = "asleep"
	SandboxPreviewStateWaking  SandboxPreviewState = "waking"
	SandboxPreviewStateRevoked SandboxPreviewState = "revoked"
)

// EventSandboxPreviewUpdated is broadcast on /ws/events when a preview is exposed, woken, or revoked.
const EventSandboxPreviewUpdated = "sandbox_preview.updated"

// SandboxPreview is the API representation of an agent-exposed preview.
type SandboxPreview struct {
	ID           string                   `json:"id"`
	WorkspaceID  string                   `json:"workspaceId"`
	ThreadID     string                   `json:"threadId"`
	SandboxID    string                   `json:"sandboxId,omitempty"`
	OwnerUserID  string                   `json:"ownerUserId,omitempty"`
	Kind         SandboxPreviewKind       `json:"kind"`
	Port         int                      `json:"port,omitempty"`
	FilePath     string                   `json:"filePath,omitempty"`
	SizeBytes    int64                    `json:"sizeBytes,omitempty"`
	Title        string                   `json:"title"`
	Visibility   SandboxPreviewVisibility `json:"visibility"`
	URL          string                   `json:"url"`
	Path         string                   `json:"path"`
	State        SandboxPreviewState      `json:"state"`
	SandboxState CloudSandboxState        `json:"sandboxState,omitempty"`
	IsOwner      bool                     `json:"isOwner"`
	RevokedAt    string                   `json:"revokedAt,omitempty"`
	CreatedAt    string                   `json:"createdAt"`
	UpdatedAt    string                   `json:"updatedAt"`
	// Note is a sentence for the agent that made the preview, when it is not what it asked for.
	Note string `json:"note,omitempty"`
}

// SandboxPreviewStatus is the lightweight status payload returned by GET /api/previews/{id}/status
// (safe for the standalone asleep interstitial page; never leaks internal sandbox tokens).
type SandboxPreviewStatus struct {
	ID         string              `json:"id"`
	Kind       SandboxPreviewKind  `json:"kind"`
	Port       int                 `json:"port,omitempty"`
	FilePath   string              `json:"filePath,omitempty"`
	Title      string              `json:"title"`
	State      SandboxPreviewState `json:"state"`
	IsOwner    bool                `json:"isOwner"`
	SignedIn   bool                `json:"signedIn"`
	PreviewURL string              `json:"previewUrl"`
}
