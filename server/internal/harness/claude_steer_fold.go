package harness

// Steer folding (TON-332). While Claude Code still holds a steer in its queue, the next steer
// from the same sender replaces it with one combined user frame (one model request instead of
// several). Steers from different senders are never folded: the owner's message (and its
// images) must never end up inside a crew thread's "[message from TH-n]" frame or a wake-up.
// Every steer in a frame is still reported on its own turn_steered, with its own id, text and
// attachments, so the transcript shows each message exactly as it was sent.

import (
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// claudeSteerPart is one steer as it was sent, inside a (possibly folded) steer frame.
type claudeSteerPart struct {
	steerID     string
	text        string
	attachments []protocol.TurnAttachment
}

type claudePendingSteer struct {
	steerID string
	// origin: who sent the steers in this frame (SteerInput.Origin).
	origin string
	// parts: every steer folded into this frame, oldest first.
	parts       []claudeSteerPart
	text        string
	attachments []protocol.TurnAttachment
	// queuedAt / fromPerson: when a person's steer (the oldest of a folded group) started
	// waiting in Claude's queue; see claude_steer_nudge.go.
	queuedAt      time.Time
	fromPerson    bool
	consumed      bool
	cancelled     bool
	userCancelled bool
	merged        bool
	completed     bool
}

// foldable reports whether a new steer from origin may join this queued frame: only a steer
// from the same sender does.
func (st *claudePendingSteer) foldable(origin string) bool {
	return st.origin == origin
}

// steerParts returns the steers in this frame, oldest first.
func (st *claudePendingSteer) steerParts() []claudeSteerPart {
	if len(st.parts) > 0 {
		return append([]claudeSteerPart(nil), st.parts...)
	}
	return []claudeSteerPart{{steerID: st.steerID, text: st.text, attachments: st.attachments}}
}

// emitSteered reports each steer of a frame Claude took in on its own turn_steered, in order.
func (t *claudeActiveTurn) emitSteered(parts []claudeSteerPart) {
	for _, p := range parts {
		t.cb.emit(protocol.StreamEvent{
			Type:        "turn_steered",
			TurnID:      t.req.TurnID,
			SteerID:     p.steerID,
			Text:        p.text,
			SteerText:   p.text,
			Attachments: p.attachments,
			TS:          nowRFC3339(),
		})
	}
}
