package protocol

// AdminUsageTotals summarizes real platform or workspace usage over a time range.
type AdminUsageTotals struct {
	ActiveUsers      int     `json:"activeUsers"`
	TotalUsers       int     `json:"totalUsers"`
	ActiveWorkspaces int     `json:"activeWorkspaces"`
	TotalWorkspaces  int     `json:"totalWorkspaces"`
	Turns            int64   `json:"turns"`
	CompletedTurns   int64   `json:"completedTurns"`
	FailedTurns      int64   `json:"failedTurns"`
	SuccessRate      float64 `json:"successRate"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	TotalTokens      int64   `json:"totalTokens"`
	ModelSpendUSD    float64 `json:"modelSpendUsd"`
	RunningSandboxes int     `json:"runningSandboxes"`
	PausedSandboxes  int     `json:"pausedSandboxes"`
	LiveMemoryMB     int     `json:"liveMemoryMb"`
	CloudMinutes     float64 `json:"cloudMinutes"`
	CloudCostUSD     float64 `json:"cloudCostUsd"`
}

// AdminUsageDay is one calendar day of activity in AdminUsageOverview.TimeZone.
type AdminUsageDay struct {
	Day           string  `json:"day"`
	Turns         int64   `json:"turns"`
	FailedTurns   int64   `json:"failedTurns"`
	Tokens        int64   `json:"tokens"`
	ModelSpendUSD float64 `json:"modelSpendUsd"`
	CloudMinutes  float64 `json:"cloudMinutes"`
	Intensity     int     `json:"intensity"`
}

// AdminUsagePerson is aggregated usage for one user (display name and avatar only, never email).
type AdminUsagePerson struct {
	UserID           string  `json:"userId"`
	Name             string  `json:"name"`
	AvatarURL        string  `json:"avatarUrl,omitempty"`
	WorkspaceName    string  `json:"workspaceName,omitempty"`
	Turns            int64   `json:"turns"`
	FailedTurns      int64   `json:"failedTurns"`
	Tokens           int64   `json:"tokens"`
	ModelSpendUSD    float64 `json:"modelSpendUsd"`
	CloudMinutes     float64 `json:"cloudMinutes"`
	RunningSandboxes int     `json:"runningSandboxes"`
	PausedSandboxes  int     `json:"pausedSandboxes"`
	LastActiveAt     string  `json:"lastActiveAt,omitempty"`
}

// AdminUsageBreakdown is aggregated usage for one model or harness.
type AdminUsageBreakdown struct {
	Key      string  `json:"key"`
	Label    string  `json:"label"`
	Turns    int64   `json:"turns"`
	Sessions int64   `json:"sessions"`
	Tokens   int64   `json:"tokens"`
	SpendUSD float64 `json:"spendUsd"`
}

// AdminUsageError summarizes one real turn failure code in the range.
type AdminUsageError struct {
	Code       string `json:"code"`
	Count      int64  `json:"count"`
	LastSeenAt string `json:"lastSeenAt"`
}

// AdminUsageOverview is GET /api/admin/usage-overview.
type AdminUsageOverview struct {
	Range       string                `json:"range"`
	Scope       string                `json:"scope"`
	TimeZone    string                `json:"timeZone"`
	From        string                `json:"from,omitempty"`
	To          string                `json:"to"`
	Totals      AdminUsageTotals      `json:"totals"`
	Daily       []AdminUsageDay       `json:"daily"`
	People      []AdminUsagePerson    `json:"people"`
	TotalPeople int                   `json:"totalPeople"`
	ByModel     []AdminUsageBreakdown `json:"byModel"`
	ByHarness   []AdminUsageBreakdown `json:"byHarness"`
	Errors      []AdminUsageError     `json:"errors"`
}
