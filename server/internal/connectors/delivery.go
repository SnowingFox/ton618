package connectors

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	// postTimeout is the time one message may take. A claim lasts longer and is renewed all the time, so
	// when somebody else gets it, the request of the one who had it is over.
	postTimeout = 20 * time.Second
	answerClaim = 45 * time.Second
	// larkPostTries: Lark posts a message once however often it is asked, so trying again is safe.
	larkPostTries = 3
)

// errAnswerTaken: another server sends this answer by now, or it must not be sent any more.
var errAnswerTaken = errors.New("another server sends this answer")

// outlet is the way into one conversation.
type outlet struct {
	plan  func(ctx context.Context) ([]string, error) // uploads the files and makes the requests, one per message
	post  func(ctx context.Context, request, key string) (id, url string, err error)
	seen  func(id string) string // marks a message as our own, so it doesn't come back in
	tries int                    // per message of the agent's own reply
}

func (m *Manager) outlet(c protocol.Connector, conv protocol.ExternalConversation, in ReplyInput) (outlet, error) {
	if p, ok := m.provider(c.Kind); ok {
		out := outlet{tries: 1, seen: p.ExternalMessageID,
			plan: func(ctx context.Context) ([]string, error) { return p.PlanReply(ctx, c, chatReplyRequest(p, conv, in)) },
			post: func(ctx context.Context, request, key string) (string, string, error) {
				id, err := p.PostMessage(ctx, c, request, key)
				return id, "", err
			}}
		if c.Kind == protocol.ConnectorKindLark {
			out.tries = larkPostTries
		}
		return out, nil
	}
	if c.Kind == protocol.ConnectorKindGitHub {
		return m.githubOutlet(c, conv, in)
	}
	return outlet{}, fmt.Errorf("unknown connector kind %q", c.Kind)
}

// sendReply sends in, said by kind, and logs it in the conversation. With a, a stored delivery, it goes on
// where that one is; a tells afterwards how far it came. Without, everything goes out once.
func (m *Manager) sendReply(ctx context.Context, c protocol.Connector, conv protocol.ExternalConversation, in ReplyInput, kind string, a *db.ChatAnswer) (protocol.ConnectorReplyResult, error) {
	out, err := m.outlet(c, conv, in)
	if err != nil {
		return protocol.ConnectorReplyResult{}, err
	}
	// The first try took the typing sign off its message; a retry must not take it off a newer one.
	retry := a != nil && a.Own && len(a.Messages) > 0
	if p, ok := m.provider(c.Kind); ok && !retry {
		m.clearChatTypingForMessage(ctx, p, c, conv, firstNonEmpty(in.ReplyToMessageID, conv.Meta.ReplyToMessageID))
	}
	stored := a != nil
	if !stored {
		a = &db.ChatAnswer{ID: uuid.NewString()}
	}
	before := a.Sent
	res, err := m.post(ctx, c, out, a, stored)
	if err != nil {
		return protocol.ConnectorReplyResult{}, err
	}
	res.OK, res.ConversationID = true, conv.ID
	if a.Own {
		res.ReplyID = a.ID
	}
	if a.Sent == before {
		return res, nil // it was complete
	}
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

func (m *Manager) post(ctx context.Context, c protocol.Connector, out outlet, a *db.ChatAnswer, stored bool) (res protocol.ConnectorReplyResult, err error) {
	store := m.deps.Store
	if stored {
		held, drop := context.WithCancelCause(ctx)
		defer drop(nil)
		go m.holdClaim(held, *a, drop)
		defer func() {
			if err != nil && errors.Is(context.Cause(held), errAnswerTaken) {
				err = errAnswerTaken
			}
		}()
		ctx = held
	}
	if len(a.Messages) == 0 {
		messages, err := out.plan(ctx)
		if err != nil {
			return res, err
		}
		if stored {
			mine, err := store.SaveChatMessages(ctx, *a, messages)
			if err != nil {
				return res, err
			}
			if !mine {
				return res, errAnswerTaken
			}
		}
		a.Messages = messages
	}
	for a.Sent < len(a.Messages) {
		id, url, err := m.postNext(ctx, out, *a, stored)
		if err != nil {
			return res, err
		}
		if id != "" {
			_, _ = store.MarkConnectorMessage(ctx, c.ID, out.seen(id))
			res.ExternalIDs = append(res.ExternalIDs, id)
			res.ExternalMessageID = id
		}
		res.URL = firstNonEmpty(url, res.URL)
		if stored {
			// Unless it is noted, the next message must not go out: the next try repeats this one, with its key.
			if err := m.save("note a sent message", func(ctx context.Context) error { return store.ChatMessagesSent(ctx, a.ID, a.Sent+1) }); err != nil {
				return res, fmt.Errorf("a message was sent, but that could not be saved: %w", err)
			}
		}
		a.Sent++
	}
	return res, nil
}

// postNext posts the next message. Its key is the delivery and its number, whoever tries and how often.
func (m *Manager) postNext(ctx context.Context, out outlet, a db.ChatAnswer, stored bool) (id, url string, err error) {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s|%d", a.ID, a.Sent+1))
	key := hex.EncodeToString(sum[:16])
	for try := 1; ; try++ {
		if stored {
			mine, err := m.deps.Store.KeepChatAnswer(ctx, a, answerClaim)
			if err != nil {
				return "", "", err
			}
			if !mine {
				return "", "", errAnswerTaken
			}
		}
		pctx, cancel := context.WithTimeout(ctx, postTimeout)
		id, url, err = out.post(pctx, a.Messages[a.Sent], key)
		cancel()
		if err == nil || !a.Own || try >= out.tries {
			return id, url, err
		}
		select {
		case <-ctx.Done():
			return "", "", err
		case <-time.After(m.deps.SendRetryDelay):
		}
	}
}

// holdClaim renews the claim until ctx ends, also while files are uploaded, and calls drop when it is lost.
func (m *Manager) holdClaim(ctx context.Context, a db.ChatAnswer, drop context.CancelCauseFunc) {
	tick := time.NewTicker(answerClaim / 4)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if mine, err := m.deps.Store.KeepChatAnswer(ctx, a, answerClaim); err == nil && !mine {
				drop(errAnswerTaken)
				return
			}
		}
	}
}

// save writes what happened, whatever became of the caller.
func (m *Manager) save(what string, write func(ctx context.Context) error) error {
	for try := 1; ; try++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := write(ctx)
		cancel()
		if err == nil {
			return nil
		}
		if try == 3 {
			m.log.Printf("chat answers: %s: %s", what, errkind.Of(err))
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}
