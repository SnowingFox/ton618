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
	"time"

	"github.com/google/uuid"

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
	// ErrDeviceRevoked: the device lost its access, or its machine was stopped.
	ErrDeviceRevoked = errors.New("the device was disconnected by the server")

	errRemoteDisconnected = errors.New("remote daemon disconnected")
	errStreamCancelled    = errors.New("cancelled while the device was away")
)

// remoteStream is the server's end of a process on a device. It outlives the connection it was
// started on: while the device is away it is held, and the next connection picks it up.
type remoteStream struct {
	id       string
	identity NodeIdentity
	keeper   *streamKeeper
	link     *streamLink
	stdout   *asyncPipe
	stderr   *asyncPipe
	recvMu   sync.Mutex         // one message at a time, also while connections change
	started  chan error         // the start reply, once
	result   *target.ExecResult // of a one-shot command, set before done closes

	once sync.Once
	done chan struct{}
	err  error // set before done closes

	mu        sync.Mutex
	cancelled bool
	holdTimer *time.Timer
}

func (s *remoteStream) finish(err error) {
	s.once.Do(func() {
		s.keeper.remove(s)
		s.mu.Lock()
		if s.holdTimer != nil {
			s.holdTimer.Stop()
		}
		s.mu.Unlock()
		s.err = err
		s.link.finish()
		s.stdout.closeWithError(nil)
		s.stderr.closeWithError(nil)
		close(s.done)
	})
}

// fail ends the stream because its device is lost, and says so first: whoever runs a turn on it
// learns the reason before the process output ends.
func (s *remoteStream) fail(err error) {
	log.Printf("device %s: running process %s ended: %v", s.identity.NodeID, s.id, err)
	s.keeper.notifyLost(s.identity.NodeID, err)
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

// cancel stops the process. While the device is away the stream ends here at once; the device
// stops the process when it comes back and the server no longer lists it.
func (s *remoteStream) cancel() {
	s.mu.Lock()
	s.cancelled = true
	away, _ := s.link.detached()
	if !away {
		_ = s.link.push(Frame{ID: s.id, Type: FrameExecStreamCancel}, 0, false)
	}
	s.mu.Unlock()
	if away {
		s.finish(errStreamCancelled)
	}
}

func (s *remoteStream) wait() error {
	<-s.done
	return s.err
}

// confirmIfRoom confirms what was received unless the reader is so far behind that more output
// would not fit; the device then stops sending until the reader catches up.
func (s *remoteStream) confirmIfRoom() {
	if s.stdout.size() < streamWindowBytes {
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
func (k *streamKeeper) offer(id NodeIdentity, resumes bool, grace time.Duration) ([]*remoteStream, []StreamPosition) {
	var streams []*remoteStream
	var list []StreamPosition
	for _, s := range k.of(id.NodeID) {
		switch {
		case s.identity != id:
			s.fail(ErrDeviceRevoked)
		case !resumes || !s.link.numbered:
			s.fail(ErrStreamLost)
		default:
			s.hold(grace)
			streams = append(streams, s)
			list = append(list, StreamPosition{ID: s.id, Received: s.link.position()})
		}
	}
	return streams, list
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
func (n *RemoteDaemonNode) openStream() (*remoteStream, error) {
	st := &remoteStream{
		id:       uuid.NewString(),
		identity: n.identity,
		keeper:   n.keeper,
		stdout:   newAsyncPipe(),
		stderr:   newAsyncPipe(),
		started:  make(chan error, 1),
		done:     make(chan struct{}),
	}
	st.link = newStreamLink(st.id, n.resumes, n)
	st.stdout.drained = st.confirmIfRoom
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed || n.superseded {
		return nil, errRemoteDisconnected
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
	case FrameExecStreamStarted, FrameExecStreamStdout, FrameExecStreamStderr, FrameExecStreamExit, FrameExecStreamAck, FrameExecOnceResult:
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
		if !st.link.peerAt(f.Seq) {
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
	case FrameExecOnceResult:
		var out ExecOnceResultPayload
		if err := json.Unmarshal(f.Payload, &out); err != nil {
			st.finish(fmt.Errorf("decode exec_once response: %w", err))
			return true
		}
		st.result = &out.Result
		st.finish(nil)
		return true
	case FrameExecStreamExit:
		var exit StreamExitPayload
		_ = json.Unmarshal(f.Payload, &exit)
		var exitErr error
		if exit.Error != "" {
			exitErr = errors.New(exit.Error)
		} else if exit.ExitCode != 0 {
			exitErr = fmt.Errorf("remote command exited with code %d", exit.ExitCode)
		}
		st.finish(exitErr)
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

const streamStartTimeout = 15 * time.Second

// waitStarted waits for the device to start the process. The time the device is away does not
// count: the start is sent again when it is back.
func (s *remoteStream) waitStarted(ctx context.Context) error {
	timer := time.NewTimer(streamStartTimeout)
	defer timer.Stop()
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
		case <-timer.C:
			if away, _ := s.link.detached(); away {
				timer.Reset(streamStartTimeout)
				continue
			}
			s.cancel()
			return context.DeadlineExceeded
		}
	}
}
