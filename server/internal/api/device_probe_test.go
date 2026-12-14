package api

import (
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-130 F5: a freshly paired device (never probed, no harnesses) is probed when it connects;
// a reconnect shortly after a probe is not.
func TestDeviceProbeDue(t *testing.T) {
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	probed := []protocol.HarnessProbeInfo{{Harness: protocol.HarnessClaudeCode, Installed: true}}
	cases := []struct {
		name string
		tgt  protocol.ExecutionTarget
		want bool
	}{
		{"never probed", protocol.ExecutionTarget{Harnesses: []protocol.HarnessProbeInfo{}}, true},
		{"probed but empty result", protocol.ExecutionTarget{LastProbedAt: now.Add(-time.Minute).Format(time.RFC3339Nano)}, true},
		{"recent probe", protocol.ExecutionTarget{LastProbedAt: now.Add(-2 * time.Minute).Format(time.RFC3339Nano), Harnesses: probed}, false},
		{"stale probe", protocol.ExecutionTarget{LastProbedAt: now.Add(-11 * time.Minute).Format(time.RFC3339Nano), Harnesses: probed}, true},
		{"unparsable time", protocol.ExecutionTarget{LastProbedAt: "yesterday", Harnesses: probed}, true},
	}
	for _, tc := range cases {
		if got := deviceProbeDue(tc.tgt, now); got != tc.want {
			t.Errorf("%s: deviceProbeDue = %v, want %v", tc.name, got, tc.want)
		}
	}
}
