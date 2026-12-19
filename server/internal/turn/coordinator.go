package turn

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/bothome"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/subscriptions"
	"github.com/SnowingFox/ton618/server/internal/target"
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
	// ErrWorkstreamCloudOnly: a workstream (or its crew) points at a device; workstreams run
	// only on Cloud machines (TON-228).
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

// Store captures the persistence methods required by Coordinator, Normalizer, and Plan Mode (satisfied by *db.DB).
type Store interface {
	GetThread(ctx context.Context, id string) (protocol.Thread, error)
	UpdateThread(ctx context.Context, t protocol.Thread) (protocol.Thread, error)
	UpdateThreadSessionID(ctx context.Context, threadID, sessionID string, clearResumeAt bool) error
	UpdateThreadTitleAuto(ctx context.Context, threadID, title string) (protocol.Thread, bool, error)
	UpdateThreadStatus(ctx context.Context, threadID string, status protocol.ThreadStatus) error
	CreateTurn(ctx context.Context, turn protocol.TurnRecord) (protocol.TurnRecord, error)
	GetTurn(ctx context.Context, id string) (protocol.TurnRecord, error)
	ListTurns(ctx context.Context, threadID string) ([]protocol.TurnRecord, error)
	DeleteTurnsFrom(ctx context.Context, threadID string, fromTurnIndex int) error
	RewindTurnsFrom(ctx context.Context, threadID string, fromTurnIndex int, nextSessionID, nextResumeAt *string) ([]string, error)
	UpdateTurnStatus(ctx context.Context, turnID string, status protocol.TurnStatus, errCode, errMsg string, durationMS *int64) (protocol.TurnRecord, error)
	UpdateTurnHarnessIDs(ctx context.Context, turnID, userMsgID, assistantMsgID string) error
	AppendEvent(ctx context.Context, threadID, turnID, eventType string, payload any) (protocol.ThreadEventRecord, error)
	ListEventsAfterSeq(ctx context.Context, threadID string, afterSeq int64, limit int) ([]protocol.ThreadEventRecord, error)
	UpsertBlock(ctx context.Context, b protocol.ChatBlock) (protocol.ChatBlock, error)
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
	PromptPrefix        string
	// AutoWake marks turns triggered automatically by crew completion/gate notifications so
	// they do not reset the per-bot consecutive auto-wake cap.
	AutoWake bool
	// Source records who sent Message when it was not the owner (another thread, a crew
	// update, an issue comment or a connector). It is stored on the turn / steer block so the
	// UI shows the real sender instead of the owner's bubble. Nil = the owner.
	Source *protocol.MessageSource
	// Intent marks a message a person sent as a command (TON-176: "outcome_new"). Stored on the
	// turn or steer block; the harness only ever sees Message.
	Intent protocol.TurnIntent
}

type managedTurn struct {
	turnID     string
	threadID   string
	active     harness.ActiveTurn
	execTarget target.ExecutionTarget
	cancelCtx  context.CancelFunc
	normalizer *Normalizer
	startedAt  time.Time
	done       chan struct{}
	// shutdown is set when the server (not the user) is ending the turn, so still-running
	// subagents are recorded as interrupted/resumable instead of stopped, and the turn ends as
	// cancelled with code server_restarted ("Interrupted by a server update", TON-145).
	shutdown atomic.Bool
	// runNode is the node (paired device, machine) the turn's processes run on, "" for the
	// embedded node: a draining server generation keeps that node's socket (TON-145).
	runNode string
	// planDecided is set when the user decided this turn's plan while the turn was still live
	// (parked on background subagents, a pending steer or the idle grace). DecidePlan stops the
	// harness and finishTurn records the turn as completed (stop reason "plan_decided"), not
	// cancelled: the plan was its result and the next turn takes over.
	planDecided atomic.Bool
	// carried: the turn's prompt already carries the prior conversation (TON-141), so a
	// stale-session retry doesn't add it twice.
	carried atomic.Bool
	// planMode: the turn runs in plan mode (read-only). Only such a turn is ended early when its
	// plan is decided; a normal-mode turn that proposed a plan is still doing work.
	planMode bool
	// heldPlanID: a plan this turn proposed and is holding for review (the agent entered plan
	// mode on its own, then stopped at ExitPlanMode). Deciding that plan may end the turn too.
	heldPlanID atomic.Value
	// launched is closed once the async launch has either started the harness (active set)
	// or given up; steers that arrive during launch wait on it.
	launched     chan struct{}
	launchedOnce sync.Once
	// res holds the machine lease, gateway token and trace for the turn (nil for none).
	res *turnResources
	// gatewayErr stores structured admission errors captured from the model gateway mid-turn
	// (e.g. 402 out_of_credits) so opaque CLI stderr still surfaces a friendly FundingNotice.
	gwErrMu           sync.Mutex
	gwErrCode         string
	gwErrMessage      string
	isCloudMachine    bool
	usedPlatformRelay bool
	// beforeRelease runs when the turn ends, before its resources are released (a cloud
	// turn pushes its branch while it still holds the sandbox).
	beforeRelease func()
	// targetName is the computer the turn runs on; webSignIn is set when the turn carries the
	// owner's web-signed-in subscription (not the computer's CLI login). Both shape route errors.
	targetName string
	webSignIn  bool
	// nodeID is the device node the turn runs on ("" for cloud machines and the embedded node's
	// default); a failure while that node is gone reads "device went offline" (TON-144).
	nodeID string
	// actingUser is the user the turn acts as (TurnActingUser): its route, turn token and MCP
	// servers are that user's. Set when the slot is reserved and never changed.
	actingUser string
	// steerSources maps a steer id to who sent it, so the turn_steered event the harness emits
	// when it consumes the steer carries the same source as the request.
	steerMu          sync.Mutex
	steerSources     map[string]*protocol.MessageSource
	steerSourceOrder []*protocol.MessageSource
	// steerIntents maps a steer id to the command it was sent as (TON-176), like steerSources.
	steerIntents map[string]protocol.TurnIntent
	// Messages sent while the turn prepares its project checkout (cloning, fetching, creating
	// the worktree): queued here and folded into the prompt once the repository is ready.
	pendMu   sync.Mutex
	pendOpen bool
	pending  []pendingSend
}

func (m *managedTurn) rememberSteerSource(steerID string, src *protocol.MessageSource) {
	if m == nil || src == nil || strings.TrimSpace(steerID) == "" {
		return
	}
	m.steerMu.Lock()
	if m.steerSources == nil {
		m.steerSources = make(map[string]*protocol.MessageSource)
	}
	m.steerSources[steerID] = src
	seen := false
	for _, existing := range m.steerSourceOrder {
		if existing == src {
			seen = true
			break
		}
	}
	if !seen {
		m.steerSourceOrder = append(m.steerSourceOrder, src)
	}
	m.steerMu.Unlock()
}

// forgetSteerSource removes a recorded steer source when steering failed before the harness
// accepted the steer (so a closing turn never claims a message that fell through to a new turn).
func (m *managedTurn) forgetSteerSource(steerID string, src *protocol.MessageSource) {
	if m == nil {
		return
	}
	m.steerMu.Lock()
	delete(m.steerSources, steerID)
	delete(m.steerIntents, steerID)
	if src != nil {
		for i, existing := range m.steerSourceOrder {
			if existing == src {
				m.steerSourceOrder = append(m.steerSourceOrder[:i], m.steerSourceOrder[i+1:]...)
				break
			}
		}
	}
	m.steerMu.Unlock()
}

// allSteerSources returns every steer source recorded on this turn in arrival order.
func (m *managedTurn) allSteerSources() []*protocol.MessageSource {
	if m == nil {
		return nil
	}
	m.steerMu.Lock()
	defer m.steerMu.Unlock()
	if len(m.steerSourceOrder) == 0 {
		return nil
	}
	out := make([]*protocol.MessageSource, len(m.steerSourceOrder))
	copy(out, m.steerSourceOrder)
	return out
}

func (m *managedTurn) rememberSteerIntent(steerID string, intent protocol.TurnIntent) {
	if m == nil || intent == "" || strings.TrimSpace(steerID) == "" {
		return
	}
	m.steerMu.Lock()
	if m.steerIntents == nil {
		m.steerIntents = make(map[string]protocol.TurnIntent)
	}
	m.steerIntents[steerID] = intent
	m.steerMu.Unlock()
}

// steerIntent is the intent recorded for steerID or, failing that, for a merged steer.
func (m *managedTurn) steerIntent(steerID string, merged []string) protocol.TurnIntent {
	if m == nil {
		return ""
	}
	m.steerMu.Lock()
	defer m.steerMu.Unlock()
	if v := m.steerIntents[strings.TrimSpace(steerID)]; v != "" {
		return v
	}
	for _, id := range merged {
		if v := m.steerIntents[strings.TrimSpace(id)]; v != "" {
			return v
		}
	}
	return ""
}

// steerSource returns the source recorded for steerID, falling back to the first merged steer
// that has one (Claude Code merges steers queued between tool calls into one message).
func (m *managedTurn) steerSource(steerID string, merged []string) *protocol.MessageSource {
	if m == nil {
		return nil
	}
	m.steerMu.Lock()
	defer m.steerMu.Unlock()
	if src := m.steerSources[strings.TrimSpace(steerID)]; src != nil {
		return src
	}
	for _, id := range merged {
		if src := m.steerSources[strings.TrimSpace(id)]; src != nil {
			return src
		}
	}
	return nil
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

func (m *managedTurn) markLaunched() {
	if m.launched == nil {
		return
	}
	m.launchedOnce.Do(func() { close(m.launched) })
}

// Coordinator manages active turns across threads, enforcing one concurrent turn per thread,
// routing interactive approvals/questions, orchestrating Plan Mode, and snapshotting git diffs.
type Coordinator struct {
	// titling holds the threads with a title generation in flight (one at a time per thread).
	titling       sync.Map
	store         Store
	nodes         NodeResolver
	registry      *harness.Registry
	broadcaster   Broadcaster
	routeResolver RouteResolver
	interactions  *InteractionBroker

	cfgMu               sync.RWMutex
	strictNodeTenancy   bool // SetStrictNodeTenancy (jwt mode)
	serverAPIURL        string
	machineURL          string // SetMachineServerURL: the machine listener as machines reach it
	fleetProvider       FleetSnapshotProvider
	openIssuesProvider  OpenIssuesProvider
	outcomesProvider    OutcomesProvider
	activeFlowsProvider ActiveFlowsProvider
	workstreamPeople    WorkstreamPeopleProvider
	relatedProvider     RelatedThreadsProvider
	relayResolver       GatewayRelayURLResolver
	onTurnStarted       func(threadID, turnID string)
	onTurnFinished      func(threadID string)
	onTurnCompleted     func(thread protocol.Thread, turn protocol.TurnRecord, status protocol.TurnStatus, finalText string, steerSources []*protocol.MessageSource)
	onLaunchFailed      func(thread protocol.Thread, turn protocol.TurnRecord, code string, err error)
	onMessagesDropped   func(thread protocol.Thread, sources []*protocol.MessageSource, notifyFailure bool, reason string)
	peers               PeerProxy
	tonProbe            tonCLIProbe
	cliBundle           cliBundleSource  // `ton` CLI synced to cloud machines (SetCLIBundlePath)
	cliSync             cliSyncer        // per machine: which CLI bundle is installed
	checkouts           projectCheckouts // per foreign target: where a project's repo is checked out
	cloneTokens         CloneTokenSource // GitHub App tokens for device/machine clones (optional)
	botFiles            botFileTracker
	crewWaker           *crewWakeCoalescer
	crewWakeForward     func(botID, message string, source *protocol.MessageSource)
	titleGenFn          func(ctx context.Context, thread protocol.Thread, execTarget target.ExecutionTarget, req harness.TurnRequest, userMessage string) (string, error)
	machineGate         machines.Gate
	cloud               *sandbox.Service  // SetCloud: cloud sandboxes (nil = Cloud off)
	cloudRepoInfo       CloudRepoInfoFunc // SetCloud: a project's repo for snapshot decisions
	turnTokens          TurnTokenIssuer
	subscriptionCreds   SubscriptionCredentials
	turnTracer          TurnTracer
	userRouteFn         UserRouteResolver
	routeAvailability   RouteAvailability
	senderDeviceCheck   SenderDeviceCheck // SetSenderDeviceCheck (TON-120)
	skillsStore         SkillsStore
	blobs               blobstore.Store
	driveSync           DriveSyncer       // SetDriveSyncer: Captain Drive bidirectional sandbox sync (TON-222)
	contextSummarizer   ContextSummarizer // SetContextSummarizer (tests); nil = the thread's harness

	mu     sync.RWMutex
	active map[string]*managedTurn

	// warmUsers: per thread, the user its last turn acted as (evictWarmForOtherUser).
	warmMu    sync.Mutex
	warmUsers map[string]string

	// planDecideLocks serializes plan decisions per thread (threadID -> *sync.Mutex), so a
	// double click on Build sees the first decision instead of racing it.
	planDecideLocks sync.Map

	// cloudSetupLocks serializes cold-start / initial checkout setup per owner thread ID so main
	// and side threads starting at the same moment share one sandbox without racing (TON-217).
	cloudSetupMu    sync.Mutex
	cloudSetupLocks map[string]*cloudSetupLock
}

// SetUserRouteResolver wires a user-aware model route resolver (personal BYOK / Magpie).
func (c *Coordinator) SetUserRouteResolver(fn UserRouteResolver) {
	c.cfgMu.Lock()
	c.userRouteFn = fn
	c.cfgMu.Unlock()
}

// SetSkillsStore wires workspace/personal skills storage for automatic cloud machine syncing.
func (c *Coordinator) SetSkillsStore(st SkillsStore) {
	c.cfgMu.Lock()
	c.skillsStore = st
	c.cfgMu.Unlock()
}

// RecordGatewayError attaches a structured model-gateway refusal (such as 402 out_of_credits)
// onto the active turn so finishTurn emits the exact errorCode even when the CLI wraps it in stderr.
func (c *Coordinator) RecordGatewayError(threadID, turnID, code, message string) {
	c.mu.RLock()
	m, ok := c.active[threadID]
	var activeTurnID string
	if ok && m != nil {
		// StartTurn fills turnID in under c.mu after inserting a placeholder; read it under
		// the same lock (TON-13).
		activeTurnID = m.turnID
	}
	c.mu.RUnlock()
	if !ok || m == nil || (turnID != "" && activeTurnID != turnID) {
		return
	}
	m.gwErrMu.Lock()
	if m.gwErrCode == "" {
		m.gwErrCode = code
		m.gwErrMessage = message
	}
	m.gwErrMu.Unlock()
}

// NewCoordinator constructs a Turn Coordinator.
func NewCoordinator(
	store Store,
	nodes NodeResolver,
	registry *harness.Registry,
	broadcaster Broadcaster,
	routeResolver RouteResolver,
) *Coordinator {
	c := &Coordinator{
		store:         store,
		nodes:         nodes,
		registry:      registry,
		broadcaster:   broadcaster,
		routeResolver: routeResolver,
		interactions:  NewInteractionBroker(),
		active:        make(map[string]*managedTurn),
	}
	c.crewWaker = newCrewWakeCoalescer(defaultCrewWakeDebounce, maxConsecutiveAutoWakes, c.deliverCrewWake)
	return c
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

// SetMachineGate installs the machine control plane gate (wake + run lease for cloud machines).
func (c *Coordinator) SetMachineGate(g machines.Gate) {
	c.cfgMu.Lock()
	c.machineGate = g
	c.cfgMu.Unlock()
}

// SubscriptionCredentials resolves a user's web-signed-in subscription (Codex device code,
// Claude setup token) for a subscription-route turn (subscriptions.Service).
type SubscriptionCredentials interface {
	CredentialFor(ctx context.Context, userID string, harness protocol.HarnessID, routeID string) (*subscriptions.Credential, error)
}

// SetSubscriptionCredentials installs the web sign-in credential source.
func (c *Coordinator) SetSubscriptionCredentials(s SubscriptionCredentials) {
	c.cfgMu.Lock()
	c.subscriptionCreds = s
	c.cfgMu.Unlock()
}

// TurnActingUser is the user a turn acts as: whoever sent it, else (crew updates, wakes, plan
// follow-ups) the thread owner. The turn's model route, its gateway turn token and personal MCP
// servers follow this user, never someone else's, so another member's message on your thread
// runs on their own models and keys (TON-107). Lark-started turns use it too (TON-134).
func TurnActingUser(thread protocol.Thread, senderUserID string) string {
	if sender := strings.TrimSpace(senderUserID); sender != "" {
		return sender
	}
	return strings.TrimSpace(thread.CreatedByUserID)
}

// preflightUser is whose access the pre-launch route check looks at: the acting user, except
// for subscription routes, which run on the owner's sign-in or the CLI login of the computer.
func preflightUser(route RouteInfo, threadRouteID, actingUserID, subscriptionOwner string) string {
	if route.RouteKind == protocol.RouteKindSubscription || strings.HasPrefix(strings.TrimSpace(threadRouteID), "subscription:") {
		return subscriptionOwner
	}
	return actingUserID
}

// SubscriptionCredentialUser is whose web-signed-in subscription a turn may carry: the thread
// owner's, and only when the owner sent the turn (or nobody did: crew updates, wakes). A turn
// another member or a linked chat user sent never gets the owner's token, which the agent could
// otherwise read from its environment; it runs on the target's own CLI login instead.
func SubscriptionCredentialUser(ownerUserID, senderUserID string) string {
	owner, sender := strings.TrimSpace(ownerUserID), strings.TrimSpace(senderUserID)
	if sender != "" && sender != owner {
		return ""
	}
	return owner
}

// applySubscriptionCredential adds the owner's web-signed-in subscription to a subscription-route
// turn: Claude gets CLAUDE_CODE_OAUTH_TOKEN, Codex a private CODEX_HOME with auth.json placed on
// the target. Without a connection the harness uses the target's own CLI login, as before.
// Reports whether a web sign-in was applied.
func (c *Coordinator) applySubscriptionCredential(ctx context.Context, harnessID protocol.HarnessID, routeKind protocol.ModelRouteKind,
	routeID, ownerUserID string, execTarget target.ExecutionTarget, extraEnv map[string]string, res *turnResources) bool {
	c.cfgMu.RLock()
	src := c.subscriptionCreds
	c.cfgMu.RUnlock()
	if src == nil || routeKind != protocol.RouteKindSubscription || ownerUserID == "" {
		return false
	}
	credCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cred, err := src.CredentialFor(credCtx, ownerUserID, harnessID, routeID)
	if err != nil || cred == nil {
		if err != nil {
			log.Printf("turn: subscription credential for %s: %v", routeID, err)
		}
		return false
	}
	env, err := subscriptions.Materialize(credCtx, execTarget, cred)
	if err != nil {
		log.Printf("turn: place subscription credential for %s: %v", routeID, err)
		return false
	}
	for k, v := range env {
		extraEnv[k] = v
	}
	if len(cred.CodexAuth) > 0 && res != nil {
		res.cleanup = append(res.cleanup, func(ctx context.Context) {
			if err := subscriptions.Unplace(ctx, execTarget, cred); err != nil {
				log.Printf("turn: %v", err)
			}
		})
	}
	return true
}

// SetTurnTokenIssuer installs the issuer used for official/relayed gateway routes on machines.
func (c *Coordinator) SetTurnTokenIssuer(i TurnTokenIssuer) {
	c.cfgMu.Lock()
	c.turnTokens = i
	c.cfgMu.Unlock()
}

// SetTurnTracer installs the telemetry tracer for turns.
func (c *Coordinator) SetTurnTracer(t TurnTracer) {
	c.cfgMu.Lock()
	c.turnTracer = t
	c.cfgMu.Unlock()
}

func (c *Coordinator) gate() machines.Gate {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	if c.machineGate == nil {
		return machines.NoopGate{}
	}
	return c.machineGate
}

// SetCaptainConfig configures the server API URL (exported to all threads) and live FleetSummary builder
// used when injecting cross-session supervision context into Captain threads.
func (c *Coordinator) SetCaptainConfig(serverAPIURL string, fleetProvider FleetSnapshotProvider) {
	c.cfgMu.Lock()
	c.serverAPIURL = strings.TrimRight(strings.TrimSpace(serverAPIURL), "/")
	c.fleetProvider = fleetProvider
	c.cfgMu.Unlock()
}

// SetOpenIssuesProvider configures an optional provider of open issues injected into bot preambles.
func (c *Coordinator) SetOpenIssuesProvider(fn OpenIssuesProvider) {
	c.cfgMu.Lock()
	c.openIssuesProvider = fn
	c.cfgMu.Unlock()
}

// SetOutcomesProvider wires the captain preamble's "Your outcome" section.
func (c *Coordinator) SetOutcomesProvider(fn OutcomesProvider) {
	c.cfgMu.Lock()
	defer c.cfgMu.Unlock()
	c.outcomesProvider = fn
}

// SetActiveFlowsProvider wires the captain preamble's "Active flows" section (TON-218).
func (c *Coordinator) SetActiveFlowsProvider(fn ActiveFlowsProvider) {
	c.cfgMu.Lock()
	defer c.cfgMu.Unlock()
	c.activeFlowsProvider = fn
}

// SetRelatedThreadsProvider configures the provider of related threads injected into crew turn
// instructions (a short "Related threads" section).
func (c *Coordinator) SetRelatedThreadsProvider(fn RelatedThreadsProvider) {
	c.cfgMu.Lock()
	c.relatedProvider = fn
	c.cfgMu.Unlock()
}

// SetMachineServerURL sets the server base URL cloud machines use (config.Config.MachineBaseURL:
// TON618_PUBLIC_URL, else the machine listener). Machine turns get it
// as TON618_API_URL and gateway base unless the target's Env sets TON618_API_URL. Machines are
// untrusted, so they must never be handed the main listener.
func (c *Coordinator) SetMachineServerURL(url string) {
	c.cfgMu.Lock()
	c.machineURL = strings.TrimRight(strings.TrimSpace(url), "/")
	c.cfgMu.Unlock()
}

// machineServerBase is the base MachineServerURL falls back to: the machine listener when
// configured, else the server URL (tests and servers without a machine listener).
func (c *Coordinator) machineServerBase() string {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	if c.machineURL != "" {
		return c.machineURL
	}
	return c.serverAPIURL
}

// SetGatewayRelay configures the Magpie relay URL resolver used when running Magpie models
// on remote SSH or Docker targets.
func (c *Coordinator) SetGatewayRelay(resolver GatewayRelayURLResolver) {
	c.cfgMu.Lock()
	c.relayResolver = resolver
	c.cfgMu.Unlock()
}

// SetOnTurnStarted registers a callback invoked whenever a turn starts and registers its turnID.
func (c *Coordinator) SetOnTurnStarted(fn func(threadID, turnID string)) {
	c.cfgMu.Lock()
	c.onTurnStarted = fn
	c.cfgMu.Unlock()
}

// SetOnLaunchFailed registers a callback for turns that failed before their harness started
// (route preflight, checkout, machine), e.g. so a chat connector can tell the person who wrote.
func (c *Coordinator) SetOnLaunchFailed(fn func(thread protocol.Thread, turn protocol.TurnRecord, code string, err error)) {
	c.cfgMu.Lock()
	c.onLaunchFailed = fn
	c.cfgMu.Unlock()
}

// SetOnTurnFinished registers a callback invoked whenever a turn finishes (used to invalidate context caches).
func (c *Coordinator) SetOnTurnFinished(fn func(threadID string)) {
	c.cfgMu.Lock()
	c.onTurnFinished = fn
	c.cfgMu.Unlock()
}

// SetOnTurnCompleted registers a callback invoked after a turn ends (completed, failed, or
// cancelled, excluding graceful server shutdown), receiving the thread, turn record, final status,
// assistant text, and any steer sources collected while the turn ran (used by chat connectors to
// mirror replies to bound Workstream groups).
func (c *Coordinator) SetOnTurnCompleted(fn func(thread protocol.Thread, turn protocol.TurnRecord, status protocol.TurnStatus, finalText string, steerSources []*protocol.MessageSource)) {
	c.cfgMu.Lock()
	c.onTurnCompleted = fn
	c.cfgMu.Unlock()
}

// SetOnMessagesDropped registers a callback invoked when queued or setup-buffered messages are
// withdrawn, dropped (e.g. removed member or synchronous StartTurn failure), or cancelled before
// launch, so chat connectors can clear typing reactions and notify chat when appropriate.
func (c *Coordinator) SetOnMessagesDropped(fn func(thread protocol.Thread, sources []*protocol.MessageSource, notifyFailure bool, reason string)) {
	c.cfgMu.Lock()
	c.onMessagesDropped = fn
	c.cfgMu.Unlock()
}

func (c *Coordinator) notifyMessagesDropped(thread protocol.Thread, sources []*protocol.MessageSource, notifyFailure bool, reason string) {
	if len(sources) == 0 {
		return
	}
	c.cfgMu.RLock()
	fn := c.onMessagesDropped
	c.cfgMu.RUnlock()
	if fn != nil {
		fn(thread, sources, notifyFailure, reason)
	}
}

// SetPeerProxy installs a draining-peer proxy used after hot reload to keep routing controls
// for threads still finishing in previous server generations.
func (c *Coordinator) SetPeerProxy(p PeerProxy) {
	c.cfgMu.Lock()
	c.peers = p
	c.cfgMu.Unlock()
}

// HasDrainingTurns reports whether older server generations (hot reload) still run live turns.
// Their turns are real work: stale-turn reconciliation must not cancel them while they drain.
func (c *Coordinator) HasDrainingTurns() bool {
	p := c.peerProxy()
	return p != nil && p.DrainingTurnCount() > 0
}

func (c *Coordinator) peerProxy() PeerProxy {
	c.cfgMu.RLock()
	p := c.peers
	c.cfgMu.RUnlock()
	return p
}

// SetTitleGenerator overrides the async thread title generator (primarily for deterministic unit tests).
func (c *Coordinator) SetTitleGenerator(fn func(ctx context.Context, thread protocol.Thread, execTarget target.ExecutionTarget, req harness.TurnRequest, userMessage string) (string, error)) {
	c.cfgMu.Lock()
	c.titleGenFn = fn
	c.cfgMu.Unlock()
}

// dropMainCheckoutWorktree clears a worktreePath that points at the repository's main
// checkout. Older builds stored the main checkout as a "worktree" when a thread's branch was
// already checked out there; the sidebar then offered to remove it and git refused. The main
// checkout is the thread's plain cwd, so it moves there and the row is repaired once.
func (c *Coordinator) dropMainCheckoutWorktree(ctx context.Context, thread protocol.Thread, execTarget target.ExecutionTarget) protocol.Thread {
	wp := strings.TrimSpace(thread.WorktreePath)
	if wp == "" || execTarget == nil {
		return thread
	}
	headCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	head, err := target.Git(execTarget).GitHead(headCtx, wp)
	cancel()
	if err != nil || !head.IsRepo || head.IsWorktree {
		return thread
	}
	thread.Cwd = head.WorktreeRoot
	thread.WorktreePath = ""
	if latest, err := c.store.GetThread(ctx, thread.ID); err == nil && strings.TrimSpace(latest.WorktreePath) == wp {
		latest.Cwd = head.WorktreeRoot
		latest.WorktreePath = ""
		if updated, err := c.store.UpdateThread(ctx, latest); err == nil {
			thread.Cwd, thread.WorktreePath = updated.Cwd, updated.WorktreePath
			c.broadcastThreadSnapshot(ctx, thread.ID)
		}
	}
	return thread
}

// ActiveHarnessTurn returns the live harness.ActiveTurn handle for threadID if a turn is currently running.
func (c *Coordinator) ActiveHarnessTurn(threadID string) harness.ActiveTurn {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if m, ok := c.active[threadID]; ok {
		return m.active
	}
	return nil
}

// Registry exposes the coordinator's harness registry.
func (c *Coordinator) Registry() *harness.Registry {
	return c.registry
}

// ActiveTurnID implements realtime.ClientActions.
func (c *Coordinator) ActiveTurnID(threadID string) string {
	c.mu.RLock()
	if m, ok := c.active[threadID]; ok {
		turnID := m.turnID
		c.mu.RUnlock()
		return turnID
	}
	c.mu.RUnlock()
	if p := c.peerProxy(); p != nil {
		return p.ActiveTurnID(threadID)
	}
	return ""
}

// ActiveTurnWaitingOn returns the active turn's live waitingOnTasks count when the main agent
// is idle-waiting on background tasks (0 when actively working or idle).
func (c *Coordinator) ActiveTurnWaitingOn(threadID string) int {
	c.mu.RLock()
	var norm *Normalizer
	if m, ok := c.active[threadID]; ok && m != nil {
		norm = m.normalizer
	}
	c.mu.RUnlock()
	if norm == nil {
		return 0
	}
	return norm.WaitingOnTasks()
}

// ActiveCount returns the number of turns currently running inside this coordinator process.
func (c *Coordinator) ActiveCount() int {
	c.mu.RLock()
	n := len(c.active)
	c.mu.RUnlock()
	return n
}

// ActiveTurns returns a snapshot map of threadID -> turnID for all turns running in this process.
func (c *Coordinator) ActiveTurns() map[string]string {
	c.mu.RLock()
	out := make(map[string]string, len(c.active))
	for tid, m := range c.active {
		if m != nil && m.turnID != "" {
			out[tid] = m.turnID
		} else {
			out[tid] = "launching"
		}
	}
	c.mu.RUnlock()
	return out
}

// ServerRestartedCode marks a turn the server ended (a restart, a crash, a drain that hit its
// cap) rather than the user. The UI shows "Interrupted by a server update" with Retry, and the
// next message resumes the same native harness session (TON-145).
const (
	ServerRestartedCode    = "server_restarted"
	ServerRestartedMessage = "Interrupted by a server update. Send a message or Retry to continue."
)

// ActiveNodeIDs returns the distinct non-empty node ids (paired devices, machines) that turns
// in this coordinator currently run on. A draining server generation keeps those node
// sockets and releases the rest to the new generation.
func (c *Coordinator) ActiveNodeIDs() map[string]bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make(map[string]bool, len(c.active))
	for _, m := range c.active {
		if m != nil && m.runNode != "" {
			out[m.runNode] = true
		}
	}
	return out
}

// WaitAllIdle blocks until every turn running in this coordinator finishes naturally or ctx expires.
func (c *Coordinator) WaitAllIdle(ctx context.Context) error {
	for {
		c.mu.RLock()
		var doneCh chan struct{}
		for _, m := range c.active {
			if m != nil && m.done != nil {
				doneCh = m.done
				break
			}
		}
		c.mu.RUnlock()
		if doneCh == nil {
			return nil
		}
		select {
		case <-doneCh:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// GetPeerContextUsage queries live context usage from a draining peer if threadID is owned by one.
func (c *Coordinator) GetPeerContextUsage(ctx context.Context, threadID string) (*protocol.ThreadContextUsage, error) {
	p := c.peerProxy()
	if p == nil || p.ActiveTurnID(threadID) == "" {
		return nil, ErrNoActiveTurn
	}
	return p.GetContextUsage(ctx, threadID)
}

// IsTurnActive reports whether threadID currently has an in-flight turn.
func (c *Coordinator) IsTurnActive(threadID string) bool {
	return c.ActiveTurnID(threadID) != ""
}

// WaitThreadIdle blocks until any active turn on threadID finishes or ctx expires (useful in tests & graceful shutdown).
func (c *Coordinator) WaitThreadIdle(ctx context.Context, threadID string) error {
	c.mu.RLock()
	m, ok := c.active[threadID]
	c.mu.RUnlock()
	if ok {
		select {
		case <-m.done:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	p := c.peerProxy()
	if p == nil || p.ActiveTurnID(threadID) == "" {
		return nil
	}
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
			if p.ActiveTurnID(threadID) == "" {
				return nil
			}
		}
	}
}

// Shutdown cancels every in-flight turn and waits up to ctx for clean teardown.
func (c *Coordinator) Shutdown(ctx context.Context) {
	if c.crewWaker != nil {
		c.crewWaker.Stop()
	}
	c.mu.RLock()
	turns := make([]*managedTurn, 0, len(c.active))
	for _, m := range c.active {
		turns = append(turns, m)
	}
	c.mu.RUnlock()

	for _, m := range turns {
		m.shutdown.Store(true)
		if m.cancelCtx != nil {
			m.cancelCtx()
		}
		if active := c.harnessTurn(m); active != nil {
			_ = active.Cancel(ctx)
		}
	}
	for _, m := range turns {
		select {
		case <-m.done:
		case <-ctx.Done():
			return
		}
	}
}

// StartTurn validates and launches a new turn on threadID, returning the created TurnRecord immediately
// while streaming harness events asynchronously.
//
// Only fail-fast work runs on the request path: input validation, loading the thread and target,
// reserving the per-thread slot, persisting the TurnRecord and emitting turn_started. Slow work
// (worktree setup, route resolution, MCP config, the `ton` CLI probe, the captain fleet snapshot,
// the harness process start and title generation) runs in launchTurn; its failures end the turn
// with turn_failed and release the slot.
func (c *Coordinator) StartTurn(ctx context.Context, threadID string, input StartTurnInput) (protocol.TurnRecord, error) {
	if strings.TrimSpace(input.Message) == "" && len(input.Attachments) == 0 {
		return protocol.TurnRecord{}, ErrMessageRequired
	}
	if err := harness.ValidateAttachments(input.Attachments); err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}

	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return protocol.TurnRecord{}, err
	}
	if err := c.checkSenderDevice(ctx, thread, input); err != nil {
		return protocol.TurnRecord{}, err
	}
	if !input.AutoWake && (thread.IsCaptain || thread.IntegrationBotID != "") && c.crewWaker != nil {
		c.crewWaker.ResetBot(thread.ID)
	}

	if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
		return protocol.TurnRecord{}, ErrTurnAlreadyActive
	}

	// An integration thread answers people in a chat, and each turn acts for the person who
	// wrote (TON-134). A system wake there (a crew update, no sender) continues for the last
	// person who did, never for the captain's owner.
	if strings.TrimSpace(input.UserID) == "" && thread.IntegrationBotID != "" && !thread.IsCaptain {
		input.UserID = c.lastIntegrationSender(ctx, thread.ID)
	}
	if protocol.IsWorkstream(thread) {
		// Workstreams run only on Cloud machines (TON-228): never a device, whatever the row says.
		if !db.IsCloudTargetID(thread.TargetID) {
			return protocol.TurnRecord{}, ErrWorkstreamCloudOnly
		}
		// Only members run turns here: an explicit sender from a system path (an issue comment,
		// a flow or outcome nudge, a resumed task) who is not a member never runs as themselves.
		if uid := strings.TrimSpace(input.UserID); uid != "" && !protocol.IsWorkstreamMember(thread, uid) {
			return protocol.TurnRecord{}, ErrWorkstreamNotMember
		}
		// A system wake (crew update, timer) continues for the last member who wrote, never for
		// someone who has since left, and never for another member in their place.
		if strings.TrimSpace(input.UserID) == "" {
			if last := c.lastIntegrationSender(ctx, thread.ID); last != "" {
				if !protocol.IsWorkstreamMember(thread, last) {
					return protocol.TurnRecord{}, ErrWorkstreamNoSender
				}
				input.UserID = last
			}
		}
	}
	// `@captain:ton618` typed by hand gets the same "Mentioned:" line as a picked one (TON-186),
	// resolved as the user the turn acts for.
	input.Attachments = c.withTypedMentions(ctx, thread, input.UserID, input.Message, input.Attachments)

	// Reserve the single active-turn slot atomically before touching external processes.
	turnCtx, cancelTurn := context.WithCancel(context.Background())
	placeholder := &managedTurn{
		threadID:   threadID,
		cancelCtx:  cancelTurn,
		startedAt:  time.Now(),
		actingUser: TurnActingUser(thread, input.UserID),
		done:       make(chan struct{}),
		launched:   make(chan struct{}),
	}
	c.mu.Lock()
	if _, exists := c.active[threadID]; exists {
		c.mu.Unlock()
		cancelTurn()
		return protocol.TurnRecord{}, ErrTurnAlreadyActive
	}
	c.active[threadID] = placeholder
	c.mu.Unlock()

	releaseOnErr := true
	defer func() {
		if releaseOnErr {
			cancelTurn()
			c.releaseSlot(placeholder)
		}
	}()

	// A side thread (TON-163) keeps its parent's harness and never enters plan mode: it is
	// read-only already (launchTurn forces the harness's read-only mode).
	isSide := strings.TrimSpace(thread.ParentThreadID) != ""
	threadDirty := false
	if isSide {
		if input.Harness != "" && input.Harness != thread.Harness {
			return protocol.TurnRecord{}, ErrSideThreadHarnessLocked
		}
		input.Harness = ""
		input.PlanMode = nil
		thread.PlanMode = false
		// It runs where its parent runs now (the parent may have moved to a worktree, Cloud, or
		// another machine since): same target, project, working directory, branch and worktree.
		// On a device, a branch the parent has no worktree for yet is not created here; in the
		// cloud, the branch is kept so a cold-start uses the parent's branch.
		parent, _, pErr := c.cloudSandboxOwner(ctx, thread)
		if pErr != nil {
			return protocol.TurnRecord{}, pErr
		}
		branch := parent.Branch
		if !isCloudThreadTarget(parent) && strings.TrimSpace(parent.WorktreePath) == "" {
			branch = ""
		}
		targetChanged := thread.TargetID != parent.TargetID
		if targetChanged || thread.ProjectID != parent.ProjectID || thread.Cwd != parent.Cwd ||
			thread.WorktreePath != parent.WorktreePath || thread.Branch != branch || thread.Harness != parent.Harness {
			thread.TargetID, thread.ProjectID, thread.Cwd = parent.TargetID, parent.ProjectID, parent.Cwd
			thread.WorktreePath, thread.Branch = parent.WorktreePath, branch
			if targetChanged || thread.Harness != parent.Harness {
				thread.Harness = parent.Harness
				thread.HarnessSessionID = ""
				thread.ResumeSessionAt = ""
			}
			threadDirty = true
			// The parent moved: its new device must be usable by the sender too (TON-120).
			if err := c.checkSenderDevice(ctx, thread, input); err != nil {
				return protocol.TurnRecord{}, err
			}
		}
	}

	// Apply per-turn overrides onto the thread configuration if provided.
	if input.Harness != "" && input.Harness != thread.Harness {
		thread.Harness = input.Harness
		// Switching harness invalidates the previous provider-specific session ID.
		thread.HarnessSessionID = ""
		threadDirty = true
	}
	if input.ModelKey != "" && input.ModelKey != thread.ModelKey {
		thread.ModelKey = input.ModelKey
		threadDirty = true
	}
	if input.RouteID != "" && input.RouteID != thread.RouteID {
		thread.RouteID = input.RouteID
		threadDirty = true
	}
	if input.Effort != "" && input.Effort != thread.Effort {
		thread.Effort = input.Effort
		threadDirty = true
	}
	if input.FastMode != nil && *input.FastMode != thread.FastMode {
		thread.FastMode = *input.FastMode
		threadDirty = true
	}
	if input.PlanMode != nil && *input.PlanMode != thread.PlanMode {
		thread.PlanMode = *input.PlanMode
		threadDirty = true
	}
	// Ton618 strictly uses bypassPermissions for all execution turns.
	if thread.PermissionMode != "bypassPermissions" {
		thread.PermissionMode = "bypassPermissions"
		threadDirty = true
	}
	shouldAutoTitle := !thread.IsCaptain && (thread.TitleSource == "" || thread.TitleSource == "default") && (thread.Title == "" || thread.Title == "New Thread")

	// Resolve ExecutionTarget + NodeRuntime (in-memory / one DB read; fails fast when offline).
	// Managed cloud machines may be asleep (their node is offline until woken), so for them the
	// node is resolved in launchTurn after the machine gate has woken the machine.
	tgtCfg, err := c.store.GetTarget(ctx, thread.TargetID)
	if err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("load execution target %s: %w", thread.TargetID, err)
	}
	var execTarget target.ExecutionTarget
	if isCloudTarget(tgtCfg) {
		// Cloud (TON-203): the sandbox (and its node) is started or resumed in launchTurn.
		if svc, _ := c.cloudService(); svc == nil || !svc.Enabled() {
			return protocol.TurnRecord{}, fmt.Errorf("Cloud is not enabled on this server")
		}
	} else if tgtCfg.MachineID == "" {
		rt, nerr := c.resolveThreadNode(ctx, thread, tgtCfg.NodeID)
		if errors.Is(nerr, ErrNodeNotAllowed) {
			return protocol.TurnRecord{}, nerr
		}
		if nerr != nil {
			return protocol.TurnRecord{}, fmt.Errorf("node %s is offline", tgtCfg.NodeID)
		}
		execTarget, err = rt.Target(tgtCfg)
		if err != nil {
			return protocol.TurnRecord{}, fmt.Errorf("build execution target %s: %w", tgtCfg.ID, err)
		}
	}
	runner := c.registry.GetOrDefault(thread.Harness)
	if runner == nil {
		return protocol.TurnRecord{}, fmt.Errorf("no runner registered for harness %q", thread.Harness)
	}

	thread.Status = protocol.ThreadStatusRunning
	if threadDirty {
		if updated, err := c.store.UpdateThread(ctx, thread); err == nil {
			thread = updated
		}
	} else {
		_ = c.store.UpdateThreadStatus(ctx, thread.ID, protocol.ThreadStatusRunning)
	}

	// Persist TurnRecord.
	turnRecord, err := c.store.CreateTurn(ctx, protocol.TurnRecord{
		ID:          uuid.NewString(),
		ThreadID:    thread.ID,
		UserID:      input.UserID,
		UserMessage: input.Message,
		Attachments: input.Attachments,
		Source:      input.Source,
		Intent:      input.Intent,
		Harness:     thread.Harness,
		ModelKey:    thread.ModelKey,
		RouteID:     thread.RouteID,
		Effort:      thread.Effort,
		FastMode:    thread.FastMode,
		PlanMode:    thread.PlanMode,
		Status:      protocol.TurnStatusRunning,
	})
	if err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("create turn record: %w", err)
	}

	// The provider name is refined from the resolved route before the harness emits usage.
	norm := NewNormalizer(c.store, c.broadcaster, thread, turnRecord.ID, tgtCfg.NodeID, string(thread.Harness))
	c.mu.Lock()
	placeholder.turnID = turnRecord.ID
	placeholder.planMode = turnRecord.PlanMode
	placeholder.normalizer = norm
	placeholder.runNode = tgtCfg.NodeID
	c.mu.Unlock()
	c.cfgMu.RLock()
	onStart := c.onTurnStarted
	c.cfgMu.RUnlock()
	if onStart != nil {
		onStart(thread.ID, turnRecord.ID)
	}

	fastMode := thread.FastMode
	planMode := thread.PlanMode
	_, _ = norm.Emit(ctx, protocol.StreamEvent{
		Type:         "turn_started",
		TurnID:       turnRecord.ID,
		Harness:      thread.Harness,
		ModelKey:     thread.ModelKey,
		RouteID:      thread.RouteID,
		Effort:       thread.Effort,
		FastMode:     &fastMode,
		PlanMode:     &planMode,
		UserMessage:  input.Message,
		StartedAt:    turnRecord.StartedAt,
		Source:       input.Source,
		Intent:       turnRecord.Intent,
		SenderUserID: workstreamSender(thread, input.UserID),
	})
	c.broadcastThreadSnapshot(ctx, thread.ID)

	releaseOnErr = false
	go c.launchTurn(turnCtx, turnLaunch{
		m:               placeholder,
		thread:          thread,
		turnRecord:      turnRecord,
		input:           input,
		tgtCfg:          tgtCfg,
		execTarget:      execTarget,
		runner:          runner,
		norm:            norm,
		shouldAutoTitle: shouldAutoTitle,
	})

	return turnRecord, nil
}

// turnLaunch carries what StartTurn resolved synchronously into the async launch.
type turnLaunch struct {
	m               *managedTurn
	thread          protocol.Thread
	turnRecord      protocol.TurnRecord
	input           StartTurnInput
	tgtCfg          protocol.ExecutionTarget
	execTarget      target.ExecutionTarget
	runner          harness.Runner
	norm            *Normalizer
	shouldAutoTitle bool
}

// turnResources are acquired during launch and released when the turn ends.
type turnResources struct {
	lease   machines.TurnLease
	token   string
	tokens  TurnTokenIssuer
	traceID string
	span    func(name string, start time.Time, err error, attrs map[string]any)
	finish  func(status, errMsg string)
	// cleanup runs when the turn ends (e.g. removing a placed Codex sign-in).
	cleanup   []func(ctx context.Context)
	releaseMu sync.Once
}

func (r *turnResources) addSpan(name string, start time.Time, err error, attrs map[string]any) {
	if r != nil && r.span != nil {
		r.span(name, start, err, attrs)
	}
}

func (r *turnResources) release(status, errMsg string) {
	if r == nil {
		return
	}
	r.releaseMu.Do(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if r.token != "" && r.tokens != nil {
			r.tokens.RevokeTurnToken(ctx, r.token)
		}
		for _, fn := range r.cleanup {
			// Each cleanup gets its own budget: a slow one never leaves the next one (the
			// sandbox lease release) with an expired context.
			cctx, ccancel := context.WithTimeout(context.Background(), 15*time.Second)
			fn(cctx)
			ccancel()
		}
		if r.lease != nil {
			r.lease.Release(ctx)
		}
		if r.finish != nil {
			r.finish(status, errMsg)
		}
	})
}

// releaseSlot frees the thread's active-turn slot held by m (no-op if another turn owns it).
func (c *Coordinator) releaseSlot(m *managedTurn) {
	c.mu.Lock()
	if c.active[m.threadID] == m {
		delete(c.active, m.threadID)
	}
	c.mu.Unlock()
	m.markLaunched()
	close(m.done)
}

// failLaunch ends a turn whose async launch failed or was cancelled before the harness started:
// it records the terminal status, emits turn_failed / turn_cancelled and releases the slot.
func (c *Coordinator) failLaunch(l turnLaunch, code string, launchErr error) {
	ctx := context.Background()
	l.m.cancelCtx()
	// Messages queued during setup were never run: the composer takes them back, and chat
	// connectors clear any typing reactions left on them (plus on a cancelled turn itself).
	pendingDropped := l.m.drainPending()
	if code == "" {
		l.m.res.release("cancelled", "")
	} else {
		l.m.res.release("failed", launchErr.Error())
	}
	completedAt := time.Now().UTC().Format(time.RFC3339Nano)
	durMS := time.Since(l.m.startedAt).Milliseconds()
	if code == "" {
		cCode, cMsg, reason := "", "", "cancelled"
		if l.m.shutdown.Load() {
			cCode, cMsg, reason = ServerRestartedCode, ServerRestartedMessage, ServerRestartedCode
		}
		_, _ = c.store.UpdateTurnStatus(ctx, l.turnRecord.ID, protocol.TurnStatusCancelled, cCode, cMsg, &durMS)
		_, _ = l.norm.Emit(ctx, protocol.StreamEvent{
			Type: "turn_cancelled", TurnID: l.turnRecord.ID, Reason: reason, Code: cCode, Message: cMsg, CompletedAt: completedAt,
		})
		_ = c.store.UpdateThreadStatus(ctx, l.thread.ID, protocol.ThreadStatusIdle)
	} else {
		_, _ = c.store.UpdateTurnStatus(ctx, l.turnRecord.ID, protocol.TurnStatusFailed, code, launchErr.Error(), &durMS)
		_, _ = l.norm.Emit(ctx, protocol.StreamEvent{
			Type: "turn_failed", TurnID: l.turnRecord.ID, Code: code, Message: launchErr.Error(), CompletedAt: completedAt,
		})
		_ = c.store.UpdateThreadStatus(ctx, l.thread.ID, protocol.ThreadStatusError)
	}
	if code != "" && !l.m.shutdown.Load() && !l.thread.IsCaptain && strings.TrimSpace(l.thread.CaptainID) != "" {
		errText := ""
		if launchErr != nil {
			errText = launchErr.Error()
		}
		c.maybeNotifyCaptainCrewEvent(ctx, l.thread, "failed", errText)
	}
	c.releaseSlot(l.m)
	c.broadcastThreadSnapshot(ctx, l.thread.ID)
	c.cfgMu.RLock()
	onFin := c.onTurnFinished
	onFail := c.onLaunchFailed
	c.cfgMu.RUnlock()
	if onFin != nil {
		onFin(l.thread.ID)
	}
	if onFail != nil && code != "" && !l.m.shutdown.Load() {
		onFail(l.thread, l.turnRecord, code, launchErr)
	}
	if !l.m.shutdown.Load() {
		var droppedSources []*protocol.MessageSource
		if code == "" && l.turnRecord.Source != nil {
			droppedSources = append(droppedSources, l.turnRecord.Source)
		}
		for _, p := range pendingDropped {
			if p.source != nil {
				droppedSources = append(droppedSources, p.source)
			}
		}
		c.notifyMessagesDropped(l.thread, droppedSources, false, "")
	}
	if !l.m.shutdown.Load() {
		c.afterWorkstreamTurn(l.thread)
	}
}

// launchTurn performs the slow part of starting a turn off the request path, then starts the
// harness and hands the live turn to finishTurn.
func (c *Coordinator) launchTurn(turnCtx context.Context, l turnLaunch) {
	defer func() {
		if r := recover(); r != nil {
			panicErr := fmt.Errorf("start turn panicked: %v", r)
			code := classifyLaunchFailure(l.tgtCfg.MachineID != "", "start_turn_failed", panicErr)
			c.failLaunch(l, code, panicErr)
		}
	}()
	ctx := turnCtx
	thread, tgtCfg, execTarget, input := l.thread, l.tgtCfg, l.execTarget, l.input

	res := &turnResources{}
	c.cfgMu.RLock()
	tracer := c.turnTracer
	tokens := c.turnTokens
	c.cfgMu.RUnlock()
	if tracer != nil {
		res.traceID, res.span, res.finish = tracer.StartTurn(thread, l.turnRecord.ID)
	}
	c.mu.Lock()
	l.m.res = res
	l.m.isCloudMachine = remoteTarget(tgtCfg)
	l.m.targetName = tgtCfg.Name
	if !remoteTarget(tgtCfg) {
		l.m.nodeID = tgtCfg.NodeID
	}
	if tgtCfg.NodeID != "" {
		l.m.runNode = tgtCfg.NodeID // a woken cloud machine's node is known only now
	}
	c.mu.Unlock()
	// Until the harness starts (machine wake, clone, worktree), messages sent to the thread are
	// queued on the turn and folded into its prompt, instead of waiting on the launch.
	l.m.openPending()
	// machineCLI puts the synced `ton` CLI first on a cloud machine's agent PATH (zero elsewhere).
	var machineCLI machineCLIPath

	// Cloud sandbox (TON-203 / TON-217): resolve ownership to the main/root thread, serialize
	// cold-start/attach setup per owner thread, resume or start the owner's sandbox, inject
	// (or attach directly when a side thread joins an already-running main sandbox), and hold
	// a refcounted lease for the turn.
	var cloud *cloudLaunch
	if isCloudTarget(tgtCfg) {
		// The route first (TON-209): a turn that can't run in a sandbox fails before one starts
		// (and is billed). A sandbox runs only on a gateway route of the turn's user.
		{
			ri := c.resolveRouteForActor(ctx, thread, input.UserID)
			if rerr := cloudRouteError(thread.Harness, thread.RouteID, ri, tokens != nil); rerr != nil {
				res.addSpan("route.cloud", time.Now(), rerr, map[string]any{"routeId": thread.RouteID, "kind": string(ri.RouteKind)})
				c.failLaunch(l, rerr.Code, rerr)
				return
			}
		}
		owner, isSide, oerr := c.cloudSandboxOwner(ctx, thread)
		if oerr != nil {
			c.failLaunch(l, protocol.CloudErrUnavailable, oerr)
			return
		}
		unlockCloudSetup, lerr := c.lockCloudSetup(ctx, owner.ID)
		if lerr != nil {
			c.failLaunch(l, "", nil)
			return
		}
		unlockedCloudSetup := false
		releaseCloudSetup := func() {
			if !unlockedCloudSetup {
				unlockedCloudSetup = true
				unlockCloudSetup()
			}
		}
		defer releaseCloudSetup()
		// Reload owner under the setup lock so a side turn sees Cwd/WorktreePath/TargetID
		// persisted by a concurrent main cold start (or detects that the parent left Cloud).
		if isSide {
			owner, _, oerr = c.cloudSandboxOwner(ctx, thread)
			if oerr != nil {
				c.failLaunch(l, protocol.CloudErrUnavailable, oerr)
				return
			}
			if !isCloudThreadTarget(owner) {
				c.failLaunch(l, protocol.CloudErrUnavailable, errors.New("the parent thread no longer runs in the cloud"))
				return
			}
		} else if latest, err := c.store.GetThread(ctx, owner.ID); err == nil {
			owner = latest
			thread = latest
		}
		cl, ok := c.openCloud(ctx, l, thread, owner, isSide, tgtCfg, res)
		if !ok {
			return
		}
		cloud = cl
		res.cleanup = append(res.cleanup, func(ctx context.Context) { cl.release(ctx) })
		tgtCfg = cl.tgtCfg
		execTarget = cl.exec
		l.execTarget = cl.exec
		l.tgtCfg = cl.tgtCfg
		c.mu.Lock()
		l.m.runNode = cl.tgtCfg.NodeID
		c.mu.Unlock()
		if isSide && c.cloudSideCanAttach(ctx, cl, owner) {
			// Main sandbox is already running with its workspace ready: attach directly in the
			// parent's live cwd without re-running git fetch/checkout/env/setup/startup or mutating
			// the parent thread.
			attachStart := time.Now()
			aerr := c.attachCloudSide(ctx, cl, thread, owner, res)
			res.addSpan("cloud.attach", attachStart, aerr, map[string]any{"sandboxId": cl.started.Row.ID, "requestId": cl.started.Row.RequestID})
			if aerr != nil {
				if ctx.Err() != nil {
					cl.rep.cancelled()
					c.failLaunch(l, "", nil)
					return
				}
				line := aerr.Error()
				code := ErrorCodeCheckoutFailed
				var he *cloudHarnessError
				if errors.As(aerr, &he) {
					line, code = he.line, protocol.CloudErrHarnessMissing
				}
				cl.rep.fail(line+" · Request ID "+cl.started.Row.RequestID, "")
				cl.rep.saveOnTurn(l.turnRecord.ID)
				c.failLaunch(l, code, errors.New(line))
				return
			}
			cl.rep.ready(cl.cwd())
			cl.rep.saveOnTurn(l.turnRecord.ID)
			// Sync only the side thread's own sandbox paths so aux lookups match; never touch owner.
			sideRoot := firstNonEmptyStr(strings.TrimSpace(cl.repoPath), strings.TrimSpace(cl.root), protocol.MachineWorkspaceRoot)
			sideWT := strings.TrimSpace(cl.worktree)
			if strings.TrimSpace(thread.Cwd) != sideRoot || strings.TrimSpace(thread.WorktreePath) != sideWT {
				if latest, err := c.store.GetThread(ctx, thread.ID); err == nil {
					latest.Cwd = sideRoot
					latest.WorktreePath = sideWT
					if updated, err := c.store.UpdateThread(ctx, latest); err == nil {
						thread = updated
					}
				}
			}
		} else {
			fallbackInject := false
			if isSide && cl.reused {
				fallbackInject = true
				// Falling back from attach to injection because the repo checkout wasn't on disk yet:
				// clear SharedAttached and update the reuse step detail so it doesn't claim "attached".
				cl.rep.publish(func(st *protocol.ThreadCheckoutStatus, _ time.Time) {
					if st.Sandbox != nil {
						st.Sandbox.SharedAttached = false
					}
					for i := range st.Steps {
						if st.Steps[i].ID == protocol.CheckoutStepSandboxReuse {
							st.Steps[i].Detail = shortSandboxID(cl.started.Row.ID)
						}
					}
				})
			}
			ownerPtr := &owner
			if !isSide {
				ownerPtr = &thread
			}
			inj := &cloudInjector{c: c, cl: cl, thread: &thread, owner: ownerPtr, isSide: isSide, freshCheckout: fallbackInject, l: l, res: res}
			injStart := time.Now()
			ierr := c.cloudServiceMust().Inject(ctx, inj, &sandbox.InjectContext{Started: cl.started, ThreadID: owner.ID, TurnID: l.turnRecord.ID, Snapshot: cl.started.Snapshot})
			res.addSpan("cloud.inject", injStart, ierr, map[string]any{"sandboxId": cl.started.Row.ID, "requestId": cl.started.Row.RequestID})
			if ierr != nil {
				if ctx.Err() != nil {
					cl.rep.cancelled()
					c.failLaunch(l, "", nil)
					return
				}
				line := ierr.Error()
				code := ErrorCodeCheckoutFailed
				var he *cloudHarnessError
				if errors.As(ierr, &he) {
					line, code = he.line, protocol.CloudErrHarnessMissing
				}
				cl.rep.fail(line+" · Request ID "+cl.started.Row.RequestID, "")
				cl.rep.saveOnTurn(l.turnRecord.ID)
				c.failLaunch(l, code, errors.New(line))
				return
			}
			cl.repoPath, cl.worktree, cl.root = inj.repoPath, inj.worktree, inj.root
			cl.codeNote = inj.codeNote
			cl.folderMode, cl.gitImported, cl.gitBaseSHA, cl.folderBrief = inj.folderMode, inj.gitImported, inj.gitBaseSHA, inj.folderBrief
			cl.rep.ready(cl.cwd())
			cl.rep.saveOnTurn(l.turnRecord.ID)
			// Persist the sandbox paths on the sandbox owner so nothing (git status, files, the
			// next turn) reads a device path for a cloud thread: Cwd is the checkout root (or
			// the empty workspace), the worktree stays in WorktreePath only (a linked worktree
			// keeps Cwd at the repo root).
			root := firstNonEmptyStr(strings.TrimSpace(cl.repoPath), strings.TrimSpace(cl.root), protocol.MachineWorkspaceRoot)
			if strings.TrimSpace(ownerPtr.Cwd) != root || (inj.worktree == "" && strings.TrimSpace(ownerPtr.WorktreePath) != "") {
				if latest, err := c.store.GetThread(ctx, ownerPtr.ID); err == nil {
					latest.Cwd = root
					if inj.worktree == "" {
						latest.WorktreePath = ""
					}
					if updated, err := c.store.UpdateThread(ctx, latest); err == nil {
						*ownerPtr = updated
					}
				}
			}
			if isSide {
				if strings.TrimSpace(thread.Cwd) != root || strings.TrimSpace(thread.WorktreePath) != strings.TrimSpace(inj.worktree) {
					if latest, err := c.store.GetThread(ctx, thread.ID); err == nil {
						latest.Cwd = root
						latest.WorktreePath = strings.TrimSpace(inj.worktree)
						if updated, err := c.store.UpdateThread(ctx, latest); err == nil {
							thread = updated
						}
					}
				}
			}
		}
		cliStart := time.Now()
		cliPath, cliErr := c.syncCLIToMachine(ctx, cl.exec, tgtCfg, c.nodeEpoch(tgtCfg.NodeID))
		res.addSpan("cloud.cli_sync", cliStart, cliErr, map[string]any{"sandboxId": cl.started.Row.ID})
		machineCLI = cliPath
		if !isSide || !cl.reused {
			driveStart := time.Now()
			driveErr := c.pullCloudDrive(ctx, cl, thread)
			res.addSpan("cloud.drive_pull", driveStart, driveErr, map[string]any{"sandboxId": cl.started.Row.ID})
		}
		// Setup is done: release the per-owner setup lock before the harness turn starts so
		// main and side turns execute concurrently in the shared sandbox.
		releaseCloudSetup()
	}

	// Managed cloud machine: wake it (admission, scheduling, restore) and hold a run lease for
	// the whole turn, including turn_waiting on background tasks. Persistent devboxes skip this.
	if tgtCfg.MachineID != "" {
		gateStart := time.Now()
		lease, gateErr := c.gate().EnsureReady(ctx, tgtCfg.ID, thread.ID, l.turnRecord.ID, func(stage, message string) {
			_, _ = l.norm.Emit(context.Background(), protocol.StreamEvent{
				Type: "machine_status", TurnID: l.turnRecord.ID, Status: stage, Message: message,
			})
		})
		res.addSpan("machine.ensure_ready", gateStart, gateErr, map[string]any{"machineId": tgtCfg.MachineID})
		if gateErr != nil && !errors.Is(gateErr, machines.ErrNotMachine) {
			if ctx.Err() != nil {
				c.failLaunch(l, "", nil)
				return
			}
			code := "machine_unavailable"
			switch {
			case errors.Is(gateErr, machines.ErrOutOfCredits):
				code = "out_of_credits"
			case errors.Is(gateErr, machines.ErrCapacity):
				code = "machine_capacity"
			}
			c.failLaunch(l, code, gateErr)
			return
		}
		res.lease = lease
		// Reload: waking may have moved the target to a new node/generation.
		if fresh, err := c.store.GetTarget(ctx, tgtCfg.ID); err == nil {
			tgtCfg = fresh
		}
		rt, nerr := c.resolveThreadNode(ctx, thread, tgtCfg.NodeID)
		if errors.Is(nerr, ErrNodeNotAllowed) {
			c.failLaunch(l, "node_not_allowed", nerr)
			return
		}
		if nerr != nil {
			c.failLaunch(l, "machine_unavailable", fmt.Errorf("machine node %s is not connected", tgtCfg.NodeID))
			return
		}
		built, err := rt.Target(tgtCfg)
		if err != nil {
			buildErr := fmt.Errorf("build execution target %s: %w", tgtCfg.ID, err)
			c.failLaunch(l, classifyLaunchFailure(true, ErrorCodeMachineError, buildErr), buildErr)
			return
		}
		execTarget = built
		l.execTarget = built
		l.tgtCfg = tgtCfg
		// W14: attribute this turn's commits to the thread creator's GitHub account.
		idStart := time.Now()
		_, idErr := refreshMachineGitIdentity(ctx, built, thread)
		res.addSpan("machine.git_identity", idStart, idErr, map[string]any{"machineId": tgtCfg.MachineID})
		// Sync shared workspace + user personal SKILL.md files to the cloud machine so Claude Code,
		// Codex and OpenCode automatically discover them inside the sandbox.
		c.syncSkillsToMachine(ctx, built, thread)
		// Keep the machine's `ton` CLI identical to the server's bundle (the image bakes an old one).
		cliStart := time.Now()
		cliPath, cliErr := c.syncCLIToMachine(ctx, built, tgtCfg, c.nodeEpoch(tgtCfg.NodeID))
		res.addSpan("machine.cli_sync", cliStart, cliErr, map[string]any{"machineId": tgtCfg.MachineID})
		machineCLI = cliPath
	}

	// Resolve optional project instructions and effective working directory / worktree.
	var systemInstructions string
	// The project's other folders on this machine (TON-194): extra roots besides the cwd.
	var folders projectFolderSet
	thread = c.dropMainCheckoutWorktree(ctx, thread, execTarget)
	effectiveCwd := strings.TrimSpace(thread.WorktreePath)
	if effectiveCwd == "" {
		effectiveCwd = strings.TrimSpace(thread.Cwd)
	}
	// A captain (and an integration thread speaking for one) runs in its bot home, not in its
	// project: the project is checked out beside it and the captain is told where (TON-140).
	var botCheckout projectCheckoutInfo
	if persona, ok := c.botProjectPersona(ctx, thread); ok {
		var stop bool
		botCheckout, stop = c.ensureBotProjectCheckout(ctx, l, persona, execTarget, tgtCfg, res)
		if stop {
			return
		}
		systemInstructions = botCheckout.instructions
		if effectiveCwd == "" {
			effectiveCwd = strings.TrimSpace(thread.BotHome)
		}
	} else if cloud != nil {
		// Cloud: the injection steps checked the project out (and switched to the branch). A
		// cloud turn never runs in a device path (TON-209: a folder-only project's thread keeps
		// its Mac cwd, which doesn't exist in the sandbox): the sandbox checkout, else the
		// project checkout, else /workspace.
		if cloud.project != nil {
			systemInstructions = cloud.project.Instructions
		}
		effectiveCwd = cloud.cwd()
	} else if thread.ProjectID != "" {
		if proj, err := c.store.GetProject(ctx, thread.ProjectID); err == nil {
			systemInstructions = proj.Instructions
			// A cloud project (TON-74: no target, no device path) is always checked out on the
			// thread's target; a project with a path and no target keeps the old "same" meaning.
			sameTarget := projectOnTarget(proj, thread.TargetID)
			// repoCwd is the project's main checkout on this target: its own cwd on its own
			// target; elsewhere a clone of its repository (ProjectCheckoutPath), when it has one.
			repoCwd := ""
			// TON-161: where this project is recorded on this target (a second machine of the
			// same person), "" when nothing is recorded or the target is the project's own.
			recorded := ""
			if !sameTarget {
				recorded = c.recordedProjectCheckout(ctx, tgtCfg, proj)
			}
			if sameTarget {
				repoCwd = strings.TrimSpace(proj.Cwd)
			} else if effectiveCwd == strings.TrimSpace(proj.Cwd) && effectiveCwd != recorded {
				// A project path from another target doesn't exist here.
				effectiveCwd = ""
			}
			if !sameTarget && effectiveCwd == "" && strings.TrimSpace(proj.RepoURL) == "" && recorded != "" {
				// A folder project has nothing to clone: run in its folder on this machine.
				effectiveCwd = recorded
			}
			// Ensure the checkout when the turn would run in it or branch off it (a cwd already
			// pointing at it is verified too: a recreated machine has a fresh volume).
			needRepo := effectiveCwd == "" || (thread.Branch != "" && thread.WorktreePath == "") ||
				(tgtCfg.MachineID != "" && effectiveCwd == ProjectCheckoutPath(proj, true))
			// The thread shows cloning / preparing while this runs, then ready or one-line error.
			rep := c.newCheckoutReporter(thread, proj, tgtCfg)
			if !sameTarget && needRepo && strings.TrimSpace(proj.RepoURL) != "" {
				coStart := time.Now()
				path, coErr := c.ensureProjectCheckoutWithProgress(ctx, execTarget, tgtCfg, proj, thread.WorkspaceID, rep.progress)
				res.addSpan("project.checkout", coStart, coErr, map[string]any{"projectId": proj.ID, "path": path})
				if coErr != nil {
					if ctx.Err() != nil {
						rep.cancelled()
						c.failLaunch(l, "", nil)
						return
					}
					auth := c.cloneAuth(ctx, thread.WorkspaceID, proj.RepoURL)
					line, fix := describeCheckoutError(protocol.RepoDisplayName(proj), proj.RepoURL, coErr, auth, tgtCfg.MachineID != "")
					rep.fail(line, fix)
					c.failLaunch(l, ErrorCodeCheckoutFailed, errors.New(line))
					return
				}
				repoCwd = path
			}
			if effectiveCwd == "" {
				effectiveCwd = repoCwd
			}
			// If a branch is pinned on the thread without a worktree yet, ensure it cleanly.
			if thread.Branch != "" && thread.WorktreePath == "" && repoCwd != "" {
				// PrepareThreadCheckout may be creating the same worktree: take its lock, then
				// reuse what it recorded.
				unlockWT := c.checkouts.locks.lock("wt\x00" + thread.ID)
				if latest, err := c.store.GetThread(ctx, thread.ID); err == nil && strings.TrimSpace(latest.WorktreePath) != "" {
					thread.WorktreePath = latest.WorktreePath
				}
				if thread.WorktreePath != "" {
					effectiveCwd = thread.WorktreePath
				} else {
					rep.progress(protocol.CheckoutPhasePreparing, "Creating worktree", nil)
				}
				if thread.WorktreePath != "" {
					// already prepared
				} else if wt, wtErr := execTarget.EnsureWorktree(ctx, repoCwd, thread.Branch); wtErr != nil {
					log.Printf("thread %s: worktree for %s in %s: %v", thread.ID, thread.Branch, repoCwd, wtErr)
				} else if wt != "" {
					thread.WorktreePath = wt
					effectiveCwd = wt
					if latest, err := c.store.GetThread(ctx, thread.ID); err == nil && latest.WorktreePath == "" {
						latest.WorktreePath = wt
						if updated, err := c.store.UpdateThread(ctx, latest); err == nil {
							thread = updated
						}
						c.broadcastThreadSnapshot(ctx, thread.ID)
					}
				}
				unlockWT()
			}
			if ctx.Err() == nil {
				rep.ready(effectiveCwd)
			}
			c.maybeApplyPendingCloudChanges(ctx, thread, TurnActingUser(thread, input.UserID), tgtCfg, effectiveCwd)
			folders = c.projectFolders(ctx, execTarget, tgtCfg, proj, effectiveCwd)
		}
	}
	if effectiveCwd == "" {
		effectiveCwd = strings.TrimSpace(tgtCfg.DefaultCwd)
	}
	if ctx.Err() != nil {
		c.failLaunch(l, "", nil)
		return
	}

	// Resolve model routing metadata (Magpie/BYOK baseURL + key + providerModelId) for the user
	// the turn acts as: the sender, else the owner. A personal route serves only its owner, so a
	// member's message on someone else's thread never runs on that person's key (TON-107).
	ownerUserID := strings.TrimSpace(thread.CreatedByUserID)
	actingUserID := TurnActingUser(thread, input.UserID)
	// Subscriptions keep the TON-70 rule: only the owner's own turns carry the owner's web
	// sign-in, and the subscription check looks at the owner's computer the target runs on.
	subscriptionOwner := ownerUserID
	if subscriptionOwner == "" {
		subscriptionOwner = actingUserID
	}
	c.cfgMu.RLock()
	userRouteFn := c.userRouteFn
	c.cfgMu.RUnlock()
	var routeInfo RouteInfo
	if userRouteFn != nil {
		routeInfo = userRouteFn(ctx, thread.WorkspaceID, actingUserID, thread.RouteID, thread.ModelKey)
	} else {
		routeInfo = c.resolveRoute(ctx, thread.WorkspaceID, thread.RouteID, thread.ModelKey)
	}
	// Pickers never gate on connection state: a route that can't run fails here, before the
	// harness starts, with a classified error the thread renders with a fix action.
	if rerr := c.preflightRoute(ctx, RoutePreflightInput{
		WorkspaceID:   thread.WorkspaceID,
		UserID:        preflightUser(routeInfo, thread.RouteID, actingUserID, subscriptionOwner),
		Harness:       thread.Harness,
		ModelKey:      thread.ModelKey,
		RouteID:       thread.RouteID,
		Route:         routeInfo,
		TargetIsLocal: tgtCfg.Kind == protocol.TargetKindLocal && tgtCfg.MachineID == "",
		NodeID:        tgtCfg.NodeID,
		TargetName:    tgtCfg.Name,
	}); rerr != nil {
		res.addSpan("route.preflight", time.Now(), rerr, map[string]any{"code": rerr.Code, "routeId": thread.RouteID})
		c.failLaunch(l, rerr.Code, rerr)
		return
	}
	if routeInfo.RouteKind == protocol.RouteKindMagpie && tgtCfg.Kind != protocol.TargetKindLocal {
		c.cfgMu.RLock()
		relayFn := c.relayResolver
		c.cfgMu.RUnlock()
		if relayFn != nil {
			if relayURL := strings.TrimSpace(relayFn(ctx, tgtCfg.Kind)); relayURL != "" {
				routeInfo.Meta.BaseURL = relayURL
			}
		}
	}
	// The turn token acts as the turn's user: the gateway serves only that user's personal
	// routes, and the `ton` CLI reads only what that user may read.
	issueTurnTok := func(routeID, routeKind string) (string, error) {
		if ui, ok := tokens.(UserTurnTokenIssuer); ok {
			return ui.IssueTurnTokenForUser(ctx, thread.WorkspaceID, actingUserID, thread.ID, l.turnRecord.ID, routeID, routeKind, 8*time.Hour)
		}
		return tokens.IssueTurnToken(ctx, thread.WorkspaceID, thread.ID, l.turnRecord.ID, routeID, routeKind, 8*time.Hour)
	}
	// A member's turn on another member's computer (local/SSH/docker target owned by the thread
	// owner) never receives the member's own key in the environment either: their BYOK/Magpie
	// route is proxied by the gateway like on a cloud machine.
	viaGateway := remoteTarget(tgtCfg) || routeInfo.RouteKind == protocol.RouteKindOfficial ||
		(actingUserID != ownerUserID && ownerUserID != "" &&
			(routeInfo.RouteKind == protocol.RouteKindBYOK || routeInfo.RouteKind == protocol.RouteKindMagpie))
	// Brain/hands: a cloud machine never holds provider credentials. Magpie/BYOK/official
	// routes are proxied by the server gateway, authenticated with a turn-scoped token. The
	// official gateway needs that token on every target (it is the turn's credential).
	usedPlatformRelay := false
	if viaGateway && tokens != nil && routeInfo.RouteKind != protocol.RouteKindSubscription {
		if tok, err := issueTurnTok(routeInfo.Meta.RouteID, string(routeInfo.RouteKind)); err == nil && tok != "" {
			res.token, res.tokens = tok, tokens
			serverBase := ResolveWorkspaceAPIURL(c.serverAPIURLSnapshot(), tgtCfg.Kind)
			if cloud != nil {
				serverBase = c.cloudServerBase()
			} else if tgtCfg.MachineID != "" {
				// Live server machine listener URL wins over any older port saved in tgtCfg.Env.
				if live := c.machineServerBase(); live != "" {
					serverBase = live
				} else {
					serverBase = MachineServerURL(c.serverAPIURLSnapshot(), tgtCfg)
				}
			}
			routeInfo.Meta.BaseURL = MachineGatewayURL(serverBase, routeInfo.RouteKind, routeInfo.Meta.RouteID)
			routeInfo.Meta.APIKey = tok
			routeInfo.Meta.Headers = nil
			usedPlatformRelay = true
		}
	}
	if viaGateway && !usedPlatformRelay && actingUserID != ownerUserID && ownerUserID != "" &&
		(routeInfo.RouteKind == protocol.RouteKindBYOK || routeInfo.RouteKind == protocol.RouteKindMagpie) {
		// Fail closed: without a gateway token the key would land on another member's computer.
		rerr := &RouteError{Code: "route_unavailable", Message: "Couldn't route your model through ton618 for this thread. Pick another model, or try again."}
		res.addSpan("route.gateway", time.Now(), rerr, map[string]any{"routeId": routeInfo.Meta.RouteID})
		c.failLaunch(l, rerr.Code, rerr)
		return
	}
	c.mu.Lock()
	l.m.usedPlatformRelay = usedPlatformRelay
	c.mu.Unlock()
	if routeInfo.Meta.Provider != "" {
		l.norm.setProvider(routeInfo.Meta.Provider)
	}
	var mcpServers []protocol.MCPServer
	if us, ok := c.store.(UserMCPStore); ok {
		mcpServers, _ = us.ListMCPServersForUser(ctx, thread.WorkspaceID, actingUserID, thread.ProjectID)
	} else {
		mcpServers, _ = c.store.ListMCPServers(ctx, thread.WorkspaceID, thread.ProjectID)
	}

	mode := "normal"
	if thread.PlanMode {
		mode = "plan"
	}
	// A side thread (TON-163) is read-only on every turn, whatever the client asked: it shares
	// its parent's checkout and must never change it.
	readOnly := strings.TrimSpace(thread.ParentThreadID) != ""
	if readOnly {
		mode = "normal"
	}

	// Messages sent while the repository was being prepared run with this turn.
	if pending := l.m.drainPending(); len(pending) > 0 {
		for _, p := range pending {
			l.m.rememberSteerSource(p.steerID, p.source)
		}
		foldPending(context.Background(), l.norm, l.turnRecord.ID, &input, pending)
	}
	prompt := input.Message
	// A workstream hears who wrote each message (TON-228): "[from Alice]" before it. Never in
	// front of a slash command (`/compact`): the harness must still see it as a command. The
	// preamble names the sender either way.
	wsPeople, wsSenderName := c.workstreamPeopleFor(ctx, thread, input.UserID)
	if input.Source == nil && !strings.HasPrefix(strings.TrimSpace(prompt), "/") {
		prompt = workstreamMessagePrefix(wsPeople, input.UserID) + prompt
	}
	if input.PromptPrefix != "" {
		prompt = input.PromptPrefix + prompt
	}
	extraEnv := make(map[string]string, len(tgtCfg.Env)+4)
	for k, v := range tgtCfg.Env {
		extraEnv[k] = v
	}

	// Crew threads inherit non-secret botConfig.EnvVars (never overwriting TON618_*),
	// the owning bot's CREW.md rules, and any assigned/linked issues.
	var crewExtras []string
	if !thread.IsCaptain && strings.TrimSpace(thread.CaptainID) != "" {
		// Only a bot of the thread's own workspace hands down env vars and CREW.md (TON-114).
		if bot, bErr := c.store.GetThread(ctx, thread.CaptainID); bErr == nil && bot.WorkspaceID == thread.WorkspaceID {
			if bot.BotConfig != nil && len(bot.BotConfig.EnvVars) > 0 {
				for k, v := range bot.BotConfig.EnvVars {
					k = strings.TrimSpace(k)
					if k == "" || strings.HasPrefix(strings.ToUpper(k), "TON618_") {
						continue
					}
					extraEnv[k] = v
				}
			}
			if rules := c.loadCrewRulesFromBot(ctx, bot, thread.TargetID, execTarget); rules != "" {
				botName := strings.TrimSpace(bot.Title)
				if botName == "" {
					botName = "Bot"
				}
				crewExtras = append(crewExtras, fmt.Sprintf("## Crew Rules (from %s)\n\n%s", botName, rules))
			}
			if bot.BotConfig != nil && bot.BotConfig.PRDefaultDraft != nil && *bot.BotConfig.PRDefaultDraft {
				crewExtras = append(crewExtras, CrewPRDraftNote)
			}
		}
	}

	// Cloud machines: the synced `ton` CLI wins on PATH (after the bot env, which may set PATH).
	machineCLI.apply(extraEnv)

	// Self-awareness env for every thread (who/where am I, how to reach the API); target Env wins for the URL.
	c.cfgMu.RLock()
	apiBase := c.serverAPIURL
	fleetFn := c.fleetProvider
	c.cfgMu.RUnlock()

	effectiveAPIURL := strings.TrimSpace(extraEnv["TON618_API_URL"])
	switch {
	case cloud != nil:
		// Everything inside a sandbox reaches the server at TON618_CLOUD_SERVER_URL.
		effectiveAPIURL = c.cloudServerBase()
	case tgtCfg.MachineID != "" && c.machineServerBase() != "":
		// Keep cloud machine turns pointed at the server's live machine listener even if the
		// machine's target row was created before a port change.
		effectiveAPIURL = c.machineServerBase()
	case effectiveAPIURL != "":
	case tgtCfg.MachineID != "":
		effectiveAPIURL = MachineServerURL(c.machineServerBase(), tgtCfg)
	default:
		effectiveAPIURL = ResolveWorkspaceAPIURL(apiBase, tgtCfg.Kind)
	}
	for k, v := range AgentEnv(thread, effectiveAPIURL) {
		extraEnv[k] = v
	}
	// A captain's project checkout, only once it exists (TON-140): its tools can cd there.
	if p := strings.TrimSpace(botCheckout.path); p != "" {
		extraEnv["TON618_PROJECT_DIR"] = p
	}
	if !thread.IsCaptain {
		if is, ok := c.store.(IssueStore); ok {
			issCtx, cancelIss := context.WithTimeout(ctx, 4*time.Second)
			issues, iErr := is.ListIssuesForThread(issCtx, thread.WorkspaceID, thread.ID)
			cancelIss()
			if iErr == nil && len(issues) > 0 {
				primaryCode := ""
				for _, iss := range issues {
					if iss.AssignedThreadID == thread.ID && strings.TrimSpace(iss.Code) != "" {
						primaryCode = strings.TrimSpace(iss.Code)
						break
					}
				}
				if primaryCode == "" {
					primaryCode = strings.TrimSpace(issues[0].Code)
				}
				if primaryCode != "" {
					extraEnv["TON618_ISSUE_CODE"] = primaryCode
				}
				var isb strings.Builder
				isb.WriteString("## Assigned Issues")
				for i, iss := range issues {
					if i >= 10 {
						isb.WriteString(fmt.Sprintf("\n- ... and %d more linked issues", len(issues)-i))
						break
					}
					line := fmt.Sprintf("\n- `%s` [%s, %s] %s", iss.Code, iss.Status, iss.Priority, collapseCaptainPreview(iss.Title, 140))
					if desc := collapseCaptainPreview(iss.Description, 240); desc != "" {
						line += " — " + desc
					}
					isb.WriteString(line)
				}
				if workflow := CrewIssueWorkflow(primaryCode); workflow != "" {
					isb.WriteString("\n\n" + workflow)
				}
				crewExtras = append(crewExtras, isb.String())
			}
		}
	}
	if !thread.IsCaptain {
		if fs, ok := c.store.(FlowStepStore); ok {
			fctx, cancelFlows := context.WithTimeout(ctx, 3*time.Second)
			refs, fErr := fs.ListFlowStepsForThread(fctx, thread.ID)
			cancelFlows()
			if fErr == nil && len(refs) > 0 {
				extraEnv["TON618_FLOW_CODE"] = refs[0].FlowCode
				extraEnv["TON618_FLOW_STEP"] = refs[0].StepKey
				crewExtras = append(crewExtras, CrewFlowBrief(refs))
			}
		}
	}
	if section := c.relatedThreadsSection(ctx, thread); section != "" {
		crewExtras = append(crewExtras, section)
	}
	if section := ProjectFoldersBrief(folders.PrimaryName, firstNonEmptyStr(folders.PrimaryPath, effectiveCwd), strings.TrimSpace(thread.WorktreePath) != "", folders.CwdNotPrimary, folders.Extras); section != "" {
		crewExtras = append(crewExtras, section)
	}
	routeIDForCreds := strings.TrimSpace(routeInfo.Meta.RouteID)
	if routeIDForCreds == "" {
		routeIDForCreds = strings.TrimSpace(thread.RouteID)
	}
	// A subscription sign-in (Claude OAuth token, Codex auth.json) is never placed in a cloud
	// sandbox: the agent could read it. Devices keep the web sign-in.
	if cloud == nil && c.applySubscriptionCredential(ctx, thread.Harness, routeInfo.RouteKind, routeIDForCreds, SubscriptionCredentialUser(subscriptionOwner, input.UserID), execTarget, extraEnv, res) {
		c.mu.Lock()
		l.m.webSignIn = true
		c.mu.Unlock()
	}
	if cloud != nil {
		// In a cloud sandbox the harness runs only on the thread's ton618 route through the
		// gateway (TON-209). Checked before the sandbox started; this is the backstop for a route
		// whose gateway token couldn't be issued.
		if rerr := cloudRouteError(thread.Harness, thread.RouteID, routeInfo, usedPlatformRelay); rerr != nil {
			res.addSpan("route.cloud", time.Now(), rerr, map[string]any{"routeId": thread.RouteID, "kind": string(routeInfo.RouteKind)})
			c.failLaunch(l, rerr.Code, rerr)
			return
		}
		for k, v := range cloudHarnessLock(thread.Harness, routeInfo) {
			extraEnv[k] = v
		}
		if thread.Harness == protocol.HarnessOpenCode {
			// opencode selects "<provider>/<model>": the gateway provider, the route's full id.
			if m := cloudOpenCodeModel(routeInfo); m != "" {
				routeInfo.Meta.ProviderModelID = m
			}
		}
	}
	actsForOther := ownerUserID != "" && actingUserID != ownerUserID
	if res.token == "" && tokens != nil && (remoteTarget(tgtCfg) || tgtCfg.Kind == protocol.TargetKindDocker || actsForOther || c.cliNeedsTurnToken(tgtCfg)) {
		// Containers are not the local owner (the server refuses tokenless callers that reach
		// it through host.docker.internal), so the `ton` CLI there gets a turn token without a
		// model route: the turn-token API allowlist, no gateway access. A turn acting for someone
		// other than the thread's owner (a Lark message, TON-134; another member, TON-107) gets
		// one on every target, so the CLI reads as that person and never as whoever is signed in
		// on the machine (the local owner's secret). So does every turn on a multi-tenant server
		// and every turn on a paired device (TON-140): there is no local owner secret for them,
		// and whatever login the device's CLI has is not this server's.
		if tok, err := issueTurnTok("", ""); err == nil && tok != "" {
			res.token, res.tokens = tok, tokens
		}
	}
	if res.token != "" {
		// The `ton` CLI authenticates with the turn token (threads and read access only).
		extraEnv["TON618_TOKEN"] = res.token
	}

	// Inject concise workspace CLI brief into non-Captain threads, and full Captain supervision brief into Captains.
	var brief string
	persona, isIntegration := c.integrationPersona(ctx, thread)
	if thread.IsCaptain || isIntegration {
		var fleetSnap *protocol.FleetSummary
		if fleetFn != nil {
			if snap, err := fleetFn(ctx, thread.WorkspaceID, actingUserID); err == nil {
				fleetSnap = snap
			}
		}
		// Captains are bots: home folder, SOUL.md, MEMORY.md and the bot preamble (fleet snapshot kept).
		// An integration thread runs as its captain (same files and preamble) in its own session.
		var bot botTurn
		if isIntegration {
			bot = c.prepareIntegrationTurn(ctx, thread, persona, execTarget, effectiveCwd, l.turnRecord.TurnIndex, fleetSnap, effectiveAPIURL, botCheckout)
		} else {
			bot = c.prepareBotTurn(ctx, thread, execTarget, effectiveCwd, l.turnRecord.TurnIndex, fleetSnap, effectiveAPIURL, input.Message, botCheckout, wsPeople, wsSenderName)
		}
		brief = bot.brief
		prompt = bot.promptPrefix + prompt
	} else {
		briefOpts := WorkspaceBriefOptions{}
		if strings.TrimSpace(thread.CaptainID) != "" && strings.TrimSpace(thread.WorktreePath) != "" && strings.TrimSpace(thread.Branch) != "" {
			briefOpts.Stacked = c.isBranchInStack(ctx, execTarget, thread.WorktreePath, thread.Branch)
		}
		brief = BuildWorkspaceCLIBriefWithOptions(thread, effectiveAPIURL, briefOpts)
	}
	if strings.TrimSpace(brief) != "" {
		if strings.TrimSpace(systemInstructions) != "" {
			systemInstructions = strings.TrimSpace(systemInstructions) + "\n\n" + brief
		} else {
			systemInstructions = brief
		}
	}
	for _, extra := range crewExtras {
		if strings.TrimSpace(extra) != "" {
			systemInstructions = strings.TrimSpace(systemInstructions) + "\n\n" + strings.TrimSpace(extra)
		}
	}
	if readOnly {
		systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + harness.ReadOnlySideThreadNote)
		if cloud != nil {
			systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + CloudSideThreadNote)
			if cloud.folderMode && cloud.folderBrief != "" {
				systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + cloud.folderBrief)
			}
			if cloud.codeNote != "" {
				systemInstructions = strings.TrimSpace(systemInstructions + "\n" + cloud.codeNote)
			}
		}
	} else {
		systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + CommitAttributionNote)
		if cloud != nil {
			switch {
			case cloud.folderMode && cloud.folderBrief != "":
				systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + cloud.folderBrief)
			case cloud.gitImported:
				systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + CloudImportedGitNote)
			default:
				systemInstructions = strings.TrimSpace(systemInstructions + "\n\n" + CloudPushNote)
			}
			if cloud.codeNote != "" {
				// No code in the sandbox: say why, once, so the agent tells the user instead of
				// guessing (TON-209).
				systemInstructions = strings.TrimSpace(systemInstructions + "\n" + cloud.codeNote)
			}
		}
	}

	resumeAt := strings.TrimSpace(thread.ResumeSessionAt)
	forkOnResume := resumeAt != "" && strings.TrimSpace(thread.HarnessSessionID) != ""
	turnRecord := l.turnRecord
	norm := l.norm

	harnessAttachments, hydErr := c.hydrateAttachmentsForHarness(ctx, thread, execTarget, input.Attachments)
	if hydErr != nil {
		c.failLaunch(l, "invalid_attachment", hydErr)
		return
	}

	if cloud != nil {
		if dir := sandboxDriveDir(cloud); dir != "" {
			if _, ok := c.driveCaptainForSync(ctx, thread); ok {
				if extraEnv == nil {
					extraEnv = map[string]string{}
				}
				extraEnv["TON618_DRIVE_DIR"] = dir
			}
		}
	}
	c.evictWarmForOtherUser(thread, actingUserID)
	turnReq := harness.TurnRequest{
		ThreadID:           thread.ID,
		TurnID:             turnRecord.ID,
		TargetID:           thread.TargetID,
		Prompt:             prompt,
		Attachments:        harnessAttachments,
		Mode:               mode,
		ReadOnly:           readOnly,
		AutoProceedPlans:   autoProceedPlans(thread),
		Model:              thread.ModelKey,
		RouteKind:          routeInfo.RouteKind,
		RouteMeta:          routeInfo.Meta,
		Effort:             thread.Effort,
		FastMode:           thread.FastMode,
		Cwd:                effectiveCwd,
		ExtraDirs:          folders.Dirs(),
		ProviderSessionID:  thread.HarnessSessionID,
		ResumeSessionAt:    resumeAt,
		ForkSession:        forkOnResume,
		SystemInstructions: systemInstructions,
		MCPServers:         mcpServers,
		PermissionMode:     thread.PermissionMode,
		ExtraEnv:           extraEnv,
		UsageBaseline:      c.loadUsageBaseline(ctx, thread),
	}

	// Conversation continuity (TON-141). The harness's own session holds the full
	// conversation; prefer it. When the thread moved to another machine on the same harness,
	// move its session file over so the harness resumes natively. When there is no session to
	// resume (another agent or model, a lost file), carry the transcript into the new session.
	carry := c.prepareCarryover(ctx, &thread, execTarget, &turnReq, turnRecord, norm)
	// A side thread's first turn starts with its parent's conversation (TON-163).
	if readOnly && carry.prefix == "" && strings.TrimSpace(thread.HarnessSessionID) == "" {
		carry.prefix = c.parentCarryoverPrefix(ctx, thread, turnRecord.ID, turnReq.RouteMeta.ContextWindow, norm)
	}
	turnReq.Prompt = carry.prefix + turnReq.Prompt
	turnReq.ResumeFallback = carry.fallback
	l.m.carried.Store(carry.carried)

	if ctx.Err() != nil {
		c.failLaunch(l, "", nil)
		return
	}
	makeCallbacks := func(suppressMissingSessionErr bool) harness.Callbacks {
		return harness.Callbacks{
			OnEvent: func(ev protocol.StreamEvent) {
				if ev.Type == "error" && (ev.Message != "" || ev.Code != "") {
					if suppressMissingSessionErr && isMissingProviderSessionError(ev.Message) && !norm.HasVisibleOutput() {
						return
					}
					classified := c.classifyErrorForTurn(context.Background(), thread, turnRecord.ID, turnReq, l.m, ev.Code, ev.Message)
					ev.Code = classified.Code
					ev.Message = classified.Message
				}
				if ev.Type == "turn_steered" {
					if ev.Source == nil {
						ev.Source = l.m.steerSource(ev.SteerID, ev.MergedSteerIDs)
					}
					if ev.Intent == "" {
						ev.Intent = l.m.steerIntent(ev.SteerID, ev.MergedSteerIDs)
					}
					if len(ev.Attachments) > 0 {
						ev.Attachments = compactBlobAttachmentsForEvent(thread.ID, ev.Attachments)
					}
				}
				_, _ = norm.Emit(context.Background(), ev)
				if ev.Type == "plan_proposed" && ev.Status != string(protocol.PlanProceeding) && ev.PlanID != "" {
					l.m.heldPlanID.Store(ev.PlanID)
				}
				if ev.Type == "plan_proposed" && ev.Status != string(protocol.PlanProceeding) &&
					!thread.IsCaptain && strings.TrimSpace(thread.CaptainID) != "" {
					sum := strings.TrimSpace(ev.Title)
					if sum == "" {
						sum = strings.TrimSpace(ev.Overview)
					}
					if sum == "" {
						sum = "Plan proposed for review"
					}
					c.maybeNotifyCaptainCrewEvent(context.Background(), thread, "plan_proposed", sum)
				}
			},
			OnSessionID: func(sessionID string) {
				c.persistSessionID(context.Background(), thread.ID, sessionID)
			},
			OnApproval: func(cbCtx context.Context, req harness.ApprovalRequest) (string, error) {
				if readOnly {
					// Second line of defence for side threads (TON-163): whatever the harness
					// asks to do beyond reading is refused, never shown for approval.
					return string(protocol.ApprovalDecisionDeny), nil
				}
				return c.handleApprovalCallback(cbCtx, thread.ID, turnRecord.ID, norm, req)
			},
			OnQuestion: func(cbCtx context.Context, req harness.QuestionRequest) (map[string][]string, bool, error) {
				if readOnly {
					// A side thread asks in its reply: no question tray beside the main one.
					return nil, true, nil
				}
				return c.handleQuestionCallback(cbCtx, thread.ID, turnRecord.ID, norm, req)
			},
			LookupTask: func(id, title string) *protocol.BackgroundTask {
				return c.lookupThreadTask(context.Background(), thread.ID, id, title)
			},
			UpdatePriorTask: func(task protocol.BackgroundTask, ev protocol.StreamEvent) {
				c.updatePriorTask(context.Background(), thread.ID, task, ev)
			},
		}
	}
	harnessStart := time.Now()
	active, err := l.runner.StartTurn(ctx, execTarget, turnReq, makeCallbacks(strings.TrimSpace(turnReq.ProviderSessionID) != ""))
	if err != nil {
		if ctx.Err() != nil {
			c.failLaunch(l, "", nil)
			return
		}
		startErr := fmt.Errorf("start harness turn: %w", err)
		c.failLaunch(l, classifyLaunchFailure(tgtCfg.MachineID != "", "start_turn_failed", startErr), startErr)
		return
	}

	res.addSpan("harness.start", harnessStart, nil, map[string]any{"harness": string(thread.Harness), "targetKind": string(tgtCfg.Kind)})
	c.mu.Lock()
	l.m.active = active
	l.m.execTarget = execTarget
	c.mu.Unlock()
	l.m.markLaunched()
	if ctx.Err() != nil {
		// Cancelled while the process was starting: stop it; finishTurn records the outcome.
		_ = active.Cancel(context.Background())
	}

	if l.shouldAutoTitle && strings.TrimSpace(input.Message) != "" {
		go c.autoTitleAsync(thread, execTarget, turnReq, active, input.Message)
	}

	if cloud != nil && !readOnly {
		// Nothing may live only in a sandbox: sync Captain Drive artifacts and push the thread's
		// branch when the turn ends, while the sandbox is still held (finishTurn runs it before
		// releasing resources, on its own timeout; the shared release context is short). Side
		// threads are read-only and never sync or push.
		pushThread, pushCwd := thread, effectiveCwd
		l.m.beforeRelease = func() {
			c.syncCloudDriveTurnEnd(cloud, pushThread)
			c.pushCloudBranch(cloud, pushThread, pushCwd)
		}
	}
	c.finishTurn(ctx, l.m, l.runner, makeCallbacks, thread, turnRecord, execTarget, effectiveCwd, turnReq)
}

func (c *Coordinator) loadCrewRulesFromBot(
	ctx context.Context,
	bot protocol.Thread,
	crewTargetID string,
	crewExecTarget target.ExecutionTarget,
) string {
	home := strings.TrimSpace(bot.BotHome)
	if home == "" {
		return ""
	}
	botExec := crewExecTarget
	if bot.TargetID != crewTargetID || botExec == nil {
		tgtCfg, err := c.store.GetTarget(ctx, bot.TargetID)
		if err != nil {
			return ""
		}
		rt, err := c.resolveThreadNode(ctx, bot, tgtCfg.NodeID)
		if err != nil {
			return ""
		}
		built, err := rt.Target(tgtCfg)
		if err != nil {
			return ""
		}
		botExec = built
	}
	if botExec == nil {
		return ""
	}
	readCtx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	content, found, err := bothome.ReadFile(readCtx, botExec, home, bothome.CrewRulesFile)
	if err != nil || !found {
		return ""
	}
	trimmed := strings.TrimSpace(content)
	if trimmed == "" || trimmed == strings.TrimSpace(bothome.CrewRulesSeed) {
		return ""
	}
	return trimmed
}

// SendResult is the outcome of SendOrSteer: either a new turn was started (Turn set) or the
// message was routed into the already-running turn as a steer (Steer set).
type SendResult struct {
	Turn  *protocol.TurnRecord
	Steer *protocol.SteerReceipt
}

// SendOrSteer starts a turn, or, when a live turn on the thread can still accept input (e.g. a
// Claude Code session waiting on background subagents after an intermediate `result`), delivers
// the message to it as a steer instead of failing with ErrTurnAlreadyActive. Steering never
// changes the thread's plan mode or other settings. A turn that is still launching (worktree,
// process start) is waited for briefly so the message steers it once it is live.
// ErrTurnAlreadyActive is returned only when the active turn cannot take input (its input
// stream has closed and it does not finish in time).
func (c *Coordinator) SendOrSteer(ctx context.Context, threadID string, input StartTurnInput) (SendResult, error) {
	// A steer reaches the live harness on the device just like a new turn (TON-120).
	if strings.TrimSpace(input.UserID) != "" && c.senderDeviceCheckFn() != nil {
		thread, err := c.store.GetThread(ctx, threadID)
		if err != nil {
			return SendResult{}, err
		}
		if err := c.checkSenderDevice(ctx, thread, input); err != nil {
			return SendResult{}, err
		}
	}
	// A live turn that acts as another user takes no input from this sender (TON-107).
	if err := c.checkTurnInput(threadID, input.UserID); err != nil {
		return SendResult{}, err
	}
	steerCtx := WithSteerIntent(WithSender(ctx, input.UserID), input.Intent)
	// Resolved here so a message queued while the turn prepares carries them too (TON-186).
	input.Attachments = c.withTypedMentionsFor(ctx, threadID, input.UserID, input.Message, input.Attachments)
	if receipt, ok := c.queueWhilePreparing(threadID, input.UserID, input.Message, input.Attachments, input.Source, input.Intent); ok {
		return SendResult{Steer: &receipt}, nil
	}
	for attempt := 0; attempt < 2; attempt++ {
		if c.canSteer(ctx, threadID) {
			receipt, err := c.SteerTurnFrom(steerCtx, threadID, input.Message, input.Attachments, input.Source)
			if err == nil {
				if !input.AutoWake && c.crewWaker != nil {
					c.crewWaker.ResetBot(threadID)
				}
				return SendResult{Steer: &receipt}, nil
			}
			if !errors.Is(err, ErrNoActiveTurn) {
				return SendResult{}, err
			}
			// The turn finished or closed its input meanwhile: fall through to a normal start.
			if waitErr := c.waitTurnSettled(ctx, threadID, 3*time.Second); waitErr != nil {
				return SendResult{}, ErrTurnAlreadyActive
			}
		}
		rec, err := c.StartTurn(ctx, threadID, input)
		if err == nil {
			return SendResult{Turn: &rec}, nil
		}
		if !errors.Is(err, ErrTurnAlreadyActive) {
			return SendResult{}, err
		}
		// A concurrent POST /turns won the active slot; loop once so canSteer waits for
		// its launch and routes this message as a steer instead of returning 409 (unless that
		// turn acts as someone else).
		if gErr := c.checkTurnInput(threadID, input.UserID); gErr != nil {
			return SendResult{}, gErr
		}
	}
	return SendResult{}, ErrTurnAlreadyActive
}

// harnessTurn reads m.active under the coordinator lock (it is set by the async launch).
func (c *Coordinator) harnessTurn(m *managedTurn) harness.ActiveTurn {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return m.active
}

// launchWait bounds how long a send waits for a launching turn to start its harness.
const launchWait = 30 * time.Second

// liveTurn returns the thread's managed turn and its harness turn, waiting for an in-progress
// launch to finish (up to launchWait). active is nil when there is no turn or it never started.
func (c *Coordinator) liveTurn(ctx context.Context, threadID string) (*managedTurn, harness.ActiveTurn) {
	c.mu.RLock()
	m, ok := c.active[threadID]
	var active harness.ActiveTurn
	if ok {
		active = m.active
	}
	c.mu.RUnlock()
	if !ok {
		return nil, nil
	}
	if active == nil && m.launched != nil {
		timer := time.NewTimer(launchWait)
		select {
		case <-m.launched:
		case <-m.done:
		case <-ctx.Done():
		case <-timer.C:
		}
		timer.Stop()
		c.mu.RLock()
		active = m.active
		c.mu.RUnlock()
	}
	return m, active
}

// canSteer reports whether threadID has a live harness turn that accepts steering input.
func (c *Coordinator) canSteer(ctx context.Context, threadID string) bool {
	_, active := c.liveTurn(ctx, threadID)
	if active == nil {
		if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
			return true
		}
		return false
	}
	if _, ok := active.(harness.SteerableTurn); !ok {
		return false
	}
	if in, ok := active.(harness.InputStateReporter); ok && !in.AcceptsInput() {
		return false
	}
	return true
}

// waitTurnSettled waits briefly for a finishing turn to release the thread slot.
func (c *Coordinator) waitTurnSettled(ctx context.Context, threadID string, max time.Duration) error {
	waitCtx, cancel := context.WithTimeout(ctx, max)
	defer cancel()
	return c.WaitThreadIdle(waitCtx, threadID)
}

func (c *Coordinator) finishTurn(
	turnCtx context.Context,
	m *managedTurn,
	runner harness.Runner,
	makeCallbacks func(suppressMissingSessionErr bool) harness.Callbacks,
	thread protocol.Thread,
	turnRecord protocol.TurnRecord,
	execTarget target.ExecutionTarget,
	effectiveCwd string,
	turnReq harness.TurnRequest,
) {
	finalStatus, finalErr := "completed", ""
	wakeStatus, wakeSummary := "", ""
	completedStatus := protocol.TurnStatusCompleted
	completedText := ""
	defer func() {
		if m.beforeRelease != nil {
			m.beforeRelease()
		}
		m.res.release(finalStatus, finalErr)
		m.cancelCtx()
		c.mu.Lock()
		if c.active[thread.ID] == m {
			delete(c.active, thread.ID)
		}
		c.mu.Unlock()
		// Enqueue any crew-to-bot wake BEFORE closing m.done so WaitAllIdle (used by hot-reload
		// drain) can never wake up and exit before FlushPendingCrewWakes sees this wake event.
		if wakeStatus != "" && !m.shutdown.Load() && !thread.IsCaptain && strings.TrimSpace(thread.CaptainID) != "" {
			latestThread := thread
			if fresh, err := c.store.GetThread(context.Background(), thread.ID); err == nil {
				latestThread = fresh
			}
			c.maybeNotifyCaptainCrewEvent(context.Background(), latestThread, wakeStatus, wakeSummary)
		}
		close(m.done)
		c.cfgMu.RLock()
		onFin := c.onTurnFinished
		onComp := c.onTurnCompleted
		c.cfgMu.RUnlock()
		if onFin != nil {
			onFin(thread.ID)
		}
		if onComp != nil && !m.shutdown.Load() {
			tr := turnRecord
			if tr.ErrorMessage == "" && finalErr != "" {
				tr.ErrorMessage = finalErr
			}
			onComp(thread, tr, completedStatus, completedText, m.allSteerSources())
		}
		// Members who wrote while this turn ran are next (TON-228).
		if !m.shutdown.Load() {
			c.afterWorkstreamTurn(thread)
		}
	}()

	outcome, waitErr := c.harnessTurn(m).Wait()
	if outcome == nil {
		outcome = &harness.TurnOutcome{}
		if waitErr != nil {
			outcome.ErrorCode = "wait_error"
			outcome.ErrorMessage = waitErr.Error()
		}
	}

	ctx := context.Background()

	// Self-heal stale native provider sessions (e.g. after a cloud container recreate, snapshot
	// restore, or working-directory change): clear the dead HarnessSessionID and transparently
	// retry once in a fresh session with a concise prior-conversation summary.
	if strings.TrimSpace(turnReq.ProviderSessionID) != "" &&
		!outcome.Cancelled && !m.planDecided.Load() &&
		isMissingProviderSessionError(outcome.ErrorMessage) {
		log.Printf("turn %s (thread %s): provider session %q not found on runtime; clearing stale session ID",
			turnRecord.ID, thread.ID, turnReq.ProviderSessionID)
		_ = c.store.UpdateThreadSessionID(ctx, thread.ID, "", true)
		thread.HarnessSessionID = ""
		thread.ResumeSessionAt = ""

		if runner != nil && makeCallbacks != nil && turnCtx.Err() == nil && !m.normalizer.HasVisibleOutput() {
			retryReq := turnReq
			retryReq.ProviderSessionID = ""
			retryReq.ResumeSessionAt = ""
			retryReq.ForkSession = false
			retryReq.ResumeFallback = nil
			// The session file is gone: carry the conversation into the fresh session
			// (unless this turn already carried it over) (TON-141).
			if !m.carried.Load() {
				retryReq.Prompt = c.carryoverPrefix(WithSender(ctx, strings.TrimSpace(turnRecord.UserID)), thread, turnRecord.ID, turnReq.RouteMeta.ContextWindow, carryoverReasonLost, m.normalizer) + retryReq.Prompt
			}
			if retryActive, retryErr := runner.StartTurn(turnCtx, execTarget, retryReq, makeCallbacks(false)); retryErr == nil {
				c.mu.Lock()
				m.active = retryActive
				c.mu.Unlock()
				if turnCtx.Err() != nil {
					_ = retryActive.Cancel(context.Background())
				}
				turnReq = retryReq
				outcome, waitErr = retryActive.Wait()
				if outcome == nil {
					outcome = &harness.TurnOutcome{}
					if waitErr != nil {
						outcome.ErrorCode = "wait_error"
						outcome.ErrorMessage = waitErr.Error()
					}
				}
			} else {
				log.Printf("turn %s (thread %s): fresh-session retry failed to start: %v", turnRecord.ID, thread.ID, retryErr)
			}
		}
	}

	if thread.IsCaptain {
		c.absorbBotFiles(thread, execTarget)
	} else if persona, ok := c.integrationPersona(ctx, thread); ok {
		c.absorbIntegrationFiles(thread, persona, execTarget)
	}
	if outcome.SessionID != "" {
		c.persistSessionID(ctx, thread.ID, outcome.SessionID)
		c.recordSessionOrigin(ctx, thread, turnReq, outcome.SessionID, turnRecord.ID)
	}
	if outcome.UserMessageID != "" || outcome.AssistantMessageID != "" {
		_ = c.store.UpdateTurnHarnessIDs(ctx, turnRecord.ID, outcome.UserMessageID, outcome.AssistantMessageID)
	}

	m.normalizer.FlushDirty(ctx)

	durMS := time.Since(m.startedAt).Milliseconds()
	completedAt := time.Now().UTC().Format(time.RFC3339Nano)

	m.gwErrMu.Lock()
	gwCode, gwMsg := m.gwErrCode, m.gwErrMessage
	m.gwErrMu.Unlock()
	if gwCode != "" && !outcome.Cancelled {
		outcome.ErrorCode = gwCode
		if gwMsg != "" {
			outcome.ErrorMessage = gwMsg
		} else if outcome.ErrorMessage == "" {
			outcome.ErrorMessage = "Out of credits"
		}
	}

	switch {
	case m.planDecided.Load():
		// The user approved or revised this turn's plan while it was still live; DecidePlan
		// stopped the harness to hand the thread to the next turn. The plan was the turn's
		// result, so it ends as completed. Background work it was still waiting on is moot.
		m.normalizer.FinalizeOpenTasks(ctx, protocol.BackgroundTaskStopped)
		finalUsage := outcome.Usage
		if finalUsage == nil {
			finalUsage = m.normalizer.LastUsage()
		}
		_, _ = c.store.UpdateTurnStatus(ctx, turnRecord.ID, protocol.TurnStatusCompleted, "", "", &durMS)
		_, _ = m.normalizer.Emit(ctx, protocol.StreamEvent{
			Type:        "turn_completed",
			TurnID:      turnRecord.ID,
			CompletedAt: completedAt,
			DurationMS:  &durMS,
			Usage:       finalUsage,
			StopReason:  planDecidedStopReason,
		})
		_ = c.store.UpdateThreadStatus(ctx, thread.ID, protocol.ThreadStatusIdle)

	case outcome.Cancelled:
		finalStatus = "cancelled"
		completedStatus = protocol.TurnStatusCancelled
		code, msg, reason := "", "", "cancelled"
		if m.shutdown.Load() {
			// The server ended it (shutdown, drain cap), not the user: resumable, the next
			// message continues the same native session.
			m.normalizer.InterruptOpenTasks(ctx)
			code, msg, reason = ServerRestartedCode, ServerRestartedMessage, ServerRestartedCode
		} else {
			m.normalizer.FinalizeOpenTasks(ctx, protocol.BackgroundTaskStopped)
		}
		_, _ = c.store.UpdateTurnStatus(ctx, turnRecord.ID, protocol.TurnStatusCancelled, code, msg, &durMS)
		_, _ = m.normalizer.Emit(ctx, protocol.StreamEvent{
			Type:        "turn_cancelled",
			TurnID:      turnRecord.ID,
			Reason:      reason,
			Code:        code,
			Message:     msg,
			CompletedAt: completedAt,
		})
		_ = c.store.UpdateThreadStatus(ctx, thread.ID, protocol.ThreadStatusIdle)

	case outcome.ErrorMessage != "":
		finalStatus, finalErr = "failed", outcome.ErrorMessage
		completedStatus = protocol.TurnStatusFailed
		if !m.shutdown.Load() {
			wakeStatus = "failed"
			wakeSummary = outcome.ErrorMessage
		}
		m.normalizer.InterruptOpenTasks(ctx)
		classified := c.classifyErrorForTurn(ctx, thread, turnRecord.ID, turnReq, m, outcome.ErrorCode, outcome.ErrorMessage)
		_, _ = c.store.UpdateTurnStatus(ctx, turnRecord.ID, protocol.TurnStatusFailed, classified.Code, classified.Message, &durMS)
		_, _ = m.normalizer.Emit(ctx, protocol.StreamEvent{
			Type:        "turn_failed",
			TurnID:      turnRecord.ID,
			Code:        classified.Code,
			Message:     classified.Message,
			CompletedAt: completedAt,
		})
		_ = c.store.UpdateThreadStatus(ctx, thread.ID, protocol.ThreadStatusError)

	default:
		// Capture post-turn git diff snapshot when running in a git repository with changes.
		if effectiveCwd != "" && !turnRecord.PlanMode {
			diffCtx, cancelDiff := context.WithTimeout(ctx, 8*time.Second)
			gitInfo, gitErr := execTarget.GitStatusAndDiff(diffCtx, effectiveCwd)
			cancelDiff()
			if gitErr == nil && gitInfo != nil && gitInfo.IsRepo && len(gitInfo.Diffs) > 0 {
				adds := gitInfo.TotalAdditions
				dels := gitInfo.TotalDeletions
				_, _ = m.normalizer.Emit(ctx, protocol.StreamEvent{
					Type:           "diff_snapshot",
					TurnID:         turnRecord.ID,
					Files:          gitInfo.Diffs,
					TotalAdditions: &adds,
					TotalDeletions: &dels,
				})
			}
		}

		// Plan Mode: ensure a proposed plan block exists and transition thread to awaiting_plan.
		hasProposedPlan := m.normalizer.PlanProposed()
		if turnRecord.PlanMode && !hasProposedPlan {
			hasProposedPlan = c.maybeCaptureImplicitPlan(ctx, m.normalizer, turnRecord.Harness, outcome)
		}

		// Tasks still running when the harness process exited never finished: mark them interrupted
		// (resumable when Claude gave the subagent an agent id) rather than silently stopped.
		m.normalizer.InterruptOpenTasks(ctx)

		finalUsage := outcome.Usage
		if finalUsage == nil {
			finalUsage = m.normalizer.LastUsage()
		}
		_, _ = c.store.UpdateTurnStatus(ctx, turnRecord.ID, protocol.TurnStatusCompleted, "", "", &durMS)
		_, _ = m.normalizer.Emit(ctx, protocol.StreamEvent{
			Type:        "turn_completed",
			TurnID:      turnRecord.ID,
			CompletedAt: completedAt,
			DurationMS:  &durMS,
			Usage:       finalUsage,
			StopReason:  outcome.StopReason,
		})

		nextThreadStatus := protocol.ThreadStatusIdle
		if hasProposedPlan {
			nextThreadStatus = protocol.ThreadStatusAwaitingPlan
		}
		_ = c.store.UpdateThreadStatus(ctx, thread.ID, nextThreadStatus)

		if !m.shutdown.Load() {
			wakeSummary = strings.TrimSpace(outcome.FinalText)
			if wakeSummary == "" {
				wakeSummary = strings.TrimSpace(m.normalizer.AccumulatedText())
			}
			completedText = wakeSummary
			if hasProposedPlan {
				wakeStatus = "plan_proposed"
			} else {
				wakeStatus = "completed"
			}
		}

		// Re-title after the first turn only when the launch-time title attempt didn't run or
		// produced nothing usable (the title is still default). autoTitleAsync also skips a
		// thread whose title is still being generated, so one first turn costs one generation.
		if !thread.IsCaptain && turnRecord.TurnIndex <= 1 && strings.TrimSpace(turnRecord.UserMessage) != "" {
			if latest, err := c.store.GetThread(ctx, thread.ID); err == nil && (latest.TitleSource == "" || latest.TitleSource == "default") {
				go c.autoTitleAsync(latest, execTarget, turnReq, nil, turnRecord.UserMessage)
			}
		}
	}

	c.broadcastThreadSnapshot(ctx, thread.ID)
}

func (c *Coordinator) handleApprovalCallback(
	ctx context.Context,
	threadID, turnID string,
	norm *Normalizer,
	req harness.ApprovalRequest,
) (string, error) {
	approvalID := req.ApprovalID
	if approvalID == "" {
		approvalID = uuid.NewString()
	}
	input := req.Input
	if input == nil {
		input = map[string]any{}
	}

	_, _ = norm.Emit(context.Background(), protocol.StreamEvent{
		Type:       "approval_requested",
		TurnID:     turnID,
		BlockID:    "approval-" + approvalID,
		ApprovalID: approvalID,
		CallID:     req.CallID,
		ToolName:   req.ToolName,
		Reason:     req.Reason,
		Input:      input,
	})
	_ = c.store.UpdateThreadStatus(context.Background(), threadID, protocol.ThreadStatusAwaitingApproval)
	c.broadcastThreadSnapshot(context.Background(), threadID)
	if th, thErr := c.store.GetThread(context.Background(), threadID); thErr == nil && !th.IsCaptain && strings.TrimSpace(th.CaptainID) != "" {
		sum := "Approval requested"
		if tool := strings.TrimSpace(req.ToolName); tool != "" {
			sum = "Approval requested for " + tool
		}
		if reason := strings.TrimSpace(req.Reason); reason != "" {
			sum += ": " + reason
		}
		c.maybeNotifyCaptainCrewEvent(context.Background(), th, "approval_requested", sum)
	}

	res, err := c.interactions.WaitApproval(ctx, threadID, turnID, approvalID, req.CallID, req.ToolName)
	if err != nil {
		return string(protocol.ApprovalDecisionDeny), err
	}

	var status protocol.ApprovalStatus
	switch res.Decision {
	case protocol.ApprovalDecisionApprove:
		status = protocol.ApprovalApproved
	case protocol.ApprovalDecisionApproveForSession:
		status = protocol.ApprovalApprovedForSession
	default:
		status = protocol.ApprovalDenied
	}

	bg := context.Background()
	_, _ = norm.Emit(bg, protocol.StreamEvent{
		Type:       "approval_resolved",
		TurnID:     turnID,
		BlockID:    "approval-" + approvalID,
		ApprovalID: approvalID,
		CallID:     req.CallID,
		Status:     string(status),
		Decision:   res.Decision,
	})
	c.restoreRunningThreadStatus(bg, threadID)
	return string(res.Decision), nil
}

func (c *Coordinator) handleQuestionCallback(
	ctx context.Context,
	threadID, turnID string,
	norm *Normalizer,
	req harness.QuestionRequest,
) (map[string][]string, bool, error) {
	questionID := req.QuestionID
	if questionID == "" {
		questionID = uuid.NewString()
	}

	_, _ = norm.Emit(context.Background(), protocol.StreamEvent{
		Type:       "question_requested",
		TurnID:     turnID,
		BlockID:    "question-" + questionID,
		QuestionID: questionID,
		Questions:  req.Questions,
	})
	_ = c.store.UpdateThreadStatus(context.Background(), threadID, protocol.ThreadStatusAwaitingQuestion)
	c.broadcastThreadSnapshot(context.Background(), threadID)
	if th, thErr := c.store.GetThread(context.Background(), threadID); thErr == nil && !th.IsCaptain && strings.TrimSpace(th.CaptainID) != "" {
		sum := "Question requested"
		if len(req.Questions) > 0 && strings.TrimSpace(req.Questions[0].Prompt) != "" {
			sum = strings.TrimSpace(req.Questions[0].Prompt)
		}
		c.maybeNotifyCaptainCrewEvent(context.Background(), th, "question_requested", sum)
	}

	res, err := c.interactions.WaitQuestion(ctx, threadID, turnID, questionID)
	if err != nil {
		bg := context.Background()
		_, _ = norm.Emit(bg, protocol.StreamEvent{
			Type:       "question_answered",
			TurnID:     turnID,
			BlockID:    "question-" + questionID,
			QuestionID: questionID,
			Status:     string(protocol.QuestionSkipped),
		})
		return nil, true, err
	}

	status := protocol.QuestionAnswered
	if res.Skipped {
		status = protocol.QuestionSkipped
	}
	bg := context.Background()
	_, _ = norm.Emit(bg, protocol.StreamEvent{
		Type:       "question_answered",
		TurnID:     turnID,
		BlockID:    "question-" + questionID,
		QuestionID: questionID,
		Status:     string(status),
		Answers:    res.Raw,
	})
	c.restoreRunningThreadStatus(bg, threadID)
	return res.Answers, res.Skipped, nil
}

func (c *Coordinator) restoreRunningThreadStatus(ctx context.Context, threadID string) {
	hasApp, hasQ := c.interactions.HasPendingForThread(threadID)
	nextStatus := protocol.ThreadStatusRunning
	if hasApp {
		nextStatus = protocol.ThreadStatusAwaitingApproval
	} else if hasQ {
		nextStatus = protocol.ThreadStatusAwaitingQuestion
	}
	_ = c.store.UpdateThreadStatus(ctx, threadID, nextStatus)
	c.broadcastThreadSnapshot(ctx, threadID)
}

// CancelTurn gracefully stops the currently active turn on threadID.
func (c *Coordinator) CancelTurn(ctx context.Context, threadID string) error {
	c.mu.RLock()
	m, ok := c.active[threadID]
	var active harness.ActiveTurn
	if ok {
		active = m.active
	}
	c.mu.RUnlock()
	if !ok {
		if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
			return p.CancelTurn(ctx, threadID)
		}
		return c.reconcileStuckThread(ctx, threadID)
	}
	// If background subagents or shells are running, interrupt only the main turn so
	// those background tasks keep running (matches Claude Code ESC behaviour).
	if active != nil {
		if interruptible, ok := active.(harness.InterruptibleTurn); ok {
			if keptAlive, err := interruptible.InterruptMain(ctx); err == nil && keptAlive {
				return nil
			}
		}
	}
	// A turn still launching observes the cancelled context and ends with turn_cancelled.
	m.cancelCtx()
	if active != nil {
		return active.Cancel(ctx)
	}
	return nil
}

// ReconcileStaleRunningThread cleans up a thread whose DB status is still `running` even though
// no live turn exists in this coordinator (emits task_completed + turn_cancelled + thread.updated).
func (c *Coordinator) ReconcileStaleRunningThread(ctx context.Context, threadID string) error {
	if c.IsTurnActive(threadID) {
		return nil
	}
	return c.reconcileStuckThread(ctx, threadID)
}

// reconcileStuckThread recovers a thread whose DB status is still active (running / awaiting_*)
// even though no live turn exists in memory. Returns ErrNoActiveTurn if the thread is already idle.
func (c *Coordinator) reconcileStuckThread(ctx context.Context, threadID string) error {
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return ErrNoActiveTurn
	}
	switch thread.Status {
	case protocol.ThreadStatusRunning, protocol.ThreadStatusAwaitingApproval, protocol.ThreadStatusAwaitingQuestion:
	default:
		return ErrNoActiveTurn
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	turnID := strings.TrimSpace(thread.LastTurnID)
	shouldCancelTurn := false
	if turnID != "" {
		if existingTurn, getErr := c.store.GetTurn(ctx, turnID); getErr == nil {
			if existingTurn.Status == protocol.TurnStatusRunning || existingTurn.Status == protocol.TurnStatusQueued {
				shouldCancelTurn = true
				_, _ = c.store.UpdateTurnStatus(ctx, turnID, protocol.TurnStatusCancelled, "cancelled", "Cancelled stale turn", nil)
			}
		} else {
			shouldCancelTurn = true
			_, _ = c.store.UpdateTurnStatus(ctx, turnID, protocol.TurnStatusCancelled, "cancelled", "Cancelled stale turn", nil)
		}
	}

	if blocks, listErr := c.store.ListBlocks(ctx, threadID); listErr == nil {
		for _, blk := range blocks {
			dirty := false
			var completedTaskEv *protocol.StreamEvent
			switch blk.Kind {
			case protocol.BlockKindTask:
				if blk.Task != nil && (blk.Task.Status == protocol.BackgroundTaskRunning || blk.Task.Status == protocol.BackgroundTaskWaiting) {
					blk.Task.Status = protocol.BackgroundTaskStopped
					blk.Task.LiveActivity = ""
					blk.Task.CompletedAt = now
					blk.Status = string(protocol.BackgroundTaskStopped)
					blk.CompletedAt = now
					blk.UpdatedAt = now
					dirty = true
					completedTaskEv = &protocol.StreamEvent{
						Type:        "task_completed",
						TurnID:      blk.TurnID,
						BlockID:     blk.ID,
						TaskID:      blk.Task.ID,
						CallID:      blk.Task.CallID,
						Status:      string(protocol.BackgroundTaskStopped),
						CompletedAt: now,
					}
				}
			case protocol.BlockKindToolCall:
				if blk.Status == string(protocol.ToolCallRunning) {
					blk.Status = string(protocol.ToolCallCancelled)
					blk.CompletedAt = now
					blk.UpdatedAt = now
					dirty = true
				}
			case protocol.BlockKindApproval:
				if blk.Status == string(protocol.ApprovalPending) {
					blk.Status = string(protocol.ApprovalExpired)
					blk.UpdatedAt = now
					dirty = true
				}
			case protocol.BlockKindQuestion:
				if blk.Status == string(protocol.QuestionPending) {
					blk.Status = string(protocol.QuestionSkipped)
					blk.UpdatedAt = now
					dirty = true
				}
			}
			if dirty {
				_, _ = c.store.UpsertBlock(ctx, blk)
				if completedTaskEv != nil {
					if rec, appErr := c.store.AppendEvent(ctx, threadID, blk.TurnID, completedTaskEv.Type, *completedTaskEv); appErr == nil && c.broadcaster != nil {
						c.broadcaster.BroadcastThreadEvent(rec)
					}
				}
			}
		}
	}

	if shouldCancelTurn && turnID != "" {
		ev := protocol.StreamEvent{
			Type:        "turn_cancelled",
			TurnID:      turnID,
			Reason:      "cancelled",
			CompletedAt: now,
		}
		if rec, appErr := c.store.AppendEvent(ctx, threadID, turnID, ev.Type, ev); appErr == nil && c.broadcaster != nil {
			c.broadcaster.BroadcastThreadEvent(rec)
		}
	}
	_ = c.store.UpdateThreadStatus(ctx, threadID, protocol.ThreadStatusIdle)
	c.broadcastThreadSnapshot(ctx, threadID)
	return nil
}

// StopTask stops an individual background task / subagent / monitor on threadID,
// forwarding a stop request to the active harness when supported and persisting a
// `task_completed` event with status `"stopped"`.
func (c *Coordinator) StopTask(ctx context.Context, threadID, taskID string) error {
	taskID = strings.TrimSpace(taskID)
	if taskID == "" {
		return errors.New("taskId is required")
	}

	c.mu.RLock()
	m, hasActive := c.active[threadID]
	var activeTurnID string
	var norm *Normalizer
	if hasActive && m != nil {
		activeTurnID, norm = m.turnID, m.normalizer
	}
	c.mu.RUnlock()

	if hasActive && m != nil {
		if active := c.harnessTurn(m); active != nil {
			if stopper, ok := active.(harness.TaskStopper); ok {
				_ = stopper.StopTask(ctx, taskID)
			}
		}
		if norm != nil {
			_, err := norm.Emit(ctx, protocol.StreamEvent{
				Type:        "task_completed",
				TurnID:      activeTurnID,
				BlockID:     "task-" + taskID,
				TaskID:      taskID,
				Status:      string(protocol.BackgroundTaskStopped),
				Summary:     "Stopped by user",
				CompletedAt: time.Now().UTC().Format(time.RFC3339Nano),
			})
			return err
		}
	} else if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
		return p.StopTask(ctx, threadID, taskID)
	}

	// No active turn: update any persisted running task block directly and emit task_completed.
	blocks, err := c.store.ListBlocks(ctx, threadID)
	if err != nil {
		return err
	}
	for _, blk := range blocks {
		if blk.Kind != protocol.BlockKindTask || blk.Task == nil {
			continue
		}
		if blk.Task.ID != taskID && blk.ID != "task-"+taskID && blk.ID != taskID {
			continue
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		blk.Task.Status = protocol.BackgroundTaskStopped
		blk.Task.LiveActivity = ""
		blk.Task.CompletedAt = now
		if blk.Task.Summary == "" {
			blk.Task.Summary = "Stopped by user"
		}
		blk.Status = string(protocol.BackgroundTaskStopped)
		blk.CompletedAt = now
		blk.UpdatedAt = now
		if _, err := c.store.UpsertBlock(ctx, blk); err != nil {
			return err
		}
		ev := protocol.StreamEvent{
			Type:        "task_completed",
			TurnID:      blk.TurnID,
			BlockID:     blk.ID,
			TaskID:      blk.Task.ID,
			CallID:      blk.Task.CallID,
			Status:      string(protocol.BackgroundTaskStopped),
			Summary:     blk.Task.Summary,
			CompletedAt: now,
		}
		rec, err := c.store.AppendEvent(ctx, threadID, blk.TurnID, ev.Type, ev)
		if err != nil {
			return err
		}
		if c.broadcaster != nil {
			c.broadcaster.BroadcastThreadEvent(rec)
		}
		return nil
	}

	return ErrTaskNotFound
}

// SteerTurn injects follow-up guidance into an active turn (compat helper for WS `turn.steer`).
func (c *Coordinator) SteerTurn(ctx context.Context, threadID, text string) error {
	_, err := c.SteerTurnWithAttachments(ctx, threadID, text, nil)
	return err
}

// SteerTurnWithAttachments injects a mid-turn steering message with optional image/file attachments,
// returning a SteerReceipt {steerId, turnId, status}. Harnesses supporting deferred consumption
// (Claude Code, OpenCode) emit `turn_steered` with `steerId` when the harness actually consumes the message;
// simpler harnesses fall back to immediate delivery.
func isClosedInputErr(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, harness.ErrTurnClosing) ||
		errors.Is(err, os.ErrClosed) ||
		errors.Is(err, io.ErrClosedPipe) ||
		errors.Is(err, syscall.EPIPE) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "stdin closed") ||
		strings.Contains(msg, "broken pipe") ||
		strings.Contains(msg, "file already closed")
}

func (c *Coordinator) SteerTurnWithAttachments(ctx context.Context, threadID, text string, attachments []protocol.TurnAttachment) (protocol.SteerReceipt, error) {
	return c.SteerTurnFrom(ctx, threadID, text, attachments, nil)
}

// SteerTurnFrom is SteerTurnWithAttachments with the steer's sender recorded (nil = the owner),
// so its steer block shows who sent it. A steer forwarded to a draining older server keeps its
// text header but loses the structured source; the UI falls back to parsing that header.
func (c *Coordinator) SteerTurnFrom(ctx context.Context, threadID, text string, attachments []protocol.TurnAttachment, source *protocol.MessageSource) (protocol.SteerReceipt, error) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" && len(attachments) == 0 {
		return protocol.SteerReceipt{}, errors.New("steer text is required")
	}
	if err := harness.ValidateAttachments(attachments); err != nil {
		return protocol.SteerReceipt{}, err
	}
	// Steers run inside the live turn, with its user's route and token (TON-107).
	sender := SenderFrom(ctx)
	if err := c.checkTurnInput(threadID, sender); err != nil {
		return protocol.SteerReceipt{}, err
	}
	attachments = c.withTypedMentionsFor(ctx, threadID, sender, trimmed, attachments)
	intent := steerIntentFrom(ctx)
	if receipt, ok := c.queueWhilePreparing(threadID, sender, trimmed, attachments, source, intent); ok {
		return receipt, nil
	}
	m, active := c.liveTurn(ctx, threadID)
	if m != nil && !inputAllowed(m.actingUser, sender) {
		return protocol.SteerReceipt{}, ErrTurnOwnerOnly // another member's turn started meanwhile
	}
	if active == nil {
		if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
			// The turn lives on a draining older server process (hot reload). It may predate
			// uploaded attachments and would base64-decode a blob reference, so send it the image
			// bytes inline (TON-87).
			peerAtts, err := c.hydrateForThread(ctx, threadID, nil, attachments)
			if err != nil {
				return protocol.SteerReceipt{}, err
			}
			return p.SteerTurn(ctx, threadID, trimmed, peerAtts)
		}
		return protocol.SteerReceipt{}, ErrNoActiveTurn
	}

	steerID := uuid.NewString()
	// Record before handing it to the harness: it may consume the steer and emit turn_steered
	// before SteerWithOptions returns. Roll back if steering fails before the harness accepts it.
	m.rememberSteerSource(steerID, source)
	m.rememberSteerIntent(steerID, intent)
	steerAccepted := false
	defer func() {
		if !steerAccepted {
			m.forgetSteerSource(steerID, source)
		}
	}()
	if steerable, ok := active.(harness.SteerableTurn); ok {
		harnessAtts := attachments
		if len(attachments) > 0 {
			c.mu.RLock()
			execTgt := m.execTarget
			c.mu.RUnlock()
			hydrated, hErr := c.hydrateForThread(ctx, threadID, execTgt, attachments)
			if hErr != nil {
				return protocol.SteerReceipt{}, hErr
			}
			harnessAtts = hydrated
		}
		receipt, err := steerable.SteerWithOptions(ctx, harness.SteerInput{
			SteerID:     steerID,
			Text:        trimmed,
			Attachments: harnessAtts,
			FromPerson:  sentByPerson(source),
		})
		if err != nil {
			if isClosedInputErr(err) {
				return protocol.SteerReceipt{}, ErrNoActiveTurn
			}
			return protocol.SteerReceipt{}, err
		}
		steerAccepted = true
		status := receipt.Status
		if status == "" {
			status = "queued"
		}
		sid := receipt.SteerID
		if sid == "" {
			sid = steerID
		}
		if sid != steerID {
			m.rememberSteerSource(sid, source)
			m.rememberSteerIntent(sid, intent)
		}
		return protocol.SteerReceipt{
			SteerID: sid,
			TurnID:  m.turnID,
			Status:  status,
		}, nil
	}

	if err := active.Steer(ctx, trimmed); err != nil {
		if isClosedInputErr(err) {
			return protocol.SteerReceipt{}, ErrNoActiveTurn
		}
		return protocol.SteerReceipt{}, err
	}
	steerAccepted = true
	if m.normalizer != nil {
		_, _ = m.normalizer.Emit(context.Background(), protocol.StreamEvent{
			Type:        "turn_steered",
			TurnID:      m.turnID,
			SteerID:     steerID,
			Text:        trimmed,
			SteerText:   trimmed,
			Attachments: compactBlobAttachmentsForEvent(threadID, attachments),
			Source:      source,
			Intent:      intent,
			TS:          time.Now().UTC().Format(time.RFC3339Nano),
		})
	}
	return protocol.SteerReceipt{
		SteerID: steerID,
		TurnID:  m.turnID,
		Status:  "delivered",
	}, nil
}

// sentByPerson: the owner (nil source) or a person reaching a bot through Lark or GitHub, as
// opposed to another agent thread or a server notice.
func sentByPerson(source *protocol.MessageSource) bool {
	return source == nil || source.Kind == protocol.MessageSourceConnector
}

// CancelSteer withdraws a previously queued steer message before the harness consumes it
// and emits `steer_cancelled` on the thread event stream.
func (c *Coordinator) CancelSteer(ctx context.Context, threadID, steerID string) error {
	steerID = strings.TrimSpace(steerID)
	if steerID == "" {
		return harness.ErrSteerNotFound
	}
	c.mu.RLock()
	launching := c.active[threadID]
	c.mu.RUnlock()
	if launching.cancelPending(steerID) {
		return nil
	}
	m, active := c.liveTurn(ctx, threadID)
	if active == nil {
		if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
			return p.CancelSteer(ctx, threadID, steerID)
		}
		return ErrNoActiveTurn
	}
	steerable, ok := active.(harness.SteerableTurn)
	if !ok {
		return harness.ErrSteerAlreadyDelivered
	}
	if err := steerable.CancelSteer(ctx, steerID); err != nil {
		return err
	}
	if m.normalizer != nil {
		_, _ = m.normalizer.Emit(context.Background(), protocol.StreamEvent{
			Type:    "steer_cancelled",
			TurnID:  m.turnID,
			SteerID: steerID,
			TS:      time.Now().UTC().Format(time.RFC3339Nano),
		})
	}
	return nil
}

// RewindTurn removes `turnID` and every subsequent turn (along with their blocks, events, tasks, and usage),
// optionally restores files on disk via harness checkpoints, prepares the harness session to resume/fork at
// the preceding turn, emits `thread_rewound`, and returns the rewound turn's userMessage for composer prefill.
func (c *Coordinator) RewindTurn(ctx context.Context, threadID, turnID string, restoreFiles bool) (protocol.RewindTurnResult, error) {
	if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
		return protocol.RewindTurnResult{}, ErrTurnAlreadyActive
	}
	// Atomically reserve the per-thread active slot so concurrent StartTurn / RewindTurn calls
	// cannot race with harness rewind RPCs or RewindTurnsFrom.
	rewindCtx, cancelRewind := context.WithCancel(ctx)
	placeholder := &managedTurn{
		threadID:  threadID,
		cancelCtx: cancelRewind,
		startedAt: time.Now(),
		done:      make(chan struct{}),
	}
	c.mu.Lock()
	if _, exists := c.active[threadID]; exists {
		c.mu.Unlock()
		cancelRewind()
		return protocol.RewindTurnResult{}, ErrTurnAlreadyActive
	}
	c.active[threadID] = placeholder
	c.mu.Unlock()
	defer func() {
		cancelRewind()
		c.mu.Lock()
		if c.active[threadID] == placeholder {
			delete(c.active, threadID)
		}
		c.mu.Unlock()
		close(placeholder.done)
	}()

	thread, err := c.store.GetThread(rewindCtx, threadID)
	if err != nil {
		return protocol.RewindTurnResult{}, err
	}
	if err := c.checkWorkstreamRewrite(rewindCtx, thread, turnID, SenderFrom(ctx)); err != nil {
		return protocol.RewindTurnResult{}, err
	}

	turns, err := c.store.ListTurns(rewindCtx, threadID)
	if err != nil {
		return protocol.RewindTurnResult{}, fmt.Errorf("list turns for rewind: %w", err)
	}
	targetIdx := -1
	for i := range turns {
		if turns[i].ID == turnID {
			targetIdx = i
			break
		}
	}
	if targetIdx < 0 {
		return protocol.RewindTurnResult{}, ErrTurnNotFound
	}
	targetTurn := turns[targetIdx]
	removedCount := len(turns) - targetIdx
	if removedCount < 1 {
		removedCount = 1
	}
	fromTurnIndex := targetTurn.TurnIndex
	if fromTurnIndex <= 0 {
		fromTurnIndex = targetIdx + 1
	}

	// Find the last surviving turn before targetTurn (if any) to anchor session resume/fork.
	var prevTurn *protocol.TurnRecord
	if targetIdx > 0 {
		cp := turns[targetIdx-1]
		prevTurn = &cp
	}

	// Resolve target & route for optional harness rewind / file restoration.
	execTarget, effectiveCwd, turnReq := c.buildAuxTurnRequest(rewindCtx, thread)

	filesRestored := false
	nextSessionID := thread.HarnessSessionID
	nextResumeAt := ""

	switch thread.Harness {
	case protocol.HarnessClaudeCode:
		if restoreFiles && execTarget != nil && thread.HarnessSessionID != "" && targetTurn.HarnessUserMessageID != "" {
			if ok, rwErr := harness.RewindClaudeFiles(rewindCtx, execTarget, turnReq, targetTurn.HarnessUserMessageID); rwErr == nil && ok {
				filesRestored = true
			}
		}
		if prevTurn == nil {
			// Rewinding to the very first turn starts a brand-new Claude session.
			nextSessionID = ""
			nextResumeAt = ""
		} else if prevTurn.HarnessAssistantMessageID != "" {
			// Next turn will pass `--resume <sid> --resume-session-at <asstUUID> --fork-session`
			// and persist the newly forked session ID.
			nextSessionID = thread.HarnessSessionID
			nextResumeAt = prevTurn.HarnessAssistantMessageID
		} else if prevTurn.HarnessUserMessageID != "" {
			nextSessionID = thread.HarnessSessionID
			nextResumeAt = prevTurn.HarnessUserMessageID
		} else {
			// Legacy turn without recorded message UUID: reset session so stale future context cannot leak.
			nextSessionID = ""
			nextResumeAt = ""
		}

	case protocol.HarnessCodex:
		if prevTurn == nil || execTarget == nil {
			if c.registry != nil && c.registry.Pool() != nil && thread.HarnessSessionID != "" {
				c.registry.Pool().Evict(harness.WarmSessionKey{
					Harness:   protocol.HarnessCodex,
					SessionID: thread.HarnessSessionID,
					TargetID:  thread.TargetID,
				})
			}
			nextSessionID = ""
		} else if thread.HarnessSessionID != "" {
			if newSID, ok := harness.RewindCodexThread(
				rewindCtx,
				c.registry.Pool(),
				execTarget,
				turnReq,
				targetTurn.HarnessUserMessageID,
				prevTurn.HarnessAssistantMessageID,
				removedCount,
			); ok {
				nextSessionID = newSID
			} else {
				// Unsupported on this Codex build: clear session so next turn starts fresh.
				nextSessionID = ""
			}
		}

	case protocol.HarnessOpenCode:
		if prevTurn == nil || execTarget == nil {
			if c.registry != nil && c.registry.Pool() != nil && thread.HarnessSessionID != "" {
				c.registry.Pool().Evict(harness.WarmSessionKey{
					Harness:   protocol.HarnessOpenCode,
					SessionID: thread.HarnessSessionID,
					TargetID:  thread.TargetID,
				})
			}
			nextSessionID = ""
		} else if thread.HarnessSessionID != "" {
			if !harness.RewindOpenCodeSession(rewindCtx, c.registry.Pool(), execTarget, turnReq) {
				nextSessionID = ""
			}
		}
	}
	_ = effectiveCwd

	removedIDs, err := c.store.RewindTurnsFrom(rewindCtx, threadID, fromTurnIndex, &nextSessionID, &nextResumeAt)
	if err != nil {
		return protocol.RewindTurnResult{}, fmt.Errorf("rewind turns from %d: %w", fromTurnIndex, err)
	}

	ev := protocol.StreamEvent{
		Type:           "thread_rewound",
		TurnID:         turnID,
		RemovedTurnIDs: removedIDs,
		FilesRestored:  &filesRestored,
		TS:             time.Now().UTC().Format(time.RFC3339Nano),
	}
	if rec, appErr := c.store.AppendEvent(ctx, threadID, "", ev.Type, ev); appErr == nil && c.broadcaster != nil {
		c.broadcaster.BroadcastThreadEvent(rec)
	}
	c.broadcastThreadSnapshot(ctx, threadID)

	c.cfgMu.RLock()
	onFin := c.onTurnFinished
	c.cfgMu.RUnlock()
	if onFin != nil {
		onFin(threadID)
	}

	return protocol.RewindTurnResult{
		ThreadID:       threadID,
		TurnID:         turnID,
		RemovedTurnIDs: removedIDs,
		FilesRestored:  filesRestored,
		UserMessage:    targetTurn.UserMessage,
		Attachments:    RewoundAttachments(targetTurn.Attachments),
		PlanMode:       targetTurn.PlanMode,
		Intent:         targetTurn.Intent,
	}, nil
}

// RewoundAttachments returns a rewound message's attachments in the form the composer keeps and
// re-sends (TON-128). The turn row is gone after a rewind, so a compact
// /api/threads/{id}/attachments/{attId} URL no longer resolves: an uploaded image points at its
// blob (/api/attachments/{blobId}, still bound to the thread), an uploaded file keeps only its
// blobId, and an older inline image keeps its data URL. Skills are dropped: the composer finds
// them again in the text.
func RewoundAttachments(atts []protocol.TurnAttachment) []protocol.TurnAttachment {
	out := make([]protocol.TurnAttachment, 0, len(atts))
	for _, att := range atts {
		if strings.EqualFold(strings.TrimSpace(att.Kind), "skill") {
			continue
		}
		if blobID := strings.TrimSpace(att.BlobID); blobID != "" {
			if strings.EqualFold(strings.TrimSpace(att.Kind), "image") {
				att.DataURL = "/api/attachments/" + url.PathEscape(blobID)
			} else {
				att.DataURL = ""
			}
		}
		out = append(out, att)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// AskBtw answers a quick /btw side question using the thread's context without creating turns,
// mutating thread history, or interrupting an active turn. Image attachments ride along to the
// harness the same way they do on normal turns.
func (c *Coordinator) AskBtw(ctx context.Context, threadID, question string, attachments []protocol.TurnAttachment) (protocol.BtwAnswer, error) {
	question = strings.TrimSpace(question)
	if question == "" && len(attachments) == 0 {
		return protocol.BtwAnswer{}, errors.New("question is required")
	}
	if err := harness.ValidateAttachments(attachments); err != nil {
		return protocol.BtwAnswer{}, err
	}
	if question == "" {
		question = "Describe the attached image."
	}
	hasAttachments := len(attachments) > 0

	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return protocol.BtwAnswer{}, err
	}

	// Side questions can use a live turn or a draining peer without building an aux request.
	// Validate the thread's current route before every dispatch path so a cloud subscription
	// (explicit or resolved), missing cloud route, or foreign personal key fails closed with
	// its classified route error.
	ri := c.resolveRouteForActor(ctx, thread, SenderFrom(ctx))
	if c.isCloudThread(ctx, thread) {
		c.cfgMu.RLock()
		hasTokens := c.turnTokens != nil
		c.cfgMu.RUnlock()
		if rerr := cloudRouteError(thread.Harness, thread.RouteID, ri, hasTokens); rerr != nil {
			return protocol.BtwAnswer{}, rerr
		}
	} else if ri.ForeignPersonal {
		return protocol.BtwAnswer{}, PersonalRouteNotYours()
	}

	start := time.Now()
	btwCtx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()

	var answer string
	var callErr error

	// 1. If a live turn supports in-band `side_question` (Claude Code), ask it directly without interrupting the turn.
	// The in-band control request carries text only, so questions with attachments go to the forked call below.
	// Only the turn's own user asks it in-band (it answers with that user's model and session);
	// anyone else gets the forked call below (TON-107).
	inBand := c.checkTurnInput(threadID, SenderFrom(ctx)) == nil
	if active := c.ActiveHarnessTurn(threadID); active != nil {
		if sq, ok := active.(harness.SideQuestionProvider); ok && !hasAttachments && inBand {
			if ans, err := sq.AskSideQuestion(btwCtx, question); err == nil && strings.TrimSpace(ans) != "" {
				answer = strings.TrimSpace(ans)
			}
		}
	} else if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
		// A draining older server may not resolve uploaded blobs: send it inline image bytes.
		if peerAtts, hErr := c.hydrateForThread(btwCtx, threadID, nil, attachments); hErr == nil {
			if ans, err := p.AskBtw(btwCtx, threadID, question, peerAtts); err == nil && strings.TrimSpace(ans.Answer) != "" {
				return ans, nil
			}
		}
	}

	// 2. Otherwise dispatch an ephemeral forked/side-question call against the thread's harness & route.
	if answer == "" {
		execTarget, _, turnReq := c.buildAuxTurnRequest(btwCtx, thread)
		if execTarget == nil {
			return protocol.BtwAnswer{}, errors.New("execution target unavailable")
		}
		// The side question runs the thread's model like a turn: never one its route can't serve.
		if rerr := RouteCoherence(thread.Harness, thread.RouteID, thread.ModelKey, RouteInfo{RouteKind: turnReq.RouteKind, Meta: turnReq.RouteMeta}); rerr != nil {
			return protocol.BtwAnswer{}, rerr
		}
		if thread.HarnessSessionID == "" {
			// No session to fork: answer from the carried-over conversation (TON-141). No
			// summarization here: a side question must answer quickly; a stored summary is
			// reused when there is one.
			turnReq.SystemInstructions = c.buildCarryover(btwCtx, thread, "", turnReq.RouteMeta.ContextWindow, carryoverReasonSideChat, nil).Section
		}
		hydratedAtts, hydErr := c.hydrateAttachmentsForHarness(btwCtx, thread, execTarget, attachments)
		if hydErr != nil {
			return protocol.BtwAnswer{}, hydErr
		}
		turnReq.Attachments = hydratedAtts
		switch thread.Harness {
		case protocol.HarnessCodex:
			answer, callErr = harness.AskCodexSideQuestion(btwCtx, execTarget, turnReq, question)
		case protocol.HarnessOpenCode:
			answer, callErr = harness.AskOpenCodeSideQuestion(btwCtx, execTarget, turnReq, question)
		default:
			answer, callErr = harness.AskClaudeSideQuestion(btwCtx, execTarget, turnReq, question)
		}
		if callErr != nil {
			return protocol.BtwAnswer{}, callErr
		}
	}

	dur := time.Since(start).Milliseconds()
	ans := protocol.BtwAnswer{
		ID:         uuid.NewString(),
		ThreadID:   threadID,
		Question:   question,
		Answer:     strings.TrimSpace(answer),
		Model:      thread.ModelKey,
		DurationMS: &dur,
		CreatedAt:  time.Now().UTC().Format(time.RFC3339Nano),
	}
	if btwStore, ok := c.store.(BtwStore); ok {
		if saved, saveErr := btwStore.CreateBtwEntry(context.Background(), ans); saveErr == nil {
			ans = saved
		}
	}
	return ans, nil
}

// BuildAuxTurnRequest resolves execution target, effective CWD, and route metadata for out-of-band
// thread operations (context probe, /btw, rewind, auto-titling).
func (c *Coordinator) BuildAuxTurnRequest(ctx context.Context, thread protocol.Thread) (target.ExecutionTarget, string, harness.TurnRequest) {
	return c.buildAuxTurnRequest(ctx, thread)
}

func (c *Coordinator) buildAuxTurnRequest(ctx context.Context, thread protocol.Thread) (target.ExecutionTarget, string, harness.TurnRequest) {
	tgtCfg, err := c.store.GetTarget(ctx, thread.TargetID)
	if err != nil {
		return nil, "", harness.TurnRequest{}
	}
	var owner protocol.Thread
	cloud := isCloudTarget(tgtCfg) || isCloudThreadTarget(thread)
	if cloud {
		// A cloud thread's out-of-band work runs in its (or its parent's) running sandbox (never resumes one).
		var oerr error
		owner, _, oerr = c.cloudSandboxOwner(ctx, thread)
		if oerr != nil {
			return nil, "", harness.TurnRequest{}
		}
		node := c.runningSandboxNode(ctx, owner.ID)
		if node == "" {
			return nil, "", harness.TurnRequest{}
		}
		tgtCfg.NodeID = node
		tgtCfg.Kind = protocol.TargetKindLocal
	}
	rt, err := c.resolveThreadNode(ctx, thread, tgtCfg.NodeID)
	if err != nil {
		return nil, "", harness.TurnRequest{}
	}
	execTarget, err := rt.Target(tgtCfg)
	if err != nil {
		return nil, "", harness.TurnRequest{}
	}

	effectiveCwd := strings.TrimSpace(thread.WorktreePath)
	if effectiveCwd == "" {
		effectiveCwd = strings.TrimSpace(thread.Cwd)
	}
	if owner.ID != "" && owner.ID != thread.ID {
		// For a cloud side thread, prefer the parent's live sandbox worktree/cwd so stale side
		// paths never shadow a parent worktree created or updated since the side thread opened.
		if parentCwd := firstNonEmptyStr(strings.TrimSpace(owner.WorktreePath), strings.TrimSpace(owner.Cwd)); parentCwd != "" {
			effectiveCwd = parentCwd
		}
	}
	if effectiveCwd == "" && thread.ProjectID != "" {
		if proj, pErr := c.store.GetProject(ctx, thread.ProjectID); pErr == nil {
			if projectOnTarget(proj, thread.TargetID) {
				effectiveCwd = strings.TrimSpace(proj.Cwd)
			} else {
				// The checkout turns run in on a foreign target (never cloned from here).
				effectiveCwd = c.cachedProjectCheckout(tgtCfg, proj)
			}
		}
	}
	if effectiveCwd == "" {
		effectiveCwd = strings.TrimSpace(tgtCfg.DefaultCwd)
	}

	routeInfo := c.resolveRouteForActor(ctx, thread, SenderFrom(ctx))
	if routeInfo.ForeignPersonal {
		return nil, "", harness.TurnRequest{}
	}
	if routeInfo.RouteKind == protocol.RouteKindMagpie && tgtCfg.Kind != protocol.TargetKindLocal {
		c.cfgMu.RLock()
		relayFn := c.relayResolver
		c.cfgMu.RUnlock()
		if relayFn != nil {
			if relayURL := strings.TrimSpace(relayFn(ctx, tgtCfg.Kind)); relayURL != "" {
				routeInfo.Meta.BaseURL = relayURL
			}
		}
	}

	// A running sandbox may predate a route change. Do not start a CLI there for a
	// context probe, summary or side question that a normal cloud turn would refuse.
	if cloud && cloudRouteError(thread.Harness, thread.RouteID, routeInfo, true) != nil {
		return nil, "", harness.TurnRequest{}
	}
	ownerUserID := strings.TrimSpace(thread.CreatedByUserID)
	actingUserID := TurnActingUser(thread, SenderFrom(ctx))
	viaGateway := cloud || tgtCfg.MachineID != "" || routeInfo.RouteKind == protocol.RouteKindOfficial ||
		(actingUserID != ownerUserID && ownerUserID != "" &&
			(routeInfo.RouteKind == protocol.RouteKindBYOK || routeInfo.RouteKind == protocol.RouteKindMagpie))
	if viaGateway && routeInfo.RouteKind != protocol.RouteKindSubscription {
		// Brain/hands: provider keys never enter a cloud sandbox, machine, or another member's
		// computer, for out-of-band work either. Proxy through the gateway with a short-lived token.
		c.cfgMu.RLock()
		tokens := c.turnTokens
		c.cfgMu.RUnlock()
		tok := ""
		if ui, ok := tokens.(UserTurnTokenIssuer); ok {
			tok, _ = ui.IssueTurnTokenForUser(ctx, thread.WorkspaceID, actingUserID, thread.ID, "", routeInfo.Meta.RouteID, string(routeInfo.RouteKind), 15*time.Minute)
		} else if tokens != nil {
			tok, _ = tokens.IssueTurnToken(ctx, thread.WorkspaceID, thread.ID, "", routeInfo.Meta.RouteID, string(routeInfo.RouteKind), 15*time.Minute)
		}
		if tok == "" {
			return nil, "", harness.TurnRequest{}
		}
		base := ResolveWorkspaceAPIURL(c.serverAPIURLSnapshot(), tgtCfg.Kind)
		if cloud {
			base = c.cloudServerBase()
		} else if tgtCfg.MachineID != "" {
			if live := c.machineServerBase(); live != "" {
				base = live
			} else {
				base = MachineServerURL(c.serverAPIURLSnapshot(), tgtCfg)
			}
		}
		routeInfo.Meta.BaseURL = MachineGatewayURL(base, routeInfo.RouteKind, routeInfo.Meta.RouteID)
		routeInfo.Meta.APIKey = tok
		routeInfo.Meta.Headers = nil
	}

	extraEnv := make(map[string]string, len(tgtCfg.Env))
	for k, v := range tgtCfg.Env {
		extraEnv[k] = v
	}
	if cloud {
		for k, v := range cloudHarnessLock(thread.Harness, routeInfo) {
			extraEnv[k] = v
		}
		if thread.Harness == protocol.HarnessOpenCode {
			if m := cloudOpenCodeModel(routeInfo); m != "" {
				routeInfo.Meta.ProviderModelID = m
			}
		}
	}
	if tgtCfg.MachineID != "" {
		c.cachedMachineCLIPath(tgtCfg).apply(extraEnv)
	}

	return execTarget, effectiveCwd, harness.TurnRequest{
		ThreadID:          thread.ID,
		TargetID:          thread.TargetID,
		Model:             thread.ModelKey,
		RouteKind:         routeInfo.RouteKind,
		RouteMeta:         routeInfo.Meta,
		Effort:            thread.Effort,
		Cwd:               effectiveCwd,
		ProviderSessionID: thread.HarnessSessionID,
		PermissionMode:    thread.PermissionMode,
		ExtraEnv:          extraEnv,
	}
}

// resolveEditAttachments hydrates attachment stubs (existing images/files kept from
// targetTurn without re-uploading their base64 payload) or preserves all prior attachments
// when the caller omitted the attachments field.
func resolveEditAttachments(
	prior []protocol.TurnAttachment,
	incoming []protocol.TurnAttachment,
	provided bool,
) []protocol.TurnAttachment {
	if !provided {
		if len(prior) == 0 {
			return nil
		}
		return append([]protocol.TurnAttachment(nil), prior...)
	}
	if len(incoming) == 0 {
		return nil
	}
	priorByID := make(map[string]protocol.TurnAttachment, len(prior))
	for _, p := range prior {
		if id := strings.TrimSpace(p.ID); id != "" {
			priorByID[id] = p
		}
	}
	resolved := make([]protocol.TurnAttachment, 0, len(incoming))
	for _, att := range incoming {
		// A kept attachment comes back as a stub (no bytes) or with the compact URL the
		// transcript showed: take its stored fields. The stored DataURL is inline base64 for
		// older turns, or the compact URL of an uploaded blob, which carries BlobID and is
		// hydrated from blobstore before the harness sees it (TON-87).
		keep := strings.TrimSpace(att.DataURL) == "" || harness.IsAttachmentURL(att.DataURL)
		if keep && strings.TrimSpace(att.ID) != "" {
			if prev, ok := priorByID[strings.TrimSpace(att.ID)]; ok {
				if att.Kind == "" {
					att.Kind = prev.Kind
				}
				if att.Name == "" {
					att.Name = prev.Name
				}
				if att.MimeType == "" {
					att.MimeType = prev.MimeType
				}
				if att.Path == "" {
					att.Path = prev.Path
				}
				if att.Size == nil && prev.Size != nil {
					sz := *prev.Size
					att.Size = &sz
				}
				if att.BlobID == "" {
					att.BlobID = prev.BlobID
				}
				att.DataURL = prev.DataURL
			}
		}
		resolved = append(resolved, att)
	}
	return resolved
}

// EditTurn rewinds a thread back to turnID (cancelling any active turn first),
// deletes turns/blocks/events from that turn's index onward, resets the session
// when editing the first turn (or notifies the resumed session for later turns),
// broadcasts thread.updated, and starts a new turn with newMessage.
func (c *Coordinator) EditTurn(
	ctx context.Context,
	threadID, turnID string,
	newMessage string,
	input StartTurnInput,
) (protocol.TurnRecord, error) {
	// 1. Validate the target turn and thread ownership before cancelling any active turn.
	targetTurn, err := c.store.GetTurn(ctx, turnID)
	if err != nil {
		return protocol.TurnRecord{}, err
	}
	if targetTurn.ThreadID != threadID {
		return protocol.TurnRecord{}, ErrTurnNotFound
	}
	// Editing replaces the live turn: not another member's (TON-107).
	if err := c.checkTurnInput(threadID, input.UserID); err != nil {
		return protocol.TurnRecord{}, err
	}
	// A workstream's history is everyone's (TON-228): only your own latest messages.
	if th, err := c.store.GetThread(ctx, threadID); err == nil {
		if err := c.checkWorkstreamRewrite(ctx, th, turnID, input.UserID); err != nil {
			return protocol.TurnRecord{}, err
		}
	}

	resolvedAttachments := resolveEditAttachments(targetTurn.Attachments, input.Attachments, input.AttachmentsProvided)
	if strings.TrimSpace(newMessage) == "" && len(resolvedAttachments) == 0 {
		return protocol.TurnRecord{}, errors.New("message or attachments is required")
	}
	if err := harness.ValidateAttachments(resolvedAttachments); err != nil {
		return protocol.TurnRecord{}, err
	}
	input.Attachments = resolvedAttachments

	// 2. Cancel any currently running turn and wait for it to settle cleanly.
	if c.IsTurnActive(threadID) {
		_ = c.CancelTurn(ctx, threadID)
		if err := c.WaitThreadIdle(ctx, threadID); err != nil {
			return protocol.TurnRecord{}, fmt.Errorf("wait for active turn cancel: %w", err)
		}
	}

	// 3. Delete turns, blocks, events, and usage from TurnIndex onward.
	fromIdx := targetTurn.TurnIndex
	if fromIdx <= 0 {
		fromIdx = 1
	}
	if err := c.store.DeleteTurnsFrom(ctx, threadID, fromIdx); err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("delete turns from %d: %w", fromIdx, err)
	}

	// 4. Update session continuity: reset session on first turn, otherwise notify resumed session.
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return protocol.TurnRecord{}, err
	}
	if fromIdx <= 1 {
		thread.HarnessSessionID = ""
		if thread.Title == "" || thread.Title == "New Thread" || thread.Title == deriveThreadTitle(targetTurn.UserMessage) {
			thread.Title = deriveThreadTitle(newMessage)
		}
	} else if thread.HarnessSessionID != "" && input.PromptPrefix == "" {
		input.PromptPrefix = "[Edited previous message]\n\n"
	}
	thread.Status = protocol.ThreadStatusIdle
	if _, err := c.store.UpdateThread(ctx, thread); err != nil {
		return protocol.TurnRecord{}, fmt.Errorf("update thread before edited turn: %w", err)
	}

	// 5. Broadcast updated thread snapshot and launch the replacement turn.
	c.broadcastThreadSnapshot(ctx, threadID)

	input.Message = newMessage
	return c.StartTurn(ctx, threadID, input)
}

// CompactThread asks the harness to summarize/compact conversation history within the active session.
func (c *Coordinator) CompactThread(ctx context.Context, threadID string) error {
	if c.IsTurnActive(threadID) {
		return ErrTurnAlreadyActive
	}
	_, err := c.StartTurn(ctx, threadID, StartTurnInput{
		Message: "/compact",
		UserID:  SenderFrom(ctx),
	})
	return err
}

// DecideApproval resolves a pending tool approval request, waking the blocked harness callback
// which synchronously emits `approval_resolved` and restores thread status before resuming.
func (c *Coordinator) DecideApproval(ctx context.Context, threadID, approvalID string, decision protocol.ApprovalDecision) error {
	switch decision {
	case protocol.ApprovalDecisionApprove, protocol.ApprovalDecisionApproveForSession, protocol.ApprovalDecisionDeny:
	default:
		return fmt.Errorf("invalid approval decision %q", decision)
	}

	_, _, err := c.interactions.ResolveApproval(threadID, approvalID, decision)
	if err != nil {
		if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
			return p.DecideApproval(ctx, threadID, approvalID, decision)
		}
	}
	return err
}

// AnswerQuestion resolves a pending multi-question prompt, waking the blocked harness callback
// which synchronously emits `question_answered` and restores thread status before resuming.
func (c *Coordinator) AnswerQuestion(
	ctx context.Context,
	threadID, questionID string,
	answers protocol.QuestionAnswers,
	skipped bool,
) error {
	// Answers are input to the live turn, which runs with its user's credentials.
	if err := c.checkTurnInput(threadID, SenderFrom(ctx)); err != nil {
		return err
	}
	_, err := c.interactions.ResolveQuestion(threadID, questionID, answers, skipped)
	if err != nil {
		if p := c.peerProxy(); p != nil && p.ActiveTurnID(threadID) != "" {
			return p.AnswerQuestion(ctx, threadID, questionID, answers, skipped)
		}
	}
	return err
}

func (c *Coordinator) persistSessionID(ctx context.Context, threadID, sessionID string) {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return
	}
	// Atomically update only harness_session_id (and clear any consumed resume_session_at) so we
	// never overwrite concurrent thread.Status updates via a stale read-modify-write UpdateThread!
	_ = c.store.UpdateThreadSessionID(ctx, threadID, sessionID, true)
}

func (c *Coordinator) broadcastThreadSnapshot(ctx context.Context, threadID string) {
	if c.broadcaster == nil {
		return
	}
	thr, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return
	}
	c.broadcaster.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		Type:     "thread.updated",
		ThreadID: threadID,
		Thread:   &thr,
	})
}

// resolveNode returns the node for nodeID. A non-empty id that is not connected is offline:
// the turn must never silently run on another machine. An empty id means the default node
// (none under strict node tenancy). No access check: anything that runs for a thread uses
// resolveThreadNode.
func (c *Coordinator) resolveNode(nodeID string) (node.NodeRuntime, bool) {
	if c.nodes == nil {
		return nil, false
	}
	if strings.TrimSpace(nodeID) != "" {
		return c.nodes.GetNode(nodeID)
	}
	if c.strictNodeTenancyEnabled() {
		return nil, false
	}
	return c.nodes.DefaultNode()
}

// NodeStore is an optional Store extension (implemented by *db.DB): the persisted row
// (workspace, kind, owner, access) of a node.
type NodeStore interface {
	GetNode(ctx context.Context, id string) (protocol.NodeInfo, error)
}

// nodeIdentityLookup is implemented by *node.NodeHub: the authenticated identity (workspace,
// kind) a connected daemon registered with.
type nodeIdentityLookup interface {
	Identity(nodeID string) (node.NodeIdentity, bool)
}

// ErrSenderNotDeviceOwner: the sender of a turn or steer is not the owner of the personal
// device the thread runs on (TON-120). Only the device's owner may run agents on it.
var ErrSenderNotDeviceOwner = errors.New("this thread runs on a teammate's personal device; only its owner can run it")

// SenderDeviceCheck reports whether senderUserID may run work on the device thread runs on.
// It is called only for turns and steers that name a sender: a person, an agent's owner, an
// issue comment's author, or a chat connector's linked sender (Lark messages to a bot that runs
// on its owner's personal device are refused for everyone else, TON-134). Internal wakes
// without a sender act as the thread's owner.
type SenderDeviceCheck func(ctx context.Context, thread protocol.Thread, senderUserID string) bool

// SetSenderDeviceCheck installs the TON-120 defense-in-depth check (the API server wires
// it; the HTTP routes refuse first with a clear error).
func (c *Coordinator) SetSenderDeviceCheck(fn SenderDeviceCheck) {
	c.cfgMu.Lock()
	c.senderDeviceCheck = fn
	c.cfgMu.Unlock()
}

func (c *Coordinator) senderDeviceCheckFn() SenderDeviceCheck {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.senderDeviceCheck
}

func (c *Coordinator) checkSenderDevice(ctx context.Context, thread protocol.Thread, input StartTurnInput) error {
	sender := strings.TrimSpace(input.UserID)
	if sender == "" {
		return nil
	}
	if fn := c.senderDeviceCheckFn(); fn != nil && !fn(ctx, thread, sender) {
		return ErrSenderNotDeviceOwner
	}
	return nil
}

// ErrNodeNotAllowed: the thread's target names a node the thread may not run on (another
// workspace's node, or someone else's personal device). Reported like an offline node.
var ErrNodeNotAllowed = errors.New("node is not available to this thread")

// SetStrictNodeTenancy turns on multi-tenant (jwt) node checks: a thread runs only on a node
// of its own workspace (no embedded-node exception, no default node) and a node whose
// workspace cannot be established is refused.
func (c *Coordinator) SetStrictNodeTenancy(on bool) {
	c.cfgMu.Lock()
	c.strictNodeTenancy = on
	c.cfgMu.Unlock()
}

func (c *Coordinator) strictNodeTenancyEnabled() bool {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.strictNodeTenancy
}

// resolveThreadNode is resolveNode for work done on behalf of thread (TON-114, defense in
// depth behind the API's target checks): the node must belong to the thread's workspace, and
// a personal device may only run threads its owner created.
func (c *Coordinator) resolveThreadNode(ctx context.Context, thread protocol.Thread, nodeID string) (node.NodeRuntime, error) {
	rt, ok := c.resolveNode(nodeID)
	if !ok {
		return nil, fmt.Errorf("%w: node %s is not connected", node.ErrNodeUnavailable, nodeID)
	}
	if err := c.nodeAllowedFor(ctx, thread, strings.TrimSpace(nodeID), rt); err != nil {
		return nil, err
	}
	return rt, nil
}

func (c *Coordinator) nodeAllowedFor(ctx context.Context, thread protocol.Thread, nodeID string, rt node.NodeRuntime) error {
	strict := c.strictNodeTenancyEnabled()
	if nodeID == "" && rt != nil {
		nodeID = rt.Info().ID
	}
	// A cloud sandbox's node runs only its own thread (TON-203).
	if err := c.cloudNodeAllowed(ctx, thread, nodeID); err != nil {
		return err
	}
	var row protocol.NodeInfo
	haveRow := false
	if ns, ok := c.store.(NodeStore); ok && nodeID != "" {
		if n, err := ns.GetNode(ctx, nodeID); err == nil {
			row, haveRow = n, true
		}
	}
	nodeWS, kind := "", ""
	if haveRow {
		nodeWS, kind = strings.TrimSpace(row.WorkspaceID), strings.TrimSpace(row.Kind)
	}
	// The workspace a daemon authenticated as wins over a row it may have registered earlier.
	if il, ok := c.nodes.(nodeIdentityLookup); ok {
		if id, found := il.Identity(nodeID); found {
			if ws := strings.TrimSpace(id.WorkspaceID); ws != "" {
				nodeWS = ws
			}
			if kind == "" {
				kind = strings.TrimSpace(id.Kind)
			}
		}
	}
	embedded := rt != nil && rt.Info().Embedded
	threadWS := strings.TrimSpace(thread.WorkspaceID)
	switch {
	case strict && (nodeWS == "" || threadWS == ""):
		return fmt.Errorf("%w: node %s has no workspace", ErrNodeNotAllowed, nodeID)
	case nodeWS != "" && threadWS != "" && nodeWS != threadWS && (strict || !embedded):
		// Local mode keeps the built-in Local Machine usable from every workspace of its owner.
		return fmt.Errorf("%w: node %s belongs to another workspace", ErrNodeNotAllowed, nodeID)
	}
	if (kind == "device" || kind == "ssh") && !haveRow {
		// A personal device's owner lives in its row; without it ownership can't be checked.
		if strict {
			return fmt.Errorf("%w: device %s is not registered", ErrNodeNotAllowed, nodeID)
		}
		return nil
	}
	if haveRow && (row.Kind == "device" || row.Kind == "ssh") && row.Access != "shared" && strings.TrimSpace(row.OwnerUserID) != "" {
		actor := strings.TrimSpace(thread.CreatedByUserID)
		if actor == "" && !strict {
			return nil // local-mode threads from before creators were recorded
		}
		if actor != strings.TrimSpace(row.OwnerUserID) {
			return fmt.Errorf("%w: %s is someone else's personal device", ErrNodeNotAllowed, nodeID)
		}
	}
	return nil
}

func (c *Coordinator) serverAPIURLSnapshot() string {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.serverAPIURL
}

// MachineServerURL is the server base URL as reachable from inside a machine: the target's
// TON618_API_URL (set by the machine controller per provider), else base with loopback
// rewritten for containers (ResolveWorkspaceAPIURL). Pass the machine listener's URL
// (config.Config.MachineBaseURL) as base, never the main listener's.
func MachineServerURL(serverAPIURL string, tgt protocol.ExecutionTarget) string {
	if v := strings.TrimSpace(tgt.Env["TON618_API_URL"]); v != "" {
		return strings.TrimRight(v, "/")
	}
	return ResolveWorkspaceAPIURL(serverAPIURL, protocol.TargetKindDocker)
}

// MachineGatewayURL is the gateway base URL a harness on a cloud machine uses for a route.
// Official → /gateway/official; magpie/byok → /gateway/r/<routeId> (server-side upstream).
func MachineGatewayURL(machineServerURL string, kind protocol.ModelRouteKind, routeID string) string {
	base := machineServerURL
	if kind == protocol.RouteKindOfficial {
		return strings.TrimRight(base, "/") + "/gateway/official"
	}
	if routeID == "" {
		routeID = string(kind)
	}
	return strings.TrimRight(base, "/") + "/gateway/r/" + routeID
}

func (c *Coordinator) isCloudThread(ctx context.Context, thread protocol.Thread) bool {
	if isCloudThreadTarget(thread) {
		return true
	}
	tgt, err := c.store.GetTarget(ctx, thread.TargetID)
	return err == nil && isCloudTarget(tgt)
}

func (c *Coordinator) resolveRouteForActor(ctx context.Context, thread protocol.Thread, senderUserID string) RouteInfo {
	actor := TurnActingUser(thread, senderUserID)
	c.cfgMu.RLock()
	urf := c.userRouteFn
	c.cfgMu.RUnlock()
	if urf != nil {
		return urf(ctx, thread.WorkspaceID, actor, thread.RouteID, thread.ModelKey)
	}
	return c.resolveRoute(ctx, thread.WorkspaceID, thread.RouteID, thread.ModelKey)
}

func (c *Coordinator) resolveRoute(ctx context.Context, workspaceID, routeID, modelKey string) RouteInfo {
	if c.routeResolver != nil {
		info := c.routeResolver(ctx, workspaceID, routeID, modelKey)
		if info.RouteKind != "" || info.Meta.BaseURL != "" || info.Meta.APIKey != "" {
			return info
		}
	}
	// Fallback: inspect persisted BYOK provider configs directly by routeID.
	if routeID != "" {
		if configs, err := c.store.ListProviderConfigs(ctx, workspaceID); err == nil {
			for _, cfg := range configs {
				// Personal providers serve only their owner, which this fallback can't check.
				if cfg.ID == routeID && cfg.Enabled && cfg.Scope != "personal" {
					rk := cfg.RouteKind
					if rk == "" {
						rk = protocol.RouteKindBYOK
					}
					return RouteInfo{
						RouteKind: rk,
						Meta: harness.RouteMeta{
							RouteID:         cfg.ID,
							RouteLabel:      cfg.Name,
							BaseURL:         cfg.BaseURL,
							APIKey:          cfg.APIKey,
							Provider:        cfg.Kind,
							ProviderModelID: modelKey,
							WireAPI:         cfg.WireAPI,
							Headers:         cfg.Headers,
						},
					}
				}
			}
		}
	}
	switch r := strings.ToLower(strings.TrimSpace(routeID)); {
	case r == "magpie":
		// No resolver gave a Magpie gateway: an unreachable Magpie route (preflight fails it).
		return RouteInfo{RouteKind: protocol.RouteKindMagpie, Meta: harness.RouteMeta{RouteID: routeID, ProviderModelID: modelKey}}
	}
	return RouteInfo{
		RouteKind: protocol.RouteKindSubscription,
		Meta: harness.RouteMeta{
			RouteID:         routeID,
			ProviderModelID: modelKey,
		},
	}
}

// loadUsageBaseline returns the thread's stored cumulative usage snapshot when it was recorded
// by the same harness (nil otherwise, or when the store does not keep baselines).
func (c *Coordinator) loadUsageBaseline(ctx context.Context, thread protocol.Thread) *protocol.UsageSnapshot {
	bs, ok := c.store.(UsageBaselineStore)
	if !ok {
		return nil
	}
	h, snap, err := bs.GetUsageBaseline(ctx, thread.ID)
	if err != nil || snap == nil || h != string(thread.Harness) {
		return nil
	}
	return snap
}

func deriveThreadTitle(msg string) string {
	line := strings.TrimSpace(strings.Split(strings.ReplaceAll(msg, "\r\n", "\n"), "\n")[0])
	if len(line) > 72 {
		return strings.TrimSpace(line[:72]) + "..."
	}
	if line == "" {
		return "New Thread"
	}
	return line
}

func buildPromptWithAttachments(message string, attachments []protocol.TurnAttachment) string {
	if len(attachments) == 0 {
		return message
	}
	var sb strings.Builder
	sb.WriteString(message)
	sb.WriteString("\n\nAttached references:")
	for _, att := range attachments {
		if att.Path != "" {
			sb.WriteString(fmt.Sprintf("\n- [%s] %s (%s)", att.Kind, att.Name, att.Path))
		} else {
			sb.WriteString(fmt.Sprintf("\n- [%s] %s", att.Kind, att.Name))
		}
	}
	return sb.String()
}
