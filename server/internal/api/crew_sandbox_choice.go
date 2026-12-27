package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// crewSandboxChoice reads what a captain chose for a new crew: a sandbox of its own ("" or "new"), any of its crew's
// ("share"), or that of one crew thread (its code or id). It has answered the request when ok is false. place carries it out
// once the thread exists. It never fails the create: when it can't be shared, the crew gets its own and the answer says why.
func (s *Server) crewSandboxChoice(w http.ResponseWriter, r *http.Request, choice string, captain *protocol.Thread, workspaceID string) (place func(context.Context, protocol.Thread) *protocol.CrewSandbox, ok bool) {
	choice = strings.TrimSpace(choice)
	if choice == "" || strings.EqualFold(choice, "new") {
		return func(context.Context, protocol.Thread) *protocol.CrewSandbox { return nil }, true
	}
	if captain == nil || !captain.IsCaptain {
		writeError(w, http.StatusBadRequest, "not_crew", "only a captain's crew can share a sandbox")
		return nil, false
	}
	with, code := "", ""
	if !strings.EqualFold(choice, "share") {
		th, err := s.db.GetThreadByIDOrCode(r.Context(), workspaceID, choice)
		if err != nil || th.CaptainID != captain.ID {
			writeError(w, http.StatusNotFound, "not_found", "no crew of this captain is called "+choice+` (use "new", "share" or a crew thread's code)`)
			return nil, false
		}
		with, code = th.ID, th.Code
	}
	trusted := s.crewWorksForThePerson(r)
	return func(ctx context.Context, crew protocol.Thread) *protocol.CrewSandbox {
		switch {
		case !isCloudTargetID(crew.TargetID) || s.cloudFor(ctx) == nil:
			return &protocol.CrewSandbox{Why: "it doesn't run in a Cloud sandbox"}
		case !trusted:
			return &protocol.CrewSandbox{Why: "work for a message from outside gets a sandbox of its own"}
		}
		row, err := s.cloud.ShareWithCrew(ctx, crew, with)
		var not *sandbox.NotSharedError
		if errors.As(err, &not) {
			return &protocol.CrewSandbox{Why: not.Why}
		}
		if err != nil {
			log.Printf("thread %s: share a sandbox: %s", crew.ID, errkind.Of(err))
			return &protocol.CrewSandbox{Why: "sharing did not work this time"}
		}
		if err := s.bindEverybody(ctx, row.ID); err != nil { // each turn tries it again. Until then its work counts as not proven
			log.Printf("thread %s: note where the work belongs: %s", crew.ID, errkind.Of(err))
		}
		if code == "" {
			code = row.ThreadCode
		}
		return &protocol.CrewSandbox{Shared: true, With: code}
	}, true
}

// crewWorksForThePerson reports whether the turn that creates a crew works for the person themselves. A turn that a message
// from outside started (Lark, a comment on GitHub) does not: its crew never shares a disk with other work.
func (s *Server) crewWorksForThePerson(r *http.Request) bool {
	agent, isAgent := s.steerAgentThread(r)
	if !isAgent {
		return true
	}
	if strings.TrimSpace(agent.IntegrationBotID) != "" {
		return false
	}
	id := s.sendingTurn(r, agent)
	if id == "" {
		return false
	}
	t, err := s.db.GetTurn(r.Context(), id)
	return err == nil && (t.Source == nil || t.Source.Kind != protocol.MessageSourceConnector)
}

// ownRunningFor is how many of the caller's sandboxes run, over all workspaces. It is the only place that decides who hears it: of
// the agents only a captain, which decides whether more crew start.
func (s *Server) ownRunningFor(ctx context.Context, c cloudCaller) *protocol.CloudRunning {
	if c.turnThread != "" {
		if th, err := s.db.GetThread(ctx, c.turnThread); err != nil || !th.IsCaptain {
			return nil
		}
	}
	return s.cloud.RunningOf(ctx, c.userID)
}

// runningBeforeCrew is what the caller hears about their sandboxes with a new crew thread, before that starts one: at the limit it
// waits, and a captain can share a sandbox or wait instead of starting more (TON-495). nil: it needs no place, or the caller may
// not hear it, such as a crew thread that starts another one.
func (s *Server) runningBeforeCrew(ctx context.Context, c cloudCaller, crew protocol.Thread, choice *protocol.CrewSandbox) *protocol.CloudRunning {
	if crew.CaptainID == "" || !isCloudTargetID(crew.TargetID) || (choice != nil && choice.Shared) || s.cloudFor(ctx) == nil {
		return nil
	}
	return s.ownRunningFor(ctx, c)
}

// writeCreatedCrew answers a create. What it says about sandboxes stands beside the thread's own fields.
func writeCreatedCrew(w http.ResponseWriter, created protocol.Thread, first *protocol.FirstMessage, choice *protocol.CrewSandbox, running *protocol.CloudRunning) {
	if first == nil && choice == nil && running == nil {
		writeJSON(w, http.StatusCreated, created)
		return
	}
	writeJSON(w, http.StatusCreated, struct {
		protocol.Thread
		FirstMessage *protocol.FirstMessage `json:"firstMessage,omitempty"`
		Sandbox      *protocol.CrewSandbox  `json:"crewSandbox,omitempty"`
		OwnRunning   *protocol.CloudRunning `json:"ownRunning,omitempty"`
	}{created, first, choice, running})
}

// PATCH /api/cloud/crew-per-sandbox {crew}: how many crew threads may work in one sandbox (owners and admins; 0 = unset).
func (s *Server) handleSetCrewPerSandbox(w http.ResponseWriter, r *http.Request) {
	if s.cloudFor(r.Context()) == nil {
		writeError(w, http.StatusServiceUnavailable, protocol.CloudErrUnavailable, "Cloud is not enabled on this server")
		return
	}
	c := s.cloudCallerOf(r)
	if !c.admin || c.turnThread != "" {
		writeError(w, http.StatusForbidden, "forbidden", "only workspace owners and admins can change how many crew share a sandbox")
		return
	}
	var in protocol.CrewPerSandboxInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	switch err := s.cloud.SetCrewPerSandbox(r.Context(), c.workspaceID, in.Crew); {
	case errors.Is(err, sandbox.ErrSharingOff):
		writeError(w, http.StatusConflict, "sharing_off", err.Error())
		return
	case errors.Is(err, sandbox.ErrCrewPerSandbox):
		writeError(w, http.StatusUnprocessableEntity, "out_of_range", err.Error())
		return
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "workspace not found")
		return
	case err != nil:
		handleDBError(w, err, "could not save it")
		return
	}
	out := s.cloud.ConfigView(r.Context(), c.workspaceID)
	out.CanSetDefaultSize = true
	writeJSON(w, http.StatusOK, out)
}
