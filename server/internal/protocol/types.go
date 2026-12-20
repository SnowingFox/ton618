package protocol

import (
	"encoding/json"
	"strings"
)

// HarnessID identifies a supported CLI coding harness.
type HarnessID string

const (
	HarnessClaudeCode HarnessID = "claude-code"
	HarnessCodex      HarnessID = "codex"
	HarnessOpenCode   HarnessID = "opencode"
)

// AllHarnesses returns the canonical ordered list of supported harnesses.
func AllHarnesses() []HarnessID {
	return []HarnessID{HarnessClaudeCode, HarnessCodex, HarnessOpenCode}
}

// EffortLevel represents a model reasoning effort tier.
type EffortLevel string

const (
	EffortLow    EffortLevel = "low"
	EffortMedium EffortLevel = "medium"
	EffortHigh   EffortLevel = "high"
	EffortXHigh  EffortLevel = "xhigh"
	EffortMax    EffortLevel = "max"
)

// ToolCategory classifies tool calls for UI grouping and permission policies.
type ToolCategory string

const (
	ToolCategoryRead     ToolCategory = "read"
	ToolCategorySearch   ToolCategory = "search"
	ToolCategoryEdit     ToolCategory = "edit"
	ToolCategoryShell    ToolCategory = "shell"
	ToolCategoryMCP      ToolCategory = "mcp"
	ToolCategoryWeb      ToolCategory = "web"
	ToolCategorySubagent ToolCategory = "subagent"
	ToolCategoryOther    ToolCategory = "other"
)

// ToolKind says what a tool call does, whatever the harness calls the tool (Claude `Bash`,
// Codex `commandExecution`, OpenCode `bash` are all "shell"). Set by harness.DescribeTool.
type ToolKind string

const (
	ToolKindRead        ToolKind = "read"
	ToolKindList        ToolKind = "list"
	ToolKindSearch      ToolKind = "search"
	ToolKindEdit        ToolKind = "edit"
	ToolKindShell       ToolKind = "shell"
	ToolKindWebFetch    ToolKind = "web_fetch"
	ToolKindWebSearch   ToolKind = "web_search"
	ToolKindSubagent    ToolKind = "subagent"
	ToolKindMCP         ToolKind = "mcp"
	ToolKindPeerMessage ToolKind = "peer_message"
	ToolKindPeerList    ToolKind = "peer_list"
	ToolKindTaskStop    ToolKind = "task_stop"
	ToolKindTaskOutput  ToolKind = "task_output"
	ToolKindPlanEnter   ToolKind = "plan_enter"
	ToolKindPlanExit    ToolKind = "plan_exit"
	ToolKindQuestion    ToolKind = "question"
	ToolKindToolSearch  ToolKind = "tool_search"
	ToolKindTodo        ToolKind = "todo"
	ToolKindSkill       ToolKind = "skill"
	ToolKindCompaction  ToolKind = "compaction"
	// ToolKindCarryover: ton618 carried the conversation into a new native session (another
	// machine, model or agent), or moved the native session file; one quiet status line.
	ToolKindCarryover ToolKind = "carryover"
	ToolKindImageView ToolKind = "image_view"
	ToolKindSchedule  ToolKind = "schedule"
	// ToolKindActionCard: a decision card ton618 adds to a captain's turn (outcome Track goal,
	// budget approval, completion; automation approval). Its state lives server-side; the card
	// fetches it and its buttons call the API (TON-169).
	ToolKindActionCard ToolKind = "action_card"
	ToolKindOther      ToolKind = "other"
)

// ToolDisplay says how the transcript shows a tool call.
type ToolDisplay string

const (
	// ToolDisplayCard: a rich card (shell command, file edit, subagent).
	ToolDisplayCard ToolDisplay = "card"
	// ToolDisplayLine: one step line ("Read coordinator.go"); output on expand.
	ToolDisplayLine ToolDisplay = "line"
	// ToolDisplayQuiet: one muted line, never the raw output the CLI wrote for the model.
	ToolDisplayQuiet ToolDisplay = "quiet"
	// ToolDisplayHidden: not a step (harness plumbing, or a call with its own card).
	ToolDisplayHidden ToolDisplay = "hidden"
)

// DiffFileStatus describes the change type of a file in a diff.
type DiffFileStatus string

const (
	DiffFileAdded    DiffFileStatus = "added"
	DiffFileModified DiffFileStatus = "modified"
	DiffFileDeleted  DiffFileStatus = "deleted"
	DiffFileRenamed  DiffFileStatus = "renamed"
)

// DiffFileSummary matches @ton618/core/protocol DiffFileSummary.
type DiffFileSummary struct {
	Path      string         `json:"path"`
	OldPath   string         `json:"oldPath,omitempty"`
	Status    DiffFileStatus `json:"status"`
	Additions int            `json:"additions"`
	Deletions int            `json:"deletions"`
	Patch     string         `json:"patch"`
}

// QuestionOption matches @ton618/core/protocol QuestionOption.
type QuestionOption struct {
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
	Preview     string `json:"preview,omitempty"`
}

// QuestionItem matches @ton618/core/protocol QuestionItem.
type QuestionItem struct {
	ID          string           `json:"id"`
	Header      string           `json:"header,omitempty"`
	Prompt      string           `json:"prompt"`
	MultiSelect bool             `json:"multiSelect,omitempty"`
	AllowOther  bool             `json:"allowOther"`
	Secret      bool             `json:"secret,omitempty"`
	Preview     string           `json:"preview,omitempty"`
	Options     []QuestionOption `json:"options"`
}

// ToolCallStatus matches @ton618/core/protocol ToolCallStatus.
type ToolCallStatus string

const (
	ToolCallRunning   ToolCallStatus = "running"
	ToolCallCompleted ToolCallStatus = "completed"
	ToolCallError     ToolCallStatus = "error"
	ToolCallDenied    ToolCallStatus = "denied"
	ToolCallCancelled ToolCallStatus = "cancelled"
)

// PlanStatus matches @ton618/core/protocol PlanStatus.
type PlanStatus string

const (
	PlanProposed         PlanStatus = "proposed"
	PlanApproved         PlanStatus = "approved"
	PlanChangesRequested PlanStatus = "changes_requested"
	PlanEditedApproved   PlanStatus = "edited_and_approved"
	PlanSuperseded       PlanStatus = "superseded"
	// PlanProceeding: the agent left plan mode on its own and carried on with the plan (crew
	// threads under a captain); it was never offered for review, so it has no Build button.
	PlanProceeding PlanStatus = "proceeding"
)

// PlanDecision matches @ton618/core/protocol PlanDecision.
type PlanDecision string

const (
	PlanDecisionApprove        PlanDecision = "approve"
	PlanDecisionRequestChanges PlanDecision = "request_changes"
	PlanDecisionEditAndApprove PlanDecision = "edit_and_approve"
)

// ApprovalStatus matches @ton618/core/protocol ApprovalStatus.
type ApprovalStatus string

const (
	ApprovalPending            ApprovalStatus = "pending"
	ApprovalApproved           ApprovalStatus = "approved"
	ApprovalApprovedForSession ApprovalStatus = "approved_for_session"
	ApprovalDenied             ApprovalStatus = "denied"
	ApprovalExpired            ApprovalStatus = "expired"
)

// ApprovalDecision matches @ton618/core/protocol ApprovalDecision.
type ApprovalDecision string

const (
	ApprovalDecisionApprove           ApprovalDecision = "approve"
	ApprovalDecisionApproveForSession ApprovalDecision = "approve_for_session"
	ApprovalDecisionDeny              ApprovalDecision = "deny"
)

// QuestionStatus matches @ton618/core/protocol QuestionStatus.
type QuestionStatus string

const (
	QuestionPending  QuestionStatus = "pending"
	QuestionAnswered QuestionStatus = "answered"
	QuestionSkipped  QuestionStatus = "skipped"
)

// QuestionAnswers matches @ton618/core/protocol QuestionAnswers (Record<string, string | string[]>).
type QuestionAnswers map[string]any

// BlockKind matches @ton618/core/protocol ChatBlockKind.
type BlockKind string

const (
	BlockKindText     BlockKind = "text"
	BlockKindThinking BlockKind = "thinking"
	BlockKindToolCall BlockKind = "tool_call"
	BlockKindTask     BlockKind = "task"
	BlockKindDiff     BlockKind = "diff"
	BlockKindPlan     BlockKind = "plan"
	BlockKindApproval BlockKind = "approval"
	BlockKindQuestion BlockKind = "question"
	BlockKindSteer    BlockKind = "steer"
	BlockKindError    BlockKind = "error"
)

// BackgroundTaskKind classifies background tasks across harnesses.
type BackgroundTaskKind string

const (
	BackgroundTaskSubagent BackgroundTaskKind = "subagent"
	BackgroundTaskShell    BackgroundTaskKind = "shell"
	BackgroundTaskMonitor  BackgroundTaskKind = "monitor"
)

// BackgroundTaskStatus represents the lifecycle state of a BackgroundTask.
type BackgroundTaskStatus string

const (
	BackgroundTaskRunning   BackgroundTaskStatus = "running"
	BackgroundTaskWaiting   BackgroundTaskStatus = "waiting"
	BackgroundTaskCompleted BackgroundTaskStatus = "completed"
	BackgroundTaskError     BackgroundTaskStatus = "error"
	BackgroundTaskStopped   BackgroundTaskStatus = "stopped"
)

// BackgroundTask captures a unified subagent, background shell, or monitor task across harnesses.
type BackgroundTask struct {
	ID           string               `json:"id"`
	TaskID       string               `json:"taskId,omitempty"`
	ThreadID     string               `json:"threadId"`
	TurnID       string               `json:"turnId"`
	CallID       string               `json:"callId,omitempty"`
	Kind         BackgroundTaskKind   `json:"kind"`
	Title        string               `json:"title"`
	Role         string               `json:"role,omitempty"`
	Model        string               `json:"model,omitempty"`
	Harness      HarnessID            `json:"harness,omitempty"`
	Status       BackgroundTaskStatus `json:"status"`
	LiveActivity string               `json:"liveActivity,omitempty"`
	Summary      string               `json:"summary,omitempty"`
	Command      string               `json:"command,omitempty"`
	Output       string               `json:"output,omitempty"`
	Error        string               `json:"error,omitempty"`
	ExitCode     *int                 `json:"exitCode,omitempty"`
	Steps        []ChatBlock          `json:"steps,omitempty"`
	StartedAt    string               `json:"startedAt"`
	CompletedAt  string               `json:"completedAt,omitempty"`
	DurationMS   *int64               `json:"durationMs,omitempty"`

	// Subagent detail (Claude Code Task/Agent tool): the prompt handed to the subagent,
	// its subagent_type, native agent id (used for SendMessage-based resume), token usage,
	// and the inter-agent messages exchanged with the parent session.
	Prompt       string            `json:"prompt,omitempty"`
	SubagentType string            `json:"subagentType,omitempty"`
	AgentID      string            `json:"agentId,omitempty"`
	Usage        *TurnUsage        `json:"usage,omitempty"`
	Messages     []SubagentMessage `json:"messages,omitempty"`
	// Resumable is true when the task was stopped/interrupted (e.g. harness process restarted)
	// and the harness can continue it (Claude Code SendMessage to the agent id).
	Resumable bool `json:"resumable,omitempty"`
	// Interrupted marks tasks that did not finish because the harness session ended
	// (server restart, process exit) rather than being stopped by the user.
	Interrupted bool   `json:"interrupted,omitempty"`
	ResumedFrom string `json:"resumedFrom,omitempty"`
	// ParentTaskID links a nested subagent (launched by another subagent) to its parent task.
	ParentTaskID string `json:"parentTaskId,omitempty"`
}

// SubagentMessage is one message exchanged between a parent agent and a subagent
// (prompt, SendMessage follow-ups, the subagent's final report / notifications).
type SubagentMessage struct {
	ID        string `json:"id"`
	Direction string `json:"direction"`      // "to_subagent" | "from_subagent"
	Kind      string `json:"kind,omitempty"` // "prompt" | "send_message" | "result" | "notification"
	Text      string `json:"text"`
	TS        string `json:"ts,omitempty"`
}

// ChatBlock is the discriminated-union wire shape matching @ton618/core/protocol ChatBlock.
type ChatBlock struct {
	// Base fields (all kinds)
	ID        string    `json:"id"`
	ThreadID  string    `json:"-"` // persisted in DB, omitted on wire if not part of ChatBlockBase
	TurnID    string    `json:"turnId"`
	Kind      BlockKind `json:"kind"`
	Seq       int64     `json:"seq"`
	CreatedAt string    `json:"createdAt,omitempty"`
	UpdatedAt string    `json:"updatedAt,omitempty"`

	// text & thinking
	Content    string `json:"content,omitempty"`
	Title      string `json:"title,omitempty"`
	DurationMS *int64 `json:"durationMs,omitempty"`
	Streaming  *bool  `json:"streaming,omitempty"`

	// tool_call
	CallID      string          `json:"callId,omitempty"`
	ToolName    string          `json:"toolName,omitempty"`
	Category    ToolCategory    `json:"category,omitempty"`
	ToolKind    ToolKind        `json:"toolKind,omitempty"`
	Display     ToolDisplay     `json:"display,omitempty"`
	Status      string          `json:"status,omitempty"`
	Input       map[string]any  `json:"input,omitempty"`
	Output      any             `json:"output,omitempty"`
	Error       string          `json:"error,omitempty"`
	StartedAt   string          `json:"startedAt,omitempty"`
	CompletedAt string          `json:"completedAt,omitempty"`
	Diff        json.RawMessage `json:"diff,omitempty"`

	// diff
	Files          []DiffFileSummary `json:"files,omitempty"`
	TotalAdditions *int              `json:"totalAdditions,omitempty"`
	TotalDeletions *int              `json:"totalDeletions,omitempty"`

	// plan
	PlanID   string `json:"planId,omitempty"`
	Overview string `json:"overview,omitempty"`
	Markdown string `json:"markdown,omitempty"`
	Feedback string `json:"feedback,omitempty"`

	// approval
	ApprovalID string `json:"approvalId,omitempty"`
	Reason     string `json:"reason,omitempty"`

	// question
	QuestionID string          `json:"questionId,omitempty"`
	Questions  []QuestionItem  `json:"questions,omitempty"`
	Answers    QuestionAnswers `json:"answers,omitempty"`

	// steer
	SteerID        string           `json:"steerId,omitempty"`
	MergedSteerIDs []string         `json:"mergedSteerIds,omitempty"`
	Text           string           `json:"text,omitempty"`
	SteerText      string           `json:"steerText,omitempty"`
	Attachments    []TurnAttachment `json:"attachments,omitempty"`
	// Source is set when the steer came from another thread, a crew update, an issue comment
	// or a connector rather than the owner (steer blocks and turn_steered events).
	Source *MessageSource `json:"source,omitempty"`
	// Intent: the steer was sent as a command (TON-176), e.g. a new outcome while a turn runs.
	Intent TurnIntent `json:"intent,omitempty"`

	// task (subagent / background shell / monitor)
	Task *BackgroundTask `json:"task,omitempty"`

	// error
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// StreamEvent matches @ton618/core/protocol StreamEvent discriminated union.
type StreamEvent struct {
	Type string `json:"type"`

	TurnID  string `json:"turnId,omitempty"`
	BlockID string `json:"blockId,omitempty"`

	// turn_started
	Harness     HarnessID   `json:"harness,omitempty"`
	ModelKey    string      `json:"modelKey,omitempty"`
	RouteID     string      `json:"routeId,omitempty"`
	Effort      EffortLevel `json:"effort,omitempty"`
	FastMode    *bool       `json:"fastMode,omitempty"`
	PlanMode    *bool       `json:"planMode,omitempty"`
	UserMessage string      `json:"userMessage,omitempty"`
	StartedAt   string      `json:"startedAt,omitempty"`
	// Source (turn_started / turn_steered): who sent the message when it was not the owner.
	Source *MessageSource `json:"source,omitempty"`
	// Intent (turn_started / turn_steered): the message was sent as a command (TON-176).
	Intent TurnIntent `json:"intent,omitempty"`
	// SenderUserID (turn_started, workstreams only): the member who sent the message (TON-228).
	SenderUserID string `json:"senderUserId,omitempty"`

	// text_delta / thinking_delta / thinking_done
	Delta      string `json:"delta,omitempty"`
	Title      string `json:"title,omitempty"`
	DurationMS *int64 `json:"durationMs,omitempty"`

	// tool_call_*
	CallID      string          `json:"callId,omitempty"`
	ToolName    string          `json:"toolName,omitempty"`
	Category    ToolCategory    `json:"category,omitempty"`
	ToolKind    ToolKind        `json:"toolKind,omitempty"`
	Display     ToolDisplay     `json:"display,omitempty"`
	Input       map[string]any  `json:"input,omitempty"`
	InputDelta  string          `json:"inputDelta,omitempty"`
	OutputDelta string          `json:"outputDelta,omitempty"`
	Output      any             `json:"output,omitempty"`
	Status      string          `json:"status,omitempty"`
	Error       string          `json:"error,omitempty"`
	CompletedAt string          `json:"completedAt,omitempty"`
	Diff        json.RawMessage `json:"diff,omitempty"`

	// diff_snapshot
	Files          []DiffFileSummary `json:"files,omitempty"`
	TotalAdditions *int              `json:"totalAdditions,omitempty"`
	TotalDeletions *int              `json:"totalDeletions,omitempty"`

	// plan_*
	PlanID   string `json:"planId,omitempty"`
	Overview string `json:"overview,omitempty"`
	Markdown string `json:"markdown,omitempty"`
	Feedback string `json:"feedback,omitempty"`

	// turn_steered / steer_cancelled
	Text           string           `json:"text,omitempty"`
	SteerText      string           `json:"steerText,omitempty"`
	SteerID        string           `json:"steerId,omitempty"`
	MergedSteerIDs []string         `json:"mergedSteerIds,omitempty"`
	Attachments    []TurnAttachment `json:"attachments,omitempty"`
	TS             string           `json:"ts,omitempty"`

	// thread_rewound
	RemovedTurnIDs []string `json:"removedTurnIds,omitempty"`
	FilesRestored  *bool    `json:"filesRestored,omitempty"`

	// approval_*
	ApprovalID string           `json:"approvalId,omitempty"`
	Reason     string           `json:"reason,omitempty"`
	Decision   ApprovalDecision `json:"decision,omitempty"`

	// question_*
	QuestionID string          `json:"questionId,omitempty"`
	Questions  []QuestionItem  `json:"questions,omitempty"`
	Answers    QuestionAnswers `json:"answers,omitempty"`

	// rate_limit_updated
	Provider     string        `json:"provider,omitempty"`
	TargetID     string        `json:"targetId,omitempty"`
	Quota        *QuotaStatus  `json:"quota,omitempty"`
	Windows      []QuotaWindow `json:"windows,omitempty"`
	RetryAfterMS *int64        `json:"retryAfterMs,omitempty"`

	// turn_usage / turn_completed
	Usage              *TurnUsage `json:"usage,omitempty"`
	InputTokens        *int64     `json:"inputTokens,omitempty"`
	OutputTokens       *int64     `json:"outputTokens,omitempty"`
	CacheReadTokens    *int64     `json:"cacheReadTokens,omitempty"`
	CacheWriteTokens   *int64     `json:"cacheWriteTokens,omitempty"`
	ReasoningTokens    *int64     `json:"reasoningTokens,omitempty"`
	TotalTokens        *int64     `json:"totalTokens,omitempty"`
	CostUSD            *float64   `json:"costUsd,omitempty"`
	ContextUsedPercent *float64   `json:"contextUsedPercent,omitempty"`
	ContextUsedTokens  *int64     `json:"contextUsedTokens,omitempty"`
	ContextWindow      *int       `json:"contextWindow,omitempty"`
	StopReason         string     `json:"stopReason,omitempty"`
	// UsageSnapshot is the harness's cumulative session counters after this turn_usage
	// (server-internal: the normalizer persists it as the next turn's baseline and never
	// serializes it to clients or thread_events).
	UsageSnapshot *UsageSnapshot `json:"-"`

	// turn_waiting: the main agent is idle, waiting on N background tasks (0 clears).
	WaitingOn *int `json:"waitingOn,omitempty"`

	// sandbox_status (TON-203): the turn is waiting for its cloud sandbox (Status = stage:
	// requesting|starting|resuming|connecting|ready|failed, Message = one line). SandboxID is
	// the cloud_sandboxes id; StartedFrom is "snapshot" or "template" on starting.
	SandboxID   string `json:"sandboxId,omitempty"`
	StartedFrom string `json:"startedFrom,omitempty"`
	RequestID   string `json:"requestId,omitempty"`

	// turn_retrying: the harness is backing off after a retryable API error (429, 5xx,
	// overloaded). Cleared by the next main-agent output or the end of the turn.
	Attempt     *int   `json:"attempt,omitempty"`
	MaxRetries  *int   `json:"maxRetries,omitempty"`
	ErrorStatus *int   `json:"errorStatus,omitempty"`
	RetryAt     string `json:"retryAt,omitempty"`

	// task_started / task_updated / task_completed
	Task         *BackgroundTask    `json:"task,omitempty"`
	TaskID       string             `json:"taskId,omitempty"`
	Kind         BackgroundTaskKind `json:"kind,omitempty"`
	Role         string             `json:"role,omitempty"`
	Model        string             `json:"model,omitempty"`
	Command      string             `json:"command,omitempty"`
	Step         *ChatBlock         `json:"step,omitempty"`
	ParentCallID string             `json:"parentCallId,omitempty"`
	LiveActivity string             `json:"liveActivity,omitempty"`
	Summary      string             `json:"summary,omitempty"`
	ExitCode     *int               `json:"exitCode,omitempty"`

	// turn_failed / turn_cancelled / rate_limit_updated
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
}

// ThreadEventRecord is a persisted row from thread_events ready to emit as a WSServerMessage("event").
type ThreadEventRecord struct {
	ThreadID string          `json:"threadId"`
	TurnID   string          `json:"turnId,omitempty"`
	Seq      int64           `json:"seq"`
	Type     string          `json:"type"`
	TS       string          `json:"ts"`
	Event    StreamEvent     `json:"event"`
	Raw      json.RawMessage `json:"-"`
}

// WSServerMessage matches @ton618/core/protocol WSServerMessage.
type WSServerMessage struct {
	Type         string       `json:"type"` // "hello" | "replay_start" | "event" | "replay_end" | "pong" | "error"
	ThreadID     string       `json:"threadId,omitempty"`
	LatestSeq    *int64       `json:"latestSeq,omitempty"`
	ActiveTurnID string       `json:"activeTurnId,omitempty"`
	ServerTime   string       `json:"serverTime,omitempty"`
	FromSeq      *int64       `json:"fromSeq,omitempty"`
	ToSeq        *int64       `json:"toSeq,omitempty"`
	Seq          *int64       `json:"seq,omitempty"`
	TS           string       `json:"ts,omitempty"`
	Event        *StreamEvent `json:"event,omitempty"`
	Code         string       `json:"code,omitempty"`
	Message      string       `json:"message,omitempty"`
}

// WSClientMessage matches @ton618/core/protocol WSClientMessage.
type WSClientMessage struct {
	Type       string          `json:"type"` // "subscribe" | "turn.cancel" | "turn.steer" | "approval.decide" | "question.answer" | "plan.decide" | "ping"
	ThreadID   string          `json:"threadId,omitempty"`
	AfterSeq   *int64          `json:"afterSeq,omitempty"`
	TurnID     string          `json:"turnId,omitempty"`
	Text       string          `json:"text,omitempty"`
	ApprovalID string          `json:"approvalId,omitempty"`
	Decision   string          `json:"decision,omitempty"`
	QuestionID string          `json:"questionId,omitempty"`
	Answers    QuestionAnswers `json:"answers,omitempty"`
	Skipped    bool            `json:"skipped,omitempty"`
	PlanID     string          `json:"planId,omitempty"`
	Markdown   string          `json:"markdown,omitempty"`
	Feedback   string          `json:"feedback,omitempty"`
	TS         string          `json:"ts,omitempty"`
}

// BackgroundJob tracks asynchronous operations such as harness installation or cloud devbox provisioning.
type BackgroundJob struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"` // "harness_install"
	Title       string   `json:"title"`
	Subtitle    string   `json:"subtitle,omitempty"`
	TargetID    string   `json:"targetId,omitempty"`
	Harness     string   `json:"harness,omitempty"`
	Status      string   `json:"status"`   // "running" | "completed" | "failed"
	Progress    int      `json:"progress"` // 0..100
	Stage       string   `json:"stage"`
	Logs        []string `json:"logs,omitempty"`
	Error       string   `json:"error,omitempty"`
	StartedAt   string   `json:"startedAt"`
	CompletedAt string   `json:"completedAt,omitempty"`
}

// WorkspaceEvent matches @ton618/core/protocol WorkspaceEvent.
type WorkspaceEvent struct {
	// Routing metadata (never serialized to clients): restricts delivery to one workspace
	// (and optionally one user, e.g. for private thread updates).
	WorkspaceID string `json:"-"`
	OnlyUserID  string `json:"-"`
	// OnlyUserIDs restricts delivery to these users (with OnlyUserID): the creator and editors
	// of a private thread (see ScopeToThread).
	OnlyUserIDs []string `json:"-"`
	// ExceptUserIDs skips these users (they got a fuller copy of the same event).
	ExceptUserIDs []string `json:"-"`

	Type       string           `json:"type"` // "thread.created" | "thread.updated" | "thread.deleted" | "target.status" | "node.status" | "quota.updated" | "providers.updated" | "job.started" | "job.progress" | "job.completed" | "job.failed" | "git.changed" | "projects.updated" | "browser.tabs"
	Thread     *Thread          `json:"thread,omitempty"`
	ThreadID   string           `json:"threadId,omitempty"`
	TurnID     string           `json:"turnId,omitempty"`
	Reaction   any              `json:"reaction,omitempty"`
	TargetID   string           `json:"targetId,omitempty"`
	Status     string           `json:"status,omitempty"`
	Target     *ExecutionTarget `json:"target,omitempty"`
	NodeID     string           `json:"nodeId,omitempty"`
	Node       *NodeInfo        `json:"node,omitempty"`
	Provider   string           `json:"provider,omitempty"`
	Quota      *QuotaStatus     `json:"quota,omitempty"`
	ProviderID string           `json:"providerId,omitempty"`
	Job        *BackgroundJob   `json:"job,omitempty"`
	// git.changed: a watched checkout moved (branch switch, worktree added/removed).
	Cwd       string       `json:"cwd,omitempty"`
	Head      *GitHeadInfo `json:"head,omitempty"`
	ThreadIDs []string     `json:"threadIds,omitempty"`
	// Machines round: machine.updated|deleted, prebuild.updated, billing.updated, device.pairing.
	MachineID     string `json:"machineId,omitempty"`
	Machine       any    `json:"machine,omitempty"`
	EnvironmentID string `json:"environmentId,omitempty"`
	Prebuild      any    `json:"prebuild,omitempty"`
	Pairing       any    `json:"pairing,omitempty"`
	// browser.tabs: the desktop browser host's full tab list (empty when it has none or went offline).
	Tabs []BrowserTab `json:"tabs,omitempty"`
	// thread.checkout: live checkout progress of ThreadID (cloning / preparing / ready / error).
	Checkout *ThreadCheckoutStatus `json:"checkout,omitempty"`
	// issue.created | issue.updated | issue.deleted
	IssueID string `json:"issueId,omitempty"`
	Issue   *Issue `json:"issue,omitempty"`
	// flow.created | flow.updated | flow.deleted
	FlowID string `json:"flowId,omitempty"`
	Flow   *Flow  `json:"flow,omitempty"`
	// automation.created | automation.updated | automation.deleted | automation.run (TON-168)
	AutomationID  string         `json:"automationId,omitempty"`
	Automation    *Automation    `json:"automation,omitempty"`
	AutomationRun *AutomationRun `json:"automationRun,omitempty"`
	// wakeup.changed: a thread's pending wake-ups changed (set, cancelled, fired).
	Wakeup *ThreadWakeup `json:"wakeup,omitempty"`
	// thread.queue: ThreadID's queued messages changed (TON-228); Queue is the whole list.
	Queue []QueuedMessage `json:"queue,omitempty"`
	// outcome.created | outcome.updated | outcome.deleted
	OutcomeID string   `json:"outcomeId,omitempty"`
	Outcome   *Outcome `json:"outcome,omitempty"`
	// connector.account_linked | connector.account_unlinked (TON-131), for OnlyUserID only.
	Linked *ConnectorLinkedAccount `json:"linked,omitempty"`
	// cloud_sandbox.updated (Sandbox) | cloud_snapshot.updated (CloudSnapshot) (TON-203).
	Sandbox       *CloudSandbox  `json:"sandbox,omitempty"`
	CloudSnapshot *CloudSnapshot `json:"cloudSnapshot,omitempty"`
	ProjectIDs    []string       `json:"projectIds,omitempty"`   // cloud_snapshot.updated: projects on that repo
	Deleted       bool           `json:"deleted,omitempty"`      // cloud_snapshot.updated: it expired or was removed
	CloudService  *CloudService  `json:"cloudService,omitempty"` // cloud_service.updated (operator)
	TS            string         `json:"ts,omitempty"`
}

// ModelRouteKind matches @ton618/core/protocol ModelRouteKind.
type ModelRouteKind string

const (
	RouteKindSubscription ModelRouteKind = "subscription"
	RouteKindMagpie       ModelRouteKind = "magpie"
	RouteKindBYOK         ModelRouteKind = "byok"
	RouteKindBuiltin      ModelRouteKind = "builtin"
	// RouteKindOfficial is the ton618 official gateway (/gateway/official/v1), billed with
	// workspace credits; upstream is Magpie locally, a managed provider pool in production.
	RouteKindOfficial ModelRouteKind = "official"
)

// ModelPricing matches @ton618/core/protocol ModelPricing (USD per 1M tokens).
type ModelPricing struct {
	InputPer1M      *float64 `json:"inputPer1M,omitempty"`
	OutputPer1M     *float64 `json:"outputPer1M,omitempty"`
	CacheReadPer1M  *float64 `json:"cacheReadPer1M,omitempty"`
	CacheWritePer1M *float64 `json:"cacheWritePer1M,omitempty"`
}

// ModelCatalogEntry matches @ton618/core/protocol ModelCatalogEntry.
type ModelCatalogEntry struct {
	ID              string         `json:"id"`
	Key             string         `json:"key"`
	Name            string         `json:"name"`
	Provider        string         `json:"provider"`
	RouteID         string         `json:"routeId"`
	RouteKind       ModelRouteKind `json:"routeKind"`
	RouteLabel      string         `json:"routeLabel"`
	Harnesses       []HarnessID    `json:"harnesses"`
	ContextWindow   int            `json:"contextWindow"`
	MaxOutputTokens *int           `json:"maxOutputTokens,omitempty"`
	Efforts         []EffortLevel  `json:"efforts"`
	SupportsFast    bool           `json:"supportsFast,omitempty"`
	Pricing         *ModelPricing  `json:"pricing,omitempty"`
	Featured        bool           `json:"featured,omitempty"`
	Badge           string         `json:"badge,omitempty"`
	ProviderModelID string         `json:"providerModelId,omitempty"`
	Older           bool           `json:"older,omitempty"`
	// Maker is the company that makes the model (anthropic, openai, xai, moonshotai, zai,
	// deepseek, google, qwen, minimax); the picker groups Official models by it.
	Maker string `json:"maker,omitempty"`
	// BYOK: the model can also run on the user's own key from its maker.
	BYOK bool `json:"byok,omitempty"`
	// Unavailable is a hint that the route can't run right now (no connection, gateway not
	// configured). Pickers never show it: every model stays selectable, the turn fails at run
	// time with an actionable error (turn.RoutePreflight). It only steers the default pick.
	// UnavailableReason says why and Connect names what fixes it ("official" | "codex" | "claude").
	Unavailable       bool   `json:"unavailable,omitempty"`
	UnavailableReason string `json:"unavailableReason,omitempty"`
	// UnavailableCode is the machine form of UnavailableReason (TON-144): "not_connected" (a CLI
	// subscription found on a device that the user hasn't connected), "signed_out",
	// "official_unavailable". Pickers list these entries muted with the reason, not selectable.
	UnavailableCode string `json:"unavailableCode,omitempty"`
	Connect         string `json:"connect,omitempty"`
	// SignedOut: a subscription whose CLI is installed but signed out on the caller's computer,
	// with no web sign-in. Pickers don't offer it (it stays resolvable for a thread already on it).
	SignedOut bool `json:"signedOut,omitempty"`
	// PriceNote describes long-context pricing ("Above 272K context: $16.00 in / $60.00 out").
	PriceNote string `json:"priceNote,omitempty"`
}

// ModelConnection matches @ton618/core/protocol ModelConnection: a subscription the user signed
// in to on the web (never carries a token).
type ModelConnection struct {
	ID           string `json:"id"`
	Provider     string `json:"provider"` // "codex" | "claude"
	Label        string `json:"label"`
	AccountLabel string `json:"accountLabel,omitempty"`
	PlanType     string `json:"planType,omitempty"`
	Status       string `json:"status"` // "connected" | "needs_reconnect"
	LastError    string `json:"lastError,omitempty"`
	ExpiresAt    string `json:"expiresAt,omitempty"`
	CreatedAt    string `json:"createdAt"`
	UpdatedAt    string `json:"updatedAt"`
}

// CodexDeviceSession matches @ton618/core/protocol CodexDeviceSession.
type CodexDeviceSession struct {
	SessionID       string           `json:"sessionId"`
	Status          string           `json:"status"` // pending | connected | expired | denied | error
	UserCode        string           `json:"userCode"`
	VerificationURL string           `json:"verificationUrl"`
	Interval        int              `json:"interval"`
	ExpiresAt       string           `json:"expiresAt"`
	Message         string           `json:"message,omitempty"`
	Connection      *ModelConnection `json:"connection,omitempty"`
}

// QuotaWindow matches @ton618/core/protocol QuotaWindow.
type QuotaWindow struct {
	ID            string  `json:"id"`
	Label         string  `json:"label"`
	WindowMinutes *int    `json:"windowMinutes,omitempty"`
	UsedPercent   float64 `json:"usedPercent"`
	LeftPercent   float64 `json:"leftPercent"`
	ResetsAt      string  `json:"resetsAt,omitempty"`
	Status        string  `json:"status,omitempty"`
	LimitedModel  string  `json:"limitedModel,omitempty"`
}

// QuotaSource matches @ton618/core/protocol QuotaSource.
type QuotaSource string

const (
	QuotaSourceMagpie QuotaSource = "magpie"
	QuotaSourceCLI    QuotaSource = "cli"
	QuotaSourceLive   QuotaSource = "live"
)

// QuotaAuthState matches @ton618/core/protocol QuotaAuthState.
type QuotaAuthState string

const (
	AuthStateSubscription QuotaAuthState = "subscription"
	AuthStateAPIKey       QuotaAuthState = "api_key"
	AuthStateSignedOut    QuotaAuthState = "signed_out"
	AuthStateMissing      QuotaAuthState = "missing"
	AuthStateUnknown      QuotaAuthState = "unknown"
)

// QuotaStatus matches @ton618/core/protocol QuotaStatus.
type QuotaStatus struct {
	ID           string         `json:"-"` // internal DB key
	WorkspaceID  string         `json:"-"` // internal DB scope
	TargetID     string         `json:"targetId"`
	NodeID       string         `json:"nodeId"`
	Provider     string         `json:"provider"`
	Source       QuotaSource    `json:"source"`
	AuthState    QuotaAuthState `json:"authState"`
	PlanTier     string         `json:"planTier,omitempty"`
	AccountLabel string         `json:"accountLabel,omitempty"`
	Balance      string         `json:"balance,omitempty"`
	Windows      []QuotaWindow  `json:"windows"`
	ProbedAt     string         `json:"probedAt,omitempty"`
	UpdatedAt    string         `json:"updatedAt"`
	// Connected is set per caller on CLI subscription quotas (claude, codex, opencode) (TON-144):
	// true when the caller clicked Connect for that provider or signed in to it on the web.
	// Detection alone never connects a subscription; unset on other quotas.
	Connected *bool `json:"connected,omitempty"`
}

// FavoriteModelSlot matches @ton618/core/protocol FavoriteModelSlot.
type FavoriteModelSlot struct {
	ModelKey string      `json:"modelKey"`
	RouteID  string      `json:"routeId"`
	Effort   EffortLevel `json:"effort,omitempty"`
	FastMode bool        `json:"fastMode,omitempty"`
}

// NodeStatus matches @ton618/core/protocol NodeStatus.
type NodeStatus string

const (
	NodeStatusOnline     NodeStatus = "online"
	NodeStatusOffline    NodeStatus = "offline"
	NodeStatusConnecting NodeStatus = "connecting"
	NodeStatusError      NodeStatus = "error"
)

// NodeInfo matches @ton618/core/protocol NodeInfo.
type NodeInfo struct {
	ID           string     `json:"id"`
	WorkspaceID  string     `json:"-"`
	Name         string     `json:"name"`
	Hostname     string     `json:"hostname"`
	OS           string     `json:"os"`
	Arch         string     `json:"arch"`
	Embedded     bool       `json:"embedded"`
	Kind         string     `json:"kind,omitempty"`
	OwnerUserID  string     `json:"ownerUserId,omitempty"`
	Access       string     `json:"access,omitempty"`
	Status       NodeStatus `json:"status"`
	Version      string     `json:"version,omitempty"`
	Capabilities []string   `json:"capabilities,omitempty"`
	LastSeenAt   string     `json:"lastSeenAt"`
	CreatedAt    string     `json:"createdAt,omitempty"`
	// RunsAs is how a connected daemon is kept running (TON-143): service | desktop |
	// terminal; empty for older daemons. Live only (not stored).
	RunsAs string `json:"runsAs,omitempty"`
	// UpdateMode is how a connected daemon gets new versions (TON-198): auto | desktop | off |
	// managed | dev | terminal; empty for older daemons. Live only (not stored).
	UpdateMode string `json:"updateMode,omitempty"`
}

// TargetKind matches @ton618/core/protocol TargetKind.
type TargetKind string

const (
	TargetKindLocal  TargetKind = "local"
	TargetKindSSH    TargetKind = "ssh"
	TargetKindDocker TargetKind = "docker"
)

// TargetStatus matches @ton618/core/protocol TargetStatus.
type TargetStatus string

const (
	TargetStatusOnline  TargetStatus = "online"
	TargetStatusOffline TargetStatus = "offline"
	TargetStatusProbing TargetStatus = "probing"
	TargetStatusError   TargetStatus = "error"
	TargetStatusUnknown TargetStatus = "unknown"
)

// HarnessProbeInfo matches @ton618/core/protocol HarnessProbeInfo.
type HarnessProbeInfo struct {
	Harness      HarnessID      `json:"harness"`
	Installed    bool           `json:"installed"`
	Path         string         `json:"path,omitempty"`
	Version      string         `json:"version,omitempty"`
	AuthState    QuotaAuthState `json:"authState,omitempty"`
	AccountLabel string         `json:"accountLabel,omitempty"`
	PlanTier     string         `json:"planTier,omitempty"`
	Transport    string         `json:"transport,omitempty"`
	Error        string         `json:"error,omitempty"`
	ProbedAt     string         `json:"probedAt,omitempty"`
}

// SSHTargetConfig matches @ton618/core/protocol SSHTargetConfig.
//
// Since TON-160 an SSH host connects from the server with its own stored key only: Host, Port
// and User, the private key (sealed at rest, never in JSON) and the host key pinned when it was
// added. HostAlias, IdentityFile, ProxyJump and ControlMaster are left from hosts imported from
// ~/.ssh/config before TON-160; they are no longer used to connect.
type SSHTargetConfig struct {
	Host          string `json:"host"`
	HostAlias     string `json:"hostAlias,omitempty"`
	Port          int    `json:"port,omitempty"`
	User          string `json:"user,omitempty"`
	IdentityFile  string `json:"identityFile,omitempty"`
	ProxyJump     string `json:"proxyJump,omitempty"`
	DefaultCwd    string `json:"defaultCwd,omitempty"`
	ControlMaster *bool  `json:"controlMaster,omitempty"`
	// HostKey is the host's public key in authorized_keys form, pinned on first connect.
	HostKey            string `json:"hostKey,omitempty"`
	HostKeyFingerprint string `json:"hostKeyFingerprint,omitempty"`
	// KeyFingerprint identifies the stored private key ("ED25519 SHA256:…"); the key itself is
	// write-only.
	KeyFingerprint string `json:"keyFingerprint,omitempty"`
	// HasKey: a private key is stored for this host (sealed in its own column, write-only).
	HasKey bool `json:"hasKey,omitempty"`
}

// DockerTargetConfig matches @ton618/core/protocol DockerTargetConfig.
type DockerTargetConfig struct {
	ContainerID   string `json:"containerId,omitempty"`
	ContainerName string `json:"containerName,omitempty"`
	Image         string `json:"image,omitempty"`
	User          string `json:"user,omitempty"`
	Workdir       string `json:"workdir,omitempty"`
	ComposeFile   string `json:"composeFile,omitempty"`
	Service       string `json:"service,omitempty"`
}

// ExecutionTarget matches @ton618/core/protocol ExecutionTarget.
type ExecutionTarget struct {
	ID           string              `json:"id"`
	WorkspaceID  string              `json:"workspaceId,omitempty"`
	NodeID       string              `json:"nodeId"`
	Name         string              `json:"name"`
	Kind         TargetKind          `json:"kind"`
	Status       TargetStatus        `json:"status"`
	DefaultCwd   string              `json:"defaultCwd,omitempty"`
	SSH          *SSHTargetConfig    `json:"ssh,omitempty"`
	Docker       *DockerTargetConfig `json:"docker,omitempty"`
	Harnesses    []HarnessProbeInfo  `json:"harnesses"`
	Env          map[string]string   `json:"env,omitempty"`
	LastProbedAt string              `json:"lastProbedAt,omitempty"`
	Error        string              `json:"error,omitempty"`
	IsDefault    bool                `json:"isDefault,omitempty"`
	// MachineID is set when this target is the execution target of a managed cloud machine
	// (derived from machines.target_id; not stored on the target row).
	MachineID string `json:"machineId,omitempty"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// HarnessMapToSlice converts a harness probe map into canonical ordered slice form.
func HarnessMapToSlice(m map[HarnessID]HarnessProbeInfo) []HarnessProbeInfo {
	out := make([]HarnessProbeInfo, 0, len(m))
	for _, h := range AllHarnesses() {
		if info, ok := m[h]; ok {
			out = append(out, info)
		}
	}
	for h, info := range m {
		found := false
		for _, known := range AllHarnesses() {
			if h == known {
				found = true
				break
			}
		}
		if !found {
			out = append(out, info)
		}
	}
	return out
}

// DockerContainerInfo matches @ton618/core/protocol DockerContainerInfo.
type DockerContainerInfo struct {
	ID        string            `json:"id"`
	Name      string            `json:"name"`
	Image     string            `json:"image"`
	State     string            `json:"state"`
	Status    string            `json:"status"`
	Workdir   string            `json:"workdir,omitempty"`
	Ports     []string          `json:"ports,omitempty"`
	CreatedAt string            `json:"createdAt,omitempty"`
	Labels    map[string]string `json:"labels,omitempty"`
}

// TargetFileEntry matches @ton618/core/protocol TargetFileEntry.
type TargetFileEntry struct {
	Path       string `json:"path"`
	Name       string `json:"name"`
	IsDir      bool   `json:"isDir"`
	Size       *int64 `json:"size,omitempty"`
	ModifiedAt string `json:"modifiedAt,omitempty"`
}

// SkillEntry describes a user-invocable agent skill discovered on an execution target.
type SkillEntry struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Scope        string `json:"scope"`  // "project" | "user" | "system"
	Source       string `json:"source"` // "claude" | "codex" | "opencode" | "agents"
	Path         string `json:"path"`
	ArgumentHint string `json:"argumentHint,omitempty"`
}

// DirEntry represents a directory candidate returned by target directory autocomplete.
type DirEntry struct {
	Path          string `json:"path"`
	Name          string `json:"name"`
	IsGitRepo     bool   `json:"isGitRepo"`
	CurrentBranch string `json:"currentBranch,omitempty"`
	Branch        string `json:"branch,omitempty"`
	// RemoteURL is the repository's origin URL, credentials stripped (TON-161 folder browser).
	RemoteURL string `json:"remoteUrl,omitempty"`
}

// BranchList represents git branches discovered on a target repository or GitHub repo.
type BranchList struct {
	Current       string   `json:"current"`
	DefaultBranch string   `json:"defaultBranch,omitempty"`
	Branches      []string `json:"branches"`
	// RemoteBranches lists origin/* branches without a local branch of the same name (short names).
	RemoteBranches []string `json:"remoteBranches,omitempty"`
}

// WorktreeInfo is one entry of `git worktree list --porcelain` on a target.
type WorktreeInfo struct {
	Path         string `json:"path"`
	Head         string `json:"head,omitempty"`
	Branch       string `json:"branch,omitempty"` // short name ("feat/x"); empty when detached or bare
	Detached     bool   `json:"detached,omitempty"`
	Bare         bool   `json:"bare,omitempty"`
	Locked       bool   `json:"locked,omitempty"`
	LockedReason string `json:"lockedReason,omitempty"`
	Prunable     bool   `json:"prunable,omitempty"`
	IsMain       bool   `json:"isMain,omitempty"` // the primary checkout (first porcelain record)
}

// WorktreeList is the worktree set of the repository containing a cwd.
// IsRepo is false for plain folders, which have no branches or worktrees.
type WorktreeList struct {
	IsRepo       bool           `json:"isRepo"`
	MainWorktree string         `json:"mainWorktree,omitempty"`
	Worktrees    []WorktreeInfo `json:"worktrees"`
}

// GitHeadInfo describes where a cwd sits in git: which repository, which checkout, which branch.
type GitHeadInfo struct {
	Cwd          string `json:"cwd"`
	IsRepo       bool   `json:"isRepo"`
	RepoRoot     string `json:"repoRoot,omitempty"`     // primary checkout of the repository
	WorktreeRoot string `json:"worktreeRoot,omitempty"` // top level of the checkout that contains cwd
	CommonDir    string `json:"commonDir,omitempty"`
	GitDir       string `json:"gitDir,omitempty"`
	Prefix       string `json:"prefix,omitempty"` // cwd relative to WorktreeRoot ("" at the top level)
	Branch       string `json:"branch,omitempty"` // empty when detached
	Head         string `json:"head,omitempty"`   // commit sha; empty on an unborn branch
	Detached     bool   `json:"detached,omitempty"`
	IsWorktree   bool   `json:"isWorktree,omitempty"` // cwd is inside a linked worktree, not the primary checkout
}

// GitStatusSummary is a cheap working-tree summary (no diffs).
type GitStatusSummary struct {
	Branch    string `json:"branch,omitempty"`
	Upstream  string `json:"upstream,omitempty"`
	Ahead     int    `json:"ahead,omitempty"`
	Behind    int    `json:"behind,omitempty"`
	Dirty     bool   `json:"dirty"`
	Files     int    `json:"files"`
	Staged    int    `json:"staged"`
	Untracked int    `json:"untracked"`
}

// ThreadGitInfo is a thread's effective working directory plus its live git state.
type ThreadGitInfo struct {
	ThreadID     string            `json:"threadId"`
	TargetID     string            `json:"targetId"`
	ProjectID    string            `json:"projectId,omitempty"`
	Cwd          string            `json:"cwd"`
	WorktreePath string            `json:"worktreePath,omitempty"`
	EffectiveCwd string            `json:"effectiveCwd"`
	Branch       string            `json:"branch,omitempty"` // persisted thread branch
	Head         *GitHeadInfo      `json:"head,omitempty"`
	Status       *GitStatusSummary `json:"status,omitempty"`
}

// ThreadWorktreeResult is returned after re-pointing a thread to a branch or worktree.
type ThreadWorktreeResult struct {
	Thread   Thread        `json:"thread"`
	Mode     string        `json:"mode"` // "worktree" | "checkout"
	Worktree *WorktreeInfo `json:"worktree,omitempty"`
	Head     *GitHeadInfo  `json:"head,omitempty"`
	Created  bool          `json:"created,omitempty"` // a new branch or worktree was created
}

// GitHubRepo represents a GitHub repository discovered via the `gh` CLI.
type GitHubRepo struct {
	NameWithOwner string `json:"nameWithOwner"`
	FullName      string `json:"fullName,omitempty"`
	Name          string `json:"name"`
	Owner         string `json:"owner"`
	Description   string `json:"description,omitempty"`
	DefaultBranch string `json:"defaultBranch"`
	IsPrivate     bool   `json:"isPrivate"`
	Private       bool   `json:"private"`
	URL           string `json:"url"`
	CloneURL      string `json:"cloneUrl,omitempty"`
	HTMLURL       string `json:"htmlUrl,omitempty"`
	SSHURL        string `json:"sshUrl,omitempty"`
	UpdatedAt     string `json:"updatedAt,omitempty"`
}

// GitHubStatus reports whether `gh` CLI is installed and authenticated.
type GitHubStatus struct {
	Available     bool   `json:"available"`
	Installed     bool   `json:"installed"`
	Authenticated bool   `json:"authenticated"`
	Login         string `json:"login,omitempty"`
	Username      string `json:"username,omitempty"`
	// Source is "app" when repositories come from the workspace's GitHub App installations,
	// empty for the node's gh CLI.
	Source string `json:"source,omitempty"`
	Error  string `json:"error,omitempty"`
}

// EnableBypassPermissionsResult reports the result of enabling dangerous skip-permissions
// (`skipDangerousModePermissionPrompt: true`, clearing `disableBypassPermissionsMode`) on a target.
type EnableBypassPermissionsResult struct {
	Enabled        bool   `json:"enabled"`
	Updated        bool   `json:"updated"`
	ConfigPath     string `json:"configPath,omitempty"`
	StillBlockedBy string `json:"stillBlockedBy,omitempty"` // "" | "user" | "project" | "managed"
	BlockedPath    string `json:"blockedPath,omitempty"`
}

// PullRequestState is the normalized lifecycle state of a GitHub Pull Request.
type PullRequestState string

const (
	PullRequestOpen   PullRequestState = "open"
	PullRequestDraft  PullRequestState = "draft"
	PullRequestMerged PullRequestState = "merged"
	PullRequestClosed PullRequestState = "closed"
)

// PullRequestInfo describes a GitHub Pull Request associated with a repo or branch.
type PullRequestInfo struct {
	Number         int              `json:"number"`
	Repo           string           `json:"repo,omitempty"`
	FullRepo       string           `json:"fullRepo,omitempty"`
	Title          string           `json:"title,omitempty"`
	URL            string           `json:"url"`
	State          PullRequestState `json:"state"`
	IsDraft        bool             `json:"isDraft,omitempty"`
	HeadBranch     string           `json:"headBranch,omitempty"`
	BaseBranch     string           `json:"baseBranch,omitempty"`
	ReviewDecision string           `json:"reviewDecision,omitempty"`
	Additions      int              `json:"additions,omitempty"`
	Deletions      int              `json:"deletions,omitempty"`
	UpdatedAt      string           `json:"updatedAt,omitempty"`
	// MergedAt / ClosedAt (RFC 3339) when the PR was merged or closed; the Overview shows
	// merged and closed PRs only for 24 h.
	MergedAt          string   `json:"mergedAt,omitempty"`
	ClosedAt          string   `json:"closedAt,omitempty"`
	StackID           string   `json:"stackId,omitempty"`
	StackPosition     int      `json:"stackPosition,omitempty"`
	StackSize         int      `json:"stackSize,omitempty"`
	StackParentNumber int      `json:"stackParentNumber,omitempty"`
	ChecksState       string   `json:"checksState,omitempty"`
	MatchedThreadIDs  []string `json:"matchedThreadIds,omitempty"`
	// MatchedIssueCodes lists the bot issues this PR is linked to (bot PR scoping).
	MatchedIssueCodes []string `json:"matchedIssueCodes,omitempty"`
}

// ProjectPullRequestsResponse lists recent GitHub Pull Requests for a project repository.
type ProjectPullRequestsResponse struct {
	ProjectID    string            `json:"projectId"`
	Repo         string            `json:"repo,omitempty"`
	PullRequests []PullRequestInfo `json:"pullRequests"`
}

// ThreadPullRequestsResponse returns the PR matching a thread's branch plus recent repo PRs.
type ThreadPullRequestsResponse struct {
	ThreadID     string            `json:"threadId"`
	Branch       string            `json:"branch,omitempty"`
	Repo         string            `json:"repo,omitempty"`
	BranchPR     *PullRequestInfo  `json:"branchPr,omitempty"`
	PullRequests []PullRequestInfo `json:"pullRequests"`
}

// GitFileStatus matches @ton618/core/protocol GitFileStatus.
type GitFileStatus string

const (
	GitFileAdded      GitFileStatus = "added"
	GitFileModified   GitFileStatus = "modified"
	GitFileDeleted    GitFileStatus = "deleted"
	GitFileRenamed    GitFileStatus = "renamed"
	GitFileUntracked  GitFileStatus = "untracked"
	GitFileConflicted GitFileStatus = "conflicted"
)

// GitFileChange matches @ton618/core/protocol GitFileChange.
type GitFileChange struct {
	Path      string        `json:"path"`
	OldPath   string        `json:"oldPath,omitempty"`
	Status    GitFileStatus `json:"status"`
	Staged    bool          `json:"staged"`
	Additions *int          `json:"additions,omitempty"`
	Deletions *int          `json:"deletions,omitempty"`
}

// GitStatusAndDiff matches @ton618/core/protocol GitStatusAndDiff.
type GitStatusAndDiff struct {
	IsRepo         bool              `json:"isRepo"`
	Root           string            `json:"root,omitempty"`
	Branch         string            `json:"branch,omitempty"`
	Upstream       string            `json:"upstream,omitempty"`
	Ahead          int               `json:"ahead,omitempty"`
	Behind         int               `json:"behind,omitempty"`
	Dirty          bool              `json:"dirty"`
	Files          []GitFileChange   `json:"files"`
	Diffs          []DiffFileSummary `json:"diffs"`
	TotalAdditions int               `json:"totalAdditions"`
	TotalDeletions int               `json:"totalDeletions"`
}

// Project matches @ton618/core/protocol Project.
type Project struct {
	ID string `json:"id"`
	// SortOrder is the user-defined sidebar position (lower first). Projects never reorder
	// on thread activity; 0 means "unsorted" and falls back to creation order.
	SortOrder   int    `json:"sortOrder,omitempty"`
	WorkspaceID string `json:"workspaceId,omitempty"`
	Name        string `json:"name"`
	Slug        string `json:"slug,omitempty"`
	Description string `json:"description,omitempty"`
	TargetID    string `json:"targetId"`
	Cwd         string `json:"cwd"`
	// RepoURL is the repository the project was created from or discovered at (projects.repo_url).
	// Targets other than the project's own check it out at ProjectCheckoutPath.
	RepoURL string `json:"repoUrl,omitempty"`
	// MachineCheckoutPath is where the project is checked out on a cloud machine
	// (MachineCheckoutPathFor); set on every read so the UI uses the server's path.
	MachineCheckoutPath string    `json:"machineCheckoutPath,omitempty"`
	DefaultBranch       string    `json:"defaultBranch,omitempty"`
	DefaultHarness      HarnessID `json:"defaultHarness,omitempty"`
	DefaultModelKey     string    `json:"defaultModelKey,omitempty"`
	DefaultRouteID      string    `json:"defaultRouteId,omitempty"`
	SetupScript         string    `json:"setupScript,omitempty"`
	Instructions        string    `json:"instructions,omitempty"`
	Color               string    `json:"color,omitempty"`
	IssuePrefix         string    `json:"issuePrefix,omitempty"`
	Archived            bool      `json:"archived,omitempty"`
	CreatedAt           string    `json:"createdAt"`
	UpdatedAt           string    `json:"updatedAt"`
	// Locations are where the project lives on the caller's own machines (TON-161): its home
	// (TargetID + Cwd) first, then every recorded checkout. The server keeps only the paths;
	// the code stays on the machines. Filtered per caller (a teammate's personal device never
	// shows); nil when the response is not caller-specific.
	Locations []ProjectLocation `json:"locations,omitempty"`
	// Folders are the project's local folders in order (TON-194), at most MaxProjectFolders. The
	// first is the primary: the thread's working directory (TargetID + Cwd, Locations), the only
	// one a worktree is made for. The others are extra roots the agent may read and edit in place.
	// Filtered per caller like Locations; nil when the response is not caller-specific.
	Folders []ProjectFolder `json:"folders,omitempty"`
}

// MaxProjectFolders is the most folders one project may have (owner 2026-12-18: 最多选10个).
const MaxProjectFolders = 10

// ProjectFolder is one local folder of a project (TON-194).
type ProjectFolder struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Primary is the thread's working directory: its paths are the project's Locations.
	Primary bool `json:"primary"`
	// RepoURL is the repository an extra folder came from ("" for the primary: Project.RepoURL).
	RepoURL string `json:"repoUrl,omitempty"`
	// Paths are where the folder is on each of the caller's machines. A machine of the project
	// that is missing here is "Not on <machine>" for this folder.
	Paths []ProjectFolderPath `json:"paths"`
}

// ProjectFolderPath is where one project folder is on one machine.
type ProjectFolderPath struct {
	TargetID string `json:"targetId"`
	Path     string `json:"path"`
}

// ProjectLocation is one machine a project is checked out on and where (TON-161).
type ProjectLocation struct {
	TargetID string `json:"targetId"`
	Path     string `json:"path"`
	// Primary is the project's own target and path (projects.target_id / cwd).
	Primary bool `json:"primary"`
	// Legacy: a pre-workbench checkout kept in place (TON-77).
	Legacy    bool   `json:"legacy,omitempty"`
	UpdatedAt string `json:"updatedAt,omitempty"`
}

// ProjectCommit represents a git commit entry returned by project overview/commits endpoints.
type ProjectCommit struct {
	Hash        string `json:"hash"`
	ShortHash   string `json:"shortHash"`
	Subject     string `json:"subject"`
	AuthorName  string `json:"authorName"`
	AuthorEmail string `json:"authorEmail,omitempty"`
	AuthoredAt  string `json:"authoredAt"`
}

// ProjectOverview summarizes git state, README, recent commits, and file count for a project.
type ProjectOverview struct {
	ProjectID     string          `json:"projectId"`
	IsGitRepo     bool            `json:"isGitRepo"`
	Branch        string          `json:"branch,omitempty"`
	Dirty         bool            `json:"dirty"`
	RemoteURL     string          `json:"remoteUrl,omitempty"`
	ReadmePath    string          `json:"readmePath,omitempty"`
	ReadmeContent string          `json:"readmeContent,omitempty"`
	ReadmeExcerpt string          `json:"readmeExcerpt,omitempty"`
	Commits       []ProjectCommit `json:"commits"`
	TotalCommits  int             `json:"totalCommits,omitempty"`
	FilesCount    int             `json:"filesCount,omitempty"`
	Error         string          `json:"error,omitempty"`
}

// ProjectFileContent holds the content of a file read from a project's execution target.
type ProjectFileContent struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	Size      int64  `json:"size"`
	Truncated bool   `json:"truncated,omitempty"`
	Binary    bool   `json:"binary,omitempty"`
}

// ThreadStatus matches @ton618/core/protocol ThreadStatus.
type ThreadStatus string

const (
	ThreadStatusIdle             ThreadStatus = "idle"
	ThreadStatusRunning          ThreadStatus = "running"
	ThreadStatusAwaitingApproval ThreadStatus = "awaiting_approval"
	ThreadStatusAwaitingQuestion ThreadStatus = "awaiting_question"
	ThreadStatusAwaitingPlan     ThreadStatus = "awaiting_plan"
	ThreadStatusError            ThreadStatus = "error"
	ThreadStatusArchived         ThreadStatus = "archived"
)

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

// TurnAttachment matches @ton618/core/protocol TurnAttachment.
type TurnAttachment struct {
	ID string `json:"id"`
	// "file" | "image" | "mention" | "skill", or an @-mentioned entity:
	// "thread" | "issue" | "pr" | "captain" | "person" | "device" | "subagent".
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Ref identifies a mentioned entity: thread/captain code (TH-12), issue code, PR URL,
	// device id, subagent task id or a person's email.
	Ref string `json:"ref,omitempty"`
	// Token is a mention's token as written in the message, without "@" (TON-186):
	// "captain:ton618", "thread:TH-74", "issue:TON-57", "pr:37", "person:ada", "file:src/app.ts".
	Token    string `json:"token,omitempty"`
	Path     string `json:"path,omitempty"`
	MimeType string `json:"mimeType,omitempty"`
	DataURL  string `json:"dataUrl,omitempty"`
	// BlobID references a server-uploaded attachment in blobstore (POST /api/attachments/upload).
	BlobID string `json:"blobId,omitempty"`
	// DrivePath is the Captain Drive relative path (e.g. "owner/2026-12-20/shot.png") when this
	// attachment was automatically saved to Captain Drive (TON-239).
	DrivePath string `json:"drivePath,omitempty"`
	Size      *int64 `json:"size,omitempty"`
}

// UploadedAttachment records metadata and workspace/user ownership for a blob-backed
// composer attachment streamed to blobstore via POST /api/attachments/upload.
type UploadedAttachment struct {
	ID          string `json:"id"`
	WorkspaceID string `json:"workspaceId"`
	UserID      string `json:"userId,omitempty"`
	BlobKey     string `json:"blobKey"`
	Filename    string `json:"filename"`
	MimeType    string `json:"mimeType"`
	SizeBytes   int64  `json:"sizeBytes"`
	SHA256      string `json:"sha256,omitempty"`
	ThreadID    string `json:"threadId,omitempty"`
	AttachedAt  string `json:"attachedAt,omitempty"`
	CreatedAt   string `json:"createdAt"`
}

// CaptainAvatar configures the visual avatar badge for a Captain thread.
type CaptainAvatar struct {
	Kind       string `json:"kind"` // "preset" | "emoji" | "pixel"
	Value      string `json:"value"`
	Background string `json:"background,omitempty"`
}

// ThreadAudience is who may see th besides workspace-wide viewers (TON-116): nil for a workspace
// thread (every member of its workspace), else its creator and editors. A private thread without
// a creator has an empty, non-nil audience: its events reach no one.
func ThreadAudience(th Thread) []string {
	if th.Visibility != "private" {
		return nil
	}
	out := make([]string, 0, 1+len(th.EditorUserIDs))
	if creator := strings.TrimSpace(th.CreatedByUserID); creator != "" {
		out = append(out, creator)
		for _, id := range th.EditorUserIDs {
			if id = strings.TrimSpace(id); id != "" && id != creator {
				out = append(out, id)
			}
		}
	}
	return out
}

// ScopeToThread restricts ev to the users who may see th (ThreadAudience). It returns false when
// th is private and nobody may see it, so the event must not be sent at all.
func (ev *WorkspaceEvent) ScopeToThread(th Thread) bool {
	aud := ThreadAudience(th)
	if aud == nil {
		return true
	}
	if len(aud) == 0 {
		return false
	}
	ev.OnlyUserIDs = aud
	return true
}

// Thread matches @ton618/core/protocol Thread.
type Thread struct {
	ID              string `json:"id"`
	Code            string `json:"code,omitempty"`
	WorkspaceID     string `json:"workspaceId,omitempty"`
	ProjectID       string `json:"projectId,omitempty"`
	TargetID        string `json:"targetId"`
	CreatedByUserID string `json:"createdByUserId,omitempty"`
	Visibility      string `json:"visibility,omitempty"` // "workspace" | "private"
	// RunOn is "cloud" when the thread runs in a cloud sandbox: its target is the workspace's
	// virtual cloud target, which GET /targets hides (TON-203). Empty otherwise.
	RunOn string `json:"runOn,omitempty"`
	// EditorUserIDs are the workspace members the creator gave edit access (TON-116): only the
	// creator and editors may change the thread; everyone else who can see it is read-only.
	EditorUserIDs    []string     `json:"editorUserIds,omitempty"`
	Cwd              string       `json:"cwd"`
	Branch           string       `json:"branch,omitempty"`
	WorktreePath     string       `json:"worktreePath,omitempty"`
	Title            string       `json:"title"`
	TitleSource      string       `json:"titleSource,omitempty"` // "default" | "auto" | "user"
	Harness          HarnessID    `json:"harness"`
	ModelKey         string       `json:"modelKey"`
	RouteID          string       `json:"routeId"`
	Effort           EffortLevel  `json:"effort"`
	FastMode         bool         `json:"fastMode,omitempty"`
	PlanMode         bool         `json:"planMode,omitempty"`
	PermissionMode   string       `json:"permissionMode,omitempty"`
	Status           ThreadStatus `json:"status"`
	HarnessSessionID string       `json:"harnessSessionId,omitempty"`
	ResumeSessionAt  string       `json:"-"` // internal rewind fork checkpoint UUID
	LastTurnID       string       `json:"lastTurnId,omitempty"`
	LastSeq          int64        `json:"-"`
	LastUsage        *TurnUsage   `json:"lastUsage,omitempty"`
	TotalCostUSD     float64      `json:"totalCostUsd,omitempty"`
	// UsageSummary: all-turn usage of the thread (tokens, cost, by model). Set on crew
	// listings with `usage=true`; nil elsewhere.
	UsageSummary *ThreadUsageSummary `json:"usageSummary,omitempty"`
	MessageCount int                 `json:"messageCount,omitempty"`
	Pinned       bool                `json:"pinned,omitempty"`
	Archived     bool                `json:"archived,omitempty"`
	// Unread: the caller marked this thread unread (TON-170, per person, thread_reads). Filled
	// on list and detail reads for the requesting user only; never broadcast.
	Unread    bool `json:"unread,omitempty"`
	IsCaptain bool `json:"isCaptain,omitempty"`
	// CaptainKind is "workstream" for a team captain (TON-228): several members chat with it
	// (members = its creator and EditorUserIDs), every message makes it answer, and it runs only
	// on the workspace cloud target. Empty for a personal captain and every other thread.
	CaptainKind string `json:"captainKind,omitempty"`
	CaptainID   string `json:"captainId,omitempty"`
	// CrewOfCaptain is set when CaptainID names a captain (bot) thread: the thread is that
	// captain's crew and is managed by it. A helper thread spawned by an ordinary thread has a
	// CaptainID (its parent may drive it) but is not crew.
	CrewOfCaptain      bool           `json:"crewOfCaptain,omitempty"`
	CaptainDescription string         `json:"captainDescription,omitempty"`
	CaptainAvatar      *CaptainAvatar `json:"captainAvatar,omitempty"`
	// IntegrationBotID is set on an integration thread: one external conversation (a Lark DM,
	// group chat or topic) that the named captain answers off its main thread. Its turns run as
	// that captain (same SOUL/MEMORY/CREW and crew powers) in a session of their own.
	IntegrationBotID string `json:"integrationBotId,omitempty"`
	// OriginThreadID is the thread that started this one (e.g. the integration thread that
	// spawned a crew thread); crew updates go back there.
	OriginThreadID string `json:"originThreadId,omitempty"`
	// ParentThreadID is set on a side thread (TON-163): a read-only thread opened beside its
	// parent, on the parent's machine and working directory, with the parent's harness and
	// sharing. It appears only in the parent's side panel, never in thread lists.
	ParentThreadID string     `json:"parentThreadId,omitempty"`
	BotHome        string     `json:"botHome,omitempty"` // bot (captain) home folder on its target
	BotConfig      *BotConfig `json:"botConfig,omitempty"`
	// CheckoutStatus: the project's repository on this thread's target is being cloned or
	// prepared (or failed to be). Nil once nothing has needed preparing.
	CheckoutStatus *ThreadCheckoutStatus `json:"checkoutStatus,omitempty"`
	LastActivityAt string                `json:"lastActivityAt"`
	CreatedAt      string                `json:"createdAt"`
	UpdatedAt      string                `json:"updatedAt"`
	// Waiting is the thread's soonest pending wake-up (TON-168): a timer it set, a scheduled
	// automation or an outcome check. Nil when nothing will wake it.
	Waiting *ThreadWaiting `json:"waiting,omitempty"`
	// AutomationID is set on a thread an automation run started (TON-168). Such threads stay out
	// of the sidebar; the Threads page shows them behind its Automations filter.
	AutomationID string `json:"automationId,omitempty"`
}

// CaptainCard pairs a Captain thread with live crew telemetry for sidebar/dashboard cards.
type CaptainCard struct {
	Thread
	CrewCount     int    `json:"crewCount"`
	OpenCrewCount int    `json:"openCrewCount"`
	NeedsYou      bool   `json:"needsYou"`
	Preview       string `json:"preview,omitempty"`
}

// FleetThreadStatus summarizes a single thread's live operational state for cross-session supervision.
type FleetThreadStatus struct {
	ThreadID         string       `json:"threadId"`
	Code             string       `json:"code,omitempty"`
	Title            string       `json:"title"`
	Status           ThreadStatus `json:"status"`
	Harness          HarnessID    `json:"harness"`
	ModelKey         string       `json:"modelKey,omitempty"`
	TargetName       string       `json:"targetName,omitempty"`
	TargetID         string       `json:"targetId,omitempty"`
	ProjectID        string       `json:"projectId,omitempty"`
	Cwd              string       `json:"cwd,omitempty"`
	WorktreePath     string       `json:"worktreePath,omitempty"`
	Branch           string       `json:"branch,omitempty"`
	CaptainID        string       `json:"captainId,omitempty"`
	ActiveTasksCount int          `json:"activeTasksCount"`
	NeedsAttention   bool         `json:"needsAttention"`
	LiveActive       bool         `json:"liveActive"`
	LastPreview      string       `json:"lastPreview,omitempty"`
	LastActivityAt   string       `json:"lastActivityAt"`
	TotalCostUSD     float64      `json:"totalCostUsd"`
}

// FleetSummary aggregates live operational status across all threads, tasks, and captains.
type FleetSummary struct {
	TotalThreads        int                 `json:"totalThreads"`
	WorkingCount        int                 `json:"workingCount"`
	WaitingCount        int                 `json:"waitingCount"`
	NeedsAttentionCount int                 `json:"needsAttentionCount"`
	IdleCount           int                 `json:"idleCount"`
	ActiveTasks         []BackgroundTask    `json:"activeTasks"`
	Threads             []FleetThreadStatus `json:"threads"`
	Captains            []CaptainCard       `json:"captains"`
}

// TurnIntent matches @ton618/core/protocol TurnIntent: what a person's message was sent as when
// it was a command rather than plain chat (TON-176). The harness never sees it; it still gets
// the message text. Empty = an ordinary message.
type TurnIntent string

const (
	// TurnIntentOutcomeNew: the New outcome dialog or `/outcomes new <goal>`.
	TurnIntentOutcomeNew TurnIntent = "outcome_new"
)

// NormalizeTurnIntent keeps known intents and drops anything else (a client cannot store
// arbitrary strings on a turn).
func NormalizeTurnIntent(v string) TurnIntent {
	switch TurnIntent(strings.TrimSpace(v)) {
	case TurnIntentOutcomeNew:
		return TurnIntentOutcomeNew
	}
	return ""
}

// TurnStatus matches @ton618/core/protocol TurnStatus.
type TurnStatus string

const (
	TurnStatusQueued    TurnStatus = "queued"
	TurnStatusRunning   TurnStatus = "running"
	TurnStatusCompleted TurnStatus = "completed"
	TurnStatusFailed    TurnStatus = "failed"
	TurnStatusCancelled TurnStatus = "cancelled"
)

// TurnRecord matches @ton618/core/protocol TurnRecord.
type TurnRecord struct {
	ID        string `json:"id"`
	ThreadID  string `json:"threadId"`
	UserID    string `json:"-"`
	TurnIndex int    `json:"turnIndex,omitempty"`
	// SenderUserID is the person who sent the turn's message (turns.user_id), shown on
	// workstream chats as their avatar and name (TON-228). Empty for system turns (crew updates,
	// wakes) and in single-user local mode. Only set on workstream threads (see
	// ThreadDetail filling); other threads keep the person out of the payload.
	SenderUserID              string           `json:"senderUserId,omitempty"`
	UserMessage               string           `json:"userMessage"`
	Attachments               []TurnAttachment `json:"attachments,omitempty"`
	Source                    *MessageSource   `json:"source,omitempty"`
	Intent                    TurnIntent       `json:"intent,omitempty"`
	Harness                   HarnessID        `json:"harness"`
	ModelKey                  string           `json:"modelKey"`
	RouteID                   string           `json:"routeId"`
	Effort                    EffortLevel      `json:"effort,omitempty"`
	FastMode                  bool             `json:"fastMode,omitempty"`
	PlanMode                  bool             `json:"planMode,omitempty"`
	Status                    TurnStatus       `json:"status"`
	Usage                     *TurnUsage       `json:"usage,omitempty"`
	Steers                    []string         `json:"steers,omitempty"`
	ErrorCode                 string           `json:"errorCode,omitempty"`
	ErrorMessage              string           `json:"errorMessage,omitempty"`
	StartedAt                 string           `json:"startedAt"`
	CompletedAt               string           `json:"completedAt,omitempty"`
	DurationMS                *int64           `json:"durationMs,omitempty"`
	WaitingOnTasks            int              `json:"waitingOnTasks,omitempty"`
	HarnessUserMessageID      string           `json:"-"`
	HarnessAssistantMessageID string           `json:"-"`

	// SandboxRequestID: the cloud sandbox request id (req_…) of a cloud turn, kept on the turn
	// so a failed start shows it after a reload (TON-203). Cloud error codes:
	// sandbox_start_failed | out_of_credits | limit_reached | cloud_unavailable.
	SandboxRequestID string `json:"sandboxRequestId,omitempty"`
	// SetupStatus: the Setup environment block this cloud turn ran (TON-209), kept on the turn
	// so every turn shows its own steps after a reload (the thread keeps only the newest).
	SetupStatus *ThreadCheckoutStatus `json:"setupStatus,omitempty"`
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

// ThreadDetail matches @ton618/core/protocol ThreadDetail.
type ThreadDetail struct {
	Thread          Thread              `json:"thread"`
	Turns           []TurnRecord        `json:"turns"`
	Blocks          []ChatBlock         `json:"blocks"`
	Tasks           []BackgroundTask    `json:"tasks,omitempty"`
	BtwEntries      []BtwAnswer         `json:"btwEntries,omitempty"`
	LiveActive      bool                `json:"liveActive"`
	ActiveTurnID    string              `json:"activeTurnId,omitempty"`
	LatestSeq       int64               `json:"latestSeq"`
	TotalTurns      int                 `json:"totalTurns,omitempty"`
	HasMoreTurns    bool                `json:"hasMoreTurns,omitempty"`
	OldestTurnIndex int                 `json:"oldestTurnIndex,omitempty"`
	UsageTotals     *ThreadUsageSummary `json:"usageTotals,omitempty"`
	// QueuedMessages: what members sent while another member's turn ran (workstreams, TON-228),
	// oldest first. They are sent when the turn ends.
	QueuedMessages []QueuedMessage `json:"queuedMessages,omitempty"`
}

// ThreadHistoryPage is an older window of turns and blocks returned by GET /api/threads/{id}/history.
type ThreadHistoryPage struct {
	Turns           []TurnRecord `json:"turns"`
	Blocks          []ChatBlock  `json:"blocks"`
	TotalTurns      int          `json:"totalTurns"`
	HasMoreTurns    bool         `json:"hasMoreTurns"`
	OldestTurnIndex int          `json:"oldestTurnIndex"`
}

// ProviderConfig matches @ton618/core/protocol ProviderConfig.
// Raw APIKey is never serialized to JSON.
type ProviderConfig struct {
	ID          string            `json:"id"`
	WorkspaceID string            `json:"workspaceId,omitempty"`
	OwnerUserID string            `json:"ownerUserId,omitempty"`
	Scope       string            `json:"scope,omitempty"` // "workspace" | "personal"
	Name        string            `json:"name"`
	Kind        string            `json:"kind"`
	RouteKind   ModelRouteKind    `json:"routeKind"`
	BaseURL     string            `json:"baseUrl,omitempty"`
	WireAPI     string            `json:"wireApi,omitempty"`
	HasAPIKey   bool              `json:"hasApiKey,omitempty"`
	APIKeyHint  string            `json:"apiKeyHint,omitempty"`
	APIKey      string            `json:"-"` // never serialized to clients
	Headers     map[string]string `json:"headers,omitempty"`
	Models      []string          `json:"models,omitempty"`
	Enabled     bool              `json:"enabled"`
	Discovered  bool              `json:"discovered,omitempty"`
	CreatedAt   string            `json:"createdAt"`
	UpdatedAt   string            `json:"updatedAt"`
}

// DiscoveredProvider matches @ton618/core/protocol DiscoveredProvider.
type DiscoveredProvider struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Kind         string         `json:"kind"`
	RouteKind    ModelRouteKind `json:"routeKind"`
	Source       string         `json:"source"`
	BaseURL      string         `json:"baseUrl,omitempty"`
	Available    bool           `json:"available"`
	Configured   bool           `json:"configured,omitempty"`
	AccountLabel string         `json:"accountLabel,omitempty"`
	PlanTier     string         `json:"planTier,omitempty"`
	Balance      string         `json:"balance,omitempty"`
	Models       []string       `json:"models,omitempty"`
	Details      map[string]any `json:"details,omitempty"`
}

// MCPServer matches @ton618/core/protocol MCPServer.
type MCPServer struct {
	ID          string            `json:"id"`
	WorkspaceID string            `json:"workspaceId,omitempty"`
	OwnerUserID string            `json:"ownerUserId,omitempty"`
	ProjectID   string            `json:"projectId,omitempty"`
	Name        string            `json:"name"`
	Transport   string            `json:"transport"` // "stdio" | "http" | "sse" | "streamable_http"
	Scope       string            `json:"scope"`     // "workspace" | "project" | "user" | "personal"
	Command     string            `json:"command,omitempty"`
	Args        []string          `json:"args,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	URL         string            `json:"url,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Enabled     bool              `json:"enabled"`
	Status      string            `json:"status,omitempty"`
	LastError   string            `json:"lastError,omitempty"`
	CreatedAt   string            `json:"createdAt"`
	UpdatedAt   string            `json:"updatedAt"`
}

// WorkspaceSkill is a reusable SKILL.md imported from local CLIs (~/.claude, ~/.codex, ~/.agents)
// or created manually, shared at workspace or personal scope and automatically synced to cloud machines.
type WorkspaceSkill struct {
	ID          string            `json:"id"`
	WorkspaceID string            `json:"workspaceId,omitempty"`
	OwnerUserID string            `json:"ownerUserId,omitempty"`
	Scope       string            `json:"scope"` // "workspace" | "personal"
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Source      string            `json:"source,omitempty"` // "claude-code" | "codex" | "agents" | "manual"
	Content     string            `json:"content"`
	Files       map[string]string `json:"files,omitempty"`
	Enabled     bool              `json:"enabled"`
	CreatedAt   string            `json:"createdAt"`
	UpdatedAt   string            `json:"updatedAt"`
}

// UserPreferences matches @ton618/core/protocol UserPreferences.
type UserPreferences struct {
	UserID          string              `json:"-"`
	WorkspaceID     string              `json:"-"`
	ThemeMode       string              `json:"themeMode"`  // "light" | "dark" | "system"
	ColorTheme      string              `json:"colorTheme"` // "default" | ...
	CodeFontSize    int                 `json:"codeFontSize"`
	DiffView        string              `json:"diffView"`   // "unified" | "split"
	DiffColors      string              `json:"diffColors"` // "red-green" | "blue-orange"
	BgEffect        string              `json:"bgEffect"`   // "none" | "grain"
	EnterToSend     bool                `json:"enterToSend"`
	DefaultHarness  HarnessID           `json:"defaultHarness"`
	DefaultModelKey string              `json:"defaultModelKey,omitempty"`
	DefaultRouteID  string              `json:"defaultRouteId,omitempty"`
	DefaultEffort   EffortLevel         `json:"defaultEffort"`
	DefaultFastMode bool                `json:"defaultFastMode"`
	ModelGrouping   string              `json:"modelGrouping"` // "route" | "provider"
	Favorites       []FavoriteModelSlot `json:"favorites"`
	// DismissedCards: sidebar cards the person closed ("finish-setup", "magpie-guide"; TON-196).
	DismissedCards []string `json:"dismissedCards"`
	UpdatedAt      string   `json:"updatedAt,omitempty"`
}

// Workspace matches @ton618/core/protocol Workspace.
type Workspace struct {
	ID                      string `json:"id"`
	Name                    string `json:"name"`
	Slug                    string `json:"slug"`
	Kind                    string `json:"kind,omitempty"`                    // "personal" | "team"
	DefaultThreadVisibility string `json:"defaultThreadVisibility,omitempty"` // "workspace" | "private"
	AllowPrivateThreads     bool   `json:"allowPrivateThreads"`
	CreditsFallback         string `json:"creditsFallback,omitempty"` // "ask_before_credits" | "auto_credits" | "block"
	Role                    string `json:"role,omitempty"`            // caller's role when returned per-user
	CreatedAt               string `json:"createdAt"`
	UpdatedAt               string `json:"updatedAt"`
}

// User matches @ton618/core/protocol User.
type User struct {
	ID                 string `json:"id"`
	WorkspaceID        string `json:"-"`
	DefaultWorkspaceID string `json:"defaultWorkspaceId,omitempty"`
	Name               string `json:"name"`
	Email              string `json:"email,omitempty"`
	AvatarURL          string `json:"avatarUrl,omitempty"`
	Role               string `json:"role,omitempty"`
	OnboardedAt        string `json:"onboardedAt,omitempty"`
	EmailVerifiedAt    string `json:"emailVerifiedAt,omitempty"`
	CreatedAt          string `json:"createdAt,omitempty"`
}

// GatewayRelayStatus reports the live status of the Magpie local/daemon gateway relay.
type GatewayRelayStatus struct {
	Mode              string `json:"mode"` // "relay"
	DaemonOnline      bool   `json:"daemonOnline"`
	ActiveNodeID      string `json:"activeNodeId,omitempty"`
	ActiveNodeName    string `json:"activeNodeName,omitempty"`
	MagpieReachable   bool   `json:"magpieReachable"`
	MagpieURL         string `json:"magpieUrl,omitempty"`
	RelayBaseURL      string `json:"relayBaseUrl"`
	OfficialAvailable bool   `json:"officialAvailable"`
	// OfficialConfigured: the server has an upstream for the official gateway; OfficialReason
	// says why the official models can't run when they can't.
	OfficialConfigured bool   `json:"officialConfigured"`
	OfficialReason     string `json:"officialReason,omitempty"`
	// OfficialOff: this server has no Official provider at all (TON618_OFFICIAL_ROUTES=off);
	// clients hide every Official surface instead of showing it unavailable (TON-200).
	OfficialOff bool `json:"officialOff,omitempty"`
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

// UsageDailyPoint represents a single UTC calendar day in the usage timeline / heatmap.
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
	Harness   string              `json:"harness,omitempty"`
	Totals    UsageTotals         `json:"totals"`
	ByHarness []UsageBreakdownRow `json:"byHarness"`
	ByModel   []UsageBreakdownRow `json:"byModel"`
	Daily     []UsageDailyPoint   `json:"daily"`
	Turns     []UsageTurnRow      `json:"turns"`
}

// BootstrapResponse matches @ton618/core/protocol BootstrapResponse.
type BootstrapResponse struct {
	Version       string              `json:"version,omitempty"`
	AuthMode      string              `json:"authMode"`
	User          User                `json:"user"`
	Workspace     Workspace           `json:"workspace"`
	Nodes         []NodeInfo          `json:"nodes"`
	Targets       []ExecutionTarget   `json:"targets"`
	Projects      []Project           `json:"projects"`
	Providers     []ProviderConfig    `json:"providers"`
	Models        []ModelCatalogEntry `json:"models"`
	Quotas        []QuotaStatus       `json:"quotas"`
	Preferences   UserPreferences     `json:"preferences"`
	Captains      []CaptainCard       `json:"captains"`
	Jobs          []BackgroundJob     `json:"jobs"`
	GatewayStatus *GatewayRelayStatus `json:"gatewayStatus,omitempty"`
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

// SteerReceipt matches @ton618/core/protocol SteerReceipt returned by POST /api/threads/{id}/steer.
type SteerReceipt struct {
	SteerID string `json:"steerId"`
	TurnID  string `json:"turnId"`
	Status  string `json:"status"` // "queued" | "delivered"
}

// RewindTurnResult matches @ton618/core/protocol RewindTurnResult returned by POST /api/threads/{id}/turns/{turnId}/rewind.
type RewindTurnResult struct {
	ThreadID       string   `json:"threadId"`
	TurnID         string   `json:"turnId"`
	RemovedTurnIDs []string `json:"removedTurnIds"`
	FilesRestored  bool     `json:"filesRestored"`
	UserMessage    string   `json:"userMessage"`
	// Attachments of the rewound message, ready to go back in the composer: uploaded files keep
	// their blobId (images point at /api/attachments/{blobId}, which outlives the removed turn).
	Attachments []TurnAttachment `json:"attachments,omitempty"`
	// PlanMode is set when the rewound message was sent in plan mode.
	PlanMode bool `json:"planMode,omitempty"`
	// Intent is set when the rewound message was a command (TON-176), so the composer gets the
	// command back (`/outcomes new <goal>`) rather than its plain text.
	Intent TurnIntent `json:"intent,omitempty"`
}

// BtwAnswer matches @ton618/core/protocol BtwAnswer returned by POST /api/threads/{id}/btw.
type BtwAnswer struct {
	ID         string `json:"id"`
	ThreadID   string `json:"threadId"`
	Question   string `json:"question"`
	Answer     string `json:"answer"`
	Model      string `json:"model,omitempty"`
	DurationMS *int64 `json:"durationMs,omitempty"`
	CreatedAt  string `json:"createdAt"`
}
