package harness

import (
	"context"
	"errors"
	"fmt"
	"log"
)

// agentCallError is a request to an agent program that failed. Its text may repeat what the agent said,
// which can hold a person's words, so only the other fields may go to the server log.
type agentCallError struct {
	method string
	kind   string // our own word for the reason
	err    error
}

func (e *agentCallError) Error() string { return e.err.Error() }
func (e *agentCallError) Unwrap() error { return e.err }

// callFailed names the request and the kind of reason of err.
func (c *jsonRPCConn) callFailed(method string, err error) error {
	var refused *rpcError
	kind := "not sent"
	switch {
	case errors.As(err, &refused):
		kind = fmt.Sprintf("refused, code %d, %d bytes of text", refused.Code, len(refused.Message)+len(refused.Data))
	case errors.Is(err, errLineTooLong):
		kind = errLineTooLong.Error()
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, ErrInputUnknown):
		kind = "timeout"
	case errors.Is(err, context.Canceled):
		kind = "cancelled"
	case !c.Alive():
		kind = fmt.Sprintf("closed, %d bytes of stderr", len(c.Stderr()))
	}
	return &agentCallError{method: method, kind: kind, err: err}
}

// logFallback says that a turn runs in an agent's simple one-shot mode, and why. A turn there takes no
// messages while it works (TON-381).
func logFallback(req TurnRequest, mode string, why error) {
	logStepFailed(req, mode, why)
}

// logStepFailed names the step that failed, the kind of reason, and what the turn does instead.
func logStepFailed(req TurnRequest, instead string, why error) {
	reason := "did not start"
	var failed *agentCallError
	if errors.As(why, &failed) {
		reason = failed.method + ": " + failed.kind
	}
	log.Printf("thread %s turn %s: fallback to %s: %s", req.ThreadID, req.TurnID, instead, reason)
}
