package connectors

import (
	"context"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (m *Manager) rememberTyping(convID string, h ChatTypingHandle) {
	if convID == "" || h.MessageID == "" || h.ReactionID == "" {
		return
	}
	m.mu.Lock()
	if len(m.typingByMsg) >= 4096 {
		for k := range m.typingByMsg {
			delete(m.typingByMsg, k)
			break
		}
	}
	m.typingByMsg[convID+"|"+h.MessageID] = h
	m.mu.Unlock()
}

func (m *Manager) takeTyping(convID, msgID string) (ChatTypingHandle, bool) {
	if convID == "" || msgID == "" {
		return ChatTypingHandle{}, false
	}
	m.mu.Lock()
	k := convID + "|" + msgID
	h, ok := m.typingByMsg[k]
	if ok {
		delete(m.typingByMsg, k)
	}
	m.mu.Unlock()
	return h, ok
}

func (m *Manager) clearChatTypingForMessage(ctx context.Context, p ChatProvider, c protocol.Connector, conv protocol.ExternalConversation, targetMsgID string) {
	if targetMsgID != "" {
		if h, ok := m.takeTyping(conv.ID, targetMsgID); ok {
			if tp, ok := p.(ChatTypingProvider); ok {
				if err := tp.ClearTyping(ctx, c, h); err != nil {
					m.log.Printf("connector %s: clear typing reaction: %s", conv.ConnectorID, errkind.Of(err))
				}
			}
			if conv.Meta.TypingMessageID == h.MessageID && conv.Meta.TypingReactionID == h.ReactionID {
				if err := m.deps.Store.ClearConversationTyping(ctx, conv.ID, h.MessageID, h.ReactionID); err != nil {
					m.log.Printf("connector %s: forget typing reaction: %s", conv.ConnectorID, errkind.Of(err))
				}
			}
			return
		}
		if conv.Meta.TypingMessageID != "" && conv.Meta.TypingMessageID != targetMsgID {
			// Another newer queued message owns the conversation's latest typing reaction; keep it.
			return
		}
	}
	m.clearChatTyping(ctx, p, c, conv)
}

func (m *Manager) clearChatTyping(ctx context.Context, p ChatProvider, c protocol.Connector, conv protocol.ExternalConversation) {
	if conv.Meta.TypingMessageID == "" || conv.Meta.TypingReactionID == "" {
		return
	}
	_, _ = m.takeTyping(conv.ID, conv.Meta.TypingMessageID)
	if tp, ok := p.(ChatTypingProvider); ok {
		if err := tp.ClearTyping(ctx, c, ChatTypingHandle{MessageID: conv.Meta.TypingMessageID, ReactionID: conv.Meta.TypingReactionID}); err != nil {
			m.log.Printf("connector %s: clear typing reaction: %s", conv.ConnectorID, errkind.Of(err))
		}
	}
	// Clear only the typing fields, and only while they still name this reaction.
	if err := m.deps.Store.ClearConversationTyping(ctx, conv.ID, conv.Meta.TypingMessageID, conv.Meta.TypingReactionID); err != nil {
		m.log.Printf("connector %s: forget typing reaction: %s", conv.ConnectorID, errkind.Of(err))
	}
}

// chatReplyRequest is what a provider gets for a reply to conv.
func chatReplyRequest(p ChatProvider, conv protocol.ExternalConversation, in ReplyInput) ChatReplyRequest {
	kind := ChatKind(p.ConversationKind(conv))
	if kind == "" {
		kind = ChatKindGroup
	}
	return ChatReplyRequest{Text: in.Text, Files: in.Files, Target: ChatReplyTarget{
		ChatID:           conv.Meta.ChatID,
		ChatKind:         kind,
		ChatType:         conv.Meta.ChatType,
		ReplyToMessageID: firstNonEmpty(strings.TrimSpace(in.ReplyToMessageID), conv.Meta.ReplyToMessageID),
		RootMessageID:    conv.Meta.RootMessageID,
		ThreadID:         conv.Meta.ThreadID,
	}}
}

// NotifyMessagesDropped clears typing reactions left on queued or setup-buffered connector
// messages that were withdrawn, dropped (e.g. removed Workstream member or synchronous StartTurn
// failure), or cancelled before launch. When notifyFailure is true on a still-bound Workstream
// group, or in the chat of an archived thread, it also posts the generic failure notice and records reason in the connector notice.
func (m *Manager) NotifyMessagesDropped(th protocol.Thread, sources []*protocol.MessageSource, notifyFailure bool, reason string) {
	if len(sources) == 0 {
		return
	}
	// Not baseCtx: a turn that a draining server cancels ends after Close.
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, src := range sources {
		if src == nil || src.Kind != protocol.MessageSourceConnector {
			continue
		}
		convID := strings.TrimSpace(src.ConversationID)
		if convID == "" {
			continue
		}
		conv, err := m.deps.Store.GetExternalConversation(ctx, convID)
		var c protocol.Connector
		if err == nil {
			c, err = m.deps.Store.GetConnector(ctx, conv.ConnectorID)
		}
		if err != nil {
			m.log.Printf("conversation %s: a message was dropped, but its chat can't be told: %s", convID, errkind.Of(err))
			continue
		}
		if !c.Enabled {
			continue
		}
		p, ok := m.provider(c.Kind)
		if !ok {
			continue
		}
		targetMsgID := firstNonEmpty(strings.TrimSpace(src.ExternalMessageID), conv.Meta.ReplyToMessageID)
		for _, mid := range src.MergedMessageIDs {
			if trimmed := strings.TrimSpace(mid); trimmed != "" && trimmed != targetMsgID {
				m.clearChatTypingForMessage(ctx, p, c, conv, trimmed)
			}
		}
		bound, berr := m.isBoundConversationForThread(ctx, c, conv, th.ID)
		if berr != nil {
			m.log.Printf("connector %s: a message was dropped, but its chat can't be told: %s", c.ID, errkind.Of(berr))
		}
		if notifyFailure && (bound || (th.Archived && th.IntegrationBotID != "" && !th.IsCaptain)) {
			if reason != "" {
				author := cleanProviderName(p, src.Author)
				m.setStatus(c.ID, protocol.ConnectorStatusRunning, "A message from "+firstNonEmpty(author, "the group")+" could not start a turn: "+reason)
			}
			if _, rerr := m.sendReply(ctx, c, conv, ReplyInput{Text: chatTurnFailedText, ReplyToMessageID: targetMsgID}, "connector", nil); rerr != nil {
				m.log.Printf("connector %s: tell chat its message was dropped: %s", c.ID, errkind.Of(rerr))
			}
			continue
		}
		m.clearChatTypingForMessage(ctx, p, c, conv, targetMsgID)
	}
}
