package harness_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
)

// A main-agent api_retry frame becomes a turn_retrying event with the counters and backoff;
// a subagent's retry (parent_tool_use_id set) does not mark the whole turn as retrying.
func TestClaudeAPIRetryEmitsTurnRetrying(t *testing.T) {
	events := runClaudeFrames(t, harness.Callbacks{},
		map[string]any{"type": "system", "subtype": "api_retry", "attempt": 2, "max_retries": 10,
			"retry_delay_ms": 37594, "error_status": 429, "error": "rate_limit"},
		map[string]any{"type": "system", "subtype": "api_retry", "parent_tool_use_id": "call_sub",
			"attempt": 1, "max_retries": 10, "retry_delay_ms": 1000, "error_status": 529, "error": "overloaded"},
		map[string]any{"type": "result", "subtype": "success", "is_error": false},
	)
	var got int
	for _, ev := range events {
		if ev.Type != "turn_retrying" {
			continue
		}
		got++
		if ev.Attempt == nil || *ev.Attempt != 2 || ev.MaxRetries == nil || *ev.MaxRetries != 10 {
			t.Fatalf("unexpected counters: %+v", ev)
		}
		if ev.ErrorStatus == nil || *ev.ErrorStatus != 429 || ev.Code != "rate_limit" {
			t.Fatalf("unexpected error fields: %+v", ev)
		}
		if ev.RetryAfterMS == nil || *ev.RetryAfterMS != 37594 || ev.RetryAt == "" {
			t.Fatalf("unexpected backoff: %+v", ev)
		}
		if ev.Message != "Rate limited by the model provider" {
			t.Fatalf("unexpected message: %q", ev.Message)
		}
	}
	if got != 1 {
		t.Fatalf("expected exactly one turn_retrying event, got %d", got)
	}
}
