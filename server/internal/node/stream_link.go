package node

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// A streamed process (an agent's turn) must outlive the WebSocket it is served over (TON-374).
// Both sides therefore talk about a stream through a streamLink: every message gets a number,
// each side keeps what the other has not confirmed, and after a reconnect it sends the rest.
// This is the only resume path: a cut socket, sleep and wake, a replaced connection and a
// server handover all go through attach.

// streamWindowBytes bounds what one side keeps unconfirmed per stream. When it is full the
// producer waits (the process blocks on its pipe); nothing is dropped.
const streamWindowBytes = 8 << 20

var errStreamClosed = errors.New("stream is closed")

// frameConn is the connection a link currently runs on.
type frameConn interface {
	writeFrame(Frame) error
	// lost ends the connection after a failed write, so its owner detaches its links.
	lost(err error)
}

// slowestUplink is the slowest connection a large frame still gets through on.
const slowestUplink = 128 << 10 // bytes per second

// writeFrameTo writes one frame. Its time limit grows with its size: a fixed one cut the
// connection of a computer on a slow network whenever a large result was on its way.
func writeFrameTo(conn *websocket.Conn, f Frame) error {
	limit := wsWriteTimeout + time.Duration(len(f.Payload)/slowestUplink)*time.Second
	_ = conn.SetWriteDeadline(time.Now().Add(limit))
	return conn.WriteJSON(f)
}

type linkFrame struct {
	f    Frame
	size int
}

type streamLink struct {
	id string
	// numbered: both sides resume. Otherwise frames carry no number, count as confirmed once
	// written, and the stream ends with its connection (an older peer).
	numbered bool

	mu   sync.Mutex
	cond *sync.Cond
	conn frameConn // nil while detached
	// awaiting: attached again, but the peer has not said yet how far it got.
	awaiting bool

	out       []linkFrame // unconfirmed; out[0] is number confirmed+1
	outBytes  int
	last      uint64 // last number given out
	sent      uint64 // last number written on conn
	confirmed uint64 // last number the peer confirmed

	received uint64 // last number accepted from the peer
	acked    uint64 // last number handled here, i.e. what we may confirm
	ackSent  uint64
	forceAck bool

	closing bool // send the last confirmation, then close
	closed  bool
}

func newStreamLink(id string, numbered bool, conn frameConn) *streamLink {
	l := &streamLink{id: id, numbered: numbered, conn: conn}
	l.cond = sync.NewCond(&l.mu)
	return l
}

// push queues a frame for the peer. With wait it blocks while the window is full.
func (l *streamLink) push(f Frame, size int, wait bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for wait && !l.closed && !l.closing && l.outBytes > 0 && l.outBytes+size > streamWindowBytes {
		l.cond.Wait()
	}
	if l.closed || l.closing {
		return errStreamClosed
	}
	l.last++
	if l.numbered {
		f.Seq = l.last
	}
	l.out = append(l.out, linkFrame{f: f, size: size})
	l.outBytes += size
	l.cond.Broadcast()
	return nil
}

func (l *streamLink) ackDueLocked() bool {
	return l.numbered && (l.forceAck || l.ackSent < l.acked)
}

// run writes the link's frames and confirmations, in order, until the link is closed. It is the
// link's only writer and holds no lock while writing, so reading never waits for writing.
func (l *streamLink) run() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for {
		for !l.closed && !(l.conn != nil && (l.ackDueLocked() || (!l.awaiting && l.sent < l.last))) {
			if l.closing { // everything queued is written, or there is no connection for it
				l.closed = true
				l.cond.Broadcast()
				return
			}
			l.cond.Wait()
		}
		if l.closed {
			return
		}
		conn := l.conn
		var f Frame
		var seq uint64
		if l.ackDueLocked() {
			f = Frame{ID: l.id, Type: FrameExecStreamAck, Seq: l.acked}
			l.ackSent, l.forceAck = l.acked, false
		} else {
			f = l.out[l.sent-l.confirmed].f
			l.sent++
			seq = l.sent
		}
		l.mu.Unlock()
		err := conn.writeFrame(f)
		if err != nil {
			conn.lost(err)
		}
		l.mu.Lock()
		switch {
		case err != nil:
			if l.conn == conn {
				l.conn = nil
			}
		case !l.numbered && seq > 0:
			l.confirmLocked(seq)
		}
	}
}

func (l *streamLink) confirmLocked(seq uint64) {
	if seq > l.last {
		seq = l.last
	}
	if seq <= l.confirmed {
		return
	}
	n := int(seq - l.confirmed)
	for i := 0; i < n; i++ {
		l.outBytes -= l.out[i].size
		l.out[i] = linkFrame{} // let the payload go before the slice is reallocated
	}
	l.out = l.out[n:]
	l.confirmed = seq
	if l.sent < seq {
		l.sent = seq
	}
	l.cond.Broadcast()
}

// peerAt handles the peer's confirmation. It reports false when the peer is behind what was
// already confirmed: it lost the stream (its process restarted), so it can't be resumed.
func (l *streamLink) peerAt(seq uint64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.awaiting {
		if seq < l.confirmed {
			return false
		}
		l.confirmLocked(seq)
		l.awaiting, l.sent = false, l.confirmed
		l.cond.Broadcast()
		return true
	}
	l.confirmLocked(seq)
	return true
}

// accept reports whether a received frame is new. A repeated one is skipped; a gap is an error
// (it can't happen on one ordered connection).
func (l *streamLink) accept(seq uint64) (fresh bool, err error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.numbered || seq == 0 {
		return true, nil
	}
	if seq <= l.received {
		return false, nil
	}
	if seq != l.received+1 {
		return false, fmt.Errorf("stream %s: got message %d after %d", l.id, seq, l.received)
	}
	l.received = seq
	return true, nil
}

// handled lets the link confirm everything up to seq.
func (l *streamLink) handled(seq uint64) {
	l.mu.Lock()
	if seq > l.acked {
		l.acked = seq
		l.cond.Broadcast()
	}
	l.mu.Unlock()
}

// handledAll lets the link confirm everything received so far.
func (l *streamLink) handledAll() {
	l.mu.Lock()
	if l.received > l.acked {
		l.acked = l.received
		l.cond.Broadcast()
	}
	l.mu.Unlock()
}

// position is the last number this side has confirmed or may confirm.
func (l *streamLink) position() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.acked
}

// attachAt continues on conn from the position the peer reported. It reports false when the
// peer is behind what it once confirmed.
func (l *streamLink) attachAt(conn frameConn, peer uint64) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed || peer < l.confirmed {
		return false
	}
	l.confirmLocked(peer)
	l.conn, l.awaiting, l.sent, l.forceAck = conn, false, l.confirmed, true
	l.cond.Broadcast()
	return true
}

// attachAwaiting continues on conn once the peer confirms how far it got (peerAt). told is the
// position the peer was given for this side.
func (l *streamLink) attachAwaiting(conn frameConn, told uint64) {
	l.mu.Lock()
	l.conn, l.awaiting, l.ackSent, l.forceAck = conn, true, told, false
	l.cond.Broadcast()
	l.mu.Unlock()
}

func (l *streamLink) detach() {
	l.mu.Lock()
	l.conn = nil
	l.cond.Broadcast()
	l.mu.Unlock()
}

func (l *streamLink) on(conn frameConn) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.conn == conn && !l.closed
}

// detached reports whether the link is open without a connection, and the bytes it keeps.
func (l *streamLink) detached() (yes bool, held int) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.conn == nil && !l.closed, l.outBytes
}

// waitConfirmed blocks until the peer confirmed everything, or the link closed.
func (l *streamLink) waitConfirmed() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for !l.closed && len(l.out) > 0 {
		l.cond.Wait()
	}
}

// finish sends the last confirmation (when there is a connection) and closes.
func (l *streamLink) finish() {
	l.mu.Lock()
	l.closing = true
	if l.received > l.acked {
		l.acked = l.received
	}
	l.cond.Broadcast()
	l.mu.Unlock()
}

func (l *streamLink) close() {
	l.mu.Lock()
	l.closed = true
	l.cond.Broadcast()
	l.mu.Unlock()
}
