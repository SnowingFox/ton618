package turn

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestIsMachineFailureOutcome(t *testing.T) {
	for _, tc := range []struct {
		code, msg string
		nodeGone  bool
		want      bool
	}{
		{"stream_read_error", "remote daemon disconnected", false, true},
		{"wait_error", "remote daemon disconnected", false, true},
		{"process_exited_unexpectedly", "node machine-m1 disconnected", false, true},
		{"machine_disconnected", "x", false, true},
		{"machine_unavailable", "x", false, true},
		{"machine_error", "x", false, true},
		{"process_exited_unexpectedly", "claude exited before emitting a turn result", true, true},
		{"process_exited_unexpectedly", "claude exited before emitting a turn result", false, false},
		{"machine_capacity", "no room", true, false},
		{"machine_crash_loop", "keeps crashing", true, false},
		{"out_of_credits", "Workspace credit balance exhausted", true, false},
		{"llm_error", "API Error: 401 unauthorized", true, false},
		{"context_length_exceeded", "prompt is too long", true, false},
		{"error_max_turns", "Reached maximum turn limit", true, false},
		{"turn_failed", "No conversation found with session ID abc", true, false},
		{harness.BypassPermissionsErrorCode, "bypassPermissions mode is disabled", true, false},
		{"stream_read_error", "", true, false},
	} {
		if got := isMachineFailureOutcome(tc.code, tc.msg, tc.nodeGone); got != tc.want {
			t.Errorf("isMachineFailureOutcome(%q, %q, nodeGone=%v) = %v, want %v", tc.code, tc.msg, tc.nodeGone, got, tc.want)
		}
	}
	// The remote node's error classifies as machine_disconnected on a cloud machine.
	res := classifyTurnFailure(turnFailureInput{IsCloudMachine: true, Code: "stream_read_error", Message: "remote daemon disconnected"})
	if res.Code != "machine_disconnected" {
		t.Fatalf("classifyTurnFailure: %+v", res)
	}
}

func TestMachineGateErrorCode(t *testing.T) {
	for err, want := range map[error]string{
		machines.ErrOutOfCredits: "out_of_credits",
		machines.ErrCapacity:     "machine_capacity",
		machines.ErrCrashLoop:    ErrorCodeMachineCrashLoop,
		machines.ErrDeleted:      "machine_unavailable",
	} {
		if got := machineGateErrorCode(err); got != want {
			t.Errorf("machineGateErrorCode(%v) = %q, want %q", err, got, want)
		}
	}
}

func TestContinuationRequest(t *testing.T) {
	req := harness.TurnRequest{
		TurnID: "t1", Prompt: "build it", SystemInstructions: "Project rules.", ProviderSessionID: "old",
		ResumeSessionAt: "msg-3", ForkSession: true, Attachments: []protocol.TurnAttachment{{ID: "a"}},
	}
	out := continuationRequest(req, "sess-2")
	if out.Prompt != MachineContinuePrompt || out.TurnID != "t1" || out.ProviderSessionID != "sess-2" ||
		out.ResumeSessionAt != "" || out.ForkSession || len(out.Attachments) != 0 {
		t.Fatalf("continuation: %+v", out)
	}
	if !strings.HasPrefix(out.SystemInstructions, "Project rules.\n\n## Sandbox restarted") {
		t.Fatalf("instructions: %q", out.SystemInstructions)
	}
	if req.Prompt != "build it" || len(req.Attachments) != 1 {
		t.Fatal("the original request must not change")
	}
}
