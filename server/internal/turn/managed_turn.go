package turn

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turnerror"
)

type managedTurn struct {
	chatGPTPlan    bool              // guarded by Coordinator.mu, set with turnID
	projectVars    map[string]string // for this turn's agent on someone's computer (forAgent)
	turnID         string
	turnIndex      int
	threadID       string
	parentThreadID string
	active         harness.ActiveTurn
	execTarget     target.ExecutionTarget
	cancelCtx      context.CancelFunc
	normalizer     *Normalizer
	startedAt      time.Time
	done           chan struct{}
	// shutdown is set when the server (not the user) is ending the turn, so still-running
	// subagents are recorded as interrupted/resumable instead of stopped, and the turn ends as
	// cancelled with code server_restarted ("Interrupted by a server update", TON-145).
	shutdown atomic.Bool
	// agents are the processes of this turn's agent. When the server ends the turn, it writes down whether
	// the agent has ended.
	agents harness.AgentProcesses
	// reading: how far the agent has read, and what is in its prompt besides the turn's message (message_delivery.go).
	reading reading
	// newDisk: its sandbox started with an empty disk, so no agent's session is there.
	newDisk bool
	// noSession: the agent's session from before can't be reached.
	noSession bool
	// stopped: somebody pressed Stop.
	stopped atomic.Bool
	// storesMessages: what is sent to the turn is stored and becomes the next turn. A Cloud turn does that until it
	// holds its sandbox: kept in memory, a message would be lost when the server stops or hands over during a wait
	// (waitForGitHost, waitForPlace), and nobody knows before that whether there will be one. The same until a
	// turn's computer has answered (deviceReady).
	storesMessages atomic.Bool
	// runLimit is set when its cloud sandbox has run for as long as it may (cloud_run_limit.go).
	runLimit atomic.Pointer[sandbox.RunLimit]
	// unpaid says who can help when that was for money (TON-626). Set before runLimit.
	unpaid atomic.Pointer[protocol.WorkPause]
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
	// opened is closed once the turn takes messages for the first time (openPending), or was given up before.
	opened     chan struct{}
	openedOnce sync.Once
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
	// device: whether the turn waits for its device to reconnect, and why it was given up.
	device deviceConnection
	// answers: how the turn's model calls were answered (ModelAnswered).
	answers modelAnswers
	// actingUser is the user the turn acts as (TurnActingUser): its route, turn token and MCP
	// servers are that user's. Set when the slot is reserved and never changed.
	actingUser string
	// causedBy is who is confirmed to have caused the turn, "" = not known. needsPerson: its route is a RouteNeedsPerson
	// one, so nothing with another cause joins it (route_needs_person.go). Neither is ever changed.
	causedBy    string
	needsPerson bool
	// cause is causedBy with how: letCauseJoin makes it weaker. causeMu is also held while a token of the turn is issued.
	causeMu sync.Mutex
	cause   protocol.Cause
	// steerSources maps a steer id to who sent it, so the turn_steered event the harness emits
	// when it consumes the steer carries the same source as the request.
	steerMu          sync.Mutex
	steerSources     map[string]*protocol.MessageSource
	steerSourceOrder []*protocol.MessageSource
	// steerIntents maps a steer id to the command it was sent as (TON-176), like steerSources.
	steerIntents map[string]protocol.TurnIntent
	// steerReplyTos & steerReplyPrefixes track structured reply references and prompt prefixes
	// injected for steers so emitted turn_steered events carry ReplyTo with clean display text (TON-316).
	steerReplyTos      map[string]*protocol.TurnReplyRef
	steerReplyPrefixes map[string]string
	// steerPersons marks steer ids a person sent (steer_sender.go), for turn_steered.FromPerson.
	steerPersons map[string]bool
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
	delete(m.steerReplyTos, steerID)
	delete(m.steerReplyPrefixes, steerID)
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

// steerSource returns the source recorded for steerID itself. It never borrows a merged steer's
// source: an owner's steer reported together with a crew message would otherwise be drawn as
// that crew message, its text and images hidden (TON-332).
func (m *managedTurn) steerSource(steerID string) *protocol.MessageSource {
	if m == nil {
		return nil
	}
	m.steerMu.Lock()
	defer m.steerMu.Unlock()
	return m.steerSources[strings.TrimSpace(steerID)]
}

func (m *managedTurn) rememberSteerReplyTo(steerID string, replyTo *protocol.TurnReplyRef, promptPrefix string) {
	if m == nil || replyTo == nil || strings.TrimSpace(steerID) == "" {
		return
	}
	m.steerMu.Lock()
	if m.steerReplyTos == nil {
		m.steerReplyTos = make(map[string]*protocol.TurnReplyRef)
	}
	m.steerReplyTos[steerID] = cloneTurnReplyRef(replyTo)
	if promptPrefix != "" {
		if m.steerReplyPrefixes == nil {
			m.steerReplyPrefixes = make(map[string]string)
		}
		m.steerReplyPrefixes[steerID] = promptPrefix
	}
	m.steerMu.Unlock()
}

func (m *managedTurn) steerReplyTo(steerID string, merged []string) *protocol.TurnReplyRef {
	if m == nil {
		return nil
	}
	m.steerMu.Lock()
	defer m.steerMu.Unlock()
	if ref := m.steerReplyTos[strings.TrimSpace(steerID)]; ref != nil {
		return cloneTurnReplyRef(ref)
	}
	for _, id := range merged {
		if ref := m.steerReplyTos[strings.TrimSpace(id)]; ref != nil {
			return cloneTurnReplyRef(ref)
		}
	}
	return nil
}

func (m *managedTurn) steerReplyPrefixesFor(steerID string, merged []string) []string {
	if m == nil {
		return nil
	}
	m.steerMu.Lock()
	defer m.steerMu.Unlock()
	var out []string
	if p := m.steerReplyPrefixes[strings.TrimSpace(steerID)]; p != "" {
		out = append(out, p)
	}
	for _, id := range merged {
		if p := m.steerReplyPrefixes[strings.TrimSpace(id)]; p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (m *managedTurn) markLaunched() {
	m.markOpened()
	if m.launched == nil {
		return
	}
	m.launchedOnce.Do(func() { close(m.launched) })
}

func (m *managedTurn) markOpened() {
	if m.opened != nil {
		m.openedOnce.Do(func() { close(m.opened) })
	}
}

// launching reports whether the turn's agent is still to come.
func (m *managedTurn) launching() bool {
	if m.launched == nil {
		return false // it only holds the thread, for a rewind or the queue
	}
	select {
	case <-m.launched:
		return false
	default:
		return true
	}
}

// turnLaunch carries what StartTurn resolved synchronously into the async launch.
type turnLaunch struct {
	m               *managedTurn
	thread          protocol.Thread
	turnRecord      protocol.TurnRecord
	input           StartTurnInput
	tgtCfg          protocol.ExecutionTarget
	gitTarget       protocol.ExecutionTarget // tgtCfg as the thread names it (a sandbox re-points it)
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
	// cleanup runs in LIFO order when the turn ends (e.g. removing staged attachments and placed
	// credentials before releasing the cloud sandbox lease).
	cleanupMu sync.Mutex
	cleanup   []func(ctx context.Context)
	released  bool
	releaseMu sync.Once
}

func (r *turnResources) addCleanup(fn func(ctx context.Context)) {
	if r == nil || fn == nil {
		return
	}
	r.cleanupMu.Lock()
	if r.released {
		r.cleanupMu.Unlock()
		cctx, ccancel := context.WithTimeout(context.Background(), 15*time.Second)
		fn(cctx)
		ccancel()
		return
	}
	r.cleanup = append(r.cleanup, fn)
	r.cleanupMu.Unlock()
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
		r.cleanupMu.Lock()
		cleanups := r.cleanup
		r.cleanup = nil
		r.released = true
		r.cleanupMu.Unlock()
		// Run LIFO so per-turn temp files & credentials clean up while the sandbox lease is still held.
		for i := len(cleanups) - 1; i >= 0; i-- {
			// Each cleanup gets its own budget: a slow one never leaves the next one (the
			// sandbox lease release) with an expired context.
			cctx, ccancel := context.WithTimeout(context.Background(), 15*time.Second)
			cleanups[i](cctx)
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
	if over, ok := l.m.overRunLimit(); ok && code == "" {
		code, launchErr = over.Code, errors.New(over.Message)
	}
	// Messages queued during setup were never run: the composer takes them back, and chat
	// connectors clear any typing reactions left on them (plus on a cancelled turn itself).
	pendingDropped := l.m.drainPending()
	c.notesUnread(l.m, false)
	if code == "" {
		l.m.res.release("cancelled", "")
	} else {
		l.m.res.release("failed", hiddentoken.Hide(launchErr.Error()))
	}
	completedAt := time.Now().UTC().Format(time.RFC3339Nano)
	durMS := time.Since(l.m.startedAt).Milliseconds()
	var update *db.CrewUpdate
	var answers []db.ChatAnswer
	cut := false
	end := func(status protocol.TurnStatus, code, msg string, threadStatus protocol.ThreadStatus, tell string) {
		update = c.writeTurnEnd(ctx, turnEnd{events: l.norm, threadID: l.thread.ID, turnID: l.turnRecord.ID, turnIndex: l.turnRecord.TurnIndex, status: status, code: code, message: msg,
			durationMS: durMS, thread: threadStatus, tell: tell, summary: msg, answers: answers, cut: cut, agentStopped: cut && l.m.agents.Ended(agentExitWait)})
	}
	if code == "" {
		cCode, cMsg, reason, tell := "", "", "cancelled", crewStatusCancelled
		if l.m.shutdown.Load() {
			cCode, cMsg, reason, tell, cut = ServerRestartedCode, ServerRestartedMessage, ServerRestartedCode, "", true
		}
		end(protocol.TurnStatusCancelled, cCode, cMsg, protocol.ThreadStatusIdle, tell)
		_, _ = l.norm.Emit(ctx, protocol.StreamEvent{
			Type: "turn_cancelled", TurnID: l.turnRecord.ID, Reason: reason, Code: cCode, Message: cMsg, CompletedAt: completedAt, Unread: true,
		})
		_ = c.store.UpdateThreadStatus(ctx, l.thread.ID, protocol.ThreadStatusIdle)
	} else {
		tell := "failed"
		if l.m.shutdown.Load() {
			tell, cut = "", true
		} else {
			answers = db.ChatAnswersFor(l.thread, l.turnRecord.ID, db.ChatAnswerNotStarted, "", launchErr.Error(), l.turnRecord.Source)
		}
		money := c.moneyStopOf(ctx, l.m, l.thread, code)
		end(protocol.TurnStatusFailed, code, launchErr.Error(), protocol.ThreadStatusError, tell)
		_, _ = l.norm.Emit(ctx, protocol.StreamEvent{
			Type: "turn_failed", TurnID: l.turnRecord.ID, Code: code, Message: launchErr.Error(), ErrorKind: string(turnerror.OfCode(code)), ResetsAt: money.resetsAt, RaisedBy: money.raisedBy, CompletedAt: completedAt,
		})
		_ = c.store.UpdateThreadStatus(ctx, l.thread.ID, protocol.ThreadStatusError)
	}
	if update != nil {
		c.sendCrewUpdate(ctx, *update)
	}
	l.norm.waitHeld()
	c.releaseSlot(l.m)
	c.broadcastThreadSnapshot(ctx, l.thread.ID)
	c.cfgMu.RLock()
	onFin := c.onTurnFinished
	c.cfgMu.RUnlock()
	if onFin != nil {
		onFin(l.thread.ID)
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
		go c.DrainThreadQueue(context.Background(), l.thread.ID)
	}
}
