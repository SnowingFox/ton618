package protocol

import "encoding/json"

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
	// ReplyTo (turn_started / turn_steered): earlier message in the same thread this message replies to (TON-316).
	ReplyTo *TurnReplyRef `json:"replyTo,omitempty"`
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
	// FromPerson (turn_steered): a person typed this steer (no Source). The transcript draws a
	// steer as a person's message only when this is set or Source names a person (TON-332).
	FromPerson bool `json:"fromPerson,omitempty"`

	// thread_rewound
	RemovedTurnIDs []string `json:"removedTurnIds,omitempty"`
	FilesRestored  *bool    `json:"filesRestored,omitempty"`

	// approval_*
	ApprovalID string           `json:"approvalId,omitempty"`
	Reason     string           `json:"reason,omitempty"`
	// Unread: the turn ended before its agent read the message (turn_cancelled, TON-635).
	Unread bool `json:"unread,omitempty"`
	// ReadTurnIDs are earlier turns whose messages this turn's agent has read with its own (turn_completed, turn_failed,
	// turn_cancelled).
	ReadTurnIDs []string `json:"readTurnIds,omitempty"`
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

	// turn_waiting (TON-374): the turn's device lost its connection and the turn waits for
	// it (true), or it is back (false).
	Reconnecting *bool `json:"reconnecting,omitempty"`

	// turn_waiting (TON-459): false = the model answers again, so the wait of an earlier turn_retrying is over.
	Retrying *bool `json:"retrying,omitempty"`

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
	// turn_failed: what stopped it (turnerror.Kind), and when its limit ends.
	ErrorKind string        `json:"errorKind,omitempty"`
	ResetsAt  string        `json:"resetsAt,omitempty"`
	RaisedBy  []PauseRaiser `json:"raisedBy,omitempty"` // credits and caps: who can help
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
