package connectors

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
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
	// TurnID is the turn that sends it, for conversations without message ids (GitHub).
	TurnID string
	// FromOwner marks a reply typed by a person in ton618 (the Integrations view) rather than the
	// captain's turn; SenderID / SenderName say who, for the conversation log.
	FromOwner  bool
	SenderID   string
	SenderName string
}

const (
	// replyClaim covers the uploads before the first message; the API gives a reply two minutes.
	replyClaim = 150 * time.Second
	// larkPartTries: Lark posts a message once however often it is asked, so trying again is safe.
	larkPartTries = 3
)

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
	kind := "bot"
	if in.FromOwner {
		kind = "owner"
	}
	reply := db.ChatAnswer{TurnID: in.TurnID, ConversationID: conv.ID}
	if id := firstNonEmpty(in.ReplyToMessageID, conv.Meta.ReplyToMessageID); id != "" {
		reply.MessageIDs = []string{id}
	}
	if in.FromOwner || (in.TurnID == "" && len(reply.MessageIDs) == 0) {
		return m.sendReply(ctx, c, conv, in, kind, nil)
	}
	for {
		reply, err = m.deps.Store.BeginChatReply(ctx, reply, in.contentKey(), replyClaim)
		if !errors.Is(err, db.ErrChatBusy) {
			break
		}
		select {
		case <-ctx.Done():
			return protocol.ConnectorReplyResult{}, err
		case <-time.After(200 * time.Millisecond):
		}
	}
	if err != nil {
		return protocol.ConnectorReplyResult{}, err
	}
	progress := &ReplyProgress{m: m, answer: reply, tries: 1}
	if c.Kind == protocol.ConnectorKindLark {
		progress.tries = larkPartTries
	}
	res, err := m.sendReply(ctx, c, conv, in, kind, progress)
	failure := ""
	if err != nil {
		failure = err.Error()
	}
	m.save("note how a reply went", func(ctx context.Context) error { return m.deps.Store.EndChatReply(ctx, reply, failure) })
	if err != nil && progress.answer.Said(func(n int) bool { return n == reply.Reply }) {
		err = fmt.Errorf("only a part of the reply is in the chat; send the same reply again to add the rest: %w", err)
	}
	return res, err
}

func (in ReplyInput) contentKey() string {
	h := sha256.New()
	fmt.Fprintf(h, "%d|%s", len(in.Text), in.Text)
	for _, f := range in.Files {
		fmt.Fprintf(h, "|%d|%s|%d|", len(f.Name), f.Name, len(f.Data))
		h.Write(f.Data)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// sendReply sends a reply and logs it in the conversation as said by kind.
func (m *Manager) sendReply(ctx context.Context, c protocol.Connector, conv protocol.ExternalConversation, in ReplyInput, kind string, progress *ReplyProgress) (protocol.ConnectorReplyResult, error) {
	var res protocol.ConnectorReplyResult
	var err error
	if p, ok := m.provider(c.Kind); ok {
		res, err = m.replyChat(ctx, p, c, conv, in, progress)
	} else if c.Kind == protocol.ConnectorKindGitHub {
		if len(in.Files) > 0 {
			return protocol.ConnectorReplyResult{}, errors.New("GitHub replies can't carry files; link to them in the text")
		}
		res, err = m.replyGitHub(ctx, c, conv, in.Text, progress)
	} else {
		err = fmt.Errorf("unknown connector kind %q", c.Kind)
	}
	if err != nil {
		return protocol.ConnectorReplyResult{}, err
	}
	res.OK = true
	res.ConversationID = conv.ID
	logged := in.Text
	if logged == "" {
		names := make([]string, 0, len(in.Files))
		for _, f := range in.Files {
			names = append(names, firstNonEmpty(f.Name, "file"))
		}
		logged = "[sent " + strings.Join(names, ", ") + "]"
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
