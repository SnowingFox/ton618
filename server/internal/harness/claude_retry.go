package harness

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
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
	ev := protocol.StreamEvent{
		Type:    "turn_retrying",
		TurnID:  t.req.TurnID,
		Code:    strings.TrimSpace(f.Error),
		Message: retryReason(f.ErrorStatus, f.Error),
	}
	if f.Attempt > 0 {
		v := f.Attempt
		ev.Attempt = &v
	}
	if f.MaxRetries > 0 {
		v := f.MaxRetries
		ev.MaxRetries = &v
	}
	if f.ErrorStatus > 0 {
		v := f.ErrorStatus
		ev.ErrorStatus = &v
	}
	if f.RetryDelayMS > 0 {
		v := f.RetryDelayMS
		ev.RetryAfterMS = &v
		ev.RetryAt = time.Now().Add(time.Duration(f.RetryDelayMS) * time.Millisecond).UTC().Format(time.RFC3339Nano)
	}
	t.cb.emit(ev)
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
