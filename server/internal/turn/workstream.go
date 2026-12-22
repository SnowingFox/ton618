package turn

import (
	"context"
	"errors"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/SnowingFox/ton618/server/internal/bothome"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Workstreams (TON-228): a team captain several members chat with. Every human message makes
// it answer. A turn still acts as the one person who sent it (TON-107), so a message from
// another member while a turn runs can't steer that turn: it waits on the server, visible to
// every member, and becomes its own turn (acting as its sender) when the running one ends.

// WorkstreamQueueStore is the optional Store extension (satisfied by *db.DB) behind the queue.
type WorkstreamQueueStore interface {
	EnqueueThreadMessage(ctx context.Context, q protocol.QueuedMessage, workspaceID string) (protocol.QueuedMessage, error)
	ListThreadQueuedMessages(ctx context.Context, threadID string) ([]protocol.QueuedMessage, error)
	DeleteThreadQueuedMessage(ctx context.Context, threadID, id, senderUserID string) (bool, error)
	ClaimThreadQueuedRun(ctx context.Context, threadID string) ([]protocol.QueuedMessage, error)
	RequeueThreadMessages(ctx context.Context, workspaceID string, msgs []protocol.QueuedMessage) error
	ThreadsWithQueuedMessages(ctx context.Context) ([]string, error)
}

// BotHomeSnapshotStore is the optional Store extension (satisfied by *db.DB) that keeps a cloud
// captain's home files across sandboxes.
type BotHomeSnapshotStore interface {
	SaveBotHomeSnapshot(ctx context.Context, threadID string, snap db.BotHomeSnapshot) error
	GetBotHomeSnapshot(ctx context.Context, threadID string) (db.BotHomeSnapshot, bool, error)
}

// ErrQueueUnavailable: the store can't queue messages (tests, older stores).
var ErrQueueUnavailable = errors.New("this server can't queue messages for later")

// QueueResult is SendOrQueue's outcome: a new turn, a steer into the sender's own live turn,
// or a queued message waiting for another member's turn to end.
type QueueResult struct {
	SendResult
	Queued *protocol.QueuedMessage
}

func (c *Coordinator) queueStore() (WorkstreamQueueStore, bool) {
	qs, ok := c.store.(WorkstreamQueueStore)
	return qs, ok
}

// SendOrQueue is SendOrSteer for a workstream: queues when another member's turn is active.
func (c *Coordinator) SendOrQueue(ctx context.Context, threadID string, input StartTurnInput) (QueueResult, error) {
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return QueueResult{}, err
	}
	if !protocol.IsWorkstream(thread) {
		res, err := c.SendOrSteer(ctx, threadID, input)
		return QueueResult{SendResult: res}, err
	}
	if protocol.IsOwnerlessPrivateWorkstream(thread) {
		return QueueResult{}, ErrWorkstreamNotMember
	}
	// TON-120: never accept or queue a non-owner's message for a personal-device workstream.
	if err := c.checkSenderDevice(ctx, thread, input); err != nil {
		return QueueResult{}, err
	}
	qs, ok := c.queueStore()
	if !ok {
		res, err := c.SendOrSteer(ctx, threadID, input)
		return QueueResult{SendResult: res}, err
	}
	sender := strings.TrimSpace(input.UserID)
	// Record who sent it before it can be queued: an agent's CLI call carries the person's identity
	// but must keep its thread, so the queue never runs it as that person (TON-332).
	input.Source = sendSource(ctx, input)
	// Serialize against DrainThreadQueue so a newcomer cannot jump ahead of a queued run being
	// claimed and launched (TON-306).
	mu := threadDrainLock(threadID)
	mu.Lock()
	defer mu.Unlock()
	pending, err := qs.ListThreadQueuedMessages(ctx, threadID)
	if err != nil {
		return QueueResult{}, err
	}
	// Waiting senders go first unless the live turn already acts as sender (in which case only a
	// live steer is allowed; never fall through to StartTurn ahead of the queue).
	if len(pending) > 0 {
		if sender != "" && c.turnActsAs(threadID, sender) {
			res, sErr := c.steerActiveOnly(ctx, threadID, input)
			if sErr == nil {
				return QueueResult{SendResult: res}, nil
			}
			if !errors.Is(sErr, ErrNoActiveTurn) && !errors.Is(sErr, ErrTurnOwnerOnly) && !errors.Is(sErr, ErrTurnAlreadyActive) {
				return QueueResult{}, sErr
			}
		}
		return c.enqueue(ctx, qs, thread, input)
	}
	res, err := c.SendOrSteer(ctx, threadID, input)
	if err == nil {
		return QueueResult{SendResult: res}, nil
	}
	if errors.Is(err, ErrTurnOwnerOnly) || (errors.Is(err, ErrTurnAlreadyActive) && sender != "" && c.IsTurnActive(threadID)) {
		return c.enqueue(ctx, qs, thread, input)
	}
	return QueueResult{}, err
}

// steerActiveOnly attempts to steer threadID's currently running turn without ever starting a new
// turn (used when other members are already waiting in the workstream queue).
func (c *Coordinator) steerActiveOnly(ctx context.Context, threadID string, input StartTurnInput) (SendResult, error) {
	if err := c.checkTurnInput(threadID, input.UserID); err != nil {
		return SendResult{}, err
	}
	if isPlanInput(input) {
		return SendResult{}, ErrPlanNeedsIdle // a plan never joins a running turn (H2)
	}
	steerCtx := withSteerSender(WithSteerReplyTo(WithSteerIntent(WithSender(ctx, input.UserID), input.Intent), input.ReplyTo), input)
	atts := c.withTypedMentionsFor(ctx, threadID, input.UserID, input.Message, input.Attachments)
	if receipt, ok := c.queueWhilePreparing(steerCtx, threadID, input.UserID, input.Message, atts, input.Source, input.Intent, input.ReplyTo); ok {
		return SendResult{Steer: &receipt}, nil
	}
	if !c.canSteer(ctx, threadID) {
		return SendResult{}, ErrNoActiveTurn
	}
	receipt, err := c.SteerTurnFrom(steerCtx, threadID, input.Message, atts, input.Source)
	if err != nil {
		return SendResult{}, err
	}
	if !input.AutoWake && c.crewWaker != nil {
		c.crewWaker.ResetBot(threadID)
	}
	return SendResult{Steer: &receipt}, nil
}

// turnActsAs reports whether threadID's live turn acts as userID.
func (c *Coordinator) turnActsAs(threadID, userID string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	m := c.active[threadID]
	return m != nil && strings.TrimSpace(m.actingUser) == strings.TrimSpace(userID)
}

func (c *Coordinator) enqueue(ctx context.Context, qs WorkstreamQueueStore, thread protocol.Thread, input StartTurnInput) (QueueResult, error) {
	q, err := qs.EnqueueThreadMessage(ctx, protocol.QueuedMessage{
		ThreadID:     thread.ID,
		SenderUserID: strings.TrimSpace(input.UserID),
		Message:      input.Message,
		Attachments:  input.Attachments,
		Source:       input.Source,
		Intent:       input.Intent,
		ReplyTo:      cloneTurnReplyRef(input.ReplyTo),
	}, thread.WorkspaceID)
	if err != nil {
		return QueueResult{}, err
	}
	c.broadcastQueue(ctx, thread)
	// The running turn may have ended between the check and the insert: drain now.
	if !c.IsTurnActive(thread.ID) {
		go c.DrainThreadQueue(context.WithoutCancel(ctx), thread.ID)
	}
	return QueueResult{Queued: &q}, nil
}

// WithdrawQueued removes a queued message its sender no longer wants sent.
func (c *Coordinator) WithdrawQueued(ctx context.Context, threadID, queuedID, senderUserID string) (bool, error) {
	qs, ok := c.queueStore()
	if !ok {
		return false, ErrQueueUnavailable
	}
	var withdrawnSource *protocol.MessageSource
	if list, lerr := qs.ListThreadQueuedMessages(ctx, threadID); lerr == nil {
		for _, q := range list {
			if q.ID == queuedID {
				withdrawnSource = q.Source
				break
			}
		}
	}
	removed, err := qs.DeleteThreadQueuedMessage(ctx, threadID, queuedID, senderUserID)
	if err != nil || !removed {
		return removed, err
	}
	if thread, err := c.store.GetThread(ctx, threadID); err == nil {
		if withdrawnSource != nil {
			c.notifyMessagesDropped(thread, []*protocol.MessageSource{withdrawnSource}, false, "")
		}
		c.broadcastQueue(ctx, thread)
	}
	return true, nil
}

// NotifyQueueChanged re-broadcasts a thread's queue (someone's messages were dropped).
func (c *Coordinator) NotifyQueueChanged(ctx context.Context, threadID string) {
	if thread, err := c.store.GetThread(ctx, threadID); err == nil {
		c.broadcastQueue(ctx, thread)
	}
}

// QueuedMessages lists a thread's queued messages (nil when the store can't queue).
func (c *Coordinator) QueuedMessages(ctx context.Context, threadID string) []protocol.QueuedMessage {
	qs, ok := c.queueStore()
	if !ok {
		return nil
	}
	list, err := qs.ListThreadQueuedMessages(ctx, threadID)
	if err != nil {
		return nil
	}
	return list
}

// broadcastQueue tells the thread's audience its queue changed (the whole list, small).
func (c *Coordinator) broadcastQueue(ctx context.Context, thread protocol.Thread) {
	if c.broadcaster == nil {
		return
	}
	queue := c.QueuedMessages(ctx, thread.ID)
	if queue == nil {
		queue = []protocol.QueuedMessage{}
	}
	ev := protocol.WorkspaceEvent{
		WorkspaceID: thread.WorkspaceID,
		Type:        "thread.queue",
		ThreadID:    thread.ID,
		Queue:       queue,
	}
	if !ev.ScopeToThread(thread) {
		return
	}
	c.broadcaster.BroadcastWorkspaceEvent(ev)
}

// drainLocks serializes queue drains and workstream SendOrQueue per thread.
var drainLocks sync.Map // threadID -> *sync.Mutex

func threadDrainLock(threadID string) *sync.Mutex {
	muAny, _ := drainLocks.LoadOrStore(threadID, &sync.Mutex{})
	return muAny.(*sync.Mutex)
}

// DrainThreadQueue starts the next queued run of an idle workstream as a turn acting as its
// sender. It does nothing while a turn runs (that turn's end drains again) or when the queue is
// empty. A run that can't start goes back to the head of the queue unless it can never run (its
// sender left, a validation error): those are dropped so the queue never wedges.
func (c *Coordinator) DrainThreadQueue(ctx context.Context, threadID string) {
	qs, ok := c.queueStore()
	if !ok {
		return
	}
	mu := threadDrainLock(threadID)
	mu.Lock()
	defer mu.Unlock()
	if c.peerOwnsTurn(threadID) || c.crewWakeForwardSet() {
		return // active turn on peer, or draining (hot-reload) generation leaves the queue to the active one
	}
	if c.IsTurnActive(threadID) {
		return
	}
	pending, err := qs.ListThreadQueuedMessages(ctx, threadID)
	if err != nil || len(pending) == 0 {
		return
	}
	// Reserve c.active[threadID] BEFORE claiming from DB so neither a newcomer SendOrQueue nor any
	// direct StartTurn/SendOrSteer caller can jump ahead of the drained run (TON-306).
	slot := &managedTurn{
		threadID:  threadID,
		cancelCtx: func() {},
		startedAt: time.Now(),
		done:      make(chan struct{}),
	}
	c.mu.Lock()
	if c.isRetiringLocked(threadID, "") || c.active[threadID] != nil {
		c.mu.Unlock()
		return
	}
	c.active[threadID] = slot
	c.mu.Unlock()
	defer c.releaseSlot(slot)

	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil || thread.Archived || !protocol.IsWorkstream(thread) {
		return
	}
	for attempt := 0; attempt < db.MaxQueuedMessagesPerThread; attempt++ {
		run, err := qs.ClaimThreadQueuedRun(ctx, threadID)
		if err != nil || len(run) == 0 {
			return
		}
		input := queuedRunInput(run)
		// A message from someone who is no longer a member never runs (captain decision).
		if fresh, err := c.store.GetThread(ctx, threadID); err == nil {
			thread = fresh
		}
		if !protocol.IsWorkstreamMember(thread, input.UserID) {
			if input.Source != nil {
				c.notifyMessagesDropped(thread, []*protocol.MessageSource{input.Source}, false, "")
			}
			c.broadcastQueue(ctx, thread)
			continue
		}
		_, err = c.startTurn(ctx, threadID, input, slot)
		switch {
		case err == nil:
			queuedRetries.Delete(run[0].ID)
			c.broadcastQueue(ctx, thread)
			return
		case queuedRunUnsendable(err):
			// It can never start as sent (an invalid attachment, a sender who left, a device rule):
			// drop it, say so in the log, clear any chat typing reaction / notify chat, and try the next run.
			log.Printf("workstream %s: queued message from %s dropped: %v", threadID, input.UserID, err)
			queuedRetries.Delete(run[0].ID)
			if input.Source != nil {
				c.notifyMessagesDropped(thread, []*protocol.MessageSource{input.Source}, true, err.Error())
			}
			c.broadcastQueue(ctx, thread)
		default:
			// A turn started meanwhile, or something that may pass (database, cloud, route lookup):
			// put the run back at the head. The running turn's end, or the sweeper, sends it. A run
			// that keeps failing is dropped after maxQueuedRunRetries so it can't block the queue.
			if !errors.Is(err, ErrTurnAlreadyActive) {
				if n := noteQueuedRetry(run[0].ID); n > maxQueuedRunRetries {
					log.Printf("workstream %s: queued message from %s dropped after %d failed starts: %v", threadID, input.UserID, n-1, err)
					queuedRetries.Delete(run[0].ID)
					if input.Source != nil {
						c.notifyMessagesDropped(thread, []*protocol.MessageSource{input.Source}, true, err.Error())
					}
					c.broadcastQueue(ctx, thread)
					continue
				}
			}
			if rqErr := qs.RequeueThreadMessages(context.WithoutCancel(ctx), thread.WorkspaceID, run); rqErr != nil {
				log.Printf("workstream %s: requeue failed: %v", threadID, rqErr)
				queuedRetries.Delete(run[0].ID)
				if input.Source != nil {
					c.notifyMessagesDropped(thread, []*protocol.MessageSource{input.Source}, true, rqErr.Error())
				}
			} else if !errors.Is(err, ErrTurnAlreadyActive) {
				log.Printf("workstream %s: queued message kept for a retry: %v", threadID, err)
			}
			c.broadcastQueue(ctx, thread)
			return
		}
	}
}

// queuedRunInput merges a queued run (one sender's consecutive messages) into one turn input.
func queuedRunInput(run []protocol.QueuedMessage) StartTurnInput {
	head := run[0]
	var src *protocol.MessageSource
	if head.Source != nil {
		cp := *head.Source
		if cp.Kind == protocol.MessageSourceConnector && len(run) > 1 {
			var ids []string
			seen := make(map[string]bool, len(run))
			for _, q := range run {
				if q.Source == nil {
					continue
				}
				if mid := strings.TrimSpace(q.Source.ExternalMessageID); mid != "" && !seen[mid] {
					seen[mid] = true
					ids = append(ids, mid)
				}
			}
			if len(ids) > 0 {
				cp.ExternalMessageID = ids[len(ids)-1]
				if len(ids) > 1 {
					cp.MergedMessageIDs = ids[:len(ids)-1]
				}
			}
		}
		src = &cp
	}
	in := StartTurnInput{UserID: head.SenderUserID, Source: src, Intent: head.Intent, ReplyTo: cloneTurnReplyRef(head.ReplyTo)}
	parts := make([]string, 0, len(run))
	for _, q := range run {
		if t := strings.TrimSpace(q.Message); t != "" {
			parts = append(parts, q.Message)
		}
		in.Attachments = append(in.Attachments, q.Attachments...)
	}
	in.Message = strings.Join(parts, "\n\n")
	return in
}

// SweepQueuedThreads drains every workstream queue left from before a restart.
func (c *Coordinator) SweepQueuedThreads(ctx context.Context) {
	qs, ok := c.queueStore()
	if !ok {
		return
	}
	ids, err := qs.ThreadsWithQueuedMessages(ctx)
	if err != nil {
		return
	}
	for _, id := range ids {
		c.DrainThreadQueue(ctx, id)
	}
}

// peerOwnsTurn reports whether an older hot-reload generation still runs threadID's turn.
func (c *Coordinator) peerOwnsTurn(threadID string) bool {
	p := c.peerProxy()
	return p != nil && p.ActiveTurnID(threadID) != ""
}

func (c *Coordinator) crewWakeForwardSet() bool {
	c.cfgMu.RLock()
	defer c.cfgMu.RUnlock()
	return c.crewWakeForward != nil
}

// afterWorkstreamTurn runs when a workstream's turn ends: the queue moves on.
func (c *Coordinator) afterWorkstreamTurn(thread protocol.Thread) {
	if !protocol.IsWorkstream(thread) {
		return
	}
	go c.DrainThreadQueue(context.Background(), thread.ID)
}

// lastMemberSender is who a system wake (a crew update, a timer) on a workstream acts as: the
// person behind its latest human turn, while they are still a member. "" when nobody qualifies:
// the wake then runs as nobody's personal route (captain decision: never as another member).
func (c *Coordinator) lastMemberSender(ctx context.Context, thread protocol.Thread) string {
	last := c.lastIntegrationSender(ctx, thread.ID)
	if last != "" && protocol.IsWorkstreamMember(thread, last) {
		return last
	}
	return ""
}

// ErrWorkstreamNotMember: someone who is not a member of the workstream tried to run a turn in
// it (through a system path; people who aren't members can't see it at all).
var ErrWorkstreamNotMember = errors.New("only the workstream's members can run turns in it")

// ErrWorkstreamNoSender: a system wake on a workstream whose last human sender is no longer a
// member, so there is nobody it may act as.
var ErrWorkstreamNoSender = errors.New("workstream wake skipped: its last sender is no longer a member")

// snapshotCloudBotHome saves a cloud captain's home files so a reclaimed sandbox comes back with
// them. Best effort, after the turn's absorb already read them.
func (c *Coordinator) snapshotCloudBotHome(thread protocol.Thread, files bothome.Files) {
	if !thread.IsCaptain || !db.IsCloudTargetID(thread.TargetID) {
		return
	}
	ss, ok := c.store.(BotHomeSnapshotStore)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	next := db.BotHomeSnapshot{Soul: files.Soul, Memory: files.Memory, CrewRules: files.CrewRules, Notes: files.Notes}
	// A file still at its starter text whose saved copy has real content was not restored (a
	// failed restore, a home another path created): keep the saved text, never the starter.
	if prev, found, err := ss.GetBotHomeSnapshot(ctx, thread.ID); err == nil && found {
		tmp := files
		for _, f := range homeFileSlots(&tmp, prev, thread) {
			if f.starter && strings.TrimSpace(f.saved) != "" {
				switch f.name {
				case bothome.SoulFile:
					next.Soul = f.saved
				case bothome.MemoryFile:
					next.Memory = f.saved
				case bothome.CrewRulesFile:
					next.CrewRules = f.saved
				case bothome.NotesFile:
					next.Notes = f.saved
				}
			}
		}
	}
	if err := ss.SaveBotHomeSnapshot(ctx, thread.ID, next); err != nil {
		log.Printf("bot home snapshot for %s: %v", thread.ID, err)
	}
}

// ensureBotHome is bothome.Ensure, then (a cloud captain) the saved home snapshot restored into
// any file that still holds its starter text: a fresh sandbox, or a home another path created
// first (an integration turn, the files API). Snapshot text goes over stdin (WriteFile), never
// into the Ensure script, so a large MEMORY.md can't exceed argv limits. Restoring is idempotent:
// a file the captain already changed is never overwritten.
func (c *Coordinator) ensureBotHome(ctx context.Context, thread protocol.Thread, execTarget target.ExecutionTarget, spec bothome.Spec) (bothome.Files, error) {
	files, err := bothome.Ensure(ctx, execTarget, spec)
	if err != nil || !thread.IsCaptain || !db.IsCloudTargetID(thread.TargetID) {
		return files, err
	}
	ss, ok := c.store.(BotHomeSnapshotStore)
	if !ok {
		return files, nil
	}
	snap, found, serr := ss.GetBotHomeSnapshot(ctx, thread.ID)
	if serr != nil || !found {
		return files, nil
	}
	for _, f := range homeFileSlots(&files, snap, thread) {
		if strings.TrimSpace(f.saved) == "" || !f.starter || f.saved == *f.dst {
			continue
		}
		if werr := bothome.WriteFile(ctx, execTarget, files.Dir, f.name, f.saved); werr != nil {
			log.Printf("bot home restore for %s: %s: %v", thread.ID, f.name, werr)
			continue
		}
		*f.dst = f.saved
	}
	return files, nil
}

// homeFileSlot is one home file: its current text, whether that is still the starter seed, and
// the snapshot's text for it.
type homeFileSlot struct {
	name    string
	dst     *string
	starter bool
	saved   string
}

func homeFileSlots(files *bothome.Files, snap db.BotHomeSnapshot, thread protocol.Thread) []homeFileSlot {
	isStarter := func(cur, seed string) bool {
		return strings.TrimSpace(cur) == "" || strings.TrimSpace(cur) == strings.TrimSpace(seed)
	}
	return []homeFileSlot{
		{bothome.SoulFile, &files.Soul, isStarter(files.Soul, bothome.StarterSoul(thread.Title, thread.CaptainDescription)), snap.Soul},
		{bothome.MemoryFile, &files.Memory, isStarter(files.Memory, bothome.MemorySeed), snap.Memory},
		{bothome.CrewRulesFile, &files.CrewRules, isStarter(files.CrewRules, bothome.CrewRulesSeed), snap.CrewRules},
		{bothome.NotesFile, &files.Notes, isStarter(files.Notes, bothome.NotesSeed), snap.Notes},
	}
}

// workstreamSender is the sender shown on a live turn drawn as a chat ("" elsewhere: other
// threads keep the person out of the stream).
func workstreamSender(thread protocol.Thread, userID string) string {
	if !protocol.UsesChatLayout(thread) {
		return ""
	}
	return strings.TrimSpace(userID)
}

// RunQueueSweeper drains leftover workstream queues shortly after start and then every
// interval, until ctx ends.
func (c *Coordinator) RunQueueSweeper(ctx context.Context, interval time.Duration) {
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			c.SweepQueuedThreads(ctx)
			timer.Reset(interval)
		}
	}
}

// WorkstreamPerson is one member of a workstream as the captain's preamble names them.
type WorkstreamPerson struct {
	UserID string
	Name   string
	Owner  bool
}

// WorkstreamPeopleProvider resolves a workstream's members to names (owner first).
type WorkstreamPeopleProvider func(ctx context.Context, thread protocol.Thread) []WorkstreamPerson

// SetWorkstreamPeopleProvider wires member name lookup for the workstream preamble.
func (c *Coordinator) SetWorkstreamPeopleProvider(fn WorkstreamPeopleProvider) {
	c.cfgMu.Lock()
	c.workstreamPeople = fn
	c.cfgMu.Unlock()
}

// workstreamSection is "## Your workstream" (TON-228): you are a team's captain, who is in it,
// who wrote this message, the goal, runtime and primary issue. Empty for personal captains.
func workstreamSection(in BotPreambleInput, setup BotSetup) string {
	if !protocol.IsWorkstream(in.Bot) {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## Your workstream\n\n")
	sb.WriteString("You are this workstream's captain: a team's shared captain. Several people chat with you here, and every message they send gets an answer from you. ")
	sb.WriteString("Each human message starts with `[from <name>]`: address that person by name, keep track of who asked for what, and when people disagree, say so and ask them to decide rather than picking a side. ")
	sb.WriteString("Messages that arrive while you work wait until your turn ends; several in a row from one person come as one message.\n")
	if len(in.Members) > 0 {
		names := make([]string, 0, len(in.Members))
		for _, m := range in.Members {
			n := m.Name
			if m.Owner {
				n += " (owner)"
			}
			names = append(names, n)
		}
		sb.WriteString("- Members: " + strings.Join(names, ", ") + ".\n")
	}
	if s := strings.TrimSpace(in.Sender); s != "" {
		sb.WriteString("- This message is from " + s + ".\n")
	}
	if in.Bot.BotConfig != nil && in.Bot.BotConfig.Workstream != nil {
		if g := strings.TrimSpace(in.Bot.BotConfig.Workstream.Goal); g != "" {
			sb.WriteString("- Goal (set by the members; work toward it, report progress against it):\n" + quoteLines(collapseCaptainPreview(g, 1200)) + "\n")
		}
	}
	if cw := setup.crewWhere(); cw != "" {
		sb.WriteString("- Runtime: this workstream runs on " + setup.where() + "; its crew default to " + cw + ".\n")
	} else {
		sb.WriteString("- Runtime: this workstream and its crew run on " + setup.where() + "; omit `--target`/`--machine` when starting crew so they inherit this runtime.\n")
	}
	sb.WriteString("- You have full Captain capabilities for one-time requests and long-running work. Use crew in isolated worktrees, Flows, Drive, Memory and Outcomes. Wait for human budget approval before spending on an Outcome. Put renders and reports the team should see in Drive.\n")
	sb.WriteString("- Explore and execute independently. Do not interfere with other Workstreams or personal Captains unless explicitly asked by a human. Keep your work, messages and files within this team.\n")
	if code := in.WorkstreamIssueCode; code != "" {
		sb.WriteString("- Your primary tracking issue is `" + code + "`. Keep its status accurate with `ton issues update " + code + " --status <status>` as work progresses from in_progress to in_review to done. Waiting on a human: `ton issues ask " + code + " --question ...`, never a bare needs_you. Mark done only when the agreed work is complete.")
	}
	return sb.String()
}

func quoteLines(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = "  > " + l
	}
	return strings.Join(lines, "\n")
}

// workstreamPeopleFor fills the preamble's people for a workstream turn.
func (c *Coordinator) workstreamPeopleFor(ctx context.Context, thread protocol.Thread, sender string) ([]WorkstreamPerson, string) {
	if !protocol.IsWorkstream(thread) {
		return nil, ""
	}
	c.cfgMu.RLock()
	fn := c.workstreamPeople
	c.cfgMu.RUnlock()
	if fn == nil {
		return nil, ""
	}
	pctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	people := fn(pctx, thread)
	name := ""
	for _, p := range people {
		if p.UserID == strings.TrimSpace(sender) {
			name = p.Name
		}
	}
	return people, name
}

// workstreamMessagePrefix is the "[from <name>]" line a workstream message starts with, so
// the captain knows who is talking ("" for a system wake or an unknown sender).
func workstreamMessagePrefix(people []WorkstreamPerson, sender string) string {
	sender = strings.TrimSpace(sender)
	if sender == "" {
		return ""
	}
	for _, p := range people {
		if p.UserID == sender && strings.TrimSpace(p.Name) != "" {
			return "[from " + strings.TrimSpace(p.Name) + "]\n"
		}
	}
	return ""
}

// ErrWorkstreamHistoryShared: in a workstream, a person may only rewrite their own message, and
// only when nobody else wrote after it (editing or rewinding deletes every later turn).
var ErrWorkstreamHistoryShared = errors.New("in a workstream you can only edit or rewind your own latest messages; other members wrote after this one")

// checkWorkstreamRewrite refuses an edit or rewind of turnID on a workstream unless it is the
// sender's own message and every later turn is theirs (or the system's). The system (no sender)
// is never refused here.
func (c *Coordinator) checkWorkstreamRewrite(ctx context.Context, thread protocol.Thread, turnID, sender string) error {
	if !protocol.IsWorkstream(thread) {
		return nil
	}
	sender = strings.TrimSpace(sender)
	if sender == "" {
		return nil
	}
	turns, err := c.store.ListTurns(ctx, thread.ID)
	if err != nil {
		return err
	}
	found := false
	for _, t := range turns {
		if t.ID == turnID {
			found = true
			if strings.TrimSpace(t.UserID) != sender {
				return ErrWorkstreamHistoryShared
			}
			continue
		}
		if found {
			if u := strings.TrimSpace(t.UserID); u != "" && u != sender {
				return ErrWorkstreamHistoryShared
			}
		}
	}
	return nil
}

// queuedRunUnsendable reports whether a queued run can never start as sent, so retrying it would
// only wedge the queue: invalid input, the workstream membership rules, a device the thread may
// not use. Typed errors only: a transient failure that mentions an attachment stays retryable.
func queuedRunUnsendable(err error) bool {
	switch {
	case errors.Is(err, ErrMessageRequired), errors.Is(err, ErrInvalidInput),
		errors.Is(err, ErrWorkstreamNotMember), errors.Is(err, ErrWorkstreamNoSender),
		errors.Is(err, ErrWorkstreamCloudOnly), errors.Is(err, ErrSenderNotDeviceOwner),
		errors.Is(err, ErrSideThreadHarnessLocked), errors.Is(err, ErrParentThreadUnavailable):
		return true
	}
	return false
}

// maxQueuedRunRetries bounds how often one queued run is put back after a start error that
// looked transient; past it the run is dropped, so a permanent failure (Cloud turned off, the
// target removed) never wedges everyone behind it.
const maxQueuedRunRetries = 5

// queuedRetries counts start failures per queued message (head of a run), in memory: a restart
// gives a run a fresh allowance, which is fine (the sweeper is slow).
var queuedRetries sync.Map // queued message id -> *atomic.Int32

func noteQueuedRetry(id string) int32 {
	v, _ := queuedRetries.LoadOrStore(id, new(atomic.Int32))
	return v.(*atomic.Int32).Add(1)
}
