package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const (
	defaultRPCTimeout    = 30 * time.Second
	heartbeatInterval    = 20 * time.Second
	wsWriteTimeout       = 10 * time.Second
	maxAsyncPipeBufBytes = 16 << 20 // 16 MiB safety cap per stream pipe
)

// asyncPipe is a non-blocking-write, blocking-read io.ReadCloser so the WebSocket
// readLoop never deadlocks when a caller ignores stderr or reads slowly.
type asyncPipe struct {
	mu     sync.Mutex
	cond   *sync.Cond
	buf    bytes.Buffer
	closed bool
	err    error
}

func newAsyncPipe() *asyncPipe {
	p := &asyncPipe{}
	p.cond = sync.NewCond(&p.mu)
	return p
}

func (p *asyncPipe) push(data []byte) {
	if len(data) == 0 {
		return
	}
	p.mu.Lock()
	if !p.closed {
		if p.buf.Len()+len(data) <= maxAsyncPipeBufBytes {
			_, _ = p.buf.Write(data)
		} else if remain := maxAsyncPipeBufBytes - p.buf.Len(); remain > 0 {
			_, _ = p.buf.Write(data[:remain])
		}
		p.cond.Broadcast()
	}
	p.mu.Unlock()
}

func (p *asyncPipe) closeWithError(err error) {
	p.mu.Lock()
	if !p.closed {
		p.closed = true
		p.err = err
		p.cond.Broadcast()
	}
	p.mu.Unlock()
}

func (p *asyncPipe) Read(dst []byte) (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for p.buf.Len() == 0 && !p.closed {
		p.cond.Wait()
	}
	if p.buf.Len() > 0 {
		return p.buf.Read(dst)
	}
	if p.err != nil {
		return 0, p.err
	}
	return 0, io.EOF
}

func (p *asyncPipe) Close() error {
	p.closeWithError(io.ErrClosedPipe)
	return nil
}

type remoteStream struct {
	id     string
	stdout *asyncPipe
	stderr *asyncPipe
	done   chan error
	once   sync.Once
}

func (s *remoteStream) finish(err error) {
	s.once.Do(func() {
		s.stdout.closeWithError(nil)
		s.stderr.closeWithError(nil)
		s.done <- err
		close(s.done)
	})
}

type remoteStdinWriter struct {
	node     *RemoteDaemonNode
	streamID string
	mu       sync.Mutex
	closed   bool
}

func (w *remoteStdinWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return 0, io.ErrClosedPipe
	}
	cp := append([]byte(nil), p...)
	f, err := marshalFrame(w.streamID, FrameExecStreamStdin, StreamChunkPayload{Data: cp}, "")
	if err != nil {
		return 0, err
	}
	if err := w.node.writeFrame(f); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (w *remoteStdinWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	f, err := marshalFrame(w.streamID, FrameExecStreamStdin, StreamChunkPayload{EOF: true}, "")
	if err != nil {
		return err
	}
	return w.node.writeFrame(f)
}

// RemoteDaemonNode implements NodeRuntime over a WebSocket tunnel to ton618-daemon.
type RemoteDaemonNode struct {
	conn *websocket.Conn

	infoMu sync.RWMutex
	info   protocol.NodeInfo

	writeMu sync.Mutex

	mu       sync.Mutex
	pending  map[string]chan Frame
	streams  map[string]*remoteStream
	closed   bool
	doneCh   chan struct{}
	closeOne sync.Once

	onDisconnect func(nodeID string)

	frameHandler func(Frame) (any, error)
}

// setFrameHandler installs the handler for unsolicited daemon frames (metrics, events,
// credential requests).
func (n *RemoteDaemonNode) setFrameHandler(fh func(Frame) (any, error)) {
	n.mu.Lock()
	n.frameHandler = fh
	n.mu.Unlock()
}

func (n *RemoteDaemonNode) handleUnsolicited(f Frame) {
	n.mu.Lock()
	fh := n.frameHandler
	n.mu.Unlock()
	if fh == nil {
		return
	}
	reply, err := fh(f)
	// Only request/response frames get a reply.
	if !isRequestFrame(f.Type) {
		return
	}
	resultType := f.Type + ".result"
	if err != nil {
		_ = n.writeFrame(Frame{ID: f.ID, Type: resultType, Error: err.Error()})
		return
	}
	out, mErr := marshalFrame(f.ID, resultType, reply, "")
	if mErr != nil {
		_ = n.writeFrame(Frame{ID: f.ID, Type: resultType, Error: mErr.Error()})
		return
	}
	_ = n.writeFrame(out)
}

// NewRemoteDaemonNode attaches a live WebSocket connection to a RemoteDaemonNode runtime.
func NewRemoteDaemonNode(conn *websocket.Conn, info protocol.NodeInfo, onDisconnect func(nodeID string)) *RemoteDaemonNode {
	info.Status = protocol.NodeStatusOnline
	info.LastSeenAt = time.Now().UTC().Format(time.RFC3339Nano)

	n := &RemoteDaemonNode{
		conn:         conn,
		info:         info,
		pending:      make(map[string]chan Frame),
		streams:      make(map[string]*remoteStream),
		doneCh:       make(chan struct{}),
		onDisconnect: onDisconnect,
	}
	go n.readLoop()
	go n.heartbeatLoop()
	return n
}

func (n *RemoteDaemonNode) Info() protocol.NodeInfo {
	n.infoMu.RLock()
	defer n.infoMu.RUnlock()
	return n.info
}

// Done returns a channel that closes when the WebSocket tunnel disconnects.
func (n *RemoteDaemonNode) Done() <-chan struct{} {
	return n.doneCh
}

// Close closes the underlying WebSocket tunnel and fails all in-flight RPCs/streams.
func (n *RemoteDaemonNode) Close() error {
	var closeErr error
	n.closeOne.Do(func() {
		n.infoMu.Lock()
		n.info.Status = protocol.NodeStatusOffline
		n.infoMu.Unlock()

		n.mu.Lock()
		n.closed = true
		pending := n.pending
		n.pending = make(map[string]chan Frame)
		streams := n.streams
		n.streams = make(map[string]*remoteStream)
		n.mu.Unlock()

		for _, ch := range pending {
			select {
			case ch <- Frame{Type: FrameError, Error: "remote daemon disconnected"}:
			default:
			}
			close(ch)
		}
		for _, st := range streams {
			st.finish(errors.New("remote daemon disconnected"))
		}

		closeErr = n.conn.Close()
		close(n.doneCh)
		if n.onDisconnect != nil {
			n.onDisconnect(n.Info().ID)
		}
	})
	return closeErr
}

func (n *RemoteDaemonNode) writeFrame(f Frame) error {
	n.writeMu.Lock()
	defer n.writeMu.Unlock()
	n.mu.Lock()
	closed := n.closed
	n.mu.Unlock()
	if closed {
		return errors.New("remote daemon disconnected")
	}
	_ = n.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	return n.conn.WriteJSON(f)
}

func (n *RemoteDaemonNode) callRPC(ctx context.Context, frameType string, payload any) (Frame, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultRPCTimeout)
		defer cancel()
	}

	reqID := uuid.NewString()
	ch := make(chan Frame, 1)

	n.mu.Lock()
	if n.closed {
		n.mu.Unlock()
		return Frame{}, errors.New("remote daemon disconnected")
	}
	n.pending[reqID] = ch
	n.mu.Unlock()

	defer func() {
		n.mu.Lock()
		delete(n.pending, reqID)
		n.mu.Unlock()
	}()

	f, err := marshalFrame(reqID, frameType, payload, "")
	if err != nil {
		return Frame{}, err
	}
	if err := n.writeFrame(f); err != nil {
		return Frame{}, err
	}

	select {
	case resp, ok := <-ch:
		if !ok {
			return Frame{}, errors.New("remote daemon disconnected")
		}
		if resp.Error != "" {
			return Frame{}, errors.New(resp.Error)
		}
		return resp, nil
	case <-ctx.Done():
		return Frame{}, ctx.Err()
	case <-n.doneCh:
		return Frame{}, errors.New("remote daemon disconnected")
	}
}

func (n *RemoteDaemonNode) readLoop() {
	defer func() { _ = n.Close() }()

	for {
		var f Frame
		if err := n.conn.ReadJSON(&f); err != nil {
			return
		}
		n.infoMu.Lock()
		n.info.LastSeenAt = time.Now().UTC().Format(time.RFC3339Nano)
		n.infoMu.Unlock()

		switch f.Type {
		case FramePing:
			_ = n.writeFrame(Frame{ID: f.ID, Type: FramePong})
		case FramePong:
			if f.ID != "" {
				n.deliverPending(f)
			}
		case FrameExecStreamStdout:
			var chunk StreamChunkPayload
			if err := json.Unmarshal(f.Payload, &chunk); err == nil {
				if st := n.getStream(f.ID); st != nil {
					if len(chunk.Data) > 0 {
						st.stdout.push(chunk.Data)
					}
					if chunk.EOF {
						st.stdout.closeWithError(nil)
					}
				}
			}
		case FrameExecStreamStderr:
			var chunk StreamChunkPayload
			if err := json.Unmarshal(f.Payload, &chunk); err == nil {
				if st := n.getStream(f.ID); st != nil {
					if len(chunk.Data) > 0 {
						st.stderr.push(chunk.Data)
					}
					if chunk.EOF {
						st.stderr.closeWithError(nil)
					}
				}
			}
		case FrameExecStreamExit:
			var exitPayload StreamExitPayload
			_ = json.Unmarshal(f.Payload, &exitPayload)
			n.mu.Lock()
			st := n.streams[f.ID]
			delete(n.streams, f.ID)
			n.mu.Unlock()
			if st != nil {
				var err error
				if exitPayload.Error != "" {
					err = errors.New(exitPayload.Error)
				} else if exitPayload.ExitCode != 0 {
					err = fmt.Errorf("remote command exited with code %d", exitPayload.ExitCode)
				}
				st.finish(err)
			}
		case FrameNodeMetrics, FrameNodeEvent, FrameCredential, FrameGitIdentity:
			go n.handleUnsolicited(f)
		default:
			n.deliverPending(f)
		}
	}
}

func (n *RemoteDaemonNode) deliverPending(f Frame) {
	n.mu.Lock()
	ch, ok := n.pending[f.ID]
	if ok {
		delete(n.pending, f.ID)
	}
	n.mu.Unlock()
	if ok {
		select {
		case ch <- f:
		default:
		}
	}
}

func (n *RemoteDaemonNode) getStream(id string) *remoteStream {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.streams[id]
}

func (n *RemoteDaemonNode) heartbeatLoop() {
	ticker := time.NewTicker(heartbeatInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			pingCtx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			_, err := n.callRPC(pingCtx, FramePing, nil)
			cancel()
			if err != nil {
				_ = n.Close()
				return
			}
		case <-n.doneCh:
			return
		}
	}
}

// --- NodeRuntime implementation ---

func (n *RemoteDaemonNode) Target(cfg protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	r := &remoteExecutionTarget{
		node: n,
		cfg:  cfg,
	}
	// Every command goes over the daemon tunnel; the worktree root is evaluated on the daemon's host.
	r.GitOps = target.NewGitOps(r.ExecOnce, target.WorktreeRootForKind(cfg.Kind, ""))
	return r, nil
}

func (n *RemoteDaemonNode) ReadFile(ctx context.Context, path string) ([]byte, error) {
	resp, err := n.callRPC(ctx, FrameReadFile, ReadFilePayload{Path: path})
	if err != nil {
		return nil, err
	}
	var out ReadFileResultPayload
	if err := json.Unmarshal(resp.Payload, &out); err != nil {
		return nil, fmt.Errorf("decode read_file response: %w", err)
	}
	return out.Data, nil
}

// ReadFileAbs reads an absolute path on a machine daemon (node.read_file_abs). The daemon
// only serves paths under its configured read roots (machine mode: /workspace) and refuses
// otherwise; files are capped at MaxReadFileBytes.
func (n *RemoteDaemonNode) ReadFileAbs(ctx context.Context, path string) ([]byte, error) {
	resp, err := n.callRPC(ctx, FrameReadFileAbs, ReadFilePayload{Path: path})
	if err != nil {
		return nil, err
	}
	var out ReadFileResultPayload
	if err := json.Unmarshal(resp.Payload, &out); err != nil {
		return nil, fmt.Errorf("decode read_file_abs response: %w", err)
	}
	return out.Data, nil
}

func (n *RemoteDaemonNode) HTTPGetLocal(ctx context.Context, rawURL string) ([]byte, int, error) {
	if err := ValidateLocalHTTPURL(rawURL, false); err != nil {
		return nil, 0, err
	}
	resp, err := n.callRPC(ctx, FrameHTTPGetLocal, HTTPGetLocalPayload{URL: rawURL})
	if err != nil {
		return nil, 0, err
	}
	var out HTTPGetLocalResultPayload
	if err := json.Unmarshal(resp.Payload, &out); err != nil {
		return nil, 0, fmt.Errorf("decode http_get_local response: %w", err)
	}
	return out.Body, out.StatusCode, nil
}

func (n *RemoteDaemonNode) ProxyHTTP(ctx context.Context, req ProxyHTTPRequest) (*ProxyHTTPResponse, error) {
	if err := ValidateLocalHTTPURL(req.URL, false); err != nil {
		return nil, err
	}
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 120*time.Second)
		defer cancel()
	}
	resp, err := n.callRPC(ctx, FrameHTTPProxy, req)
	if err != nil {
		return nil, err
	}
	var out ProxyHTTPResponse
	if err := json.Unmarshal(resp.Payload, &out); err != nil {
		return nil, fmt.Errorf("decode http_proxy response: %w", err)
	}
	return &out, nil
}

func (n *RemoteDaemonNode) DiscoverSSH(ctx context.Context) ([]protocol.SSHConfigHost, error) {
	resp, err := n.callRPC(ctx, FrameDiscoverSSH, nil)
	if err != nil {
		return nil, err
	}
	var out DiscoverSSHResultPayload
	if err := json.Unmarshal(resp.Payload, &out); err != nil {
		return nil, fmt.Errorf("decode discover_ssh response: %w", err)
	}
	return out.Hosts, nil
}

func (n *RemoteDaemonNode) DiscoverDocker(ctx context.Context) ([]protocol.DockerContainerInfo, error) {
	resp, err := n.callRPC(ctx, FrameDiscoverDocker, nil)
	if err != nil {
		return nil, err
	}
	var out DiscoverDockerResultPayload
	if err := json.Unmarshal(resp.Payload, &out); err != nil {
		return nil, fmt.Errorf("decode discover_docker response: %w", err)
	}
	return out.Containers, nil
}

// remoteExecutionTarget proxies target.ExecutionTarget operations over a RemoteDaemonNode tunnel.
type remoteExecutionTarget struct {
	target.GitOps
	node *RemoteDaemonNode
	cfg  protocol.ExecutionTarget
}

func (r *remoteExecutionTarget) Kind() string {
	if r.cfg.Kind == "" {
		return string(protocol.TargetKindLocal)
	}
	return string(r.cfg.Kind)
}

func (r *remoteExecutionTarget) CheckHealth(ctx context.Context) target.HealthStatus {
	start := time.Now()
	res, err := r.ExecOnce(ctx, target.ExecRequest{
		Command: "echo ok",
		Shell:   true,
		Timeout: 8 * time.Second,
	})
	latency := time.Since(start).Milliseconds()
	if err != nil || res == nil || res.ExitCode != 0 {
		msg := "remote target unhealthy"
		if err != nil {
			msg = err.Error()
		} else if res != nil && res.Stderr != "" {
			msg = res.Stderr
		}
		return target.HealthStatus{
			Healthy:   false,
			LatencyMS: latency,
			Message:   msg,
			CheckedAt: time.Now().UTC(),
		}
	}
	return target.HealthStatus{
		Healthy:   true,
		LatencyMS: latency,
		Message:   "remote daemon target ready",
		CheckedAt: time.Now().UTC(),
	}
}

func (r *remoteExecutionTarget) ExecOnce(ctx context.Context, req target.ExecRequest) (*target.ExecResult, error) {
	if req.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, req.Timeout+5*time.Second)
		defer cancel()
	}
	resp, err := r.node.callRPC(ctx, FrameExecOnce, ExecOncePayload{
		Target:  r.cfg,
		Request: req,
	})
	if err != nil {
		return nil, err
	}
	var out ExecOnceResultPayload
	if err := json.Unmarshal(resp.Payload, &out); err != nil {
		return nil, fmt.Errorf("decode exec_once response: %w", err)
	}
	return &out.Result, nil
}

func (r *remoteExecutionTarget) ExecStream(ctx context.Context, req target.ExecRequest) (*target.StreamProcess, error) {
	streamID := uuid.NewString()
	st := &remoteStream{
		id:     streamID,
		stdout: newAsyncPipe(),
		stderr: newAsyncPipe(),
		done:   make(chan error, 1),
	}

	ackCh := make(chan Frame, 1)
	r.node.mu.Lock()
	if r.node.closed {
		r.node.mu.Unlock()
		return nil, errors.New("remote daemon disconnected")
	}
	r.node.streams[streamID] = st
	r.node.pending[streamID] = ackCh
	r.node.mu.Unlock()

	f, err := marshalFrame(streamID, FrameExecStreamStart, ExecStreamStartPayload{
		Target:  r.cfg,
		Request: req,
	}, "")
	if err != nil {
		r.cleanupStream(streamID)
		return nil, err
	}
	if err := r.node.writeFrame(f); err != nil {
		r.cleanupStream(streamID)
		return nil, err
	}

	startCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	select {
	case ack, ok := <-ackCh:
		if !ok {
			r.cleanupStream(streamID)
			return nil, errors.New("remote daemon disconnected while starting stream")
		}
		if ack.Error != "" {
			r.cleanupStream(streamID)
			return nil, errors.New(ack.Error)
		}
	case <-startCtx.Done():
		r.cleanupStream(streamID)
		return nil, startCtx.Err()
	case <-r.node.doneCh:
		r.cleanupStream(streamID)
		return nil, errors.New("remote daemon disconnected")
	}

	stdin := &remoteStdinWriter{node: r.node, streamID: streamID}

	stopWatch := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = r.node.writeFrame(Frame{ID: streamID, Type: FrameExecStreamCancel})
		case <-stopWatch:
		case <-r.node.doneCh:
		}
	}()

	waitFn := func() error {
		err := <-st.done
		close(stopWatch)
		return err
	}
	cancelFn := func() error {
		_ = stdin.Close()
		return r.node.writeFrame(Frame{ID: streamID, Type: FrameExecStreamCancel})
	}

	return target.NewStreamProcess(st.stdout, st.stderr, stdin, waitFn, cancelFn), nil
}

func (r *remoteExecutionTarget) cleanupStream(streamID string) {
	r.node.mu.Lock()
	delete(r.node.streams, streamID)
	delete(r.node.pending, streamID)
	r.node.mu.Unlock()
}

func (r *remoteExecutionTarget) ProbeHarnesses(ctx context.Context) map[protocol.HarnessID]protocol.HarnessProbeInfo {
	return target.ProbeHarnessesViaExec(ctx, r.ExecOnce)
}

func (r *remoteExecutionTarget) ListFiles(ctx context.Context, cwd, query string, limit int) ([]string, error) {
	return target.ListFilesViaExec(ctx, r.ExecOnce, cwd, query, limit)
}

func (r *remoteExecutionTarget) ListDirs(ctx context.Context, query string, limit int) ([]protocol.DirEntry, error) {
	return target.ListDirsViaExec(ctx, r.ExecOnce, query, limit)
}

func (r *remoteExecutionTarget) ListBranches(ctx context.Context, cwd string) (*protocol.BranchList, error) {
	return target.ListBranchesViaExec(ctx, r.ExecOnce, cwd)
}

func (r *remoteExecutionTarget) GitStatusAndDiff(ctx context.Context, cwd string) (*protocol.GitStatusAndDiff, error) {
	return target.GitStatusAndDiffViaExec(ctx, r.ExecOnce, cwd)
}
