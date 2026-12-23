package protocol

// CloudPeriod is what a workspace's sandboxes used in the present billing period, and what paid for it (TON-426). A unit is
// 1 vCPU / 4 GiB: a sandbox of 2 vCPU uses 2 unit seconds a second.
type CloudPeriod struct {
	From        string `json:"from"`
	To          string `json:"to"`
	Seconds     int64  `json:"seconds"`
	UnitSeconds int64  `json:"unitSeconds"`
	// The parts of UnitSeconds: a person's free time, the plan's minutes, and the plan's credits or the balance.
	FreeUnitSeconds int64 `json:"freeUnitSeconds"`
	PlanUnitSeconds int64 `json:"planUnitSeconds"`
	PaidUnitSeconds int64 `json:"paidUnitSeconds"`
	// Threads: the largest first, those whose time the caller sees on the thread itself. One entry without a thread is all
	// the others. Empty for a service, an API key and an agent.
	Threads []CloudPeriodThread `json:"threads"`
	// Free is the caller's own free time this month over all their workspaces, when nothing of a plan comes before it.
	Free *CloudFreePeriod `json:"free,omitempty"`
}

// CloudPeriodThread is a thread's part of it.
type CloudPeriodThread struct {
	ThreadID    string `json:"threadId,omitempty"`
	ThreadCode  string `json:"threadCode,omitempty"`
	ThreadTitle string `json:"threadTitle,omitempty"`
	Seconds     int64  `json:"seconds"`
	UnitSeconds int64  `json:"unitSeconds"`
}

// CloudFreePeriod is in minutes of 1 vCPU / 4 GiB.
type CloudFreePeriod struct {
	UsedMinutes    int64  `json:"usedMinutes"`
	AllowedMinutes int64  `json:"allowedMinutes"`
	StartsAgainAt  string `json:"startsAgainAt"`
}
