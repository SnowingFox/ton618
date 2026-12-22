package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// The operator holds new turns while an update is installed (TON-386): /api/admin/turn-hold.

func (s *Server) mountTurnHoldRoutes(r chi.Router) {
	r.Get("/turn-hold", s.handleGetTurnHold)
	r.Post("/turn-hold", s.handleHoldTurns)
	r.Post("/turn-hold/resume", s.handleResumeTurns)
}

// requireTurnHoldOperator: the server operator, never an agent acting for them.
func (s *Server) requireTurnHoldOperator(w http.ResponseWriter, r *http.Request) bool {
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "operator_only", "Only the server operator can do this")
		return false
	}
	if !s.requireBillingOperator(w, r) {
		return false
	}
	if s.coordinator == nil {
		writeError(w, http.StatusServiceUnavailable, "unavailable", "turns are not available")
		return false
	}
	return true
}

func (s *Server) handleGetTurnHold(w http.ResponseWriter, r *http.Request) {
	if !s.requireTurnHoldOperator(w, r) {
		return
	}
	st, err := s.coordinator.TurnHoldStatus(r.Context())
	writeTurnHold(w, st, err)
}

func (s *Server) handleHoldTurns(w http.ResponseWriter, r *http.Request) {
	if !s.requireTurnHoldOperator(w, r) {
		return
	}
	var in struct {
		Minutes int `json:"minutes"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	most := int(turn.MaxTurnHold / time.Minute)
	if in.Minutes == 0 {
		in.Minutes = int(turn.DefaultTurnHold / time.Minute)
	}
	if in.Minutes < 1 || in.Minutes > most {
		writeError(w, http.StatusBadRequest, "validation_error", fmt.Sprintf("minutes must be 1..%d", most))
		return
	}
	st, err := s.coordinator.HoldTurns(r.Context(), s.callerUserID(r), time.Duration(in.Minutes)*time.Minute)
	if err == nil {
		s.audit(r, "turns.hold", "server", "allowed", map[string]any{"minutes": in.Minutes, "running_turns": st.RunningTurns})
	}
	writeTurnHold(w, st, err)
}

func (s *Server) handleResumeTurns(w http.ResponseWriter, r *http.Request) {
	if !s.requireTurnHoldOperator(w, r) {
		return
	}
	st, err := s.coordinator.ResumeTurns(r.Context())
	if err == nil {
		s.audit(r, "turns.resume", "server", "allowed", map[string]any{"waiting_messages": st.WaitingMessages})
	}
	writeTurnHold(w, st, err)
}

func writeTurnHold(w http.ResponseWriter, st turn.TurnHoldStatus, err error) {
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, turn.ErrHoldUnavailable) {
			status = http.StatusServiceUnavailable
		}
		writeError(w, status, "turn_hold_failed", err.Error())
		return
	}
	at := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	writeJSON(w, http.StatusOK, protocol.TurnHold{Active: st.Active, StartedAt: at(st.StartedAt), StartedBy: st.StartedBy, HeldUntil: at(st.HeldUntil),
		EndedAt: at(st.EndedAt), EndedReason: st.EndedReason, RunningTurns: st.RunningTurns, AwaitingPerson: st.AwaitingPerson,
		WaitingMessages: st.WaitingMessages, WaitingThreads: st.WaitingThreads})
}

// writeQueued answers a send that waits on the server: 202 {queued}.
func writeQueued(w http.ResponseWriter, q *protocol.QueuedMessage) {
	writeJSON(w, http.StatusAccepted, struct {
		Queued *protocol.QueuedMessage `json:"queued"`
	}{Queued: q})
}

// checkQueuedSender re-checks a person's write access when their stored message is about to start.
func (s *Server) checkQueuedSender(ctx context.Context, t protocol.Thread, userID string) error {
	if s.db == nil {
		return nil
	}
	if s.cfg.AuthMode == "jwt" || userID != s.userID {
		if _, err := s.memberRole(ctx, t.WorkspaceID, userID); err != nil {
			if errors.Is(err, db.ErrNotFound) {
				return turn.ErrSenderLostAccess
			}
			return err
		}
	}
	p, ok := s.runAsPrincipal(ctx, t.WorkspaceID, userID)
	if !ok || !s.canWriteThread(ctx, p, t) {
		return turn.ErrSenderLostAccess
	}
	return nil
}
