package harness

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// AgentProcesses notes every process a turn starts to run its agent, so that a server that stops can write
// down whether the agent has ended (TON-374). Nobody looks for processes afterwards. Helpers around the agent
// (its usage, a compaction, a title) are not noted: they say nothing about the agent.
type AgentProcesses struct {
	mu    sync.Mutex
	exits []chan bool // one per start, also one that is still going on or failed
}

// Ended reports whether the agent was started and has exited by itself, as seen by whoever started it. It
// waits up to limit. A start whose result is not known and a process that was killed make the answer no.
func (a *AgentProcesses) Ended(limit time.Duration) bool {
	a.mu.Lock()
	exits := slices.Clone(a.exits)
	a.mu.Unlock()
	late := time.After(limit)
	for _, exit := range exits {
		select {
		case ok := <-exit:
			if !ok {
				return false
			}
		case <-late:
			return false
		}
	}
	return len(exits) > 0
}

// Started notes a start of the agent that begins now. The caller reports once how the process ended.
func (a *AgentProcesses) Started() (ended func(exited bool)) {
	exit := make(chan bool, 1)
	a.mu.Lock()
	a.exits = append(a.exits, exit)
	a.mu.Unlock()
	return func(exited bool) { exit <- exited }
}

// ErrMayHaveBegun: the agent may have its prompt, and nobody can say. Such a turn is never started again by itself.
var ErrMayHaveBegun = errors.New("it is unknown whether the agent has begun")

// startAgentWithPrompt is startAgent for a command that has the prompt in it: when the answer to the start is lost,
// the agent may be at work. The other agents get their prompt after they have started.
func (r TurnRequest) startAgentWithPrompt(ctx context.Context, on target.ExecutionTarget, req target.ExecRequest) (*target.StreamProcess, error) {
	proc, err := r.startAgent(ctx, on, req)
	if errors.Is(err, target.ErrConnectionLost) && !errors.Is(err, target.ErrNeverSent) {
		err = fmt.Errorf("%w: %w", ErrMayHaveBegun, err)
	}
	return proc, err
}

// startDetachedAgent is startAgent for an agent that is told about a cancel before its process stops, so the process
// doesn't end with ctx. The start itself does: it may wait for a computer that is away.
func (r TurnRequest) startDetachedAgent(ctx context.Context, on target.ExecutionTarget, req target.ExecRequest) (*target.StreamProcess, error) {
	procCtx, stop := context.WithCancel(context.WithoutCancel(ctx))
	detach := context.AfterFunc(ctx, stop)
	proc, err := r.startAgent(procCtx, on, req)
	if !detach() && err == nil {
		_ = proc.Cancel()
		return nil, ctx.Err()
	}
	return proc, err
}

// mayUseFallback reports whether another way to run the agent may be tried after err. Not when the agent may have
// begun, and not when the connection was lost: whoever started the turn waits for the computer then.
func mayUseFallback(err error) bool {
	return !errors.Is(err, ErrMayHaveBegun) && !errors.Is(err, target.ErrConnectionLost)
}

// startAgent starts a process that runs the turn's agent.
func (r TurnRequest) startAgent(ctx context.Context, on target.ExecutionTarget, req target.ExecRequest) (*target.StreamProcess, error) {
	if r.Agents == nil {
		return on.ExecStream(ctx, req)
	}
	ended := r.Agents.Started()
	proc, err := on.ExecStream(ctx, req)
	go func() { ended(err == nil && proc.Exited != nil && proc.Exited()) }()
	return proc, err
}
