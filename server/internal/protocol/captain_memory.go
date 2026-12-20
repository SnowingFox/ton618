package protocol

// MemoryUpdatedEvent is the WorkspaceEvent.Type broadcast whenever a captain's Memory changes.
const MemoryUpdatedEvent = "memory.updated"

// CaptainMemoryKind categorizes a captain/workstream memory entry.
type CaptainMemoryKind string

const (
	MemoryKindDecision   CaptainMemoryKind = "decision"
	MemoryKindConvention CaptainMemoryKind = "convention"
	MemoryKindPreference CaptainMemoryKind = "preference"
	MemoryKindLearning   CaptainMemoryKind = "learning"
	MemoryKindFact       CaptainMemoryKind = "fact"
)

// AllCaptainMemoryKinds lists the canonical display order for memory kinds.
var AllCaptainMemoryKinds = []CaptainMemoryKind{
	MemoryKindDecision,
	MemoryKindConvention,
	MemoryKindPreference,
	MemoryKindLearning,
	MemoryKindFact,
}

// ValidCaptainMemoryKind reports whether k is one of the supported kinds.
func ValidCaptainMemoryKind(k CaptainMemoryKind) bool {
	switch k {
	case MemoryKindDecision, MemoryKindConvention, MemoryKindPreference, MemoryKindLearning, MemoryKindFact:
		return true
	default:
		return false
	}
}

// CaptainMemorySource records how an entry entered memory.
type CaptainMemorySource string

const (
	MemorySourcePerson CaptainMemorySource = "person"
	MemorySourceAgent  CaptainMemorySource = "agent"
	MemorySourceImport CaptainMemorySource = "import"
)

// CaptainMemory is one durable memory entry scoped to a captain or workstream thread.
type CaptainMemory struct {
	ID             string              `json:"id"`
	WorkspaceID    string              `json:"workspaceId"`
	CaptainID      string              `json:"captainId"`
	Kind           CaptainMemoryKind   `json:"kind"`
	Text           string              `json:"text"`
	Detail         string              `json:"detail,omitempty"`
	Source         CaptainMemorySource `json:"source"`
	SourceThreadID string              `json:"sourceThreadId,omitempty"`
	AuthorUserID   string              `json:"authorUserId,omitempty"`
	AuthorName     string              `json:"authorName,omitempty"`
	Pinned         bool                `json:"pinned"`
	Archived       bool                `json:"archived"`
	CreatedAt      string              `json:"createdAt"`
	UpdatedAt      string              `json:"updatedAt"`
}

// CaptainMemoryCounts summarizes active/pinned/archived counts for one captain.
type CaptainMemoryCounts struct {
	Total    int                          `json:"total"`
	Active   int                          `json:"active"`
	Pinned   int                          `json:"pinned"`
	Archived int                          `json:"archived"`
	ByKind   map[CaptainMemoryKind]int    `json:"byKind"`
}

// CaptainMemoryListResponse is returned by GET /api/captains/{id}/memory.
type CaptainMemoryListResponse struct {
	CaptainID  string              `json:"captainId"`
	Entries    []CaptainMemory     `json:"entries"`
	Counts     CaptainMemoryCounts `json:"counts"`
	CanEdit    bool                `json:"canEdit"`
	HasMore    bool                `json:"hasMore,omitempty"`
	NextOffset int                 `json:"nextOffset,omitempty"`
}

// CaptainMemoryMutationResponse is returned by POST / PATCH /api/captains/{id}/memory.
type CaptainMemoryMutationResponse struct {
	Entry   CaptainMemory       `json:"entry"`
	Created bool                `json:"created,omitempty"`
	Counts  CaptainMemoryCounts `json:"counts"`
}
