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

// Automations (scheduled runs) and durable wake-ups (TON-168, TON-254).
//
// Who may do what:
//   - see an automation: workspace members who can see its target (the captain thread, or the
//     project); 404 otherwise;
//   - edit, enable, approve, Run now, Test: its owner (run_as_user_id; never another user's
//     created_by_user_id once run_as_user_id differs, and never a non-owner workspace admin);
//     Run now also requires enabled=true, approved (non-pending/non-rejected), and an
//     active/authorized run_as_user_id;
//   - workspace admins (non-owner): moderation only — decline a pending draft, disable
//     (`PATCH {"enabled": false}`), or delete;
//   - agents (turn tokens): a captain lists, shows and drafts automations for itself (drafts wait
//     for approval), edits its own drafts (substantive changes re-require approval), and runs its
//     own approved/enabled automations only when the turn acts for run_as_user_id; any agent sets
//     wake-ups on its own thread.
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
	return s.automationsForViewer(r, out)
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
		} else if !s.scopeToProject(context.Background(), &ev, a.ProjectID) {
			return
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
	if err := decodeText(r, &in); err != nil {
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
	if !s.automationCrewTargetUsable(w, r, kind, captainID, in.ThreadMode) {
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
	} else if !decidesInApp(r) {
		approval, enabled = protocol.AutomationApprovalPending, false
		createdByThread = s.draftingCaptain(r)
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
		CausedVia:         s.automationSignIn(r, runAs),
	}, triggers)
	if err != nil {
		if errors.Is(err, db.ErrIdempotencyConflict) {
			writeError(w, http.StatusConflict, "idempotency_conflict", err.Error())
			return
		}
		handleDBError(w, err, "create automation failed")
		return
	}
	if !created && !s.automationIdempotencyMatches(r, rec, kind, captainID, projectID) {
		writeError(w, http.StatusConflict, "idempotency_conflict", "idempotency key was already used for another automation")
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
	a, ok := s.loadAutomation(w, r)
	if !ok {
		return
	}
	var in protocol.UpdateAutomationInput
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	p := auth.FromContext(r.Context())
	if !s.automationEditable(r, a) {
		if s.automationCanAdminModerate(p) && isDisableOnlyAutomationPatch(in) {
			row := a.AutomationRow
			row.Enabled = false
			row.DisabledReason = ""
			rec, err := s.db.UpdateAutomation(r.Context(), row, a.UpdatedAt, nil)
			if err != nil {
				handleDBError(w, err, "update automation failed")
				return
			}
			view := s.automationView(r, rec)
			s.broadcastAutomation("automation.updated", rec, &view)
			writeJSON(w, http.StatusOK, view)
			return
		}
		if s.automationCanAdminModerate(p) {
			s.auditDenied(r, p, "non-owner workspace admin edit on automation "+a.ID)
			writeError(w, http.StatusForbidden, "forbidden", "only the automation's owner can edit or enable it; workspace admins can only disable or delete it")
			return
		}
		s.auditDenied(r, p, "automation edit by a non-owner "+a.ID)
		writeError(w, http.StatusForbidden, "forbidden", "only its owner can change this automation")
		return
	}
	row := a.AutomationRow
	if p.Kind != auth.PrincipalTurn && row.RunAsUserID == "" {
		uid, ok := s.resolveAutomationRunAs(r)
		if !ok {
			writeError(w, http.StatusForbidden, "forbidden", "an automation needs a person to run as")
			return
		}
		row.RunAsUserID = uid
	}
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
		k, c, pr, ok := s.automationTarget(w, r, kind, cap, proj)
		if !ok {
			return
		}
		if c != row.CaptainID || pr != row.ProjectID {
			row.StandingThreadID = ""
		}
		row.TargetKind, row.CaptainID, row.ProjectID = string(k), c, pr
	}
	if in.TargetKind != nil || in.CaptainID != nil || in.ProjectID != nil || in.ThreadMode != nil {
		if !s.automationCrewTargetUsable(w, r, protocol.AutomationTargetKind(row.TargetKind), row.CaptainID, protocol.AutomationThreadMode(row.ThreadMode)) {
			return
		}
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
	if in.Enabled != nil && *in.Enabled && !row.Enabled && p.Kind != auth.PrincipalTurn && !s.requirePerson(w, r, switchOnAutomation(a.ID)) {
		return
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
	// Whatever isn't changed in the app goes back to its owner when it says what runs, when, where or on which model: the
	// automation returns to pending and off, whatever was approved before (review: approved drafts must not be re-armed).
	if !decidesInApp(r) && automationSubstanceChanged(a.AutomationRow, row, in) {
		row.Approval = string(protocol.AutomationApprovalPending)
		row.Enabled = false
		row.DisabledReason = ""
	}
	if p.Kind != auth.PrincipalTurn && row.Enabled {
		candidate := a
		candidate.AutomationRow = row
		if err := s.checkAutomationRunAs(r.Context(), candidate); err != nil {
			s.auditDenied(r, p, "automation update refused: "+err.Error())
			writeError(w, http.StatusForbidden, "run_as_unauthorized", err.Error())
			return
		}
	}
	row.CausedVia = row.CausedVia.Weaker(s.automationSignIn(r, row.RunAsUserID)) // whatever it changes: the name is in the message too
	rec, err := s.db.UpdateAutomation(r.Context(), row, a.UpdatedAt, triggers)
	if err != nil {
		handleDBError(w, err, "update automation failed")
		return
	}
	view := s.automationView(r, rec)
	s.broadcastAutomation("automation.updated", rec, &view)
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) handleDeleteAutomation(w http.ResponseWriter, r *http.Request) {
	a, ok := s.loadAutomation(w, r)
	if !ok {
		return
	}
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "only people delete automations; turn it off with `ton automations disable`")
		return
	}
	if !s.automationCanDelete(r, a) {
		s.auditDenied(r, p, "automation delete by a non-owner "+a.ID)
		writeError(w, http.StatusForbidden, "forbidden", "only its owner or a workspace admin can delete this automation")
		return
	}
	if err := s.db.DeleteAutomation(r.Context(), a.WorkspaceID, a.ID); err != nil {
		handleDBError(w, err, "automation not found")
		return
	}
	s.broadcastAutomation("automation.deleted", a, nil)
	w.WriteHeader(http.StatusNoContent)
}

// handleRunAutomation is Run now and Test: it fires once, now, as the run-as user. Both require
// owner/run permission (never read-only viewers, non-owner admins, or non-run-as creators); Run
// now additionally requires the automation to be enabled. Both verify run_as_user_id is still
// active and authorized before launching. Test always uses a fresh thread and ignores the daily cap.
func (s *Server) handleRunAutomation(test bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		a, ok := s.loadAutomation(w, r)
		if !ok {
			return
		}
		p := auth.FromContext(r.Context())
		if !s.automationRunnable(r, a, test) {
			s.auditDenied(r, p, "automation run by unauthorized caller "+a.ID)
			if p.Kind == auth.PrincipalTurn {
				writeError(w, http.StatusForbidden, "forbidden", "an agent can only run its own captain's automations")
			} else {
				writeError(w, http.StatusForbidden, "forbidden", "only its owner can run this automation")
			}
			return
		}
		if a.Approval == string(protocol.AutomationApprovalPending) {
			writeError(w, http.StatusConflict, "approval_pending", "approve this automation before running it")
			return
		}
		if a.Approval == string(protocol.AutomationApprovalRejected) {
			writeError(w, http.StatusConflict, "approval_rejected", "this automation was rejected")
			return
		}
		if !test && !a.Enabled {
			writeError(w, http.StatusConflict, "automation_disabled", "enable this automation before running it")
			return
		}
		if err := s.checkAutomationRunAsFor(r.Context(), a, test); err != nil {
			if a.Enabled {
				_ = s.db.DisableAutomation(r.Context(), a.ID, err.Error())
				s.broadcastAutomation("automation.updated", a, nil)
			}
			s.auditDenied(r, p, "automation run refused: "+err.Error())
			writeError(w, http.StatusForbidden, "run_as_unauthorized", err.Error())
			return
		}
		kind := "manual"
		if test {
			kind = "test"
		}
		run, err := s.automations.Launch(context.WithoutCancel(r.Context()), a, automations.LaunchInput{
			TriggerKind:     kind,
			StartedByUserID: s.callerUserID(r),
			Cause:           s.cause(r),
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
		if !s.automationCanDecide(r, a, approve) {
			s.auditDenied(r, auth.FromContext(r.Context()), fmt.Sprintf("automation %s by unauthorized caller %s", map[bool]string{true: "approve", false: "reject"}[approve], a.ID))
			if approve {
				writeError(w, http.StatusForbidden, "forbidden", "only its owner can approve this automation")
			} else {
				writeError(w, http.StatusForbidden, "forbidden", "only its owner or a workspace admin can decline this automation")
			}
			return
		}
		if a.Approval != string(protocol.AutomationApprovalPending) {
			writeError(w, http.StatusConflict, "not_pending", "this automation is not waiting for approval")
			return
		}
		if approve && !s.requirePerson(w, r, appAction{"approve an automation", "Approve it", automationPage(a.ID)}) {
			return
		}
		row := a.AutomationRow
		var triggers []db.AutomationTriggerRow
		if approve {
			uid, ok := s.resolveAutomationRunAs(r)
			if !ok {
				writeError(w, http.StatusForbidden, "forbidden", "an automation needs a person to run as")
				return
			}
			row.Approval = string(protocol.AutomationApprovalApproved)
			row.Enabled = true
			row.DisabledReason = ""
			// The approver becomes the person it runs as and must pass every run-as check.
			row.RunAsUserID = uid
			row.CausedVia = row.CausedVia.Weaker(s.automationSignIn(r, uid))
			candidate := a
			candidate.AutomationRow = row
			if err := s.checkAutomationRunAs(r.Context(), candidate); err != nil {
				s.auditDenied(r, auth.FromContext(r.Context()), "automation approve refused: "+err.Error())
				writeError(w, http.StatusForbidden, "forbidden", err.Error())
				return
			}
			triggers = automations.RescheduleFrom(a.Triggers, time.Now())
		} else {
			row.Approval = string(protocol.AutomationApprovalRejected)
			row.Enabled = false
		}
		rec, err := s.db.UpdateAutomation(r.Context(), row, a.UpdatedAt, triggers)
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
			_, _ = s.coordinator.SendOrSteer(context.WithoutCancel(r.Context()), rec.CreatedByThreadID, startTurnFrom(s.callerUserID(r), s.cause(r),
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
	if err := decodeText(r, &in); err != nil {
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
	if !s.automationCrewTargetUsable(w, r, k, c, protocol.AutomationThreadMode(a.ThreadMode)) {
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
	uid, ok := s.resolveAutomationRunAs(r)
	if !ok {
		writeError(w, http.StatusForbidden, "forbidden", "an automation needs a person to run as")
		return
	}
	harness, modelKey, routeID := a.Harness, a.ModelKey, a.RouteID
	if routeID != "" {
		if _, foreign := s.foreignPersonalRoute(r.Context(), a.WorkspaceID, uid, routeID); foreign {
			harness, modelKey, routeID = "", "", ""
		}
	}
	approval := protocol.AutomationApprovalNone
	if !decidesInApp(r) {
		approval = protocol.AutomationApprovalPending
	}
	rec, _, err := s.db.CreateAutomation(r.Context(), db.AutomationRow{
		Approval: string(approval), CreatedByThreadID: s.draftingCaptain(r),
		WorkspaceID: a.WorkspaceID, Name: name, Description: a.Description, Instructions: a.Instructions,
		TargetKind: string(k), CaptainID: c, ProjectID: p, ThreadMode: a.ThreadMode, RunAsUserID: uid,
		CreatedByUserID: uid, Enabled: false, Harness: harness, ModelKey: modelKey, RouteID: routeID,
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
	if err := decodeText(r, &in); err != nil {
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
		Cause:             s.cause(r),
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
