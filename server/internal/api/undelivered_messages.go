package api

import (
	"context"
	"net/http"
)

// undeliveredMessages is part of the answer to whoever archived a thread: how many messages still waited there (TON-645).
type undeliveredMessages struct {
	Count int `json:"undeliveredMessages,omitempty"`
}

// settleArchived is turn.Coordinator.SettleArchived.
func (s *Server) settleArchived(ctx context.Context, threadID string) int {
	if s.coordinator == nil {
		return 0
	}
	return s.coordinator.SettleArchived(ctx, threadID)
}

// writeUndelivered answers a request that has nothing else to say.
func writeUndelivered(w http.ResponseWriter, n int) {
	if n == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	writeJSON(w, http.StatusOK, undeliveredMessages{n})
}
