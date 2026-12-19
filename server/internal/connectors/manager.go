// Package connectors routes external conversations (Lark chats, GitHub issues and pull requests)
// into bot threads and sends the bots' replies back. A Manager owns one runner per enabled
// connector: Lark keeps a long connection open, GitHub polls repositories through the user's
// own `gh` login. Inbound messages reach the bot through the turn coordinator's SendOrSteer
// with the header `[via <kind> · conversation <id> · from <sender> · <where>]`; bots answer with
// `ton connectors reply <conversationId> "..."`.
package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Store is the persistence the manager needs (satisfied by *db.DB).
type Store interface {
	ListConnectors(ctx context.Context, workspaceID string) ([]protocol.Connector, error)
	GetConnector(ctx context.Context, id string) (protocol.Connector, error)
	UpdateConnectorStatus(ctx context.Context, id, status, lastError string) error
	UpdateConnectorState(ctx context.Context, id string, state json.RawMessage) error
	UpsertExternalConversation(ctx context.Context, e protocol.ExternalConversation) (protocol.ExternalConversation, error)
	GetExternalConversation(ctx context.Context, id string) (protocol.ExternalConversation, error)
	MarkConnectorMessage(ctx context.Context, connectorID, externalID string) (bool, error)
	UnmarkConnectorMessage(ctx context.Context, connectorID, externalID string) error
	PruneConnectorMessages(ctx context.Context, maxAge time.Duration) error
	// ClearConversationTyping forgets the typing reaction of a conversation only while it is still
	// the given one (a targeted update, so a newer message's meta is never overwritten).
	ClearConversationTyping(ctx context.Context, conversationID, typingMessageID, typingReactionID string) error
}

// AllConnectorsLister lists every workspace's connectors. When the Store implements it the
// manager runs all of them, not only the default workspace's (multi-workspace servers).
type AllConnectorsLister interface {
	ListAllConnectors(ctx context.Context) ([]protocol.Connector, error)
}

// ThreadGetter looks up threads. When the Store implements it (the real *db.DB does), the
// manager checks that a connector's bot is still a captain before running it or delivering to
// it: only captains can be connected to chat apps, so a connector bound to a plain thread, a
// crew thread or a subagent never starts and never delivers.
type ThreadGetter interface {
	GetThread(ctx context.Context, id string) (protocol.Thread, error)
}

// WorkspaceOwnerResolver finds who a message runs as when no person is known: the user who
// created the connector's captain, else the connector workspace's first owner.
type WorkspaceOwnerResolver interface {
	WorkspaceOwnerUserID(ctx context.Context, workspaceID string) (string, error)
}

// connectorOwner is the ton618 user a message runs as when no person is known (GitHub
// comments; Lark messages always carry their linked sender). It used to be the server's local
// default user, which is not even a member of other workspaces on a multi-workspace server.
func (m *Manager) connectorOwner(ctx context.Context, c protocol.Connector) string {
	if tg, ok := m.deps.Store.(ThreadGetter); ok {
		if t, err := tg.GetThread(ctx, c.BotID); err == nil && t.CreatedByUserID != "" {
			return t.CreatedByUserID
		}
	}
	if r, ok := m.deps.Store.(WorkspaceOwnerResolver); ok && c.WorkspaceID != "" {
		if uid, err := r.WorkspaceOwnerUserID(ctx, c.WorkspaceID); err == nil && uid != "" {
			return uid
		}
	}
	return db.DefaultUserID
}

// ErrBotNotCaptain is returned when a connector's bot thread is not a captain.
var ErrBotNotCaptain = errors.New("only captains can be connected to a chat app")

// checkCaptain reports ErrBotNotCaptain when c's bot exists but is not a captain. Lookup errors
// other than not-found are ignored (the coordinator rejects unknown threads anyway).
func (m *Manager) checkCaptain(ctx context.Context, c protocol.Connector) error {
	tg, ok := m.deps.Store.(ThreadGetter)
	if !ok {
		return nil
	}
	t, err := tg.GetThread(ctx, c.BotID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return fmt.Errorf("%w: bot %s not found", ErrBotNotCaptain, c.BotID)
		}
		return nil
	}
	if !t.IsCaptain {
		return fmt.Errorf("%w: thread %s is not a captain", ErrBotNotCaptain, c.BotID)
	}
	return nil
}

// Sender delivers a message into a bot thread (satisfied by *turn.Coordinator).
type Sender interface {
	SendOrSteer(ctx context.Context, threadID string, input turn.StartTurnInput) (turn.SendResult, error)
}

// QueueSender delivers a message into a Workstream thread, steering if the live turn belongs to
// the same sender or queueing server-side when another member's turn is running (satisfied by
// *turn.Coordinator, TON-228).
type QueueSender interface {
	SendOrQueue(ctx context.Context, threadID string, input turn.StartTurnInput) (turn.QueueResult, error)
}

// ChatBindingStore reads persisted Workstream-to-chat-group bindings (satisfied by *db.DB).
type ChatBindingStore interface {
	GetChatBindingByConnector(ctx context.Context, connectorID string) (protocol.ChatBinding, error)
	GetChatBindingByThread(ctx context.Context, threadID string) (protocol.ChatBinding, error)
}

// IdleWaiter waits until a thread has no live turn (optional on a Sender; the coordinator
// implements it).
type IdleWaiter interface {
	WaitThreadIdle(ctx context.Context, threadID string) error
}

// Broadcaster pushes workspace events to the UI (satisfied by *realtime.Hub).
type Broadcaster interface {
	BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent)
}

// GHRunner runs `gh <args>` as the local user (stdin optional) and returns stdout.
// A non-zero exit is an error carrying gh's first stderr line.
type GHRunner interface {
	Run(ctx context.Context, args []string, stdin []byte) (string, error)
}

// Deps wires a Manager. Store and Sender are required; the rest have defaults.
type Deps struct {
	Store       Store
	Sender      Sender
	Broadcaster Broadcaster
	GH          GHRunner
	Logger      *log.Logger
	WorkspaceID string

	// Identities links external chat senders to ton618 users (account binding).
	Identities IdentityStore
	// Issues files ton618 issues for the /issue chat command (nil: /issue is unavailable).
	Issues IssueCreator
	// Attachments persists inbound chat media (images and files) into blobstore so they appear as
	// real attachments in chat and materialize onto targets. Optional (nil keeps inline images).
	Attachments AttachmentSaver
	// PublicURL is the browser-facing base URL used in account binding links.
	PublicURL string

	// Providers registers additional or custom ChatProvider implementations (e.g. a stub "slack"
	// provider in tests). The built-in Lark provider is registered automatically unless overridden.
	Providers []ChatProvider

	// NewLarkAPI and NewLarkStream build Lark clients (default: the official SDK). Tests pass fakes.
	NewLarkAPI    func(cfg protocol.LarkConnectorConfig) LarkAPI
	NewLarkStream LarkStreamFactory

	// RestartBackoff is the first wait before restarting a failed runner (doubles up to MaxBackoff).
	RestartBackoff time.Duration
	MaxBackoff     time.Duration
	// SendRetryDelay is the wait between delivery retries while the bot's turn cannot take input.
	SendRetryDelay time.Duration
}

// Manager owns the connector runners and the reply path.
type Manager struct {
	deps Deps
	log  *log.Logger

	reloadMu sync.Mutex // serializes Reload/Start/Close
	mu       sync.Mutex
	baseCtx  context.Context
	cancel   context.CancelFunc
	runners  map[string]*runnerHandle
	statuses map[string]statusEntry
	// workspaces maps connector id to its workspace, so connectors.updated reaches that
	// workspace's clients (an untagged event only reaches the default workspace).
	workspaces map[string]string
	providers  map[protocol.ConnectorKind]ChatProvider
	larkAPIs   map[string]cachedLarkAPI
	closed     bool
	// convLocks serializes integration-thread creation per conversation.
	convLocks conversationLocks
	// profiles caches chat display names and avatars (people and chats) for conversation titles.
	profiles larkProfileCache
	// scopes remembers connectors whose app lacks the scopes for names (TON-90).
	scopes scopeFlags
	// repliedMsg remembers (conversationID|messageID) pairs that ReplyWith already answered, so
	// NotifyTurnCompleted never double-posts when the agent already called ReplyWith, even when
	// multiple queued messages exist in the same workstream group.
	repliedMsg map[string]struct{}
	// typingByMsg tracks live typing handles keyed by (conversationID|messageID) so concurrent
	// queued workstream messages each clear their own message's typing reaction on reply.
	typingByMsg map[string]ChatTypingHandle
}

type runnerHandle struct {
	cancel context.CancelFunc
	done   chan struct{}
}

type statusEntry struct {
	status, lastError string
}

type cachedLarkAPI struct {
	key string
	api LarkAPI
}

// runner is one connector's long-running loop. run returns nil when ctx ends, or the error that
// stopped it (the manager records it and restarts the runner after a backoff).
type runner interface {
	run(ctx context.Context, rep *reporter) error
}

// NewManager builds a Manager; call Start to launch the enabled connectors.
func NewManager(deps Deps) *Manager {
	if deps.Logger == nil {
		deps.Logger = log.New(log.Writer(), "[connectors] ", log.LstdFlags)
	}
	if deps.WorkspaceID == "" {
		deps.WorkspaceID = db.DefaultWorkspaceID
	}
	if deps.NewLarkAPI == nil {
		deps.NewLarkAPI = newSDKLarkAPI
	}
	if deps.NewLarkStream == nil {
		deps.NewLarkStream = newSDKLarkStream
	}
	if deps.RestartBackoff <= 0 {
		deps.RestartBackoff = 30 * time.Second
	}
	if deps.MaxBackoff <= 0 {
		deps.MaxBackoff = 10 * time.Minute
	}
	if deps.SendRetryDelay <= 0 {
		deps.SendRetryDelay = 3 * time.Second
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{
		deps:        deps,
		log:         deps.Logger,
		baseCtx:     ctx,
		cancel:      cancel,
		runners:     make(map[string]*runnerHandle),
		statuses:    make(map[string]statusEntry),
		workspaces:  make(map[string]string),
		providers:   make(map[protocol.ConnectorKind]ChatProvider),
		larkAPIs:    make(map[string]cachedLarkAPI),
		repliedMsg:  make(map[string]struct{}),
		typingByMsg: make(map[string]ChatTypingHandle),
	}
	m.providers[protocol.ConnectorKindLark] = &larkProvider{m: m}
	for _, p := range deps.Providers {
		if p != nil && p.Kind() != "" {
			m.providers[p.Kind()] = p
		}
	}
	return m
}

// RegisterProvider registers (or replaces) a ChatProvider for its ConnectorKind.
func (m *Manager) RegisterProvider(p ChatProvider) {
	if p == nil || p.Kind() == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.providers[p.Kind()] = p
}

// Provider returns the registered ChatProvider for kind, if any.
func (m *Manager) Provider(kind protocol.ConnectorKind) (ChatProvider, bool) {
	return m.provider(kind)
}

func (m *Manager) provider(kind protocol.ConnectorKind) (ChatProvider, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.providers[kind]
	return p, ok
}

func (m *Manager) cleanName(kind protocol.ConnectorKind, name string) string {
	if p, ok := m.provider(kind); ok {
		return cleanProviderName(p, name)
	}
	return strings.TrimSpace(name)
}

// Start launches a runner for every enabled connector and marks disabled ones.
func (m *Manager) Start(ctx context.Context) {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	var list []protocol.Connector
	var err error
	if all, ok := m.deps.Store.(AllConnectorsLister); ok {
		list, err = all.ListAllConnectors(ctx)
	} else {
		list, err = m.deps.Store.ListConnectors(ctx, m.deps.WorkspaceID)
	}
	if err != nil {
		m.log.Printf("list connectors: %v", err)
		return
	}
	_ = m.deps.Store.PruneConnectorMessages(ctx, 30*24*time.Hour)
	if p, ok := m.deps.Identities.(BindTokenPruner); ok {
		if err := p.PruneBindTokens(ctx, larkBindKeep); err != nil {
			m.log.Printf("prune bind tokens: %v", err)
		}
		go m.pruneBindTokensLoop(p, larkBindPruneEvery)
	}
	for _, c := range list {
		m.apply(c)
	}
	// Conversations that ran in a captain's main thread before integration threads get one of
	// their own now (migration 031 detached them), off the request path.
	go func(list []protocol.Connector) {
		mctx, cancel := context.WithTimeout(m.baseCtx, 2*time.Minute)
		defer cancel()
		for _, c := range list {
			m.MigrateLegacyConversations(mctx, c)
		}
	}(list)
	m.broadcast("", "")
}

// pruneBindTokensLoop clears expired links' held messages and drops old link rows every
// interval until the manager closes (TON-131: not only at start).
func (m *Manager) pruneBindTokensLoop(p BindTokenPruner, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-m.baseCtx.Done():
			return
		case <-t.C:
			ctx, cancel := context.WithTimeout(m.baseCtx, 30*time.Second)
			if err := p.PruneBindTokens(ctx, larkBindKeep); err != nil && m.baseCtx.Err() == nil {
				m.log.Printf("prune bind tokens: %v", err)
			}
			cancel()
		}
	}
}

// Reload restarts (or stops) the runner of connector id after it was created, changed or deleted.
func (m *Manager) Reload(ctx context.Context, id string) {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	m.stopRunner(id)
	m.mu.Lock()
	delete(m.larkAPIs, id)
	m.mu.Unlock()
	c, err := m.deps.Store.GetConnector(ctx, id)
	if err != nil {
		m.broadcast(id, "")
		m.mu.Lock()
		delete(m.statuses, id)
		delete(m.workspaces, id)
		m.mu.Unlock()
		return
	}
	m.apply(c)
	m.broadcast(id, "")
}

// Close stops every runner and waits up to ctx for them to exit.
func (m *Manager) Close(ctx context.Context) {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	m.mu.Lock()
	m.closed = true
	handles := make([]*runnerHandle, 0, len(m.runners))
	for id, h := range m.runners {
		handles = append(handles, h)
		delete(m.runners, id)
	}
	m.mu.Unlock()
	m.cancel()
	for _, h := range handles {
		select {
		case <-h.done:
		case <-ctx.Done():
			return
		}
	}
}

// apply starts the runner for an enabled connector or records it as disabled, replacing any
// runner the connector already has. Callers hold reloadMu.
func (m *Manager) apply(c protocol.Connector) {
	m.stopRunner(c.ID)
	m.mu.Lock()
	m.workspaces[c.ID] = c.WorkspaceID
	m.mu.Unlock()
	if !c.Enabled {
		m.setStatus(c.ID, protocol.ConnectorStatusDisabled, "")
		return
	}
	cctx, ccancel := context.WithTimeout(m.baseCtx, 5*time.Second)
	err := m.checkCaptain(cctx, c)
	ccancel()
	if err != nil {
		m.log.Printf("connector %s not started: %v", c.ID, err)
		m.setStatus(c.ID, protocol.ConnectorStatusError, err.Error()+". Reconnect it from a captain's Setup › Messaging.")
		return
	}
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(m.baseCtx)
	h := &runnerHandle{cancel: cancel, done: make(chan struct{})}
	m.runners[c.ID] = h
	m.mu.Unlock()
	go m.supervise(ctx, h, c)
}

func (m *Manager) stopRunner(id string) {
	m.mu.Lock()
	h := m.runners[id]
	delete(m.runners, id)
	m.mu.Unlock()
	if h == nil {
		return
	}
	h.cancel()
	select {
	case <-h.done:
	case <-time.After(15 * time.Second):
		m.log.Printf("connector %s: runner did not stop within 15s", id)
	}
}

// supervise runs a connector's runner until ctx ends, restarting it with backoff after failures.
func (m *Manager) supervise(ctx context.Context, h *runnerHandle, c protocol.Connector) {
	defer close(h.done)
	backoff := m.deps.RestartBackoff
	for {
		rep := &reporter{m: m, id: c.ID}
		rep.set(protocol.ConnectorStatusStarting, "")
		var err error
		r, buildErr := m.newRunner(c)
		if buildErr != nil {
			err = buildErr
		} else {
			err = runSafely(ctx, r, rep)
		}
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			err = errors.New("connector stopped unexpectedly")
		}
		m.log.Printf("connector %s (%s %q): %v; retrying in %s", c.ID, c.Kind, c.Name, err, backoff)
		rep.set(protocol.ConnectorStatusError, err.Error())
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		backoff *= 2
		if backoff > m.deps.MaxBackoff {
			backoff = m.deps.MaxBackoff
		}
		if fresh, gerr := m.deps.Store.GetConnector(ctx, c.ID); gerr == nil {
			c = fresh
		}
	}
}

func runSafely(ctx context.Context, r runner, rep *reporter) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("connector panicked: %v", p)
		}
	}()
	return r.run(ctx, rep)
}

func (m *Manager) newRunner(c protocol.Connector) (runner, error) {
	if p, ok := m.provider(c.Kind); ok {
		if err := p.ValidateConfig(c); err != nil {
			return nil, err
		}
		return &chatRunner{m: m, provider: p, conn: c}, nil
	}
	switch c.Kind {
	case protocol.ConnectorKindGitHub:
		if c.GitHub == nil {
			return nil, errors.New("github config is missing")
		}
		return &githubRunner{m: m, conn: c, cfg: *c.GitHub}, nil
	default:
		return nil, fmt.Errorf("unknown connector kind %q", c.Kind)
	}
}

// reporter records a runner's status (DB + connectors.updated broadcast), skipping no-op writes.
type reporter struct {
	m  *Manager
	id string
}

func (r *reporter) set(status, lastError string) { r.m.setStatus(r.id, status, lastError) }
func (r *reporter) running(notice string)        { r.set(protocol.ConnectorStatusRunning, notice) }
func (r *reporter) fail(err error) {
	if err != nil {
		r.set(protocol.ConnectorStatusError, err.Error())
	}
}

// runnerStatus is the runner state this process last recorded for connector id ("" when none).
func (m *Manager) runnerStatus(id string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.statuses[id].status
}

func (m *Manager) setStatus(id, status, lastError string) {
	lastError = truncateRunes(lastError, 500)
	m.mu.Lock()
	prev, ok := m.statuses[id]
	if ok && prev.status == status && prev.lastError == lastError {
		m.mu.Unlock()
		return
	}
	m.statuses[id] = statusEntry{status: status, lastError: lastError}
	m.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := m.deps.Store.UpdateConnectorStatus(ctx, id, status, lastError); err != nil && !errors.Is(err, db.ErrNotFound) {
		m.log.Printf("connector %s: record status: %v", id, err)
	}
	m.broadcast(id, status)
}

// broadcast tells connector id's workspace that connectors changed ("" id: every workspace the
// manager has seen, used after Start).
func (m *Manager) broadcast(id, status string) {
	if m.deps.Broadcaster == nil {
		return
	}
	m.mu.Lock()
	var targets []string
	if id != "" {
		targets = []string{m.workspaces[id]}
	} else {
		seen := map[string]bool{}
		for _, ws := range m.workspaces {
			if !seen[ws] {
				seen[ws] = true
				targets = append(targets, ws)
			}
		}
		if len(targets) == 0 {
			targets = []string{""}
		}
	}
	m.mu.Unlock()
	for _, ws := range targets {
		m.deps.Broadcaster.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			WorkspaceID: ws,
			Type:        protocol.ConnectorsUpdatedEvent,
			Status:      status,
		})
	}
}

// --- Inbound delivery ---

// inbound is one external message bound for a bot.
type inbound struct {
	externalID  string // dedupe key, e.g. "lark:om_x" or "gh:comment:123"
	externalKey string // conversation key, e.g. "lark:oc_x" or "github:o/r#12"
	sender      string
	where       string
	text        string
	meta        protocol.ExternalConversationMeta
	// userID is the ton618 user the sender is linked to ("" = the workspace owner).
	userID string
	// attachments are images delivered with the turn.
	attachments []protocol.TurnAttachment
	// preview is the conversation's "last message" text when text carries extra context.
	preview string
	// displayName is the person (DM) or chat (group) name shown for the conversation.
	displayName string
	// avatarURL is the resolved person (DM) or group chat avatar URL.
	avatarURL string
	// senderName is the sender's display name for the conversation log and the turn header.
	senderName string
	// metaSender is what the conversation remembers as its latest sender (meta.sender). For Lark
	// it is only ever the Lark name, never a linked ton618 account's, because a DM falls back to
	// meta.sender for its title (TON-90). Empty means use sender.
	metaSender string
	// onPaused runs instead of delivery when the conversation is paused.
	onPaused func()
}

// ErrConversationPaused is returned by deliver when the owner paused the conversation: the
// message is logged but the captain does not answer it.
var ErrConversationPaused = errors.New("conversation is paused")

// deliver upserts the conversation and sends the message into the bot thread, retrying briefly
// while the bot's live turn cannot take input. It returns the conversation id.
func (m *Manager) deliver(ctx context.Context, c protocol.Connector, in inbound) (string, error) {
	// Inbound chat messages only ever go to the bound captain's conversation; crew threads and
	// subagents never receive them directly (the captain may start crew to do the work).
	if err := m.checkCaptain(ctx, c); err != nil {
		return "", err
	}
	meta := in.meta
	meta.Sender = firstNonEmpty(in.metaSender, in.sender)
	meta.Where = in.where
	meta.LastMessageID = in.externalID
	meta.LastMessageText = truncateRunes(firstNonEmpty(in.preview, in.text), 280)
	meta.LastMessageAt = time.Now().UTC().Format(time.RFC3339Nano)
	boundGroupID, boundGroupName := m.boundGroup(ctx, c)
	_, isWorkstream, wsErr := m.isWorkstreamBot(ctx, c.BotID)
	if wsErr != nil {
		return "", wsErr
	}
	directToBot := boundGroupID != "" || isWorkstream
	integration := !directToBot && m.integrationsEnabled(ctx, c)
	threadID := c.BotID
	if integration {
		threadID = "" // linked to the conversation's integration thread below
	}
	convDisplayName := in.displayName
	if convDisplayName == "" && boundGroupName != "" {
		convDisplayName = boundGroupName
	}
	upsertInput := protocol.ExternalConversation{
		ConnectorID: c.ID,
		ExternalKey: in.externalKey,
		ThreadID:    threadID,
		Meta:        meta,
		DisplayName: m.cleanName(c.Kind, convDisplayName),
		AvatarURL:   strings.TrimSpace(in.avatarURL),
	}
	// On a bound-group Workstream thread where the conversation already exists, defer overwriting
	// conv.Meta.ReplyToMessageID until SendOrSteer accepts this message so a second sender waiting
	// in WaitThreadIdle never clobbers the running turn's reply target.
	var conv protocol.ExternalConversation
	var err error
	deferredUpsert := false
	if directToBot {
		if existing, ok := m.findConversation(ctx, c.ID, in.externalKey); ok && existing.ThreadID == threadID {
			conv = existing
			deferredUpsert = true
		}
	}
	if !deferredUpsert {
		conv, err = m.deps.Store.UpsertExternalConversation(ctx, upsertInput)
		if err != nil {
			return "", err
		}
	}
	if meta.TypingMessageID != "" && meta.TypingReactionID != "" {
		m.rememberTyping(conv.ID, ChatTypingHandle{MessageID: meta.TypingMessageID, ReactionID: meta.TypingReactionID})
	}
	m.logMessage(ctx, protocol.ConversationMessage{
		ConversationID: conv.ID,
		Direction:      "in",
		SenderKind:     "external",
		SenderID:       meta.SenderOpenID,
		SenderName:     m.cleanName(c.Kind, firstNonEmpty(in.senderName, in.sender)),
		Text:           firstNonEmpty(in.preview, in.text),
		ExternalID:     in.externalID,
	})
	if conv.Paused {
		if in.onPaused != nil {
			in.onPaused()
		}
		m.broadcast(c.ID, "")
		return conv.ID, ErrConversationPaused
	}
	text := strings.ReplaceAll(in.text, "<conversationId>", conv.ID)
	if integration {
		th, _, err := m.conversationThread(ctx, c, conv)
		if err != nil {
			return conv.ID, err
		}
		threadID = th.ID
		legacyCode := ""
		if conv.LegacyThreadID != "" {
			if lt, err := m.deps.Store.(ThreadGetter).GetThread(ctx, conv.LegacyThreadID); err == nil {
				legacyCode = lt.Code
			}
		}
		if note := legacyHistoryNote(conv, th, legacyCode); note != "" {
			text = note + "\n\n" + text
		}
	}
	if m.deps.Attachments != nil && len(in.attachments) > 0 && threadID != "" {
		for _, att := range in.attachments {
			if strings.TrimSpace(att.BlobID) != "" {
				if berr := m.deps.Attachments.BindAttachmentToThread(ctx, att.BlobID, threadID); berr != nil {
					m.log.Printf("connector %s: bind attachment %s to thread %s: %v", c.ID, att.BlobID, threadID, berr)
				}
			}
		}
	}
	msg := FormatInboundMessage(c.Kind, conv.ID, in.sender, in.where, text)
	userID := in.userID
	if userID == "" {
		userID = m.connectorOwner(ctx, c)
	}
	defer m.broadcast(c.ID, "")
	sourceTitle := oneLine(in.where, "")
	if directToBot {
		sourceTitle = oneLine(firstNonEmpty(convDisplayName, in.where), "")
	}
	startInput := turn.StartTurnInput{
		Message:     msg,
		Attachments: in.attachments,
		UserID:      userID,
		Source: &protocol.MessageSource{
			Kind:              protocol.MessageSourceConnector,
			Via:               string(c.Kind),
			ConversationID:    conv.ID,
			ExternalMessageID: in.meta.ReplyToMessageID,
			Author:            oneLine(firstNonEmpty(in.senderName, in.sender), ""),
			Title:             sourceTitle,
		},
	}
	waiter, canWait := m.deps.Sender.(IdleWaiter)
	// Workstream threads queue messages server-side when another member's turn is running
	// (TON-228 SendOrQueue), retrying briefly on turn-boundary ErrTurnAlreadyActive races.
	if isWorkstream {
		if qs, ok := m.deps.Sender.(QueueSender); ok {
			for attempt := 0; ; attempt++ {
				qres, qerr := qs.SendOrQueue(ctx, threadID, startInput)
				if qerr == nil {
					// Only update the conversation's active ReplyToMessageID when this message
					// started or steered the live turn; if it was queued behind another member's
					// turn, keep the running turn's reply target intact.
					if deferredUpsert && qres.Queued == nil {
						if _, uerr := m.deps.Store.UpsertExternalConversation(ctx, upsertInput); uerr != nil {
							m.log.Printf("connector %s: refresh conversation %s meta: %v", c.ID, conv.ID, uerr)
						}
					}
					return conv.ID, nil
				}
				if !errors.Is(qerr, turn.ErrTurnAlreadyActive) || attempt >= 10 {
					return conv.ID, fmt.Errorf("deliver to workstream %s: %w", c.BotID, qerr)
				}
				if canWait {
					_ = waiter.WaitThreadIdle(ctx, threadID)
				}
				select {
				case <-ctx.Done():
					return conv.ID, ctx.Err()
				case <-time.After(m.deps.SendRetryDelay):
				}
			}
		}
	}
	for attempt := 0; ; attempt++ {
		_, err = m.deps.Sender.SendOrSteer(ctx, threadID, startInput)
		if err == nil {
			if deferredUpsert {
				if _, uerr := m.deps.Store.UpsertExternalConversation(ctx, upsertInput); uerr != nil {
					m.log.Printf("connector %s: refresh conversation %s meta: %v", c.ID, conv.ID, uerr)
				}
			}
			return conv.ID, nil
		}
		if !errors.Is(err, turn.ErrTurnAlreadyActive) || attempt >= 10 {
			return conv.ID, fmt.Errorf("deliver to bot %s (thread %s): %w", c.BotID, threadID, err)
		}
		// The thread's live turn can't take this message now: it is still launching, or it acts
		// for another person in the same chat (a turn takes input only from the person it acts
		// for). Wait for it to end, then start this person's own turn.
		if canWait {
			_ = waiter.WaitThreadIdle(ctx, threadID)
		}
		select {
		case <-ctx.Done():
			return conv.ID, ctx.Err()
		case <-time.After(m.deps.SendRetryDelay):
		}
	}
}

// claim marks an external message as handled; false means it was already delivered.
func (m *Manager) claim(ctx context.Context, connectorID, externalID string) bool {
	fresh, err := m.deps.Store.MarkConnectorMessage(ctx, connectorID, externalID)
	if err != nil {
		m.log.Printf("connector %s: dedupe %s: %v", connectorID, externalID, err)
		return false
	}
	return fresh
}

func (m *Manager) unclaim(connectorID, externalID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = m.deps.Store.UnmarkConnectorMessage(ctx, connectorID, externalID)
}

// --- Test & reply ---

// ErrConnectorDisabled is returned when replying through a disabled connector.
var ErrConnectorDisabled = errors.New("connector is disabled")

// Test checks a connector's credentials and reachability without delivering anything.
func (m *Manager) Test(ctx context.Context, id string) (protocol.ConnectorTestResult, error) {
	c, err := m.deps.Store.GetConnector(ctx, id)
	if err != nil {
		return protocol.ConnectorTestResult{}, err
	}
	if p, ok := m.provider(c.Kind); ok {
		return p.Test(ctx, c, m.runnerStatus(c.ID)), nil
	}
	switch c.Kind {
	case protocol.ConnectorKindGitHub:
		return m.testGitHub(ctx, c), nil
	default:
		return protocol.ConnectorTestResult{Message: fmt.Sprintf("unknown connector kind %q", c.Kind)}, nil
	}
}

// Reply sends text to an external conversation through its connector.
func (m *Manager) Reply(ctx context.Context, conversationID, text string) (protocol.ConnectorReplyResult, error) {
	return m.ReplyWith(ctx, conversationID, ReplyInput{Text: text})
}

// ReplyWith sends text and files (images and files; supported by chat providers) to an external conversation.
func (m *Manager) ReplyWith(ctx context.Context, conversationID string, in ReplyInput) (protocol.ConnectorReplyResult, error) {
	text := strings.TrimSpace(in.Text)
	in.Text = text
	if text == "" && len(in.Files) == 0 {
		return protocol.ConnectorReplyResult{}, errors.New("reply text is required")
	}
	conv, err := m.deps.Store.GetExternalConversation(ctx, conversationID)
	if err != nil {
		return protocol.ConnectorReplyResult{}, err
	}
	c, err := m.deps.Store.GetConnector(ctx, conv.ConnectorID)
	if err != nil {
		return protocol.ConnectorReplyResult{}, err
	}
	if !c.Enabled {
		return protocol.ConnectorReplyResult{}, ErrConnectorDisabled
	}
	var res protocol.ConnectorReplyResult
	if p, ok := m.provider(c.Kind); ok {
		res, err = m.replyChat(ctx, p, c, conv, in)
	} else if c.Kind == protocol.ConnectorKindGitHub {
		if len(in.Files) > 0 {
			return protocol.ConnectorReplyResult{}, errors.New("GitHub replies can't carry files; link to them in the text")
		}
		res, err = m.replyGitHub(ctx, c, conv, text)
	} else {
		err = fmt.Errorf("unknown connector kind %q", c.Kind)
	}
	if err != nil {
		return protocol.ConnectorReplyResult{}, err
	}
	if !in.FromOwner {
		m.markConversationReplied(conv.ID, firstNonEmpty(in.ReplyToMessageID, conv.Meta.ReplyToMessageID))
	}
	res.OK = true
	res.ConversationID = conv.ID
	logged := text
	if logged == "" && len(in.Files) > 0 {
		names := make([]string, 0, len(in.Files))
		for _, f := range in.Files {
			names = append(names, firstNonEmpty(f.Name, "file"))
		}
		logged = "[sent " + strings.Join(names, ", ") + "]"
	}
	kind := "bot"
	if in.FromOwner {
		kind = "owner"
	}
	m.logMessage(ctx, protocol.ConversationMessage{
		ConversationID: conv.ID,
		Direction:      "out",
		SenderKind:     kind,
		SenderID:       in.SenderID,
		SenderName:     in.SenderName,
		Text:           logged,
		ExternalID:     res.ExternalMessageID,
	})
	m.broadcast(c.ID, "")
	return res, nil
}

// GitHubLogin returns the login of the server's `gh` account (used to pre-fill allowed logins).
func (m *Manager) GitHubLogin(ctx context.Context) (string, error) {
	gh, err := m.gh()
	if err != nil {
		return "", err
	}
	return ghLogin(ctx, gh)
}

// NewLarkAPI builds a Lark API client for cfg with the manager's factory (the SDK, or a test fake).
func (m *Manager) NewLarkAPI(cfg protocol.LarkConnectorConfig) LarkAPI {
	return m.deps.NewLarkAPI(cfg)
}

// larkAPI returns a cached Lark API client for the connector's current credentials.
func (m *Manager) larkAPI(c protocol.Connector) LarkAPI {
	cfg := protocol.LarkConnectorConfig{}
	if c.Lark != nil {
		cfg = *c.Lark
	}
	key := cfg.AppID + "\x00" + cfg.AppSecret + "\x00" + cfg.Domain
	m.mu.Lock()
	defer m.mu.Unlock()
	if cached, ok := m.larkAPIs[c.ID]; ok && cached.key == key {
		return cached.api
	}
	api := m.deps.NewLarkAPI(cfg)
	m.larkAPIs[c.ID] = cachedLarkAPI{key: key, api: api}
	return api
}
