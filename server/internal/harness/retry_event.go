package harness

import (
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// RetryingEvent says that the agent asks the model again after wait, because of a call that failed with status. So a turn
// that only waits shows why instead of a silent "Working". 0 means unknown for both.
func RetryingEvent(turnID, code string, status int, wait time.Duration) protocol.StreamEvent {
	ev := protocol.StreamEvent{Type: "turn_retrying", TurnID: turnID, Code: code, Message: retryReason(status, code)}
	if status > 0 {
		ev.ErrorStatus = &status
	}
	if wait > 0 {
		ms := wait.Milliseconds()
		ev.RetryAfterMS = &ms
		ev.RetryAt = time.Now().Add(wait).UTC().Format(time.RFC3339Nano)
	}
	return ev
}

func retryReason(status int, kind string) string {
	switch {
	case status == 429 || strings.Contains(kind, "rate_limit"):
		return "Rate limited by the model provider"
	case status == 529 || strings.Contains(kind, "overloaded"):
		return "Model provider is overloaded"
	case status >= 500:
		return "Model provider error"
	case status == 0 && (kind == "" || strings.Contains(kind, "connection")):
		return "Connection to the model provider failed"
	default:
		return "Model request failed"
	}
}
