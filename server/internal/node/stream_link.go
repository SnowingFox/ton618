package node

import (
	"errors"
	"fmt"
	"io"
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

// frameOverhead is what a queued frame costs besides its data, so many tiny writes count too.
const frameOverhead = 256

var (
	// Both read as a closed pipe: a message for a process that is ending starts a new turn.
	errStreamClosed  = fmt.Errorf("stream is closed: %w", io.ErrClosedPipe)
	errStreamStopped = fmt.Errorf("the process was stopped: %w", io.ErrClosedPipe)
	errOutputCut     = errors.New("output cut after stop")
)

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
	_ = conn.SetWriteDeadline(time.Now().Add(WriteLimit(len(f.Payload))))
	return conn.WriteJSON(f)
}

// WriteLimit is how long writing a message of size bytes may take.
func WriteLimit(size int) time.Duration {
	return wsWriteTimeout + time.Duration(size/slowestUplink)*time.Second
}

type linkFrame struct {
	f    Frame
	size int
	// stored: the message is in the journal at pos, not in f.
	stored bool
	pos    journalPos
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

	// A cancel is not part of the numbered messages: it goes out first, never waits for a full
	// window, and releases a write that does. If the connection is lost before it arrives, the
	// stream is not offered again, which stops the process as well.
	cancelDue bool
	wrote     bool  // a message was handed to a connection at least once
	mute      bool  // send nothing but confirmations and the cancel
	refused   error // why push takes nothing any more
	draining  bool  // never wait in push; what does not fit is cut

	// journal holds every message on disk (saved, from number 1), so the stream can start over for
	// a server process that has none of it, and the process never waits while the server is away.
	journal *streamJournal
	saved   []linkFrame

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
	size += frameOverhead
	l.mu.Lock()
	defer l.mu.Unlock()
	for wait && !l.closed && !l.closing && l.refused == nil && !l.spillsLocked() && l.outBytes > 0 && l.outBytes+size > streamWindowBytes {
		if l.draining {
			return errOutputCut
		}
		l.cond.Wait()
	}
	if l.closed || l.closing {
		return errStreamClosed
	}
	if l.refused != nil {
		return l.refused
	}
	l.last++
	if l.numbered {
		f.Seq = l.last
	}
	l.out = append(l.out, l.storeLocked(f, size))
	l.outBytes += size
	l.cond.Broadcast()
	return nil
}

// cancel gives the stream up and tells the peer before anything else. It reports false when
// there is nobody to tell: no connection, or the peer never got a message of this stream.
func (l *streamLink) cancel() (told bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.mute, l.refused = true, errStreamStopped
	l.cancelDue = l.conn != nil && l.wrote && !l.closed
	l.cond.Broadcast()
	return l.cancelDue
}

// refuse makes push fail: the peer can't take any more.
func (l *streamLink) refuse(err error) {
	l.mu.Lock()
	l.mute = true
	if l.refused == nil {
		l.refused = err
	}
	l.cond.Broadcast()
	l.mu.Unlock()
}

// drain makes push never wait again: the process is being stopped, and its end must get through
// although nobody reads its output.
func (l *streamLink) drain() {
	l.mu.Lock()
	l.draining = true
	l.cond.Broadcast()
	l.mu.Unlock()
}

func (l *streamLink) keepJournal(j *streamJournal) {
	l.mu.Lock()
	l.journal = j
	l.mu.Unlock()
}

// spillsLocked: nobody is connected and the journal takes the output, so there is no need to wait.
func (l *streamLink) spillsLocked() bool {
	return l.conn == nil && l.journal != nil && l.journal.takes()
}

func (l *streamLink) storeLocked(f Frame, size int) linkFrame {
	if l.journal != nil {
		if pos, err := l.journal.append(f); err == nil {
			lf := linkFrame{size: size, stored: true, pos: pos}
			l.saved = append(l.saved, lf)
			return lf
		}
	}
	return linkFrame{f: f, size: size}
}

func (l *streamLink) load(lf linkFrame, seq uint64) Frame {
	f, err := l.journal.read(lf.pos)
	if err != nil {
		return Frame{ID: l.id, Type: FrameError, Seq: seq, Error: "the daemon could not read the output it stored: " + err.Error()}
	}
	return f
}

func (l *streamLink) wholeLocked() bool {
	return !l.closed && !l.draining && l.journal != nil && uint64(len(l.saved)) == l.last
}

// canStartOver reports whether the journal has the whole stream.
func (l *streamLink) canStartOver() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.wholeLocked()
}

// startOver makes the stream begin again at message from, for a server process that has none of
// it (attachAt then sends it). It returns the number of the last input message received.
func (l *streamLink) startOver(from uint64) (input uint64, ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.wholeLocked() || from == 0 || from > l.last+1 {
		return 0, false
	}
	l.out = append([]linkFrame(nil), l.saved[from-1:]...)
	l.outBytes = 0
	for _, lf := range l.out {
		l.outBytes += lf.size
	}
	l.conn, l.awaiting = nil, false
	l.confirmed, l.sent = from-1, from-1
	l.cancelDue, l.mute, l.refused = false, false, nil
	return l.received, true
}

// continueAfter is the other end of startOver: this side's own messages go on after number input.
func (l *streamLink) continueAfter(input uint64) {
	l.mu.Lock()
	l.last, l.sent, l.confirmed, l.forceAck = input, input, input, true
	l.cond.Broadcast()
	l.mu.Unlock()
}

func (l *streamLink) lastReceived() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.received
}

// unsent reports that no connection was ever given a message of this stream.
func (l *streamLink) unsent() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return !l.wrote
}

// unconfirmedStart reports that the peer never confirmed the first message.
func (l *streamLink) unconfirmedStart() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.confirmed == 0
}

func (l *streamLink) dueLocked() bool {
	return l.conn != nil && (l.cancelDue || l.ackDueLocked() || (!l.awaiting && !l.mute && l.sent < l.last))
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
		for !l.closed && !l.dueLocked() {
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
		var next linkFrame
		switch {
		case l.cancelDue:
			f = Frame{ID: l.id, Type: FrameExecStreamCancel}
			l.cancelDue = false
		case l.ackDueLocked():
			f = Frame{ID: l.id, Type: FrameExecStreamAck, Seq: l.acked}
			l.ackSent, l.forceAck = l.acked, false
		default:
			l.wrote = true
			next = l.out[l.sent-l.confirmed]
			f = next.f
			l.sent++
			seq = l.sent
		}
		l.mu.Unlock()
		if next.stored {
			f = l.load(next, seq)
		}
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
	l.closing, l.mute = true, true // whatever is still queued has nobody to go to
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
