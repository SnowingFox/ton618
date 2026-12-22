package connectors

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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

// ReplyProgress knows what of a reply is in the chat. One reply can be several messages, so a send that
// failed half-way goes on with the rest. A nil one sends everything, once.
type ReplyProgress struct {
	m      *Manager
	answer db.ChatAnswer
	tries  int // for each message, before the send counts as failed
}

// partNames names the things a reply consists of (texts, files) by what they say, so they are known again
// in another try, also of a reply that has changed.
func partNames(contents []string) []string {
	names := make([]string, len(contents))
	seen := map[string]int{}
	for i, content := range contents {
		sum := sha256.Sum256([]byte(content))
		name := hex.EncodeToString(sum[:8])
		seen[name]++
		names[i] = fmt.Sprintf("%s#%d", name, seen[name])
	}
	return names
}

// Sent reports whether a part is in the chat already.
func (p *ReplyProgress) Sent(name string) bool { return p != nil && p.answer.Sent(name) }

// Send sends the next message, which carries the named parts. The key is the row and the number of the
// message in it: when the answer to a request was lost, whoever tries again uses the same key, and a
// platform that knows it posts the message once.
func (p *ReplyProgress) Send(ctx context.Context, names []string, send func(ctx context.Context, key string) (id string, err error)) (string, error) {
	if p == nil {
		return send(ctx, "")
	}
	sum := sha256.Sum256(fmt.Appendf(nil, "%s|%d", p.answer.ID, len(p.answer.Parts)+1))
	key := hex.EncodeToString(sum[:16])
	for try := 1; ; try++ {
		mine, err := p.m.deps.Store.KeepChatAnswer(ctx, p.answer, partClaim)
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
			entry := p.answer.Entry(names...)
			p.answer.Parts = append(p.answer.Parts, entry)
			p.m.save("note a sent message", func(ctx context.Context) error { return p.m.deps.Store.ChatPartSent(ctx, p.answer.ID, entry) })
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
