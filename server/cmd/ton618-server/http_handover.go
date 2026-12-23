package main

import (
	"context"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// quietConnWait is how long the old server waits for a request on a connection it has accepted and that is
// silent. A proxy keeps such connections and may use one at any moment.
const quietConnWait = 3 * time.Second

// deviceGrace is how long devices stay connected to the old server too: longer than the requests it still
// answers may take, because those can need a device.
const deviceGrace = 15 * time.Second

// handoverServer is an HTTP server that can leave its listener to the next process without losing a request
// (TON-405). http.Server.Shutdown alone does lose some: it closes a connection without an answer when its
// request arrives after Shutdown began.
type handoverServer struct {
	*http.Server
	ln      net.Listener
	leaving atomic.Bool
	served  chan struct{} // closed when serve has returned: every accepted connection is in open

	mu   sync.Mutex
	open map[net.Conn]struct{} // without those that became a WebSocket
}

func newHandoverServer(srv *http.Server, ln net.Listener) *handoverServer {
	h := &handoverServer{Server: srv, ln: ln, served: make(chan struct{}), open: map[net.Conn]struct{}{}}
	next := srv.Handler
	srv.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if h.leaving.Load() && r.Header.Get("Upgrade") == "" {
			w.Header().Set("Connection", "close") // the next request goes to the new server
		}
		next.ServeHTTP(w, r)
	})
	srv.ConnState = func(c net.Conn, state http.ConnState) {
		h.mu.Lock()
		defer h.mu.Unlock()
		switch state {
		case http.StateNew:
			h.open[c] = struct{}{}
		case http.StateHijacked, http.StateClosed:
			delete(h.open, c)
		}
	}
	return h
}

// serve returns nil when the server was asked to stop.
func (h *handoverServer) serve() error {
	defer close(h.served)
	err := h.Serve(h.ln)
	if h.leaving.Load() || err == http.ErrServerClosed {
		return nil
	}
	return err
}

// leave stops accepting: from now on every new connection goes to the next process.
func (h *handoverServer) leave() {
	h.leaving.Store(true)
	_ = h.ln.Close()
}

// answerAccepted returns when every connection accepted before leave is closed, each after its answer, or
// at the time until.
func (h *handoverServer) answerAccepted(until time.Time) {
	ctx, cancel := context.WithDeadline(context.Background(), until)
	defer cancel()
	select {
	case <-h.served:
	case <-ctx.Done():
		return
	}
	for {
		h.mu.Lock()
		n := len(h.open)
		h.mu.Unlock()
		if n == 0 {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(10 * time.Millisecond):
		}
	}
}
