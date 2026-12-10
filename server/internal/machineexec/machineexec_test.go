package machineexec_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machineexec"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

func TestExitCode(t *testing.T) {
	err := exec.Command("sh", "-c", "exit 3").Run()
	cases := map[error]int{
		nil:                         0,
		err:                         3,
		errors.New("exit status 7"): 7,
		errors.New("remote command exited with code 42"): 42,
		errors.New("remote daemon disconnected"):         -1,
	}
	for in, want := range cases {
		if got := machineexec.ExitCode(in); got != want {
			t.Fatalf("ExitCode(%v) = %d want %d", in, got, want)
		}
	}
}

func local() target.ExecutionTarget { return target.NewLocalTarget("", "", nil) }

func TestStreamStdinStdoutAndExit(t *testing.T) {
	ctx := context.Background()
	var out bytes.Buffer
	var stderr []string
	res, err := machineexec.Stream(ctx, local(), target.ExecRequest{Command: "sh", Args: []string{"-c", "wc -c; echo oops >&2; exit 4"}},
		machineexec.StreamIO{
			Stdin:  strings.NewReader(strings.Repeat("x", 200000)),
			Stdout: func(r io.Reader) error { _, err := io.Copy(&out, r); return err },
			OnLine: func(_, l string) { stderr = append(stderr, l) },
		})
	if err != nil || res.ExitCode != 4 || strings.TrimSpace(out.String()) != "200000" || res.Stderr != "oops" || len(stderr) != 1 {
		t.Fatalf("res=%+v err=%v out=%q stderr=%v", res, err, out.String(), stderr)
	}

	// A failing stdout consumer cancels the process and is returned.
	boom := errors.New("bad stream")
	_, err = machineexec.Stream(ctx, local(), target.ExecRequest{Command: "sh", Args: []string{"-c", "yes"}},
		machineexec.StreamIO{Stdout: func(r io.Reader) error {
			_, _ = io.CopyN(io.Discard, r, 1024)
			return boom
		}})
	if !errors.Is(err, boom) {
		t.Fatalf("consumer error: %v", err)
	}

	// Timeouts are reported, not returned as errors.
	start := time.Now()
	res, err = machineexec.Stream(ctx, local(), target.ExecRequest{Command: "sleep", Args: []string{"30"}}, machineexec.StreamIO{Timeout: 200 * time.Millisecond})
	if err != nil || !res.TimedOut || res.ExitCode != -1 || time.Since(start) > 10*time.Second {
		t.Fatalf("timeout: %+v %v", res, err)
	}

	// Caller cancellation is an error.
	cctx, cancel := context.WithCancel(ctx)
	go func() { time.Sleep(100 * time.Millisecond); cancel() }()
	if _, err := machineexec.Stream(cctx, local(), target.ExecRequest{Command: "sleep", Args: []string{"30"}}, machineexec.StreamIO{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}

	// Run collects lines.
	var lines []string
	res, err = machineexec.Run(ctx, local(), target.ExecRequest{Command: "sh", Args: []string{"-c", "echo a; echo b"}}, time.Minute, func(s, l string) { lines = append(lines, s+":"+l) })
	if err != nil || res.ExitCode != 0 || strings.Join(lines, ",") != "stdout:a,stdout:b" {
		t.Fatalf("run: %+v %v %v", res, err, lines)
	}
}

type stubRuntime struct {
	node.NodeRuntime
	info protocol.NodeInfo
	got  *protocol.ExecutionTarget
}

func (s stubRuntime) Info() protocol.NodeInfo { return s.info }
func (s stubRuntime) Target(cfg protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	*s.got = cfg
	return local(), nil
}

type stubHub struct {
	nodes map[string]node.NodeRuntime
	ids   map[string]node.NodeIdentity
}

func (h stubHub) GetNode(id string) (node.NodeRuntime, bool) { rt, ok := h.nodes[id]; return rt, ok }
func (h stubHub) DefaultNode() (node.NodeRuntime, bool)      { return nil, false }
func (h stubHub) Identity(id string) (node.NodeIdentity, bool) {
	i, ok := h.ids[id]
	return i, ok
}

func TestNodeExecResolvesMachineNode(t *testing.T) {
	var got protocol.ExecutionTarget
	hub := stubHub{
		nodes: map[string]node.NodeRuntime{"machine-m1": stubRuntime{info: protocol.NodeInfo{ID: "machine-m1"}, got: &got}},
		ids:   map[string]node.NodeIdentity{"machine-m1": {NodeID: "machine-m1", Generation: 2}},
	}
	ex := machineexec.New(hub)
	if _, err := ex.Target(context.Background(), machines.Machine{ID: "m1", Generation: 2}); err != nil {
		t.Fatal(err)
	}
	if got.NodeID != "machine-m1" || got.Kind != protocol.TargetKindLocal || got.DefaultCwd != "/workspace" || got.MachineID != "m1" {
		t.Fatalf("target cfg: %+v", got)
	}
	if _, err := ex.Target(context.Background(), machines.Machine{ID: "m1", Generation: 3}); !errors.Is(err, machines.ErrStaleGeneration) {
		t.Fatalf("stale generation: %v", err)
	}
	if _, err := ex.Target(context.Background(), machines.Machine{ID: "m2"}); !errors.Is(err, node.ErrNodeUnavailable) {
		t.Fatalf("offline: %v", err)
	}
}
