package turn

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
)

var (
	// ErrTurnAlreadyActive is returned when a second turn is started while one is already running on the thread.
	ErrTurnAlreadyActive = errors.New("a turn is already active on this thread")
	// ErrNoActiveTurn is returned when cancelling or steering a thread that has no active turn.
	ErrNoActiveTurn = errors.New("no active turn on this thread")
	// ErrTurnOwnerOnly: the thread's live turn acts as another user (their models, keys and
	// turn token), so only that user can add to it. It wraps ErrTurnAlreadyActive: callers
	// that retry or queue until the thread is idle keep working.
	ErrTurnOwnerOnly = fmt.Errorf("%w: it runs as another member, so your message will send when it ends", ErrTurnAlreadyActive)
	// ErrThreadRetiring: the thread (or its parent thread) is retiring its sandbox Drive mirror
	// during a captain-binding or visibility transition (YM-253-1). Wraps ErrTurnAlreadyActive.
	ErrThreadRetiring = fmt.Errorf("%w: thread is retiring its Drive mirror", ErrTurnAlreadyActive)
	// ErrWorkstreamCloudOnly is retained for legacy callers that still reject an old Cloud-only
	// workstream path. New workstreams may run on a selected device.
	ErrWorkstreamCloudOnly = errors.New(protocol.WorkstreamCloudOnlyMessage)
	// ErrTurnNotFound is returned when a target turn does not exist on the given thread.
	ErrTurnNotFound = errors.New("turn not found")
	// ErrSideThreadHarnessLocked: a side thread (TON-163) runs its parent's harness only.
	ErrSideThreadHarnessLocked = errors.New("a side thread uses its parent thread's agent")
	// ErrParentThreadUnavailable: a side thread's parent thread is missing, deleted, or invalid (TON-217).
	ErrParentThreadUnavailable = errors.New("parent thread is no longer available")
	// ErrMessageRequired / ErrInvalidInput: a turn can never start as sent (no text and no
	// attachments; an invalid attachment).
	ErrMessageRequired = errors.New("message is required")
	ErrInvalidInput    = errors.New("invalid turn input")
	// ErrTaskNotFound is returned when a requested background task does not exist on the thread.
	ErrTaskNotFound = errors.New("task not found")
)

// ServerRestartedCode marks a turn the server ended (a restart, a crash, a drain that hit its
// cap) rather than the user. The UI shows "Interrupted by a server update" with Retry, and the
// next message resumes the same native harness session (TON-145).
const (
	ServerRestartedCode    = "server_restarted"
	ServerRestartedMessage = "Interrupted by a server update. Send a message or Retry to continue."
)

// Store captures the persistence methods required by Coordinator, Normalizer, and Plan Mode (satisfied by *db.DB).
type Store interface {
	GetThread(ctx context.Context, id string) (protocol.Thread, error)
	UpdateThread(ctx context.Context, t protocol.Thread) (protocol.Thread, error)
	UpdateThreadSessionID(ctx context.Context, threadID, sessionID string, clearResumeAt bool) error
	UpdateThreadTitleAuto(ctx context.Context, threadID, title string) (protocol.Thread, bool, error)
	UpdateThreadStatus(ctx context.Context, threadID string, status protocol.ThreadStatus) error
	// StartThreadTurn creates a turn, takes the queued messages it is made of out of the queue and marks
	// its thread as running with settings (nil = unchanged), all or nothing.
	StartThreadTurn(ctx context.Context, turn protocol.TurnRecord, queuedIDs []string, settings *protocol.Thread) (protocol.TurnRecord, error)
	GetTurn(ctx context.Context, id string) (protocol.TurnRecord, error)
	ListTurns(ctx context.Context, threadID string) ([]protocol.TurnRecord, error)
	DeleteTurnsFrom(ctx context.Context, threadID string, fromTurnIndex int) error
	RewindTurnsFrom(ctx context.Context, threadID string, fromTurnIndex int, nextSessionID, nextResumeAt *string) ([]string, error)
	UpdateTurnStatus(ctx context.Context, turnID string, status protocol.TurnStatus, errCode, errMsg string, durationMS *int64) (protocol.TurnRecord, error)
	UpdateTurnHarnessIDs(ctx context.Context, turnID, userMsgID, assistantMsgID string) error
	AppendEvent(ctx context.Context, threadID, turnID, eventType string, payload any) (protocol.ThreadEventRecord, error)
	ListEventsAfterSeq(ctx context.Context, threadID string, afterSeq int64, limit int) ([]protocol.ThreadEventRecord, error)
	UpsertBlock(ctx context.Context, b protocol.ChatBlock) (protocol.ChatBlock, error)
	StoreTurnBlocks(ctx context.Context, turnID string, blocks []protocol.ChatBlock, throughSeq int64, ended bool) error
	StoreUnstoredEvents(ctx context.Context, turnID string) error
	ListBlocks(ctx context.Context, threadID string) ([]protocol.ChatBlock, error)
	InsertTurnUsage(ctx context.Context, u protocol.TurnUsage) (protocol.TurnUsage, error)
	UpsertQuota(ctx context.Context, q protocol.QuotaStatus) (protocol.QuotaStatus, error)
	GetTarget(ctx context.Context, id string) (protocol.ExecutionTarget, error)
	GetProject(ctx context.Context, id string) (protocol.Project, error)
	ListMCPServers(ctx context.Context, workspaceID, projectID string) ([]protocol.MCPServer, error)
	ListProviderConfigs(ctx context.Context, workspaceID string) ([]protocol.ProviderConfig, error)
}

// BtwStore is an optional extension implemented by *db.DB for persisting /btw answers.
type BtwStore interface {
	CreateBtwEntry(ctx context.Context, entry protocol.BtwAnswer) (protocol.BtwAnswer, error)
}

// UsageBaselineStore is an optional Store extension (implemented by *db.DB) that keeps the
// harness session's cumulative usage after each turn, so the next turn records only its own
// usage when the harness reports running session totals.
type UsageBaselineStore interface {
	GetUsageBaseline(ctx context.Context, threadID string) (harness string, snapshot *protocol.UsageSnapshot, err error)
	PutUsageBaseline(ctx context.Context, threadID, harness, sessionID string, snapshot protocol.UsageSnapshot) error
}

// IssueStore is an optional Store extension (implemented by *db.DB) for loading issues linked to a thread.
type IssueStore interface {
	ListIssuesForThread(ctx context.Context, workspaceID, threadID string) ([]protocol.Issue, error)
}

// FlowStepStore is the optional store capability behind the crew flow brief: the active flow
// steps a crew thread is linked to (satisfied by *db.DB).
type FlowStepStore interface {
	ListFlowStepsForThread(ctx context.Context, threadID string) ([]db.FlowStepRef, error)
}

// Broadcaster pushes live thread events and workspace updates to realtime WS clients (satisfied by *realtime.Hub).
type Broadcaster interface {
	BroadcastThreadEvent(rec protocol.ThreadEventRecord)
	BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent)
}

// NodeResolver locates a live NodeRuntime for an execution target (satisfied by *node.NodeHub).
type NodeResolver interface {
	GetNode(id string) (node.NodeRuntime, bool)
	DefaultNode() (node.NodeRuntime, bool)
}

// RouteInfo carries resolved model routing details from the provider aggregator / config store.
type RouteInfo struct {
	RouteKind protocol.ModelRouteKind
	Meta      harness.RouteMeta
	// ForeignPersonal: the route is another user's personal provider, withheld from the
	// caller (no credentials in Meta). Turns on it fail with PersonalRouteNotYours.
	ForeignPersonal bool
	// MagpieNodeID is the computer Meta.BaseURL's Magpie runs on (TON-378; "" = unknown). The
	// address is loopback there, so it is no use to a turn on another computer.
	MagpieNodeID string
}

// RouteResolver resolves model route metadata (e.g. Magpie gateway URL or BYOK API baseURL/key).
type RouteResolver func(ctx context.Context, workspaceID, routeID, modelKey string) RouteInfo

// FleetSnapshotProvider returns a live FleetSummary snapshot for Captain supervision injection,
// built for viewerUserID: the person the turn acts for. It never lists other people's private
// threads, and with an empty viewer no private threads at all (TON-134).
type FleetSnapshotProvider func(ctx context.Context, workspaceID, viewerUserID string) (*protocol.FleetSummary, error)

// OpenIssuesProvider returns open issues relevant to a bot or its project for preamble injection.
type OpenIssuesProvider func(ctx context.Context, workspaceID, projectID, captainID string) ([]protocol.Issue, error)

// OutcomesProvider returns a captain's open (or proposed) outcomes with live numbers (TON-169).
type OutcomesProvider func(ctx context.Context, captainID string) ([]protocol.Outcome, error)

// ActiveFlowsProvider returns a captain's active flows (and exact total count when capped) for
// preamble injection (TON-218).
type ActiveFlowsProvider func(ctx context.Context, workspaceID, captainID string) ([]protocol.Flow, int, error)

// RelatedThreadsProvider returns up to limit threads related to a thread (its captain, fellow
// crew, threads on the same/parent/child issues and branch), running first, for the crew turn
// brief.
type RelatedThreadsProvider func(ctx context.Context, thread protocol.Thread, limit int) ([]protocol.RelatedThread, error)

// GatewayRelayURLResolver resolves a server gateway relay URL when running Magpie on remote SSH/Docker targets.
type GatewayRelayURLResolver func(ctx context.Context, targetKind protocol.TargetKind) string

// MagpieLocator reports how a turn of userID on their device nodeID reaches Magpie (TON-378):
// localURL when one answers on that device, viaServer when only another device of userID has one
// (the server gateway relays to it). Neither: no Magpie for this turn.
type MagpieLocator func(ctx context.Context, workspaceID, userID, nodeID string) (localURL string, viaServer bool)

// PeerProxy forwards turn inspection and control calls for threads that are still draining
// in an older hot-reloaded server process so restarts never interrupt active turns.
type PeerProxy interface {
	ActiveTurnID(threadID string) string
	// DrainingTurnCount is how many live turns older server generations still run.
	DrainingTurnCount() int
	SteerTurn(ctx context.Context, threadID, text string, attachments []protocol.TurnAttachment) (protocol.SteerReceipt, error)
	CancelSteer(ctx context.Context, threadID, steerID string) error
	CancelTurn(ctx context.Context, threadID string) error
	DecideApproval(ctx context.Context, threadID, approvalID string, decision protocol.ApprovalDecision) error
	AnswerQuestion(ctx context.Context, threadID, questionID string, answers protocol.QuestionAnswers, skipped bool) error
	StopTask(ctx context.Context, threadID, taskID string) error
	AskBtw(ctx context.Context, threadID, question string, attachments []protocol.TurnAttachment) (protocol.BtwAnswer, error)
	GetContextUsage(ctx context.Context, threadID string) (*protocol.ThreadContextUsage, error)
}

// FullStopPeer is optionally implemented by a PeerProxy that can also end background work (Coordinator.StopAll).
type FullStopPeer interface {
	StopAll(ctx context.Context, threadID string) error
}

// StartTurnInput holds user-supplied parameters for launching a turn on an existing thread.
type StartTurnInput struct {
	Message             string
	Attachments         []protocol.TurnAttachment
	AttachmentsProvided bool
	Harness             protocol.HarnessID
	ModelKey            string
	RouteID             string
	Effort              protocol.EffortLevel
	FastMode            *bool
	PlanMode            *bool
	PermissionMode      string
	UserID              string
	// CausedBy is the person who is confirmed to have caused this, "" = not known. Whoever knows it says so: it is
	// never taken from UserID (TurnRecord.CausedBy, TON-499).
	CausedBy string
	// CausedVia and CausedDirectly say how: protocol.Cause (TON-528). Set all three with CausedAs.
	CausedVia      protocol.SignIn
	CausedDirectly bool
	PromptPrefix   string
	// AutoWake marks turns triggered automatically by crew completion/gate notifications so
	// they do not reset the per-bot consecutive auto-wake cap.
	AutoWake bool
	// CountsAsWake: when it has to wait in the queue, the turn that it becomes counts toward that cap.
	CountsAsWake bool
	// Source records who sent Message when it was not the owner (another thread, a crew
	// update, an issue comment or a connector). It is stored on the turn / steer block so the
	// UI shows the real sender instead of the owner's bubble. Nil = the owner.
	Source *protocol.MessageSource
	// Intent marks a message a person sent as a command (TON-176: "outcome_new"). Stored on the
	// turn or steer block; the harness only ever sees Message.
	Intent protocol.TurnIntent
	// ReplyTo references an earlier message in the same thread that this message replies to
	// (TON-316). Persisted on the turn/steer/queue and injected into the harness prompt only.
	ReplyTo *protocol.TurnReplyRef
	// replaces is the failed turn that this one runs again (RetryLastTurn), dropWork: with all that its agent did.
	replaces *protocol.TurnRecord
	dropWork bool
	// sameAgain (EditTurn): it is the turn's own message, sent again.
	sameAgain bool
}

// UserTurnTokenIssuer is optionally implemented by auth.Service to bind the owning user ID
// onto turn tokens for owner-only routes (personal local Magpie, personal BYOK keys).
type UserTurnTokenIssuer interface {
	IssueTurnTokenForUser(ctx context.Context, workspaceID, userID, threadID, turnID, routeID, routeKind string, ttl time.Duration) (string, error)
}

// UserRouteResolver is optionally wired when routes can be scoped to the owning user.
type UserRouteResolver func(ctx context.Context, workspaceID, userID, routeID, modelKey string) RouteInfo

// SkillsStore is optionally satisfied by *db.DB to sync shared/personal SKILL.md files to cloud machines.
type SkillsStore interface {
	ListWorkspaceSkillsForUser(ctx context.Context, workspaceID, userID string) ([]protocol.WorkspaceSkill, error)
}

// UserMCPStore is optionally satisfied by *db.DB to list workspace + owner personal MCP servers.
type UserMCPStore interface {
	ListMCPServersForUser(ctx context.Context, workspaceID, userID, projectID string) ([]protocol.MCPServer, error)
}

// TurnTokenIssuer mints a turn-scoped gateway token (auth.Authenticator.IssueTurnToken) so a
// harness on a cloud machine calls the server gateway without holding provider keys.
type TurnTokenIssuer interface {
	IssueTurnToken(ctx context.Context, workspaceID, threadID, turnID, routeID, routeKind string, ttl time.Duration) (string, error)
	RevokeTurnToken(ctx context.Context, token string)
}

// TurnTracer records a turn's trace (telemetry). StartTurn returns a finish func called with
// the terminal status ("completed"|"failed"|"cancelled") and an optional error message.
type TurnTracer interface {
	StartTurn(thread protocol.Thread, turnID string) (traceID string, span func(name string, start time.Time, err error, attrs map[string]any), finish func(status, errMsg string))
}

// SubscriptionCredentials resolves a user's Codex device-code sign-in.
type SubscriptionCredentials interface {
	CredentialFor(ctx context.Context, userID string, harness protocol.HarnessID, routeID string) (*subscriptions.Credential, error)
}
