package api

import (
	"net/http"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// auditSideQuestion records who asked a side question in th and which program answers it, before that program starts. A side
// question starts an agent and leaves no turn. The question itself is never part of the record.
func (s *Server) auditSideQuestion(r *http.Request, th protocol.Thread) {
	if s.telemetry == nil {
		return
	}
	kind, id := s.requestActor(r)
	detail := map[string]any{"program": string(th.Harness)}
	if p := auth.FromContext(r.Context()); p.TurnID != "" { // an agent asked, in this turn
		detail["byThreadId"], detail["byTurnId"] = p.ThreadID, p.TurnID
	}
	ws := th.WorkspaceID
	if ws == "" {
		ws = s.workspaceID
	}
	s.telemetry.Audit(telemetry.AuditEntry{Time: time.Now().UTC(), WorkspaceID: ws, ActorKind: kind, ActorID: id,
		Action: "side_question.asked", Resource: "thread:" + th.ID, Outcome: "allowed", Detail: detail})
}
