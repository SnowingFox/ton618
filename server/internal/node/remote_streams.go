package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// maxStreamHold caps how long the server keeps a stream for a device that is away, whatever the
// device asks for in node.register.
const maxStreamHold = 24 * time.Hour

// maxStdinFrameBytes splits large writes so one frame stays far below the read limit.
const maxStdinFrameBytes = 1 << 20

var (
	// ErrDeviceAway: the device stayed disconnected longer than its streams are kept.
	ErrDeviceAway = errors.New("the device did not reconnect in time")
	// ErrStreamLost: the device is back but no longer runs the process.
	ErrStreamLost = errors.New("the ton618 daemon on the device stopped or restarted, and the process with it")
	// ErrOutcomeUnknown: the start was sent, but the daemon that got it is gone. It is not sent
	// again, because it may have run.
	ErrOutcomeUnknown = errors.New("the ton618 daemon on the device restarted while the command was starting, so it is unknown whether it ran")
	// ErrDeviceRevoked: the device lost its access, or its machine was stopped.
	ErrDeviceRevoked = errors.New("the device was disconnected by the server")

	errRemoteDisconnected = target.ErrConnectionLost
	errStreamCancelled    = errors.New("cancelled while the device was away")
	errInputNotTaken      = fmt.Errorf("the process closed its input: %w", io.ErrClosedPipe)
)

// remoteStream is the server's end of a process on a device. It outlives the connection it was
// started on: while the device is away it is held, and the next connection picks it up.
type remoteStream struct {
	id       string
	identity NodeIdentity
	keeper   *streamKeeper
	daemon   string // the daemon process it was started on
	oneShot  bool   // a one-shot command
	link     *streamLink
	stdout   *asyncPipe
	stderr   *asyncPipe
	recvMu   sync.Mutex         // one message at a time, also while connections change
	started  chan error         // the start reply, once
	begun    atomic.Bool        // the device said that it runs
	result   *target.ExecResult // of a one-shot command, set before done closes

	once sync.Once
	done chan struct{}
	err  error // set before done closes
	exit bool  // the device saw the process exit by itself; set before done closes

	mu        sync.Mutex
	cancelled bool
	holdTimer *time.Timer
}

func (s *remoteStream) finish(err error) { s.end(false, err) }

func (s *remoteStream) end(exit bool, err error) {
	s.once.Do(func() {
		s.keeper.remove(s)
		s.mu.Lock()
		if s.holdTimer != nil {
			s.holdTimer.Stop()
		}
		s.mu.Unlock()
		s.exit, s.err = exit, err
		s.link.finish()
		close(s.done) // before the output ends: whoever reads its end can ask why (StreamProcess.Lost)
		s.stdout.closeWithError(nil)
		s.stderr.closeWithError(nil)
	})
}

// fail ends the stream because its device is lost, and says so first: whoever runs a turn on it
// learns the reason before the process output ends.
func (s *remoteStream) fail(err error) {
	log.Printf("device %s: running process %s ended: %s", s.identity.NodeID, s.id, errkind.Of(err))
	if !s.oneShot { // a command reports its own error
		s.keeper.notifyLost(s.identity.NodeID, err)
	}
	s.finish(err)
}

// hold keeps the stream without a connection for up to grace. A stream that was already
// cancelled has nothing to wait for.
func (s *remoteStream) hold(grace time.Duration) {
	s.mu.Lock()
	s.link.detach()
	cancelled := s.cancelled
	if s.holdTimer != nil {
		s.holdTimer.Stop()
	}
	if !cancelled {
		s.holdTimer = time.AfterFunc(grace, func() { s.fail(ErrDeviceAway) })
	}
	s.mu.Unlock()
	if cancelled {
		s.finish(errStreamCancelled)
	}
}

func (s *remoteStream) resumeOn(n *RemoteDaemonNode, told uint64) {
	s.mu.Lock()
	if s.holdTimer != nil {
		s.holdTimer.Stop()
		s.holdTimer = nil
	}
	s.link.attachAwaiting(n, told)
	s.mu.Unlock()
}

// cancel stops the process. It waits for nothing and releases a write that waits for room. While
// the device is away, or before it was asked to start anything, the stream ends here at once; the
// device stops the process when it comes back and the server no longer lists it.
func (s *remoteStream) cancel() {
	s.mu.Lock()
	s.cancelled = true
	told := s.link.cancel()
	s.mu.Unlock()
	if !told {
		s.finish(errStreamCancelled)
		return
	}
	s.confirmIfRoom()
}

func (s *remoteStream) wait() error {
	<-s.done
	return s.err
}

// confirmIfRoom confirms what was received and stored, unless a reader is so far behind that more
// output would not fit; the device then holds the rest until the reader catches up. After a
// cancel nobody may be reading, so nothing waits any more.
func (s *remoteStream) confirmIfRoom() {
	s.mu.Lock()
	cancelled := s.cancelled
	s.mu.Unlock()
	if cancelled || (s.stdout.hasRoom() && s.stderr.hasRoom()) {
		s.link.handledAll()
	}
}

type remoteStdinWriter struct {
	st     *remoteStream
	mu     sync.Mutex
	closed bool
}

func (w *remoteStdinWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, io.ErrClosedPipe
	}
	written := 0
	for written < len(p) {
		n := min(len(p)-written, maxStdinFrameBytes)
		f, err := marshalFrame(w.st.id, FrameExecStreamStdin, StreamChunkPayload{Data: append([]byte(nil), p[written:written+n]...)}, "")
		if err != nil {
			return written, err
		}
		if err := w.st.link.push(f, n, true); err != nil {
			return written, err
		}
		written += n
	}
	return written, nil
}

func (w *remoteStdinWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	f, err := marshalFrame(w.st.id, FrameExecStreamStdin, StreamChunkPayload{EOF: true}, "")
	if err != nil {
		return err
	}
	return w.st.link.push(f, 0, false)
}

// streamKeeper holds every stream of a hub's devices, connected or not.
type streamKeeper struct {
	mu     sync.Mutex
	byNode map[string]map[string]*remoteStream
	// onHeld is told when work on a device starts waiting for it (held, until when) and when it
	// goes on.
	onHeld func(nodeID string, held bool, until time.Time)
	// onLost is told why a device's streams are about to end, before they do.
	onLost func(nodeID string, err error)
}

func newStreamKeeper() *streamKeeper {
	return &streamKeeper{byNode: map[string]map[string]*remoteStream{}}
}

func (k *streamKeeper) add(s *remoteStream) {
	k.mu.Lock()
	defer k.mu.Unlock()
	m := k.byNode[s.identity.NodeID]
	if m == nil {
		m = map[string]*remoteStream{}
		k.byNode[s.identity.NodeID] = m
	}
	m[s.id] = s
}

func (k *streamKeeper) remove(s *remoteStream) {
	k.mu.Lock()
	defer k.mu.Unlock()
	m := k.byNode[s.identity.NodeID]
	delete(m, s.id)
	if len(m) == 0 {
		delete(k.byNode, s.identity.NodeID)
	}
}

func (k *streamKeeper) get(nodeID, id string) *remoteStream {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.byNode[nodeID][id]
}

func (k *streamKeeper) of(nodeID string) []*remoteStream {
	k.mu.Lock()
	defer k.mu.Unlock()
	out := make([]*remoteStream, 0, len(k.byNode[nodeID]))
	for _, s := range k.byNode[nodeID] {
		out = append(out, s)
	}
	return out
}

func (k *streamKeeper) notify(nodeID string, held bool, until time.Time) {
	k.mu.Lock()
	fn := k.onHeld
	k.mu.Unlock()
	if fn != nil {
		fn(nodeID, held, until)
	}
}

func (k *streamKeeper) notifyLost(nodeID string, err error) {
	k.mu.Lock()
	fn := k.onLost
	k.mu.Unlock()
	if fn != nil {
		fn(nodeID, err)
	}
}

// offer takes the streams a connecting device may continue off their old connection and lists
// them with the last message the server has. Only the same device, workspace and credential may
// continue them; for anyone else they end here.
func (k *streamKeeper) offer(id NodeIdentity, daemon string, resumes bool, grace time.Duration) ([]*remoteStream, []StreamPosition) {
	var streams []*remoteStream
	var list []StreamPosition
	for _, s := range k.of(id.NodeID) {
		switch {
		case s.identity != id:
			s.fail(ErrDeviceRevoked)
		case !resumes || !s.link.numbered:
			s.fail(s.lostWithConnection())
		case !s.continuesOn(daemon):
			s.fail(s.lostOnDevice())
		default:
			s.hold(grace)
			select {
			case <-s.done:
				continue // it was cancelled; the device stops what it does not find in the list
			default:
			}
			streams = append(streams, s)
			list = append(list, StreamPosition{ID: s.id, Received: s.link.position()})
		}
	}
	return streams, list
}

// continuesOn reports whether daemon, a daemon process, may get this stream: the one that has it,
// or any other when nothing of it was ever sent.
func (s *remoteStream) continuesOn(daemon string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.link.unsent() {
		s.daemon = daemon
		return true
	}
	return daemon != "" && s.daemon == daemon
}

// lostWithConnection is why a stream ends that can't be continued on a new connection. A process that nobody has seen
// running was lost in its start, as when the connection just ends: whoever started it decides about another start.
func (s *remoteStream) lostWithConnection() error {
	if !s.oneShot && !s.begun.Load() {
		return errRemoteDisconnected
	}
	return ErrStreamLost
}

// lostOnDevice is why a stream the device does not run (any more) ends.
func (s *remoteStream) lostOnDevice() error {
	if s.link.unconfirmedStart() {
		return ErrOutcomeUnknown
	}
	return ErrStreamLost
}

// deviceMisses handles the device's answer that it does not run the stream. Only a start that
// never arrived is sent again.
func (s *remoteStream) deviceMisses(missing string) {
	if missing != streamNeverSeen || !s.link.unconfirmedStart() || !s.link.peerAt(0) {
		s.fail(s.lostOnDevice())
	}
}

// endOthers ends the waiting streams of a device that its new connection does not continue.
func (k *streamKeeper) endOthers(nodeID string, continued []*remoteStream) {
	for _, s := range k.of(nodeID) {
		if away, _ := s.link.detached(); away && !slices.Contains(continued, s) {
			s.fail(ErrStreamLost)
		}
	}
}

// end finishes every stream of a device.
func (k *streamKeeper) end(nodeID string, err error) {
	for _, s := range k.of(nodeID) {
		s.fail(err)
	}
}

// openStream registers a new stream on this connection.
func (n *RemoteDaemonNode) openStream(oneShot bool) (*remoteStream, error) {
	st := &remoteStream{
		id:       uuid.NewString(),
		identity: n.identity,
		keeper:   n.keeper,
		daemon:   n.daemon,
		oneShot:  oneShot,
		stdout:   newAsyncPipe(),
		stderr:   newAsyncPipe(),
		started:  make(chan error, 1),
		done:     make(chan struct{}),
	}
	st.link = newStreamLink(st.id, n.resumes, n)
	st.stdout.drained, st.stderr.drained = st.confirmIfRoom, st.confirmIfRoom
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed || n.superseded {
		return nil, target.ErrNeverSent
	}
	n.keeper.add(st)
	go st.link.run()
	return st, nil
}

// releaseStreams runs when this connection ends: its streams wait for the device (hold), or end
// with err. It returns how many were kept and how many ended.
func (n *RemoteDaemonNode) releaseStreams(hold bool, err error) (kept, ended int) {
	for _, s := range n.keeper.of(n.identity.NodeID) {
		if !s.link.on(n) {
			// A failed write already detached it, or another connection has it.
			if away, _ := s.link.detached(); !away {
				continue
			}
		}
		if hold && s.link.numbered {
			s.hold(n.grace)
			kept++
			continue
		}
		s.fail(err)
		ended++
	}
	if hold && n.resumes {
		n.keeper.notify(n.identity.NodeID, true, time.Now().Add(n.grace))
	}
	return kept, ended
}

// handleStreamFrame handles a frame that belongs to a stream; false means it doesn't.
func (n *RemoteDaemonNode) handleStreamFrame(f Frame) bool {
	switch f.Type {
	case FrameExecStreamStarted, FrameExecStreamStdout, FrameExecStreamStderr, FrameExecStreamExit, FrameExecStreamAck, FrameExecStreamStdinFailed, FrameExecOnceResult:
		if f.Type == FrameExecOnceResult && f.Seq == 0 {
			return false // the reply to a plain node.exec_once
		}
	case FrameError:
		if f.Seq == 0 && n.keeper.get(n.identity.NodeID, f.ID) == nil {
			return false
		}
	default:
		return false
	}
	st := n.keeper.get(n.identity.NodeID, f.ID)
	if st == nil {
		n.dismissStream(f)
		return true
	}
	st.recvMu.Lock()
	defer st.recvMu.Unlock()
	if !st.link.on(n) {
		return true // continued on a newer connection
	}
	if f.Type == FrameExecStreamAck {
		var ack StreamAckPayload
		if len(f.Payload) > 0 {
			_ = json.Unmarshal(f.Payload, &ack)
		}
		if ack.Missing != "" || (f.Seq == 0 && !st.link.unsent()) {
			st.deviceMisses(ack.Missing)
		} else if !st.link.peerAt(f.Seq) {
			st.fail(ErrStreamLost)
		}
		return true
	}
	fresh, err := st.link.accept(f.Seq)
	if err != nil {
		n.lost(err)
		return true
	}
	if !fresh {
		return true
	}
	switch f.Type {
	case FrameExecStreamStarted:
		st.begun.Store(true)
		st.reply(nil)
	case FrameError:
		err := errors.New(f.Error)
		st.reply(err)
		st.finish(err)
		return true
	case FrameExecStreamStdout, FrameExecStreamStderr:
		pipe := st.stdout
		if f.Type == FrameExecStreamStderr {
			pipe = st.stderr
		}
		var chunk StreamChunkPayload
		if json.Unmarshal(f.Payload, &chunk) == nil {
			pipe.push(chunk.Data)
			if chunk.EOF {
				pipe.closeWithError(nil)
			}
		}
	case FrameExecStreamStdinFailed:
		st.link.refuse(errInputNotTaken)
	case FrameExecOnceResult:
		var out ExecOnceResultPayload
		if err := json.Unmarshal(f.Payload, &out); err != nil {
			st.finish(fmt.Errorf("decode exec_once response: %w", err))
			return true
		}
		st.result = &out.Result
		if out.TimedOut {
			st.finish(context.DeadlineExceeded)
			return true
		}
		st.finish(nil)
		return true
	case FrameExecStreamExit:
		st.end(readExit(f.Payload))
		return true
	}
	st.confirmIfRoom()
	return true
}

// dismissStream answers a frame of a stream that already ended here (its turn was stopped or its
// command timed out): the device may forget the message, and stops the process if it still runs.
func (n *RemoteDaemonNode) dismissStream(f Frame) {
	if !n.resumes {
		return
	}
	switch f.Type {
	case FrameExecStreamExit, FrameExecOnceResult, FrameError:
	default:
		_ = n.writeFrame(Frame{ID: f.ID, Type: FrameExecStreamCancel})
	}
	if f.Type != FrameExecStreamAck {
		_ = n.writeFrame(Frame{ID: f.ID, Type: FrameExecStreamAck, Seq: f.Seq})
	}
}

func (s *remoteStream) reply(err error) {
	select {
	case s.started <- err:
	default:
	}
}

// waitStarted waits for the device to start the process. The time the device is away or silent does not count.
// While it is away the start waits with the stream, and it is sent again only if it never arrived. On an older
// device the stream ends with its connection (target.ErrConnectionLost), and nobody knows whether it arrived.
func (s *remoteStream) waitStarted(ctx context.Context, timing nodeTiming) error {
	ask := time.NewTimer(timing.startAsk)
	defer ask.Stop()
	answered := make(chan bool, 1)
	var there time.Duration
	for {
		select {
		case err := <-s.started:
			return err
		case <-s.done:
			select {
			case err := <-s.started:
				return err // it ran and exited before anyone looked
			default:
			}
			if s.err != nil {
				return s.err
			}
			return errRemoteDisconnected
		case <-ctx.Done():
			s.cancel()
			return ctx.Err()
		case <-ask.C:
			go func() { answered <- s.connectionAnswers(ctx) }()
		case yes := <-answered:
			if yes {
				there += timing.startAsk
			}
			if there >= timing.startLimit {
				s.cancel()
				return context.DeadlineExceeded
			}
			ask.Reset(timing.startAsk)
		}
	}
}
