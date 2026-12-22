package api

import (
	"context"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// threadOnlyViewer reports whether userID created t and nobody else can see it now: it is private
// and shared with nobody, or its workspace has no second person, counting pending invitations and
// live invite links as one. The sample ad depends on it, so anything unknown is false.
func (s *Server) threadOnlyViewer(ctx context.Context, t protocol.Thread, userID string) bool {
	if s.db == nil || userID == "" || t.CreatedByUserID != userID || len(t.EditorUserIDs) > 0 {
		return false
	}
	if t.Visibility == "private" {
		return true
	}
	alone, err := s.db.WorkspaceHasOnlyMember(ctx, t.WorkspaceID, userID)
	return err == nil && alone
}
