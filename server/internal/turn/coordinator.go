package turn

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// launchWait bounds how long a send waits for a launching turn to start its harness.
const launchWait = 30 * time.Second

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

	cfgMu                 sync.RWMutex
	strictNodeTenancy     bool // SetStrictNodeTenancy (jwt mode)
	serverAPIURL          string
	machineURL            string // SetMachineServerURL: the machine listener as machines reach it
	fleetProvider         FleetSnapshotProvider
	openIssuesProvider    OpenIssuesProvider
	outcomesProvider      OutcomesProvider
	activeFlowsProvider   ActiveFlowsProvider
	captainMemoryProvider CaptainMemoryProvider
	workstreamPeople      WorkstreamPeopleProvider
	relatedProvider       RelatedThreadsProvider
	sharedContext         SharedContextProvider
	relayResolver         GatewayRelayURLResolver
	magpieLocator         MagpieLocator // SetMagpieLocator (TON-378)
	onTurnStarted         func(threadID, turnID string)
	onTurnFinished        func(threadID string)
	gitTurnEnded          func(ctx context.Context, turnID string)
	onChatAnswers         func()
	onMessagesDropped     func(thread protocol.Thread, sources []*protocol.MessageSource, notifyFailure bool, reason string)
	onThreadSnapshot      func(thread protocol.Thread)
	peers                 PeerProxy
	tonProbe              tonCLIProbe
	gitHelper             gitHelperCheck
	cliBundle             cliBundleSource    // the server's `ton` CLI for agents (SetCLIBundlePath)
	cliSync               cliSyncer          // per machine: which CLI bundle is installed
	runtimeCLI            runtimeCLIs        // TON-370: `ton` for agents on personal computers
	checkouts             projectCheckouts   // per foreign target: where a project's repo is checked out
	gitAccessSource       GitAccessSource    // the turn's person's own access to its repository (TON-371)
	aboutAddressSource    AboutAddressSource // what this server knows about the host of an address (TON-534)
	pushIdentity          PushIdentitySource // whose identity git uses (TON-371)
	pushLeave             PushLeaveSource    // whether ton618 may push now (TON-505)
	sharedSaves           SharedSaves        // the server's own save of a shared sandbox (TON-430)
	botFiles              botFileTracker
	crewWaker             *crewWakeCoalescer
	needsPersonFn         RouteNeedsPerson                                                       // SetRouteNeedsPerson
	hostNeedsPersonFn     HostNeedsPerson                                                        // SetHostNeedsPerson
	mergeWindow           atomic.Int64                                                           // SetMergeWindow, a time.Duration
	onHoldChanged         func(db.TurnHoldChange)                                                // SetOnTurnHoldChanged
	workPauseFn           WorkPause                                                              // SetWorkPause
	pausedAgain           atomic.Bool                                                            // LookAtPausedAgain
	queuedSenderCheck     func(ctx context.Context, thread protocol.Thread, userID string) error // SetQueuedSenderCheck
	crewWakeForward       func(botID, message string, source *protocol.MessageSource)
	titleGenFn            func(ctx context.Context, thread protocol.Thread, execTarget target.ExecutionTarget, req harness.TurnRequest, userMessage string) (string, error)
	machineGate           machines.Gate
	cloud                 *sandbox.Service  // SetCloud: cloud sandboxes (nil = Cloud off)
	cloudRepoInfo         CloudRepoInfoFunc // SetCloud: a project's repo for snapshot decisions
	setupSync             func(ctx context.Context, proj protocol.Project)
	turnTokens            TurnTokenIssuer
	subscriptionCreds     SubscriptionCredentials
	turnTracer            TurnTracer
	userRouteFn           UserRouteResolver
	routeAvailability     RouteAvailability
	reconnectNotice       time.Duration     // see reconnectNoticeDelay
	senderDeviceCheck     SenderDeviceCheck // SetSenderDeviceCheck (TON-120)
	skillsStore           SkillsStore
	blobs                 blobstore.Store
	sessionSealer         SessionSealer
	driveSync             DriveSyncer       // SetDriveSyncer: Captain Drive bidirectional sandbox sync (TON-222)
	contextSummarizer     ContextSummarizer // SetContextSummarizer (tests); nil = the thread's harness

	mu     sync.RWMutex
	active map[string]*managedTurn
	// finishing: turns that left active and still store or report how they ended.
	finishing   map[*managedTurn]struct{}
	unwritten   map[string]turnEnd // turn id: its end is not in the database yet
	goesOn      atomic.Bool        // see SetContinueAfterRestart
	retryEndsMu sync.Mutex         // one retryTurnEnds at a time
	holdSeen    db.TurnHold        // the hold at the last sweep
	retiring    map[string]int     // threadID -> active Drive retirement / captain-transition exclusion (YM-253-1)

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

// NewCoordinator constructs a Turn Coordinator.
func NewCoordinator(
	store Store,
	nodes NodeResolver,
	registry *harness.Registry,
	broadcaster Broadcaster,
	routeResolver RouteResolver,
) *Coordinator {
	c := &Coordinator{
		store:           store,
		nodes:           nodes,
		registry:        registry,
		broadcaster:     broadcaster,
		routeResolver:   routeResolver,
		interactions:    NewInteractionBroker(),
		active:          make(map[string]*managedTurn),
		finishing:       make(map[*managedTurn]struct{}),
		unwritten:       make(map[string]turnEnd),
		reconnectNotice: reconnectNoticeDelay,
	}
	c.crewWaker = newCrewWakeCoalescer(defaultCrewWakeDebounce, maxConsecutiveAutoWakes, c.deliverCrewWake)
	c.crewWaker.dropped = c.dropCrewUpdates
	c.crewWaker.crewDone = c.noCrewWorks
	c.crewWaker.taken = c.takenWakes
	return c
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

// SetMachineGate installs the machine control plane gate (wake + run lease for cloud machines).
func (c *Coordinator) SetMachineGate(g machines.Gate) {
	c.cfgMu.Lock()
	c.machineGate = g
	c.cfgMu.Unlock()
}

// SetSubscriptionCredentials installs the web sign-in credential source.
func (c *Coordinator) SetSubscriptionCredentials(s SubscriptionCredentials) {
	c.cfgMu.Lock()
	c.subscriptionCreds = s
	c.cfgMu.Unlock()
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

func (c *Coordinator) serverAPIURLSnapshot() string {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.serverAPIURL
}

// SetMagpieLocator wires how a turn on a paired device finds its user's Magpie (TON-378).
func (c *Coordinator) SetMagpieLocator(fn MagpieLocator) {
	c.cfgMu.Lock()
	c.magpieLocator = fn
	c.cfgMu.Unlock()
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

// SetOnTurnFinished registers a callback invoked whenever a turn finishes (used to invalidate context caches).
func (c *Coordinator) SetOnTurnFinished(fn func(threadID string)) {
	c.cfgMu.Lock()
	c.onTurnFinished = fn
	c.cfgMu.Unlock()
}

// SetOnChatAnswers registers a callback for when a turn has stored what it has to say in a chat.
func (c *Coordinator) SetOnChatAnswers(fn func()) {
	c.cfgMu.Lock()
	c.onChatAnswers = fn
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
	norm, _ := c.activeTurnNormalizer(threadID)
	if norm == nil {
		return 0
	}
	return norm.WaitingOnTasks()
}

// ActiveTurnReconnecting reports whether the active turn waits for its device to reconnect.
func (c *Coordinator) ActiveTurnReconnecting(threadID string) bool {
	norm, _ := c.activeTurnNormalizer(threadID)
	return norm != nil && norm.Reconnecting()
}

// activeTurnNormalizer reads the active turn's normalizer and turnID under c.mu.RLock so
// concurrent callers never race with StartTurn populating the placeholder slot.
func (c *Coordinator) activeTurnNormalizer(threadID string) (*Normalizer, string) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if m, ok := c.active[threadID]; ok && m != nil {
		return m.normalizer, m.turnID
	}
	return nil, ""
}

// ActiveCount returns the number of turns currently running inside this coordinator process, with those
// that are just being finished.
func (c *Coordinator) ActiveCount() int {
	c.mu.RLock()
	n := len(c.active) + len(c.finishing)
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
		for m := range c.finishing {
			doneCh = m.done
			break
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

// Shutdown cancels every in-flight turn and waits up to ctx for clean teardown, and for what the ended
// turns still have to store. While turns are held, crew updates become queued messages here. Otherwise,
// and when ctx ends first, they stay stored for the next server.
func (c *Coordinator) Shutdown(ctx context.Context) {
	held := c.TurnsHeld(ctx)
	if !held {
		c.crewWaker.Stop()
	}
	c.mu.RLock()
	turns := make([]*managedTurn, 0, len(c.active)+len(c.finishing))
	for _, m := range c.active {
		turns = append(turns, m)
	}
	ending := len(turns)
	for m := range c.finishing {
		turns = append(turns, m)
	}
	c.mu.RUnlock()

	for _, m := range turns[:ending] {
		m.shutdown.Store(true)
		if m.cancelCtx != nil {
			m.cancelCtx()
		}
	}
	for _, m := range turns[:ending] {
		if active := c.harnessTurn(m); active != nil {
			_ = active.Cancel(ctx)
		}
	}
	for _, m := range turns {
		select {
		case <-m.done:
		case <-ctx.Done():
		}
	}
	c.retryTurnEnds(ctx)
	if held {
		flushed := make(chan struct{})
		go func() {
			c.crewWaker.FlushPending()
			close(flushed)
		}()
		select {
		case <-flushed:
		case <-ctx.Done():
		}
	}
	c.crewWaker.Stop()
	c.crewWaker.Wait(ctx)
	c.logLostUpdates()
}

// harnessTurn reads m.active under the coordinator lock (it is set by the async launch).
func (c *Coordinator) harnessTurn(m *managedTurn) harness.ActiveTurn {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return m.active
}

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

// waitTurnSettled waits briefly for a finishing turn to release the thread slot.
func (c *Coordinator) waitTurnSettled(ctx context.Context, threadID string, max time.Duration) error {
	waitCtx, cancel := context.WithTimeout(ctx, max)
	defer cancel()
	return c.WaitThreadIdle(waitCtx, threadID)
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
	c.notifyThreadSnapshot(thr)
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
