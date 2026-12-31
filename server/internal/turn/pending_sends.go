package turn

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// pendingSend is a message that arrived while its turn was still preparing its checkout or
// carry-over. It is folded into the turn's prompt once ready and emitted as a steer block.
type pendingSend struct {
	steerID     string
	text        string
	attachments []protocol.TurnAttachment
	source      *protocol.MessageSource
	person      bool
	intent      protocol.TurnIntent
	replyTo     *protocol.TurnReplyRef
	held        bool // stored as a note of the turn too (holdForTurn)
}

// openPending starts accepting messages for the turn while its checkout is prepared.
func (m *managedTurn) openPending() {
	m.pendMu.Lock()
	m.pendOpen = true
	m.pendMu.Unlock()
	m.markOpened()
}

// queuePending queues a message on a turn that is preparing its checkout. ok is false when the
// turn isn't preparing (the caller steers or waits as usual).
func (m *managedTurn) queuePending(id string, held bool, text string, attachments []protocol.TurnAttachment, source *protocol.MessageSource, person bool, intent protocol.TurnIntent, replyTo *protocol.TurnReplyRef) bool {
	if m == nil {
		return false
	}
	m.pendMu.Lock()
	defer m.pendMu.Unlock()
	if !m.pendOpen {
		return false
	}
	m.pending = append(m.pending, pendingSend{
		steerID:     id,
		text:        text,
		attachments: attachments,
		source:      source,
		person:      person,
		intent:      intent,
		replyTo:     cloneTurnReplyRef(replyTo),
		held:        held,
	})
	return true
}

// cancelPending withdraws a queued message (edit / remove in the composer queue).
func (m *managedTurn) cancelPending(steerID string) bool {
	if m == nil {
		return false
	}
	m.pendMu.Lock()
	defer m.pendMu.Unlock()
	for i, p := range m.pending {
		if p.steerID == steerID {
			m.pending = append(m.pending[:i], m.pending[i+1:]...)
			return true
		}
	}
	return false
}

// preparing reports whether the turn is still queueing messages for after its checkout.
func (m *managedTurn) preparing() bool {
	if m == nil {
		return false
	}
	m.pendMu.Lock()
	defer m.pendMu.Unlock()
	return m.pendOpen
}

// drainPending stops queueing and returns what was queued, in order.
func (m *managedTurn) drainPending() []pendingSend {
	m.pendMu.Lock()
	defer m.pendMu.Unlock()
	m.pendOpen = false
	out := m.pending
	m.pending = nil
	return out
}

// foldPending appends queued messages to the turn's prompt and attachments, and emits one
// turn_steered per message so the transcript shows them in order and the composer queue
// acknowledges them by steer id.
func foldPending(ctx context.Context, norm *Normalizer, turnID string, input *StartTurnInput, pending []pendingSend) {
	for _, p := range pending {
		text := harness.MessageText(p.text)
		promptChunk := text
		if replyPrefix := formatReplyPromptPrefix(p.replyTo); replyPrefix != "" && !harness.IsSlashCommand(text) {
			promptChunk = replyPrefix + text
		}
		if promptChunk != "" {
			if strings.TrimSpace(input.Message) == "" {
				input.Message = promptChunk
			} else {
				input.Message = strings.TrimRight(input.Message, "\n") + "\n\n" + promptChunk
			}
		}
		if len(p.attachments) > 0 {
			input.Attachments = append(append([]protocol.TurnAttachment(nil), input.Attachments...), p.attachments...)
		}
		if norm != nil {
			_, _ = norm.Emit(ctx, protocol.StreamEvent{
				Type:        "turn_steered",
				TurnID:      turnID,
				SteerID:     p.steerID,
				Text:        text,
				SteerText:   text,
				Attachments: p.attachments,
				Source:      p.source,
				FromPerson:  p.person && p.source == nil,
				Intent:      p.intent,
				ReplyTo:     cloneTurnReplyRef(p.replyTo),
				TS:          time.Now().UTC().Format(time.RFC3339Nano),
			})
		}
	}
}

// queueWhilePreparing queues a message on the thread's turn while that turn is still preparing
// (machine wake, clone, worktree). ok is false when there is no such turn, or when it acts as
// another user than sender (TON-107: its prompt would carry this message with their keys). A turn that
// waits for its Git host, a place or its computer refuses the message (managedTurn.storesMessages): the caller, perhaps the next server, stores it.
func (c *Coordinator) queueWhilePreparing(ctx context.Context, threadID, sender, text string, attachments []protocol.TurnAttachment, source *protocol.MessageSource, intent protocol.TurnIntent, replyTo *protocol.TurnReplyRef) (protocol.SteerReceipt, bool, error) {
	if strings.TrimSpace(text) == "" && len(attachments) == 0 {
		return protocol.SteerReceipt{}, false, nil
	}
	c.mu.RLock()
	m := c.active[threadID]
	var turnID string
	starting := false
	if m != nil {
		turnID, starting = m.turnID, m.active == nil
	}
	c.mu.RUnlock()
	if m == nil || turnID == "" || !inputAllowed(m.actingUser, sender) || !m.causeJoins(auth.CauseFrom(ctx)) {
		return protocol.SteerReceipt{}, false, nil
	}
	if err := c.checkPlanSteer(ctx, threadID, sender, source); err != nil {
		return protocol.SteerReceipt{}, false, err
	}
	if (m.storesMessages.Load() || starting && !m.preparing() && m.device.waiting()) && c.canQueue() { // set together with turnID
		return protocol.SteerReceipt{}, false, fmt.Errorf("%w: its turn waits before its agent starts", harness.ErrInputRefused)
	}
	if !m.preparing() {
		return protocol.SteerReceipt{}, false, nil
	}
	if err := c.letCauseJoin(ctx, m, auth.CauseOf(ctx)); err != nil {
		return protocol.SteerReceipt{}, false, err
	}
	id := uuid.NewString()
	held, err := c.holdForTurn(ctx, m, id, sender, harness.MessageText(text), attachments, source, auth.CauseOf(ctx))
	if err != nil {
		return protocol.SteerReceipt{}, false, err
	}
	if !m.queuePending(id, held, harness.MessageText(text), attachments, source, steerFromPerson(ctx, source), intent, replyTo) {
		if held {
			c.letGo(ctx, m, id)
		}
		return protocol.SteerReceipt{}, false, nil
	}
	return protocol.SteerReceipt{SteerID: id, TurnID: turnID, Status: "queued"}, true, nil
}
