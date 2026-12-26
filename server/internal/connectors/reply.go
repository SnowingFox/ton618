package connectors

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// ReplyFile is an image or file an agent sends with a reply.
type ReplyFile struct {
	Name string
	Data []byte
}

// ReplyInput is what an agent sends to an external conversation.
type ReplyInput struct {
	Text  string
	Files []ReplyFile
	// ReplyToMessageID optionally pins the reply to a specific inbound message id (used when
	// concurrent queued workstream turns finish in order after a newer message arrived).
	ReplyToMessageID string
	// TurnID is the turn that sends it. The reply is stored then: what the turn ends with is not sent on
	// top, and RetryReply can send what is missing.
	TurnID string
	// FromOwner marks a reply typed by a person in ton618 (the Integrations view) rather than the
	// captain's turn; SenderID / SenderName say who, for the conversation log.
	FromOwner  bool
	SenderID   string
	SenderName string
}

// Reply sends text to an external conversation through its connector.
func (m *Manager) Reply(ctx context.Context, conversationID, text string) (protocol.ConnectorReplyResult, error) {
	return m.ReplyWith(ctx, conversationID, ReplyInput{Text: text})
}

// ReplyWith sends text and files (images and files; supported by chat providers) to an external conversation.
func (m *Manager) ReplyWith(ctx context.Context, conversationID string, in ReplyInput) (protocol.ConnectorReplyResult, error) {
	in.Text = strings.TrimSpace(in.Text)
	if in.Text == "" && len(in.Files) == 0 {
		return protocol.ConnectorReplyResult{}, errors.New("reply text is required")
	}
	conv, c, err := m.replyConversation(ctx, conversationID)
	if err != nil {
		return protocol.ConnectorReplyResult{}, err
	}
	in.Text = strings.ReplaceAll(in.Text, "\x00", "")
	if in.FromOwner {
		return m.sendReply(ctx, c, conv, in, "owner", nil)
	}
	in.Text = hiddentoken.Hide(in.Text) // an agent wrote it
	if in.TurnID == "" {
		return m.sendReply(ctx, c, conv, in, "bot", nil)
	}
	a := db.ChatAnswer{TurnID: in.TurnID, ConversationID: conv.ID, Text: in.Text}
	for _, f := range in.Files {
		a.Files = append(a.Files, strings.ReplaceAll(f.Name, "\x00", ""))
	}
	if a, err = m.deps.Store.BeginChatReply(ctx, a, answerClaim); err != nil {
		return protocol.ConnectorReplyResult{}, err
	}
	return m.sendOwn(ctx, c, conv, in, a)
}

// RetryReply sends what is missing of a stored reply. Nothing goes out when it is complete.
func (m *Manager) RetryReply(ctx context.Context, conversationID, replyID string) (protocol.ConnectorReplyResult, error) {
	conv, c, err := m.replyConversation(ctx, conversationID)
	if err != nil {
		return protocol.ConnectorReplyResult{}, err
	}
	a, err := m.deps.Store.RetryChatReply(ctx, conv.ID, replyID, answerClaim)
	if err != nil {
		return protocol.ConnectorReplyResult{}, err
	}
	in := ReplyInput{Text: a.Text}
	for _, name := range a.Files {
		in.Files = append(in.Files, ReplyFile{Name: name})
	}
	return m.sendOwn(ctx, c, conv, in, a)
}

// ReplyIncomplete is the error of a stored reply that is not, or not surely, all in the chat.
type ReplyIncomplete struct {
	ReplyID, ConversationID string
	Sent, Of                int
	Err                     error
}

func (e *ReplyIncomplete) Error() string {
	return fmt.Sprintf("%d of %d messages of this reply are confirmed: %v. To send the rest, run `ton connectors reply %s --retry %s` (sending the text again would post it twice)",
		e.Sent, e.Of, e.Err, e.ConversationID, e.ReplyID)
}

func (e *ReplyIncomplete) Unwrap() error { return e.Err }

// sendOwn sends a stored reply of the agent's own. When it fails, the agent can retry it; what is still
// missing when the turn is over is said in the thread (answerChat).
func (m *Manager) sendOwn(ctx context.Context, c protocol.Connector, conv protocol.ExternalConversation, in ReplyInput, a db.ChatAnswer) (protocol.ConnectorReplyResult, error) {
	res, err := m.sendReply(ctx, c, conv, in, "bot", &a)
	if err == nil {
		_ = m.save("settle a reply", func(ctx context.Context) error { return m.deps.Store.SettleChatAnswer(ctx, a, "") })
		return res, nil
	}
	_ = m.save("note a failed reply", func(ctx context.Context) error { return m.deps.Store.ReleaseChatAnswer(ctx, a, 0, err.Error()) })
	if len(a.Messages) == 0 {
		return res, fmt.Errorf("nothing was sent: %w", err)
	}
	return res, &ReplyIncomplete{ReplyID: a.ID, ConversationID: conv.ID, Sent: a.Sent, Of: len(a.Messages), Err: err}
}

// replyConversation loads a conversation that can be replied to.
func (m *Manager) replyConversation(ctx context.Context, id string) (conv protocol.ExternalConversation, c protocol.Connector, err error) {
	if conv, err = m.deps.Store.GetExternalConversation(ctx, id); err != nil {
		return conv, c, err
	}
	if c, err = m.deps.Store.GetConnector(ctx, conv.ConnectorID); err == nil && !c.Enabled {
		err = ErrConnectorDisabled
	}
	return conv, c, err
}
