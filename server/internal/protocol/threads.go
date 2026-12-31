package protocol

import "strings"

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

// TurnAttachment matches @ton618/core/protocol TurnAttachment.
type TurnAttachment struct {
	ID string `json:"id"`
	// "file" | "image" | "mention" | "skill" | "clipboard", "quote" | "drive" (only where a
	// handed-over message or Drive file is, harness/shared_refs.go), or an @-mentioned entity:
	// "thread" | "issue" | "pr" | "captain" | "person" | "device" | "subagent".
	Kind string `json:"kind"`
	Name string `json:"name"`
	// Ref identifies a mentioned entity: thread/captain code (TH-12), issue code, PR URL,
	// device id, subagent task id or a person's email. For clipboard it holds only display
	// ranges in the existing message, never a second copy of the pasted text.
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
	TargetName     string `json:"targetName,omitempty"`
	OwnerName      string `json:"ownerName,omitempty"`
	OwnerAvatarURL string `json:"ownerAvatarUrl,omitempty"`
	CrewCount      int    `json:"crewCount"`
	OpenCrewCount  int    `json:"openCrewCount"`
	NeedsYou       bool   `json:"needsYou"`
	Preview        string `json:"preview,omitempty"`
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
	// TurnIntentReadWaiting: "Read now". The person takes in everything that waits for them, in a turn of its own (TON-541).
	TurnIntentReadWaiting TurnIntent = "read_waiting"
)

// NormalizeTurnIntent keeps known intents and drops anything else (a client cannot store
// arbitrary strings on a turn).
func NormalizeTurnIntent(v string) TurnIntent {
	switch TurnIntent(strings.TrimSpace(v)) {
	case TurnIntentOutcomeNew:
		return TurnIntentOutcomeNew
	case TurnIntentReadWaiting:
		return TurnIntentReadWaiting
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

// TurnReplyRef references an earlier message in the same thread that a turn or steer replies to (TON-316).
type TurnReplyRef struct {
	TurnID     string `json:"turnId"`
	MessageKey string `json:"messageKey,omitempty"`
	SenderName string `json:"senderName"`
	Preview    string `json:"preview"`
	// Chars, Images and Files are the size of the whole message, which its preview is only the start of. The server counts
	// them (TON-635).
	Chars  int `json:"chars,omitempty"`
	Images int `json:"images,omitempty"`
	Files  int `json:"files,omitempty"`
}

// TurnRetry is a turn_retrying as the turn keeps it: a model call failed, and the agent asks again at RetryAt.
type TurnRetry struct {
	Attempt      *int   `json:"attempt,omitempty"`
	MaxRetries   *int   `json:"maxRetries,omitempty"`
	ErrorStatus  *int   `json:"errorStatus,omitempty"`
	RetryAt      string `json:"retryAt,omitempty"`
	RetryAfterMS *int64 `json:"retryAfterMs,omitempty"`
	Message      string `json:"message,omitempty"`
}

// TurnRecord matches @ton618/core/protocol TurnRecord.
type TurnRecord struct {
	ID       string `json:"id"`
	ThreadID string `json:"threadId"`
	UserID   string `json:"-"`
	// CausedBy is the person who is confirmed to have caused the turn, "" = not known (turns.caused_by, TON-499). It
	// says nothing about UserID, the person the turn acts for.
	CausedBy string `json:"-"`
	// CausedVia and CausedDirectly: see Cause. They only get weaker while the turn runs (TON-528).
	CausedVia      SignIn `json:"-"`
	CausedDirectly bool   `json:"-"`
	// OnCredits: credits stood behind it when it started, so it may finish below zero (TON-621). Only written.
	OnCredits bool `json:"-"`
	TurnIndex int  `json:"turnIndex,omitempty"`
	// SenderUserID is the person who sent the turn's message (turns.user_id), shown on
	// workstream chats as their avatar and name (TON-228). Empty for system turns (crew updates,
	// wakes) and in single-user local mode. Only set on workstream threads (see
	// ThreadDetail filling); other threads keep the person out of the payload.
	SenderUserID   string           `json:"senderUserId,omitempty"`
	UserMessage    string           `json:"userMessage"`
	Attachments    []TurnAttachment `json:"attachments,omitempty"`
	Source         *MessageSource   `json:"source,omitempty"`
	Intent         TurnIntent       `json:"intent,omitempty"`
	ReplyTo        *TurnReplyRef    `json:"replyTo,omitempty"`
	Harness        HarnessID        `json:"harness"`
	ModelKey       string           `json:"modelKey"`
	RouteID        string           `json:"routeId"`
	Effort         EffortLevel      `json:"effort,omitempty"`
	FastMode       bool             `json:"fastMode,omitempty"`
	PlanMode       bool             `json:"planMode,omitempty"`
	Status         TurnStatus       `json:"status"`
	Usage          *TurnUsage       `json:"usage,omitempty"`
	Steers         []string         `json:"steers,omitempty"`
	ErrorCode      string           `json:"errorCode,omitempty"`
	ErrorMessage   string           `json:"errorMessage,omitempty"`
	StartedAt      string           `json:"startedAt"`
	CompletedAt    string           `json:"completedAt,omitempty"`
	DurationMS     *int64           `json:"durationMs,omitempty"`
	WaitingOnTasks int              `json:"waitingOnTasks,omitempty"`
	// Reconnecting (live only): the turn waits for its device to reconnect (turn_waiting).
	Reconnecting bool `json:"reconnecting,omitempty"`
	// Retrying (live only): the agent waits before it asks the model again (turn_retrying).
	Retrying                  *TurnRetry `json:"retrying,omitempty"`
	HarnessUserMessageID      string     `json:"-"`
	HarnessAssistantMessageID string     `json:"-"`
	// HarnessSessionID is the agent's session that holds the turn, "" = not known.
	HarnessSessionID string `json:"-"`
	// Delivery says whether the agent has the turn's message.
	Delivery MessageDelivery `json:"delivery,omitempty"`
	// BlocksThroughSeq is the last event the turn's stored blocks contain, set only by reads that
	// list turns. -1: the turn ended and its blocks are complete. nil: an older server ran it (TON-357).
	BlocksThroughSeq *int64 `json:"-"`

	// Replaces is the failed turn that this one runs again: it is removed in the transaction that stores this one, and
	// only while it is the thread's last (db.ErrNotLastTurn). What was added to it goes over to this one. ReplacesWork: a
	// person asked for it, so what the agent did in it goes too. Never stored.
	Replaces     string `json:"-"`
	ReplacesWork bool   `json:"-"`

	// SandboxRequestID: the cloud sandbox request id (req_…) of a cloud turn, kept on the turn
	// so a failed start shows it after a reload (TON-203). Cloud error codes:
	// sandbox_start_failed | out_of_credits | limit_reached | cloud_unavailable.
	SandboxRequestID string `json:"sandboxRequestId,omitempty"`
	// SetupStatus: the Setup environment block this cloud turn ran (TON-209), kept on the turn
	// so every turn shows its own steps after a reload (the thread keeps only the newest).
	SetupStatus *ThreadCheckoutStatus `json:"setupStatus,omitempty"`
}

const (
	ReactionActorUser = "user"
	ReactionActorBot  = "bot"
)

// TurnReaction is a persisted emoji reaction on one message bubble of a turn (TON-232, TON-242, TON-317).
type TurnReaction struct {
	TurnID     string `json:"turnId"`
	ThreadID   string `json:"threadId"`
	MessageKey string `json:"messageKey"`
	ActorKind  string `json:"actorKind,omitempty"`
	UserID     string `json:"userId,omitempty"`
	BotID      string `json:"botId,omitempty"`
	UserName   string `json:"userName,omitempty"`
	Emoji      string `json:"emoji"`
	CreatedAt  string `json:"createdAt"`
	UpdatedAt  string `json:"updatedAt"`
}

// ThreadDetail matches @ton618/core/protocol ThreadDetail.
type ThreadDetail struct {
	Thread          Thread              `json:"thread"`
	Turns           []TurnRecord        `json:"turns"`
	Blocks          []ChatBlock         `json:"blocks"`
	Tasks           []BackgroundTask    `json:"tasks,omitempty"`
	BtwEntries      []BtwAnswer         `json:"btwEntries,omitempty"`
	Reactions       []TurnReaction      `json:"reactions,omitempty"`
	LiveActive      bool                `json:"liveActive"`
	ActiveTurnID    string              `json:"activeTurnId,omitempty"`
	LatestSeq       int64               `json:"latestSeq"`
	TotalTurns      int                 `json:"totalTurns,omitempty"`
	HasMoreTurns    bool                `json:"hasMoreTurns,omitempty"`
	OldestTurnIndex int                 `json:"oldestTurnIndex,omitempty"`
	UsageTotals     *ThreadUsageSummary `json:"usageTotals,omitempty"`
	// OpenBlocks: what still waits or runs in turns older than those above. It and the totals only with includeOpen.
	OpenBlocks  []ChatBlock `json:"openBlocks,omitempty"`
	TotalBlocks int         `json:"totalBlocks,omitempty"`
	TotalTasks  int         `json:"totalTasks,omitempty"`
	// QueuedMessages: what members sent while another member's turn ran (workstreams, TON-228),
	// oldest first. They are sent when the turn ends.
	QueuedMessages []QueuedMessage `json:"queuedMessages,omitempty"`
	// WaitsForOwner: only in the answer to the captain's owner.
	WaitsForOwner []WaitsForOwner `json:"waitsForOwner,omitempty"`
	// OnlyViewer: the caller created this thread and nobody else can see it now (threadOnlyViewer).
	OnlyViewer bool `json:"onlyViewer,omitempty"`
}

// ThreadHistoryPage is an older window of turns and blocks returned by GET /api/threads/{id}/history.
type ThreadHistoryPage struct {
	Turns           []TurnRecord   `json:"turns"`
	Blocks          []ChatBlock    `json:"blocks"`
	Reactions       []TurnReaction `json:"reactions,omitempty"`
	TotalTurns      int            `json:"totalTurns"`
	HasMoreTurns    bool           `json:"hasMoreTurns"`
	OldestTurnIndex int            `json:"oldestTurnIndex"`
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
	// ReplyTo is set when the rewound message replied to an earlier surviving turn (TON-316).
	ReplyTo *TurnReplyRef `json:"replyTo,omitempty"`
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
