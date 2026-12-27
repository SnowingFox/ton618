package protocol

// TurnUsage matches @ton618/core/protocol TurnUsage.
type TurnUsage struct {
	ID               string  `json:"-"` // internal DB key
	TurnID           string  `json:"-"` // internal DB fk
	ThreadID         string  `json:"-"` // internal DB fk
	Provider         string  `json:"-"` // internal attribution
	ModelKey         string  `json:"-"` // internal attribution
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens int64   `json:"cacheWriteTokens,omitempty"`
	ReasoningTokens  int64   `json:"reasoningTokens,omitempty"`
	TotalTokens      int64   `json:"totalTokens,omitempty"`
	CostUSD          float64 `json:"costUsd,omitempty"`
	// ContextUsedPercent / ContextUsedTokens: the prompt size of the turn's LATEST model request
	// (what is in the context window now), never the turn's summed token counters above, which
	// count the conversation once per request (TON-159).
	ContextUsedPercent *float64 `json:"contextUsedPercent,omitempty"`
	ContextUsedTokens  *int64   `json:"contextUsedTokens,omitempty"`
	ContextWindow      *int     `json:"contextWindow,omitempty"`
}

// UsageCounters are cumulative token and cost counters for one model in a harness session.
type UsageCounters struct {
	Input        int64   `json:"input"`
	Output       int64   `json:"output"`
	CacheRead    int64   `json:"cacheRead"`
	CacheWrite   int64   `json:"cacheWrite"`
	CacheWrite5m int64   `json:"cacheWrite5m,omitempty"`
	CacheWrite1h int64   `json:"cacheWrite1h,omitempty"`
	Reasoning    int64   `json:"reasoning,omitempty"`
	CostUSD      float64 `json:"costUsd,omitempty"`
}

// Sub returns c − base field by field.
func (c UsageCounters) Sub(base UsageCounters) UsageCounters {
	return UsageCounters{
		Input:        c.Input - base.Input,
		Output:       c.Output - base.Output,
		CacheRead:    c.CacheRead - base.CacheRead,
		CacheWrite:   c.CacheWrite - base.CacheWrite,
		CacheWrite5m: c.CacheWrite5m - base.CacheWrite5m,
		CacheWrite1h: c.CacheWrite1h - base.CacheWrite1h,
		Reasoning:    c.Reasoning - base.Reasoning,
		CostUSD:      c.CostUSD - base.CostUSD,
	}
}

// NonNegative reports whether every counter is ≥ 0 (cost tolerates float rounding).
func (c UsageCounters) NonNegative() bool {
	return c.Input >= 0 && c.Output >= 0 && c.CacheRead >= 0 && c.CacheWrite >= 0 &&
		c.CacheWrite5m >= 0 && c.CacheWrite1h >= 0 && c.Reasoning >= 0 && c.CostUSD >= -1e-9
}

// UsageSnapshot is a harness session's cumulative usage per model (Claude Code modelUsage,
// Codex tokenUsage.total). Stored per thread as the baseline for the next turn's delta.
type UsageSnapshot struct {
	SessionID string                   `json:"sessionId"`
	Models    map[string]UsageCounters `json:"models"`
}

// ThreadModelUsageSummary aggregates token and cost totals for one model across a thread.
type ThreadModelUsageSummary struct {
	ModelKey    string  `json:"modelKey"`
	RouteID     string  `json:"routeId,omitempty"`
	TotalTokens int     `json:"totalTokens"`
	CostUSD     float64 `json:"costUsd"`
	TurnCount   int     `json:"turnCount"`
}

// ThreadUsageSummary aggregates token and cost totals across all turns of a thread
// so paginated ThreadDetail responses keep usage totals accurate.
type ThreadUsageSummary struct {
	InputTokens      int                       `json:"inputTokens"`
	OutputTokens     int                       `json:"outputTokens"`
	CacheReadTokens  int                       `json:"cacheReadTokens"`
	CacheWriteTokens int                       `json:"cacheWriteTokens"`
	ReasoningTokens  int                       `json:"reasoningTokens"`
	TotalTokens      int                       `json:"totalTokens"`
	TotalCostUSD     float64                   `json:"totalCostUsd"`
	TurnCount        int                       `json:"turnCount"`
	ByModel          []ThreadModelUsageSummary `json:"byModel,omitempty"`
	// WorkedMs is the time the thread's finished turns spent working (sum of turn durations),
	// set by the crew usage list; a turn still running is not included.
	WorkedMs int64 `json:"workedMs,omitempty"`
	// RunningSince is when the thread's running turn started (RFC 3339), if one is running.
	RunningSince string `json:"runningSince,omitempty"`
}

// UsageTotals aggregates token, cost, turn, and thread counters for usage analytics.
type UsageTotals struct {
	TotalTokens      int64   `json:"totalTokens"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	ReasoningTokens  int64   `json:"reasoningTokens"`
	TotalCostUSD     float64 `json:"totalCostUsd"`
	TurnCount        int64   `json:"turnCount"`
	ThreadCount      int64   `json:"threadCount"`
}

// UsageBreakdownRow summarizes usage grouped by harness or model.
type UsageBreakdownRow struct {
	Key          string  `json:"key"`
	Label        string  `json:"label"`
	Tokens       int64   `json:"tokens"`
	InputTokens  int64   `json:"inputTokens"`
	OutputTokens int64   `json:"outputTokens"`
	CacheTokens  int64   `json:"cacheTokens"`
	Turns        int64   `json:"turns"`
	Sessions     int64   `json:"sessions"`
	CostUSD      float64 `json:"costUsd"`
}

// UsageDailyPoint represents a single calendar day in the usage timeline / heatmap, in UsageAnalyticsResponse.TimeZone.
type UsageDailyPoint struct {
	Day          string  `json:"day"` // YYYY-MM-DD
	TotalTokens  int64   `json:"totalTokens"`
	InputTokens  int64   `json:"inputTokens"`
	OutputTokens int64   `json:"outputTokens"`
	CacheTokens  int64   `json:"cacheTokens"`
	CostUSD      float64 `json:"costUsd"`
	Turns        int64   `json:"turns"`
	Intensity    int     `json:"intensity"` // 0..4
}

// UsageTurnRow captures per-turn token & cost telemetry for the usage analytics log.
type UsageTurnRow struct {
	TurnID           string  `json:"turnId"`
	ThreadID         string  `json:"threadId"`
	ThreadTitle      string  `json:"threadTitle"`
	Harness          string  `json:"harness"`
	Model            string  `json:"model"`
	InputTokens      int64   `json:"inputTokens"`
	OutputTokens     int64   `json:"outputTokens"`
	CacheReadTokens  int64   `json:"cacheReadTokens"`
	CacheWriteTokens int64   `json:"cacheWriteTokens"`
	ReasoningTokens  int64   `json:"reasoningTokens"`
	TotalTokens      int64   `json:"totalTokens"`
	CostUSD          float64 `json:"costUsd"`
	DurationMS       *int64  `json:"durationMs,omitempty"`
	CreatedAt        string  `json:"createdAt"`
}

// UsageAnalyticsResponse is returned by GET /api/usage.
type UsageAnalyticsResponse struct {
	Range     string              `json:"range"`
	From      string              `json:"from,omitempty"`
	To        string              `json:"to,omitempty"`
	TimeZone  string              `json:"timeZone"` // the days of Daily are those of this zone
	Harness   string              `json:"harness,omitempty"`
	Totals    UsageTotals         `json:"totals"`
	ByHarness []UsageBreakdownRow `json:"byHarness"`
	ByModel   []UsageBreakdownRow `json:"byModel"`
	Daily     []UsageDailyPoint   `json:"daily"`
	Turns     []UsageTurnRow      `json:"turns"`
}

// ContextCategoryKind classifies a context window category.
type ContextCategoryKind string

const (
	ContextCategoryUsed     ContextCategoryKind = "used"
	ContextCategoryDeferred ContextCategoryKind = "deferred"
	ContextCategoryBuffer   ContextCategoryKind = "buffer"
	ContextCategoryFree     ContextCategoryKind = "free"
)

// ContextCategory represents one slice of a thread's context window breakdown.
type ContextCategory struct {
	ID     string              `json:"id"`
	Label  string              `json:"label"`
	Tokens int64               `json:"tokens"`
	Kind   ContextCategoryKind `json:"kind"`
}

// ThreadContextUsage matches @ton618/core/protocol ThreadContextUsage returned by GET /api/threads/{id}/context.
type ThreadContextUsage struct {
	ThreadID   string            `json:"threadId"`
	Harness    HarnessID         `json:"harness"`
	Source     string            `json:"source"` // "harness" | "estimate"
	UsedTokens int64             `json:"usedTokens"`
	MaxTokens  int64             `json:"maxTokens"`
	Percent    float64           `json:"percent"`
	Categories []ContextCategory `json:"categories"`
	Model      string            `json:"model,omitempty"`
	UpdatedAt  string            `json:"updatedAt"`
}
