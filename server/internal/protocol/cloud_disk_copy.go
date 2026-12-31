package protocol

const (
	// CloudEventDiskCopied / CloudEventCopyFailed: the server copied the disk of a paused sandbox and checked the copy, or could
	// not (data: bytes, complete, threads, not_saved, not_saved_count, emptied, emptied_count, doubts, error).
	CloudEventDiskCopied = "disk_copied"
	CloudEventCopyFailed = "copy_failed"
)

// MaxCloudFileNames is how many names of unsaved files an answer or a live update has. The number beside them is of all.
const MaxCloudFileNames = 20

// CloudDiskCopy is one checked copy of a sandbox's /workspace on the server (TON-362).
type CloudDiskCopy struct {
	ID        string           `json:"id"`
	At        string           `json:"at"`
	Bytes     int64            `json:"bytes"`
	Complete  bool             `json:"complete"`           // everything in /workspace is in it, but .drive: those files go to the captain's Drive
	NotSaved  []string         `json:"notSaved,omitempty"` // by name, at most MaxCloudFileNames
	NotSavedN int              `json:"notSavedCount,omitempty"`
	Emptied   []string         `json:"emptied,omitempty"` // secret paths in Git: every commit is there, their content isn't. At most as many
	EmptiedN  int              `json:"emptiedCount,omitempty"`
	Doubts    []string         `json:"doubts,omitempty"`    // why the list itself may not be all
	Installed []string         `json:"installed,omitempty"` // packages and caches, never copied
	Threads   []CloudThreadRef `json:"threads"`             // whose work is in it
	KeptUntil string           `json:"keptUntil,omitempty"` // "" while the sandbox is there
}

// CloudCopyLimit is a limit for copies of disks that a service has reached. Only an operator reads it.
type CloudCopyLimit struct {
	ServiceName string `json:"serviceName"`
	Reason      string `json:"reason"` // CloudCopyLimit...
	// Of service_day.
	UsedSeconds  int64 `json:"usedSeconds,omitempty"`
	LimitSeconds int64 `json:"limitSeconds,omitempty"`
	// Of sandbox_day: how many sandboxes have used up their number or their time.
	Sandboxes int `json:"sandboxes,omitempty"`
}
