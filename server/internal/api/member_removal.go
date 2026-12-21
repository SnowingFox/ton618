package api

import (
	"context"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// afterMemberRemoved cuts what a removed member still holds in memory for the workspace
// (TON-105). db.RemoveWorkspaceMember already revoked their API keys and their devices' node
// tokens; this closes their open sockets, disconnects those devices' live daemons and drops
// the turn tokens minted on their behalf, so nothing authenticated before the removal keeps
// working after it.
func (s *Server) afterMemberRemoved(ctx context.Context, workspaceID, userID string) {
	workspaceID, userID = strings.TrimSpace(workspaceID), strings.TrimSpace(userID)
	if workspaceID == "" || userID == "" {
		return
	}
	sockets, devices, turns := 0, 0, 0
	if s.realtimeHub != nil {
		sockets = s.realtimeHub.DisconnectUser(workspaceID, userID)
	}
	sockets += s.disconnectCloudWSUser(workspaceID, userID)
	s.shellSessions.device.revokeWhere(func(ws, _, uid string) bool {
		return ws == workspaceID && uid == userID
	})
	if s.db != nil && s.nodeHub != nil {
		if ids, err := s.db.ListMemberDeviceIDs(ctx, workspaceID, userID); err == nil {
			for _, id := range ids {
				s.nodeHub.Disconnect(id)
				s.shellSessions.device.revokeWhere(func(ws, nodeID, _ string) bool {
					return ws == workspaceID && nodeID == id
				})
			}
			devices = len(ids)
		}
	}
	// Drop any idle pooled SSH connections that may have been opened with the removed member's key.
	target.CloseSSHConnections()
	if s.authSvc != nil {
		turns = s.authSvc.RevokeUserTurnTokens(ctx, workspaceID, userID)
	}
	// Workstreams (TON-228): they stop being a member of every workstream they were invited to
	// (crew follow), and their queued messages are dropped, so nothing runs as them later.
	s.removeFromWorkstreams(ctx, workspaceID, userID)
	s.dropMemberWorkstreamState(ctx, workspaceID, userID)
	if s.telemetry != nil {
		s.telemetry.Audit(telemetry.AuditEntry{
			Time: time.Now().UTC(), WorkspaceID: workspaceID, ActorKind: "system", ActorID: userID,
			Action: "member.credentials_revoked", Resource: "user:" + userID, Outcome: "allowed",
			Detail: map[string]any{"sockets": sockets, "devices": devices, "turnTokens": turns},
		})
	}
}
