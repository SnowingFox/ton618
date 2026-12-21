package turn

import (
	"context"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// maxCrewReplyRunes caps the reply text kept in the captain's record; the crew thread has the
// full message.
const maxCrewReplyRunes = 1500

// CrewReply is what a captain told one of its crew threads (TON-349): a message
// (`ton threads tell`), an answer to the crew's question, an approval or a plan decision.
type CrewReply struct {
	ThreadID   string
	ThreadCode string
	Title      string
	// Via: tell | answer | approve | plan.
	Via  string
	Text string
}

// RecordCrewReply adds a hidden ton618_crew_reply block to the captain's live turn, so the
// captain chat's crew update line can show what the captain said to which crew thread without
// opening it. A captain whose turn runs on a draining server generation (hot reload) has no
// live normalizer here: nothing is recorded and the UI falls back to the turn's own
// `ton threads tell|answer|approve|plan <TH-n>` calls. Reports whether a block was added.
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
	input := crewReplyInput(reply)
	if _, err := norm.Emit(ctx, protocol.StreamEvent{
		Type: "tool_call_started", TurnID: turnID, CallID: callID,
		ToolName: protocol.CrewReplyToolName, Input: input, StartedAt: now,
	}); err != nil {
		return false
	}
	_, _ = norm.Emit(ctx, protocol.StreamEvent{
		Type: "tool_call_completed", TurnID: turnID, CallID: callID,
		ToolName: protocol.CrewReplyToolName, Status: string(protocol.ToolCallCompleted), CompletedAt: now,
	})
	return true
}

func crewReplyInput(reply CrewReply) map[string]any {
	via := strings.TrimSpace(reply.Via)
	if via == "" {
		via = "tell"
	}
	input := map[string]any{
		"threadId": strings.TrimSpace(reply.ThreadID),
		"via":      via,
	}
	if code := strings.TrimSpace(reply.ThreadCode); code != "" {
		input["threadCode"] = code
	}
	if title := strings.Join(strings.Fields(reply.Title), " "); title != "" {
		input["title"] = title
	}
	if text := headRunes(strings.TrimSpace(reply.Text), maxCrewReplyRunes); text != "" {
		input["text"] = text
	}
	return input
}

// headRunes keeps the first max runes of s, marking a cut with "…".
func headRunes(s string, max int) string {
	runes := []rune(s)
	if max <= 0 || len(runes) <= max {
		return s
	}
	return strings.TrimRightFunc(string(runes[:max]), unicode.IsSpace) + "…"
}
