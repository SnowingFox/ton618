package node

import (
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
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/cloudsync"
	"github.com/SnowingFox/ton618/server/internal/keepawake"
	"github.com/SnowingFox/ton618/server/internal/savedwork"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// DaemonConfig configures a ton618-daemon edge node connecting to ton618-server.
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
	// StreamGrace keeps streamed processes running for this long without a server connection;
	// they continue on the next one (TON-374). 0 stops them as soon as the connection is lost.
	StreamGrace time.Duration
	// OnConnected runs (in its own goroutine) after every successful registration (W14: the
	// machine daemon refreshes the git commit identity).
	OnConnected func(ctx context.Context)
	// OnDisconnected runs (synchronously, keep it short) every time a session ends or a dial
	// fails, with the reason, before the reconnect backoff (TON-143: the state file).
	OnDisconnected func(err error)
	// Drops, when set, is this daemon's record of lost connections, sent on every connect.
	Drops func() *ConnectionDrops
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
	// MaxPTYSessions overrides MaxDaemonPTYSessions when > 0 (tests).
	MaxPTYSessions int
	// MaxInputQueue overrides maxInputQueueBytes when > 0 (tests).
	MaxInputQueue int
	// PTYIdleTimeout overrides DefaultPTYIdleTimeout when > 0 (tests).
	PTYIdleTimeout time.Duration
	// SleepGap: a daemon that didn't run for longer than this asks whether its connection is still there (daemon_sleep.go).
	// 0 = it never asks.
	SleepGap time.Duration
	// ProbeInterval: when no frame arrives for this long, send a WebSocket ping and drop the
	// half-open connection if the server does not answer within ProbeTimeout (default 5s).
	// 0 = rely only on serverSilence.
	ProbeInterval time.Duration
	ProbeTimeout  time.Duration
}

// serverSilence is how long the daemon waits for any message before it takes the connection for
// dead (the server sends a heartbeat every 20 s). Without it a computer waking from sleep sat on
// a dead socket until TCP gave up.
const serverSilence = 75 * time.Second

const (
	proxyStreamChunkSize = 32 * 1024 // 32 KiB per streamed HTTP proxy read
	MaxProxySSEBodyBytes = 256 << 20 // 256 MiB safety cap for streamed text/event-stream responses
)

// DefaultCapabilities are advertised by daemons that don't set DaemonConfig.Capabilities.
var DefaultCapabilities = []string{"local", "ssh", "docker", "magpie", "worktrees"}

// ErrNotConnected means the daemon has no live session with the server.
var ErrNotConnected = errors.New("not connected to ton618-server")

// DaemonClient connects an edge host to ton618-server over `/ws/nodes`,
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

	streamMu  sync.Mutex
	streams   map[string]*daemonStream // every running process, connected or not
	resuming  map[string]bool          // server ids resumeOn is looking after
	past      map[string]time.Time     // ids of streams that ended, until when (rememberLocked)
	pastSwept time.Time
	instance  string // names this daemon process (RegisterPayload.DaemonInstance)

	drainingMu sync.Mutex
	draining   map[*daemonSession]struct{} // sessions of a draining server generation (node.drain)

	cloudSync cloudsync.Endpoint

	keepAwake atomic.Bool  // the owner's switch, as the server last said (TON-473)
	running   atomic.Int32 // streamed processes: agents and long jobs, never one-shot commands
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
		cfg.Logger = log.New(os.Stderr, "[ton618-daemon] ", log.LstdFlags)
	}
	if strings.TrimSpace(cfg.Kind) == "" {
		cfg.Kind = "daemon"
	}
	if len(cfg.Capabilities) == 0 {
		cfg.Capabilities = append(append([]string(nil), DefaultCapabilities...), hostCapabilities()...)
	}
	if cfg.MetricsInterval <= 0 {
		cfg.MetricsInterval = 15 * time.Second
	}
	return &DaemonClient{
		sessChange: make(chan struct{}),
		streams:    map[string]*daemonStream{},
		resuming:   map[string]bool{},
		past:       map[string]time.Time{},
		instance:   uuid.NewString(),
		cfg:        cfg,
		factory:    target.NewFactory(cfg.SSHControlDir, cfg.WorktreeRoot),
		cloudSync:  cloudsync.Endpoint{ListWork: savedwork.WriteInventory, SaveWork: savedwork.PrepareSave},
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
	if slices.Contains(c.cfg.Capabilities, CapabilityKeepAwake) {
		go keepawake.New(c.wantsAwake, c.cfg.Logger.Printf).Run(ctx)
	}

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
		if errors.Is(err, errSlept) {
			wait = 0 // somebody has just woken this sandbox, and waits
		}
		if c.cfg.RetryAfter != nil {
			if d := c.cfg.RetryAfter(err); d > 0 {
				wait = d
			}
		}
		c.cfg.Logger.Printf("disconnected from %s (%v) after %s; reconnecting in %s", c.cfg.ServerWSURL, err, time.Since(start).Round(time.Second), wait)
		if c.cfg.OnDisconnected != nil {
			c.cfg.OnDisconnected(err)
		}

		if wait > 0 {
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
}

// wantsAwake: the switch is on and an agent runs here, with or without a connection.
func (c *DaemonClient) wantsAwake() bool { return c.keepAwake.Load() && c.running.Load() > 0 }

// RunOnce establishes a single session with ton618-server and processes frames until disconnect or ctx cancel.
func (c *DaemonClient) RunOnce(ctx context.Context) error { return c.runSession(ctx, "") }

// errUnknownServer: the server process the daemon asked for is gone.
var errUnknownServer = errors.New("that server process is gone")

// ErrRefused: the server does not accept this computer (its token was revoked or replaced).
var ErrRefused = errors.New("the server refused this computer")

// runSession serves one connection. With resumeServerID it is only for the streams of that
// (draining) server process and leaves the daemon's main session alone.
func (c *DaemonClient) runSession(ctx context.Context, resumeServerID string) error {
	main := resumeServerID == ""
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

	var drops *ConnectionDrops
	if c.cfg.Drops != nil {
		drops = c.cfg.Drops()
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

		StreamResume:   true,
		StreamGraceMS:  c.cfg.StreamGrace.Milliseconds(),
		ResumeServerID: resumeServerID,
		DaemonInstance: c.instance,
		Drops:          drops,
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
	if ack.Type == FrameError && ack.Error == unknownServer {
		return errUnknownServer
	}
	// (Servers before TON-374 also say "unauthorized" when their database is down.)
	if ack.Type == FrameError && strings.HasPrefix(ack.Error, "unauthorized:") && !strings.Contains(ack.Error, "resolve node token") {
		// Nobody will ask for these processes again.
		c.killDetached()
		return fmt.Errorf("%w: %s", ErrRefused, ack.Error)
	}
	if ack.Type != FrameNodeRegistered {
		return fmt.Errorf("registration rejected: type=%s err=%s", ack.Type, ack.Error)
	}

	var registered RegisteredPayload
	_ = json.Unmarshal(ack.Payload, &registered)
	if !main && registered.ServerID != resumeServerID {
		return errUnknownServer
	}
	c.cfg.Logger.Printf("connected as node %q (%s) to %s", c.cfg.NodeID, c.cfg.Name, c.cfg.ServerWSURL)

	sessionStarted = true
	sessionCtx, sessionCancel := context.WithCancel(ctx)

	sess := &daemonSession{
		client:       c,
		conn:         conn,
		ctx:          sessionCtx,
		parent:       ctx,
		serverID:     registered.ServerID,
		resumes:      registered.StreamResume && c.cfg.StreamGrace > 0,
		ptys:         make(map[string]*daemonPTY),
		proxyCancels: make(map[string]context.CancelFunc),
		pending:      make(map[string]chan Frame),
		drainCh:      make(chan struct{}),
		pongs:        make(chan string, 1),
	}
	sess.lastRead.Store(time.Now().UnixNano())
	conn.SetPongHandler(sess.heardPong)

	go func() {
		<-sessionCtx.Done()
		if ctx.Err() != nil {
			_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(closeDaemonStopped, "the daemon stopped"), time.Now().Add(time.Second))
		}
		_ = conn.Close()
	}()

	sess.resumeStreams(registered.Streams)
	if main {
		c.beginMain(ctx, sess)
	}
	if c.cfg.SleepGap > 0 {
		go sess.watchSleep(c.cfg.SleepGap)
	}
	if c.cfg.ProbeInterval > 0 {
		go sess.watchLiveness(c.cfg.ProbeInterval, c.cfg.ProbeTimeout)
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
		defer c.resumeAfter(ctx, sess)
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
		defer sess.closePTYs()
		defer sess.releaseStreams()
		for {
			_ = conn.SetReadDeadline(time.Now().Add(serverSilence))
			var f Frame
			if err := conn.ReadJSON(&f); err != nil {
				readErr = sess.endReason(err)
				return
			}
			sess.lastRead.Store(time.Now().UnixNano())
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

// beginMain makes sess the daemon's session and announces it.
func (c *DaemonClient) beginMain(ctx context.Context, sess *daemonSession) {
	if !sess.resumes {
		// This server can't continue anything, and an older one would take a second connection for
		// a replacement of this one.
		go c.killDetached()
	}
	c.setSession(sess)
	if c.cfg.OnConnected != nil {
		go c.cfg.OnConnected(sess.ctx)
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
	if sess.resumes {
		c.resumeElsewhere(ctx, sess.serverID)
	}
}

// resumeAfter runs when a session is over. The main loop reconnects by itself; processes of a
// draining server need their own way back while the main session is with its successor.
func (c *DaemonClient) resumeAfter(ctx context.Context, sess *daemonSession) {
	c.sessMu.Lock()
	current := c.sess
	c.sessMu.Unlock()
	if ctx.Err() != nil || current == nil || current == sess {
		return
	}
	if !current.resumes {
		c.killDetached() // the successor is older: it can't pass a connection on
		return
	}
	c.resumeElsewhere(ctx, current.serverID)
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

type daemonSession struct {
	client  *DaemonClient
	conn    *websocket.Conn
	ctx     context.Context
	parent  context.Context // the daemon's run context; done means shutdown, not disconnect
	writeMu sync.Mutex

	// serverID is the server process behind this session; resumes: it continues streams.
	serverID string
	resumes  bool
	lostMu   sync.Mutex
	lostErr  error // why the daemon itself gave the connection up

	ptyMu     sync.Mutex
	ptys      map[string]*daemonPTY
	ptyClosed bool

	proxyMu      sync.Mutex
	proxyCancels map[string]context.CancelFunc

	pendingMu sync.Mutex
	pending   map[string]chan Frame
	closed    bool

	drainCh   chan struct{} // closed on node.drain
	drainOnce sync.Once

	pongs       chan string                // kept for struct-literal compatibility in tests
	pongMu      sync.Mutex                 // guards pongWaiters
	pongWaiters map[string]chan struct{}   // per-probe pong waiters keyed by ping payload
	lastRead    atomic.Int64               // unix nano of last frame read from server
}

func (s *daemonSession) writeFrame(f Frame) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	return writeFrameTo(s.conn, f)
}

// lost closes the connection after a failed write; the read loop then ends the session.
func (s *daemonSession) lost(err error) {
	s.lostMu.Lock()
	if s.lostErr == nil {
		s.lostErr = err
	}
	s.lostMu.Unlock()
	_ = s.conn.Close()
}

// endReason is why the session ended: the daemon's own reason when it closed the connection.
func (s *daemonSession) endReason(readErr error) error {
	s.lostMu.Lock()
	defer s.lostMu.Unlock()
	var timeout net.Error
	switch {
	case s.lostErr != nil:
		return s.lostErr
	case errors.As(readErr, &timeout) && timeout.Timeout():
		return fmt.Errorf("nothing from the server for %s: %w", serverSilence, readErr)
	}
	return readErr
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
		n += sess.activePTYCount()
		sess.proxyMu.Lock()
		n += len(sess.proxyCancels)
		sess.proxyMu.Unlock()
	}
	c.streamMu.Lock()
	n += len(c.streams)
	c.streamMu.Unlock()
	return n
}

func (s *daemonSession) dispatch(f Frame) {
	switch f.Type {
	case FramePing:
		_ = s.writeFrame(Frame{ID: f.ID, Type: FramePong})

	case FrameExecOnce:
		go s.handleExecOnce(f)

	case FrameExecStreamStart:
		s.startStream(f)

	case FrameExecStreamStdin, FrameExecStreamCancel, FrameExecStreamAck:
		s.handleStreamFrame(f)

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

	case FrameKeepAwake:
		var p KeepAwakePayload
		if json.Unmarshal(f.Payload, &p) == nil {
			s.client.keepAwake.Store(p.On)
		}

	case FrameCredentialResult, FrameGitIdentityResult, FrameError, FramePong:
		s.deliver(f)

	default:
		s.dispatchPTY(f)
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
