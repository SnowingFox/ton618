package connectors

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
)

const (
	// partTimeout is the time one message may take. A claim lasts longer, so when it is taken over, the
	// request of the one who had it is over.
	partTimeout = 20 * time.Second
	partClaim   = 45 * time.Second
)

// errAnswerTaken: another server sends this answer by now.
var errAnswerTaken = errors.New("another server sends this answer")

// ReplyProgress knows which parts of a reply are in the chat. One reply can be several messages, so a send
// that failed half-way goes on with the rest. A nil one sends everything, once.
type ReplyProgress struct {
	m      *Manager
	answer db.ChatAnswer
	tries  int // for each part, before the send counts as failed
}

// Sent reports whether a part is in the chat already.
func (p *ReplyProgress) Sent(part string) bool {
	return p != nil && slices.Contains(p.answer.Parts, part)
}

// Send sends one message that carries parts, unless they are all there. The key is the same each time these
// parts are sent: a platform that knows it posts the message once, also when the answer to an earlier
// request was lost.
func (p *ReplyProgress) Send(ctx context.Context, parts []string, send func(ctx context.Context, key string) (id string, err error)) (string, error) {
	if p == nil {
		return send(ctx, "")
	}
	if !slices.ContainsFunc(parts, func(part string) bool { return !p.Sent(part) }) {
		return "", nil
	}
	sum := sha256.Sum256([]byte(p.answer.ID + "|" + parts[0]))
	key := hex.EncodeToString(sum[:16])
	for try := 1; ; try++ {
		mine, err := p.m.deps.Store.KeepChatAnswer(ctx, p.answer.ID, p.answer.Tries, partClaim)
		if err != nil {
			return "", err
		}
		if !mine {
			return "", errAnswerTaken
		}
		pctx, cancel := context.WithTimeout(ctx, partTimeout)
		id, err := send(pctx, key)
		cancel()
		if err == nil {
			p.answer.Parts = append(p.answer.Parts, parts...)
			p.m.save("note a sent part", func(ctx context.Context) error {
				return p.m.deps.Store.ChatPartsSent(ctx, p.answer.ID, parts)
			})
			return id, nil
		}
		if try >= p.tries || ctx.Err() != nil {
			return "", err
		}
		select {
		case <-ctx.Done():
			return "", err
		case <-time.After(p.m.deps.SendRetryDelay):
		}
	}
}

// save writes what happened, whatever became of the caller. When it can't, a message may come twice.
func (m *Manager) save(what string, write func(ctx context.Context) error) {
	for try := 1; ; try++ {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := write(ctx)
		cancel()
		if err == nil {
			return
		}
		if try == 3 {
			m.log.Printf("chat answers: %s: %v", what, err)
			return
		}
		time.Sleep(200 * time.Millisecond)
	}
}
