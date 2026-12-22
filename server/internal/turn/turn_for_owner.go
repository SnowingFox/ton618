package turn

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// How a turn came to be for the owner.
const (
	ForOwnerMarked = "mark" // the captain said so (`ton threads for-owner`)
	ForOwnerAsked  = "ask"  // the captain asked a question on an issue
)

// OwnerMarkPeer is the optional PeerProxy extension that marks a turn an older server still runs.
type OwnerMarkPeer interface {
	MarkTurnForOwner(ctx context.Context, threadID, turnID, via string) error
}

// MarkTurnForOwner marks a running turn of a captain as one its owner should read, whoever opened it (TON-357):
// the captain's chat then shows what the captain writes next. The mark is a hidden ton618_for_owner block of
// that turn. nil means that it is there. turnID is the turn the call came from: when it has ended, nothing is
// marked, also not the turn that runs now.
func (c *Coordinator) MarkTurnForOwner(ctx context.Context, threadID, turnID, via string) error {
	norm, running := c.activeTurnNormalizer(threadID)
	if norm == nil {
		p := c.peerProxy()
		if p == nil || p.ActiveTurnID(threadID) == "" {
			return ErrNoActiveTurn
		}
		peer, ok := p.(OwnerMarkPeer)
		if !ok {
			return errors.New("the server that runs this turn can't mark it")
		}
		return peer.MarkTurnForOwner(ctx, threadID, turnID, via)
	}
	if turnID == "" || running != turnID {
		return ErrNoActiveTurn
	}
	callID, now := "for-owner-"+uuid.NewString(), time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := norm.Emit(ctx, protocol.StreamEvent{Type: "tool_call_started", TurnID: turnID, CallID: callID,
		ToolName: protocol.ForOwnerToolName, Input: map[string]any{"via": via}, StartedAt: now}); err != nil {
		return err
	}
	_, err := norm.Emit(ctx, protocol.StreamEvent{Type: "tool_call_completed", TurnID: turnID, CallID: callID,
		ToolName: protocol.ForOwnerToolName, Status: string(protocol.ToolCallCompleted), CompletedAt: now})
	return err
}
