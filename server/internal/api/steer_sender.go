package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// withSteerSenderOf records who sent a message through POST /turns or /steer (TON-332). An
// agent's `ton` CLI call (its turn token, or the owner's key with the acting-thread header)
// carries the same user identity as the owner but is not the owner's message: it is recorded
// with the agent's thread as its structured source, so it folds only with that agent's own
// steers and renders as that thread's message. Everyone else typed it themselves.
func (s *Server) withSteerSenderOf(ctx context.Context, r *http.Request) context.Context {
	if agent, isAgent := s.steerAgentThread(r); isAgent {
		return turn.WithSteerSource(ctx, agentThreadSource(agent), false)
	}
	return turn.WithSteerSource(ctx, nil, true)
}

// steerAgentThread is the agent thread a message comes from, by the same rules as issueActor: a
// turn token acts as its own thread; the local owner or a signed-in user acts as the thread named
// by ActingThreadHeader when mayActAsThread allows it (agents on a paired device run `ton` with
// their owner's sign-in). Anyone else is a person typing.
func (s *Server) steerAgentThread(r *http.Request) (protocol.Thread, bool) {
	p := auth.FromContext(r.Context())
	threadID := ""
	switch p.Kind {
	case auth.PrincipalTurn:
		threadID = strings.TrimSpace(p.ThreadID)
	case auth.PrincipalLocalOwner, auth.PrincipalUser:
		threadID = strings.TrimSpace(r.Header.Get(ActingThreadHeader))
	}
	if threadID == "" {
		return protocol.Thread{}, false
	}
	var th protocol.Thread
	var err error
	if s.db != nil {
		th, err = s.db.GetThread(r.Context(), threadID)
	}
	if p.Kind == auth.PrincipalTurn {
		// The token itself names the thread: without its row (title, code) it is still that
		// thread's message, never the person whose identity the token carries.
		if s.db == nil || err != nil {
			return protocol.Thread{ID: threadID}, true
		}
		return th, true
	}
	if s.db == nil || err != nil || !s.mayActAsThread(r.Context(), p, th) {
		return protocol.Thread{}, false
	}
	return th, true
}

// agentThreadSource is the structured sender of a message an agent thread sent.
func agentThreadSource(th protocol.Thread) *protocol.MessageSource {
	return &protocol.MessageSource{
		Kind:       protocol.MessageSourceThread,
		ThreadID:   th.ID,
		ThreadCode: strings.TrimSpace(th.Code),
		Title:      strings.TrimSpace(th.Title),
		IsBot:      th.IsCaptain,
	}
}
