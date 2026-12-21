package harness

import (
	"strings"
	"testing"
)

// Frames captured from Claude Code 2.1.353 running `/compact` in stream-json mode.
const compactSuccessStream = `{"type":"system","subtype":"hook_started","hook_name":"SessionStart:resume"}
{"type":"control_response","response":{"subtype":"success","request_id":"init-1","response":{}}}
{"type":"command_lifecycle","command_uuid":"a2","state":"started"}
{"type":"system","subtype":"status","status":"compacting"}
{"type":"system","subtype":"status","status":null,"compact_result":"success"}
{"type":"system","subtype":"init","model":"claude-opus-5-5"}
{"type":"system","subtype":"compact_boundary","compact_metadata":{"trigger":"manual","pre_tokens":26598,"post_tokens":6656}}
{"type":"user","message":{"role":"user","content":"summary"},"isSynthetic":true}
{"type":"result","subtype":"success","is_error":false,"num_turns":0,"result":"","local_command":"compact"}
{"type":"command_lifecycle","command_uuid":"a2","state":"completed"}
`

const compactFailedStream = `{"type":"system","subtype":"status","status":"compacting"}
{"type":"system","subtype":"status","status":null,"compact_result":"failed","compact_error":"Error during compaction: API Error: 529 overloaded"}
{"type":"result","subtype":"success","is_error":false,"num_turns":0,"result":"Error during compaction: API Error: 529 overloaded","local_command":"compact"}
`

func TestReadClaudeCompactionSuccess(t *testing.T) {
	res, err := readClaudeCompaction(strings.NewReader(compactSuccessStream))
	if err != nil || res == nil {
		t.Fatalf("res=%v err=%v", res, err)
	}
	if res.PreTokens != 26598 || res.PostTokens != 6656 {
		t.Fatalf("token counts = %+v", res)
	}
}

func TestReadClaudeCompactionFailure(t *testing.T) {
	res, err := readClaudeCompaction(strings.NewReader(compactFailedStream))
	if err == nil || res != nil || !strings.Contains(err.Error(), "529 overloaded") {
		t.Fatalf("res=%v err=%v, want the compaction error", res, err)
	}
}

func TestReadClaudeCompactionStreamEndsEarly(t *testing.T) {
	res, err := readClaudeCompaction(strings.NewReader(`{"type":"system","subtype":"status","status":"compacting"}` + "\n"))
	if err != nil || res != nil {
		t.Fatalf("res=%v err=%v, want nil, nil", res, err)
	}
}

func TestShouldPreTurnCompact(t *testing.T) {
	cases := []struct {
		used, max int64
		pct       float64
		want      bool
	}{
		{1_800_000, 1_000_000, 100, true},
		{900_000, 1_000_000, 0, true},
		{899_000, 1_000_000, 0, false},
		{815_789, 1_000_000, 82, false},
		{500_000, 0, 0, false},
		{0, 1_000_000, 0, false},
	}
	for _, c := range cases {
		if got := ShouldPreTurnCompact(c.used, c.max, c.pct); got != c.want {
			t.Errorf("ShouldPreTurnCompact(%d, %d, %v) = %v, want %v", c.used, c.max, c.pct, got, c.want)
		}
	}
}
