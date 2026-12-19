package node

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// DaemonConfig configures a galaxia-daemon edge node connecting to galaxia-server.
type DaemonConfig struct {
	ServerWSURL     string
	NodeID          string
	WorkspaceID     string
	Name            string
	SSHControlDir   string
	WorktreeRoot    string
	HomeDirOverride string // optional, primarily for deterministic testing
	Logger          *log.Logger

	// Machines round. Token authenticates the node (sent in node.register and as
	// `Authorization: Bearer` on the upgrade). Kind is daemon (desktop app, default) | device |
	// pool | machine.
	Token        string
	Kind         string
	MachineID    string
	Generation   int64
	Version      string
	Capabilities []string // default: local, ssh, docker, magpie, worktrees

	// Metrics, when set, is sampled every MetricsInterval (default 15s) into node.metrics.
	Metrics         MetricsCollector
	MetricsInterval time.Duration
	// ReadRoots enables node.read_file_abs for absolute paths under these roots (machine
	// mode: /workspace). Empty disables it.
	ReadRoots []string
	// StreamGrace keeps streamed processes running for this long after the server connection
	// drops (output buffered up to MaxDetachedStreamBuffer) instead of killing them at once.
	// 0 kills them immediately (desktop daemon behaviour).
	StreamGrace time.Duration
	// OnConnected runs (in its own goroutine) after every successful registration (W14: the
	// machine daemon refreshes the git commit identity).
	OnConnected func(ctx context.Context)
	// OnDisconnected runs (synchronously, keep it short) every time a session ends or a dial
	// fails, with the reason, before the reconnect backoff (TON-143: the state file).
	OnDisconnected func(err error)
	// RunsAs tells the server how this daemon is kept running: service (launchd/systemd unit
	// installed by the CLI), desktop (owned by the desktop app) or terminal (a foreground run).
	RunsAs string
	// RetryAfter, when set and returning > 0, replaces the reconnect backoff for that error
	// (TON-143: a revoked token waits minutes, not seconds, between attempts).
	RetryAfter func(err error) time.Duration
	// UpdateMode is sent in node.register (TON-198, see RegisterPayload.UpdateMode).
	UpdateMode string
	// OnUpdateCheck answers node.update_check (the server's "Update now"). Nil: the daemon
	// refuses, saying it does not update itself.
	OnUpdateCheck func(UpdateCheckPayload) UpdateCheckResultPayload
}

// MaxDetachedStreamBuffer caps the output kept per stream while it is detached from the server.
const MaxDetachedStreamBuffer = 16 << 20

const (
	proxyStreamChunkSize = 32 * 1024 // 32 KiB per streamed HTTP proxy read
	MaxProxySSEBodyBytes = 256 << 20 // 256 MiB safety cap for streamed text/event-stream responses
)

// DefaultCapabilities are advertised by daemons that don't set DaemonConfig.Capabilities.
var DefaultCapabilities = []string{"local", "ssh", "docker", "magpie", "worktrees"}

// ErrNotConnected means the daemon has no live session with the server.
var ErrNotConnected = errors.New("not connected to galaxia-server")

// DaemonClient connects an edge host to galaxia-server over `/ws/nodes`,
// serving host targets, local Magpie discovery and local CLIs.
type DaemonClient struct {
	cfg         DaemonConfig
	factory     *target.Factory
	httpClient  *http.Client
	proxyClient *http.Client

	sessMu     sync.Mutex
	sess       *daemonSession
	sessChange chan struct{} // closed and replaced whenever sess changes
	registered int           // successful registrations (boot.ready on the first)

	detachedMu sync.Mutex
	detached   map[string]*daemonStream // streams kept alive after a disconnect

	drainingMu sync.Mutex
	draining   map[*daemonSession]struct{} // sessions of a draining server generation (node.drain)

	cloudSync cloudsync.Endpoint
}

// NewDaemonClient constructs a DaemonClient with safe defaults.
func NewDaemonClient(cfg DaemonConfig) *DaemonClient {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "localhost"
	}
	if strings.TrimSpace(cfg.Name) == "" {
		cfg.Name = hostname
	}
	if strings.TrimSpace(cfg.NodeID) == "" {
		cfg.NodeID = "daemon-" + sanitizeNodeID(hostname)
	}
	if strings.TrimSpace(cfg.WorkspaceID) == "" {
		cfg.WorkspaceID = "default"
	}
	if cfg.Logger == nil {
		cfg.Logger = log.New(os.Stderr, "[galaxia-daemon] ", log.LstdFlags)
	}
	if strings.TrimSpace(cfg.Kind) == "" {
		cfg.Kind = "daemon"
	}
	if len(cfg.Capabilities) == 0 {
		cfg.Capabilities = append([]string(nil), DefaultCapabilities...)
	}
	if cfg.MetricsInterval <= 0 {
		cfg.MetricsInterval = 15 * time.Second
	}
	return &DaemonClient{
		sessChange: make(chan struct{}),
		detached:   map[string]*daemonStream{},
		cfg:        cfg,
		factory:    target.NewFactory(cfg.SSHControlDir, cfg.WorktreeRoot),
		httpClient: &http.Client{
			Timeout: 8 * time.Second,
		},
		proxyClient: &http.Client{
			// No total Client.Timeout so long SSE model generations never get killed mid-stream;
			// dial + response header timeouts bound connection setup, and reqCtx handles cancellation.
			Transport: &http.Transport{
				DialContext: (&net.Dialer{
					Timeout:   8 * time.Second,
					KeepAlive: 30 * time.Second,
				}).DialContext,
				ResponseHeaderTimeout: 120 * time.Second,
			},
		},
	}
}

// RunWithReconnect connects to the server and automatically reconnects with exponential backoff until ctx is cancelled.
func (c *DaemonClient) RunWithReconnect(ctx context.Context) error {
	backoff := time.Second
	const maxBackoff = 30 * time.Second
	defer c.killDetached()

	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}

		start := time.Now()
		err := c.RunOnce(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, ErrServerDraining) {
			backoff = time.Second
			continue // its successor is already listening
		}
		if time.Since(start) > 10*time.Second {
			backoff = time.Second
		}
		wait := backoff
		if c.cfg.RetryAfter != nil {
			if d := c.cfg.RetryAfter(err); d > 0 {
				wait = d
			}
		}
		c.cfg.Logger.Printf("disconnected from %s (%v); reconnecting in %s", c.cfg.ServerWSURL, err, wait)
		if c.cfg.OnDisconnected != nil {
			c.cfg.OnDisconnected(err)
		}

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		backoff *= 2
		if backoff > maxBackoff {
			backoff = maxBackoff
		}
	}
}

// RunOnce establishes a single session with galaxia-server and processes frames until disconnect or ctx cancel.
func (c *DaemonClient) RunOnce(ctx context.Context) error {
	dialer := websocket.Dialer{
		HandshakeTimeout: 10 * time.Second,
	}
	header := http.Header{}
	if tok := strings.TrimSpace(c.cfg.Token); tok != "" {
		header.Set("Authorization", "Bearer "+tok)
	}
	conn, resp, err := dialer.DialContext(ctx, c.cfg.ServerWSURL, header)
	if err != nil {
		if resp != nil && (resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden) {
			return fmt.Errorf("dial %s: %s (node token rejected)", c.cfg.ServerWSURL, resp.Status)
		}
		return fmt.Errorf("dial %s: %w", c.cfg.ServerWSURL, err)
	}
	// Closed here until the session starts; then the session owns it (it may outlive this
	// call when the server drains, see below).
	sessionStarted := false
	defer func() {
		if !sessionStarted {
			_ = conn.Close()
		}
	}()

	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = c.cfg.Name
	}

	regID := uuid.NewString()
	regFrame, err := marshalFrame(regID, FrameNodeRegister, RegisterPayload{
		NodeID:       c.cfg.NodeID,
		WorkspaceID:  c.cfg.WorkspaceID,
		Name:         c.cfg.Name,
		Hostname:     hostname,
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		Capabilities: c.cfg.Capabilities,
		Token:        c.cfg.Token,
		Kind:         c.cfg.Kind,
		MachineID:    c.cfg.MachineID,
		Generation:   c.cfg.Generation,
		Version:      c.cfg.Version,
		RunsAs:       c.cfg.RunsAs,
		UpdateMode:   c.cfg.UpdateMode,
	}, "")
	if err != nil {
		return err
	}
	_ = conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	if err := conn.WriteJSON(regFrame); err != nil {
		return fmt.Errorf("send node.register: %w", err)
	}

	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	var ack Frame
	if err := conn.ReadJSON(&ack); err != nil {
		return fmt.Errorf("read node.registered: %w", err)
	}
	_ = conn.SetReadDeadline(time.Time{})
	if ack.Type != FrameNodeRegistered {
		return fmt.Errorf("registration rejected: type=%s err=%s", ack.Type, ack.Error)
	}

	c.cfg.Logger.Printf("connected as node %q (%s) to %s", c.cfg.NodeID, c.cfg.Name, c.cfg.ServerWSURL)

	sessionStarted = true
	sessionCtx, sessionCancel := context.WithCancel(ctx)

	sess := &daemonSession{
		client:       c,
		conn:         conn,
		ctx:          sessionCtx,
		parent:       ctx,
		streams:      make(map[string]*daemonStream),
		proxyCancels: make(map[string]context.CancelFunc),
		pending:      make(map[string]chan Frame),
		drainCh:      make(chan struct{}),
	}

	go func() {
		<-sessionCtx.Done()
		_ = conn.Close()
	}()

	c.setSession(sess)
	if c.cfg.OnConnected != nil {
		go c.cfg.OnConnected(sessionCtx)
	}

	c.sessMu.Lock()
	c.registered++
	first := c.registered == 1
	c.sessMu.Unlock()
	go sess.sendEvent("boot.ready", map[string]any{
		"kind":       c.cfg.Kind,
		"version":    c.cfg.Version,
		"generation": c.cfg.Generation,
		"reconnect":  !first,
	})
	if c.cfg.Metrics != nil {
		go sess.metricsLoop()
	}

	// The session is served in its own goroutine so a draining server (node.drain, TON-145)
	// can hand this daemon to its successor: RunOnce returns ErrServerDraining at once (the
	// caller reconnects, which reaches the new generation) while this session keeps serving
	// the old generation's in-flight streams until that server closes it.
	served := make(chan error, 1)
	go func() {
		var readErr error
		// Reported last, after the session is torn down (streams released), as before.
		defer func() { served <- readErr }()
		defer c.forgetDraining(sess)
		defer func() {
			if !c.Connected() {
				c.cloudSync.CloseAll()
			}
		}()
		defer sessionCancel()
		defer c.clearSession(sess)
		defer sess.failPending()
		defer sess.cancelProxies()
		defer sess.releaseStreams()
		for {
			var f Frame
			if err := conn.ReadJSON(&f); err != nil {
				readErr = err
				return
			}
			if f.Type == FrameNodeDrain {
				sess.markDraining()
				continue
			}
			sess.dispatch(f)
		}
	}()
	select {
	case err := <-served:
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return err
	case <-sess.drainCh:
		c.cfg.Logger.Printf("server is handing over to a new generation; reconnecting (the old session keeps its running streams)")
		c.drainingMu.Lock()
		if c.draining == nil {
			c.draining = make(map[*daemonSession]struct{})
		}
		c.draining[sess] = struct{}{}
		c.drainingMu.Unlock()
		c.clearSession(sess)
		return ErrServerDraining
	}
}

func (c *DaemonClient) forgetDraining(s *daemonSession) {
	c.drainingMu.Lock()
	delete(c.draining, s)
	c.drainingMu.Unlock()
}

// ErrServerDraining: the server generation this daemon was connected to is draining (hot
// reload / zero-downtime deploy); reconnect now to reach its successor.
var ErrServerDraining = errors.New("server generation is draining")

func (s *daemonSession) markDraining() {
	s.drainOnce.Do(func() { close(s.drainCh) })
}

func (c *DaemonClient) setSession(s *daemonSession) {
	c.sessMu.Lock()
	c.sess = s
	close(c.sessChange)
	c.sessChange = make(chan struct{})
	c.sessMu.Unlock()
}

func (c *DaemonClient) clearSession(s *daemonSession) {
	c.sessMu.Lock()
	if c.sess == s {
		c.sess = nil
		close(c.sessChange)
		c.sessChange = make(chan struct{})
	}
	c.sessMu.Unlock()
}

// Connected reports whether the daemon has a live session with the server.
func (c *DaemonClient) Connected() bool {
	c.sessMu.Lock()
	defer c.sessMu.Unlock()
	return c.sess != nil
}

// SendEvent sends a node.event on the live session. It reports false when the daemon is not
// connected (the event is dropped).
func (c *DaemonClient) SendEvent(typ string, data map[string]any) bool {
	c.sessMu.Lock()
	sess := c.sess
	c.sessMu.Unlock()
	if sess == nil {
		return false
	}
	f, err := marshalFrame("", FrameNodeEvent, NodeEventPayload{Type: typ, Data: data}, "")
	if err != nil {
		return false
	}
	return sess.writeFrame(f) == nil
}

// RequestCredential asks the server for a git credential (node.credential), waiting up to
// ctx for a connection when the daemon is between reconnects.
func (c *DaemonClient) RequestCredential(ctx context.Context, req CredentialRequestPayload) (CredentialResultPayload, error) {
	for {
		c.sessMu.Lock()
		sess, changed := c.sess, c.sessChange
		c.sessMu.Unlock()
		if sess != nil {
			resp, err := sess.call(ctx, FrameCredential, req)
			if err != nil {
				return CredentialResultPayload{}, err
			}
			var out CredentialResultPayload
			if err := json.Unmarshal(resp.Payload, &out); err != nil {
				return CredentialResultPayload{}, fmt.Errorf("decode credential result: %w", err)
			}
			return out, nil
		}
		select {
		case <-ctx.Done():
			return CredentialResultPayload{}, fmt.Errorf("%w: %v", ErrNotConnected, ctx.Err())
		case <-changed:
		}
	}
}

// daemonStream is a streamed process. While its session is gone (StreamGrace) output is
// kept in a bounded buffer instead of sent; when grace ends the process is cancelled.
type daemonStream struct {
	id   string
	proc *target.StreamProcess

	mu            sync.Mutex
	sess          *daemonSession // nil while detached
	exited        bool           // the process finished; never (re)detach it
	buffer        []Frame        // output frames produced while detached
	bufferedBytes int
	droppedBytes  int
	graceStop     *time.Timer
}

// emit sends a chunk on the stream's session, or buffers it while detached. Past
// MaxDetachedStreamBuffer further output is dropped (the process keeps running and its pipes
// keep draining so it never blocks on a full pipe).
func (st *daemonStream) emit(frameType string, chunk StreamChunkPayload) {
	fr, _ := marshalFrame(st.id, frameType, chunk, "")
	st.mu.Lock()
	sess := st.sess
	if sess == nil {
		if n := len(chunk.Data); st.bufferedBytes+n <= MaxDetachedStreamBuffer {
			st.buffer = append(st.buffer, fr)
			st.bufferedBytes += n
		} else {
			st.droppedBytes += n
		}
		st.mu.Unlock()
		return
	}
	st.mu.Unlock()
	if err := sess.writeFrame(fr); err != nil {
		st.detach()
	}
}

// Buffered returns the bytes of output held while detached and the bytes dropped past the cap.
func (st *daemonStream) Buffered() (held, dropped int) {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.bufferedBytes, st.droppedBytes
}

// detach drops the stream's session: later output is buffered (bounded) until it exits.
func (st *daemonStream) detach() {
	st.mu.Lock()
	st.sess = nil
	st.mu.Unlock()
}

type daemonSession struct {
	client  *DaemonClient
	conn    *websocket.Conn
	ctx     context.Context
	parent  context.Context // the daemon's run context; done means shutdown, not disconnect
	writeMu sync.Mutex

	streamMu sync.Mutex
	streams  map[string]*daemonStream

	proxyMu      sync.Mutex
	proxyCancels map[string]context.CancelFunc

	pendingMu sync.Mutex
	pending   map[string]chan Frame
	closed    bool

	drainCh   chan struct{} // closed on node.drain
	drainOnce sync.Once
}

func (s *daemonSession) writeFrame(f Frame) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_ = s.conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	return s.conn.WriteJSON(f)
}

func (s *daemonSession) sendError(id, msg string) {
	_ = s.writeFrame(Frame{ID: id, Type: FrameError, Error: msg})
}

// call sends a daemon → server request frame and waits for its reply (<type>.result).
func (s *daemonSession) call(ctx context.Context, frameType string, payload any) (Frame, error) {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultRPCTimeout)
		defer cancel()
	}
	id := uuid.NewString()
	ch := make(chan Frame, 1)
	s.pendingMu.Lock()
	if s.closed {
		s.pendingMu.Unlock()
		return Frame{}, ErrNotConnected
	}
	s.pending[id] = ch
	s.pendingMu.Unlock()
	defer func() {
		s.pendingMu.Lock()
		delete(s.pending, id)
		s.pendingMu.Unlock()
	}()

	f, err := marshalFrame(id, frameType, payload, "")
	if err != nil {
		return Frame{}, err
	}
	if err := s.writeFrame(f); err != nil {
		return Frame{}, fmt.Errorf("%w: %v", ErrNotConnected, err)
	}
	select {
	case resp, ok := <-ch:
		if !ok {
			return Frame{}, ErrNotConnected
		}
		if resp.Error != "" {
			return Frame{}, errors.New(resp.Error)
		}
		return resp, nil
	case <-ctx.Done():
		return Frame{}, ctx.Err()
	case <-s.ctx.Done():
		return Frame{}, ErrNotConnected
	}
}

func (s *daemonSession) deliver(f Frame) bool {
	s.pendingMu.Lock()
	ch, ok := s.pending[f.ID]
	if ok {
		delete(s.pending, f.ID)
	}
	s.pendingMu.Unlock()
	if ok {
		ch <- f
	}
	return ok
}

func (s *daemonSession) failPending() {
	s.pendingMu.Lock()
	s.closed = true
	pending := s.pending
	s.pending = map[string]chan Frame{}
	s.pendingMu.Unlock()
	for _, ch := range pending {
		close(ch)
	}
}

func (s *daemonSession) sendEvent(typ string, data map[string]any) {
	f, err := marshalFrame("", FrameNodeEvent, NodeEventPayload{Type: typ, Data: data}, "")
	if err == nil {
		_ = s.writeFrame(f)
	}
}

func (s *daemonSession) metricsLoop() {
	collector := s.client.cfg.Metrics
	collector.Sample() // prime CPU deltas

	sendSample := func() bool {
		sample, ok := collector.Sample()
		if !ok {
			return true
		}
		f, err := marshalFrame("", FrameNodeMetrics, sample, "")
		if err != nil {
			return true
		}
		return s.writeFrame(f) == nil
	}

	// Report an initial live sample quickly after connect (1s after priming CPU deltas)
	// so newly woken machines populate UI charts right away instead of waiting a full tick.
	firstDelay := s.client.cfg.MetricsInterval
	if firstDelay > time.Second {
		firstDelay = time.Second
	}
	first := time.NewTimer(firstDelay)
	select {
	case <-s.ctx.Done():
		first.Stop()
		return
	case <-first.C:
		if !sendSample() {
			return
		}
	}

	ticker := time.NewTicker(s.client.cfg.MetricsInterval)
	defer ticker.Stop()
	for {
		select {
		case <-s.ctx.Done():
			return
		case <-ticker.C:
			if !sendSample() {
				return
			}
		}
	}
}

// releaseStreams runs when the session ends. Without StreamGrace, or when the daemon itself is
// shutting down, every stream is cancelled (desktop daemon behaviour). With it, after a lost
// connection streams keep running detached and are cancelled when grace expires; output
// produced meanwhile is buffered up to MaxDetachedStreamBuffer.
func (s *daemonSession) releaseStreams() {
	s.streamMu.Lock()
	streams := make([]*daemonStream, 0, len(s.streams))
	for id, st := range s.streams {
		streams = append(streams, st)
		delete(s.streams, id)
	}
	s.streamMu.Unlock()

	grace := s.client.cfg.StreamGrace
	shuttingDown := s.parent != nil && s.parent.Err() != nil
	for _, st := range streams {
		if grace <= 0 || shuttingDown {
			st.detach()
			_ = st.proc.Cancel()
			continue
		}
		s.client.keepDetached(st, grace)
	}
}

// keepDetached keeps st running without a session for grace, then cancels it.
func (c *DaemonClient) keepDetached(st *daemonStream, grace time.Duration) {
	c.detachedMu.Lock()
	defer c.detachedMu.Unlock()
	st.mu.Lock()
	defer st.mu.Unlock()
	st.sess = nil
	if st.exited {
		return
	}
	c.detached[st.id] = st
	if st.graceStop == nil {
		st.graceStop = time.AfterFunc(grace, func() {
			c.cfg.Logger.Printf("stream %s still detached after %s; stopping it", st.id, grace)
			c.forgetDetached(st.id)
			_ = st.proc.Cancel()
		})
	}
	c.cfg.Logger.Printf("server connection lost; keeping stream %s alive for %s", st.id, grace)
}

func (c *DaemonClient) forgetDetached(id string) {
	c.detachedMu.Lock()
	st := c.detached[id]
	delete(c.detached, id)
	c.detachedMu.Unlock()
	if st != nil {
		st.mu.Lock()
		if st.graceStop != nil {
			st.graceStop.Stop()
		}
		st.mu.Unlock()
	}
}

// DetachedStreams returns how many streamed processes are running without a server session
// and the total output bytes buffered for them.
func (c *DaemonClient) DetachedStreams() (streams int, bufferedBytes int) {
	c.detachedMu.Lock()
	defer c.detachedMu.Unlock()
	for _, st := range c.detached {
		held, _ := st.Buffered()
		bufferedBytes += held
	}
	return len(c.detached), bufferedBytes
}

// ActiveWork counts what would be lost if the daemon stopped now: streamed processes (attached
// or detached) and in-flight HTTP proxies. Zero means idle (TON-143: restart on upgrade only then).
func (c *DaemonClient) ActiveWork() int {
	n := 0
	c.sessMu.Lock()
	sessions := []*daemonSession{c.sess}
	c.sessMu.Unlock()
	// Sessions a draining server generation still uses for its turns count too (TON-145).
	c.drainingMu.Lock()
	for s := range c.draining {
		sessions = append(sessions, s)
	}
	c.drainingMu.Unlock()
	for _, sess := range sessions {
		if sess == nil {
			continue
		}
		sess.streamMu.Lock()
		n += len(sess.streams)
		sess.streamMu.Unlock()
		sess.proxyMu.Lock()
		n += len(sess.proxyCancels)
		sess.proxyMu.Unlock()
	}
	c.detachedMu.Lock()
	n += len(c.detached)
	c.detachedMu.Unlock()
	return n
}

func (c *DaemonClient) killDetached() {
	c.detachedMu.Lock()
	streams := make([]*daemonStream, 0, len(c.detached))
	for id, st := range c.detached {
		streams = append(streams, st)
		delete(c.detached, id)
	}
	c.detachedMu.Unlock()
	for _, st := range streams {
		_ = st.proc.Cancel()
	}
}

func (s *daemonSession) dispatch(f Frame) {
	switch f.Type {
	case FramePing:
		_ = s.writeFrame(Frame{ID: f.ID, Type: FramePong})

	case FrameExecOnce:
		go s.handleExecOnce(f)

	case FrameExecStreamStart:
		go s.handleExecStreamStart(f)

	case FrameExecStreamStdin:
		s.handleExecStreamStdin(f)

	case FrameExecStreamCancel:
		s.handleExecStreamCancel(f)

	case FrameReadFile:
		go s.handleReadFile(f)

	case FrameReadFileAbs:
		go s.handleReadFileAbs(f)

	case FrameHTTPGetLocal:
		go s.handleHTTPGetLocal(f)

	case FrameHTTPProxy:
		reqCtx, reqCancel := context.WithCancel(s.ctx)
		s.registerProxyCancel(f.ID, reqCancel)
		go s.handleHTTPProxy(f, reqCtx, reqCancel)

	case FrameHTTPProxyCancel:
		s.handleHTTPProxyCancel(f)

	case FrameDiscoverDocker:
		go s.handleDiscoverDocker(f)

	case FrameUpdateCheck:
		go s.handleUpdateCheck(f)

	case FrameCloudSync:
		go s.handleCloudSync(f)

	case FrameCredentialResult, FrameGitIdentityResult, FrameError, FramePong:
		s.deliver(f)
	}
}

// handleUpdateCheck answers node.update_check (TON-198) with the daemon's OnUpdateCheck.
func (s *daemonSession) handleUpdateCheck(f Frame) {
	var req UpdateCheckPayload
	_ = json.Unmarshal(f.Payload, &req)
	out := UpdateCheckResultPayload{Mode: s.client.cfg.UpdateMode, Message: "this daemon does not update itself"}
	if fn := s.client.cfg.OnUpdateCheck; fn != nil {
		out = fn(req)
	}
	resp, _ := marshalFrame(f.ID, FrameUpdateCheckResult, out, "")
	_ = s.writeFrame(resp)
}

func (s *daemonSession) handleCloudSync(f Frame) {
	var req cloudsync.Request
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		s.sendError(f.ID, "invalid cloud_sync payload: "+err.Error())
		return
	}
	out, err := s.client.cloudSync.Handle(s.ctx, req, s.client.cfg.Kind == "sandbox")
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	resp, mErr := marshalFrame(f.ID, FrameCloudSyncResult, out, "")
	if mErr != nil {
		s.sendError(f.ID, mErr.Error())
		return
	}
	_ = s.writeFrame(resp)
}

func (s *daemonSession) handleExecOnce(f Frame) {
	var req ExecOncePayload
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		s.sendError(f.ID, "invalid exec_once payload: "+err.Error())
		return
	}
	tgt, err := s.client.factory.Build(req.Target.config())
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	res, err := tgt.ExecOnce(s.ctx, req.Request)
	if err != nil && res == nil {
		s.sendError(f.ID, err.Error())
		return
	}
	out := ExecOnceResultPayload{}
	if res != nil {
		out.Result = *res
	}
	resp, _ := marshalFrame(f.ID, FrameExecOnceResult, out, "")
	_ = s.writeFrame(resp)
}

func (s *daemonSession) handleExecStreamStart(f Frame) {
	var req ExecStreamStartPayload
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		s.sendError(f.ID, "invalid exec_stream.start payload: "+err.Error())
		return
	}
	tgt, err := s.client.factory.Build(req.Target.config())
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}

	// With StreamGrace the process must outlive this session, so it is not bound to the
	// session context; release/cancel frames and grace expiry stop it instead.
	procCtx := s.ctx
	if s.client.cfg.StreamGrace > 0 {
		procCtx = context.WithoutCancel(s.ctx)
	}
	proc, err := tgt.ExecStream(procCtx, req.Request)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}

	st := &daemonStream{id: f.ID, proc: proc, sess: s}
	s.streamMu.Lock()
	s.streams[f.ID] = st
	s.streamMu.Unlock()

	_ = s.writeFrame(Frame{ID: f.ID, Type: FrameExecStreamStarted})

	var pipeWG sync.WaitGroup
	pipeWG.Add(2)

	forward := func(r io.ReadCloser, frameType string) {
		defer pipeWG.Done()
		defer r.Close()
		buf := make([]byte, 16*1024)
		for {
			n, readErr := r.Read(buf)
			if n > 0 {
				st.emit(frameType, StreamChunkPayload{Data: append([]byte(nil), buf[:n]...)})
			}
			if readErr != nil {
				st.emit(frameType, StreamChunkPayload{EOF: true})
				return
			}
		}
	}

	go forward(proc.Stdout, FrameExecStreamStdout)
	go forward(proc.Stderr, FrameExecStreamStderr)

	waitErr := proc.Wait()
	// Ensure all buffered stdout/stderr chunks are flushed before emitting exit.
	pipeWG.Wait()

	s.streamMu.Lock()
	delete(s.streams, f.ID)
	s.streamMu.Unlock()
	st.mu.Lock()
	st.exited = true
	st.mu.Unlock()
	s.client.forgetDetached(f.ID)

	exitPayload := StreamExitPayload{}
	if waitErr != nil {
		exitPayload.ExitCode = 1
		exitPayload.Error = waitErr.Error()
	}
	st.mu.Lock()
	sess := st.sess
	st.mu.Unlock()
	if sess != nil {
		exitFrame, _ := marshalFrame(f.ID, FrameExecStreamExit, exitPayload, "")
		_ = sess.writeFrame(exitFrame)
	}
}

func (s *daemonSession) lookupStream(id string) *daemonStream {
	s.streamMu.Lock()
	defer s.streamMu.Unlock()
	return s.streams[id]
}

func (s *daemonSession) handleExecStreamStdin(f Frame) {
	var chunk StreamChunkPayload
	if err := json.Unmarshal(f.Payload, &chunk); err != nil {
		return
	}
	st := s.lookupStream(f.ID)
	if st == nil || st.proc.Stdin == nil {
		return
	}
	if len(chunk.Data) > 0 {
		_, _ = st.proc.Stdin.Write(chunk.Data)
	}
	if chunk.EOF {
		_ = st.proc.Stdin.Close()
	}
}

func (s *daemonSession) handleExecStreamCancel(f Frame) {
	if st := s.lookupStream(f.ID); st != nil {
		go func() { _ = st.proc.Cancel() }()
	}
}

// handleReadFileAbs serves node.read_file_abs: absolute paths under cfg.ReadRoots only.
func (s *daemonSession) handleReadFileAbs(f Frame) {
	var req ReadFilePayload
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		s.sendError(f.ID, "invalid read_file_abs payload: "+err.Error())
		return
	}
	if len(s.client.cfg.ReadRoots) == 0 {
		s.sendError(f.ID, "read_file_abs is not enabled on this node")
		return
	}
	safePath, err := ResolveReadRootPath(s.client.cfg.ReadRoots, req.Path)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	fp, err := os.Open(safePath)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	defer fp.Close()
	data, err := io.ReadAll(io.LimitReader(fp, MaxReadFileBytes+1))
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	if len(data) > MaxReadFileBytes {
		s.sendError(f.ID, fmt.Sprintf("file exceeds %d byte limit", MaxReadFileBytes))
		return
	}
	resp, _ := marshalFrame(f.ID, FrameReadFileAbsResult, ReadFileResultPayload{Data: data}, "")
	_ = s.writeFrame(resp)
}

func (s *daemonSession) handleReadFile(f Frame) {
	var req ReadFilePayload
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		s.sendError(f.ID, "invalid read_file payload: "+err.Error())
		return
	}

	var (
		safePath string
		err      error
	)
	if s.client.cfg.HomeDirOverride != "" {
		safePath, err = ValidateAllowlistedReadPathForHome(s.client.cfg.HomeDirOverride, req.Path)
	} else {
		safePath, err = ValidateAllowlistedReadPath(req.Path)
	}
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}

	fp, err := os.Open(safePath)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	defer fp.Close()

	data, err := io.ReadAll(io.LimitReader(fp, MaxReadFileBytes+1))
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	if len(data) > MaxReadFileBytes {
		s.sendError(f.ID, fmt.Sprintf("file exceeds %d byte limit", MaxReadFileBytes))
		return
	}

	resp, _ := marshalFrame(f.ID, FrameReadFileResult, ReadFileResultPayload{Data: data}, "")
	_ = s.writeFrame(resp)
}

func (s *daemonSession) handleHTTPGetLocal(f Frame) {
	var req HTTPGetLocalPayload
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		s.sendError(f.ID, "invalid http_get_local payload: "+err.Error())
		return
	}
	if err := ValidateLocalHTTPURL(req.URL, false); err != nil {
		s.sendError(f.ID, err.Error())
		return
	}

	httpReq, err := http.NewRequestWithContext(s.ctx, http.MethodGet, req.URL, nil)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	resp, err := s.client.httpClient.Do(httpReq)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxHTTPBodyBytes+1))
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	if len(body) > MaxHTTPBodyBytes {
		s.sendError(f.ID, errors.New("response body exceeds limit").Error())
		return
	}

	out, _ := marshalFrame(f.ID, FrameHTTPGetLocalResult, HTTPGetLocalResultPayload{
		StatusCode: resp.StatusCode,
		Body:       body,
	}, "")
	_ = s.writeFrame(out)
}

func (s *daemonSession) registerProxyCancel(id string, cancel context.CancelFunc) {
	if id == "" {
		return
	}
	s.proxyMu.Lock()
	s.proxyCancels[id] = cancel
	s.proxyMu.Unlock()
}

func (s *daemonSession) unregisterProxyCancel(id string) {
	if id == "" {
		return
	}
	s.proxyMu.Lock()
	delete(s.proxyCancels, id)
	s.proxyMu.Unlock()
}

func (s *daemonSession) cancelProxies() {
	s.proxyMu.Lock()
	cancels := s.proxyCancels
	s.proxyCancels = make(map[string]context.CancelFunc)
	s.proxyMu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

func (s *daemonSession) handleHTTPProxyCancel(f Frame) {
	s.proxyMu.Lock()
	cancel, ok := s.proxyCancels[f.ID]
	delete(s.proxyCancels, f.ID)
	s.proxyMu.Unlock()
	if ok && cancel != nil {
		cancel()
	}
}

func (s *daemonSession) handleHTTPProxy(f Frame, reqCtx context.Context, reqCancel context.CancelFunc) {
	defer func() {
		s.unregisterProxyCancel(f.ID)
		reqCancel()
	}()

	var req ProxyHTTPRequest
	if err := json.Unmarshal(f.Payload, &req); err != nil {
		s.sendError(f.ID, "invalid http_proxy payload: "+err.Error())
		return
	}
	if err := ValidateLocalHTTPURL(req.URL, false); err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	method := strings.ToUpper(strings.TrimSpace(req.Method))
	if method == "" {
		method = http.MethodGet
	}

	var bodyReader io.Reader
	if len(req.Body) > 0 {
		bodyReader = bytes.NewReader(req.Body)
	}
	httpReq, err := http.NewRequestWithContext(reqCtx, method, req.URL, bodyReader)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	for k, v := range req.Headers {
		if isHopByHopHeader(k) {
			continue
		}
		httpReq.Header.Set(k, v)
	}

	resp, err := s.client.proxyClient.Do(httpReq)
	if err != nil {
		if reqCtx.Err() == nil {
			s.sendError(f.ID, err.Error())
		}
		return
	}
	defer resp.Body.Close()

	isSSE := strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream")
	maxBytes := int64(MaxProxyBodyBytes)
	if isSSE {
		maxBytes = MaxProxySSEBodyBytes
	}
	if resp.ContentLength > maxBytes {
		s.sendError(f.ID, "proxy response body exceeds limit")
		return
	}

	outHeaders := make(map[string]string, len(resp.Header))
	for k, vals := range resp.Header {
		if isHopByHopHeader(k) || len(vals) == 0 {
			continue
		}
		outHeaders[k] = strings.Join(vals, ", ")
	}

	headFrame, err := marshalFrame(f.ID, FrameHTTPProxyHead, HTTPProxyHeadPayload{
		StatusCode: resp.StatusCode,
		Headers:    outHeaders,
	}, "")
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	if err := s.writeFrame(headFrame); err != nil {
		return
	}

	buf := make([]byte, proxyStreamChunkSize)
	var total int64
	var streamErr string

	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if total+int64(n) > maxBytes {
				streamErr = "proxy response body exceeds limit"
				break
			}
			total += int64(n)
			chunk := append([]byte(nil), buf[:n]...)
			chunkFrame, mErr := marshalFrame(f.ID, FrameHTTPProxyChunk, HTTPProxyChunkPayload{
				Data: chunk,
			}, "")
			if mErr != nil {
				streamErr = mErr.Error()
				break
			}
			if wErr := s.writeFrame(chunkFrame); wErr != nil {
				return
			}
		}
		if readErr != nil {
			if readErr != io.EOF {
				streamErr = readErr.Error()
			}
			break
		}
	}

	if reqCtx.Err() != nil {
		return
	}
	endFrame, err := marshalFrame(f.ID, FrameHTTPProxyEnd, HTTPProxyEndPayload{
		Error: streamErr,
	}, "")
	if err == nil {
		_ = s.writeFrame(endFrame)
	}
}

func (s *daemonSession) handleDiscoverDocker(f Frame) {
	containers, err := target.DiscoverContainers(s.ctx)
	if err != nil {
		s.sendError(f.ID, err.Error())
		return
	}
	out, _ := marshalFrame(f.ID, FrameDiscoverDockerResult, DiscoverDockerResultPayload{Containers: containers}, "")
	_ = s.writeFrame(out)
}

func sanitizeNodeID(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else {
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "host"
	}
	return res
}
