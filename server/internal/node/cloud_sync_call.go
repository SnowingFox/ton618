package node

import "github.com/SnowingFox/ton618/server/internal/cloudsync"

// CloudSyncCall is the way to the agent nodeID for a transfer. ok is false when it is not connected, or can't do that.
func (h *NodeHub) CloudSyncCall(nodeID string) (call cloudsync.Call, ok bool) {
	rt, found := h.GetNode(nodeID)
	if !found {
		return nil, false
	}
	cs, ok := rt.(CloudSyncRuntime)
	if !ok {
		return nil, false
	}
	return cs.CloudSync, true
}
