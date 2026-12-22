package node

import (
	"bytes"
	"context"
	"crypto/sha256"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Buffers full in either direction (TON-374 review). Two rules: a confirmation means the other
// side has the data, and a cancel always gets through.

func (r *resumeRig) start(t *testing.T, script string) *target.StreamProcess {
	t.Helper()
	rt, _ := r.hub.GetNode(r.nodeID)
	tgt, _ := rt.Target(protocol.ExecutionTarget{Kind: protocol.TargetKindLocal})
	proc, err := tgt.ExecStream(context.Background(), target.ExecRequest{Command: script, Shell: true})
	if err != nil {
		t.Fatal(err)
	}
	return proc
}

func within(t *testing.T, what string, d time.Duration, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s did not finish within %s", what, d)
	}
}

func readLine(t *testing.T, r io.Reader) string {
	t.Helper()
	var sb strings.Builder
	b := make([]byte, 1)
	for {
		if _, err := r.Read(b); err != nil {
			t.Fatal(err)
		}
		if b[0] == '\n' {
			return sb.String()
		}
		sb.WriteByte(b[0])
	}
}

// H1: the process reads nothing and the input buffer is full. Stop must not wait for it, and it
// releases the blocked write.
func TestStopGetsThroughAFullInputBuffer(t *testing.T) {
	rig := startResumeRig(t, device("device-full-in"))
	pidFile := filepath.Join(t.TempDir(), "pid")
	proc := rig.start(t, pidScript(pidFile))
	readLine(t, proc.Stdout)
	gone := processGone(t, pidFile)
	wrote := make(chan error, 1)
	go func() {
		_, err := proc.Stdin.Write(make([]byte, 3*streamWindowBytes))
		wrote <- err
	}()
	time.Sleep(500 * time.Millisecond) // the window fills and the write blocks
	select {
	case err := <-wrote:
		t.Fatalf("the write was not blocked: %v", err)
	default:
	}
	within(t, "Stop", 3*time.Second, func() { _ = proc.Cancel() })
	within(t, "the blocked write", 3*time.Second, func() {
		if err := <-wrote; err == nil {
			t.Error("the blocked write reports success")
		}
	})
	waitFor(t, "the process to stop", 10*time.Second, gone)
	within(t, "Wait", 10*time.Second, func() { _ = proc.Wait() })
}

// The process floods its output and nobody reads it. Stop still ends it, and its result arrives.
func TestStopGetsThroughAFullOutputBuffer(t *testing.T) {
	rig := startResumeRig(t, device("device-full-out"))
	pidFile := filepath.Join(t.TempDir(), "pid")
	proc := rig.start(t, "echo $$ > "+pidFile+"; echo up; exec cat /dev/zero")
	readLine(t, proc.Stdout)
	gone := processGone(t, pidFile)
	time.Sleep(time.Second) // both windows fill
	within(t, "Stop", 3*time.Second, func() { _ = proc.Cancel() })
	waitFor(t, "the process to stop", 10*time.Second, gone)
	within(t, "Wait", 10*time.Second, func() { _ = proc.Wait() })
}

// M1: the process closed its input. What it did not take is not confirmed, and the writer hears.
func TestInputTheProcessDidNotTakeIsReported(t *testing.T) {
	rig := startResumeRig(t, device("device-no-input"))
	proc := rig.start(t, `exec 0<&-; echo ready; sleep 30`)
	defer func() { _ = proc.Cancel() }()
	readLine(t, proc.Stdout)
	st := rig.hub.keeper.of("device-no-input")[0]
	st.link.mu.Lock()
	before := st.link.confirmed
	st.link.mu.Unlock()
	if _, err := proc.Stdin.Write([]byte("lost\n")); err != nil {
		return // reported right away
	}
	waitFor(t, "a write to fail", 5*time.Second, func() bool {
		_, err := proc.Stdin.Write([]byte("more\n"))
		return err != nil
	})
	st.link.mu.Lock()
	defer st.link.mu.Unlock()
	if st.link.confirmed > before {
		t.Fatalf("confirmed %d messages the process never took", st.link.confirmed-before)
	}
}

// M2: more than the server keeps arrives on both outputs while nobody reads. The process waits,
// and every byte arrives once somebody does.
func TestUnreadOutputIsNeverCut(t *testing.T) {
	for _, redirect := range []string{"", " 1>&2"} {
		rig := startResumeRig(t, device("device-unread"))
		const size = 20 << 20
		proc := rig.start(t, "head -c 20971520 /dev/zero"+redirect)
		time.Sleep(time.Second)
		var out, errOut int64
		read := make(chan struct{}, 2)
		go func() { out, _ = io.Copy(io.Discard, proc.Stdout); read <- struct{}{} }()
		go func() { errOut, _ = io.Copy(io.Discard, proc.Stderr); read <- struct{}{} }()
		within(t, "reading", 30*time.Second, func() { <-read; <-read })
		if out+errOut != size {
			t.Fatalf("got %d bytes of stdout and %d of stderr, want %d in all", out, errOut, size)
		}
		if err := waitProc(t, proc); err != nil {
			t.Fatal(err)
		}
	}
}

// The connection is cut while both directions are full: the echo comes back complete.
func TestDropWithFullBuffersLosesNothing(t *testing.T) {
	rig := startResumeRig(t, device("device-full-drop"))
	proc := rig.start(t, "cat")
	go func() { _, _ = io.Copy(io.Discard, proc.Stderr) }()
	data := make([]byte, 24<<20)
	for i := range data {
		data[i] = byte(i * 31 >> 3)
	}
	go func() { _, _ = proc.Stdin.Write(data); _ = proc.Stdin.Close() }()
	time.Sleep(time.Second)
	rig.drop(t)
	var got bytes.Buffer
	within(t, "the echo", 60*time.Second, func() { _, _ = io.Copy(&got, proc.Stdout) })
	if sha256.Sum256(got.Bytes()) != sha256.Sum256(data) {
		t.Fatalf("echo differs: %d of %d bytes", got.Len(), len(data))
	}
	if err := waitProc(t, proc); err != nil {
		t.Fatal(err)
	}
}

// An older daemon can't be told to wait. Output that has to be cut says so.
func TestCutOutputSaysSo(t *testing.T) {
	p := newAsyncPipe()
	chunk := bytes.Repeat([]byte("x"), 1<<20)
	for range 20 {
		p.push(chunk)
	}
	p.closeWithError(nil)
	all, err := io.ReadAll(p)
	if err != nil || !strings.Contains(string(all[len(all)-200:]), "4194304 bytes") {
		t.Fatalf("no note about the cut in %d bytes: %q", len(all), all[len(all)-120:])
	}
}
