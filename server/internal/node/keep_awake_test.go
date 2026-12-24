package node

import (
	"testing"
	"time"
)

// The daemon wants its Mac awake only while the switch is on and an agent runs, also across a lost connection.
func TestDaemonWantsAwakeOnlyWithTheSwitchAndAnAgent(t *testing.T) {
	// Without the capability nothing is really held here; the rule is the same.
	rig := startResumeRig(t, DaemonConfig{NodeID: "mac", StreamGrace: time.Minute, Capabilities: []string{"local"}})
	send := func(on bool) {
		t.Helper()
		rt, ok := rig.hub.GetNode("mac")
		if !ok {
			t.Fatal("device is offline")
		}
		if err := rt.(*RemoteDaemonNode).SetKeepAwake(on); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the switch to arrive", 5*time.Second, func() bool { return rig.client.keepAwake.Load() == on })
	}
	send(true)
	if rig.client.wantsAwake() {
		t.Fatal("awake with no agent")
	}
	proc, lines := rig.stream(t, "echo up; read x; echo done")
	if got := <-lines; got != "up" {
		t.Fatalf("got %q", got)
	}
	if !rig.client.wantsAwake() {
		t.Fatal("not awake while an agent runs")
	}
	rig.drop(t)
	if !rig.client.wantsAwake() {
		t.Fatal("a lost connection let the Mac sleep under a running agent")
	}
	send(false)
	if rig.client.wantsAwake() {
		t.Fatal("awake after the switch was turned off")
	}
	send(true)
	if _, err := proc.Stdin.Write([]byte("go\n")); err != nil {
		t.Fatal(err)
	}
	if err := proc.Wait(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the last agent to be gone", 5*time.Second, func() bool { return !rig.client.wantsAwake() })
}
