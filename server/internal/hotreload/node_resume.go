package hotreload

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/gorilla/websocket"

	"github.com/SnowingFox/ton618/server/internal/node"
)

// A device that loses its connection while an old server process still finishes a turn on it
// reaches the new process, which has the port. The new process passes the authenticated
// connection on to the old one over the drain socket, so the turn goes on (TON-374).

// DrainingNodes is the part of a draining process's node.NodeHub its successor needs.
type DrainingNodes interface {
	ServerID() string
	ServeForwarded(conn *websocket.Conn, register node.Frame, identity node.NodeIdentity) error
	Disconnect(nodeID string)
}

// forwardedNode is the first message on a forwarded connection.
type forwardedNode struct {
	Identity node.NodeIdentity `json:"identity"`
	Register node.Frame        `json:"register"`
}

// SetNodes lets the successor pass device connections on to this process.
func (d *DrainServer) SetNodes(n DrainingNodes) {
	d.mu.Lock()
	d.nodes = n
	d.mu.Unlock()
}

func (d *DrainServer) drainingNodes() DrainingNodes {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return d.nodes
}

func (d *DrainServer) mountNodes(r chi.Router) {
	r.Get("/nodes/resume/{serverId}", d.handleNodeResume)
	r.Post("/nodes/{id}/disconnect", d.handleNodeDisconnect)
}

func (d *DrainServer) handleNodeResume(w http.ResponseWriter, r *http.Request) {
	nodes := d.drainingNodes()
	if nodes == nil || chi.URLParam(r, "serverId") != nodes.ServerID() {
		writePeerErr(w, http.StatusNotFound, "not_found", "not this server process")
		return
	}
	conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	var first forwardedNode
	if err := conn.ReadJSON(&first); err != nil {
		_ = conn.Close()
		return
	}
	_ = conn.SetReadDeadline(time.Time{})
	if err := nodes.ServeForwarded(conn, first.Register, first.Identity); err != nil {
		_ = conn.Close()
	}
}

func (d *DrainServer) handleNodeDisconnect(w http.ResponseWriter, r *http.Request) {
	if nodes := d.drainingNodes(); nodes != nil {
		nodes.Disconnect(chi.URLParam(r, "id"))
	}
	writePeerJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

func (h *PeerHub) peerSnapshot() []*peerConn {
	h.mu.RLock()
	defer h.mu.RUnlock()
	peers := make([]*peerConn, 0, len(h.peers))
	for _, pc := range h.peers {
		peers = append(peers, pc)
	}
	return peers
}

// ForwardNode implements node.ResumeForwarder: it connects conn to the draining process
// serverID and returns when either side is done, or false when that process is not there. A process
// that is there but did not answer counts as handled: the device just tries again.
func (h *PeerHub) ForwardNode(serverID string, id node.NodeIdentity, register node.Frame, conn *websocket.Conn) bool {
	unsure := false
	for _, pc := range h.peerSnapshot() {
		sock := pc.sockPath
		dialer := websocket.Dialer{
			HandshakeTimeout: peerDialTimeout,
			NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: peerDialTimeout}).DialContext(ctx, "unix", sock)
			},
		}
		up, resp, err := dialer.Dial("ws://peer/nodes/resume/"+url.PathEscape(serverID), nil)
		if err != nil {
			unsure = unsure || (resp == nil && !peerSocketGone(err))
			continue
		}
		if err := up.WriteJSON(forwardedNode{Identity: id, Register: register}); err != nil {
			_ = up.Close()
			unsure = true
			continue
		}
		// The process that serves the streams checks sizes and time; this one only copies.
		conn.SetReadLimit(node.MaxFrameBytes)
		up.SetReadLimit(node.MaxFrameBytes)
		done := make(chan struct{}, 2)
		go copyMessages(up, conn, done)
		go copyMessages(conn, up, done)
		<-done
		_ = up.Close()
		_ = conn.Close()
		<-done
		return true
	}
	return unsure
}

func copyMessages(dst, src *websocket.Conn, done chan<- struct{}) {
	defer func() { done <- struct{}{} }()
	for {
		typ, msg, err := src.ReadMessage()
		if err != nil {
			return
		}
		_ = dst.SetWriteDeadline(time.Now().Add(node.WriteLimit(len(msg))))
		if err := dst.WriteMessage(typ, msg); err != nil {
			return
		}
	}
}

// DisconnectNode cuts a device off at the draining processes too: it was revoked, and a turn
// they still run on it must end.
func (h *PeerHub) DisconnectNode(nodeID string) {
	for _, pc := range h.peerSnapshot() {
		ctx, cancel := context.WithTimeout(context.Background(), peerControlFallbackTimeout)
		_ = doPeerJSON(ctx, pc.client, http.MethodPost, "/nodes/"+url.PathEscape(nodeID)+"/disconnect", json.RawMessage(`{}`), nil)
		cancel()
	}
}
