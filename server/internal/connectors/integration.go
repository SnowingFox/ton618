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
func (m *Manager) integrationsEnabled(c protocol.Connector) bool {
	if c.Kind != protocol.ConnectorKindLark {
		return false
	}
	_, okC := m.deps.Store.(ThreadCreator)
	_, okL := m.deps.Store.(ConversationThreadLinker)
	_, okG := m.deps.Store.(ThreadGetter)
	return okC && okL && okG
}

// IntegrationThreadTitle is the title of a conversation's integration thread.
func IntegrationThreadTitle(c protocol.Connector, conv protocol.ExternalConversation) string {
	cloud := "Lark"
	if c.Lark != nil && c.Lark.Domain != "lark" {
		cloud = "Feishu"
	}
	name := strings.TrimSpace(conv.DisplayName)
	if name == "" {
		switch LarkConversationKind(conv.Meta, conv.ExternalKey) {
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
	if th.Visibility == "private" {
		ev.OnlyUserID = th.CreatedByUserID
	}
	m.deps.Broadcaster.BroadcastWorkspaceEvent(ev)
}

func (m *Manager) broadcastThreadCreated(c protocol.Connector, th protocol.Thread) {
	if m.deps.Broadcaster == nil {
		return
	}
	cp := th
	ev := protocol.WorkspaceEvent{WorkspaceID: c.WorkspaceID, Type: "thread.created", Thread: &cp, ThreadID: th.ID}
	if th.Visibility == "private" {
		ev.OnlyUserID = th.CreatedByUserID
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
	if !m.integrationsEnabled(c) || !c.Enabled {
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
// names need no extra scope for chats the bot is in; user names need contact:user.base:readonly,
// which QR setup does not request, so they often fail and the linked ton618 user's name is used.
type LarkNamer interface {
	ChatName(ctx context.Context, chatID string) (string, error)
	UserName(ctx context.Context, openID string) (string, error)
}

// UserNamer resolves a ton618 user's display name (satisfied by the identity store adapter).
type UserNamer interface {
	UserDisplayName(ctx context.Context, userID string) (string, error)
}

// larkNameCache remembers looked-up names (and failures) for a while.
type larkNameCache struct {
	mu    sync.Mutex
	names map[string]cachedName
}

type cachedName struct {
	name string
	at   time.Time
}

const larkNameTTL = 6 * time.Hour

func (c *larkNameCache) get(key string, fetch func() string) string {
	c.mu.Lock()
	if c.names == nil {
		c.names = make(map[string]cachedName)
	}
	if v, ok := c.names[key]; ok && time.Since(v.at) < larkNameTTL {
		c.mu.Unlock()
		return v.name
	}
	c.mu.Unlock()
	name := strings.TrimSpace(fetch())
	c.mu.Lock()
	c.names[key] = cachedName{name: name, at: time.Now()}
	c.mu.Unlock()
	return name
}

// larkSenderName is the sender's name: their Lark name when the app may read it, else the
// linked ton618 user's name, else "".
func (m *Manager) larkSenderName(ctx context.Context, c protocol.Connector, api LarkAPI, openID, userID string) string {
	if openID == "" {
		return ""
	}
	name := m.names.get(c.ID+"|u|"+openID, func() string {
		n, ok := api.(LarkNamer)
		if !ok {
			return ""
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		v, err := n.UserName(cctx, openID)
		if err != nil {
			return ""
		}
		return v
	})
	if name != "" || userID == "" {
		return name
	}
	if un, ok := m.deps.Identities.(UserNamer); ok {
		if v, err := un.UserDisplayName(ctx, userID); err == nil {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// larkChatName is a group chat's name ("" when it can't be read).
func (m *Manager) larkChatName(ctx context.Context, c protocol.Connector, api LarkAPI, chatID string) string {
	if chatID == "" {
		return ""
	}
	return m.names.get(c.ID+"|c|"+chatID, func() string {
		n, ok := api.(LarkNamer)
		if !ok {
			return ""
		}
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		v, err := n.ChatName(cctx, chatID)
		if err != nil {
			return ""
		}
		return v
	})
}

// commandConversation upserts the conversation a chat command (/issue) came from and logs the
// command, without waking the captain. It returns the conversation id ("" on failure).
func (m *Manager) commandConversation(ctx context.Context, c protocol.Connector, msg LarkMessage, userID string) string {
	in := larkInbound(msg)
	api := m.larkAPI(c)
	in.senderName = m.larkSenderName(ctx, c, api, msg.SenderOpen, userID)
	if msg.ChatType == "p2p" {
		in.displayName = in.senderName
	} else {
		in.displayName = m.larkChatName(ctx, c, api, msg.ChatID)
	}
	meta := in.meta
	meta.Sender = in.sender
	meta.Where = in.where
	if prev, ok := m.findConversation(ctx, c.ID, in.externalKey); ok {
		// Keep the reply target and last message of the ongoing conversation.
		meta = prev.Meta
	}
	threadID := c.BotID
	if m.integrationsEnabled(c) {
		threadID = ""
	}
	conv, err := m.deps.Store.UpsertExternalConversation(ctx, protocol.ExternalConversation{
		ConnectorID: c.ID, ExternalKey: in.externalKey, ThreadID: threadID, Meta: meta, DisplayName: in.displayName,
	})
	if err != nil {
		m.log.Printf("connector %s: command conversation: %v", c.ID, err)
		return ""
	}
	m.logMessage(ctx, protocol.ConversationMessage{
		ConversationID: conv.ID, Direction: "in", SenderKind: "external",
		SenderID: msg.SenderOpen, SenderName: firstNonEmpty(in.senderName, msg.SenderOpen), Text: msg.Text, ExternalID: in.externalID,
	})
	return conv.ID
}
