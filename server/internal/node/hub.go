package node

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// NodeHub manages the embedded local node and any connected RemoteDaemonNode tunnels.
type NodeHub struct {
	mu           sync.RWMutex
	embeddedID   string
	nodes        map[string]NodeRuntime
	upgrader     websocket.Upgrader
	defaultWSID  string
	onNodeChange func(info protocol.NodeInfo)
}

// NewNodeHub creates an empty NodeHub.
func NewNodeHub(defaultWorkspaceID string, onNodeChange func(info protocol.NodeInfo)) *NodeHub {
	if defaultWorkspaceID == "" {
		defaultWorkspaceID = "default"
	}
	return &NodeHub{
		nodes:        make(map[string]NodeRuntime),
		defaultWSID:  defaultWorkspaceID,
		onNodeChange: onNodeChange,
		upgrader: websocket.Upgrader{
			ReadBufferSize:  32 * 1024,
			WriteBufferSize: 32 * 1024,
			CheckOrigin:     func(r *http.Request) bool { return true },
		},
	}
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

	if h.onNodeChange != nil {
		h.onNodeChange(info)
	}
}

// GetNode looks up an online NodeRuntime by ID.
func (h *NodeHub) GetNode(id string) (NodeRuntime, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	rt, ok := h.nodes[id]
	return rt, ok
}

// DefaultNode returns the embedded local node if registered, or the first connected daemon node.
func (h *NodeHub) DefaultNode() (NodeRuntime, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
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
		nodeID = "daemon-" + uuid.NewString()[:8]
	}
	wsID := strings.TrimSpace(reg.WorkspaceID)
	if wsID == "" {
		wsID = h.defaultWSID
	}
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
		Capabilities: caps,
		LastSeenAt:   nowStr,
		CreatedAt:    nowStr,
	}

	ack, _ := marshalFrame(regFrame.ID, FrameNodeRegistered, RegisteredPayload{Node: info}, "")
	_ = conn.SetWriteDeadline(time.Now().Add(wsWriteTimeout))
	if err := conn.WriteJSON(ack); err != nil {
		_ = conn.Close()
		return
	}
	_ = conn.SetWriteDeadline(time.Time{})

	var remote *RemoteDaemonNode
	remote = NewRemoteDaemonNode(conn, info, func(disconnectedID string) {
		h.mu.Lock()
		if cur, ok := h.nodes[disconnectedID]; ok && cur == remote {
			delete(h.nodes, disconnectedID)
		}
		h.mu.Unlock()

		if h.onNodeChange != nil {
			offline := remote.Info()
			offline.Status = protocol.NodeStatusOffline
			h.onNodeChange(offline)
		}
	})

	h.mu.Lock()
	var replaced *RemoteDaemonNode
	if prev, ok := h.nodes[nodeID]; ok {
		if prevRemote, isRemote := prev.(*RemoteDaemonNode); isRemote {
			replaced = prevRemote
		}
	}
	h.nodes[nodeID] = remote
	h.mu.Unlock()

	if replaced != nil {
		_ = replaced.Close()
	}

	if h.onNodeChange != nil {
		h.onNodeChange(info)
	}
}
