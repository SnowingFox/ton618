package api

import (
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// causedBy is the person who is confirmed to have caused what this request starts, "" when that is not known: cause.
func (s *Server) causedBy(r *http.Request) string { return s.cause(r).By }

// cause is who is confirmed to have caused what this request starts, and how they were signed in (TON-499, TON-528). A
// person's own request: that person, with the credential it came with. An agent's: whoever caused its turn, never just the
// person it acts for, and never as their own message. What starts a turn passes it on, and the turn stores it.
func (s *Server) cause(r *http.Request) protocol.Cause {
	p := auth.FromContext(r.Context())
	switch p.Kind {
	case auth.PrincipalTurn:
		return p.Cause().Follows()
	case auth.PrincipalLocalOwner, auth.PrincipalUser:
	default:
		return protocol.Cause{}
	}
	person := s.principalUserID(p)
	if person == "" {
		return protocol.Cause{}
	}
	if !namesItsThread(r) {
		return protocol.Cause{By: person, Via: p.SignIn(), Directly: true}
	}
	// An agent on a person's own computer calls with that person's sign-in and names its thread and turn. They are
	// only what it says, so they can confirm this person and nobody else, and no better sign-in than this one.
	agent, ok := s.steerAgentThread(r)
	if !ok || s.db == nil {
		return protocol.Cause{}
	}
	rec, err := s.db.GetTurn(r.Context(), s.sendingTurn(r, agent))
	if err != nil || rec.ThreadID != agent.ID || rec.CausedBy != person {
		return protocol.Cause{}
	}
	return protocol.Cause{By: person, Via: p.SignIn()}.With(rec.Cause()).Follows()
}

// namesItsThread: an agent on a person's own computer calls with that person's sign-in and says for which thread.
func namesItsThread(r *http.Request) bool {
	return strings.TrimSpace(r.Header.Get(ActingThreadHeader)) != ""
}

// automationSignIn is how runAs, whom an automation runs as, was signed in for a request that makes, approves or changes it.
// Its runs go back to that (db.AutomationRow.CausedVia). Not known when somebody else is behind the request.
func (s *Server) automationSignIn(r *http.Request, runAs string) protocol.SignIn {
	if c := s.cause(r); c.By != "" && c.By == runAs {
		return c.Via
	}
	return protocol.SignInUnknown
}
