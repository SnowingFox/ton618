package api

import (
	"context"
	"errors"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// endSandboxOnRequest ends a sandbox for the person who asked. When ton618 refused to push its branch, the
// sandbox is paused instead, and the error tells them why and until when.
func (s *Server) endSandboxOnRequest(ctx context.Context, id string, actor sandbox.Actor) (db.CloudSandboxRow, error) {
	out, err := s.cloud.Kill(ctx, id, actor, protocol.CloudEndRequest)
	switch {
	case err == nil:
		s.flushSandboxShellSessions(id, "sandbox_ended")
	case errors.Is(err, sandbox.ErrNotPushed):
		if out.State == protocol.CloudSandboxPaused {
			s.flushSandboxShellSessions(id, "paused")
		}
		return out, errors.New("Not pushed" + strings.TrimPrefix(err.Error(), sandbox.ErrNotPushed.Error()))
	}
	return out, err
}
