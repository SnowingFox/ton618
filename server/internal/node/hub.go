package node

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/config"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// NodeAuthenticator decides whether a daemon may register. It receives the upgrade request
// (for Authorization / remote address) and the register payload, and returns the node id and
// workspace the connection is bound to (it may override what the daemon claimed).
type NodeAuthenticator func(r *http.Request, reg RegisterPayload) (NodeIdentity, error)

// NodeIdentity is the authenticated identity of a daemon connection.
type NodeIdentity struct {
	NodeID      string
	WorkspaceID string
	Kind        string // daemon|device|pool|machine
	MachineID   string
	Generation  int64
	// CredentialID identifies the token the daemon authenticated with. A running stream continues
	// only on a connection with the same identity, credential included (TON-374).
	CredentialID string
}

// ResumeForwarder passes a daemon's connection on to the draining server process that owns the
// streams it wants to continue. It returns once the connection is over, or false when that
// process is not there.
type ResumeForwarder func(serverID string, id NodeIdentity, register Frame, conn *websocket.Conn) bool

// NodeFrameHandler receives unsolicited daemon → server frames (metrics, events, credential
// requests). For request frames it returns the reply payload (or an error string).
type NodeFrameHandler func(id NodeIdentity, frame Frame) (reply any, err error)

// NodeHub manages the embedded local node and any connected RemoteDaemonNode tunnels.
type NodeHub struct {
	mu           sync.RWMutex
	embeddedID   string
	nodes        map[string]NodeRuntime
	upgrader     websocket.Upgrader
	publicURL    atomic.Value // string: TON618_PUBLIC_URL (SetPublicURL)
	defaultWSID  string
	onNodeChange func(info protocol.NodeInfo)
	authn        NodeAuthenticator
	frameHandler NodeFrameHandler
	identities   map[string]NodeIdentity
	// noDefault: DefaultNode resolves nothing (multi-tenant / jwt mode, SetNoDefaultNode).
	noDefault bool
	// sshStore serves SSH host nodes ("ssh-…", TON-160) from the server itself.
	sshStore SSHHostStore
	// serverID names this server process; streams belong to it (TON-374).
	serverID      string
	keeper        *streamKeeper
	timing        nodeTiming
	epochs        map[string]uint64    // see ConnectionEpoch
	lostAt        map[string]time.Time // see Expects
	onDisconnect  func(nodeID string)
	forwardResume ResumeForwarder
}

// ServerID names this server process to daemons.
func (h *NodeHub) ServerID() string { return h.serverID }

// SetResumeForwarder installs the way to a draining predecessor.
func (h *NodeHub) SetResumeForwarder(fn ResumeForwarder) {
	h.mu.Lock()
	h.forwardResume = fn
	h.mu.Unlock()
}

// SetStreamsHeldHandler is told when a device's running streams start to wait for it (held,
// until when) and when they continue.
func (h *NodeHub) SetStreamsHeldHandler(fn func(nodeID string, held bool, until time.Time)) {
	h.keeper.mu.Lock()
	h.keeper.onHeld = fn
	h.keeper.mu.Unlock()
}

// SetStreamsLostHandler is told why a device's running streams are about to end (ErrDeviceAway,
// ErrStreamLost, ErrDeviceRevoked, or a plain disconnect of an older daemon), before they do.
func (h *NodeHub) SetStreamsLostHandler(fn func(nodeID string, err error)) {
	h.keeper.mu.Lock()
	h.keeper.onLost = fn
	h.keeper.mu.Unlock()
}

// SetAuthenticator installs daemon registration auth (nil = accept as before).
func (h *NodeHub) SetAuthenticator(a NodeAuthenticator) {
	h.mu.Lock()
	h.authn = a
	h.mu.Unlock()
}

// SetFrameHandler installs the handler for unsolicited daemon frames.
func (h *NodeHub) SetFrameHandler(fh NodeFrameHandler) {
	h.mu.Lock()
	h.frameHandler = fh
	h.mu.Unlock()
}

// Identity returns the authenticated identity of a connected node.
func (h *NodeHub) Identity(nodeID string) (NodeIdentity, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	id, ok := h.identities[nodeID]
	return id, ok
}

// Disconnect cuts a daemon node off for good (token revoked, machine stopped): its connection
// closes and its streams end, also the ones waiting for a device that is away.
func (h *NodeHub) Disconnect(nodeID string) {
	h.mu.RLock()
	rt := h.nodes[nodeID]
	h.mu.RUnlock()
	if remote, ok := rt.(*RemoteDaemonNode); ok {
		_ = remote.end("disconnected by the server", ErrDeviceRevoked)
	}
	h.keeper.end(nodeID, ErrDeviceRevoked)
	h.mu.Lock()
	delete(h.lostAt, nodeID)
	fn := h.onDisconnect
	h.mu.Unlock()
	if fn != nil {
		fn(nodeID)
	}
}

// Drop closes the connection of a device that is known to be dead, before the heartbeats notice. The device may come back at
// once: its streams wait for it, as after any lost connection.
func (h *NodeHub) Drop(nodeID, reason string) {
	h.mu.RLock()
	rt := h.nodes[nodeID]
	h.mu.RUnlock()
	if remote, ok := rt.(*RemoteDaemonNode); ok {
		remote.drop(reason)
	}
}

// SetDisconnectHandler is told when a device is cut off, so a draining predecessor that still
// runs a turn there cuts it off too.
func (h *NodeHub) SetDisconnectHandler(fn func(nodeID string)) {
	h.mu.Lock()
	h.onDisconnect = fn
	h.mu.Unlock()
}

// BeginDrain runs when this server generation hands over to a new one (TON-145). Every daemon
// is told to open a fresh session (node.drain), which reaches the new generation. The old
// connections stay until ReleaseIdleDevices.
//
// Node status changes are no longer reported from here (onNodeChange is dropped): the new
// generation owns the nodes table, and this process must not mark a device offline when its
// old socket closes after the daemon already registered with the new one.
func (h *NodeHub) BeginDrain() {
	h.mu.Lock()
	h.onNodeChange = nil
	var ptyClosers []interface{ ClosePTYs() }
	for _, rt := range h.nodes {
		if c, ok := rt.(interface{ ClosePTYs() }); ok {
			ptyClosers = append(ptyClosers, c)
		}
	}
	h.mu.Unlock()
	for _, c := range ptyClosers {
		c.ClosePTYs()
	}
	for _, r := range h.remotes() {
		_ = r.writeFrame(Frame{Type: FrameNodeDrain})
	}
}

// ReleaseIdleDevices closes, after grace, the old connection of every device that has nothing left to do
// here, so daemons that predate node.drain reconnect to the new generation as well. Call it once this
// process has answered its last request: a request can still start a turn on an idle device (TON-405).
// Devices in active, read when the grace is over, and devices with a running process stay connected here
// too; the daemon serves both sessions meanwhile.
func (h *NodeHub) ReleaseIdleDevices(active func() map[string]bool, grace time.Duration) {
	time.AfterFunc(grace, func() {
		keep := active()
		for _, r := range h.remotes() {
			if !keep[r.identity.NodeID] && len(h.keeper.of(r.identity.NodeID)) == 0 {
				_ = r.end("handed over to the new server process", errRemoteDisconnected)
			}
		}
	})
}

func (h *NodeHub) remotes() (out []*RemoteDaemonNode) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, rt := range h.nodes {
		if r, ok := rt.(*RemoteDaemonNode); ok {
			out = append(out, r)
		}
	}
	return out
}

// CloseEmbeddedPTYs terminates all live interactive PTY sessions on embedded local nodes
// (called on normal shutdown and hot-reload drain so local shells never outlive the server).
func (h *NodeHub) CloseEmbeddedPTYs() {
	h.mu.RLock()
	var closers []interface{ ClosePTYs() }
	for _, rt := range h.nodes {
		if c, ok := rt.(interface{ ClosePTYs() }); ok {
			closers = append(closers, c)
		}
	}
	h.mu.RUnlock()
	for _, c := range closers {
		c.ClosePTYs()
	}
}

func (h *NodeHub) nodeChangeFn() func(protocol.NodeInfo) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.onNodeChange
}

// NewNodeHub creates an empty NodeHub.
func NewNodeHub(defaultWorkspaceID string, onNodeChange func(info protocol.NodeInfo)) *NodeHub {
	if defaultWorkspaceID == "" {
		defaultWorkspaceID = "default"
	}
	h := &NodeHub{
		nodes:        make(map[string]NodeRuntime),
		identities:   make(map[string]NodeIdentity),
		defaultWSID:  defaultWorkspaceID,
		serverID:     uuid.NewString(),
		keeper:       newStreamKeeper(),
		timing:       defaultNodeTiming,
		epochs:       make(map[string]uint64),
		lostAt:       make(map[string]time.Time),
		onNodeChange: onNodeChange,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  32 * 1024,
			WriteBufferSize: 32 * 1024,
			// Browsers must come from an app origin; see SetPublicURL.
		},
	}
	h.upgrader.CheckOrigin = config.WebSocketOriginChecker(h.publicURLValue)
	return h
}

// SetPublicURL adds TON618_PUBLIC_URL's origin to the browser origins allowed to open
// sockets (besides localhost/127.0.0.1 on any port, app:// and file://; an empty Origin,
// i.e. a non-browser client, always passes).
func (h *NodeHub) SetPublicURL(publicURL string) { h.publicURL.Store(strings.TrimSpace(publicURL)) }

func (h *NodeHub) publicURLValue() string {
	v, _ := h.publicURL.Load().(string)
	return v
}

// Mount attaches the `/ws/nodes` WebSocket upgrade handler onto a chi.Router.
func (h *NodeHub) Mount(r chi.Router) {
	r.HandleFunc("/ws/nodes", h.HandleNodeWS)
}

// RegisterEmbedded attaches the in-process EmbeddedLocalNode runtime.
func (h *NodeHub) RegisterEmbedded(rt NodeRuntime) {
	if rt == nil {
		return
	}
	info := rt.Info()
	h.mu.Lock()
	h.embeddedID = info.ID
	h.nodes[info.ID] = rt
	h.mu.Unlock()

	if fn := h.nodeChangeFn(); fn != nil {
		fn(info)
	}
}

// RegisterRuntime attaches a connected (non-embedded) runtime under its Info().ID, as a
// daemon's socket would (tests and in-process attachers).
func (h *NodeHub) RegisterRuntime(rt NodeRuntime) {
	if rt == nil {
		return
	}
	info := rt.Info()
	h.mu.Lock()
	h.nodes[info.ID] = rt
	h.mu.Unlock()
}

// GetNode looks up an online NodeRuntime by ID.
func (h *NodeHub) GetNode(id string) (NodeRuntime, bool) {
	if rt, ok := h.sshHostNode(id); ok {
		return rt, true
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	rt, ok := h.nodes[id]
	return rt, ok
}

// SetNoDefaultNode turns off DefaultNode: an unaddressed request ("" node id) then resolves
// to no node at all instead of the embedded node or the first connected daemon. Multi-tenant
// (jwt) servers set it: every daemon belongs to some workspace (often to one person's
// device) and the embedded node is the operator's host, so a request that names no node must
// not land on either (TON-114 / TON-119: another tenant's gh login and token, ssh hosts,
// docker containers). Targets and requests that name their node keep working (GetNode).
func (h *NodeHub) SetNoDefaultNode(on bool) {
	h.mu.Lock()
	h.noDefault = on
	h.mu.Unlock()
}

// DefaultNode returns the embedded local node if registered, else the first connected daemon
// node; nothing at all after SetNoDefaultNode(true).
func (h *NodeHub) DefaultNode() (NodeRuntime, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.noDefault {
		return nil, false
	}
	if h.embeddedID != "" {
		if rt, ok := h.nodes[h.embeddedID]; ok {
			return rt, true
		}
	}
	for _, rt := range h.nodes {
		return rt, true
	}
	return nil, false
}

// ListNodes returns snapshots of all currently registered online nodes sorted with embedded first.
func (h *NodeHub) ListNodes() []protocol.NodeInfo {
	h.mu.RLock()
	out := make([]protocol.NodeInfo, 0, len(h.nodes))
	for _, rt := range h.nodes {
		out = append(out, rt.Info())
	}
	h.mu.RUnlock()

	sort.Slice(out, func(i, j int) bool {
		if out[i].Embedded != out[j].Embedded {
			return out[i].Embedded
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// HandleNodeWS upgrades `/ws/nodes` connections from ton618-daemon clients and registers them.
func (h *NodeHub) HandleNodeWS(w http.ResponseWriter, r *http.Request) {
	conn, err := h.upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	conn.SetReadLimit(nodeRegisterReadLimit)

	_ = conn.SetReadDeadline(time.Now().Add(15 * time.Second))
	var regFrame Frame
	if err := conn.ReadJSON(&regFrame); err != nil || regFrame.Type != FrameNodeRegister {
		_ = conn.WriteJSON(Frame{Type: FrameError, Error: "expected initial node.register frame"})
		_ = conn.Close()
		return
	}
	_ = conn.SetReadDeadline(time.Time{})

	var reg RegisterPayload
	if err := json.Unmarshal(regFrame.Payload, &reg); err != nil {
		_ = conn.WriteJSON(Frame{ID: regFrame.ID, Type: FrameError, Error: "invalid node.register payload"})
		_ = conn.Close()
		return
	}

	nodeID := strings.TrimSpace(reg.NodeID)
	if nodeID == "" {
		nodeID = "daemon-" + uuid.NewString()
	}
	wsID := strings.TrimSpace(reg.WorkspaceID)
	if wsID == "" {
		wsID = h.defaultWSID
	}
	// Without an authenticator the daemon's claims are trusted as before (local mode).
	identity := NodeIdentity{
		NodeID:      nodeID,
		WorkspaceID: wsID,
		Kind:        strings.TrimSpace(reg.Kind),
		MachineID:   strings.TrimSpace(reg.MachineID),
		Generation:  reg.Generation,
	}
	if identity.Kind == "" {
		identity.Kind = "daemon"
	}
	h.mu.RLock()
	authn := h.authn
	h.mu.RUnlock()
	if authn != nil {
		authed, authErr := authn(r, reg)
		if authErr != nil {
			msg := "unauthorized: " + authErr.Error()
			if errors.Is(authErr, ErrAuthUnavailable) {
				msg = "unavailable: " + authErr.Error() // the device keeps its work and tries again
			}
			_ = conn.WriteJSON(Frame{ID: regFrame.ID, Type: FrameError, Error: msg})
			_ = conn.Close()
			return
		}
		identity = authed
	}
	h.serveNode(conn, regFrame, reg, identity)
}

// ErrAuthUnavailable: the server could not check the token right now (its database is down). It
// says nothing about the token.
var ErrAuthUnavailable = errors.New("could not check the node token")

// ServeForwarded serves a daemon connection another server process authenticated and passed on
// (this one is draining and owns the streams the daemon wants to continue).
func (h *NodeHub) ServeForwarded(conn *websocket.Conn, register Frame, identity NodeIdentity) error {
	var reg RegisterPayload
	if err := json.Unmarshal(register.Payload, &reg); err != nil {
		return err
	}
	if reg.ResumeServerID != h.serverID {
		return fmt.Errorf("connection is for server %s", reg.ResumeServerID)
	}
	h.serveNode(conn, register, reg, identity)
	return nil
}

// Shutdown ends every device connection because this server process stops.
func (h *NodeHub) Shutdown() {
	h.mu.Lock()
	h.onNodeChange = nil // the next process owns the device status
	var remotes []*RemoteDaemonNode
	for _, rt := range h.nodes {
		if r, ok := rt.(*RemoteDaemonNode); ok {
			remotes = append(remotes, r)
		}
	}
	h.mu.Unlock()
	var wg sync.WaitGroup
	for _, r := range remotes {
		wg.Go(func() { _ = r.end("the server is restarting", errRemoteDisconnected) })
	}
	wg.Wait()
}

// ConnectionEpoch changes whenever a device of the workspace connects. Whatever was learned from
// its devices before (a failed check, a missing model) is not reused after it.
func (h *NodeHub) ConnectionEpoch(workspaceID string) uint64 {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return h.epochs[workspaceID]
}

// unknownServer answers a connection for a server process that is not there (any more).
const unknownServer = "unknown_server"

// serveNode registers an authenticated daemon connection and starts serving it.
func (h *NodeHub) serveNode(conn *websocket.Conn, regFrame Frame, reg RegisterPayload, identity NodeIdentity) {
	if want := strings.TrimSpace(reg.ResumeServerID); want != "" && want != h.serverID {
		h.mu.RLock()
		forward := h.forwardResume
		h.mu.RUnlock()
		if forward == nil || !forward(want, identity, regFrame, conn) {
			_ = conn.WriteJSON(Frame{ID: regFrame.ID, Type: FrameError, Error: unknownServer})
		}
		_ = conn.Close()
		return
	}
	nodeID, wsID := identity.NodeID, identity.WorkspaceID
	name := strings.TrimSpace(reg.Name)
	if name == "" {
		name = reg.Hostname
	}
	if name == "" {
		name = nodeID
	}
	caps := reg.Capabilities
	if len(caps) == 0 {
		caps = []string{"local", "ssh", "docker", "magpie", "worktrees"}
	}

	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	info := protocol.NodeInfo{
		ID:           nodeID,
		WorkspaceID:  wsID,
		Name:         name,
		Hostname:     reg.Hostname,
		OS:           reg.OS,
		Arch:         reg.Arch,
		Embedded:     false,
		Status:       protocol.NodeStatusOnline,
		Version:      strings.TrimSpace(reg.Version),
		RunsAs:       normalizeRunsAs(reg.RunsAs),
		UpdateMode:   normalizeUpdateMode(reg.UpdateMode),
		Capabilities: caps,
		LastSeenAt:   nowStr,
		CreatedAt:    nowStr,
	}
	if d := reg.Drops; d != nil && d.Last24h > 0 {
		info.Drops = &protocol.ConnectionDrops{Last24h: d.Last24h, LastAt: clipText(d.LastAt, 40), LastReason: clipText(d.LastReason, 200)}
	}
	if identity.Kind == "sandbox" {
		// A cloud sandbox's daemon (TON-203): never a device. Lists filter it out and its row
		// is not persisted; the sandbox service tracks it.
		info.Kind = "sandbox"
	}

	grace := min(time.Duration(max(reg.StreamGraceMS, 0))*time.Millisecond, maxStreamHold)
	resumes := reg.StreamResume && grace > 0
	h.mu.RLock()
	replaced, _ := h.nodes[nodeID].(*RemoteDaemonNode)
	h.mu.RUnlock()
	if replaced != nil {
		replaced.supersede()
	}
	streams, positions := h.keeper.offer(identity, reg.DaemonInstance, resumes, grace)

	ack, _ := marshalFrame(regFrame.ID, FrameNodeRegistered, RegisteredPayload{
		Node: info, StreamResume: true, ServerID: h.serverID, Streams: positions,
	}, "")
	_ = conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	if err := conn.WriteJSON(ack); err != nil {
		_ = conn.Close()
		if replaced != nil {
			replaced.drop("the device opened a new connection that failed")
		}
		return
	}
	_ = conn.SetWriteDeadline(time.Time{})

	frameHandler := func(f Frame) (any, error) {
		h.mu.RLock()
		fh := h.frameHandler
		h.mu.RUnlock()
		if fh == nil {
			return nil, errors.New("no handler for " + f.Type)
		}
		return fh(identity, f)
	}
	onDisconnect := func(r *RemoteDaemonNode) {
		disconnectedID := r.Info().ID
		h.mu.Lock()
		removed := false
		if cur, ok := h.nodes[disconnectedID]; ok && cur == r {
			delete(h.nodes, disconnectedID)
			delete(h.identities, disconnectedID)
			h.noteGoneLocked(disconnectedID, r.endedForGood())
			removed = true
		}
		h.mu.Unlock()

		if removed {
			if fn := h.nodeChangeFn(); fn != nil {
				offline := r.Info()
				offline.Status = protocol.NodeStatusOffline
				fn(offline)
			}
		}
	}
	remote := NewRemoteDaemonNode(conn, info, frameHandler, onDisconnect)
	remote.identity, remote.keeper, remote.resumes, remote.grace = identity, h.keeper, resumes, grace
	remote.daemon, remote.timing = reg.DaemonInstance, h.timing
	remote.successor = func() *RemoteDaemonNode {
		h.mu.RLock()
		defer h.mu.RUnlock()
		next, _ := h.nodes[nodeID].(*RemoteDaemonNode)
		return next
	}

	h.mu.Lock()
	// Two connections of one device can race here; the last one in replaces whatever is there.
	replaced, _ = h.nodes[nodeID].(*RemoteDaemonNode)
	h.nodes[nodeID] = remote
	h.identities[nodeID] = identity
	delete(h.lostAt, nodeID)
	h.epochs[wsID]++
	h.mu.Unlock()

	if replaced != nil {
		replaced.drop("replaced by a newer connection of the same device")
	}
	h.keeper.endOthers(nodeID, streams)
	for i, st := range streams {
		st.resumeOn(remote, positions[i].Received)
	}
	h.keeper.notify(nodeID, false, time.Time{})

	if fn := h.nodeChangeFn(); fn != nil {
		fn(info)
	}

	remote.Start()
}

// ErrNodeUnavailable means the node a target (or request) names is not connected. Callers
// surface it as 503 node_unavailable; they never run the command on another node instead.
var ErrNodeUnavailable = errors.New("node unavailable")

// NodeLookup is the read side of NodeHub that resolution needs (fakeable in tests).
type NodeLookup interface {
	GetNode(id string) (NodeRuntime, bool)
	DefaultNode() (NodeRuntime, bool)
}

// ResolveNode returns the runtime for nodeID. An empty id means "the server's default node"
// (embedded first); a non-empty id that isn't connected is ErrNodeUnavailable, never a fallback.
func ResolveNode(r NodeLookup, nodeID string) (NodeRuntime, error) {
	if r == nil {
		return nil, fmt.Errorf("%w: no node hub", ErrNodeUnavailable)
	}
	if id := strings.TrimSpace(nodeID); id != "" {
		if rt, ok := r.GetNode(id); ok {
			return rt, nil
		}
		return nil, fmt.Errorf("%w: node %q is not connected", ErrNodeUnavailable, id)
	}
	if rt, ok := r.DefaultNode(); ok {
		return rt, nil
	}
	return nil, fmt.Errorf("%w: no node is connected", ErrNodeUnavailable)
}

// ResolveTargetNode returns the node hosting target tgt.
//
//   - NodeID set: exactly that node, or ErrNodeUnavailable (no silent local fallback).
//   - NodeID empty, kind local: the embedded local node only. A local target never lands on
//     some daemon's machine just because the embedded node is disabled.
//   - NodeID empty, kind ssh: unavailable. SSH hosts run on their own "ssh-" node (TON-160).
//   - NodeID empty, kind docker: the default node. The server process acts as the control
//     machine and runs docker itself.
func ResolveTargetNode(r NodeLookup, tgt protocol.ExecutionTarget) (NodeRuntime, error) {
	if strings.TrimSpace(tgt.NodeID) != "" {
		return ResolveNode(r, tgt.NodeID)
	}
	if tgt.Kind == protocol.TargetKindSSH {
		// SSH hosts run on their own node (TON-160); one without it is not runnable.
		return nil, fmt.Errorf("%w: ssh target %q has no host node", ErrNodeUnavailable, tgt.ID)
	}
	rt, err := ResolveNode(r, "")
	if err != nil {
		return nil, err
	}
	if (tgt.Kind == protocol.TargetKindLocal || tgt.Kind == "") && !rt.Info().Embedded {
		return nil, fmt.Errorf("%w: local target %q has no node and no embedded local node is running", ErrNodeUnavailable, tgt.ID)
	}
	return rt, nil
}

func clipText(s string, max int) string {
	s = strings.ToValidUTF8(strings.TrimSpace(s), "")
	if r := []rune(s); len(r) > max {
		return string(r[:max])
	}
	return s
}

// normalizeUpdateMode keeps only the known RegisterPayload.UpdateMode values.
func normalizeUpdateMode(v string) string {
	switch v = strings.TrimSpace(v); v {
	case "auto", "desktop", "off", "managed", "dev", "terminal":
		return v
	}
	return ""
}

// normalizeRunsAs keeps only the known RegisterPayload.RunsAs values.
func normalizeRunsAs(v string) string {
	switch v = strings.TrimSpace(v); v {
	case "service", "desktop", "terminal":
		return v
	}
	return ""
}
