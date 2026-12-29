package protocol

import "encoding/json"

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
	// ToolKindRuntimeCLI: why the agent has no current `ton` on this computer (TON-370).
	ToolKindRuntimeCLI ToolKind = "runtime_cli"
	ToolKindImageView  ToolKind = "image_view"
	ToolKindSchedule   ToolKind = "schedule"
	// ToolKindActionCard: a decision card ton618 adds to a captain's turn (outcome Track goal,
	// budget approval, completion; automation approval). Its state lives server-side; the card
	// fetches it and its buttons call the API (TON-169).
	ToolKindActionCard ToolKind = "action_card"
	// ToolKindCrewReply: the record of what a captain told one of its crew threads (TON-349);
	// hidden from steps, read by the captain chat's crew update line.
	ToolKindCrewReply ToolKind = "crew_reply"
	// ToolKindForOwner: the captain marked its turn as one for its owner (TON-357); hidden from steps.
	ToolKindForOwner ToolKind = "for_owner"
	ToolKindOther    ToolKind = "other"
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
	Input       map[string]any  `json:"input,omitzero"` // {} is sent, only nil is left out
	Output      any             `json:"output,omitempty"`
	OutputBytes int             `json:"outputBytes,omitempty"` // Output is only the beginning of this many bytes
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
	// ReplyTo: earlier message in the same thread this steer replies to (TON-316).
	ReplyTo *TurnReplyRef `json:"replyTo,omitempty"`
	// FromPerson (steer): a person typed it; blocks without it and without Source predate it.
	FromPerson bool `json:"fromPerson,omitempty"`

	// task (subagent / background shell / monitor)
	Task *BackgroundTask `json:"task,omitempty"`

	// error
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	// ErrorKind is what stopped the turn (turnerror.Kind), ResetsAt when its limit ends.
	ErrorKind string `json:"errorKind,omitempty"`
	ResetsAt  string `json:"resetsAt,omitempty"`
	// RaisedBy can add the credits or raise the cap that stopped it.
	RaisedBy []PauseRaiser `json:"raisedBy,omitempty"`
}
