package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines"
	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
	"github.com/SnowingFox/ton618/server/internal/telemetry"
)

// errMachineAsleep is returned by target resolution when the target belongs to a cloud machine
// that is not awake: target browsing (files, git, branches, skills, probes) must never wake a
// machine (and bill it); only a turn or an explicit Wake does.
var errMachineAsleep = errors.New("machine is asleep")

// machineAsleep reports whether targetID is a managed cloud machine that is not awake.
func (s *Server) machineAsleep(ctx context.Context, targetID string) bool {
	if s.machines == nil || strings.TrimSpace(targetID) == "" {
		return false
	}
	return s.machines.IsAsleep(ctx, targetID)
}

func writeMachineAsleep(w http.ResponseWriter) {
	writeError(w, http.StatusConflict, "machine_asleep", "this cloud machine is asleep; wake it (or send a message) to use it")
}

// mountMachineRoutes mounts the machines overview. Every cloud thread has its own sandbox,
// created with the thread (POST /api/threads runOn "cloud") and deleted when the thread is
// archived or deleted, so there is no standalone create, sleep, keep-awake, checkpoint, restore
// or delete here. Wake stays: the thread footer starts its own sleeping sandbox.
func (s *Server) mountMachineRoutes(api chi.Router) {
	api.Get("/machines/config", s.handleMachinesConfig)
	api.Get("/machines", s.handleListMachines)
	api.Get("/machines/{id}", s.handleGetMachine)
	api.Patch("/machines/{id}", s.handleUpdateMachine)
	api.Post("/machines/{id}/wake", s.handleWakeMachine)
	api.Get("/machines/{id}/events", s.handleMachineEvents)
	api.Get("/machines/{id}/metrics", s.handleMachineMetrics)
}

func (s *Server) requireMachines(w http.ResponseWriter) bool {
	if s.machines == nil {
		writeError(w, http.StatusServiceUnavailable, "machines_disabled", "cloud machines are not enabled on this server")
		return false
	}
	return true
}

// machineWorkspace is the caller's workspace (principal) with the server default as fallback.
func (s *Server) machineWorkspace(r *http.Request) (string, string) {
	p := auth.FromContext(r.Context())
	ws, user := p.WorkspaceID, p.UserID
	if ws == "" {
		ws = s.workspaceID
	}
	if user == "" {
		user = s.userID
	}
	return ws, user
}

// loadMachine fetches a machine and checks it belongs to the caller's workspace.
func (s *Server) loadMachine(w http.ResponseWriter, r *http.Request, full bool) (lifecycle.MachineDetail, bool) {
	id := chi.URLParam(r, "id")
	d, err := s.machines.Detail(r.Context(), id, full)
	if err != nil {
		writeMachineError(w, err)
		return lifecycle.MachineDetail{}, false
	}
	ws, _ := s.machineWorkspace(r)
	if d.WorkspaceID != "" && d.WorkspaceID != ws {
		writeError(w, http.StatusNotFound, "not_found", "machine not found")
		return lifecycle.MachineDetail{}, false
	}
	return d, true
}

// writeMachineError maps controller errors to HTTP responses.
func writeMachineError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, machines.ErrMachineNotFound), errors.Is(err, db.ErrNotFound), errors.Is(err, machines.ErrCheckpointNotFound):
		writeError(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, machines.ErrDeleted):
		writeError(w, http.StatusGone, "machine_deleted", err.Error())
	case errors.Is(err, lifecycle.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
	case errors.Is(err, machines.ErrOutOfCredits):
		writeError(w, http.StatusPaymentRequired, "out_of_credits", err.Error())
	case errors.Is(err, machines.ErrCapacity):
		writeError(w, http.StatusConflict, "machine_capacity", err.Error())
	case errors.Is(err, lifecycle.ErrMachineBusy):
		writeError(w, http.StatusConflict, "machine_busy", err.Error())
	case errors.Is(err, lifecycle.ErrNotReady):
		writeError(w, http.StatusConflict, "machine_asleep", err.Error())
	case errors.Is(err, machines.ErrStateConflict):
		writeError(w, http.StatusConflict, "state_conflict", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "machine_error", err.Error())
	}
}

func (s *Server) handleMachinesConfig(w http.ResponseWriter, r *http.Request) {
	if s.machines == nil {
		// Machines off: the UI still renders the page with an explanatory empty state.
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": false, "sizes": []any{}, "providers": []any{}, "defaultProvider": "docker",
			"policy": lifecycle.PolicyView{},
		})
		return
	}
	ws, _ := s.machineWorkspace(r)
	writeJSON(w, http.StatusOK, s.machines.Config(r.Context(), ws))
}

func (s *Server) handleListMachines(w http.ResponseWriter, r *http.Request) {
	if s.machines == nil {
		writeJSON(w, http.StatusOK, []any{})
		return
	}
	ws, _ := s.machineWorkspace(r)
	list, err := s.machines.List(r.Context(), ws, strings.TrimSpace(r.URL.Query().Get("projectId")))
	if err != nil {
		writeMachineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (s *Server) handleGetMachine(w http.ResponseWriter, r *http.Request) {
	if !s.requireMachines(w) {
		return
	}
	if d, ok := s.loadMachine(w, r, true); ok {
		writeJSON(w, http.StatusOK, d)
	}
}

func (s *Server) handleUpdateMachine(w http.ResponseWriter, r *http.Request) {
	if !s.requireMachines(w) {
		return
	}
	d, ok := s.loadMachine(w, r, false)
	if !ok {
		return
	}
	var in struct {
		Name *string `json:"name"`
		Size *string `json:"size"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	out, err := s.machines.Update(r.Context(), d.ID, in.Name, in.Size)
	if err != nil {
		writeMachineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleWakeMachine(w http.ResponseWriter, r *http.Request) {
	s.machineAction(w, r, func(ctx context.Context, id string) (lifecycle.MachineDetail, error) {
		return s.machines.Wake(ctx, id)
	})
}

// machineAction loads the machine (workspace check), runs fn and returns the fresh detail.
func (s *Server) machineAction(w http.ResponseWriter, r *http.Request, fn func(ctx context.Context, id string) (lifecycle.MachineDetail, error)) {
	if !s.requireMachines(w) {
		return
	}
	d, ok := s.loadMachine(w, r, false)
	if !ok {
		return
	}
	out, err := fn(r.Context(), d.ID)
	if err != nil {
		writeMachineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleMachineEvents(w http.ResponseWriter, r *http.Request) {
	if !s.requireMachines(w) {
		return
	}
	d, ok := s.loadMachine(w, r, false)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	events, err := s.adminQuery().MachineEvents(r.Context(), d.ID, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "telemetry_error", err.Error())
		return
	}
	if events == nil {
		events = []telemetry.Event{}
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleMachineMetrics(w http.ResponseWriter, r *http.Request) {
	if !s.requireMachines(w) {
		return
	}
	d, ok := s.loadMachine(w, r, false)
	if !ok {
		return
	}
	window := time.Hour
	if raw := strings.TrimSpace(r.URL.Query().Get("range")); raw != "" {
		parsed, err := time.ParseDuration(raw)
		if err != nil || parsed <= 0 || parsed > 7*24*time.Hour {
			writeError(w, http.StatusBadRequest, "validation_error", "range must be a duration such as 1h or 24h")
			return
		}
		window = parsed
	}
	since := time.Now().Add(-window)
	samples, err := s.adminQuery().MachineMetrics(r.Context(), d.ID, since)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "telemetry_error", err.Error())
		return
	}
	samples = mergeMetricSamples(samples, s.RecentMetrics(d.ID, since))
	writeJSON(w, http.StatusOK, map[string]any{"machineId": d.ID, "samples": samples})
}

// audit records an admin-relevant action (no secrets).
func (s *Server) audit(r *http.Request, action, resource, outcome string, detail map[string]any) {
	if s.telemetry == nil {
		return
	}
	p := auth.FromContext(r.Context())
	ws := p.WorkspaceID
	if ws == "" {
		ws = s.workspaceID
	}
	actor := p.UserID
	if actor == "" {
		actor = string(p.Kind)
	}
	s.telemetry.Audit(telemetry.AuditEntry{Time: time.Now().UTC(), WorkspaceID: ws, ActorKind: string(p.Kind), ActorID: actor,
		Action: action, Resource: resource, Outcome: outcome, Detail: detail})
}
