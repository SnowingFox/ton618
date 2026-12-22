package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// The operator holds new turns while an update is installed (TON-386): /api/admin/turn-hold. The rules
// are in the database (migration 096), where a deploy script can use them too.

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
	s.writeTurnHold(w, r, st, err)
}

// handleHoldTurns: {minutes, changeEnd}. The database checks the length. A hold that is on is returned as
// it is, unless changeEnd moves its end.
func (s *Server) handleHoldTurns(w http.ResponseWriter, r *http.Request) {
	if !s.requireTurnHoldOperator(w, r) {
		return
	}
	var in struct {
		Minutes   int32 `json:"minutes"`
		ChangeEnd bool  `json:"changeEnd"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	hold := s.coordinator.HoldTurns
	if in.ChangeEnd {
		hold = s.coordinator.ChangeHoldEnd
	}
	st, err := hold(r.Context(), s.callerUserID(r), int(in.Minutes))
	s.writeTurnHold(w, r, st, err)
}

func (s *Server) handleResumeTurns(w http.ResponseWriter, r *http.Request) {
	if !s.requireTurnHoldOperator(w, r) {
		return
	}
	st, err := s.coordinator.ResumeTurns(r.Context(), s.callerUserID(r))
	s.writeTurnHold(w, r, st, err)
}

func (s *Server) writeTurnHold(w http.ResponseWriter, r *http.Request, st db.TurnHoldStatus, err error) {
	switch {
	case errors.Is(err, db.ErrTurnHoldInput):
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	case errors.Is(err, turn.ErrHoldUnavailable):
		writeError(w, http.StatusServiceUnavailable, "turn_hold_failed", err.Error())
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, "turn_hold_failed", err.Error())
		return
	}
	at := func(t *time.Time) string {
		if t == nil {
			return ""
		}
		return t.UTC().Format(time.RFC3339)
	}
	who := func(by string) string {
		name, _ := s.holdActor(r.Context(), by)
		return name
	}
	writeJSON(w, http.StatusOK, protocol.TurnHold{Active: st.Active, Ready: st.Ready, StartedAt: at(st.StartedAt), StartedBy: who(st.StartedBy), Reason: st.Reason,
		HeldUntil: at(st.HeldUntil), EndedAt: at(st.EndedAt), EndedBy: who(st.EndedBy), EndedReason: st.EndedReason, RunningTurns: st.RunningTurns,
		AwaitingPerson: st.AwaitingPerson, UnsavedUpdates: st.UnsavedUpdates, StartingSandboxes: st.StartingSandboxes, WaitingMessages: st.WaitingMessages, WaitingThreads: st.WaitingThreads})
}

// holdActor names who changed the hold: a person, or a script by what it calls itself.
func (s *Server) holdActor(ctx context.Context, by string) (name string, person bool) {
	if by == "" || s.db == nil {
		return by, false
	}
	u, err := s.db.GetUser(ctx, by)
	if err != nil {
		return by, false
	}
	return firstNonEmptyString(strings.TrimSpace(u.Name), u.Email, by), true
}

// auditTurnHold writes a change of the hold to the audit log, whoever made it: the operator here, or a
// deploy script in the database.
func (s *Server) auditTurnHold(ch db.TurnHoldChange) {
	if s.telemetry == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	kind, actor := "script", ch.By
	if _, person := s.holdActor(ctx, ch.By); person {
		kind = string(auth.PrincipalUser)
	} else if ch.By == "" {
		kind, actor = "system", "system"
	}
	detail := map[string]any{"running_turns": ch.RunningTurns}
	if ch.Reason != "" {
		detail["reason"] = ch.Reason
	}
	if ch.HeldUntil != nil {
		detail["held_until"] = ch.HeldUntil.UTC().Format(time.RFC3339)
	}
	s.telemetry.Audit(telemetry.AuditEntry{Time: ch.At.UTC(), WorkspaceID: s.workspaceID, ActorKind: kind, ActorID: actor,
		Action: "turns." + ch.Action, Resource: "server", Outcome: "allowed", Detail: detail})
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
