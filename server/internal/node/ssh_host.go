package node

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// SSH hosts (TON-160) are nodes the server serves itself: their id starts with "ssh-", their
// one target is an SSH target and every command goes over the server's own SSH client with the
// key stored for the host. Nothing on a device (its ~/.ssh/config, agent or keys) is involved.

// SSHHostStore loads an SSH host's target row and opens its stored key.
type SSHHostStore interface {
	SSHTargetForNode(ctx context.Context, nodeID string) (protocol.ExecutionTarget, error)
	OpenSSHHostKey(ctx context.Context, targetID string) ([]byte, error)
}

// IsSSHNodeID reports whether nodeID names an SSH host.
func IsSSHNodeID(nodeID string) bool { return strings.HasPrefix(strings.TrimSpace(nodeID), "ssh-") }

// sshHostNode is the NodeRuntime of one SSH host.
type sshHostNode struct {
	id    string
	store SSHHostStore
}

func (n *sshHostNode) Info() protocol.NodeInfo {
	return protocol.NodeInfo{
		ID:           n.id,
		Name:         n.id,
		Kind:         "ssh",
		Status:       protocol.NodeStatusOnline,
		Capabilities: []string{"ssh"},
		LastSeenAt:   time.Now().UTC().Format(time.RFC3339Nano),
	}
}

// Target builds the SSH target for cfg. The host's key is opened here, at use, so it never sits
// on a target row that might be logged or marshalled.
func (n *sshHostNode) Target(cfg protocol.ExecutionTarget) (target.ExecutionTarget, error) {
	if cfg.Kind != protocol.TargetKindSSH || cfg.NodeID != n.id {
		return nil, fmt.Errorf("ssh host %s runs only its own ssh target", n.id)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	key, err := n.store.OpenSSHHostKey(ctx, cfg.ID)
	if err != nil {
		return nil, target.ErrSSHNeedsKey
	}
	return target.NewSSHTarget(cfg.SSH, key, cfg.DefaultCwd, cfg.Env)
}

var errNotOnSSHHost = errors.New("not available on an SSH host")

func (n *sshHostNode) ReadFile(context.Context, string) ([]byte, error) { return nil, errNotOnSSHHost }

func (n *sshHostNode) HTTPGetLocal(context.Context, string) ([]byte, int, error) {
	return nil, 0, errNotOnSSHHost
}

func (n *sshHostNode) ProxyHTTP(context.Context, ProxyHTTPRequest) (*ProxyHTTPResponse, error) {
	return nil, errNotOnSSHHost
}

func (n *sshHostNode) DiscoverDocker(context.Context) ([]protocol.DockerContainerInfo, error) {
	return nil, errNotOnSSHHost
}

// SetSSHHostStore lets the hub serve SSH host nodes ("ssh-…") from store.
func (h *NodeHub) SetSSHHostStore(store SSHHostStore) {
	h.mu.Lock()
	h.sshStore = store
	h.mu.Unlock()
}

func (h *NodeHub) sshHostNode(id string) (NodeRuntime, bool) {
	if !IsSSHNodeID(id) {
		return nil, false
	}
	h.mu.RLock()
	store := h.sshStore
	h.mu.RUnlock()
	if store == nil {
		return nil, false
	}
	return &sshHostNode{id: strings.TrimSpace(id), store: store}, true
}
