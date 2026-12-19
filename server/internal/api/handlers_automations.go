package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Automations (scheduled runs) and durable wake-ups (TON-168).
//
// Who may do what:
//   - see an automation: workspace members who can see its target (the captain thread, or the
//     project); 404 otherwise;
//   - Run now: anyone who can see it (it still runs as its run-as user);
//   - edit, enable/disable, delete, Test: its owner (the run-as user / creator) or a workspace
//     admin; approve/reject a captain's draft: the same;
//   - agents (turn tokens): a captain lists, shows and drafts automations for itself (drafts wait
//     for approval), and runs its own; any agent sets wake-ups on its own thread.
//
// A run always acts as the run-as user (TON-105/107): their routes, their devices, their access.

func (s *Server) mountAutomationRoutes(api chi.Router) {
	api.Get("/automations", s.handleListAutomations)
	api.Post("/automations", s.handleCreateAutomation)
	api.Get("/automations/{id}", s.handleGetAutomation)
	api.Patch("/automations/{id}", s.handleUpdateAutomation)
	api.Delete("/automations/{id}", s.handleDeleteAutomation)
	api.Get("/automations/{id}/runs", s.handleListAutomationRuns)
	api.Post("/automations/{id}/run", s.handleRunAutomation(false))
	api.Post("/automations/{id}/test", s.handleRunAutomation(true))
	api.Post("/automations/{id}/approve", s.handleDecideAutomation(true))
	api.Post("/automations/{id}/reject", s.handleDecideAutomation(false))
	api.Post("/automations/{id}/duplicate", s.handleDuplicateAutomation)

	api.Get("/wakeups", s.handleListWakeups)
	api.Delete("/wakeups/{id}", s.handleCancelWakeup)
	api.Get("/threads/{id}/wakeups", s.handleListThreadWakeups)
	api.Post("/threads/{id}/wakeups", s.handleCreateThreadWakeup)
	api.Delete("/threads/{id}/wakeups", s.handleStopThreadWakeups)
}

func (s *Server) requireAutomations(w http.ResponseWriter) bool {
	if s.automations == nil || s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "automations_unavailable", "automations are not available on this server")
		return false
	}
	return true
}

/* -------------------------------------------------------------------------- */
/* Access                                                                     */
/* -------------------------------------------------------------------------- */

// automationVisible: the caller is in the automation's workspace and can see its target.
func (s *Server) automationVisible(r *http.Request, a db.AutomationRecord) bool {
	p := auth.FromContext(r.Context())
	if !s.inCallerWorkspace(p, a.WorkspaceID) {
		return false
	}
	switch protocol.AutomationTargetKind(a.TargetKind) {
	case protocol.AutomationTargetCaptain:
		th, err := s.db.GetThread(r.Context(), a.CaptainID)
		return err == nil && s.canAccessThread(p, th)
	case protocol.AutomationTargetProject:
		proj, err := s.db.GetProject(r.Context(), a.ProjectID)
		return err == nil && s.canAccessProject(p, proj)
	}
	return false
}

// automationEditable: its owner (run-as user or creator) or a workspace admin; a captain's own
// turn edits the automations it drafted for itself.
func (s *Server) automationEditable(r *http.Request, a db.AutomationRecord) bool {
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn {
		th, ok := s.actingThread(r)
		return ok && th.IsCaptain && th.ID == a.CaptainID && a.CreatedByThreadID == th.ID
	}
	if isWorkspaceAdmin(p) {
		return true
	}
	uid := s.principalUserID(p)
	return uid != "" && (uid == a.RunAsUserID || uid == a.CreatedByUserID)
}

// automationApprover: only people decide drafts: its owner or a workspace admin.
func (s *Server) automationApprover(r *http.Request, a db.AutomationRecord) bool {
	p := auth.FromContext(r.Context())
	if p.Kind != auth.PrincipalLocalOwner && p.Kind != auth.PrincipalUser {
		return false
	}
	if isWorkspaceAdmin(p) {
		return true
	}
	uid := s.principalUserID(p)
	return uid != "" && (uid == a.RunAsUserID || uid == a.CreatedByUserID)
}

func (s *Server) loadAutomation(w http.ResponseWriter, r *http.Request) (db.AutomationRecord, bool) {
	if !s.requireAutomations(w) {
		return db.AutomationRecord{}, false
	}
	a, err := s.db.GetAutomation(r.Context(), s.callerWorkspaceID(r), chi.URLParam(r, "id"))
	if err != nil || !s.automationVisible(r, a) {
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			handleDBError(w, err, "automation not found")
			return db.AutomationRecord{}, false
		}
		writeError(w, http.StatusNotFound, "not_found", "automation not found")
		return db.AutomationRecord{}, false
	}
	return a, true
}

func (s *Server) loadEditableAutomation(w http.ResponseWriter, r *http.Request) (db.AutomationRecord, bool) {
	a, ok := s.loadAutomation(w, r)
	if !ok {
		return a, false
	}
	if !s.automationEditable(r, a) {
		s.auditDenied(r, auth.FromContext(r.Context()), "automation edit by a non-owner "+a.ID)
		writeError(w, http.StatusForbidden, "forbidden", "only its owner or a workspace admin can change this automation")
		return db.AutomationRecord{}, false
	}
	return a, true
}

/* -------------------------------------------------------------------------- */
/* Views                                                                      */
/* -------------------------------------------------------------------------- */

func (s *Server) automationViews(r *http.Request, recs []db.AutomationRecord) []protocol.Automation {
	ids := make([]string, len(recs))
	for i, a := range recs {
		ids[i] = a.ID
	}
	from := time.Now().Add(-30 * 24 * time.Hour)
	usage, _ := s.db.AutomationUsageSince(r.Context(), ids, from)
	latest, _ := s.db.LatestAutomationRuns(r.Context(), ids)
	out := make([]protocol.Automation, 0, len(recs))
	for _, a := range recs {
		v := automations.ToProtocol(a)
		if u, ok := usage[a.ID]; ok {
			v.Runs30d, v.CostUSD30d = u.Runs, u.CostUSD
		}
		if lr, ok := latest[a.ID]; ok {
			run := automations.RunToProtocol(lr)
			v.LastRun = &run
		}
		v.CanEdit = s.automationEditable(r, a)
		out = append(out, v)
	}
	return out
}

func (s *Server) automationView(r *http.Request, a db.AutomationRecord) protocol.Automation {
	return s.automationViews(r, []db.AutomationRecord{a})[0]
}

// broadcastAutomation tells clients an automation changed: ids only, to whoever may see its
// target (see broadcastScopedAutomationEvent). Deleted ones are scoped by the copy we still hold.
func (s *Server) broadcastAutomation(evType string, a db.AutomationRecord, _ *protocol.Automation) {
	if s.realtimeHub == nil && s.automationEventSink == nil {
		return
	}
	if evType == "automation.deleted" {
		ev := protocol.WorkspaceEvent{WorkspaceID: a.WorkspaceID, Type: evType, AutomationID: a.ID}
		target := a.CaptainID
		if target == "" {
			target = a.StandingThreadID
		}
		if target != "" {
			th, err := s.db.GetThread(context.Background(), target)
			if err != nil || !ev.ScopeToThread(th) {
				return
			}
		}
		s.emitAutomationEvent(ev)
		return
	}
	s.broadcastScopedAutomationEvent(protocol.WorkspaceEvent{WorkspaceID: a.WorkspaceID, Type: evType, AutomationID: a.ID})
}

/* -------------------------------------------------------------------------- */
/* Handlers                                                                   */
/* -------------------------------------------------------------------------- */

func (s *Server) handleListAutomations(w http.ResponseWriter, r *http.Request) {
	if !s.requireAutomations(w) {
		return
	}
	q := r.URL.Query()
	captain := strings.TrimSpace(q.Get("captainId"))
	if captain != "" {
		id, ok := s.resolveCaptainRef(r, captain)
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", "captain not found")
			return
		}
		captain = id
	}
	limit, _ := strconv.Atoi(q.Get("limit"))
	recs, err := s.db.ListAutomations(r.Context(), db.AutomationFilter{
		WorkspaceID: s.callerWorkspaceID(r),
		CaptainID:   captain,
		ProjectID:   strings.TrimSpace(q.Get("projectId")),
		Enabled:     strings.TrimSpace(q.Get("enabled")),
		Limit:       limit,
	})
	if err != nil {
		handleDBError(w, err, "list automations failed")
		return
	}
	visible := make([]db.AutomationRecord, 0, len(recs))
	mine := q.Get("mine") == "true"
	uid := s.callerUserID(r)
	for _, a := range recs {
		if !s.automationVisible(r, a) {
			continue
		}
		if mine && uid != "" && a.RunAsUserID != uid && a.CreatedByUserID != uid {
			continue
		}
		visible = append(visible, a)
	}
	writeJSON(w, http.StatusOK, s.automationViews(r, visible))
}

func (s *Server) handleGetAutomation(w http.ResponseWriter, r *http.Request) {
	a, ok := s.loadAutomation(w, r)
	if !ok {
		return
	}
	runs, err := s.db.ListAutomationRuns(r.Context(), a.ID, 50)
	if err != nil {
		handleDBError(w, err, "list runs failed")
		return
	}
	usage, _ := s.db.AutomationUsageDays(r.Context(), a.ID, time.Now().Add(-30*24*time.Hour))
	out := protocol.AutomationDetail{Automation: s.automationView(r, a), Runs: []protocol.AutomationRun{}, Usage: usage}
	if out.Usage == nil {
		out.Usage = []protocol.AutomationUsageDay{}
	}
	for _, run := range runs {
		out.Runs = append(out.Runs, automations.RunToProtocol(run))
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleListAutomationRuns(w http.ResponseWriter, r *http.Request) {
	a, ok := s.loadAutomation(w, r)
	if !ok {
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	runs, err := s.db.ListAutomationRuns(r.Context(), a.ID, limit)
	if err != nil {
		handleDBError(w, err, "list runs failed")
		return
	}
	out := make([]protocol.AutomationRun, 0, len(runs))
	for _, run := range runs {
		out = append(out, automations.RunToProtocol(run))
	}
	writeJSON(w, http.StatusOK, out)
}

// automationTarget resolves and checks the captain or project an automation runs in.
func (s *Server) automationTarget(w http.ResponseWriter, r *http.Request, kind protocol.AutomationTargetKind, captainRef, projectRef string) (protocol.AutomationTargetKind, string, string, bool) {
	captainRef, projectRef = strings.TrimSpace(captainRef), strings.TrimSpace(projectRef)
	if kind == "" {
		if projectRef != "" && captainRef == "" {
			kind = protocol.AutomationTargetProject
		} else {
			kind = protocol.AutomationTargetCaptain
		}
	}
	switch kind {
	case protocol.AutomationTargetCaptain:
		if captainRef == "" {
			if th, ok := s.actingThread(r); ok {
				captainRef = captainOf(th)
			}
		}
		if captainRef == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "pick a captain (captainId) or a project (projectId)")
			return "", "", "", false
		}
		id, ok := s.resolveCaptainRef(r, captainRef)
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", "captain not found")
			return "", "", "", false
		}
		if p := auth.FromContext(r.Context()); p.Kind == auth.PrincipalTurn {
			if th, ok := s.actingThread(r); !ok || captainOf(th) != id {
				writeError(w, http.StatusForbidden, "forbidden", "an agent can only draft automations for its own captain")
				return "", "", "", false
			}
		} else if !s.threadRefWritable(r, id) {
			writeReadOnly(w)
			return "", "", "", false
		}
		return kind, id, "", true
	case protocol.AutomationTargetProject:
		if projectRef == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "a project automation needs projectId")
			return "", "", "", false
		}
		proj, ok := s.loadAccessibleProject(w, r, projectRef)
		if !ok {
			return "", "", "", false
		}
		if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
			writeError(w, http.StatusForbidden, "forbidden", "agents draft automations for their captain, not for projects")
			return "", "", "", false
		}
		return kind, "", proj.ID, true
	}
	writeError(w, http.StatusBadRequest, "validation_error", "targetKind must be captain or project")
	return "", "", "", false
}

// buildTriggers validates trigger inputs and computes their first fire times.
func buildTriggers(in []protocol.AutomationTriggerInput, now time.Time) ([]db.AutomationTriggerRow, error) {
	if len(in) > 20 {
		return nil, errors.New("an automation can have at most 20 triggers")
	}
	out := make([]db.AutomationTriggerRow, 0, len(in))
	schedules, onces := 0, 0
	for _, t := range in {
		kind := t.Kind
		if kind == "" {
			switch {
			case strings.TrimSpace(t.Cron) != "":
				kind = protocol.AutomationTriggerSchedule
			case strings.TrimSpace(t.RunAt) != "":
				kind = protocol.AutomationTriggerOnce
			default:
				kind = protocol.AutomationTriggerManual
			}
		}
		row := db.AutomationTriggerRow{Kind: string(kind), Timezone: strings.TrimSpace(t.Timezone)}
		if row.Timezone == "" {
			row.Timezone = "UTC"
		}
		switch kind {
		case protocol.AutomationTriggerSchedule:
			sched, err := automations.ParseSchedule(t.Cron, row.Timezone)
			if err != nil {
				return nil, err
			}
			schedules++
			row.Cron = sched.Expr
			next := sched.Next(now)
			row.NextFireAt = &next
		case protocol.AutomationTriggerOnce:
			if _, err := automations.LoadLocation(row.Timezone); err != nil {
				return nil, err
			}
			at, err := time.Parse(time.RFC3339, strings.TrimSpace(t.RunAt))
			if err != nil {
				return nil, fmt.Errorf("runAt %q must be an RFC3339 time", t.RunAt)
			}
			if !at.After(now) {
				return nil, errors.New("a one-time run must be in the future")
			}
			onces++
			at = at.UTC()
			row.RunAt, row.NextFireAt = &at, &at
		case protocol.AutomationTriggerManual:
		default:
			return nil, fmt.Errorf("unknown trigger kind %q (schedule, once or manual)", kind)
		}
		out = append(out, row)
	}
	if schedules > 1 || onces > 1 {
		return nil, errors.New("an automation can have one schedule and one one-time trigger")
	}
	return out, nil
}

func validAutomationFields(name, instructions string, mode protocol.AutomationThreadMode, maxRuns int, preflight string) error {
	switch {
	case strings.TrimSpace(name) == "":
		return errors.New("give the automation a name")
	case len(name) > 120:
		return errors.New("the name is too long (120 characters at most)")
	case strings.TrimSpace(instructions) == "":
		return errors.New("write the instructions it runs")
	case len(instructions) > 20000:
		return errors.New("the instructions are too long (20000 characters at most)")
	case mode != protocol.AutomationThreadNew && mode != protocol.AutomationThreadSingle:
		return errors.New("threadMode must be new or single")
	case maxRuns < 0 || maxRuns > 288:
		return errors.New("maxRunsPerDay must be between 0 (no cap) and 288")
	case len(preflight) > 1000:
		return errors.New("the run condition is too long (1000 characters at most)")
	}
	return nil
}

func (s *Server) handleCreateAutomation(w http.ResponseWriter, r *http.Request) {
	if !s.requireAutomations(w) {
		return
	}
	var in protocol.CreateAutomationInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if in.ThreadMode == "" {
		in.ThreadMode = protocol.AutomationThreadNew
	}
	if err := validAutomationFields(in.Name, in.Instructions, in.ThreadMode, in.MaxRunsPerDay, in.Preflight); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	kind, captainID, projectID, ok := s.automationTarget(w, r, in.TargetKind, in.CaptainID, in.ProjectID)
	if !ok {
		return
	}
	triggers, err := buildTriggers(in.Triggers, time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	wsID := s.callerWorkspaceID(r)
	p := auth.FromContext(r.Context())
	runAs := s.callerUserID(r)
	approval := protocol.AutomationApprovalNone
	createdByThread := ""
	enabled := in.Enabled == nil || *in.Enabled
	if p.Kind == auth.PrincipalTurn {
		// A captain drafts; its owner approves before it runs. It runs as the captain's owner
		// (the person the captain works for), never as whoever the turn happens to act for.
		th, _ := s.actingThread(r)
		cap, err := s.db.GetThread(r.Context(), captainID)
		if err != nil {
			handleDBError(w, err, "captain not found")
			return
		}
		runAs = cap.CreatedByUserID
		approval = protocol.AutomationApprovalPending
		createdByThread = th.ID
		enabled = false
	}
	if runAs == "" && s.cfg.AuthMode != "jwt" {
		runAs = s.userID
	}
	if runAs == "" {
		writeError(w, http.StatusForbidden, "forbidden", "an automation needs a person to run as")
		return
	}
	if in.RouteID != "" {
		if _, foreign := s.foreignPersonalRoute(r.Context(), wsID, runAs, in.RouteID); foreign {
			writeError(w, http.StatusForbidden, "personal_route_not_yours", "That model uses another member's personal API key. Pick one of your own models.")
			return
		}
	}
	if in.ModelKey != "" && !s.refuseIncompatibleModel(w, r, harnessOrDefault(in.Harness, s.cfg.DefaultHarness), in.RouteID, in.ModelKey) {
		return
	}
	rec, created, err := s.db.CreateAutomation(r.Context(), db.AutomationRow{
		WorkspaceID:       wsID,
		Name:              strings.TrimSpace(in.Name),
		Description:       strings.TrimSpace(in.Description),
		Instructions:      strings.TrimSpace(in.Instructions),
		TargetKind:        string(kind),
		CaptainID:         captainID,
		ProjectID:         projectID,
		ThreadMode:        string(in.ThreadMode),
		RunAsUserID:       runAs,
		CreatedByUserID:   s.callerUserID(r),
		CreatedByThreadID: createdByThread,
		Enabled:           enabled,
		Approval:          string(approval),
		Harness:           string(in.Harness),
		ModelKey:          strings.TrimSpace(in.ModelKey),
		RouteID:           strings.TrimSpace(in.RouteID),
		MaxRunsPerDay:     in.MaxRunsPerDay,
		Preflight:         strings.TrimSpace(in.Preflight),
		NotifyOnFailure:   in.NotifyOnFailure,
		RequestID:         strings.TrimSpace(r.Header.Get("Idempotency-Key")),
	}, triggers)
	if err != nil {
		handleDBError(w, err, "create automation failed")
		return
	}
	view := s.automationView(r, rec)
	if created {
		s.broadcastAutomation("automation.created", rec, &view)
		if approval == protocol.AutomationApprovalPending {
			s.announceAutomationDraft(r.Context(), rec)
		}
	}
	status := http.StatusCreated
	if !created {
		status = http.StatusOK
	}
	writeJSON(w, status, view)
}

// announceAutomationDraft puts the approval card for a captain's draft in its chat (TON-169's
// shared action card, when that build is present).
func (s *Server) announceAutomationDraft(ctx context.Context, a db.AutomationRecord) {
	type actionCardEmitter interface {
		EmitActionCard(ctx context.Context, threadID string, input map[string]any) bool
	}
	if s.coordinator == nil {
		return
	}
	if em, ok := any(s.coordinator).(actionCardEmitter); ok && a.CreatedByThreadID != "" {
		em.EmitActionCard(ctx, a.CreatedByThreadID, map[string]any{
			"domain":    "automation",
			"entityId":  a.ID,
			"requestId": a.ID,
			"kind":      "approve",
		})
	}
}

func (s *Server) handleUpdateAutomation(w http.ResponseWriter, r *http.Request) {
	a, ok := s.loadEditableAutomation(w, r)
	if !ok {
		return
	}
	var in protocol.UpdateAutomationInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	row := a.AutomationRow
	if in.Name != nil {
		row.Name = strings.TrimSpace(*in.Name)
	}
	if in.Description != nil {
		row.Description = strings.TrimSpace(*in.Description)
	}
	if in.Instructions != nil {
		row.Instructions = strings.TrimSpace(*in.Instructions)
	}
	if in.ThreadMode != nil {
		if *in.ThreadMode != protocol.AutomationThreadMode(row.ThreadMode) {
			row.StandingThreadID = ""
		}
		row.ThreadMode = string(*in.ThreadMode)
	}
	if in.MaxRunsPerDay != nil {
		row.MaxRunsPerDay = *in.MaxRunsPerDay
	}
	if in.Preflight != nil {
		row.Preflight = strings.TrimSpace(*in.Preflight)
	}
	if in.NotifyOnFailure != nil {
		row.NotifyOnFailure = *in.NotifyOnFailure
	}
	if err := validAutomationFields(row.Name, row.Instructions, protocol.AutomationThreadMode(row.ThreadMode), row.MaxRunsPerDay, row.Preflight); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	if in.TargetKind != nil || in.CaptainID != nil || in.ProjectID != nil {
		kind := protocol.AutomationTargetKind(row.TargetKind)
		if in.TargetKind != nil {
			kind = *in.TargetKind
		}
		cap, proj := row.CaptainID, row.ProjectID
		if in.CaptainID != nil {
			cap = *in.CaptainID
		}
		if in.ProjectID != nil {
			proj = *in.ProjectID
		}
		if kind == protocol.AutomationTargetCaptain {
			proj = ""
		} else {
			cap = ""
		}
		k, c, p, ok := s.automationTarget(w, r, kind, cap, proj)
		if !ok {
			return
		}
		if c != row.CaptainID || p != row.ProjectID {
			row.StandingThreadID = ""
		}
		row.TargetKind, row.CaptainID, row.ProjectID = string(k), c, p
	}
	if in.ModelKey != nil || in.RouteID != nil || in.Harness != nil {
		if in.ModelKey != nil {
			row.ModelKey = strings.TrimSpace(*in.ModelKey)
		}
		if in.RouteID != nil {
			row.RouteID = strings.TrimSpace(*in.RouteID)
		}
		if in.Harness != nil {
			row.Harness = string(*in.Harness)
		}
		if row.ModelKey == "" {
			row.RouteID, row.Harness = "", ""
		}
		if row.RouteID != "" {
			if _, foreign := s.foreignPersonalRoute(r.Context(), row.WorkspaceID, row.RunAsUserID, row.RouteID); foreign {
				writeError(w, http.StatusForbidden, "personal_route_not_yours", "That model uses another member's personal API key. Pick one of your own models.")
				return
			}
		}
		if row.ModelKey != "" && !s.refuseIncompatibleModel(w, r, harnessOrDefault(protocol.HarnessID(row.Harness), s.cfg.DefaultHarness), row.RouteID, row.ModelKey) {
			return
		}
	}
	var triggers []db.AutomationTriggerRow
	now := time.Now()
	if in.Triggers != nil {
		t, err := buildTriggers(*in.Triggers, now)
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", err.Error())
			return
		}
		triggers = t
	}
	if in.Enabled != nil && *in.Enabled != row.Enabled {
		if *in.Enabled && row.Approval == string(protocol.AutomationApprovalPending) {
			writeError(w, http.StatusConflict, "approval_pending", "approve this automation before turning it on")
			return
		}
		if *in.Enabled && row.Approval == string(protocol.AutomationApprovalRejected) {
			writeError(w, http.StatusConflict, "approval_rejected", "this automation was rejected")
			return
		}
		row.Enabled = *in.Enabled
		row.DisabledReason = ""
		if row.Enabled && triggers == nil {
			// Turning it on restarts the schedule from now: no catch-up for the time it was off.
			triggers = automations.RescheduleFrom(a.Triggers, now)
		}
	}
	// A captain's turn may refine its own draft, but anything it changes about what runs, when,
	// where or on which model goes back to its owner: the automation returns to pending and off,
	// whatever was approved before (review: approved drafts must not be re-armed by the agent).
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn && automationSubstanceChanged(a.AutomationRow, row, in) {
		row.Approval = string(protocol.AutomationApprovalPending)
		row.Enabled = false
		row.DisabledReason = ""
	}
	rec, err := s.db.UpdateAutomation(r.Context(), row, triggers)
	if err != nil {
		handleDBError(w, err, "update automation failed")
		return
	}
	view := s.automationView(r, rec)
	s.broadcastAutomation("automation.updated", rec, &view)
	writeJSON(w, http.StatusOK, view)
}

// automationSubstanceChanged reports whether an update changes what an automation does: its
// instructions, triggers, target, thread mode, model, run condition or daily cap.
func automationSubstanceChanged(before, after db.AutomationRow, in protocol.UpdateAutomationInput) bool {
	return in.Triggers != nil ||
		before.Instructions != after.Instructions ||
		before.Preflight != after.Preflight ||
		before.TargetKind != after.TargetKind || before.CaptainID != after.CaptainID || before.ProjectID != after.ProjectID ||
		before.ThreadMode != after.ThreadMode ||
		before.ModelKey != after.ModelKey || before.RouteID != after.RouteID || before.Harness != after.Harness ||
		before.MaxRunsPerDay != after.MaxRunsPerDay ||
		(in.Enabled != nil && *in.Enabled && !before.Enabled)
}

func (s *Server) handleDeleteAutomation(w http.ResponseWriter, r *http.Request) {
	a, ok := s.loadEditableAutomation(w, r)
	if !ok {
		return
	}
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "only people delete automations; turn it off with `ton automations disable`")
		return
	}
	if err := s.db.DeleteAutomation(r.Context(), a.WorkspaceID, a.ID); err != nil {
		handleDBError(w, err, "automation not found")
		return
	}
	s.broadcastAutomation("automation.deleted", a, nil)
	w.WriteHeader(http.StatusNoContent)
}

// handleRunAutomation is Run now (anyone who can see it) and Test (its owner or an admin): it
// fires once, now, as the run-as user. Test always uses a fresh thread and ignores the daily cap.
func (s *Server) handleRunAutomation(test bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var a db.AutomationRecord
		var ok bool
		if test {
			a, ok = s.loadEditableAutomation(w, r)
		} else {
			a, ok = s.loadAutomation(w, r)
		}
		if !ok {
			return
		}
		p := auth.FromContext(r.Context())
		if p.Kind == auth.PrincipalTurn {
			th, ok := s.actingThread(r)
			if !ok || captainOf(th) != a.CaptainID || a.CaptainID == "" {
				writeError(w, http.StatusForbidden, "forbidden", "an agent can only run its own captain's automations")
				return
			}
		}
		if a.Approval == string(protocol.AutomationApprovalPending) {
			writeError(w, http.StatusConflict, "approval_pending", "approve this automation before running it")
			return
		}
		if a.Approval == string(protocol.AutomationApprovalRejected) {
			writeError(w, http.StatusConflict, "approval_rejected", "this automation was rejected")
			return
		}
		kind := "manual"
		if test {
			kind = "test"
		}
		run, err := s.automations.Launch(context.WithoutCancel(r.Context()), a, automations.LaunchInput{
			TriggerKind:     kind,
			StartedByUserID: s.callerUserID(r),
		})
		if err != nil {
			handleDBError(w, err, "run failed")
			return
		}
		fresh, err := s.db.GetAutomationRun(r.Context(), run.ID)
		if err != nil {
			fresh = run
		}
		writeJSON(w, http.StatusAccepted, automations.RunToProtocol(fresh))
	}
}

func (s *Server) handleDecideAutomation(approve bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, ok := s.loadAutomation(w, r)
		if !ok {
			return
		}
		if !s.automationApprover(r, a) {
			writeError(w, http.StatusForbidden, "forbidden", "only its owner or a workspace admin can approve this automation")
			return
		}
		if a.Approval != string(protocol.AutomationApprovalPending) {
			writeError(w, http.StatusConflict, "not_pending", "this automation is not waiting for approval")
			return
		}
		row := a.AutomationRow
		var triggers []db.AutomationTriggerRow
		if approve {
			row.Approval = string(protocol.AutomationApprovalApproved)
			row.Enabled = true
			// The approver becomes the person it runs as.
			if uid := s.callerUserID(r); uid != "" {
				row.RunAsUserID = uid
			}
			triggers = automations.RescheduleFrom(a.Triggers, time.Now())
		} else {
			row.Approval = string(protocol.AutomationApprovalRejected)
			row.Enabled = false
		}
		rec, err := s.db.UpdateAutomation(r.Context(), row, triggers)
		if err != nil {
			handleDBError(w, err, "update automation failed")
			return
		}
		view := s.automationView(r, rec)
		s.broadcastAutomation("automation.updated", rec, &view)
		if rec.CreatedByThreadID != "" && s.coordinator != nil {
			verdict := "approved and turned on"
			if !approve {
				verdict = "declined"
			}
			_, _ = s.coordinator.SendOrSteer(context.WithoutCancel(r.Context()), rec.CreatedByThreadID, startTurnFrom(s.callerUserID(r),
				fmt.Sprintf("[automation %s] %q was %s by your owner.", map[bool]string{true: "approved", false: "declined"}[approve], rec.Name, verdict),
				&protocol.MessageSource{Kind: protocol.MessageSourceAutomation, AutomationID: rec.ID, AutomationName: rec.Name, TriggerKind: "approval", Title: rec.Name},
			))
		}
		writeJSON(w, http.StatusOK, view)
	}
}

func (s *Server) handleDuplicateAutomation(w http.ResponseWriter, r *http.Request) {
	a, ok := s.loadAutomation(w, r)
	if !ok {
		return
	}
	if _, ok := s.requireHumanActor(w, r); !ok {
		return
	}
	var in struct {
		CaptainID string `json:"captainId"`
		ProjectID string `json:"projectId"`
		Name      string `json:"name"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	kind := protocol.AutomationTargetKind(a.TargetKind)
	cap, proj := a.CaptainID, a.ProjectID
	switch {
	case strings.TrimSpace(in.CaptainID) != "":
		kind, cap, proj = protocol.AutomationTargetCaptain, in.CaptainID, ""
	case strings.TrimSpace(in.ProjectID) != "":
		kind, cap, proj = protocol.AutomationTargetProject, "", in.ProjectID
	}
	k, c, p, ok := s.automationTarget(w, r, kind, cap, proj)
	if !ok {
		return
	}
	inputs := make([]protocol.AutomationTriggerInput, 0, len(a.Triggers))
	for _, t := range a.Triggers {
		ti := protocol.AutomationTriggerInput{Kind: protocol.AutomationTriggerKind(t.Kind), Cron: t.Cron, Timezone: t.Timezone}
		if t.Kind == string(protocol.AutomationTriggerOnce) {
			if t.RunAt == nil || !t.RunAt.After(time.Now()) {
				continue
			}
			ti.RunAt = t.RunAt.UTC().Format(time.RFC3339)
		}
		inputs = append(inputs, ti)
	}
	triggers, err := buildTriggers(inputs, time.Now())
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		name = a.Name + " (copy)"
	}
	uid := s.callerUserID(r)
	if uid == "" {
		uid = s.userID
	}
	rec, _, err := s.db.CreateAutomation(r.Context(), db.AutomationRow{
		WorkspaceID: a.WorkspaceID, Name: name, Description: a.Description, Instructions: a.Instructions,
		TargetKind: string(k), CaptainID: c, ProjectID: p, ThreadMode: a.ThreadMode, RunAsUserID: uid,
		CreatedByUserID: uid, Enabled: false, Harness: a.Harness, ModelKey: a.ModelKey, RouteID: a.RouteID,
		MaxRunsPerDay: a.MaxRunsPerDay, Preflight: a.Preflight, NotifyOnFailure: a.NotifyOnFailure,
	}, triggers)
	if err != nil {
		handleDBError(w, err, "duplicate failed")
		return
	}
	view := s.automationView(r, rec)
	s.broadcastAutomation("automation.created", rec, &view)
	writeJSON(w, http.StatusCreated, view)
}

/* -------------------------------------------------------------------------- */
/* Wake-ups                                                                   */
/* -------------------------------------------------------------------------- */

// wakeupSender is the person a wake-up runs as: the human sender of the turn that set it (a
// turn token carries it), else the calling person. Never a request field.
func (s *Server) wakeupSender(r *http.Request, th protocol.Thread) string {
	if uid := strings.TrimSpace(auth.FromContext(r.Context()).UserID); uid != "" {
		return uid
	}
	if s.cfg.AuthMode != "jwt" {
		return s.userID
	}
	return th.CreatedByUserID
}

func (s *Server) handleCreateThreadWakeup(w http.ResponseWriter, r *http.Request) {
	if !s.requireAutomations(w) {
		return
	}
	th, ok := s.loadWritableThread(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	if p := auth.FromContext(r.Context()); p.Kind == auth.PrincipalTurn && p.ThreadID != th.ID {
		writeError(w, http.StatusForbidden, "forbidden", "an agent sets wake-ups only on its own thread")
		return
	}
	var in protocol.CreateThreadWakeupInput
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	now := time.Now()
	var fireAt time.Time
	switch {
	case strings.TrimSpace(in.FireAt) != "":
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(in.FireAt))
		if err != nil {
			writeError(w, http.StatusBadRequest, "validation_error", "fireAt must be an RFC3339 time")
			return
		}
		fireAt = t
	case in.InSeconds > 0:
		fireAt = now.Add(time.Duration(in.InSeconds) * time.Second)
	default:
		writeError(w, http.StatusBadRequest, "validation_error", "give fireAt (RFC3339) or inSeconds")
		return
	}
	actingThread := ""
	if a, ok := s.actingThread(r); ok {
		actingThread = a.ID
	}
	wk, err := s.automations.ScheduleWakeup(r.Context(), automations.WakeupInput{
		WorkspaceID:       th.WorkspaceID,
		ThreadID:          th.ID,
		FireAt:            fireAt,
		Message:           in.Message,
		Source:            protocol.WakeupSourceTimer,
		CreatedBy:         s.wakeupSender(r, th),
		CreatedByThreadID: actingThread,
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}
	wk.ThreadCode, wk.ThreadTitle = th.Code, th.Title
	writeJSON(w, http.StatusCreated, wk)
}

func (s *Server) handleListThreadWakeups(w http.ResponseWriter, r *http.Request) {
	if !s.requireAutomations(w) {
		return
	}
	th, ok := s.loadAccessibleThread(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	rows, err := s.db.ListWakeups(r.Context(), db.WakeupFilter{WorkspaceID: th.WorkspaceID, ThreadID: th.ID, Status: r.URL.Query().Get("status")})
	if err != nil {
		handleDBError(w, err, "list wake-ups failed")
		return
	}
	writeJSON(w, http.StatusOK, wakeupViews(rows))
}

func (s *Server) handleStopThreadWakeups(w http.ResponseWriter, r *http.Request) {
	if !s.requireAutomations(w) {
		return
	}
	th, ok := s.loadWritableThread(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	n, err := s.automations.CancelThreadWakeups(r.Context(), th.WorkspaceID, th.ID)
	if err != nil {
		handleDBError(w, err, "stop wake-ups failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"cancelled": n})
}

// handleListWakeups lists pending wake-ups across the threads the caller can see (an agent:
// its own thread, unless ?all=true for its captain's crew).
func (s *Server) handleListWakeups(w http.ResponseWriter, r *http.Request) {
	if !s.requireAutomations(w) {
		return
	}
	p := auth.FromContext(r.Context())
	f := db.WakeupFilter{WorkspaceID: s.callerWorkspaceID(r), Status: r.URL.Query().Get("status")}
	if tid := strings.TrimSpace(r.URL.Query().Get("threadId")); tid != "" {
		if threadCodeRe.MatchString(tid) {
			th, ok := s.lookupThreadCode(r.Context(), p, tid)
			if !ok {
				threadCodeNotFound(w, tid)
				return
			}
			f.ThreadID = th.ID
		} else {
			th, ok := s.loadAccessibleThread(w, r, tid)
			if !ok {
				return
			}
			f.ThreadID = th.ID
		}
	} else if p.Kind == auth.PrincipalTurn {
		f.ThreadID = p.ThreadID
	}
	rows, err := s.db.ListWakeups(r.Context(), f)
	if err != nil {
		handleDBError(w, err, "list wake-ups failed")
		return
	}
	visible := rows[:0]
	cache := map[string]bool{}
	for _, wk := range rows {
		ok, seen := cache[wk.ThreadID]
		if !seen {
			th, err := s.db.GetThread(r.Context(), wk.ThreadID)
			ok = err == nil && s.canAccessThread(p, th)
			cache[wk.ThreadID] = ok
		}
		if ok {
			visible = append(visible, wk)
		}
	}
	writeJSON(w, http.StatusOK, wakeupViews(visible))
}

func (s *Server) handleCancelWakeup(w http.ResponseWriter, r *http.Request) {
	if !s.requireAutomations(w) {
		return
	}
	wk, err := s.db.GetWakeup(r.Context(), chi.URLParam(r, "id"))
	if err != nil || !s.inCallerWorkspace(auth.FromContext(r.Context()), wk.WorkspaceID) {
		writeError(w, http.StatusNotFound, "not_found", "wake-up not found")
		return
	}
	if _, ok := s.loadWritableThread(w, r, wk.ThreadID); !ok {
		return
	}
	if p := auth.FromContext(r.Context()); p.Kind == auth.PrincipalTurn && p.ThreadID != wk.ThreadID {
		writeError(w, http.StatusForbidden, "forbidden", "an agent cancels only its own wake-ups")
		return
	}
	ok, err := s.automations.CancelWakeup(r.Context(), wk)
	if err != nil {
		handleDBError(w, err, "cancel failed")
		return
	}
	if !ok {
		writeError(w, http.StatusConflict, "not_pending", "that wake-up already fired or was cancelled")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func wakeupViews(rows []db.WakeupRow) []protocol.ThreadWakeup {
	out := make([]protocol.ThreadWakeup, 0, len(rows))
	for _, wk := range rows {
		out = append(out, wk.ThreadWakeup)
	}
	return out
}
