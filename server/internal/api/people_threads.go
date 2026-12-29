package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A thread that a person opened is theirs (TON-620): captains and their crew read it, and start crew of their own to follow it
// up. The person can still add it to a crew in the app.

const (
	errCodePersonThread = "person_thread"
	personThreadMessage = "A person opened this thread, so you can only read it. Start your own crew thread for this."
)

type captainAgentKey struct{}

// withCaptainAgent notes in the request's context that an agent of a captain is calling. A turn token says so itself. On a
// person's own computer the `ton` CLI calls with that person's sign-in and names its thread (ActingThreadHeader).
func (s *Server) withCaptainAgent(r *http.Request, p auth.Principal) *http.Request {
	id := ""
	switch p.Kind {
	case auth.PrincipalTurn:
		id = p.ThreadID
	case auth.PrincipalLocalOwner, auth.PrincipalUser:
		id = strings.TrimSpace(r.Header.Get(ActingThreadHeader))
	}
	if id == "" || s.db == nil || !s.worksForCaptain(r.Context(), id) {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), captainAgentKey{}, true))
}

// isCaptainAgent: withCaptainAgent noted an agent of a captain.
func isCaptainAgent(ctx context.Context) bool {
	agent, _ := ctx.Value(captainAgentKey{}).(bool)
	return agent
}

// worksForCaptain: the thread is a captain, its crew, one of its chats, or a side thread of these. An agent whose thread
// can't be found counts as one: nothing says that it may do more.
func (s *Server) worksForCaptain(ctx context.Context, threadID string) bool {
	th, err := s.db.GetThread(ctx, threadID)
	return err != nil || !s.isPersonThread(ctx, th)
}

// isPersonThread: no captain has the thread, and it is none itself. A side thread is what its parent is, and a thread that
// another agent started is what that one's thread is: the threads of a person's own agent are that person's too.
func (s *Server) isPersonThread(ctx context.Context, t protocol.Thread) bool {
	if parent, ok := s.sideThreadParent(ctx, t); ok {
		t = parent
	}
	for range 8 { // crew of crew; the limit only ends a loop in the data
		if t.IsCaptain || strings.TrimSpace(t.IntegrationBotID) != "" {
			return false
		}
		above := strings.TrimSpace(t.CaptainID)
		if above == "" {
			return true
		}
		next, err := s.db.GetThread(ctx, above)
		if err != nil {
			return false
		}
		t = next
	}
	return false
}

// readsOnly: ctx is a request of a captain's agent, and t is a thread that a person opened.
func (s *Server) readsOnly(ctx context.Context, t protocol.Thread) bool {
	return isCaptainAgent(ctx) && s.isPersonThread(ctx, t)
}

func writePersonThread(w http.ResponseWriter) {
	writeError(w, http.StatusForbidden, errCodePersonThread, personThreadMessage)
}

// refusePersonThread writes the refusal of any change to /threads/{id} that r may not make. A thread that the caller can't see
// is left to the handler, so nobody learns here that it exists.
func (s *Server) refusePersonThread(w http.ResponseWriter, r *http.Request, p auth.Principal) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead || !isCaptainAgent(r.Context()) {
		return false
	}
	rest, ok := strings.CutPrefix(r.URL.Path, "/api/threads/")
	if !ok {
		return false
	}
	id, _, _ := strings.Cut(rest, "/")
	th, err := s.db.GetThread(r.Context(), id)
	if err != nil || !s.canAccessThread(p, th) || !s.readsOnly(r.Context(), th) {
		return false
	}
	s.auditDenied(r, p, "a captain's agent changes a person's thread "+th.ID)
	writePersonThread(w)
	return true
}
