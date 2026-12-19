package api

import (
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// integrationActor returns the integration thread (TON-75) making this request, or a zero thread:
// a turn token issued to an integration thread, or (agents on the server's own computer
// authenticate as the local owner) the `galaxia` CLI's acting-thread header naming one.
func (s *Server) integrationActor(r *http.Request) protocol.Thread {
	if s.db == nil {
		return protocol.Thread{}
	}
	p := auth.FromContext(r.Context())
	id := ""
	switch p.Kind {
	case auth.PrincipalTurn:
		id = p.ThreadID
	case auth.PrincipalLocalOwner:
		id = strings.TrimSpace(r.Header.Get(ActingThreadHeader))
	}
	if id == "" {
		return protocol.Thread{}
	}
	th, err := s.db.GetThread(r.Context(), id)
	if err != nil || th.IntegrationBotID == "" || th.IsCaptain {
		return protocol.Thread{}
	}
	if p.WorkspaceID != "" && th.WorkspaceID != p.WorkspaceID {
		return protocol.Thread{}
	}
	return th
}
