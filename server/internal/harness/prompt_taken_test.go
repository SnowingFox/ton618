package harness

import (
	"errors"
	"fmt"
	"testing"
)

// Answers of the real OpenCode 2.5, tried offline: what it kept of a prompt decides whether the next turn sends it again.
func TestARefusedPromptIsInTheSession(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		kept bool
	}{
		"the model refuses it":       {&rpcError{Code: -32603, Message: "Internal error: the model refuses this"}, true},
		"the key is refused":         {&rpcError{Code: -32000, Message: "Authentication required: provider authentication required"}, true},
		"OpenCode has no session":    {&rpcError{Code: -32602, Message: "Invalid params: session not found"}, false},
		"the connection broke":       {errors.New("jsonrpc connection closed during session/prompt"), false},
		"nobody knows what happened": {ErrInputUnknown, false},
	} {
		if got := modelRefused(fmt.Errorf("prompt: %w", tc.err)); got != tc.kept {
			t.Errorf("%s: kept %v, want %v", name, got, tc.kept)
		}
	}
}
