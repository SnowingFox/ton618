package handoff

import (
	"strings"
	"testing"
)

// TON-187: a server started by a pre-rename parent carries TON618_* twins of the handoff
// variables. The child maps TON618_* to unset GALAXIA_* names at startup, so a stale twin (a
// machine listener fd that is not passed this time) must never reach it.
func TestBuildChildEnvDropsPreRenameHandoffTwins(t *testing.T) {
	base := []string{
		"PATH=/usr/bin",
		"TON618_INHERITED_LISTENER_FD=3",
		"TON618_INHERITED_MACHINE_LISTENER_FD=5",
		"TON618_INHERITED_MACHINE_ADDR=127.0.0.1:9",
		"TON618_READY_FD=4",
		"TON618_API_URL=http://keep",
	}
	got := map[string]string{}
	for _, kv := range buildChildEnv(base, nil, false) {
		k, v, _ := strings.Cut(kv, "=")
		got[k] = v
	}
	for _, k := range []string{"TON618_INHERITED_LISTENER_FD", "TON618_INHERITED_MACHINE_LISTENER_FD", "TON618_INHERITED_MACHINE_ADDR", "TON618_READY_FD", EnvInheritedMachineListenerFD, EnvInheritedMachineAddr} {
		if _, ok := got[k]; ok {
			t.Fatalf("%s must not reach the child: %v", k, got)
		}
	}
	if got[EnvInheritedListenerFD] != "3" || got[EnvReadyFD] != "4" || got["TON618_API_URL"] != "http://keep" || got["PATH"] != "/usr/bin" {
		t.Fatalf("child env: %v", got)
	}
}
