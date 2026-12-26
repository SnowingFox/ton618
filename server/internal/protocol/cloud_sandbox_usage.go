package protocol

// CloudSandboxUsage is GET /api/usage/sandboxes (TON-431): what the caller's own sandboxes in the workspace used in a range. A unit is 1 vCPU /
// 4 GiB: a sandbox of 2 vCPU uses 2 unit seconds a second.
type CloudSandboxUsage struct {
	From        string `json:"from"`
	To          string `json:"to"`
	Seconds     int64  `json:"seconds"`
	UnitSeconds int64  `json:"unitSeconds"`
	// The parts of UnitSeconds: a person's free time, the plan's minutes, and the plan's credits or the balance.
	FreeUnitSeconds int64 `json:"freeUnitSeconds"`
	PlanUnitSeconds int64 `json:"planUnitSeconds"`
	PaidUnitSeconds int64 `json:"paidUnitSeconds"`
	// Started counts sandboxes that were created or woken in the range.
	Started int `json:"started"`
	// PeakMemoryMB is the most that ran at once.
	PeakMemoryMB int `json:"peakMemoryMb"`
	// Micros is the estimated cost at the provider's prices, not what the balance paid.
	Micros  int64                `json:"micros"`
	Days    []CloudUsageOfDay    `json:"days"`
	Threads []CloudUsageOfThread `json:"threads"`
	Sizes   []CloudUsageOfSize   `json:"sizes"`
	Memory  []CloudMemoryAt      `json:"memory"`
}

// CloudUsageOfDay is a calendar day in the asked time zone. Days without a sandbox are there too.
type CloudUsageOfDay struct {
	Date      string `json:"date"`
	Seconds   int64  `json:"seconds"`
	Sandboxes int    `json:"sandboxes"`
}

// CloudUsageOfThread: the largest first. One entry without a thread is what can't be named to the caller (any more), and the
// rest of a long list.
type CloudUsageOfThread struct {
	ThreadID      string `json:"threadId,omitempty"`
	ThreadCode    string `json:"threadCode,omitempty"`
	ThreadTitle   string `json:"threadTitle,omitempty"`
	ProjectID     string `json:"projectId,omitempty"`
	Seconds       int64  `json:"seconds"`
	UnitSeconds   int64  `json:"unitSeconds"`
	Sandboxes     int    `json:"sandboxes"`
	Micros        int64  `json:"micros"`
	LastSandboxID string `json:"lastSandboxId,omitempty"`
}

type CloudUsageOfSize struct {
	VCPU      int   `json:"vcpu"`
	MemoryMB  int   `json:"memoryMb"`
	Seconds   int64 `json:"seconds"`
	Sandboxes int   `json:"sandboxes"`
}

// CloudMemoryAt is the most that ran at once from At to the next point.
type CloudMemoryAt struct {
	At     string `json:"at"`
	UsedMB int    `json:"usedMb"`
}
