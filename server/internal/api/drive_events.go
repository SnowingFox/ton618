package api

import (
	"context"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// driveUpdatedEvent builds a realtime WorkspaceEvent for a captain's Drive mutation, scoped to the
// users who may see the captain (TON-270). Fails closed when the captain cannot be loaded, belongs
// to a different workspace, or is private with an empty audience — never falling back to
// workspace-wide delivery.
func (s *Server) driveUpdatedEvent(ctx context.Context, workspaceID, captainID string) (protocol.WorkspaceEvent, bool) {
	workspaceID = strings.TrimSpace(workspaceID)
	captainID = strings.TrimSpace(captainID)
	if s.db == nil || workspaceID == "" || captainID == "" {
		return protocol.WorkspaceEvent{}, false
	}
	captain, err := s.db.GetThread(ctx, captainID)
	if err != nil {
		return protocol.WorkspaceEvent{}, false
	}
	if captain.WorkspaceID != workspaceID {
		return protocol.WorkspaceEvent{}, false
	}
	ev := protocol.WorkspaceEvent{
		WorkspaceID: workspaceID,
		Type:        protocol.DriveUpdatedEvent,
		ThreadID:    captain.ID,
		TS:          time.Now().UTC().Format(time.RFC3339Nano),
	}
	if !ev.ScopeToThread(captain) {
		return protocol.WorkspaceEvent{}, false
	}
	return ev, true
}

func (s *Server) broadcastDriveUpdated(workspaceID, captainID string) {
	if s.realtimeHub == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if ev, ok := s.driveUpdatedEvent(ctx, workspaceID, captainID); ok {
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
}
