package protocol

// CloudMemory is GET /api/cloud/memory (TON-426): the memory of the caller's own running sandboxes, over all their
// workspaces, and what uses it.
type CloudMemory struct {
	// UsedMB counts what is starting, running, pausing or waking. AllowedMB 0 = no limit.
	UsedMB    int `json:"usedMb"`
	AllowedMB int `json:"allowedMb"`
	// Running is how many of them that are. AllowedRunning 0 = no limit.
	Running        int              `json:"running"`
	AllowedRunning int              `json:"allowedRunning"`
	Sandboxes      []CloudMemoryUse `json:"sandboxes"`
	// Service is the provider's account. Only the server's operator gets it.
	Service *CloudAccountMemory `json:"service,omitempty"`
}

// CloudMemoryUse is one sandbox. A paused one has its size and doesn't count. The thread and the workspace are left out
// when the caller can't open the thread (any more).
type CloudMemoryUse struct {
	CloudSharedThreads
	ID          string            `json:"id"`
	ThreadID    string            `json:"threadId,omitempty"`
	ThreadCode  string            `json:"threadCode,omitempty"`
	ThreadTitle string            `json:"threadTitle,omitempty"`
	ProjectID   string            `json:"projectId,omitempty"` // the thread's
	WorkspaceID string            `json:"workspaceId,omitempty"`
	Size        string            `json:"size,omitempty"`
	MemoryMB    int               `json:"memoryMb"`
	State       CloudSandboxState `json:"state"`
	Working     bool              `json:"working"` // a turn runs there
	Since       string            `json:"since"`   // when it began to work, to be idle or to rest
	KeepUntil   string            `json:"keepUntil,omitempty"`
	// What a person has to have seen to end it, as in CloudSandbox.
	Used       bool  `json:"used,omitempty"`
	UseCount   int64 `json:"useCount,omitempty"`
	Failure    int64 `json:"failure,omitempty"`
	SavesFirst bool  `json:"savesFirst,omitempty"`
}

// CloudAccountMemory is what the provider's account lets run at once, over everybody, and its balance.
type CloudAccountMemory struct {
	Name          string `json:"name"`
	UsedMB        int    `json:"usedMb"`
	AllowedMB     int    `json:"allowedMb"` // 0 = not known
	BalanceMicros int64  `json:"balanceMicros"`
	ReadAt        string `json:"readAt,omitempty"`
}
