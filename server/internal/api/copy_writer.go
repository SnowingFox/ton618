package api

import (
	"net/http"
	"sync/atomic"
	"time"
)

// copyWriter sends a download. It sets the headers with the first byte, and gives up on a reader that takes nothing.
type copyWriter struct {
	w       http.ResponseWriter
	begin   func()
	started atomic.Bool
}

func (c *copyWriter) begun() bool { return c.started.Load() }

func (c *copyWriter) Write(b []byte) (int, error) {
	if c.started.CompareAndSwap(false, true) {
		c.begin()
	}
	_ = http.NewResponseController(c.w).SetWriteDeadline(time.Now().Add(copyStall)) // where the connection can do that
	return c.w.Write(b)
}

// end takes the deadline back: the next answer on the same connection has nothing to do with this one.
func (c *copyWriter) end() { _ = http.NewResponseController(c.w).SetWriteDeadline(time.Time{}) }
