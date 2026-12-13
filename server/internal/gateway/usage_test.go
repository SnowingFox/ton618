package gateway_test

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/gateway"
)

const anthropic1hSSE = `event: message_start
data: {"type":"message_start","message":{"id":"msg_1","usage":{"input_tokens":10,"output_tokens":1,"cache_read_input_tokens":0,"cache_creation_input_tokens":300,"cache_creation":{"ephemeral_5m_input_tokens":100,"ephemeral_1h_input_tokens":200}}}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":40}}

`

const anthropic1hJSON = `{"id":"msg_2","usage":{"input_tokens":10,"output_tokens":40,"cache_read_input_tokens":0,"cache_creation_input_tokens":300,"cache_creation":{"ephemeral_5m_input_tokens":100,"ephemeral_1h_input_tokens":200}}}`

// Anthropic cache_creation splits cache writes by TTL; the total stays in CacheWriteTokens and
// the 1-hour part is charged at 2× the prompt price (the listed cache-write price is the
// 5-minute rate).
func TestCostMicrosOneHourCacheWrites(t *testing.T) {
	want := gateway.Usage{InputTokens: 10, OutputTokens: 40, CacheWriteTokens: 300, CacheWrite1hTokens: 200}
	for _, chunk := range []int{1, 13, 1 << 20} {
		if got := meter(t, gateway.WireAnthropicMessages, true, anthropic1hSSE, chunk); got != want {
			t.Fatalf("stream (chunk %d): got %+v want %+v", chunk, got, want)
		}
	}
	if got := meter(t, gateway.WireAnthropicMessages, false, anthropic1hJSON, 7); got != want {
		t.Fatalf("json: got %+v want %+v", got, want)
	}

	p := gateway.ModelPrice{
		Prompt: gateway.ParsePrice("0.000004"), Completion: gateway.ParsePrice("0.00002"),
		CacheRead: gateway.ParsePrice("0.0000004"), CacheWrite: gateway.ParsePrice("0.000005"),
	}
	// 10*4 + 40*20 + 100*5 (5m) + 200*8 (1h = 2×prompt) = 40 + 800 + 500 + 1600 = 2940.
	if got := gateway.CostMicros(want, p); got != 2940 {
		t.Fatalf("cost %d, want 2940", got)
	}
	// Without the split every write is at the 5-minute rate: 40 + 800 + 1500 = 2340.
	if got := gateway.CostMicros(gateway.Usage{InputTokens: 10, OutputTokens: 40, CacheWriteTokens: 300}, p); got != 2340 {
		t.Fatalf("unsplit cost %d, want 2340", got)
	}
	// A split without a total still counts every write.
	splitOnly := `{"usage":{"input_tokens":1,"output_tokens":1,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":50}}}`
	if got := meter(t, gateway.WireAnthropicMessages, false, splitOnly, 64); got.CacheWriteTokens != 50 || got.CacheWrite1hTokens != 50 {
		t.Fatalf("split only: %+v", got)
	}
}
