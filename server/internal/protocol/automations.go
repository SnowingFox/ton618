package protocol

// Automations (TON-168): a stored prompt that runs as its run-as user when a trigger fires
// (a schedule, a one-time time, or Run now). Each run is a normal thread turn.

// AutomationTargetKind is what an automation runs in.
type AutomationTargetKind string

const (
	// AutomationTargetCaptain wakes the captain with the instructions (or, in single mode with
	// a standing thread, that thread).
	AutomationTargetCaptain AutomationTargetKind = "captain"
	// AutomationTargetProject starts a thread in the project (new) or reuses one (single).
	AutomationTargetProject AutomationTargetKind = "project"
)

// AutomationThreadMode: a fresh thread per run, or one standing thread that keeps its context.
type AutomationThreadMode string

const (
	AutomationThreadNew    AutomationThreadMode = "new"
	AutomationThreadSingle AutomationThreadMode = "single"
)

// AutomationTriggerKind names a trigger type. Webhook and GitHub triggers come later behind
// the same row (config holds their settings).
type AutomationTriggerKind string

const (
	AutomationTriggerSchedule AutomationTriggerKind = "schedule"
	AutomationTriggerOnce     AutomationTriggerKind = "once"
	AutomationTriggerManual   AutomationTriggerKind = "manual"
)

// AutomationRunStatus is a run's lifecycle.
type AutomationRunStatus string

const (
	AutomationRunQueued  AutomationRunStatus = "queued"
	AutomationRunRunning AutomationRunStatus = "running"
	AutomationRunDone    AutomationRunStatus = "done"
	AutomationRunFailed  AutomationRunStatus = "failed"
	AutomationRunSkipped AutomationRunStatus = "skipped"
)

// AutomationApproval: an automation a captain drafted from chat waits for its owner to approve
// it before it is enabled ("" = none needed).
type AutomationApproval string

const (
	AutomationApprovalNone     AutomationApproval = ""
	AutomationApprovalPending  AutomationApproval = "pending"
	AutomationApprovalApproved AutomationApproval = "approved"
	AutomationApprovalRejected AutomationApproval = "rejected"
)

// AutomationTrigger is one way an automation fires.
type AutomationTrigger struct {
	ID   string                `json:"id"`
	Kind AutomationTriggerKind `json:"kind"`
	// Cron is a 5-field cron expression in Timezone (schedule).
	Cron string `json:"cron,omitempty"`
	// Timezone is an IANA zone name (schedule, once). Default UTC.
	Timezone string `json:"timezone,omitempty"`
	// RunAt is the one-time fire time (once), RFC3339.
	RunAt string `json:"runAt,omitempty"`
	// Summary is the plain-language form ("Weekdays at 9:00 AM UTC").
	Summary     string `json:"summary,omitempty"`
	NextFireAt  string `json:"nextFireAt,omitempty"`
	LastFiredAt string `json:"lastFiredAt,omitempty"`
	Position    int    `json:"position"`
}

// AutomationRunAs is the person an automation acts as.
type AutomationRunAs struct {
	UserID string `json:"userId"`
	Name   string `json:"name,omitempty"`
	Email  string `json:"email,omitempty"`
}

// Automation is a stored prompt with its triggers.
type Automation struct {
	ID           string               `json:"id"`
	WorkspaceID  string               `json:"workspaceId,omitempty"`
	Name         string               `json:"name"`
	Description  string               `json:"description,omitempty"`
	Instructions string               `json:"instructions"`
	TargetKind   AutomationTargetKind `json:"targetKind"`
	CaptainID    string               `json:"captainId,omitempty"`
	CaptainTitle string               `json:"captainTitle,omitempty"`
	ProjectID    string               `json:"projectId,omitempty"`
	ProjectName  string               `json:"projectName,omitempty"`
	ThreadMode   AutomationThreadMode `json:"threadMode"`
	// StandingThreadID is the thread single mode reuses (set on its first run).
	StandingThreadID   string          `json:"standingThreadId,omitempty"`
	StandingThreadCode string          `json:"standingThreadCode,omitempty"`
	RunAs              AutomationRunAs `json:"runAs"`
	CreatedByUserID    string          `json:"createdByUserId,omitempty"`
	CreatedByName      string          `json:"createdByName,omitempty"`
	// CreatedByThreadID is the captain that drafted it from chat.
	CreatedByThreadID string `json:"createdByThreadId,omitempty"`
	Enabled           bool   `json:"enabled"`
	// DisabledReason: why the server turned it off (its run-as user lost access, …).
	DisabledReason string             `json:"disabledReason,omitempty"`
	Approval       AutomationApproval `json:"approval,omitempty"`
	// Harness/ModelKey/RouteID pin a model; empty = the thread's current (or the run-as
	// user's default) model.
	Harness  HarnessID `json:"harness,omitempty"`
	ModelKey string    `json:"modelKey,omitempty"`
	RouteID  string    `json:"routeId,omitempty"`
	// MaxRunsPerDay caps runs per UTC day (0 = no cap); over the cap a run is recorded skipped.
	MaxRunsPerDay int `json:"maxRunsPerDay"`
	// Preflight is an optional plain-language "run when" condition checked before each run.
	Preflight       string `json:"preflight,omitempty"`
	NotifyOnFailure bool   `json:"notifyOnFailure,omitempty"`
	// OutcomeID / OutcomeMetric: the outcome (TON-169) whose scheduled check this is.
	OutcomeID     string              `json:"outcomeId,omitempty"`
	OutcomeMetric string              `json:"outcomeMetric,omitempty"`
	Triggers      []AutomationTrigger `json:"triggers"`
	// WhenSummary is every trigger's summary joined ("Daily at 9:00 AM UTC").
	WhenSummary string         `json:"whenSummary,omitempty"`
	NextRunAt   string         `json:"nextRunAt,omitempty"`
	LastRun     *AutomationRun `json:"lastRun,omitempty"`
	// Usage over the last 30 days.
	Runs30d    int     `json:"runs30d"`
	CostUSD30d float64 `json:"costUsd30d"`
	CreatedAt  string  `json:"createdAt"`
	UpdatedAt  string  `json:"updatedAt"`
	// CanEdit: the caller may change it (its owner or a workspace admin).
	CanEdit bool `json:"canEdit"`
}

// AutomationRun is one fire of an automation, skipped runs included.
type AutomationRun struct {
	ID           string              `json:"id"`
	AutomationID string              `json:"automationId"`
	TriggerID    string              `json:"triggerId,omitempty"`
	TriggerKind  string              `json:"triggerKind"`
	Status       AutomationRunStatus `json:"status"`
	Reason       string              `json:"reason,omitempty"`
	// Folded: how many scheduled times this run stands for (runs missed while down fold into one).
	Folded       int     `json:"folded,omitempty"`
	ScheduledFor string  `json:"scheduledFor,omitempty"`
	ThreadID     string  `json:"threadId,omitempty"`
	ThreadCode   string  `json:"threadCode,omitempty"`
	ThreadTitle  string  `json:"threadTitle,omitempty"`
	TurnID       string  `json:"turnId,omitempty"`
	CostUSD      float64 `json:"costUsd"`
	// RetryAt is set when a quota/429 failure is scheduled to retry automatically (RFC3339).
	RetryAt    string `json:"retryAt,omitempty"`
	RetryCount int    `json:"retryCount,omitempty"`
	CreatedAt  string `json:"createdAt"`
	StartedAt    string  `json:"startedAt,omitempty"`
	FinishedAt   string  `json:"finishedAt,omitempty"`
}

// AutomationUsageDay is one day of the Usage card chart.
type AutomationUsageDay struct {
	Date    string  `json:"date"` // YYYY-MM-DD (UTC)
	Runs    int     `json:"runs"`
	Skipped int     `json:"skipped"`
	CostUSD float64 `json:"costUsd"`
}

// AutomationDetail is GET /api/automations/{id}.
type AutomationDetail struct {
	Automation Automation           `json:"automation"`
	Runs       []AutomationRun      `json:"runs"`
	Usage      []AutomationUsageDay `json:"usage"`
}

// AutomationTriggerInput is a trigger in a create/update request.
type AutomationTriggerInput struct {
	Kind     AutomationTriggerKind `json:"kind"`
	Cron     string                `json:"cron,omitempty"`
	Timezone string                `json:"timezone,omitempty"`
	RunAt    string                `json:"runAt,omitempty"`
}

// CreateAutomationInput is POST /api/automations.
type CreateAutomationInput struct {
	Name            string                   `json:"name"`
	Description     string                   `json:"description,omitempty"`
	Instructions    string                   `json:"instructions"`
	TargetKind      AutomationTargetKind     `json:"targetKind,omitempty"`
	CaptainID       string                   `json:"captainId,omitempty"`
	ProjectID       string                   `json:"projectId,omitempty"`
	ThreadMode      AutomationThreadMode     `json:"threadMode,omitempty"`
	Enabled         *bool                    `json:"enabled,omitempty"`
	Harness         HarnessID                `json:"harness,omitempty"`
	ModelKey        string                   `json:"modelKey,omitempty"`
	RouteID         string                   `json:"routeId,omitempty"`
	MaxRunsPerDay   int                      `json:"maxRunsPerDay,omitempty"`
	Preflight       string                   `json:"preflight,omitempty"`
	NotifyOnFailure bool                     `json:"notifyOnFailure,omitempty"`
	Triggers        []AutomationTriggerInput `json:"triggers"`
}

// UpdateAutomationInput is PATCH /api/automations/{id}; nil fields are unchanged. Triggers,
// when set, replace the whole list.
type UpdateAutomationInput struct {
	Name            *string                   `json:"name,omitempty"`
	Description     *string                   `json:"description,omitempty"`
	Instructions    *string                   `json:"instructions,omitempty"`
	TargetKind      *AutomationTargetKind     `json:"targetKind,omitempty"`
	CaptainID       *string                   `json:"captainId,omitempty"`
	ProjectID       *string                   `json:"projectId,omitempty"`
	ThreadMode      *AutomationThreadMode     `json:"threadMode,omitempty"`
	Enabled         *bool                     `json:"enabled,omitempty"`
	Harness         *HarnessID                `json:"harness,omitempty"`
	ModelKey        *string                   `json:"modelKey,omitempty"`
	RouteID         *string                   `json:"routeId,omitempty"`
	MaxRunsPerDay   *int                      `json:"maxRunsPerDay,omitempty"`
	Preflight       *string                   `json:"preflight,omitempty"`
	NotifyOnFailure *bool                     `json:"notifyOnFailure,omitempty"`
	Triggers        *[]AutomationTriggerInput `json:"triggers,omitempty"`
}

// ThreadWakeupSource says who set a wake-up.
type ThreadWakeupSource string

const (
	WakeupSourceTimer      ThreadWakeupSource = "timer"
	WakeupSourceAutomation ThreadWakeupSource = "automation"
	WakeupSourceOutcome    ThreadWakeupSource = "outcome"
	// WakeupSourceRestart: a server restart cut the thread's turn, and it goes on by itself (TON-374).
	WakeupSourceRestart ThreadWakeupSource = "restart"
)

// ThreadWakeupStatus is a wake-up's lifecycle.
type ThreadWakeupStatus string

const (
	WakeupPending ThreadWakeupStatus = "pending"
	// WakeupDelivering: claimed by the scheduler, its turn not started yet.
	WakeupDelivering ThreadWakeupStatus = "delivering"
	WakeupFired      ThreadWakeupStatus = "fired"
	WakeupCancelled  ThreadWakeupStatus = "cancelled"
	WakeupFailed     ThreadWakeupStatus = "failed"
)

// ThreadWakeup is a future message to a thread.
type ThreadWakeup struct {
	ID                string             `json:"id"`
	ThreadID          string             `json:"threadId"`
	ThreadCode        string             `json:"threadCode,omitempty"`
	ThreadTitle       string             `json:"threadTitle,omitempty"`
	FireAt            string             `json:"fireAt"`
	Message           string             `json:"message"`
	Source            ThreadWakeupSource `json:"source"`
	AutomationID      string             `json:"automationId,omitempty"`
	OutcomeID         string             `json:"outcomeId,omitempty"`
	Metric            string             `json:"metric,omitempty"`
	CreatedByUserID   string             `json:"createdByUserId,omitempty"`
	CreatedByThreadID string             `json:"createdByThreadId,omitempty"`
	Status            ThreadWakeupStatus `json:"status"`
	Error             string             `json:"error,omitempty"`
	TurnID            string             `json:"turnId,omitempty"`
	CreatedAt         string             `json:"createdAt"`
	FiredAt           string             `json:"firedAt,omitempty"`
}

// CreateThreadWakeupInput is POST /api/threads/{id}/wakeups (`ton wake in|at`).
type CreateThreadWakeupInput struct {
	// FireAt is RFC3339; or InSeconds from now.
	FireAt    string `json:"fireAt,omitempty"`
	InSeconds int64  `json:"inSeconds,omitempty"`
	Message   string `json:"message"`
}

// ThreadWaiting is what a thread waits for: its soonest pending wake-up.
type ThreadWaiting struct {
	// Until is when it fires (RFC3339).
	Until string `json:"until"`
	// Reason is the plain label: "Reminder you set", "Scheduled · <automation>",
	// "Outcome check · <metric>".
	Reason       string             `json:"reason"`
	Source       ThreadWakeupSource `json:"source"`
	WakeupID     string             `json:"wakeupId"`
	AutomationID string             `json:"automationId,omitempty"`
}

// WaitingReason is the plain label of a pending wake-up.
func WaitingReason(source ThreadWakeupSource, automationName, metric string) string {
	switch source {
	case WakeupSourceAutomation:
		if automationName != "" {
			return "Scheduled · " + automationName
		}
		return "Scheduled"
	case WakeupSourceOutcome:
		if metric != "" {
			return "Outcome check · " + metric
		}
		return "Outcome check"
	case WakeupSourceRestart:
		return "Continues after the server restart"
	default:
		return "Reminder you set"
	}
}
