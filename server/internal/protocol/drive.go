package protocol

// Captain Drive (TON-222): shared, versioned, content-addressed artifacts owned by a captain
// (or workstream) and stored on the configured storage provider so images and reports survive
// stateless cloud sandbox reclaim.

// DriveUpdatedEvent is the WorkspaceEvent.Type broadcast whenever a captain's Drive changes.
const DriveUpdatedEvent = "drive.updated"

// DriveEntryKind discriminates files from folders inside a Drive.
type DriveEntryKind string

const (
	DriveEntryKindFile   DriveEntryKind = "file"
	DriveEntryKindFolder DriveEntryKind = "folder"
)

// DriveScope names the ownership scope of a Drive entry (v1 uses captain).
type DriveScope string

const (
	DriveScopeCaptain  DriveScope = "captain"
	DriveScopeOrg      DriveScope = "org"
	DriveScopePersonal DriveScope = "personal"
	DriveScopeProject  DriveScope = "project"
)

// DriveEntry is one file or folder in a captain's Drive.
type DriveEntry struct {
	ID          string         `json:"id"`
	WorkspaceID string         `json:"workspaceId"`
	Scope       DriveScope     `json:"scope"`
	CaptainID   string         `json:"captainId"`
	Path        string         `json:"path"`
	ParentPath  string         `json:"parentPath"`
	Name        string         `json:"name"`
	Kind        DriveEntryKind `json:"kind"`
	SHA256      string         `json:"sha256,omitempty"`
	BlobKey     string         `json:"-"`
	SizeBytes   int64          `json:"sizeBytes"`
	MimeType    string         `json:"mimeType,omitempty"`
	Version     int            `json:"version"`
	ItemCount   *int           `json:"itemCount,omitempty"`
	AuthorKind  string         `json:"authorKind,omitempty"`
	AuthorID    string         `json:"authorId,omitempty"`
	AuthorName  string         `json:"authorName,omitempty"`
	ThreadID    string         `json:"threadId,omitempty"`
	URL         string         `json:"url,omitempty"`
	CreatedAt   string         `json:"createdAt"`
	UpdatedAt   string         `json:"updatedAt"`
}

// DriveEntryVersion is one immutable historical revision of a Drive file.
type DriveEntryVersion struct {
	ID          string `json:"id"`
	EntryID     string `json:"entryId"`
	WorkspaceID string `json:"workspaceId"`
	CaptainID   string `json:"captainId"`
	Version     int    `json:"version"`
	SHA256      string `json:"sha256"`
	BlobKey     string `json:"-"`
	SizeBytes   int64  `json:"sizeBytes"`
	MimeType    string `json:"mimeType"`
	AuthorKind  string `json:"authorKind,omitempty"`
	AuthorID    string `json:"authorId,omitempty"`
	AuthorName  string `json:"authorName,omitempty"`
	ThreadID    string `json:"threadId,omitempty"`
	Note        string `json:"note,omitempty"`
	URL         string `json:"url,omitempty"`
	CreatedAt   string `json:"createdAt"`
}

// DriveSummary is the lightweight overview payload for the Overview card and Drive quota bar.
type DriveSummary struct {
	CaptainID          string       `json:"captainId"`
	FileCount          int          `json:"fileCount"`
	FolderCount        int          `json:"folderCount"`
	UsedBytes          int64        `json:"usedBytes"`
	WorkspaceUsedBytes int64        `json:"workspaceUsedBytes"`
	QuotaBytes         int64        `json:"quotaBytes"`
	MaxFileBytes       int64        `json:"maxFileBytes"`
	Recent             []DriveEntry `json:"recent"`
}

// DriveListResponse is returned by GET /api/drive/{captainId}/entries.
type DriveListResponse struct {
	CaptainID          string       `json:"captainId"`
	Path               string       `json:"path"`
	Entries            []DriveEntry `json:"entries"`
	UsedBytes          int64        `json:"usedBytes"`
	WorkspaceUsedBytes int64        `json:"workspaceUsedBytes"`
	QuotaBytes         int64        `json:"quotaBytes"`
	MaxFileBytes       int64        `json:"maxFileBytes"`
}

// DriveStatResponse is returned by GET /api/drive/{captainId}/stat.
type DriveStatResponse struct {
	Entry    DriveEntry          `json:"entry"`
	Versions []DriveEntryVersion `json:"versions"`
}

// DriveUploadResponse is returned by POST /api/drive/{captainId}/upload and PUT /files/*.
type DriveUploadResponse struct {
	Entry     DriveEntry `json:"entry"`
	Unchanged bool       `json:"unchanged,omitempty"`
}

// DriveDeleteResponse is returned by DELETE /api/drive/{captainId}/files/*.
type DriveDeleteResponse struct {
	Deleted int `json:"deleted"`
}
