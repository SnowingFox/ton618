package harness

import (
	"encoding/json"
	"strings"
	"time"
)

// handleAPIRetry forwards Claude Code's `system/api_retry` frame (a retryable API error such
// as 429/5xx/overloaded, with the attempt counters and backoff) as a `turn_retrying` event,
// so a turn stuck backing off shows why instead of a silent "Working".
func (t *claudeActiveTurn) handleAPIRetry(raw []byte) {
	var f struct {
		Attempt      int    `json:"attempt"`
		MaxRetries   int    `json:"max_retries"`
		RetryDelayMS int64  `json:"retry_delay_ms"`
		ErrorStatus  int    `json:"error_status"`
		Error        string `json:"error"`
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return
	}
	ev := RetryingEvent(t.req.TurnID, strings.TrimSpace(f.Error), f.ErrorStatus, time.Duration(f.RetryDelayMS)*time.Millisecond)
	if f.Attempt > 0 {
		v := f.Attempt
		ev.Attempt = &v
	}
	if f.MaxRetries > 0 {
		v := f.MaxRetries
		ev.MaxRetries = &v
	}
	t.cb.emit(ev)
}
