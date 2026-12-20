package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const (
	defaultRPCTimeout        = 30 * time.Second
	heartbeatInterval        = 20 * time.Second
	wsWriteTimeout           = 10 * time.Second
	maxAsyncPipeBufBytes     = 16 << 20 // 16 MiB safety cap per stream pipe
	nodeRegisterReadLimit    = 1 << 20  // 1 MiB max pre-auth node.register frame
	nodeWSReadLimit          = 16 << 20 // 16 MiB max authenticated /ws/nodes frame
	maxConcurrentUnsolicited = 16       // max concurrent unsolicited frame handlers per node
	maxConcurrentBusyReplies = 16       // max concurrent overload error replies per node
)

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

	mu           sync.Mutex
	pending      map[string]chan Frame
	streams      map[string]*remoteStream
	ptys         map[string]*remotePTY
	proxyStreams map[string]*proxyStream
	closed       bool
	started      bool
	doneCh       chan struct{}
	closeOne     sync.Once

	onDisconnect func(*RemoteDaemonNode)

	frameHandler   func(Frame) (any, error)
	unsolicitedSem chan struct{}
	busyReplySem   chan struct{}
}

// Start launches the read and heartbeat goroutines after the caller has registered this node.
func (n *RemoteDaemonNode) Start() {
	n.mu.Lock()
	if n.closed || n.started {
		n.mu.Unlock()
		return
	}
	n.started = true
	n.mu.Unlock()
	go n.readLoop()
	go n.heartbeatLoop()
}

func (n *RemoteDaemonNode) handleUnsolicited(f Frame) {
	if n.frameHandler == nil {
		return
	}
	reply, err := n.frameHandler(f)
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

func (n *RemoteDaemonNode) dispatchUnsolicited(f Frame) {
	if n.frameHandler == nil {
		return
	}
	select {
	case n.unsolicitedSem <- struct{}{}:
		go func() {
			defer func() { <-n.unsolicitedSem }()
			n.handleUnsolicited(f)
		}()
	default:
		// Never block readLoop when unsolicited handlers are saturated.
		// For request/response frames, fail fast via the bounded reply pool.
		if isRequestFrame(f.Type) {
			select {
			case n.busyReplySem <- struct{}{}:
				go func(id, typ string) {
					defer func() { <-n.busyReplySem }()
					_ = n.writeFrame(Frame{ID: id, Type: typ + ".result", Error: "too many concurrent node requests"})
				}(f.ID, f.Type)
			default:
			}
		}
	}
}

// NewRemoteDaemonNode attaches a live WebSocket connection to a RemoteDaemonNode runtime.
// Callers register the node (and any replacement cleanup) before invoking Start() so early
// disconnects or immediate frames (e.g. boot.ready) never race with registration.
func NewRemoteDaemonNode(conn *websocket.Conn, info protocol.NodeInfo, frameHandler func(Frame) (any, error), onDisconnect func(*RemoteDaemonNode)) *RemoteDaemonNode {
	if conn != nil {
		conn.SetReadLimit(nodeWSReadLimit)
	}
	info.Status = protocol.NodeStatusOnline
	info.LastSeenAt = time.Now().UTC().Format(time.RFC3339Nano)

	return &RemoteDaemonNode{
		conn:           conn,
		info:           info,
		pending:        make(map[string]chan Frame),
		streams:        make(map[string]*remoteStream),
		ptys:           make(map[string]*remotePTY),
		proxyStreams:   make(map[string]*proxyStream),
		doneCh:         make(chan struct{}),
		frameHandler:   frameHandler,
		unsolicitedSem: make(chan struct{}, maxConcurrentUnsolicited),
		busyReplySem:   make(chan struct{}, maxConcurrentBusyReplies),
		onDisconnect:   onDisconnect,
	}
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
		ptys := n.ptys
		n.ptys = make(map[string]*remotePTY)
		proxyStreams := n.proxyStreams
		n.proxyStreams = make(map[string]*proxyStream)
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
		n.closeAllPTYs(ptys)
		for _, ps := range proxyStreams {
			ps.abort(errors.New("remote daemon disconnected"))
		}

		closeErr = n.conn.Close()
		close(n.doneCh)
		if n.onDisconnect != nil {
			n.onDisconnect(n)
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

// Call sends a request frame to the daemon and waits for its reply (an error reply is an error).
func (n *RemoteDaemonNode) Call(ctx context.Context, frameType string, payload any) (Frame, error) {
	return n.callRPC(ctx, frameType, payload)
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
		case FramePTYOutput:
			n.handlePTYOutput(f)
		case FramePTYExit:
			n.handlePTYExit(f)
		case FrameHTTPProxyHead, FrameHTTPProxyChunk, FrameHTTPProxyEnd, FrameHTTPProxyResult:
			n.deliverProxyStream(f)
		case FrameNodeMetrics, FrameNodeEvent, FrameCredential, FrameGitIdentity:
			n.dispatchUnsolicited(f)
		default:
			if !n.deliverPending(f) {
				n.deliverProxyStream(f)
			}
		}
	}
}

func (n *RemoteDaemonNode) deliverPending(f Frame) bool {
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
	return ok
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

// CloudSync invokes node.cloud_sync (TON-213) on the connected daemon.
func (n *RemoteDaemonNode) CloudSync(ctx context.Context, req cloudsync.Request) (cloudsync.Response, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		timeout := 60 * time.Second
		if req.Action == "pack" || req.Action == "finish" {
			timeout = 5 * time.Minute
		} else if req.Action == "close" {
			timeout = 10 * time.Second
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	resp, err := n.callRPC(ctx, FrameCloudSync, req)
	if err != nil {
		return cloudsync.Response{}, err
	}
	var out cloudsync.Response
	if err := json.Unmarshal(resp.Payload, &out); err != nil {
		return cloudsync.Response{}, fmt.Errorf("decode cloud_sync response: %w", err)
	}
	return out, nil
}
