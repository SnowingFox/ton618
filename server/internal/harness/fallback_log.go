package harness

import "log"

// logFallback says that a turn runs in an agent's simple one-shot mode, and why. A turn there takes no
// messages while it works (TON-381).
func logFallback(req TurnRequest, mode string, why error) {
	log.Printf("thread %s turn %s: fallback to %s: %v", req.ThreadID, req.TurnID, mode, why)
}
