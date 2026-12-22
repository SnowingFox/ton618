package node

import (
	"context"
	"encoding/json"
	"errors"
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
	// serverID is the server process that owns the stream.
	serverID string
	link     *streamLink

	mu        sync.Mutex
	proc      *target.StreamProcess // nil until started
	stopped   bool
	graceStop *time.Timer

	inputMu   sync.Mutex
	inputCond *sync.Cond
	input     []Frame
	inputDone bool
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
	if p != nil {
		_ = p.Cancel()
	}
}

func (st *daemonStream) queueInput(f Frame) {
	st.inputMu.Lock()
	st.input = append(st.input, f)
	st.inputCond.Signal()
	st.inputMu.Unlock()
}

func (st *daemonStream) endInput() {
	st.inputMu.Lock()
	st.inputDone = true
	st.inputCond.Signal()
	st.inputMu.Unlock()
}

// writeInput feeds the process its input in order. It runs in its own goroutine: a process that
// does not read must never keep the daemon from reading its socket (it would miss the server's
// heartbeat and lose the connection).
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

		var chunk StreamChunkPayload
		if f.Type == FrameExecStreamStdin && stdin != nil && json.Unmarshal(f.Payload, &chunk) == nil {
			if len(chunk.Data) > 0 {
				_, _ = stdin.Write(chunk.Data)
			}
			if chunk.EOF {
				_ = stdin.Close()
			}
		}
		st.link.handled(f.Seq)
	}
}

// startStream registers the stream right away (dispatch calls it in order), then starts the
// process in the background.
func (s *daemonSession) startStream(f Frame) {
	c := s.client
	numbered := s.resumes && f.Seq > 0
	st := &daemonStream{id: f.ID, serverID: s.serverID, link: newStreamLink(f.ID, numbered, s)}
	st.inputCond = sync.NewCond(&st.inputMu)
	c.streamMu.Lock()
	if _, dup := c.streams[f.ID]; dup {
		c.streamMu.Unlock()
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
		for {
			n, readErr := r.Read(buf)
			if n > 0 {
				st.send(frameType, StreamChunkPayload{Data: append([]byte(nil), buf[:n]...)}, n)
			}
			if readErr != nil {
				st.send(frameType, StreamChunkPayload{EOF: true}, 0)
				return
			}
		}
	}
	go forward(proc.Stdout, FrameExecStreamStdout)
	go forward(proc.Stderr, FrameExecStreamStderr)

	waitErr := proc.Wait()
	pipes.Wait() // all output goes out before the exit
	exit := StreamExitPayload{}
	if waitErr != nil {
		exit.ExitCode = 1
		exit.Error = waitErr.Error()
	}
	st.send(FrameExecStreamExit, exit, 0)
	// The result counts as work until the server has it, so an update never restarts the daemon
	// between the end of a process and its delivery.
	st.link.waitConfirmed()
}

// maxResultFrameBytes keeps a one-shot result below the server's read limit (nodeWSReadLimit).
const maxResultFrameBytes = 12 << 20

// runOnce runs a command to its end and sends its result. The cancel frame (or stop) ends it.
func (s *daemonSession) runOnce(ctx context.Context, st *daemonStream, tgt target.ExecutionTarget, req target.ExecRequest) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	st.setProc(target.NewStreamProcess(nil, nil, nil, nil, func() error { cancel(); return nil }))
	go st.writeInput(nil)
	defer st.endInput()
	res, err := tgt.ExecOnce(ctx, req)
	if err != nil && res == nil {
		_ = st.link.push(Frame{ID: st.id, Type: FrameError, Error: err.Error()}, 0, false)
	} else {
		out := ExecOnceResultPayload{}
		if res != nil {
			out.Result = *res
		}
		if f, err := marshalFrame(st.id, FrameExecOnceResult, out, ""); err == nil && len(f.Payload) <= maxResultFrameBytes {
			_ = st.link.push(f, len(f.Payload), true)
		} else {
			// Never send a frame the server refuses: it closes the connection, and the frame
			// would be sent again on every new one.
			_ = st.link.push(Frame{ID: st.id, Type: FrameError, Error: "the command's output is too large"}, 0, false)
		}
	}
	st.link.waitConfirmed()
}

// send queues output for the server, waiting while too much is unconfirmed. After stop it does
// nothing, so the pipes keep draining and the process can exit.
func (st *daemonStream) send(frameType string, payload any, size int) {
	f, err := marshalFrame(st.id, frameType, payload, "")
	if err == nil {
		_ = st.link.push(f, size, true)
	}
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
	if f.Type == FrameExecStreamAck {
		st.link.peerAt(f.Seq)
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
	if f.Type == FrameExecStreamCancel {
		// At once, even while earlier input waits for the process to read it.
		st.mu.Lock()
		st.stopped = true
		p := st.proc
		st.mu.Unlock()
		if p != nil {
			go func() { _ = p.Cancel() }()
		}
	}
	st.queueInput(f)
}

func (c *DaemonClient) forgetStream(st *daemonStream) {
	st.mu.Lock()
	if st.graceStop != nil {
		st.graceStop.Stop()
	}
	st.mu.Unlock()
	st.link.close()
	c.streamMu.Lock()
	if c.streams[st.id] == st {
		delete(c.streams, st.id)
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
		return st.link.on(s) || (st.serverID == s.serverID && isDetached(st))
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
	for _, st := range c.streamsWhere(func(st *daemonStream) bool { return st.serverID == s.serverID }) {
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
		resumed++
	}
	for id := range held {
		// Not here: the start never arrived (the server sends it again), or the process is gone or
		// was just given up (the server ends the stream).
		_ = s.writeFrame(Frame{ID: id, Type: FrameExecStreamAck})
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
		if st.serverID == current || !isDetached(st) || c.resuming[st.serverID] {
			continue
		}
		c.resuming[st.serverID] = true
		go c.resumeOn(ctx, st.serverID)
	}
}

func (c *DaemonClient) resumeOn(ctx context.Context, serverID string) {
	theirs := func(st *daemonStream) bool { return st.serverID == serverID && isDetached(st) }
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
			c.cfg.Logger.Printf("the server that started them is gone; stopping its processes")
			stopStreams(c.streamsWhere(theirs))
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
