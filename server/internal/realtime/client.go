package realtime

import (
	"context"
	"encoding/json"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

type bufferedFrame struct {
	seq     int64
	payload []byte
}

type wsClient struct {
	conn   *websocket.Conn
	send   chan []byte
	done   chan struct{}
	closed sync.Once

	viewOnly    bool   // set before the pumps start; see WithViewOnly
	workspaceID string // set before the pumps start; see WithScope / auth.FromContext
	userID      string // set before the pumps start; see WithScope / auth.FromContext
	// Access re-checks (TON-124), set before the pumps start (attachAccess): the upgrade
	// request's context (its principal), the credential re-check and the credential's name.
	authCtx         context.Context
	revalidate      Revalidator
	credential      string
	recheckFailures atomic.Int32

	mu        sync.Mutex
	threadID  string
	replaying bool
	pending   []bufferedFrame
	isClosed  bool
}

func newWSClient(conn *websocket.Conn) *wsClient {
	return &wsClient{
		conn: conn,
		send: make(chan []byte, clientSendBuffer),
		done: make(chan struct{}),
	}
}

func (c *wsClient) setThreadID(id string) {
	c.mu.Lock()
	c.threadID = id
	c.mu.Unlock()
}

func (c *wsClient) getThreadID() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.threadID
}

func (c *wsClient) beginReplay() {
	c.mu.Lock()
	c.replaying = true
	c.pending = nil
	c.mu.Unlock()
}

func (c *wsClient) endReplay(replayedUpTo int64) {
	c.mu.Lock()
	c.replaying = false
	buffered := c.pending
	c.pending = nil
	closed := c.isClosed
	c.mu.Unlock()

	if closed {
		return
	}
	for _, f := range buffered {
		if f.seq > 0 && f.seq <= replayedUpTo {
			continue
		}
		c.enqueueDirect(f.payload)
	}
}

func (c *wsClient) sendJSON(v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.enqueueDirect(payload)
	return nil
}

func (c *wsClient) enqueue(payload []byte, seq int64) {
	c.mu.Lock()
	if c.isClosed {
		c.mu.Unlock()
		return
	}
	if c.replaying {
		if len(c.pending) < clientSendBuffer*2 {
			c.pending = append(c.pending, bufferedFrame{seq: seq, payload: payload})
		}
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	c.enqueueDirect(payload)
}

func (c *wsClient) enqueueDirect(payload []byte) {
	c.mu.Lock()
	if c.isClosed {
		c.mu.Unlock()
		return
	}
	select {
	case c.send <- payload:
		c.mu.Unlock()
	default:
		// Slow client: evict cleanly.
		c.mu.Unlock()
		c.close()
	}
}

func (c *wsClient) writePump() {
	ticker := time.NewTicker(wsPingPeriod)
	defer func() {
		ticker.Stop()
		c.close()
	}()

	for {
		select {
		case payload, ok := <-c.send:
			_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteDeadline))
			if !ok {
				_ = c.conn.WriteMessage(websocket.CloseMessage, []byte{})
				return
			}
			if err := c.conn.WriteMessage(websocket.TextMessage, payload); err != nil {
				return
			}
		case <-ticker.C:
			_ = c.conn.SetWriteDeadline(time.Now().Add(wsWriteDeadline))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case <-c.done:
			return
		}
	}
}

// closeWithReason tells the peer why (a close frame with code and reason) and closes.
func (c *wsClient) closeWithReason(code int, reason string) {
	c.mu.Lock()
	closed := c.isClosed
	c.mu.Unlock()
	if !closed {
		// WriteControl may run concurrently with the write pump (gorilla/websocket).
		_ = c.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
	}
	c.close()
}

func (c *wsClient) close() {
	c.closed.Do(func() {
		c.mu.Lock()
		c.isClosed = true
		c.pending = nil
		close(c.done)
		close(c.send)
		c.mu.Unlock()
		_ = c.conn.Close()
	})
}
