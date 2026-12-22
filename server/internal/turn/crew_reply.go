package turn

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// CrewReply is what a captain did for one of its crew threads (TON-349): a message
// (`ton threads tell`), an answer to the crew's question, an approval or a plan decision.
//
// The record keeps only ids and the kind, never the text or the crew's title: the captain's turn
// can be visible to more people than the crew thread (a private crew under a workspace captain).
// The UI reads the text from the crew thread through an access-checked read (GET
// /api/threads/{captain}/crew-replies/{callId}).
type CrewReply struct {
	ThreadID string
	// Via: tell | answer | approve | plan.
	Via string
	// TurnID / SteerID / QueuedID: what the reply became in the crew thread (a new turn, a steer into
	// its live turn, or a message that waits there and becomes a turn later). Empty for gate decisions.
	TurnID   string
	SteerID  string
	QueuedID string
}

// RecordCrewReply adds a hidden ton618_crew_reply block to the captain's live turn, so the
// captain chat's crew update line knows the captain answered which crew thread. A captain whose
// turn runs on a draining server generation (hot reload) has no live normalizer here: nothing is
// recorded and that reply stays unconfirmed in the UI. Reports whether a block was added.
func (c *Coordinator) RecordCrewReply(ctx context.Context, captainID string, reply CrewReply) bool {
	if c == nil || strings.TrimSpace(captainID) == "" || strings.TrimSpace(reply.ThreadID) == "" {
		return false
	}
	norm, turnID := c.activeTurnNormalizer(captainID)
	if norm == nil {
		return false
	}
	callID := "crew-reply-" + uuid.NewString()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := norm.Emit(ctx, protocol.StreamEvent{
		Type: "tool_call_started", TurnID: turnID, CallID: callID,
		ToolName: protocol.CrewReplyToolName, Input: crewReplyInput(reply, now), StartedAt: now,
	}); err != nil {
		return false
	}
	_, _ = norm.Emit(ctx, protocol.StreamEvent{
		Type: "tool_call_completed", TurnID: turnID, CallID: callID,
		ToolName: protocol.CrewReplyToolName, Status: string(protocol.ToolCallCompleted), CompletedAt: now,
	})
	return true
}

// crewReplyInput is the record's whole payload: ids, the kind and when. No text, no title.
func crewReplyInput(reply CrewReply, at string) map[string]any {
	via := strings.TrimSpace(reply.Via)
	if via == "" {
		via = "tell"
	}
	input := map[string]any{
		"threadId": strings.TrimSpace(reply.ThreadID),
		"via":      via,
		"at":       at,
	}
	if id := strings.TrimSpace(reply.TurnID); id != "" {
		input["turnId"] = id
	}
	if id := strings.TrimSpace(reply.SteerID); id != "" {
		input["steerId"] = id
	}
	if id := strings.TrimSpace(reply.QueuedID); id != "" {
		input["queuedId"] = id
	}
	return input
}
