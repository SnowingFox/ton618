//go:build unix

package node

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Only the end that the device's daemon has seen counts, and only when the process exited by itself.
func TestExitedNeedsTheDevicesOwnWord(t *testing.T) {
	exited := func(proc *target.StreamProcess) bool {
		t.Helper()
		if proc.Exited == nil {
			t.Fatal("nobody can say how it ended")
		}
		answer := make(chan bool, 1)
		go func() { answer <- proc.Exited() }()
		select {
		case ok := <-answer:
			return ok
		case <-time.After(15 * time.Second):
			t.Fatal("no answer")
			return false
		}
	}
	for name, tc := range map[string]struct {
		script string
		cancel bool
		want   bool
	}{
		"it ends":                        {`echo up`, false, true},
		"it fails":                       {`echo up; exit 3`, false, true},
		"it ends when asked to stop":     {`trap 'exit 143' TERM; echo up; while :; do sleep 0.05; done`, true, true},
		"a signal ends it":               {`echo up; kill -9 $$`, false, false},
		"it has to be killed when asked": {`echo up; exec sleep 60`, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			rig := startResumeRig(t, device("dev-exit"))
			proc, lines := rig.stream(t, tc.script)
			nextLine(t, lines)
			if tc.cancel {
				_ = proc.Cancel()
			}
			if got := exited(proc); got != tc.want {
				t.Errorf("exited = %v, want %v", got, tc.want)
			}
		})
	}
	t.Run("the server gave it up", func(t *testing.T) {
		t.Parallel()
		rig := startResumeRig(t, device("dev-given-up"))
		proc, lines := rig.stream(t, `echo up; sleep 60`)
		nextLine(t, lines)
		rig.hub.Shutdown()
		if exited(proc) {
			t.Error("the connection ended, not the process")
		}
	})
	t.Run("stopped while the device is away", func(t *testing.T) {
		t.Parallel()
		rig := startResumeRig(t, device("dev-away"))
		proc, lines := rig.stream(t, `echo up; sleep 60`)
		nextLine(t, lines)
		st := rig.hub.keeper.of("dev-away")[0]
		st.hold(time.Minute)
		_ = proc.Cancel()
		if exited(proc) {
			t.Error("nobody saw the process end")
		}
	})
	t.Run("an end nobody can read", func(t *testing.T) {
		t.Parallel()
		rig := startResumeRig(t, device("dev-unreadable"))
		proc, lines := rig.stream(t, `echo up; sleep 60`)
		nextLine(t, lines)
		st := rig.hub.keeper.of("dev-unreadable")[0]
		rt, _ := rig.hub.GetNode("dev-unreadable")
		waitFor(t, "the output to be confirmed", 5*time.Second, func() bool { return st.link.position() > 0 })
		rt.(*RemoteDaemonNode).handleStreamFrame(Frame{ID: st.id, Type: FrameExecStreamExit, Seq: st.link.position() + 1, Payload: json.RawMessage(`"?"`)})
		if exited(proc) {
			t.Error("a message that can't be read is no proof")
		}
	})
	t.Run("a container", func(t *testing.T) {
		t.Parallel()
		rig := startResumeRig(t, device("dev-docker"))
		rt, _ := rig.hub.GetNode("dev-docker")
		tgt, err := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindDocker, Docker: &protocol.DockerTargetConfig{ContainerName: "x"}})
		if err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if proc, err := tgt.ExecStream(ctx, target.ExecRequest{Command: "true", Shell: true}); err == nil && proc.Exited != nil {
			t.Error("the end of docker exec says nothing about the process in the container")
		}
	})
}

// Only a clear message counts, in the words daemons use.
func TestReadExitTakesOnlyAClearEnd(t *testing.T) {
	for payload, want := range map[string]bool{
		`{"exitCode":0}`: true, `{"exitCode":1,"error":"exit status 3"}`: true,
		`{"exitCode":1,"error":"signal: killed"}`: false, `{"exitCode":-1,"error":"exit status unknown"}`: false, `{"exitCode":-1}`: false,
		`{"exitCode":null}`: false, `{}`: false, `null`: false, `"?"`: false, ``: false,
	} {
		if exited, err := readExit(json.RawMessage(payload)); exited != want || (err == nil) != (payload == `{"exitCode":0}`) {
			t.Errorf("%s: exited = %v, %v", payload, exited, err)
		}
	}
}
