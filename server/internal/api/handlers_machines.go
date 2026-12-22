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

func (s *Server) mountMachineRoutes(api chi.Router) {
	api.Get("/machines/config", s.handleMachinesConfig)
	api.Get("/machines", s.handleListMachines)
	api.Post("/machines", s.handleCreateMachine)
	api.Get("/machines/{id}", s.handleGetMachine)
	api.Patch("/machines/{id}", s.handleUpdateMachine)
	api.Delete("/machines/{id}", s.handleDeleteMachine)
	api.Post("/machines/{id}/wake", s.handleWakeMachine)
	api.Post("/machines/{id}/sleep", s.handleSleepMachine)
	api.Post("/machines/{id}/keep-awake", s.handleKeepMachineAwake)
	api.Delete("/machines/{id}/keep-awake", s.handleCancelKeepAwake)
	api.Post("/machines/{id}/checkpoint", s.handleCheckpointMachine)
	api.Post("/machines/{id}/restore", s.handleRestoreMachine)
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

// machineWorkspace is the caller's workspace and user (principal), with the server defaults as
// fallback in local mode only: in jwt mode a principal without a workspace matches nothing.
func (s *Server) machineWorkspace(r *http.Request) (string, string) {
	return s.callerWorkspaceID(r), s.callerUserID(r)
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
	case errors.Is(err, lifecycle.ErrNoProvider):
		writeError(w, http.StatusServiceUnavailable, "machines_unavailable", err.Error())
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
		// Machines off: the UI renders the section's "turned off" state. No policy: a zero policy
		// read as "sleeps after 1s idle · hibernates after 1s" (TON-130 F6).
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": false, "sizes": []any{}, "providers": []any{}, "defaultProvider": "docker",
			"policy": nil,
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

func (s *Server) handleCreateMachine(w http.ResponseWriter, r *http.Request) {
	if !s.requireMachines(w) {
		return
	}
	var in struct {
		Name          string `json:"name"`
		ProjectID     string `json:"projectId"`
		EnvironmentID string `json:"environmentId"`
		Size          string `json:"size"`
		Provider      string `json:"provider"`
		Start         *bool  `json:"start"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	ws, user := s.machineWorkspace(r)
	// TON-104: a machine boots its project's environment (repos, setup scripts, prebuild
	// snapshot); never another workspace's.
	if !s.projectAccessibleBy(r, in.ProjectID) {
		writeError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}
	if s.refuseCloudProject(r.Context(), w, in.ProjectID, newCloudMachine) {
		return
	}
	if envID := strings.TrimSpace(in.EnvironmentID); envID != "" {
		if s.envs == nil {
			writeError(w, http.StatusNotFound, "not_found", "environment not found")
			return
		}
		if !s.requireAccessibleEnvironment(w, r, envID) {
			return
		}
	}
	start := in.Start == nil || *in.Start
	d, err := s.machines.Create(r.Context(), lifecycle.CreateInput{
		WorkspaceID: ws, OwnerUserID: user, Name: strings.TrimSpace(in.Name), ProjectID: strings.TrimSpace(in.ProjectID),
		EnvironmentID: strings.TrimSpace(in.EnvironmentID), Size: strings.TrimSpace(in.Size), Provider: strings.TrimSpace(in.Provider),
		Start: start,
	})
	if err != nil {
		writeMachineError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, d)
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

func (s *Server) handleDeleteMachine(w http.ResponseWriter, r *http.Request) {
	if !s.requireMachines(w) {
		return
	}
	d, ok := s.loadMachine(w, r, false)
	if !ok {
		return
	}
	if err := s.machines.Delete(r.Context(), d.ID); err != nil {
		writeMachineError(w, err)
		return
	}
	s.audit(r, "machine.delete", "machine:"+d.ID, "allowed", nil)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleWakeMachine(w http.ResponseWriter, r *http.Request) {
	s.machineAction(w, r, func(ctx context.Context, id string) (lifecycle.MachineDetail, error) {
		return s.machines.Wake(ctx, id)
	})
}

func (s *Server) handleSleepMachine(w http.ResponseWriter, r *http.Request) {
	s.machineAction(w, r, func(ctx context.Context, id string) (lifecycle.MachineDetail, error) {
		return s.machines.Sleep(ctx, id, "manual")
	})
}

func (s *Server) handleKeepMachineAwake(w http.ResponseWriter, r *http.Request) {
	if !s.requireMachines(w) {
		return
	}
	var in struct {
		Hours int `json:"hours"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if in.Hours < 0 || in.Hours > 4 {
		writeError(w, http.StatusBadRequest, "validation_error", "hours must be between 1 and 4")
		return
	}
	s.machineAction(w, r, func(ctx context.Context, id string) (lifecycle.MachineDetail, error) {
		return s.machines.KeepAwake(ctx, id, in.Hours)
	})
}

func (s *Server) handleCancelKeepAwake(w http.ResponseWriter, r *http.Request) {
	s.machineAction(w, r, func(ctx context.Context, id string) (lifecycle.MachineDetail, error) {
		return s.machines.CancelKeepAwake(ctx, id)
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

func (s *Server) handleCheckpointMachine(w http.ResponseWriter, r *http.Request) {
	if !s.requireMachines(w) {
		return
	}
	d, ok := s.loadMachine(w, r, false)
	if !ok {
		return
	}
	cp, err := s.machines.Checkpoint(r.Context(), d.ID)
	if err != nil {
		writeMachineError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cp)
}

func (s *Server) handleRestoreMachine(w http.ResponseWriter, r *http.Request) {
	if !s.requireMachines(w) {
		return
	}
	d, ok := s.loadMachine(w, r, false)
	if !ok {
		return
	}
	var in struct {
		CheckpointID string `json:"checkpointId"`
	}
	if err := decodeJSON(r, &in); err != nil || strings.TrimSpace(in.CheckpointID) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "checkpointId is required")
		return
	}
	if err := s.machines.Restore(r.Context(), d.ID, strings.TrimSpace(in.CheckpointID)); err != nil {
		writeMachineError(w, err)
		return
	}
	out, err := s.machines.Detail(r.Context(), d.ID, true)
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

// machineTargetForThread resolves `machineId` on thread creation to the machine's target.
func (s *Server) machineTargetForThread(ctx context.Context, w http.ResponseWriter, r *http.Request, machineID string) (string, bool) {
	if s.machines == nil {
		writeError(w, http.StatusServiceUnavailable, "machines_disabled", "cloud machines are not enabled on this server")
		return "", false
	}
	d, err := s.machines.Detail(ctx, machineID, false)
	if err != nil {
		writeMachineError(w, err)
		return "", false
	}
	ws, _ := s.machineWorkspace(r)
	if d.WorkspaceID != "" && d.WorkspaceID != ws {
		writeError(w, http.StatusNotFound, "not_found", "machine not found")
		return "", false
	}
	if d.State == machines.StateDeleted || d.State == machines.StateDeleting {
		writeError(w, http.StatusGone, "machine_deleted", "machine was deleted")
		return "", false
	}
	if strings.TrimSpace(d.TargetID) == "" {
		writeError(w, http.StatusConflict, "machine_error", "machine has no execution target")
		return "", false
	}
	return d.TargetID, true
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
