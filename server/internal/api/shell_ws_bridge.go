package api

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// Shared WebSocket PTY wire types and framing helpers reused by both Cloud Shell (TON-224)
// and Device Shell (TON-246).
//
// Wire framing:
//   - Binary frames: raw PTY bytes (server → browser output, browser → server input).
//   - Text frames: JSON control messages:
//       server → browser: status | ready | sleeps | exit | error | pong
//       browser → server: input | resize | signal | terminate | ping | here
//
// Keystrokes and PTY output bytes are NEVER logged.

type shellControlMsg struct {
	Type       string `json:"type"`
	Stage      string `json:"stage,omitempty"`
	Message    string `json:"message,omitempty"`
	Code       string `json:"code,omitempty"`
	PID        uint32 `json:"pid,omitempty"`
	Cols       uint32 `json:"cols,omitempty"`
	Rows       uint32 `json:"rows,omitempty"`
	Cwd        string `json:"cwd,omitempty"`
	ReadOnly   bool   `json:"readOnly,omitempty"`
	Reattached bool   `json:"reattached,omitempty"`
	ExitCode   int    `json:"exitCode,omitempty"`
	Status     string `json:"status,omitempty"`
	KeepsShell bool   `json:"keepsShell,omitempty"` // ready: this shell goes on after the sandbox slept
	Replays    bool   `json:"replays,omitempty"`    // ready: what it wrote lately comes again, also what the page has
	SleepsIn   int    `json:"sleepsIn,omitempty"`   // sleeps: in so many seconds. Without it, it stays awake
	Final      bool   `json:"final,omitempty"`      // sleeps: no key changes that
	Ends       bool   `json:"ends,omitempty"`       // sleeps: what runs in it ends then
	Unsent     bool   `json:"unsent,omitempty"`     // sandbox_sleeping: the last input came too late and went nowhere
}

type shellClientMsg struct {
	Type   string `json:"type"`
	Data   string `json:"data,omitempty"`
	Cols   uint32 `json:"cols,omitempty"`
	Rows   uint32 `json:"rows,omitempty"`
	Signal string `json:"signal,omitempty"`
}

const (
	defaultShellDetachGrace         = 30 * time.Second
	defaultShellKillEscalationGrace = 1 * time.Second
	defaultShellMaxQueuedInput      = 2 << 20
)

var (
	// Atomic: a test changes these while a shell of its server may still run.
	shellDetachGraceNS         atomic.Int64
	shellKillEscalationGraceNS atomic.Int64
	shellWSWriteDeadlineNS     atomic.Int64

	shellMaxQueuedInput = defaultShellMaxQueuedInput
)

func init() {
	shellWSWriteDeadlineNS.Store(int64(cloudWSWriteDeadline))
	shellDetachGraceNS.Store(int64(defaultShellDetachGrace))
	shellKillEscalationGraceNS.Store(int64(defaultShellKillEscalationGrace))
}

func currentShellWSWriteDeadline() time.Duration {
	if d := time.Duration(shellWSWriteDeadlineNS.Load()); d > 0 {
		return d
	}
	return cloudWSWriteDeadline
}

func setShellWSWriteDeadline(d time.Duration) time.Duration {
	return time.Duration(shellWSWriteDeadlineNS.Swap(int64(d)))
}

func parseUintQuery(raw string, def uint32) uint32 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return def
	}
	n, err := strconv.ParseUint(raw, 10, 32)
	if err != nil {
		return def
	}
	return uint32(n)
}

func clampShellSize(cols, rows uint32) (uint32, uint32) {
	if cols < 1 {
		cols = 80
	} else if cols > 500 {
		cols = 500
	}
	if rows < 1 {
		rows = 24
	} else if rows > 200 {
		rows = 200
	}
	return cols, rows
}

type shellWSFrame struct {
	msgType int
	payload []byte
}

// shellWSConn manages WebSocket liveness (ping/pong, read/write deadlines), serialized writes,
// and immediate browser-close detection during slow PTY startup/wake.
type shellWSConn struct {
	conn   *websocket.Conn
	ctx    context.Context
	cancel context.CancelFunc

	writeMu        sync.Mutex
	clientFrames   chan shellWSFrame
	readyForFrames atomic.Bool
	pingDone       chan struct{}
	readDone       chan struct{}
	stopClose      func() bool
	closeOnce      sync.Once
}

func newShellWSConn(parentCtx context.Context, wsConn *websocket.Conn) *shellWSConn {
	ctx, cancel := context.WithCancel(parentCtx)
	wsConn.SetReadLimit(cloudWSReadLimit)
	_ = wsConn.SetReadDeadline(time.Now().Add(cloudWSReadDeadline))
	wsConn.SetPongHandler(func(string) error {
		_ = wsConn.SetReadDeadline(time.Now().Add(cloudWSReadDeadline))
		return nil
	})

	// Closing wsConn immediately on ctx cancel unblocks wsConn.ReadMessage() even if a slow
	// browser stopped reading (write deadline tripped) while keeping the TCP socket open.
	stopClose := context.AfterFunc(ctx, func() {
		_ = wsConn.Close()
	})

	sc := &shellWSConn{
		conn:         wsConn,
		ctx:          ctx,
		cancel:       cancel,
		clientFrames: make(chan shellWSFrame, 32),
		pingDone:     make(chan struct{}),
		readDone:     make(chan struct{}),
		stopClose:    stopClose,
	}

	// Periodic WebSocket ping to detect half-open browser connections from upgrade onward.
	go func() {
		defer close(sc.pingDone)
		t := time.NewTicker(cloudWSPingPeriod)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				sc.writeMu.Lock()
				_ = wsConn.SetWriteDeadline(time.Now().Add(currentShellWSWriteDeadline()))
				err := wsConn.WriteMessage(websocket.PingMessage, nil)
				sc.writeMu.Unlock()
				if err != nil {
					cancel()
					return
				}
			}
		}
	}()

	// Read browser frames immediately so tab closes during wake/PTY startup cancel ctx immediately.
	go func() {
		defer close(sc.readDone)
		defer close(sc.clientFrames)
		for {
			if ctx.Err() != nil {
				return
			}
			msgType, payload, rerr := wsConn.ReadMessage()
			if rerr != nil || ctx.Err() != nil {
				cancel()
				return
			}
			_ = wsConn.SetReadDeadline(time.Now().Add(cloudWSReadDeadline))
			if msgType == websocket.TextMessage {
				var peek struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(payload, &peek) == nil {
					if peek.Type == "ping" {
						if err := sc.writeJSON(shellControlMsg{Type: "pong"}); err != nil {
							cancel()
							return
						}
						continue
					}
					if !sc.readyForFrames.Load() {
						if peek.Type == "terminate" {
							cancel()
							return
						}
						continue
					}
				}
			}
			if !sc.readyForFrames.Load() {
				continue
			}
			select {
			case sc.clientFrames <- shellWSFrame{msgType: msgType, payload: payload}:
			case <-ctx.Done():
				return
			}
		}
	}()

	return sc
}

func (sc *shellWSConn) writeJSON(msg shellControlMsg) error {
	sc.writeMu.Lock()
	defer sc.writeMu.Unlock()
	_ = sc.conn.SetWriteDeadline(time.Now().Add(currentShellWSWriteDeadline()))
	return sc.conn.WriteJSON(msg)
}

func (sc *shellWSConn) writeBinary(b []byte) error {
	sc.writeMu.Lock()
	defer sc.writeMu.Unlock()
	_ = sc.conn.SetWriteDeadline(time.Now().Add(currentShellWSWriteDeadline()))
	return sc.conn.WriteMessage(websocket.BinaryMessage, b)
}

func (sc *shellWSConn) writeClose(code int, text string) {
	sc.writeMu.Lock()
	defer sc.writeMu.Unlock()
	_ = sc.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	_ = sc.conn.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(code, text))
}

func (sc *shellWSConn) markReady() {
	sc.readyForFrames.Store(true)
}

func (sc *shellWSConn) close() {
	sc.closeOnce.Do(func() {
		sc.cancel()
		if sc.stopClose != nil {
			sc.stopClose()
		}
		_ = sc.conn.Close()
		<-sc.pingDone
		<-sc.readDone
	})
}

// shellInputCoalescer dispatches the first keystroke with 0ms added latency and coalesces bytes
// arriving while a write round-trip is in flight in strict FIFO order without blocking WS reads.
type shellInputCoalescer struct {
	ctx              context.Context
	maxQueued        int
	mu               sync.Mutex
	buf              []byte
	overflowNotified bool
	wake             chan struct{}
	done             chan struct{}
	onOverflow       func()
}

func newShellInputCoalescer(
	ctx context.Context,
	writeFn func(context.Context, []byte) error,
	onWriteErr func(err error),
	onOverflow func(),
) *shellInputCoalescer {
	maxQueued := shellMaxQueuedInput
	if maxQueued <= 0 {
		maxQueued = defaultShellMaxQueuedInput
	}
	ic := &shellInputCoalescer{
		ctx:        ctx,
		maxQueued:  maxQueued,
		wake:       make(chan struct{}, 1),
		done:       make(chan struct{}),
		onOverflow: onOverflow,
	}
	go func() {
		defer close(ic.done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-ic.wake:
				for {
					ic.mu.Lock()
					if len(ic.buf) == 0 {
						ic.mu.Unlock()
						break
					}
					chunk := ic.buf
					ic.buf = nil
					ic.overflowNotified = false
					ic.mu.Unlock()

					wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
					err := writeFn(wctx, chunk)
					wcancel()
					if err != nil && ctx.Err() == nil && onWriteErr != nil {
						onWriteErr(err)
					}
				}
			}
		}
	}()
	return ic
}

func (ic *shellInputCoalescer) enqueue(b []byte) {
	if len(b) == 0 {
		return
	}
	ic.mu.Lock()
	if len(ic.buf)+len(b) > ic.maxQueued {
		notify := !ic.overflowNotified
		ic.overflowNotified = true
		ic.mu.Unlock()
		if notify && ic.ctx.Err() == nil && ic.onOverflow != nil {
			ic.onOverflow()
		}
		return
	}
	ic.buf = append(ic.buf, b...)
	ic.mu.Unlock()
	select {
	case ic.wake <- struct{}{}:
	default:
	}
}

func (ic *shellInputCoalescer) wait() {
	<-ic.done
}
