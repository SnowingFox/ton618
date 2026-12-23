package api

import "github.com/SnowingFox/ton618/server/internal/protocol"

// membersChanged tells everybody in the workspace that somebody was invited or joined, without
// saying who. Open pages then ask again who else can see a thread (onlyViewer).
func (s *Server) membersChanged(workspaceID string) {
	if s.realtimeHub != nil && workspaceID != "" {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{Type: "workspace.members_changed", WorkspaceID: workspaceID})
	}
}
