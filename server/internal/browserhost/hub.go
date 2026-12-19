// Package browserhost bridges the galaxia desktop app's built-in browser to the server.
//
// The desktop app's main process opens a WebSocket to /ws/browser-host and registers as the
// browser host. The REST API (and through it `galaxia browser ...` on any execution target) sends
// requests {id, op, tabId?, args} down that socket; the host answers {id, ok, result|error}.
// The host also pushes {type:"tabs", tabs} whenever its tab list changes; the hub caches the
// list and fans it out as a `browser.tabs` workspace event so UIs follow along.
//
// A host belongs to the person who connected it (Owner: workspace + user, TON-135): the
// desktop browser carries its owner's signed-in cookies, so only its owner (and turns acting
// for them) may drive it or see its tabs. One host per owner: the owner's latest connection
// wins and their previous one is closed with CloseReplaced; other owners' hosts are untouched.
// The host socket is only accepted from loopback without an Origin header unless
// GALAXIA_BROWSER_HOST_ALLOW_REMOTE=1, and the Authorizer (set by the API server) decides whose
// host it is.
package browserhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	// DefaultTimeout bounds one host request unless the caller asks for more (e.g. `wait`).
	DefaultTimeout = 30 * time.Second
	// MaxTimeout caps any per-request timeout.
	MaxTimeout = 5 * time.Minute

	// CloseReplaced is the WebSocket close code sent to a host that a newer host replaced.
	CloseReplaced = 4001

	hostReadLimit    = 64 << 20 // screenshots travel as base64 PNG
	hostWriteTimeout = 15 * time.Second
	hostPongWait     = 60 * time.Second
	hostPingPeriod   = 25 * time.Second
	helloWait        = 15 * time.Second
)

// ErrUnavailable means no desktop browser host is connected (or it went away mid-request).
var ErrUnavailable = errors.New("browser host unavailable")

// ErrTimeout means the host did not answer within the request timeout.
var ErrTimeout = errors.New("browser host request timed out")

// HostError is an error the host reported for one request.
type HostError struct {
	Code    string `json:"code,omitempty"`
	Message string `json:"message"`
}

func (e *HostError) Error() string {
	if e.Code != "" {
		return e.Code + ": " + e.Message
	}
	return e.Message
}

// Broadcaster fans out workspace events (satisfied by *realtime.Hub).
type Broadcaster interface {
	BroadcastWorkspaceEvent(ev protocol.WorkspaceEvent)
}

// HostInfo describes the connected desktop browser host.
type HostInfo struct {
	ID          string `json:"id"`
	Name        string `json:"name,omitempty"`
	Platform    string `json:"platform,omitempty"`
	Version     string `json:"version,omitempty"`
	ConnectedAt string `json:"connectedAt"`
}

// Owner is the person a browser host belongs to: the workspace and user that connected it.
type Owner struct {
	WorkspaceID string
	UserID      string
}

// Authorizer authenticates a `/ws/browser-host` upgrade and returns whose host it is. On
// refusal it writes the response itself and returns ok=false. revalidate (optional) is run
// every RecheckInterval while the host stays connected; ErrAccessRevoked closes it.
type Authorizer func(w http.ResponseWriter, r *http.Request) (owner Owner, revalidate func(context.Context) error, ok bool)

// ErrAccessRevoked from a revalidate func closes the host with CloseAccessRevoked.
var ErrAccessRevoked = errors.New("browser host access revoked")

// CloseAccessRevoked is the close code for a host whose credential or membership went away.
const CloseAccessRevoked = 4403

// RecheckInterval is how often a connected host's access is re-checked (Options can override).
const RecheckInterval = 30 * time.Second

// Status is the hub's view of the browser host for UIs (`GET /api/browser/status`).
type Status struct {
	Connected bool                  `json:"connected"`
	Host      *HostInfo             `json:"host,omitempty"`
	Tabs      []protocol.BrowserTab `json:"tabs"`
}

// Options tunes a Hub.
type Options struct {
	// AllowRemote accepts the host socket from non-loopback peers (default: env
	// GALAXIA_BROWSER_HOST_ALLOW_REMOTE=1/true).
	AllowRemote *bool
	// DefaultTimeout overrides DefaultTimeout (tests).
	DefaultTimeout time.Duration
	// RecheckInterval overrides RecheckInterval (tests).
	RecheckInterval time.Duration
}

// Hub owns the browser host connections (one per owner) and correlates requests to them.
type Hub struct {
	broadcaster    Broadcaster
	allowRemote    bool
	defaultTimeout time.Duration
	recheck        time.Duration
	upgrader       websocket.Upgrader

	mu         sync.Mutex
	authorizer Authorizer
	hosts      map[Owner]*hostEntry
}

type hostEntry struct {
	conn *hostConn
	tabs []protocol.BrowserTab
}

// NewHub creates a Hub. broadcaster may be nil.
func NewHub(broadcaster Broadcaster, opts Options) *Hub {
	allowRemote := envBool("GALAXIA_BROWSER_HOST_ALLOW_REMOTE")
	if opts.AllowRemote != nil {
		allowRemote = *opts.AllowRemote
	}
	timeout := opts.DefaultTimeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	recheck := opts.RecheckInterval
	if recheck <= 0 {
		recheck = RecheckInterval
	}
	return &Hub{
		broadcaster:    broadcaster,
		allowRemote:    allowRemote,
		defaultTimeout: timeout,
		recheck:        recheck,
		hosts:          make(map[Owner]*hostEntry),
		upgrader: websocket.Upgrader{
			ReadBufferSize:  64 * 1024,
			WriteBufferSize: 64 * 1024,
			// Browsers always send Origin; the desktop main process does not. Refusing any
			// Origin keeps web pages (which can reach loopback) from posing as the host.
			CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "" },
		},
	}
}

// CloseAll closes every connected host socket with "going away" (a draining server
// generation, TON-145): desktops reconnect to the new generation, which serves `galaxia browser`.
func (h *Hub) CloseAll() {
	h.mu.Lock()
	conns := make([]*hostConn, 0, len(h.hosts))
	for _, e := range h.hosts {
		if e != nil && e.conn != nil {
			conns = append(conns, e.conn)
		}
	}
	h.mu.Unlock()
	for _, c := range conns {
		c.closeWith(websocket.CloseGoingAway, "server restarting")
	}
}

// Mount attaches the `/ws/browser-host` WebSocket upgrade handler.
func (h *Hub) Mount(r chi.Router) {
	r.HandleFunc("/ws/browser-host", h.HandleHostWS)
}

// SetAuthorizer installs the host socket's Authorizer. Without one (tests), every host
// belongs to the zero Owner.
func (h *Hub) SetAuthorizer(a Authorizer) {
	h.mu.Lock()
	h.authorizer = a
	h.mu.Unlock()
}

// Connected reports whether owner has a browser host connected.
func (h *Hub) Connected(owner Owner) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.hosts[owner] != nil
}

// Status returns owner's host info and its last pushed tab list.
func (h *Hub) Status(owner Owner) Status {
	h.mu.Lock()
	defer h.mu.Unlock()
	st := Status{Tabs: []protocol.BrowserTab{}}
	if e := h.hosts[owner]; e != nil {
		info := e.conn.info
		st.Connected, st.Host = true, &info
		st.Tabs = append(st.Tabs, e.tabs...)
	}
	return st
}

// CachedTabs returns owner's host's last pushed tab list (empty when offline).
func (h *Hub) CachedTabs(owner Owner) []protocol.BrowserTab {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e := h.hosts[owner]; e != nil {
		return append([]protocol.BrowserTab{}, e.tabs...)
	}
	return []protocol.BrowserTab{}
}

// Call sends one request to owner's host and waits for its answer. timeout <= 0 uses the
// hub default; it is capped at MaxTimeout. Errors: ErrUnavailable (owner has no host),
// ErrTimeout, *HostError, or the context's error.
func (h *Hub) Call(ctx context.Context, owner Owner, op, tabID string, args any, timeout time.Duration) (json.RawMessage, error) {
	h.mu.Lock()
	var host *hostConn
	if e := h.hosts[owner]; e != nil {
		host = e.conn
	}
	h.mu.Unlock()
	if host == nil {
		return nil, ErrUnavailable
	}
	if timeout <= 0 {
		timeout = h.defaultTimeout
	}
	if timeout > MaxTimeout {
		timeout = MaxTimeout
	}

	var rawArgs json.RawMessage
	if args != nil {
		b, err := json.Marshal(args)
		if err != nil {
			return nil, fmt.Errorf("encode args: %w", err)
		}
		rawArgs = b
	}

	id := uuid.NewString()
	ch := make(chan hostResponse, 1)
	if !host.addPending(id, ch) {
		return nil, ErrUnavailable
	}
	defer host.removePending(id)

	if err := host.writeJSON(requestFrame{ID: id, Op: op, TabID: tabID, Args: rawArgs}); err != nil {
		return nil, ErrUnavailable
	}

	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case resp := <-ch:
		if resp.disconnected {
			return nil, fmt.Errorf("%w: the desktop app disconnected", ErrUnavailable)
		}
		if !resp.OK {
			if resp.Error == nil {
				return nil, &HostError{Code: "browser_error", Message: "browser host reported an error"}
			}
			return nil, resp.Error
		}
		if len(resp.Result) == 0 {
			return json.RawMessage("null"), nil
		}
		return resp.Result, nil
	case <-timer.C:
		return nil, ErrTimeout
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// HandleHostWS upgrades `/ws/browser-host` and runs the connection until it closes.
func (h *Hub) HandleHostWS(w http.ResponseWriter, r *http.Request) {
	if !h.allowRemote && !IsLoopbackRequest(r) {
		http.Error(w, "browser host must connect from loopback", http.StatusForbidden)
		return
	}
	if r.Header.Get("Origin") != "" {
		// Checked before the authorizer too: a web page must not learn anything here.
		http.Error(w, "browser host must not send an Origin", http.StatusForbidden)
		return
	}
	h.mu.Lock()
	authorize := h.authorizer
	h.mu.Unlock()
	var owner Owner
	var revalidate func(context.Context) error
	if authorize != nil {
		var ok bool
		if owner, revalidate, ok = authorize(w, r); !ok {
			return
		}
	}
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(hostReadLimit)

	// The first frame must be the host's hello.
	_ = conn.SetReadDeadline(time.Now().Add(helloWait))
	var hello inboundFrame
	if err := conn.ReadJSON(&hello); err != nil || hello.Type != "hello" {
		_ = conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "expected hello"),
			time.Now().Add(time.Second))
		_ = conn.Close()
		return
	}

	hc := &hostConn{
		conn:    conn,
		pending: make(map[string]chan hostResponse),
		done:    make(chan struct{}),
		info: HostInfo{
			ID:          uuid.NewString(),
			Name:        strings.TrimSpace(hello.Name),
			Platform:    strings.TrimSpace(hello.Platform),
			Version:     strings.TrimSpace(hello.Version),
			ConnectedAt: time.Now().UTC().Format(time.RFC3339Nano),
		},
	}

	h.mu.Lock()
	var prev *hostConn
	if e := h.hosts[owner]; e != nil {
		prev = e.conn
	}
	entry := &hostEntry{conn: hc, tabs: normalizeTabs(hello.Tabs)}
	h.hosts[owner] = entry
	tabs := append([]protocol.BrowserTab{}, entry.tabs...)
	h.mu.Unlock()

	if prev != nil {
		prev.closeWith(CloseReplaced, "replaced by a newer browser host")
	}
	_ = hc.writeJSON(map[string]any{"type": "welcome", "hostId": hc.info.ID})
	h.broadcastTabs(owner, "online", tabs)

	go hc.pingLoop()
	if revalidate != nil {
		go hc.recheckLoop(h.recheck, revalidate)
	}
	h.readLoop(owner, hc)

	// Connection ended: fail in-flight requests and drop the host if it is still current.
	hc.failPending()
	h.mu.Lock()
	e := h.hosts[owner]
	wasCurrent := e != nil && e.conn == hc
	if wasCurrent {
		delete(h.hosts, owner)
	}
	h.mu.Unlock()
	if wasCurrent {
		h.broadcastTabs(owner, "offline", nil)
	}
}

func (h *Hub) readLoop(owner Owner, hc *hostConn) {
	conn := hc.conn
	_ = conn.SetReadDeadline(time.Now().Add(hostPongWait))
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(hostPongWait))
	})
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			hc.closeWith(websocket.CloseNormalClosure, "")
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(hostPongWait))

		var frame inboundFrame
		if err := json.Unmarshal(data, &frame); err != nil {
			continue
		}
		switch {
		case frame.Type == "tabs":
			tabs := normalizeTabs(frame.Tabs)
			h.mu.Lock()
			e := h.hosts[owner]
			current := e != nil && e.conn == hc
			if current {
				e.tabs = tabs
			}
			h.mu.Unlock()
			if current {
				h.broadcastTabs(owner, "online", tabs)
			}
		case frame.Type == "" || frame.Type == "response":
			if frame.ID != "" {
				hc.deliver(frame.ID, hostResponse{OK: frame.OK, Result: frame.Result, Error: frame.Error})
			}
		}
	}
}

// broadcastTabs tells owner's own clients (and nobody else) about their host's tabs.
func (h *Hub) broadcastTabs(owner Owner, status string, tabs []protocol.BrowserTab) {
	if h.broadcaster == nil {
		return
	}
	h.broadcaster.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		Type:        "browser.tabs",
		Status:      status,
		Tabs:        tabs,
		WorkspaceID: owner.WorkspaceID,
		OnlyUserID:  owner.UserID,
	})
}

func normalizeTabs(in []protocol.BrowserTab) []protocol.BrowserTab {
	out := make([]protocol.BrowserTab, 0, len(in))
	for _, t := range in {
		if strings.TrimSpace(t.TabID) == "" {
			continue
		}
		out = append(out, t)
	}
	return out
}

// IsLoopbackRequest reports whether r comes straight from a loopback peer. Requests carrying
// proxy headers are refused: the router's RealIP middleware rewrites RemoteAddr from them,
// so they could otherwise forge a loopback address.
func IsLoopbackRequest(r *http.Request) bool {
	for _, hdr := range []string{"X-Forwarded-For", "X-Real-IP", "True-Client-IP", "Forwarded"} {
		if r.Header.Get(hdr) != "" {
			return false
		}
	}
	host := r.RemoteAddr
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func envBool(key string) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// --- wire frames ---

type requestFrame struct {
	ID    string          `json:"id"`
	Op    string          `json:"op"`
	TabID string          `json:"tabId,omitempty"`
	Args  json.RawMessage `json:"args,omitempty"`
}

// inboundFrame is any frame from the host: hello, tabs push, or a response {id, ok, ...}.
type inboundFrame struct {
	Type     string                `json:"type,omitempty"`
	ID       string                `json:"id,omitempty"`
	OK       bool                  `json:"ok,omitempty"`
	Result   json.RawMessage       `json:"result,omitempty"`
	Error    *HostError            `json:"error,omitempty"`
	Tabs     []protocol.BrowserTab `json:"tabs,omitempty"`
	Name     string                `json:"name,omitempty"`
	Platform string                `json:"platform,omitempty"`
	Version  string                `json:"version,omitempty"`
}

type hostResponse struct {
	OK           bool
	Result       json.RawMessage
	Error        *HostError
	disconnected bool
}

// --- host connection ---

type hostConn struct {
	conn *websocket.Conn
	info HostInfo

	writeMu sync.Mutex

	mu      sync.Mutex
	pending map[string]chan hostResponse
	closed  bool

	done      chan struct{}
	closeOnce sync.Once
}

func (c *hostConn) writeJSON(v any) error {
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.conn.SetWriteDeadline(time.Now().Add(hostWriteTimeout))
	return c.conn.WriteMessage(websocket.TextMessage, payload)
}

func (c *hostConn) pingLoop() {
	ticker := time.NewTicker(hostPingPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			c.writeMu.Lock()
			err := c.conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(hostWriteTimeout))
			c.writeMu.Unlock()
			if err != nil {
				c.closeWith(websocket.CloseGoingAway, "")
				return
			}
		case <-c.done:
			return
		}
	}
}

// recheckLoop re-runs the host's access check every interval and closes the host once its
// credential or membership is gone. Transient errors keep it connected.
func (c *hostConn) recheckLoop(interval time.Duration, revalidate func(context.Context) error) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err := revalidate(ctx)
			cancel()
			if errors.Is(err, ErrAccessRevoked) {
				c.closeWith(CloseAccessRevoked, "access revoked")
				return
			}
		case <-c.done:
			return
		}
	}
}

func (c *hostConn) addPending(id string, ch chan hostResponse) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return false
	}
	c.pending[id] = ch
	return true
}

func (c *hostConn) removePending(id string) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

func (c *hostConn) deliver(id string, resp hostResponse) {
	c.mu.Lock()
	ch, ok := c.pending[id]
	c.mu.Unlock()
	if !ok {
		return
	}
	select {
	case ch <- resp:
	default:
	}
}

func (c *hostConn) failPending() {
	c.mu.Lock()
	c.closed = true
	pending := c.pending
	c.pending = make(map[string]chan hostResponse)
	c.mu.Unlock()
	for _, ch := range pending {
		select {
		case ch <- hostResponse{disconnected: true}:
		default:
		}
	}
}

func (c *hostConn) closeWith(code int, reason string) {
	c.closeOnce.Do(func() {
		close(c.done)
		c.writeMu.Lock()
		_ = c.conn.WriteControl(websocket.CloseMessage,
			websocket.FormatCloseMessage(code, reason), time.Now().Add(time.Second))
		c.writeMu.Unlock()
		_ = c.conn.Close()
		c.failPending()
	})
}
