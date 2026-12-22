package harness

import (
	"context"
	"errors"
	"time"
)

// errInputBlocked: a message did not reach the agent because the agent is not reading its input.
var errInputBlocked = errors.New("the agent is not reading its input")

// interruptInputWait is how long Stop waits for the agent to take its interrupt before it stops
// the process.
const interruptInputWait = 2 * time.Second

// sendInterrupt asks Claude Code to stop its main agent. It fails with errInputBlocked when Claude
// does not read its input.
func (t *claudeActiveTurn) sendInterrupt(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(context.WithValue(ctx, inputWaitKey{}, interruptInputWait), 10*time.Second)
	defer cancel()
	_, err := t.sendControlRequest(ctx, map[string]any{"subtype": "interrupt"})
	return err
}

// inputWaitKey carries a shorter limit for the write alone than ctx has for the whole request.
type inputWaitKey struct{}

// writeWithin runs write, which may block while the agent does not read, for as long as ctx
// allows. A write that is given up ends with the process.
func writeWithin(ctx context.Context, write func() error) error {
	done := make(chan error, 1)
	go func() { done <- write() }()
	var limit <-chan time.Time
	if d, ok := ctx.Value(inputWaitKey{}).(time.Duration); ok {
		timer := time.NewTimer(d)
		defer timer.Stop()
		limit = timer.C
	}
	select {
	case err := <-done:
		return err
	case <-limit:
		return errInputBlocked
	case <-ctx.Done():
		return ctx.Err()
	}
}
