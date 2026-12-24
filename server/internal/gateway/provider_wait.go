package gateway

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
)

// A provider can ask an agent to wait before it calls again ("Retry-After"). Codex then waits for as long as it says, without
// a word (TON-459). So the turn is told how each of its model calls was answered, and shows the wait itself.

// longestWait keeps a nonsensical number from overflowing a duration.
const longestWait = 366 * 24 * time.Hour

// tellTurn makes w report the answer of a turn's model call: its status, and how long the agent was asked to wait.
func (g *ModelGateway) tellTurn(w http.ResponseWriter, p auth.Principal, endpoint string) http.ResponseWriter {
	if g.onTurnModelAnswer == nil || p.Kind != auth.PrincipalTurn || p.ThreadID == "" || p.TurnID == "" || !meteredEndpoint(endpoint) {
		return w
	}
	return &modelAnswerWriter{ResponseWriter: w, tell: func(status int, wait time.Duration) {
		g.onTurnModelAnswer(p.ThreadID, p.TurnID, status, wait)
	}}
}

type modelAnswerWriter struct {
	http.ResponseWriter
	tell func(status int, wait time.Duration)
}

func (w *modelAnswerWriter) WriteHeader(status int) {
	w.ResponseWriter.WriteHeader(status)
	if tell := w.tell; tell != nil && status >= http.StatusOK {
		w.tell = nil
		// Read after the write: PublicStatus takes the header away from some answers, and then nobody waits.
		tell(status, retryAfter(w.Header().Get("Retry-After"), time.Now()))
	}
}

// Flush and Unwrap keep streams unbuffered, like publicStatusWriter's.
func (w *modelAnswerWriter) Flush() { _ = http.NewResponseController(w.ResponseWriter).Flush() }

func (w *modelAnswerWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// retryAfter reads whole seconds or an HTTP date, the two forms agents follow. Anything else is no wait.
func retryAfter(v string, now time.Time) time.Duration {
	v = strings.TrimSpace(v)
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return time.Duration(min(max(n, 0), int64(longestWait/time.Second))) * time.Second
	}
	at, err := http.ParseTime(v)
	if err != nil {
		return 0
	}
	return min(max(at.Sub(now), 0), longestWait)
}
