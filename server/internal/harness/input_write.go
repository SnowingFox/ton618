package harness

import (
	"context"
	"errors"
	"sync/atomic"
	"time"
)

// ErrInputUnknown: the message was at least partly on its way when its sender stopped waiting.
// It may still arrive, so it must not be sent again by itself.
var ErrInputUnknown = errors.New("the agent did not confirm this message, so it is unknown whether it arrived; check before you send it again")

// ErrInputRefused: the agent, or the mode it runs in, said no to a message while its turn goes on.
// It took nothing, so the message can wait for the next turn.
var ErrInputRefused = errors.New("the running agent does not take this message")

// errInputBlocked: a message did not reach the agent because the agent is not reading its input.
var errInputBlocked = errors.New("the agent is not reading its input")

// errInputDropped ends a queued write whose sender gave up. Nobody sees it.
var errInputDropped = errors.New("not sent: its sender gave up")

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

// inputWrite is one message waiting for its turn to be written. Until it begins, its sender can
// take it back, unless it mustGo; from then on it can't be recalled. A nil one always begins.
type inputWrite struct {
	state  atomic.Int32
	mustGo bool
}

const (
	inputQueued int32 = iota
	inputBegun
	inputTakenBack
)

func (w *inputWrite) begin() bool {
	return w == nil || w.state.CompareAndSwap(inputQueued, inputBegun)
}

func (w *inputWrite) takeBack() bool {
	return !w.mustGo && w.state.CompareAndSwap(inputQueued, inputTakenBack)
}

// writeWithin runs write, which may block while the agent does not read, for as long as ctx
// allows. write calls begin right before its first byte. When ctx ends before that, the message is
// never sent and the error is ctx's own; after that the error is ErrInputUnknown.
func writeWithin(ctx context.Context, write func(w *inputWrite) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return awaitWrite(ctx, &inputWrite{}, write)
}

// writeAnyway is writeWithin for a message that has to go out even if its sender gives up. The
// sender still waits only as long as ctx allows; then the error is ErrInputUnknown.
func writeAnyway(ctx context.Context, write func(w *inputWrite) error) error {
	return awaitWrite(ctx, &inputWrite{mustGo: true}, write)
}

func awaitWrite(ctx context.Context, w *inputWrite, write func(w *inputWrite) error) error {
	done := make(chan error, 1)
	go func() { done <- write(w) }()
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
		w.takeBack()
		return errInputBlocked
	case <-ctx.Done():
		if w.takeBack() {
			return ctx.Err()
		}
		select {
		case err := <-done:
			return err
		default:
			return ErrInputUnknown
		}
	}
}
