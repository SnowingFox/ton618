package connectors

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// checkCaptain reports ErrBotNotCaptain when c's bot exists but is not a captain. Workspace-scoped
// Workstreams connectors have no single bot_id (each group resolves its bound workstream per message).
func (m *Manager) checkCaptain(ctx context.Context, c protocol.Connector) error {
	if c.IsWorkstreamsScope() && strings.TrimSpace(c.BotID) == "" {
		return nil
	}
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

// resolvedChatTarget describes which thread an inbound chat message routes to.
// For workspace-level Workstreams Lark bots (Scope == "workstreams"), target resolution looks up
// the 1:1 (connector_id, external_chat_id) -> workstream thread mapping in chat_bindings.
type resolvedChatTarget struct {
	workstream     bool
	thread         protocol.Thread
	boundGroupID   string
	boundGroupName string
	// refusal, when non-empty, stops handling before account linking and replies with this notice.
	refusal string
}

func (t resolvedChatTarget) botID(c protocol.Connector) string {
	if t.thread.ID != "" {
		return t.thread.ID
	}
	return c.BotID
}

func (m *Manager) isWorkstreamBot(ctx context.Context, botID string) (protocol.Thread, bool, error) {
	if strings.TrimSpace(botID) == "" {
		return protocol.Thread{}, false, nil
	}
	tg, ok := m.deps.Store.(ThreadGetter)
	if !ok {
		return protocol.Thread{}, false, nil
	}
	th, err := tg.GetThread(ctx, botID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return protocol.Thread{}, false, nil
		}
		return protocol.Thread{}, false, err
	}
	return th, protocol.IsWorkstream(th), nil
}

func (m *Manager) boundGroup(ctx context.Context, c protocol.Connector) (chatID, groupName string) {
	if c.IsWorkstreamsScope() {
		return "", ""
	}
	if bs, ok := m.deps.Store.(ChatBindingStore); ok {
		if b, err := bs.GetChatBindingByConnector(ctx, c.ID); err == nil && strings.TrimSpace(b.ExternalChatID) != "" {
			return strings.TrimSpace(b.ExternalChatID), strings.TrimSpace(b.ExternalChatName)
		}
		if c.BotID != "" {
			if b, err := bs.GetChatBindingByThread(ctx, c.BotID); err == nil && b.ConnectorID == c.ID && strings.TrimSpace(b.ExternalChatID) != "" {
				return strings.TrimSpace(b.ExternalChatID), strings.TrimSpace(b.ExternalChatName)
			}
		}
	}
	p, ok := m.provider(c.Kind)
	if !ok {
		return "", ""
	}
	bp, ok := p.(ChatBoundGroupProvider)
	if !ok {
		return "", ""
	}
	return bp.BoundGroup(ctx, c)
}

// resolveChatTarget maps an inbound message to its Workstream (or personal captain) before linking
// or delivery, enforcing the 1:1 Workstream <-> Lark group rule and group-only @mention rule.
func (m *Manager) resolveChatTarget(ctx context.Context, p ChatProvider, c protocol.Connector, msg ChatMessage) (resolvedChatTarget, error) {
	if c.IsWorkstreamsScope() {
		if msg.ChatKind == ChatKindDM {
			return resolvedChatTarget{
				workstream: true,
				refusal:    "This bot connects " + p.Label(c) + " groups to Workstreams. Add me to a group, bind that group to a workstream in ton618, and @-mention me there.",
			}, nil
		}
		bs, ok := m.deps.Store.(ChatBindingStore)
		if !ok {
			return resolvedChatTarget{
				workstream: true,
				refusal:    "Group bindings aren't available on this server.",
			}, nil
		}
		b, err := bs.GetChatBindingByConnectorAndChat(ctx, c.ID, msg.ChatID)
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return resolvedChatTarget{
					workstream: true,
					refusal:    "This group isn't bound to a workstream yet. Open a workstream in ton618 and choose Bind a Lark group… from its ⋯ menu.",
				}, nil
			}
			return resolvedChatTarget{}, err
		}
		wsThread, isWS, err := m.isWorkstreamBot(ctx, b.ThreadID)
		if err != nil {
			return resolvedChatTarget{}, err
		}
		if !isWS {
			return resolvedChatTarget{
				workstream: true,
				refusal:    "The workstream bound to this group is no longer available.",
			}, nil
		}
		return resolvedChatTarget{
			workstream:     true,
			thread:         wsThread,
			boundGroupID:   strings.TrimSpace(b.ExternalChatID),
			boundGroupName: strings.TrimSpace(b.ExternalChatName),
		}, nil
	}

	wsThread, isWS, err := m.isWorkstreamBot(ctx, c.BotID)
	if err != nil {
		return resolvedChatTarget{}, err
	}
	boundID, boundName := m.boundGroup(ctx, c)
	if isWS && boundID == "" {
		return resolvedChatTarget{
			workstream: true,
			thread:     wsThread,
			refusal:    "This workstream hasn't bound a " + p.Label(c) + " group yet. Bind one in ton618 first.",
		}, nil
	}
	if boundID != "" {
		if msg.ChatKind == ChatKindDM {
			return resolvedChatTarget{
				workstream:     isWS,
				thread:         wsThread,
				boundGroupID:   boundID,
				boundGroupName: boundName,
				refusal:        "This bot is bound to a single group and only answers @-mentions there.",
			}, nil
		}
		if msg.ChatID != boundID {
			return resolvedChatTarget{
				workstream:     isWS,
				thread:         wsThread,
				boundGroupID:   boundID,
				boundGroupName: boundName,
				refusal:        "This bot is bound to a different group and only answers @-mentions there.",
			}, nil
		}
	}
	return resolvedChatTarget{
		workstream:     isWS,
		thread:         wsThread,
		boundGroupID:   boundID,
		boundGroupName: boundName,
	}, nil
}

// isBoundConversationForThread reports whether conv is currently bound to threadID on connector c
// (used by answerChat / NotifyMessagesDropped so replies mirror to the right group and
// rebinding/unbinding never leaks replies into an old group).
func (m *Manager) isBoundConversationForThread(ctx context.Context, c protocol.Connector, conv protocol.ExternalConversation, threadID string) (bool, error) {
	if conv.ThreadID != threadID || strings.TrimSpace(conv.Meta.ChatID) == "" {
		return false, nil
	}
	if bs, ok := m.deps.Store.(ChatBindingStore); ok {
		b, err := bs.GetChatBindingByThread(ctx, threadID)
		if err == nil {
			return b.ConnectorID == c.ID && strings.TrimSpace(b.ExternalChatID) == strings.TrimSpace(conv.Meta.ChatID), nil
		}
		if !errors.Is(err, db.ErrNotFound) {
			return false, err
		}
	}
	if c.IsWorkstreamsScope() {
		return false, nil
	}
	boundID, _ := m.boundGroup(ctx, c)
	return boundID != "" && strings.TrimSpace(conv.Meta.ChatID) == boundID && threadID == c.BotID, nil
}
