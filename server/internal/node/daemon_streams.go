package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/target"
)

// daemonStream is a process the daemon runs for the server. It belongs to the daemon, not to a
// connection: when the connection is lost it keeps running for StreamGrace and continues on the
// next one (TON-374).
type daemonStream struct {
	id string
	// serverID is the server process that owns the stream, "" for a server from before TON-374;
	// handedOver: that one is gone and its successor will take the stream over. Both under
	// DaemonClient.streamMu.
	serverID    string
	startedOn   frameConn
	handedOver  bool
	released    chan struct{} // the server is done with a finished durable stream
	releaseOnce sync.Once
	link        *streamLink

	mu        sync.Mutex
	proc      *target.StreamProcess // nil until started
	stopped   bool
	failure   string   // why the daemon itself stopped the process
	tags      []string // the tagged input it got
	graceStop *time.Timer

	inputMu   sync.Mutex
	inputCond *sync.Cond
	input     []Frame
	inputSize int
	inputMax  int
	inputDone bool
}

// maxInputQueueBytes bounds the input that waits for a process. A server that resumes streams
// stops at one window; an older one can't be told to wait.
const maxInputQueueBytes = 64 << 20

// ofServer reports whether the server process with this id owns the stream. A server from before
// TON-374 has no id, and its successor after a reload looks just like it, so no id never matches.
func (st *daemonStream) ofServer(id string) bool { return id != "" && st.serverID == id }

// endsWith reports whether the stream ends with this connection: nobody can continue it on
// another one, because its server has no id to ask for.
func (st *daemonStream) endsWith(conn frameConn) bool {
	return st.serverID == "" && st.startedOn == conn
}

// setProc records the started process, or stops it when the stream was stopped meanwhile.
func (st *daemonStream) setProc(p *target.StreamProcess) {
	st.mu.Lock()
	st.proc = p
	stopped := st.stopped
	st.mu.Unlock()
	if stopped {
		go func() { _ = p.Cancel() }()
	}
}

// stop ends the process and waits until it is gone.
func (st *daemonStream) stop() {
	st.mu.Lock()
	st.stopped = true
	p := st.proc
	if st.graceStop != nil {
		st.graceStop.Stop()
	}
	st.mu.Unlock()
	st.link.close()
	st.release()
	if p != nil {
		_ = p.Cancel()
	}
}

// cancel stops the process without waiting for anything, and lets its end get through although
// nobody reads its output.
func (st *daemonStream) cancel(failure string) {
	st.mu.Lock()
	st.stopped = true
	if st.failure == "" {
		st.failure = failure
	}
	p := st.proc
	st.mu.Unlock()
	st.link.drain()
	if p != nil {
		go func() { _ = p.Cancel() }()
	}
}

func (st *daemonStream) wasStopped() (stopped bool, failure string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.stopped, st.failure
}

// queueInput reports false when the process takes its input so slowly that no more fits.
func (st *daemonStream) queueInput(f Frame) bool {
	size := len(f.Payload) + frameOverhead
	st.inputMu.Lock()
	defer st.inputMu.Unlock()
	if st.inputDone {
		return true // nobody takes it any more; it is not confirmed
	}
	if len(st.input) > 0 && st.inputSize+size > st.inputMax {
		return false
	}
	st.input = append(st.input, f)
	st.inputSize += size
	st.inputCond.Signal()
	return true
}

func (st *daemonStream) endInput() {
	st.inputMu.Lock()
	st.inputDone, st.input, st.inputSize = true, nil, 0
	st.inputCond.Signal()
	st.inputMu.Unlock()
}

// writeInput feeds the process its input in order and confirms what the process took. It runs in
// its own goroutine: a process that does not read must never keep the daemon from reading its
// socket (it would miss the server's heartbeat and lose the connection).
func (st *daemonStream) writeInput(stdin io.WriteCloser) {
	for {
		st.inputMu.Lock()
		for len(st.input) == 0 && !st.inputDone {
			st.inputCond.Wait()
		}
		if st.inputDone {
			st.inputMu.Unlock()
			return
		}
		f := st.input[0]
		st.input = st.input[1:]
		st.inputMu.Unlock()

		err := giveInput(stdin, f)
		st.inputMu.Lock()
		st.inputSize -= len(f.Payload) + frameOverhead
		st.inputMu.Unlock()
		if err != nil {
			// Neither this message nor a later one is confirmed, and none is written again: the
			// process may have taken a part of it.
			st.endInput()
			if stopped, _ := st.wasStopped(); !stopped && st.link.numbered {
				_ = st.link.push(Frame{ID: st.id, Type: FrameExecStreamStdinFailed, Error: err.Error()}, 0, false)
			}
			return
		}
		st.link.handled(f.Seq)
	}
}

func giveInput(stdin io.WriteCloser, f Frame) error {
	if stdin == nil {
		return nil // a one-shot command has its input in the request
	}
	var chunk StreamChunkPayload
	if err := json.Unmarshal(f.Payload, &chunk); err != nil {
		return err
	}
	if len(chunk.Data) > 0 {
		n, err := stdin.Write(chunk.Data)
		if err == nil && n < len(chunk.Data) {
			err = io.ErrShortWrite
		}
		if err != nil {
			return err
		}
	}
	if chunk.EOF {
		return stdin.Close()
	}
	return nil
}

func newDaemonStream(id, serverID string, numbered bool, conn frameConn) *daemonStream {
	st := &daemonStream{id: id, serverID: serverID, startedOn: conn, link: newStreamLink(id, numbered, conn), inputMax: maxInputQueueBytes, released: make(chan struct{})}
	st.inputCond = sync.NewCond(&st.inputMu)
	return st
}

// startStream registers the stream right away (dispatch calls it in order), then starts the
// process in the background.
func (s *daemonSession) startStream(f Frame) {
	c := s.client
	numbered := s.resumes && f.Seq > 0
	st := newDaemonStream(f.ID, s.serverID, numbered, s)
	if c.cfg.MaxInputQueue > 0 {
		st.inputMax = c.cfg.MaxInputQueue
	}
	c.streamMu.Lock()
	if _, dup := c.streams[f.ID]; dup {
		c.streamMu.Unlock()
		return // it runs, or its result waits to be confirmed: the link sends that
	}
	if _, ran := c.past[f.ID]; ran {
		c.streamMu.Unlock()
		s.answerMissing(f.ID)
		return
	}
	c.streams[f.ID] = st
	c.streamMu.Unlock()
	_, _ = st.link.accept(f.Seq)
	// Confirmed before it runs: the server must never send a start again that may have run.
	st.link.handled(f.Seq)
	go st.link.run()
	go s.runStream(st, f)
}

func (s *daemonSession) runStream(st *daemonStream, f Frame) {
	c := s.client
	defer c.forgetStream(st)
	fail := func(err error) {
		_ = st.link.push(Frame{ID: st.id, Type: FrameError, Error: err.Error()}, 0, false)
		st.link.waitConfirmed()
	}
	var req ExecStreamStartPayload
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		fail(errors.New("invalid exec_stream.start payload: " + err.Error()))
		return
	}
	tgt, err := c.factory.Build(req.Target.config())
	if err != nil {
		fail(err)
		return
	}
	// A resumable process outlives this session; stop ends it instead of the context.
	procCtx := s.ctx
	if st.link.numbered && c.cfg.StreamGrace > 0 {
		procCtx = context.WithoutCancel(s.ctx)
	}
	if req.Once {
		s.runOnce(procCtx, st, tgt, req.Request)
		return
	}
	if req.Request.Durable && st.link.numbered && c.cfg.JournalDir != "" {
		if j, err := createStreamJournal(c.cfg.JournalDir, st.id, maxJournalBytes); err != nil {
			c.cfg.Logger.Printf("process %s has no journal, so a new server can't take it over: %v", st.id, err)
		} else {
			defer j.remove()
			st.link.keepJournal(j)
		}
	}
	proc, err := tgt.ExecStream(procCtx, req.Request)
	if err != nil {
		fail(err)
		return
	}
	st.setProc(proc)
	_ = st.link.push(Frame{ID: st.id, Type: FrameExecStreamStarted}, 0, false)
	go st.writeInput(proc.Stdin)
	defer st.endInput()

	var pipes sync.WaitGroup
	pipes.Add(2)
	forward := func(r io.ReadCloser, frameType string) {
		defer pipes.Done()
		defer r.Close()
		buf := make([]byte, 16*1024)
		cut := 0
		for {
			n, readErr := r.Read(buf)
			if n > 0 {
				if cut > 0 || errors.Is(st.send(frameType, StreamChunkPayload{Data: append([]byte(nil), buf[:n]...)}, n, true), errOutputCut) {
					cut += n
				}
			}
			if readErr != nil {
				last := StreamChunkPayload{EOF: true}
				if cut > 0 {
					last.Data = []byte(cutNote(cut))
				}
				_ = st.send(frameType, last, len(last.Data), false)
				return
			}
		}
	}
	go forward(proc.Stdout, FrameExecStreamStdout)
	go forward(proc.Stderr, FrameExecStreamStderr)

	waitErr := proc.Wait()
	// All output goes out before the exit. A stopped process may have left something behind that
	// keeps its output open; its end must not wait for that.
	drained := make(chan struct{})
	go func() { pipes.Wait(); close(drained) }()
	for open := true; open; {
		select {
		case <-drained:
			open = false
		case <-time.After(stoppedOutputWait):
			if stopped, _ := st.wasStopped(); stopped {
				_ = proc.Stdout.Close()
				_ = proc.Stderr.Close()
				<-drained
				open = false
			}
		}
	}
	exit := StreamExitPayload{}
	if waitErr != nil {
		exit.ExitCode = 1
		exit.Error = waitErr.Error()
	}
	if _, failure := st.wasStopped(); failure != "" {
		exit.ExitCode, exit.Error = 1, failure
	}
	_ = st.send(FrameExecStreamExit, exit, 0, false)
	// The result counts as work until the server has it, so an update never restarts the daemon
	// between the end of a process and its delivery.
	st.link.waitConfirmed()
	st.waitReleased()
}

// stoppedOutputWait is how long a stopped process's output may stay open after its exit.
const stoppedOutputWait = 2 * time.Second

// maxResultFrameBytes keeps a one-shot result below the server's read limit (nodeWSReadLimit).
const maxResultFrameBytes = 12 << 20

// runOnce runs a command to its end and sends its result. The cancel frame (or stop) ends it, or
// its own time limit, which counts here so that a lost connection does not use it up.
func (s *daemonSession) runOnce(ctx context.Context, st *daemonStream, tgt target.ExecutionTarget, req target.ExecRequest) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	st.setProc(target.NewStreamProcess(nil, nil, nil, nil, func() error { cancel(); return nil }))
	res, err := tgt.ExecOnce(ctx, req)
	out := ExecOnceResultPayload{TimedOut: errors.Is(err, context.DeadlineExceeded)}
	if err != nil && res == nil && !out.TimedOut {
		_ = st.link.push(Frame{ID: st.id, Type: FrameError, Error: err.Error()}, 0, false)
	} else {
		if res != nil {
			out.Result = *res
		}
		if f, err := marshalFrame(st.id, FrameExecOnceResult, out, ""); err == nil && len(f.Payload) <= maxResultFrameBytes {
			_ = st.link.push(f, len(f.Payload), false)
		} else {
			// Never send a frame the server refuses: it closes the connection, and the frame
			// would be sent again on every new one.
			_ = st.link.push(Frame{ID: st.id, Type: FrameError, Error: "the command's output is too large"}, 0, false)
		}
	}
	st.link.waitConfirmed()
}

// send queues output for the server. With wait it blocks while too much is unconfirmed; after a
// cancel it returns errOutputCut instead, so the pipes keep draining and the process can exit.
func (st *daemonStream) send(frameType string, payload any, size int, wait bool) error {
	f, err := marshalFrame(st.id, frameType, payload, "")
	if err != nil {
		return err
	}
	return st.link.push(f, size, wait)
}

// handleStreamFrame handles input, cancel and confirmations for a running stream.
func (s *daemonSession) handleStreamFrame(f Frame) {
	c := s.client
	c.streamMu.Lock()
	st := c.streams[f.ID]
	c.streamMu.Unlock()
	if st == nil || !st.link.on(s) {
		return
	}
	switch f.Type {
	case FrameExecStreamAck:
		st.link.peerAt(f.Seq)
		c.claim(st, s.serverID)
		return
	case FrameExecStreamRelease:
		st.release()
		return
	case FrameExecStreamCancel:
		st.cancel("") // at once, whatever input still waits
		return
	}
	fresh, err := st.link.accept(f.Seq)
	if err != nil {
		s.lost(err)
		return
	}
	if !fresh {
		return
	}
	st.rememberTag(f)
	if !st.queueInput(f) {
		st.endInput()
		st.cancel(fmt.Sprintf("stopped: the process did not read its input and %d MB of it were waiting", st.inputMax>>20))
	}
}

// answerMissing tells the server that a stream it knows does not run here, and whether it ever
// did: a start that may have run must not be sent again.
func (s *daemonSession) answerMissing(id string) {
	c := s.client
	c.streamMu.Lock()
	_, runs := c.streams[id]
	_, ran := c.past[id]
	c.streamMu.Unlock()
	missing := streamNeverSeen
	if runs || ran {
		missing = streamGone
	}
	if f, err := marshalFrame(id, FrameExecStreamAck, StreamAckPayload{Missing: missing}, ""); err == nil {
		_ = s.writeFrame(f)
	}
}

// The daemon remembers the ids of streams that ended, so a start that arrives twice never runs
// twice: long for one the server may still ask about, short for one it confirmed.
const (
	rememberGivenUp   = maxStreamHold + time.Hour
	rememberConfirmed = 10 * time.Minute
)

func (c *DaemonClient) rememberLocked(id string, confirmed bool) {
	now := time.Now()
	if now.Sub(c.pastSwept) > time.Minute {
		c.pastSwept = now
		for old, until := range c.past {
			if now.After(until) {
				delete(c.past, old)
			}
		}
	}
	keep := rememberGivenUp
	if confirmed {
		keep = rememberConfirmed
	}
	c.past[id] = now.Add(keep)
}

func (c *DaemonClient) forgetStream(st *daemonStream) {
	st.mu.Lock()
	if st.graceStop != nil {
		st.graceStop.Stop()
	}
	st.mu.Unlock()
	_, open := st.link.detached()
	st.link.close()
	c.streamMu.Lock()
	if c.streams[st.id] == st {
		delete(c.streams, st.id)
		if st.link.numbered {
			c.rememberLocked(st.id, open == 0)
		}
	}
	c.streamMu.Unlock()
}

func (c *DaemonClient) streamsWhere(match func(*daemonStream) bool) []*daemonStream {
	c.streamMu.Lock()
	defer c.streamMu.Unlock()
	var out []*daemonStream
	for _, st := range c.streams {
		if match(st) {
			out = append(out, st)
		}
	}
	return out
}

func isDetached(st *daemonStream) bool { yes, _ := st.link.detached(); return yes }

// stopStreams ends the given processes together and waits until they are gone.
func stopStreams(streams []*daemonStream) {
	var wg sync.WaitGroup
	for _, st := range streams {
		wg.Add(1)
		go func() { defer wg.Done(); st.stop() }()
	}
	wg.Wait()
}

// releaseStreams runs when a session ends. Its processes keep running for StreamGrace so the
// next connection can continue them; they stop at once when the server can't do that, when the
// daemon shuts down, or without a grace.
func (s *daemonSession) releaseStreams() {
	c := s.client
	mine := c.streamsWhere(func(st *daemonStream) bool {
		return st.link.on(s) || st.endsWith(s) || (st.ofServer(s.serverID) && isDetached(st))
	})
	grace := c.cfg.StreamGrace
	shuttingDown := s.parent != nil && s.parent.Err() != nil
	if !s.resumes || grace <= 0 || shuttingDown {
		stopStreams(mine)
		return
	}
	for _, st := range mine {
		st.link.detach()
		st.mu.Lock()
		if st.graceStop != nil {
			st.graceStop.Stop()
		}
		st.graceStop = time.AfterFunc(grace, func() {
			c.cfg.Logger.Printf("the server has been away for %s; stopping process %s", grace, st.id)
			st.stop()
		})
		st.mu.Unlock()
	}
	if len(mine) > 0 {
		c.cfg.Logger.Printf("%d running process(es) continue without the server for up to %s", len(mine), grace)
	}
}

// resumeStreams continues the streams the server still holds and stops the ones it gave up.
func (s *daemonSession) resumeStreams(list []StreamPosition) {
	c := s.client
	held := make(map[string]uint64, len(list))
	for _, p := range list {
		held[p.ID] = p.Received
	}
	var gone []*daemonStream
	resumed := 0
	for _, st := range c.streamsWhere(func(st *daemonStream) bool {
		_, listed := held[st.id]
		return listed || st.ofServer(s.serverID)
	}) {
		at, ok := held[st.id]
		if ok {
			st.mu.Lock()
			if st.graceStop != nil {
				st.graceStop.Stop()
				st.graceStop = nil
			}
			st.mu.Unlock()
		}
		if !ok || !st.link.attachAt(s, at) {
			gone = append(gone, st)
			continue
		}
		delete(held, st.id)
		c.claim(st, s.serverID)
		resumed++
	}
	for id := range held {
		// Not here: the start never arrived (the server sends it again), or the process is gone or
		// was just given up (the server ends the stream).
		s.answerMissing(id)
	}
	if resumed > 0 {
		c.cfg.Logger.Printf("continuing %d running process(es) on the new connection", resumed)
	}
	if len(gone) > 0 {
		c.cfg.Logger.Printf("stopping %d process(es) the server no longer waits for", len(gone))
		go stopStreams(gone)
	}
}

// resumeElsewhere looks after processes of another server generation than the current one: a
// draining server keeps its turns, so their streams go back to it (its successor passes the
// connection on, see NodeHub.SetResumeForwarder).
func (c *DaemonClient) resumeElsewhere(ctx context.Context, current string) {
	c.streamMu.Lock()
	defer c.streamMu.Unlock()
	for _, st := range c.streams {
		if st.serverID == "" || st.ofServer(current) || !isDetached(st) {
			continue
		}
		st.handedOver = false // whoever answers now decides again
		if c.resuming[st.serverID] {
			continue
		}
		c.resuming[st.serverID] = true
		go c.resumeOn(ctx, st.serverID)
	}
}

func (c *DaemonClient) resumeOn(ctx context.Context, serverID string) {
	theirs := func(st *daemonStream) bool { return st.ofServer(serverID) && !st.handedOver && isDetached(st) }
	for {
		c.streamMu.Lock()
		waiting := false
		for _, st := range c.streams {
			waiting = waiting || theirs(st)
		}
		if !waiting || ctx.Err() != nil {
			delete(c.resuming, serverID)
			c.streamMu.Unlock()
			return
		}
		c.streamMu.Unlock()
		if err := c.runSession(ctx, serverID); errors.Is(err, errUnknownServer) {
			c.serverGone(serverID, err)
			continue
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

// DetachedStreams returns how many processes run without a server connection and the output
// bytes kept for them.
func (c *DaemonClient) DetachedStreams() (streams int, bufferedBytes int) {
	for _, st := range c.streamsWhere(isDetached) {
		_, held := st.link.detached()
		streams++
		bufferedBytes += held
	}
	return streams, bufferedBytes
}

func (c *DaemonClient) killDetached() { stopStreams(c.streamsWhere(isDetached)) }
