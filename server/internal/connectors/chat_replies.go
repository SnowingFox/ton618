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

func (m *Manager) replyChat(ctx context.Context, p ChatProvider, c protocol.Connector, conv protocol.ExternalConversation, in ReplyInput) (protocol.ConnectorReplyResult, error) {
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

func (m *Manager) markConversationReplied(convID, replyToMsgID string) {
	if convID == "" || replyToMsgID == "" {
		return
	}
	m.mu.Lock()
	if len(m.repliedMsg) >= 4096 {
		for k := range m.repliedMsg {
			delete(m.repliedMsg, k)
			break
		}
	}
	m.repliedMsg[convID+"|"+replyToMsgID] = struct{}{}
	m.mu.Unlock()
}

func (m *Manager) isConversationReplied(convID, replyToMsgID string) bool {
	if convID == "" || replyToMsgID == "" {
		return false
	}
	m.mu.Lock()
	_, ok := m.repliedMsg[convID+"|"+replyToMsgID]
	m.mu.Unlock()
	return ok
}

// ConversationMessageLister reads a conversation's logged messages (satisfied by *db.DB).
type ConversationMessageLister interface {
	ListConversationMessages(ctx context.Context, conversationID string, limit int) ([]protocol.ConversationMessage, error)
}

func (m *Manager) hasOutboundReplySince(ctx context.Context, conversationID, startedAt string) bool {
	lister, ok := m.deps.Store.(ConversationMessageLister)
	if !ok || strings.TrimSpace(startedAt) == "" {
		return false
	}
	startTime, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(startedAt))
	if err != nil {
		return false
	}
	msgs, err := lister.ListConversationMessages(ctx, conversationID, 10)
	if err != nil {
		return false
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Direction != "out" || msgs[i].SenderKind != "bot" {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(msgs[i].CreatedAt)); err == nil && !t.Before(startTime) {
			return true
		}
	}
	return false
}

// NotifyTurnCompleted mirrors the final assistant answer of a connector-originated (or
// connector-steered) turn on a bound-group / Workstream thread back to the bound external group,
// unless the agent already replied explicitly via `ton connectors reply` (ReplyWith). Wire it to
// turn.Coordinator.SetOnTurnCompleted.
//
// Personal-captain integration threads are skipped (they explicitly call `ton connectors reply`).
func (m *Manager) NotifyTurnCompleted(th protocol.Thread, tr protocol.TurnRecord, status protocol.TurnStatus, finalText string, steerSources ...*protocol.MessageSource) {
	type convTargets struct {
		convID string
		author string
		msgIDs []string
	}
	byConv := make(map[string]*convTargets)
	var order []string
	collect := func(src *protocol.MessageSource) {
		if src == nil || src.Kind != protocol.MessageSourceConnector {
			return
		}
		convID := strings.TrimSpace(src.ConversationID)
		if convID == "" {
			return
		}
		entry, ok := byConv[convID]
		if !ok {
			entry = &convTargets{convID: convID}
			byConv[convID] = entry
			order = append(order, convID)
		}
		if a := strings.TrimSpace(src.Author); a != "" {
			entry.author = a
		}
		addMsgID := func(raw string) {
			mid := strings.TrimSpace(raw)
			if mid == "" {
				return
			}
			for _, existing := range entry.msgIDs {
				if existing == mid {
					return
				}
			}
			entry.msgIDs = append(entry.msgIDs, mid)
		}
		for _, mid := range src.MergedMessageIDs {
			addMsgID(mid)
		}
		addMsgID(src.ExternalMessageID)
	}
	collect(tr.Source)
	for _, src := range steerSources {
		collect(src)
	}
	if len(order) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(m.baseCtx, 2*time.Minute)
	defer cancel()

	for _, convID := range order {
		entry := byConv[convID]
		conv, err := m.deps.Store.GetExternalConversation(ctx, convID)
		if err != nil {
			continue
		}
		c, err := m.deps.Store.GetConnector(ctx, conv.ConnectorID)
		if err != nil || !c.Enabled {
			continue
		}
		p, ok := m.provider(c.Kind)
		if !ok {
			continue
		}
		// Only bound-group / Workstream threads whose conversation still matches the currently
		// bound group auto-mirror replies; personal captains running integration threads keep
		// explicit `ton connectors reply`, and rebinding never leaks into an old group.
		if !m.isBoundConversationForThread(ctx, c, conv, th.ID) {
			for _, mid := range entry.msgIDs {
				m.clearChatTypingForMessage(ctx, p, c, conv, mid)
			}
			continue
		}
		msgIDs := entry.msgIDs
		hasExplicitIDs := len(msgIDs) > 0
		if !hasExplicitIDs && strings.TrimSpace(conv.Meta.ReplyToMessageID) != "" {
			msgIDs = []string{strings.TrimSpace(conv.Meta.ReplyToMessageID)}
		}
		alreadyReplied := false
		for _, mid := range msgIDs {
			if m.isConversationReplied(conv.ID, mid) {
				alreadyReplied = true
				break
			}
		}
		if !alreadyReplied && !hasExplicitIDs && m.hasOutboundReplySince(ctx, conv.ID, tr.StartedAt) {
			alreadyReplied = true
		}
		if alreadyReplied {
			for _, mid := range msgIDs {
				m.clearChatTypingForMessage(ctx, p, c, conv, mid)
			}
			continue
		}
		targetMsgID := ""
		if len(msgIDs) > 0 {
			targetMsgID = msgIDs[len(msgIDs)-1]
			// Clear typing reactions on any earlier steered messages before replying to the latest one.
			for _, earlier := range msgIDs[:len(msgIDs)-1] {
				m.clearChatTypingForMessage(ctx, p, c, conv, earlier)
			}
		}
		switch status {
		case protocol.TurnStatusCompleted:
			reply := strings.TrimSpace(finalText)
			if reply == "" {
				m.clearChatTypingForMessage(ctx, p, c, conv, targetMsgID)
				continue
			}
			if _, err := m.ReplyWith(ctx, conv.ID, ReplyInput{Text: reply, ReplyToMessageID: targetMsgID}); err != nil {
				m.log.Printf("connector %s: mirror workstream reply to %s: %v", c.ID, conv.ID, err)
			}
		case protocol.TurnStatusFailed:
			reason := firstNonEmpty(tr.ErrorMessage, tr.ErrorCode, "turn failed")
			author := cleanProviderName(p, entry.author)
			m.setStatus(c.ID, protocol.ConnectorStatusRunning, "A message from "+firstNonEmpty(author, "the group")+" failed: "+reason)
			if _, err := m.ReplyWith(ctx, conv.ID, ReplyInput{Text: chatTurnFailedText, ReplyToMessageID: targetMsgID}); err != nil {
				m.log.Printf("connector %s: send failure notice to %s: %v", c.ID, conv.ID, err)
			}
		case protocol.TurnStatusCancelled:
			m.clearChatTypingForMessage(ctx, p, c, conv, targetMsgID)
		}
	}
}

// NotifyMessagesDropped clears typing reactions left on queued or setup-buffered connector
// messages that were withdrawn, dropped (e.g. removed Workstream member or synchronous StartTurn
// failure), or cancelled before launch. When notifyFailure is true on a still-bound Workstream
// group, it also posts the generic failure notice and records reason in the connector notice.
func (m *Manager) NotifyMessagesDropped(th protocol.Thread, sources []*protocol.MessageSource, notifyFailure bool, reason string) {
	if len(sources) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(m.baseCtx, 30*time.Second)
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
		if err != nil {
			continue
		}
		c, err := m.deps.Store.GetConnector(ctx, conv.ConnectorID)
		if err != nil || !c.Enabled {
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
		if notifyFailure && m.isBoundConversationForThread(ctx, c, conv, th.ID) {
			if reason != "" {
				author := cleanProviderName(p, src.Author)
				m.setStatus(c.ID, protocol.ConnectorStatusRunning, "A message from "+firstNonEmpty(author, "the group")+" could not start a turn: "+reason)
			}
			if _, rerr := m.replyChat(ctx, p, c, conv, ReplyInput{Text: chatTurnFailedText, ReplyToMessageID: targetMsgID}); rerr == nil {
				m.markConversationReplied(conv.ID, targetMsgID)
				m.logMessage(ctx, protocol.ConversationMessage{ConversationID: conv.ID, Direction: "out", SenderKind: "connector", Text: chatTurnFailedText})
				m.broadcast(c.ID, "")
			}
			continue
		}
		m.clearChatTypingForMessage(ctx, p, c, conv, targetMsgID)
	}
}
