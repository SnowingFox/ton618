package node

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// takeover is a device whose server process is replaced by one that knows nothing of its streams.
type takeover struct {
	t      *testing.T
	sw     *switchableNodeServer
	srv    *cuttableServer
	client *DaemonClient
	hub    *NodeHub
	dir    string
}

const takeoverDevice = "device-takeover"

func startTakeover(t *testing.T) *takeover {
	t.Helper()
	k := &takeover{t: t, hub: NewNodeHub("default", nil), dir: t.TempDir()}
	k.sw = &switchableNodeServer{hub: k.hub}
	k.srv = newCuttableServer(t, k.sw)
	cfg := device(takeoverDevice)
	cfg.JournalDir = k.dir
	k.client = startDaemonOn(t, k.srv, cfg)
	k.waitOnline()
	return k
}

func (k *takeover) waitOnline() {
	k.t.Helper()
	waitFor(k.t, "the device", 10*time.Second, func() bool { _, ok := k.hub.GetNode(takeoverDevice); return ok })
}

func (k *takeover) node() *RemoteDaemonNode {
	rt, _ := k.hub.GetNode(takeoverDevice)
	return rt.(*RemoteDaemonNode)
}

// kill replaces the server process as SIGKILL and a new start would; the new one wants adopt.
func (k *takeover) kill(adopt ...string) {
	k.t.Helper()
	k.hub = NewNodeHub("default", nil)
	k.hub.SetAdoptable(func(NodeIdentity, string) []string { return adopt })
	k.sw.set(k.hub)
	k.srv.cut()
	k.waitOnline()
}

func (k *takeover) start(script string) *target.StreamProcess {
	k.t.Helper()
	tgt, _ := k.node().Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	proc, err := tgt.ExecStream(context.Background(), target.ExecRequest{Command: script, Shell: true, Durable: true})
	if err != nil {
		k.t.Fatal(err)
	}
	if proc.Durable == nil {
		k.t.Fatal("the process can't be taken over")
	}
	return proc
}

func (k *takeover) adopt(id string, from uint64) (*target.StreamProcess, []string) {
	k.t.Helper()
	proc, tags, err := k.node().AdoptStream(context.Background(), id, from)
	if err != nil {
		k.t.Fatalf("AdoptStream: %v", err)
	}
	go func() { _, _ = io.Copy(io.Discard, proc.Stderr) }()
	return proc, tags
}

func (k *takeover) journals() int {
	files, _ := filepath.Glob(filepath.Join(k.dir, "*.journal"))
	return len(files)
}

// Two new server processes in a row: each gets the whole output, once and in order.
func TestANewServerTakesARunningProcessOver(t *testing.T) {
	k := startTakeover(t)
	proc := k.start(`i=0; while [ $i -lt 400 ]; do echo line-$i; i=$((i+1)); sleep 0.01; done; exit 3`)
	id := proc.Durable.StreamID
	for round := range 2 {
		out := bufio.NewScanner(proc.Stdout)
		for i := range 30 * (round + 1) {
			if !out.Scan() || out.Text() != fmt.Sprintf("line-%d", i) {
				t.Fatalf("round %d, line %d = %q", round, i, out.Text())
			}
		}
		k.kill(id)
		proc, _ = k.adopt(id, 1)
	}
	out := bufio.NewScanner(proc.Stdout)
	for i := range 400 {
		if !out.Scan() || out.Text() != fmt.Sprintf("line-%d", i) {
			t.Fatalf("line %d = %q", i, out.Text())
		}
	}
	if out.Scan() {
		t.Fatalf("extra output %q", out.Text())
	}
	if err := waitProc(t, proc); err == nil || err.Error() != "exit status 3" {
		t.Fatalf("exit = %v", err)
	}
	if k.journals() != 1 {
		t.Fatal("the journal must stay until the result is saved")
	}
	proc.Durable.Release()
	waitFor(t, "the journal to go", 5*time.Second, func() bool { return k.journals() == 0 && k.client.ActiveWork() == 0 })
}

// Input goes on where it was, and the tags say what the process already got.
func TestInputGoesOnAfterATakeover(t *testing.T) {
	k := startTakeover(t)
	proc := k.start(`echo ready; while read -r l; do echo "got $l"; done; echo bye`)
	id := proc.Durable.StreamID
	readLine(t, proc.Stdout)
	if _, err := proc.Stdin.(target.TaggedWriter).WriteTagged([]byte("one\n"), "answer:1"); err != nil {
		t.Fatal(err)
	}
	if got := readLine(t, proc.Stdout); got != "got one" {
		t.Fatalf("line = %q", got)
	}
	k.kill(id)
	proc, tags := k.adopt(id, 1)
	if !slices.Equal(tags, []string{"answer:1"}) {
		t.Fatalf("tags = %v", tags)
	}
	_, _ = proc.Stdin.Write([]byte("two\n"))
	for _, want := range []string{"ready", "got one", "got two"} {
		if got := readLine(t, proc.Stdout); got != want {
			t.Fatalf("line = %q, want %q", got, want)
		}
	}
	_ = proc.Stdin.Close()
	if got := readLine(t, proc.Stdout); got != "bye" {
		t.Fatalf("line = %q", got)
	}
	if err := waitProc(t, proc); err != nil {
		t.Fatal(err)
	}
}

// The process printed far more than a window and ended while no server was there.
func TestAProcessThatEndedAloneIsTakenOver(t *testing.T) {
	k := startTakeover(t)
	proc := k.start(`echo up; read -r go; head -c 20971520 /dev/zero; echo end >&2; exit 0`)
	id := proc.Durable.StreamID
	readLine(t, proc.Stdout)
	from := proc.Durable.Position() + 1 // a later turn of the same process starts here
	k.hub = NewNodeHub("default", nil)
	k.hub.SetAdoptable(func(NodeIdentity, string) []string { return []string{id} })
	_, _ = proc.Stdin.Write([]byte("go\n"))
	time.Sleep(20 * time.Millisecond)
	k.sw.set(k.hub)
	k.srv.cut()
	k.waitOnline()
	proc, _ = k.adopt(id, from)
	n, err := io.Copy(io.Discard, proc.Stdout)
	if err != nil || n != 20<<20 {
		t.Fatalf("got %d bytes, %v", n, err)
	}
	if err := waitProc(t, proc); err != nil {
		t.Fatal(err)
	}
}

// What the new server does not ask for is stopped, and it can't be had later.
func TestAProcessNobodyTakesOverStops(t *testing.T) {
	k := startTakeover(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	proc := k.start(pidScript(pidFile))
	id := proc.Durable.StreamID
	readLine(t, proc.Stdout)
	gone := processGone(t, pidFile)
	k.kill()
	waitFor(t, "the process to stop", 15*time.Second, gone)
	waitFor(t, "the journal to go", 5*time.Second, func() bool { return k.journals() == 0 })
	if _, _, err := k.node().AdoptStream(context.Background(), id, 1); !errors.Is(err, ErrCannotAdopt) {
		t.Fatalf("AdoptStream = %v", err)
	}
}

// A process whose own server is connected is not given away.
func TestAConnectedProcessIsNotGivenAway(t *testing.T) {
	k := startTakeover(t)
	proc := k.start(`echo up; sleep 60`)
	defer func() { _ = proc.Cancel() }()
	readLine(t, proc.Stdout)
	st := k.hub.keeper.get(takeoverDevice, proc.Durable.StreamID)
	k.hub.keeper.remove(st) // so the same id can be asked for on this connection
	_, _, err := k.node().AdoptStream(context.Background(), st.id, 1)
	k.hub.keeper.add(st)
	if !errors.Is(err, ErrAdoptLater) {
		t.Fatalf("AdoptStream = %v", err)
	}
}

func TestTheJournalHoldsNoSecrets(t *testing.T) {
	k := startTakeover(t)
	tgt, _ := k.node().Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	proc, err := tgt.ExecStream(context.Background(), target.ExecRequest{
		Command: `echo up; read -r x; echo ok; sleep 60`, Shell: true, Durable: true, Env: map[string]string{"KEY": "env-secret"},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = proc.Cancel() }()
	readLine(t, proc.Stdout)
	_, _ = proc.Stdin.Write([]byte("input-secret\n"))
	readLine(t, proc.Stdout)
	raw, err := os.ReadFile(filepath.Join(k.dir, proc.Durable.StreamID+".journal"))
	if err != nil || len(raw) == 0 {
		t.Fatalf("journal = %d bytes, %v", len(raw), err)
	}
	for _, secret := range []string{"env-secret", "input-secret"} {
		if bytes.Contains(raw, []byte(secret)) {
			t.Fatalf("the journal holds %q", secret)
		}
	}
}
