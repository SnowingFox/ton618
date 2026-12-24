package protocol

const (
	// CloudEventDiskCopied / CloudEventCopyFailed: the server copied the disk of a paused sandbox and checked the copy, or could
	// not (data: bytes, complete, threads, not_saved, not_saved_count, doubts, error).
	CloudEventDiskCopied = "disk_copied"
	CloudEventCopyFailed = "copy_failed"
)

// CloudDiskCopy is one checked copy of a sandbox's /workspace on the server (TON-362).
type CloudDiskCopy struct {
	ID        string           `json:"id"`
	At        string           `json:"at"`
	Bytes     int64            `json:"bytes"`
	Complete  bool             `json:"complete"`           // everything in /workspace is in it, but .drive: those files go to the captain's Drive
	NotSaved  []string         `json:"notSaved,omitempty"` // by name, at most 50
	NotSavedN int              `json:"notSavedCount,omitempty"`
	Doubts    []string         `json:"doubts,omitempty"`    // why the list itself may not be all
	Installed []string         `json:"installed,omitempty"` // packages and caches, never copied
	Threads   []CloudThreadRef `json:"threads"`             // whose work is in it
	KeptUntil string           `json:"keptUntil,omitempty"` // "" while the sandbox is there
}
