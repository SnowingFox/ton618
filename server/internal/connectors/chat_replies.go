package connectors

import (
	"context"
	"strings"
	"time"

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
					m.log.Printf("connector %s: clear typing reaction: %v", conv.ConnectorID, err)
				}
			}
			if conv.Meta.TypingMessageID == h.MessageID && conv.Meta.TypingReactionID == h.ReactionID {
				if err := m.deps.Store.ClearConversationTyping(ctx, conv.ID, h.MessageID, h.ReactionID); err != nil {
					m.log.Printf("connector %s: forget typing reaction: %v", conv.ConnectorID, err)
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
			m.log.Printf("connector %s: clear typing reaction: %v", conv.ConnectorID, err)
		}
	}
	// Clear only the typing fields, and only while they still name this reaction.
	if err := m.deps.Store.ClearConversationTyping(ctx, conv.ID, conv.Meta.TypingMessageID, conv.Meta.TypingReactionID); err != nil {
		m.log.Printf("connector %s: forget typing reaction: %v", conv.ConnectorID, err)
	}
}

func (m *Manager) replyChat(ctx context.Context, p ChatProvider, c protocol.Connector, conv protocol.ExternalConversation, in ReplyInput, progress *ReplyProgress) (protocol.ConnectorReplyResult, error) {
	kind := ChatKind(p.ConversationKind(conv))
	if kind == "" {
		kind = ChatKindGroup
	}
	replyMsgID := firstNonEmpty(strings.TrimSpace(in.ReplyToMessageID), conv.Meta.ReplyToMessageID)
	target := ChatReplyTarget{
		ChatID:           conv.Meta.ChatID,
		ChatKind:         kind,
		ChatType:         conv.Meta.ChatType,
		ReplyToMessageID: replyMsgID,
		RootMessageID:    conv.Meta.RootMessageID,
		ThreadID:         conv.Meta.ThreadID,
	}
	m.clearChatTypingForMessage(ctx, p, c, conv, replyMsgID)
	res, err := p.Reply(ctx, c, ChatReplyRequest{
		Target: target,
		Text:   in.Text,
		Files:  in.Files,

		Progress: progress,
	})
	for _, id := range res.ExternalIDs {
		if id != "" {
			_, _ = m.deps.Store.MarkConnectorMessage(ctx, c.ID, p.ExternalMessageID(id))
		}
	}
	out := protocol.ConnectorReplyResult{
		ExternalMessageID: res.ExternalMessageID,
		ExternalIDs:       res.ExternalIDs,
		URL:               res.URL,
	}
	if out.ExternalMessageID == "" && len(out.ExternalIDs) > 0 {
		out.ExternalMessageID = out.ExternalIDs[len(out.ExternalIDs)-1]
	}
	return out, err
}

// NotifyMessagesDropped clears typing reactions left on queued or setup-buffered connector
// messages that were withdrawn, dropped (e.g. removed Workstream member or synchronous StartTurn
// failure), or cancelled before launch. When notifyFailure is true on a still-bound Workstream
// group, it also posts the generic failure notice and records reason in the connector notice.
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
			m.log.Printf("conversation %s: a message was dropped, but its chat can't be told: %v", convID, err)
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
			m.log.Printf("connector %s: a message was dropped, but its chat can't be told: %v", c.ID, berr)
		}
		if notifyFailure && bound {
			if reason != "" {
				author := cleanProviderName(p, src.Author)
				m.setStatus(c.ID, protocol.ConnectorStatusRunning, "A message from "+firstNonEmpty(author, "the group")+" could not start a turn: "+reason)
			}
			if _, rerr := m.replyChat(ctx, p, c, conv, ReplyInput{Text: chatTurnFailedText, ReplyToMessageID: targetMsgID}, nil); rerr != nil {
				m.log.Printf("connector %s: tell chat its message was dropped: %v", c.ID, rerr)
			} else {
				m.logMessage(ctx, protocol.ConversationMessage{ConversationID: conv.ID, Direction: "out", SenderKind: "connector", Text: chatTurnFailedText})
				m.broadcast(c.ID, "")
			}
			continue
		}
		m.clearChatTypingForMessage(ctx, p, c, conv, targetMsgID)
	}
}
