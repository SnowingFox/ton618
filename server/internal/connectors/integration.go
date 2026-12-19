package connectors

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Integration threads (TON-75).
//
// A Lark conversation used to run inside the captain's own (main) thread, so every DM and group
// mention filled the owner's chat. Now each conversation runs in an integration thread of its
// own: one per direct chat, one per group chat, and one per topic inside a group. The thread is
// owned by the captain (threads.integration_bot_id) and its turns run as the captain (same SOUL,
// MEMORY, CREW and crew powers, see turn.Coordinator), but in a separate session. Replies still go
// back through `ton connectors reply`. The captain's main chat is never written to; the UI shows a
// one-line notice there when a conversation needs the owner.

// ThreadCreator creates threads (satisfied by *db.DB). When the Store implements it together with
// ConversationThreadLinker, Lark conversations get integration threads; otherwise (old wiring,
// some tests) messages go to the captain's thread as before.
type ThreadCreator interface {
	CreateThread(ctx context.Context, t protocol.Thread) (protocol.Thread, error)
}

// ConversationThreadLinker links a conversation to its integration thread (satisfied by *db.DB).
type ConversationThreadLinker interface {
	SetConversationThread(ctx context.Context, conversationID, threadID, expectedThreadID string) (string, error)
}

// ConversationLogger keeps the conversation's message log for the Integrations view.
type ConversationLogger interface {
	AddConversationMessage(ctx context.Context, m protocol.ConversationMessage) (protocol.ConversationMessage, error)
}

// LegacyConversationLister lists conversations that predate integration threads (no thread yet).
type LegacyConversationLister interface {
	ListConversationsNeedingThread(ctx context.Context, connectorID string) ([]protocol.ExternalConversation, error)
}

// IssueOriginRecorder remembers which conversation an issue was opened from (/issue).
type IssueOriginRecorder interface {
	SetIssueOriginConversation(ctx context.Context, issueID, conversationID string) error
}

// LarkConversationKey is the conversation a Lark message belongs to: a direct chat, a group chat,
// or a topic inside a group (a message with a thread_id).
func LarkConversationKey(chatID, chatType, threadID string) string {
	key := "lark:" + chatID
	if chatType != "p2p" && strings.TrimSpace(threadID) != "" {
		key += ":topic:" + threadID
	}
	return key
}

// LarkConversationKind is "dm", "group" or "topic" for a conversation's meta.
func LarkConversationKind(meta protocol.ExternalConversationMeta, externalKey string) string {
	switch {
	case meta.ChatType == "p2p":
		return protocol.IntegrationKindDM
	case strings.Contains(externalKey, ":topic:"):
		return protocol.IntegrationKindTopic
	default:
		return protocol.IntegrationKindGroup
	}
}

// conversationLocks serializes thread creation per conversation within this process, so two
// messages arriving together share one integration thread.
type conversationLocks struct {
	mu    sync.Mutex
	locks map[string]*sync.Mutex
}

func (l *conversationLocks) lock(id string) func() {
	l.mu.Lock()
	if l.locks == nil {
		l.locks = make(map[string]*sync.Mutex)
	}
	mu := l.locks[id]
	if mu == nil {
		mu = &sync.Mutex{}
		l.locks[id] = mu
	}
	l.mu.Unlock()
	mu.Lock()
	return mu.Unlock
}

// integrationsEnabled reports whether this manager routes c's conversations to integration threads.
// Bound-group and Workstream connectors always route directly to their bot thread, never integration threads.
func (m *Manager) integrationsEnabled(ctx context.Context, c protocol.Connector) bool {
	if _, isWS, err := m.isWorkstreamBot(ctx, c.BotID); isWS || err != nil {
		return false
	}
	if boundID, _ := m.boundGroup(ctx, c); boundID != "" {
		return false
	}
	p, ok := m.provider(c.Kind)
	if !ok || !p.Capabilities().SupportsIntegrationThreads {
		return false
	}
	_, okC := m.deps.Store.(ThreadCreator)
	_, okL := m.deps.Store.(ConversationThreadLinker)
	_, okG := m.deps.Store.(ThreadGetter)
	return okC && okL && okG
}

// IntegrationThreadTitle is the title of a conversation's integration thread.
func IntegrationThreadTitle(c protocol.Connector, conv protocol.ExternalConversation) string {
	var cloud string
	if c.Kind == protocol.ConnectorKindLark {
		cloud = "Lark"
		if c.Lark != nil && c.Lark.Domain != "lark" {
			cloud = "Feishu"
		}
	} else {
		raw := strings.TrimSpace(string(c.Kind))
		if raw == "" {
			cloud = "Chat"
		} else {
			cloud = strings.ToUpper(raw[:1]) + raw[1:]
		}
	}
	name := strings.TrimSpace(conv.DisplayName)
	if c.Kind == protocol.ConnectorKindLark {
		name = CleanLarkDisplayName(name)
	}
	if name == "" {
		switch integrationConversationKind(c.Kind, conv) {
		case protocol.IntegrationKindDM:
			name = "Direct message"
		case protocol.IntegrationKindTopic:
			name = "Group topic"
		default:
			name = "Group chat"
		}
	}
	return cloud + " · " + name
}

func integrationConversationKind(kind protocol.ConnectorKind, conv protocol.ExternalConversation) string {
	if kind == protocol.ConnectorKindLark {
		return LarkConversationKind(conv.Meta, conv.ExternalKey)
	}
	switch {
	case conv.Meta.ChatType == "p2p" || conv.Meta.ChatType == "im" || conv.Meta.ChatType == "dm":
		return protocol.IntegrationKindDM
	case strings.Contains(conv.ExternalKey, ":topic:") || strings.Contains(conv.ExternalKey, ":thread:") || strings.TrimSpace(conv.Meta.ThreadID) != "":
		return protocol.IntegrationKindTopic
	default:
		return protocol.IntegrationKindGroup
	}
}

// conversationThread returns the integration thread of conv, creating it on first use. created
// is true when this call made it.
func (m *Manager) conversationThread(ctx context.Context, c protocol.Connector, conv protocol.ExternalConversation) (protocol.Thread, bool, error) {
	unlock := m.convLocks.lock(conv.ID)
	defer unlock()
	tg := m.deps.Store.(ThreadGetter)
	if fresh, err := m.deps.Store.GetExternalConversation(ctx, conv.ID); err == nil {
		conv = fresh
	}
	if id := strings.TrimSpace(conv.ThreadID); id != "" && id != c.BotID {
		th, err := tg.GetThread(ctx, id)
		if err == nil && !th.Archived && th.IntegrationBotID == c.BotID {
			// The person or chat name may only be known now (migrated conversations): retitle an
			// auto-titled thread once it is.
			if want := IntegrationThreadTitle(c, conv); th.TitleSource == "auto" && th.Title != want && strings.TrimSpace(conv.DisplayName) != "" {
				if u, ok := m.deps.Store.(ThreadUpdater); ok {
					th.Title = want
					if updated, uerr := u.UpdateThread(ctx, th); uerr == nil {
						th = updated
						m.broadcastThreadUpdated(c, th)
					}
				}
			}
			return th, false, nil
		}
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			return protocol.Thread{}, false, err
		}
		// Archived, deleted, or re-pointed at another captain: start a fresh thread.
	}
	bot, err := tg.GetThread(ctx, c.BotID)
	if err != nil {
		return protocol.Thread{}, false, fmt.Errorf("load captain %s: %w", c.BotID, err)
	}
	th, err := m.deps.Store.(ThreadCreator).CreateThread(ctx, NewIntegrationThread(bot, c, conv))
	if err != nil {
		return protocol.Thread{}, false, fmt.Errorf("create integration thread: %w", err)
	}
	linked, err := m.deps.Store.(ConversationThreadLinker).SetConversationThread(ctx, conv.ID, th.ID, conv.ThreadID)
	if err != nil {
		return protocol.Thread{}, false, err
	}
	if linked != "" && linked != th.ID {
		// Another server process linked a thread first: use it.
		if other, err := tg.GetThread(ctx, linked); err == nil {
			return other, false, nil
		}
	}
	m.broadcastThreadCreated(c, th)
	return th, true, nil
}

// NewIntegrationThread is the thread row for a conversation: it runs where the captain runs,
// with the captain's model, and belongs to the captain without being its crew.
func NewIntegrationThread(bot protocol.Thread, c protocol.Connector, conv protocol.ExternalConversation) protocol.Thread {
	cwd := strings.TrimSpace(bot.BotHome)
	if cwd == "" {
		cwd = bot.Cwd
	}
	return protocol.Thread{
		WorkspaceID:      bot.WorkspaceID,
		ProjectID:        bot.ProjectID,
		TargetID:         bot.TargetID,
		CreatedByUserID:  bot.CreatedByUserID,
		Visibility:       bot.Visibility,
		EditorUserIDs:    bot.EditorUserIDs,
		Cwd:              cwd,
		Title:            IntegrationThreadTitle(c, conv),
		TitleSource:      "auto",
		Harness:          bot.Harness,
		ModelKey:         bot.ModelKey,
		RouteID:          bot.RouteID,
		Effort:           bot.Effort,
		PermissionMode:   bot.PermissionMode,
		Status:           protocol.ThreadStatusIdle,
		IntegrationBotID: bot.ID,
	}
}

// ThreadUpdater rewrites a thread row (satisfied by *db.DB); used to retitle integration threads.
type ThreadUpdater interface {
	UpdateThread(ctx context.Context, t protocol.Thread) (protocol.Thread, error)
}

func (m *Manager) broadcastThreadUpdated(c protocol.Connector, th protocol.Thread) {
	if m.deps.Broadcaster == nil {
		return
	}
	cp := th
	ev := protocol.WorkspaceEvent{WorkspaceID: c.WorkspaceID, Type: "thread.updated", Thread: &cp, ThreadID: th.ID}
	if !ev.ScopeToThread(th) {
		return
	}
	m.deps.Broadcaster.BroadcastWorkspaceEvent(ev)
}

func (m *Manager) broadcastThreadCreated(c protocol.Connector, th protocol.Thread) {
	if m.deps.Broadcaster == nil {
		return
	}
	cp := th
	ev := protocol.WorkspaceEvent{WorkspaceID: c.WorkspaceID, Type: "thread.created", Thread: &cp, ThreadID: th.ID}
	if !ev.ScopeToThread(th) {
		return
	}
	m.deps.Broadcaster.BroadcastWorkspaceEvent(ev)
}

// logMessage appends a line to a conversation's log (best effort).
func (m *Manager) logMessage(ctx context.Context, msg protocol.ConversationMessage) {
	l, ok := m.deps.Store.(ConversationLogger)
	if !ok || strings.TrimSpace(msg.ConversationID) == "" {
		return
	}
	msg.Text = truncateRunes(msg.Text, 4000)
	if _, err := l.AddConversationMessage(context.WithoutCancel(ctx), msg); err != nil {
		m.log.Printf("conversation %s: log message: %v", msg.ConversationID, err)
	}
}

// MigrateLegacyConversations gives every Lark conversation that has no integration thread yet
// (those that ran in the captain's main thread before TON-75, see migration 031) a thread of its
// own, so it shows up in the Integrations view and its next message lands there. Their earlier
// history stays in the captain's main thread (ExternalConversation.LegacyThreadID).
func (m *Manager) MigrateLegacyConversations(ctx context.Context, c protocol.Connector) {
	if !m.integrationsEnabled(ctx, c) || !c.Enabled {
		return
	}
	lister, ok := m.deps.Store.(LegacyConversationLister)
	if !ok {
		return
	}
	convs, err := lister.ListConversationsNeedingThread(ctx, c.ID)
	if err != nil {
		m.log.Printf("connector %s: list conversations to migrate: %v", c.ID, err)
		return
	}
	for _, conv := range convs {
		th, created, err := m.conversationThread(ctx, c, conv)
		if err != nil {
			m.log.Printf("connector %s: give conversation %s a thread: %v", c.ID, conv.ID, err)
			continue
		}
		if created {
			m.log.Printf("connector %s: conversation %s now runs in integration thread %s (earlier history: %s)", c.ID, conv.ID, firstNonEmpty(th.Code, th.ID), firstNonEmpty(conv.LegacyThreadID, "none"))
		}
	}
}

// legacyHistoryNote tells the integration thread's first turn where the conversation's earlier
// messages are, for conversations that used to run in the captain's main thread.
func legacyHistoryNote(conv protocol.ExternalConversation, th protocol.Thread, legacyCode string) string {
	if strings.TrimSpace(conv.LegacyThreadID) == "" || th.MessageCount > 0 || strings.TrimSpace(th.LastTurnID) != "" {
		return ""
	}
	ref := firstNonEmpty(legacyCode, conv.LegacyThreadID)
	return "[ton618: this conversation used to run in your main thread (" + ref + "); its earlier messages are there. From now on it has this thread of its own.]"
}

// LarkNamer looks up display names (optional on a LarkAPI; the SDK client implements it). Chat
// names need im:chat:readonly; user names need contact:user.base:readonly or
// contact:user.basic_profile:readonly. QR setup requests all three since TON-90.
type LarkNamer interface {
	ChatName(ctx context.Context, chatID string) (string, error)
	UserName(ctx context.Context, openID string) (string, error)
}

// LarkProfiler looks up display names and avatar URLs (optional on a LarkAPI; *sdkLarkAPI implements it).
type LarkProfiler interface {
	ChatProfile(ctx context.Context, chatID string) (LarkProfile, error)
	UserProfile(ctx context.Context, openID string) (LarkProfile, error)
}

// UserNamer resolves a ton618 user's display name (satisfied by the identity store adapter).
type UserNamer interface {
	UserDisplayName(ctx context.Context, userID string) (string, error)
}

// UserProfiler resolves a ton618 user's display name and avatar URL.
type UserProfiler interface {
	UserProfile(ctx context.Context, userID string) (LarkProfile, error)
}

// LooksLikeLarkRawID reports whether s looks like an opaque Lark identifier (ou_..., on_..., oc_..., om_...)
// that should never be displayed as a human-readable conversation title.
func LooksLikeLarkRawID(s string) bool {
	t := strings.TrimSpace(s)
	if len(t) < 4 || strings.ContainsAny(t, " \t\n") {
		return false
	}
	for _, prefix := range []string{"ou_", "on_", "oc_", "om_", "cli_"} {
		if strings.HasPrefix(t, prefix) {
			return true
		}
	}
	return false
}

// CleanLarkDisplayName strips a trailing " (ou_...)" suffix and rejects raw Lark identifiers.
func CleanLarkDisplayName(s string) string {
	t := strings.TrimSpace(s)
	if t == "" {
		return ""
	}
	if idx := strings.LastIndex(t, " ("); idx > 0 && strings.HasSuffix(t, ")") {
		inner := strings.TrimSpace(t[idx+2 : len(t)-1])
		if LooksLikeLarkRawID(inner) {
			t = strings.TrimSpace(t[:idx])
		}
	}
	if LooksLikeLarkRawID(t) {
		return ""
	}
	return t
}

// larkProfileCache remembers looked-up names + avatars (and short-lived misses).
type larkProfileCache struct {
	mu       sync.Mutex
	profiles map[string]cachedProfile
}

type cachedProfile struct {
	profile LarkProfile
	at      time.Time
}

const (
	larkProfileTTL     = 6 * time.Hour
	larkProfileMissTTL = 5 * time.Minute
)

func (c *larkProfileCache) get(key string, fetch func() LarkProfile) LarkProfile {
	return c.getWithCleaner(key, CleanLarkDisplayName, fetch)
}

func (c *larkProfileCache) getWithCleaner(key string, clean func(string) string, fetch func() ChatProfile) ChatProfile {
	c.mu.Lock()
	if c.profiles == nil {
		c.profiles = make(map[string]cachedProfile)
	}
	if v, ok := c.profiles[key]; ok {
		ttl := larkProfileTTL
		if v.profile.Name == "" && v.profile.AvatarURL == "" {
			ttl = larkProfileMissTTL
		}
		if time.Since(v.at) < ttl {
			c.mu.Unlock()
			return v.profile
		}
	}
	c.mu.Unlock()
	p := fetch()
	if clean != nil {
		p.Name = clean(p.Name)
	} else {
		p.Name = strings.TrimSpace(p.Name)
	}
	p.AvatarURL = strings.TrimSpace(p.AvatarURL)
	c.mu.Lock()
	// Bound the process cache even for busy workspaces with many one-off senders.
	if len(c.profiles) >= 4096 {
		for k := range c.profiles {
			delete(c.profiles, k)
			break
		}
	}
	c.profiles[key] = cachedProfile{profile: p, at: time.Now()}
	c.mu.Unlock()
	return p
}

func (m *Manager) ton618UserProfile(ctx context.Context, userID string) LarkProfile {
	if strings.TrimSpace(userID) == "" || m.deps.Identities == nil {
		return LarkProfile{}
	}
	if up, ok := m.deps.Identities.(UserProfiler); ok {
		if p, err := up.UserProfile(ctx, userID); err == nil {
			p.Name = CleanLarkDisplayName(p.Name)
			p.AvatarURL = strings.TrimSpace(p.AvatarURL)
			return p
		}
	}
	if un, ok := m.deps.Identities.(UserNamer); ok {
		if v, err := un.UserDisplayName(ctx, userID); err == nil {
			return LarkProfile{Name: CleanLarkDisplayName(v)}
		}
	}
	return LarkProfile{}
}

// noteProfileScope records whether a connector's app may read names: a scope error marks it
// missing, a resolved name clears it.
func (m *Manager) noteProfileScope(connectorID string, err error, resolved bool) {
	switch {
	case errors.Is(err, ErrLarkContactScope) || errors.Is(err, ErrLarkChatScope):
		m.scopes.set(connectorID, true)
	case err == nil && resolved:
		m.scopes.set(connectorID, false)
	}
}

// ProfileScopesMissing reports whether the connector's app was last seen lacking the scopes for
// people's or chats' names (LarkProfileScopes), so the UI can say how to add them.
func (m *Manager) ProfileScopesMissing(connectorID string) bool {
	return m.scopes.get(connectorID)
}

// scopeFlags remembers per connector whether profile scopes are missing.
type scopeFlags struct {
	mu      sync.Mutex
	missing map[string]bool
}

func (f *scopeFlags) set(id string, missing bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.missing == nil {
		f.missing = map[string]bool{}
	}
	if missing {
		f.missing[id] = true
	} else {
		delete(f.missing, id)
	}
}

func (f *scopeFlags) get(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.missing[id]
}

// ResolveConversationProfile lazily resolves the display name and avatar URL for an existing
// chat conversation (DM user profile or group chat profile) through its registered ChatProvider.
func (m *Manager) ResolveConversationProfile(ctx context.Context, c protocol.Connector, conv protocol.ExternalConversation) ChatProfile {
	p, ok := m.provider(c.Kind)
	if !ok || !c.Enabled {
		return ChatProfile{}
	}
	kind := p.ConversationKind(conv)
	if kind == protocol.IntegrationKindDM {
		extID := strings.TrimSpace(conv.Meta.SenderOpenID)
		if extID == "" && c.Kind == protocol.ConnectorKindLark {
			if LooksLikeLarkRawID(conv.Meta.Sender) {
				extID = strings.TrimSpace(conv.Meta.Sender)
			} else if idx := strings.LastIndex(conv.Meta.Sender, " ("); idx > 0 && strings.HasSuffix(conv.Meta.Sender, ")") {
				cand := strings.TrimSpace(conv.Meta.Sender[idx+2 : len(conv.Meta.Sender)-1])
				if LooksLikeLarkRawID(cand) {
					extID = cand
				}
			}
		}
		return m.chatSenderProfile(ctx, p, c, extID)
	}
	chatID := strings.TrimSpace(conv.Meta.ChatID)
	if chatID == "" {
		prefix := string(c.Kind) + ":"
		if strings.HasPrefix(conv.ExternalKey, prefix) {
			rest := strings.TrimPrefix(conv.ExternalKey, prefix)
			if base, _, hasMore := strings.Cut(rest, ":"); hasMore {
				chatID = base
			} else {
				chatID = rest
			}
		}
	}
	return m.chatGroupProfile(ctx, p, c, chatID)
}

// ResolveLarkConversationProfile lazily resolves the display name and avatar URL for an existing
// Lark conversation (DM user profile or group chat profile).
func (m *Manager) ResolveLarkConversationProfile(ctx context.Context, c protocol.Connector, conv protocol.ExternalConversation) LarkProfile {
	if c.Kind != protocol.ConnectorKindLark {
		return LarkProfile{}
	}
	return m.ResolveConversationProfile(ctx, c, conv)
}

// ConversationByThread finds the conversation an integration thread answers (satisfied by *db.DB).
type ConversationByThread interface {
	GetConversationByThread(ctx context.Context, threadID string) (protocol.ExternalConversation, error)
}

// larkTurnFailedText is kept for backward compatibility with existing tests.
const larkTurnFailedText = chatTurnFailedText

// NotifyTurnLaunchFailed tells the chat behind an integration thread or a bound-group workstream
// thread that the turn its message started failed before it ran, and records the reason in the
// connector notice. Wire it to turn.Coordinator.SetOnLaunchFailed. Other threads, and turns no
// person started from chat, are ignored.
func (m *Manager) NotifyTurnLaunchFailed(th protocol.Thread, tr protocol.TurnRecord, code string, launchErr error) {
	if tr.Source == nil || tr.Source.Kind != protocol.MessageSourceConnector {
		return
	}
	ctx, cancel := context.WithTimeout(m.baseCtx, 30*time.Second)
	defer cancel()

	var (
		conv protocol.ExternalConversation
		err  error
	)
	switch {
	case th.IntegrationBotID != "" && !th.IsCaptain:
		finder, ok := m.deps.Store.(ConversationByThread)
		if !ok {
			return
		}
		conv, err = finder.GetConversationByThread(ctx, th.ID)
	case th.IsCaptain && strings.TrimSpace(tr.Source.ConversationID) != "":
		conv, err = m.deps.Store.GetExternalConversation(ctx, strings.TrimSpace(tr.Source.ConversationID))
	default:
		return
	}
	if err != nil {
		return
	}
	c, err := m.deps.Store.GetConnector(ctx, conv.ConnectorID)
	if err != nil || !c.Enabled {
		return
	}
	p, ok := m.provider(c.Kind)
	if !ok {
		return
	}
	targetMsgID := firstNonEmpty(strings.TrimSpace(tr.Source.ExternalMessageID), conv.Meta.ReplyToMessageID)
	// On a captain's own thread, only notify for bound-group connectors (Workstreams) whose
	// conversation still matches the currently bound group, never a personal captain's main thread
	// or a previously bound group after rebinding. Clear any stale typing reactions either way.
	if th.IsCaptain {
		boundID, _ := m.boundGroup(ctx, c)
		if boundID == "" || strings.TrimSpace(conv.Meta.ChatID) != boundID || conv.ThreadID != th.ID {
			for _, mid := range tr.Source.MergedMessageIDs {
				m.clearChatTypingForMessage(ctx, p, c, conv, strings.TrimSpace(mid))
			}
			m.clearChatTypingForMessage(ctx, p, c, conv, targetMsgID)
			return
		}
	}
	for _, mid := range tr.Source.MergedMessageIDs {
		if trimmed := strings.TrimSpace(mid); trimmed != "" && trimmed != targetMsgID {
			m.clearChatTypingForMessage(ctx, p, c, conv, trimmed)
		}
	}
	reason := code
	if launchErr != nil {
		reason = launchErr.Error()
	}
	author := cleanProviderName(p, tr.Source.Author)
	m.setStatus(c.ID, protocol.ConnectorStatusRunning, "A message from "+firstNonEmpty(author, "a chat")+" could not start a turn: "+reason)
	if _, err := m.replyChat(ctx, p, c, conv, ReplyInput{Text: chatTurnFailedText, ReplyToMessageID: targetMsgID}); err != nil {
		m.log.Printf("connector %s: tell chat its turn failed: %v", c.ID, err)
		return
	}
	m.markConversationReplied(conv.ID, targetMsgID)
	m.logMessage(ctx, protocol.ConversationMessage{ConversationID: conv.ID, Direction: "out", SenderKind: "connector", Text: chatTurnFailedText})
	m.broadcast(c.ID, "")
}
