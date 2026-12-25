package api

import (
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
)

// causedBy is the person who is confirmed to have caused what this request starts, "" when that is not known
// (TON-499). A person's own request: that person. An agent's: whoever caused its turn, never just the person it acts
// for. What starts a turn passes it on, and the turn stores it (turns.caused_by).
func (s *Server) causedBy(r *http.Request) string {
	p := auth.FromContext(r.Context())
	switch p.Kind {
	case auth.PrincipalTurn:
		return p.CausedBy
	case auth.PrincipalLocalOwner, auth.PrincipalUser:
	default:
		return ""
	}
	person := s.principalUserID(p)
	if strings.TrimSpace(r.Header.Get(ActingThreadHeader)) == "" {
		return person
	}
	// An agent on a person's own computer calls with that person's sign-in and names its thread and turn. They are
	// only what it says, so they can confirm this person and nobody else.
	agent, ok := s.steerAgentThread(r)
	if !ok || s.db == nil {
		return ""
	}
	rec, err := s.db.GetTurn(r.Context(), s.sendingTurn(r, agent))
	if err != nil || rec.ThreadID != agent.ID || rec.CausedBy != person {
		return ""
	}
	return person
}
