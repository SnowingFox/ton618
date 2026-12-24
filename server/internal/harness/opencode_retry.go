package harness

import (
	"encoding/json"
	"time"
)

// handleRetry reads what OpenCode says while it waits before it asks the model again (`_meta["opencode/retry"]` of a
// session_info_update). null means that the next try begins: its first output, or the next wait, replaces the line.
func (t *openCodeACPTurn) handleRetry(sessionID string, raw json.RawMessage) {
	var retry *struct {
		Attempt     int       `json:"attempt"`
		NextRetryAt time.Time `json:"nextRetryAt"`
		Error       struct {
			Status int `json:"status"`
		} `json:"error"`
	}
	// A subagent has a session of its own. Its wait isn't the turn's.
	if len(raw) == 0 || sessionID != t.sessionID || json.Unmarshal(raw, &retry) != nil || retry == nil {
		return
	}
	ev := RetryingEvent(t.req.TurnID, "", retry.Error.Status, time.Until(retry.NextRetryAt))
	if retry.Attempt > 0 {
		ev.Attempt = &retry.Attempt
	}
	t.cb.emit(ev)
}
