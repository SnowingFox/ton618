// Package machineexec resolves a managed machine to an execution target on its daemon node
// (`machine-<id>`), so control-plane services (environments, checkpoints, prebuilds) can run
// commands inside the machine without knowing how it is hosted.
package machineexec

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/textcut"
)

// Workspace is the machine's persistent workspace (the docker volume / CF disk).
const Workspace = "/workspace"

// MachineExec returns an execution target inside a running machine (cwd /workspace).
type MachineExec interface {
	Target(ctx context.Context, m machines.Machine) (target.ExecutionTarget, error)
}

// identityLookup is the optional NodeHub side used to fence stale generations.
type identityLookup interface {
	Identity(nodeID string) (node.NodeIdentity, bool)
}

// NodeExec implements MachineExec over the node hub: the machine's daemon registers as node
// machine-<id> and a `local` target on it runs commands inside the machine.
type NodeExec struct {
	nodes node.NodeLookup
}

// New returns a MachineExec backed by nodes (a *node.NodeHub in the server).
func New(nodes node.NodeLookup) *NodeExec { return &NodeExec{nodes: nodes} }

// Target resolves m's daemon node. It fails with node.ErrNodeUnavailable when the machine's
// daemon is not connected and with machines.ErrStaleGeneration when the connected daemon
// belongs to another instance generation.
func (e *NodeExec) Target(_ context.Context, m machines.Machine) (target.ExecutionTarget, error) {
	if strings.TrimSpace(m.ID) == "" {
		return nil, fmt.Errorf("machine id is required")
	}
	nodeID := strings.TrimSpace(m.NodeID)
	if nodeID == "" {
		nodeID = machines.NodeIDFor(m.ID)
	}
	rt, err := node.ResolveNode(e.nodes, nodeID)
	if err != nil {
		return nil, err
	}
	if il, ok := e.nodes.(identityLookup); ok && m.Generation > 0 {
		if id, found := il.Identity(nodeID); found && id.Generation > 0 && id.Generation != m.Generation {
			return nil, fmt.Errorf("%w: node %s runs generation %d, machine is at %d", machines.ErrStaleGeneration, nodeID, id.Generation, m.Generation)
		}
	}
	return rt.Target(protocol.ExecutionTarget{
		ID:         "machine-exec-" + m.ID,
		NodeID:     nodeID,
		Kind:       protocol.TargetKindLocal,
		DefaultCwd: Workspace,
		MachineID:  m.ID,
	})
}

// Func adapts a function to MachineExec (tests, docker-exec harnesses).
type Func func(ctx context.Context, m machines.Machine) (target.ExecutionTarget, error)

// Target implements MachineExec.
func (f Func) Target(ctx context.Context, m machines.Machine) (target.ExecutionTarget, error) {
	return f(ctx, m)
}

// Result is the outcome of Run.
type Result struct {
	ExitCode int    // -1 when unknown (start failure, cancelled)
	Stderr   string // last StderrTail bytes of stderr
	TimedOut bool
}

// StderrTail is how much stderr Run keeps for error messages.
const StderrTail = 16 << 10

var exitCodeRe = regexp.MustCompile(`exit(?:ed with)? (?:status|code) (-?\d+)`)

// ExitCode extracts a process exit code from a StreamProcess.Wait error (0 for nil, -1 when
// the error carries none). Local/docker targets return *exec.ExitError; daemon nodes return
// "exit status N" / "remote command exited with code N".
func ExitCode(err error) int {
	if err == nil {
		return 0
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	if m := exitCodeRe.FindStringSubmatch(err.Error()); len(m) == 2 {
		if n, convErr := strconv.Atoi(m[1]); convErr == nil {
			return n
		}
	}
	return -1
}

// Run executes req through ExecStream (never ExecOnce: daemon RPCs time out after 30 s) and
// calls onLine for every stdout/stderr line (stream "stdout"|"stderr"). timeout bounds the
// whole command; 0 means ctx only. A non-zero exit is not an error: check Result.ExitCode.
func Run(ctx context.Context, tgt target.ExecutionTarget, req target.ExecRequest, timeout time.Duration, onLine func(stream, line string)) (Result, error) {
	var stdin io.Reader
	if len(req.Stdin) > 0 {
		stdin = bytes.NewReader(req.Stdin)
	}
	return Stream(ctx, tgt, req, StreamIO{
		Stdin:   stdin,
		Timeout: timeout,
		Stdout:  func(r io.Reader) error { return scanLines(r, "stdout", nil, onLine) },
		OnLine:  onLine,
	})
}

// StreamIO configures Stream.
type StreamIO struct {
	// Stdin is copied to the process (then closed); nil closes stdin immediately.
	Stdin io.Reader
	// Timeout bounds the whole command (0 = ctx only).
	Timeout time.Duration
	// Stdout consumes the raw stdout stream (nil discards it). An error cancels the process.
	Stdout func(io.Reader) error
	// OnLine receives stderr lines.
	OnLine func(stream, line string)
}

// Stream runs req through ExecStream with a streamed stdin and a raw stdout consumer. The
// returned error is the first of: start failure, ctx cancellation, stdin copy failure, or
// the stdout consumer's error; a non-zero exit is reported in Result.ExitCode only.
func Stream(ctx context.Context, tgt target.ExecutionTarget, req target.ExecRequest, sio StreamIO) (Result, error) {
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if sio.Timeout > 0 {
		var tcancel context.CancelFunc
		runCtx, tcancel = context.WithTimeout(runCtx, sio.Timeout)
		defer tcancel()
	}
	req.Timeout = 0
	req.Stdin = nil
	proc, err := tgt.ExecStream(runCtx, req)
	if err != nil {
		return Result{ExitCode: -1}, err
	}

	var (
		errMu    sync.Mutex
		firstErr error
	)
	setErr := func(e error) {
		if e == nil {
			return
		}
		errMu.Lock()
		if firstErr == nil {
			firstErr = e
		}
		errMu.Unlock()
		cancel()
		_ = proc.Cancel()
	}

	var wg sync.WaitGroup
	// A stdin write failure usually means the process exited early; its exit code and stderr
	// say why, so the write error is only reported when the process itself succeeded.
	var stdinErr error
	if proc.Stdin != nil {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if sio.Stdin != nil {
				if _, err := io.Copy(proc.Stdin, sio.Stdin); err != nil {
					stdinErr = fmt.Errorf("write stdin: %w", err)
				}
			}
			_ = proc.Stdin.Close()
		}()
	}
	tail := &tailBuffer{max: StderrTail}
	wg.Add(2)
	go func() {
		defer wg.Done()
		if proc.Stdout == nil {
			return
		}
		if sio.Stdout != nil {
			if err := sio.Stdout(proc.Stdout); err != nil {
				setErr(err)
			}
		}
		_, _ = io.Copy(io.Discard, proc.Stdout)
	}()
	go func() {
		defer wg.Done()
		_ = scanLines(proc.Stderr, "stderr", tail, sio.OnLine)
	}()

	waitDone := make(chan struct{})
	go func() {
		wg.Wait()
		close(waitDone)
	}()
	select {
	case <-waitDone:
	case <-runCtx.Done():
		_ = proc.Cancel()
		<-waitDone
	}
	waitErr := proc.Wait()
	res := Result{ExitCode: ExitCode(waitErr), Stderr: tail.String()}
	errMu.Lock()
	consumerErr := firstErr
	errMu.Unlock()
	switch {
	case ctx.Err() != nil:
		res.ExitCode = -1
		return res, ctx.Err()
	case consumerErr != nil:
		return res, consumerErr
	case runCtx.Err() != nil:
		res.TimedOut = true
		res.ExitCode = -1
	case res.ExitCode == 0 && stdinErr != nil:
		return res, stdinErr
	}
	return res, nil
}

func scanLines(r io.Reader, stream string, tail *tailBuffer, onLine func(stream, line string)) error {
	if r == nil {
		return nil
	}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for sc.Scan() {
		line := sc.Text()
		if tail != nil {
			tail.WriteLine(line)
		}
		if onLine != nil {
			onLine(stream, line)
		}
	}
	_, _ = io.Copy(io.Discard, r)
	return nil
}

type tailBuffer struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *tailBuffer) WriteLine(s string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, s...)
	t.b = append(t.b, '\n')
	if len(t.b) > t.max {
		t.b = append([]byte(nil), textcut.End(t.b, t.max)...)
	}
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return strings.TrimSpace(string(t.b))
}
