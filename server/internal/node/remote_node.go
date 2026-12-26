package node

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const (
	defaultRPCTimeout        = 30 * time.Second
	wsWriteTimeout           = 10 * time.Second
	maxAsyncPipeBufBytes     = 16 << 20 // 16 MiB safety cap per stream pipe
	nodeRegisterReadLimit    = 1 << 20  // 1 MiB max pre-auth node.register frame
	MaxFrameBytes            = 16 << 20 // 16 MiB max authenticated /ws/nodes frame
	maxConcurrentUnsolicited = 16       // max concurrent unsolicited frame handlers per node
	maxConcurrentBusyReplies = 16       // max concurrent overload error replies per node
)

// nodeTiming is a hub's timing for its devices' connections. Fields, so a test can shrink them
// for its own hub only.
type nodeTiming struct {
	heartbeatEvery time.Duration
	heartbeatWait  time.Duration
	// commandLimit is for a one-shot command whose caller sets no limit.
	commandLimit time.Duration
	// A start without an answer: after startAsk the device is asked whether it is still there, and has answerWait
	// to say so (silent_connection.go). A device that is there has startLimit in all.
	startAsk, answerWait, startLimit time.Duration
}

var defaultNodeTiming = nodeTiming{heartbeatEvery: 20 * time.Second, heartbeatWait: 8 * time.Second, commandLimit: defaultRPCTimeout,
	startAsk: 3 * time.Second, answerWait: 8 * time.Second, startLimit: 15 * time.Second}

// heartbeatMisses is how many heartbeats in a row may go unanswered. One late answer (a busy
// computer, a changing network) must not cost the connection.
const heartbeatMisses = 3

// RemoteDaemonNode implements NodeRuntime over a WebSocket tunnel to ton618-daemon.
type RemoteDaemonNode struct {
	conn *websocket.Conn

	infoMu sync.RWMutex
	info   protocol.NodeInfo

	writeMu sync.Mutex

	mu           sync.Mutex
	pending      map[string]chan Frame
	ptys         map[string]*remotePTY
	proxyStreams map[string]*proxyStream
	closed       bool
	started      bool
	// superseded: a newer connection of the same device is taking over; no new streams here.
	superseded bool
	// ended: closed for good, not lost; the device is not waited for.
	ended       bool
	connectedAt time.Time

	// Streams belong to the hub's keeper, not to this connection (TON-374).
	identity NodeIdentity
	keeper   *streamKeeper
	timing   nodeTiming
	resumes  bool          // both sides continue streams after a reconnect
	daemon   string        // the daemon process on the other end (RegisterPayload.DaemonInstance)
	grace    time.Duration // how long streams wait for this device
	// successor returns the device's current connection, once it has a newer one.
	successor func() *RemoteDaemonNode

	doneCh       chan struct{}
	lastHeard    atomic.Int64 // when something last arrived (unix ns)
	sendingUntil atomic.Int64 // see noteSending (unix ns)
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
		conn.SetReadLimit(MaxFrameBytes)
	}
	info.Status = protocol.NodeStatusOnline
	info.LastSeenAt = time.Now().UTC().Format(time.RFC3339Nano)

	return &RemoteDaemonNode{
		conn:           conn,
		info:           info,
		pending:        make(map[string]chan Frame),
		keeper:         newStreamKeeper(),
		timing:         defaultNodeTiming,
		identity:       NodeIdentity{NodeID: info.ID, WorkspaceID: info.WorkspaceID},
		connectedAt:    time.Now(),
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

// SetKeepAwake tells the daemon the owner's switch (TON-473).
func (n *RemoteDaemonNode) SetKeepAwake(on bool) error {
	f, err := marshalFrame("", FrameKeepAwake, KeepAwakePayload{On: on}, "")
	if err != nil {
		return err
	}
	return n.writeFrame(f)
}

// Done returns a channel that closes when the WebSocket tunnel disconnects.
func (n *RemoteDaemonNode) Done() <-chan struct{} {
	return n.doneCh
}

// Close ends the connection and everything that runs over it, streams included.
func (n *RemoteDaemonNode) Close() error { return n.end("closed by the server", errRemoteDisconnected) }

// end closes the connection for good: its streams finish with err.
func (n *RemoteDaemonNode) end(reason string, err error) error { return n.shut(reason, false, err) }

// drop closes a lost connection: its streams wait for the device to come back. The reason is a text or an
// error; the device gets its words, the log only the kind of an error.
func (n *RemoteDaemonNode) drop(reason any) { _ = n.shut(reason, true, errRemoteDisconnected) }

func (n *RemoteDaemonNode) lost(err error) {
	if websocket.IsCloseError(err, closeDaemonStopped) {
		// It says goodbye: its processes stopped with it, so there is nothing to wait for.
		_ = n.end("the daemon on the device stopped", ErrStreamLost)
		return
	}
	n.drop(err)
}

func (n *RemoteDaemonNode) shut(reason any, hold bool, streamErr error) error {
	var closeErr error
	n.closeOne.Do(func() {
		n.infoMu.Lock()
		n.info.Status = protocol.NodeStatusOffline
		n.infoMu.Unlock()

		n.mu.Lock()
		n.closed = true
		n.ended = !hold
		pending := n.pending
		n.pending = make(map[string]chan Frame)
		ptys := n.ptys
		n.ptys = make(map[string]*remotePTY)
		proxyStreams := n.proxyStreams
		n.proxyStreams = make(map[string]*proxyStream)
		n.mu.Unlock()

		for _, ch := range pending {
			select {
			case ch <- Frame{Type: FrameError, Error: errRemoteDisconnected.Error()}:
			default:
			}
			close(ch)
		}
		n.closeAllPTYs(ptys)
		for _, ps := range proxyStreams {
			ps.abort(errRemoteDisconnected)
		}

		// Tell the device why, so its log and the Devices page can (best effort).
		_ = n.conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, clipText(fmt.Sprint(reason), 40)), time.Now().Add(time.Second))
		closeErr = n.conn.Close()
		kept, ended := n.releaseStreams(hold, streamErr)
		log.Printf("device %s disconnected: %s (connected for %s, streams kept: %d, ended: %d)",
			errkind.Args([]any{n.identity.NodeID, reason, time.Since(n.connectedAt).Round(time.Second), kept, ended})...)
		close(n.doneCh)
		if n.onDisconnect != nil {
			n.onDisconnect(n)
		}
	})
	return closeErr
}

// supersede stops new streams on this connection while a newer one takes over.
func (n *RemoteDaemonNode) supersede() {
	n.mu.Lock()
	n.superseded = true
	n.mu.Unlock()
}

// reconnectWait is how long a command waits for a device that is between two connections.
const reconnectWait = 90 * time.Second

// live returns the device's current connection. A turn holds on to the connection it started
// with; after a drop its next command must use the new one.
func (n *RemoteDaemonNode) live(ctx context.Context) (*RemoteDaemonNode, error) {
	deadline := time.Now().Add(reconnectWait)
	for {
		n.mu.Lock()
		gone, ended := n.closed || n.superseded, n.ended
		n.mu.Unlock()
		if !gone {
			return n, nil
		}
		if n.successor == nil || !n.resumes || ended {
			return nil, target.ErrNeverSent
		}
		if next := n.successor(); next != nil && next != n && next.identity == n.identity {
			return next, nil
		}
		if time.Now().After(deadline) {
			return nil, target.ErrNeverSent
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func (n *RemoteDaemonNode) writeFrame(f Frame) error {
	n.writeMu.Lock()
	defer n.writeMu.Unlock()
	n.mu.Lock()
	closed := n.closed
	n.mu.Unlock()
	if closed {
		return errRemoteDisconnected
	}
	n.noteSending(len(f.Payload))
	return writeFrameTo(n.conn, f)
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
		return Frame{}, errRemoteDisconnected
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
			return Frame{}, errRemoteDisconnected
		}
		if resp.Error != "" {
			return Frame{}, errors.New(resp.Error)
		}
		return resp, nil
	case <-ctx.Done():
		return Frame{}, ctx.Err()
	case <-n.doneCh:
		return Frame{}, errRemoteDisconnected
	}
}

func (n *RemoteDaemonNode) readLoop() {
	for {
		f, err := n.readFrame()
		if err != nil {
			n.lost(err)
			return
		}
		n.infoMu.Lock()
		n.info.LastSeenAt = time.Now().UTC().Format(time.RFC3339Nano)
		n.infoMu.Unlock()
		if n.handleStreamFrame(f) {
			continue
		}

		switch f.Type {
		case FramePing:
			_ = n.writeFrame(Frame{ID: f.ID, Type: FramePong})
		case FramePong:
			if f.ID != "" {
				n.deliverPending(f)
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

func (n *RemoteDaemonNode) readFrame() (f Frame, err error) {
	_, r, err := n.conn.NextReader()
	if err != nil {
		return f, err
	}
	err = json.NewDecoder(heardReader{r, n}).Decode(&f)
	if err == io.EOF {
		err = io.ErrUnexpectedEOF // an empty message
	}
	return f, err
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

func (n *RemoteDaemonNode) heartbeatLoop() {
	ticker := time.NewTicker(n.timing.heartbeatEvery)
	defer ticker.Stop()

	missed := 0
	for {
		select {
		case <-ticker.C:
			if n.hears(context.Background(), n.timing.heartbeatWait) {
				missed = 0
				continue
			}
			if missed++; missed >= heartbeatMisses {
				n.drop(fmt.Sprintf("no answer to %d heartbeats in a row", missed))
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
