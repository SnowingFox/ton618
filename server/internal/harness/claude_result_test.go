package harness_test

import (
	"bufio"
	"context"
	"io"
	"sync"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func runClaudeOutcome(t *testing.T, frames ...map[string]any) (*harness.TurnOutcome, []protocol.StreamEvent) {
	t.Helper()
	mock := &mockExecTarget{
		handler: func(_ context.Context, _ target.ExecRequest, stdin io.Reader, stdout, _ io.Writer) error {
			sc := bufio.NewScanner(stdin)
			for i := 0; i < 2 && sc.Scan(); i++ {
			}
			for _, f := range frames {
				writeJSON(stdout, f)
			}
			return nil
		},
	}
	var mu sync.Mutex
	var events []protocol.StreamEvent
	active, err := harness.NewClaudeRunner(nil).StartTurn(context.Background(), mock, harness.TurnRequest{
		ThreadID: "thr-err",
		TurnID:   "turn-err",
		Prompt:   "hello",
	}, harness.Callbacks{
		OnEvent: func(ev protocol.StreamEvent) {
			mu.Lock()
			events = append(events, ev)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("StartTurn: %v", err)
	}
	outcome, waitErr := active.Wait()
	if waitErr != nil {
		t.Fatalf("Wait: %v", waitErr)
	}
	mu.Lock()
	defer mu.Unlock()
	return outcome, append([]protocol.StreamEvent(nil), events...)
}

func TestClaudeResultErrorNeverUsesSuccessAsCode(t *testing.T) {
	cases := []struct {
		name     string
		frames   []map[string]any
		wantCode string
		wantMsg  string
	}{
		{
			name: "401 auth error with subtype success",
			frames: []map[string]any{
				{
					"type":     "result",
					"subtype":  "success",
					"is_error": true,
					"result":   "Failed to authenticate. API Error: 401 unauthorized: invalid or unknown token",
				},
			},
			wantCode: "gateway_auth_error",
			wantMsg:  "Failed to authenticate. API Error: 401 unauthorized: invalid or unknown token",
		},
		{
			name: "empty subtype generic error",
			frames: []map[string]any{
				{
					"type":     "result",
					"subtype":  "",
					"is_error": true,
					"result":   "Something unexpected went wrong",
				},
			},
			wantCode: "llm_error",
			wantMsg:  "Something unexpected went wrong",
		},
		{
			name: "subtype success with upstream 502 error",
			frames: []map[string]any{
				{
					"type":     "result",
					"subtype":  "success",
					"is_error": true,
					"result":   "API Error: 502 Bad Gateway",
				},
			},
			wantCode: "provider_error",
			wantMsg:  "API Error: 502 Bad Gateway",
		},
		{
			name: "subtype success with 429 rate limit",
			frames: []map[string]any{
				{
					"type":     "result",
					"subtype":  "success",
					"is_error": true,
					"result":   "API Error: 429 Too Many Requests",
				},
			},
			wantCode: "rate_limited",
			wantMsg:  "API Error: 429 Too Many Requests",
		},
		{
			name: "subtype success with bypass permissions failure stays bypass_permissions_disabled",
			frames: []map[string]any{
				{
					"type":     "result",
					"subtype":  "success",
					"is_error": true,
					"result":   "bypassPermissions mode is disabled by settings",
				},
			},
			wantCode: harness.BypassPermissionsErrorCode,
			wantMsg:  "bypassPermissions mode is disabled by settings",
		},
		{
			name: "subtype success with context limit failure",
			frames: []map[string]any{
				{
					"type":     "result",
					"subtype":  "success",
					"is_error": true,
					"result":   "API Error: 400 prompt is too long: 210000 tokens > 200000 maximum",
				},
			},
			wantCode: "context_length_exceeded",
			wantMsg:  "API Error: 400 prompt is too long: 210000 tokens > 200000 maximum",
		},
		{
			name: "non-success subtype preserved",
			frames: []map[string]any{
				{
					"type":     "result",
					"subtype":  "error_max_turns",
					"is_error": true,
					"result":   "Reached maximum turns",
				},
			},
			wantCode: "error_max_turns",
			wantMsg:  "Reached maximum turns",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outcome, _ := runClaudeOutcome(t, tc.frames...)
			if outcome.ErrorCode == "success" {
				t.Fatalf("error code must never be %q", "success")
			}
			if outcome.ErrorCode != tc.wantCode {
				t.Fatalf("ErrorCode = %q, want %q (msg=%q)", outcome.ErrorCode, tc.wantCode, outcome.ErrorMessage)
			}
			if outcome.ErrorMessage != tc.wantMsg {
				t.Fatalf("ErrorMessage = %q, want %q", outcome.ErrorMessage, tc.wantMsg)
			}
		})
	}
}

func TestClaudeSuppressesDuplicateSyntheticAPIErrorAssistantText(t *testing.T) {
	const rawErr = "Failed to authenticate. API Error: 401 unauthorized: invalid or unknown token"

	cases := []struct {
		name           string
		assistantFrame map[string]any
	}{
		{
			name: "isApiErrorMessage flag with error field and synthetic model",
			assistantFrame: map[string]any{
				"type":              "assistant",
				"isApiErrorMessage": true,
				"error":             "authentication_failed",
				"message": map[string]any{
					"model":   "<synthetic>",
					"role":    "assistant",
					"content": []any{map[string]any{"type": "text", "text": rawErr}},
				},
			},
		},
		{
			name: "synthetic model without top-level error field",
			assistantFrame: map[string]any{
				"type": "assistant",
				"message": map[string]any{
					"model":   "<synthetic>",
					"role":    "assistant",
					"content": []any{map[string]any{"type": "text", "text": rawErr}},
				},
			},
		},
		{
			name: "minimal non-streamed assistant API error frame",
			assistantFrame: map[string]any{
				"type": "assistant",
				"message": map[string]any{
					"role":    "assistant",
					"content": []any{map[string]any{"type": "text", "text": rawErr}},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outcome, events := runClaudeOutcome(t,
				tc.assistantFrame,
				map[string]any{
					"type":     "result",
					"subtype":  "success",
					"is_error": true,
					"result":   rawErr,
				},
			)
			for _, ev := range events {
				if ev.Type == "text_delta" {
					t.Fatalf("expected synthetic API error assistant frame to be suppressed, got text_delta=%q", ev.Delta)
				}
			}
			if outcome.FinalText != "" {
				t.Fatalf("expected empty FinalText, got %q", outcome.FinalText)
			}
			if outcome.ErrorCode != "gateway_auth_error" {
				t.Fatalf("ErrorCode = %q, want gateway_auth_error", outcome.ErrorCode)
			}
			if outcome.ErrorMessage != rawErr {
				t.Fatalf("ErrorMessage = %q, want %q", outcome.ErrorMessage, rawErr)
			}
		})
	}
}

func TestClaudeNormalNonStreamedAssistantTextStillEmits(t *testing.T) {
	outcome, events := runClaudeOutcome(t,
		map[string]any{
			"type": "assistant",
			"message": map[string]any{
				"role":    "assistant",
				"content": []any{map[string]any{"type": "text", "text": "Here is your answer."}},
			},
		},
		map[string]any{
			"type":     "result",
			"subtype":  "success",
			"is_error": false,
		},
	)
	if outcome.ErrorCode != "" || outcome.ErrorMessage != "" {
		t.Fatalf("unexpected error: code=%q msg=%q", outcome.ErrorCode, outcome.ErrorMessage)
	}
	foundText := false
	for _, ev := range events {
		if ev.Type == "text_delta" && ev.Delta == "Here is your answer." {
			foundText = true
		}
	}
	if !foundText {
		t.Fatalf("expected normal assistant text_delta, got events: %+v", events)
	}
}

// Claude Code 2.1 reports the status and the provider's error type beside the text (TON-618).
func TestClaudeReportsFailureFields(t *testing.T) {
	outcome, _ := runClaudeOutcome(t,
		map[string]any{"type": "rate_limit_event", "rate_limit_info": map[string]any{"status": "rejected", "rateLimitType": "five_hour", "resetsAt": 1798560000}},
		map[string]any{"type": "assistant", "is_api_error_message": true, "error": "rate_limit", "message": map[string]any{
			"model": "<synthetic>", "role": "assistant", "content": []any{map[string]any{"type": "text", "text": "You've hit your limit"}}}},
		map[string]any{"type": "result", "subtype": "success", "is_error": true, "api_error_status": 429, "api_error_type": "rate_limit_error", "result": "You've hit your limit"},
	)
	got := outcome.Failure
	if got.Status != 429 || got.Types[0] != "rate_limit_error" || got.Types[2] != "rate_limit" || got.ResetsAt != "2026-12-29T16:00:00Z" {
		t.Fatalf("Failure = %+v", got)
	}
}
