package api

import (
	"context"
	"net/http"

	"github.com/SnowingFox/ton618/server/internal/turn"
)

// withSteerSenderOf records whether a message sent through POST /turns or /steer was typed by a
// person (TON-332). An agent's `ton` CLI call (its turn token, or the local owner key with the
// acting-thread header) is not a person's message, even without a structured source; the
// transcript only draws a steer as a person's bubble when the server marked it so.
func (s *Server) withSteerSenderOf(ctx context.Context, r *http.Request) context.Context {
	_, isAgent := s.agentSenderThread(r)
	return turn.WithSteerSource(ctx, nil, !isAgent)
}
