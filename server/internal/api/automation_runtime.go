package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/machines/lifecycle"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// Runtime hooks of the automations service: the rules that decide whether a scheduled run or a
// wake-up may still act as its person live here, next to the request-time rules they mirror.

// AutomationHooks wires the automations service to this server: delivery through the
// coordinator, thread creation, the run-as re-check and realtime broadcasts.
func (s *Server) AutomationHooks() automations.Hooks {
	h := automations.Hooks{
		CreateRunThread: s.createAutomationRunThread,
		CheckRunAs:      s.checkAutomationRunAs,
		CheckWakeup:     s.checkWakeupSender,
		ThreadUpdated: func(ctx context.Context, threadID string) {
			if th, err := s.db.GetThread(ctx, threadID); err == nil {
				s.broadcastThreadScoped(th)
			}
		},
	}
	if s.coordinator != nil {
		h.Send = s.coordinator.SendOrSteer
	}
	if s.realtimeHub != nil || s.automationEventSink != nil {
		h.Broadcast = s.broadcastScopedAutomationEvent
	}
	return h
}

// emitAutomationEvent delivers a scoped automation event (the test sink, else the hub).
func (s *Server) emitAutomationEvent(ev protocol.WorkspaceEvent) {
	if s.automationEventSink != nil {
		s.automationEventSink(ev)
		return
	}
	if s.realtimeHub != nil {
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
}

// broadcastScopedAutomationEvent sends an automation or wake-up event to the people who may see
// it, and carries ids only (no instructions, no wake message, no run reason): clients refetch
// through the access-checked API. The audience is the thread the event is about (a wake-up's
// thread), else the automation's captain or standing thread, else the people who see its project.
// Events nobody may see are dropped.
func (s *Server) broadcastScopedAutomationEvent(ev protocol.WorkspaceEvent) {
	if (s.realtimeHub == nil && s.automationEventSink == nil) || s.db == nil {
		return
	}
	ctx := context.Background()
	out := protocol.WorkspaceEvent{
		WorkspaceID:  ev.WorkspaceID,
		Type:         ev.Type,
		AutomationID: ev.AutomationID,
		ThreadID:     ev.ThreadID,
	}
	if ev.AutomationRun != nil && out.AutomationID == "" {
		out.AutomationID = ev.AutomationRun.AutomationID
	}
	if ev.Wakeup != nil && out.ThreadID == "" {
		out.ThreadID = ev.Wakeup.ThreadID
	}
	scopeThread := out.ThreadID
	if scopeThread == "" && out.AutomationID != "" {
		a, err := s.db.GetAutomationAnyWorkspace(ctx, out.AutomationID)
		if err != nil {
			// Deleted: say so to the workspace by id only (lists drop it on refetch).
			if ev.Type != "automation.deleted" {
				return
			}
		} else {
			out.WorkspaceID = a.WorkspaceID
			switch {
			case a.CaptainID != "":
				scopeThread = a.CaptainID
			case a.StandingThreadID != "":
				scopeThread = a.StandingThreadID
			case !s.scopeToProject(ctx, &out, a.ProjectID):
				return
			}
		}
	}
	if scopeThread != "" {
		th, err := s.db.GetThread(ctx, scopeThread)
		if err != nil || !out.ScopeToThread(th) {
			return
		}
		if out.WorkspaceID == "" {
			out.WorkspaceID = th.WorkspaceID
		}
	}
	if out.WorkspaceID == "" {
		return
	}
	s.emitAutomationEvent(out)
}

// SetAutomations attaches the automations service (main wires it after both exist). Outcome
// checks (TON-169) run through it too: one captain-targeted automation per outcome.
func (s *Server) SetAutomations(svc *automations.Service) {
	s.automations = svc
	if svc != nil {
		s.outcomeScheduler = automationsOutcomeScheduler{svc: svc}
	}
}

// broadcastThreadScoped sends thread.updated to whoever may see th (private threads only to
// their creator and editors).
func (s *Server) broadcastThreadScoped(th protocol.Thread) {
	if s.realtimeHub == nil {
		return
	}
	cp := th
	ev := protocol.WorkspaceEvent{WorkspaceID: th.WorkspaceID, Type: "thread.updated", ThreadID: th.ID, Thread: &cp}
	if ev.ScopeToThread(th) {
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
}

// runAsPrincipal is the principal the run-as user would have in the automation's workspace, for
// re-using the request-time access rules. ok=false when they are no longer a member.
func (s *Server) runAsPrincipal(ctx context.Context, workspaceID, userID string) (auth.Principal, bool) {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return auth.Principal{}, false
	}
	role, err := s.memberRole(ctx, workspaceID, userID)
	if err != nil {
		if s.cfg.AuthMode != "jwt" && userID == s.userID {
			return auth.Principal{Kind: auth.PrincipalLocalOwner, WorkspaceID: workspaceID, UserID: userID, Role: auth.RoleOwner}, true
		}
		return auth.Principal{}, false
	}
	if s.cfg.AuthMode != "jwt" && userID == s.userID {
		return auth.Principal{Kind: auth.PrincipalLocalOwner, WorkspaceID: workspaceID, UserID: userID, Role: auth.Role(role)}, true
	}
	return auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: workspaceID, UserID: userID, Role: auth.Role(role)}, true
}

// checkAutomationRunAs re-checks, at every run, that the run-as user may still run it: they are
// a member of the workspace, can see and write the captain (or see the project), may use its
// target device, and can use the pinned model's route. An error disables the automation with that
// reason.
func (s *Server) checkAutomationRunAs(ctx context.Context, a db.AutomationRecord) error {
	return s.checkAutomationRunAsFor(ctx, a, false)
}

func (s *Server) checkAutomationRunAsFor(ctx context.Context, a db.AutomationRecord, isTest bool) error {
	ctx = context.WithValue(ctx, captainAgentKey{}, false) // it asks about the run-as person, whoever called
	p, ok := s.runAsPrincipal(ctx, a.WorkspaceID, a.RunAsUserID)
	if !ok {
		return errors.New("Its run-as person is no longer in the workspace")
	}
	switch protocol.AutomationTargetKind(a.TargetKind) {
	case protocol.AutomationTargetCaptain:
		cap, err := s.db.GetThread(ctx, a.CaptainID)
		if err != nil {
			return errors.New("The captain was removed")
		}
		if !s.canWriteThread(ctx, p, cap) {
			return errors.New("Its run-as person can no longer use this captain")
		}
		if !s.threadDeviceUsableBy(ctx, p, cap) {
			return errors.New("The captain runs on another member's personal device")
		}
		if strings.TrimSpace(cap.TargetID) != "" {
			if tgt, err := s.db.GetTarget(ctx, cap.TargetID); err == nil && !s.targetUsableBy(ctx, p, tgt) {
				return errors.New("The captain runs on another member's personal device")
			}
		}
		if isTest || a.ThreadMode != string(protocol.AutomationThreadSingle) {
			if d := crewDefaultsFor(cap); d.machineID == "" && strings.TrimSpace(d.targetID) != "" {
				if tgt, err := s.db.GetTarget(ctx, d.targetID); err == nil && !s.targetUsableBy(ctx, p, tgt) {
					return errors.New("The captain's crew runs on another member's personal device")
				}
			}
		}
	case protocol.AutomationTargetProject:
		proj, err := s.db.GetProject(ctx, a.ProjectID)
		if err != nil {
			return errors.New("The project was removed")
		}
		if !s.canAccessProject(p, proj) {
			return errors.New("Its run-as person can no longer see this project")
		}
		if strings.TrimSpace(proj.TargetID) != "" {
			if tgt, err := s.db.GetTarget(ctx, proj.TargetID); err == nil && !s.targetUsableBy(ctx, p, tgt) {
				return errors.New("The project runs on another member's personal device")
			}
		}
		if a.StandingThreadID != "" {
			if th, err := s.db.GetThread(ctx, a.StandingThreadID); err == nil {
				if !s.canWriteThread(ctx, p, th) {
					return errors.New("Its run-as person can no longer use the standing thread")
				}
				if !s.threadDeviceUsableBy(ctx, p, th) {
					return errors.New("The standing thread runs on another member's personal device")
				}
			}
		}
	default:
		return errors.New("unknown automation target")
	}
	if a.RouteID != "" {
		if _, foreign := s.foreignPersonalRoute(ctx, a.WorkspaceID, a.RunAsUserID, a.RouteID); foreign {
			return errors.New("The pinned model uses another member's personal key")
		}
	}
	return nil
}

// checkWakeupSender re-checks that the person a wake-up runs as may still write the thread and
// use its device.
func (s *Server) checkWakeupSender(ctx context.Context, w db.WakeupRow, th protocol.Thread) error {
	if w.CreatedByUserID == "" {
		return nil // a system wake (outcome check set by the server) runs as the thread owner
	}
	p, ok := s.runAsPrincipal(ctx, th.WorkspaceID, w.CreatedByUserID)
	if !ok {
		return errors.New("The person who set it is no longer in the workspace")
	}
	if !s.canWriteThread(ctx, p, th) {
		return errors.New("The person who set it can no longer change this thread")
	}
	if !s.threadDeviceUsableBy(ctx, p, th) {
		return errors.New("The thread runs on another member's personal device")
	}
	return nil
}

// createAutomationRunThread starts the thread a run works in, as the run-as user, with the
// same placement rules as POST /api/threads (handleCreateThread):
//   - captain target: a crew thread of the captain on its crew target, machine and model, in
//     the captain's project checkout (never the bot home), under its MaxConcurrentCrew (a full
//     crew is an automations.SkipError, so the run is recorded as skipped with the reason);
//   - project target: a thread in the project on its target and defaults; a cloud project
//     (no device) runs on a fresh cloud machine, or fails when machines are off. It never
//     falls back to this server's own machine;
//   - visibility follows the captain (crew) or the workspace default, and AllowPrivateThreads.
func (s *Server) createAutomationRunThread(ctx context.Context, a db.AutomationRecord, title string) (protocol.Thread, error) {
	th := protocol.Thread{
		AutomationID:    a.ID,
		WorkspaceID:     a.WorkspaceID,
		CreatedByUserID: a.RunAsUserID,
		Title:           title,
		TitleSource:     "user",
		Status:          protocol.ThreadStatusIdle,
		Effort:          protocol.EffortHigh,
		PermissionMode:  "bypassPermissions",
	}
	var visibility string
	var unlock func()
	var machineID string
	var proj *protocol.Project
	switch protocol.AutomationTargetKind(a.TargetKind) {
	case protocol.AutomationTargetCaptain:
		cap, err := s.db.GetThread(ctx, a.CaptainID)
		if err != nil {
			return protocol.Thread{}, errors.New("The captain was removed")
		}
		// Crew limit, under the same per-bot lock as crew started by hand or by the agent.
		v, _ := crewCreateLocks.LoadOrStore(cap.ID, &sync.Mutex{})
		mu := v.(*sync.Mutex)
		mu.Lock()
		unlock = mu.Unlock
		n, err := s.db.CountActiveCrew(ctx, cap.WorkspaceID, cap.ID, "")
		if err != nil {
			unlock()
			return protocol.Thread{}, err
		}
		if limit := botMaxConcurrentCrew(cap); n >= limit {
			unlock()
			return protocol.Thread{}, automations.SkipError(fmt.Sprintf("%s already has %d running crew (limit %d)", firstNonEmptyStr(cap.Title, "The captain"), n, limit))
		}
		d := crewDefaultsFor(cap)
		th.CaptainID = cap.ID
		th.ProjectID = cap.ProjectID
		th.EditorUserIDs = append([]string{cap.CreatedByUserID}, cap.EditorUserIDs...)
		visibility = cap.Visibility
		th.Harness = d.harness
		th.ModelKey, th.RouteID = d.modelKey, d.routeID
		if d.effort != "" {
			th.Effort = d.effort
		}
		th.TargetID = d.targetID
		if d.machineID != "" {
			m, err := s.db.GetMachine(ctx, d.machineID)
			if err != nil || m.TargetID == "" {
				unlock()
				return protocol.Thread{}, errors.New("The captain's crew machine is gone")
			}
			th.TargetID, machineID = m.TargetID, m.ID
		}
		if th.TargetID == "" {
			th.TargetID = cap.TargetID
		}
		if cap.ProjectID != "" {
			if p, err := s.db.GetProject(ctx, cap.ProjectID); err == nil && p.WorkspaceID == a.WorkspaceID {
				proj = &p
			}
		}
		// The crew works in the project checkout, never in the captain's home folder.
		th.Cwd = ""
	case protocol.AutomationTargetProject:
		p, err := s.db.GetProject(ctx, a.ProjectID)
		if err != nil {
			return protocol.Thread{}, errors.New("The project was removed")
		}
		proj = &p
		th.ProjectID = p.ID
		th.TargetID = p.TargetID
		th.Harness = p.DefaultHarness
		th.ModelKey, th.RouteID = s.dropOfficialDefault(p.DefaultModelKey, p.DefaultRouteID)
		if strings.TrimSpace(p.TargetID) == "" {
			// A cloud project (TON-74): a sleeping cloud machine for this run, like runOn=cloud.
			if why := p.PlaceProblem(protocol.ExecutionTarget{MachineID: newCloudMachine}); why != "" {
				return protocol.Thread{}, errors.New(why)
			}
			if s.machines == nil {
				return protocol.Thread{}, errors.New("This project runs on cloud machines, which are not enabled on this server")
			}
			m, err := s.machines.Create(ctx, lifecycle.CreateInput{
				WorkspaceID: a.WorkspaceID, OwnerUserID: a.RunAsUserID, Name: firstNonEmptyStr(title, "Automation run"),
				ProjectID: p.ID, Start: false,
			})
			if err != nil {
				return protocol.Thread{}, fmt.Errorf("Couldn't start a cloud machine: %v", err)
			}
			th.TargetID, machineID = m.TargetID, m.ID
		}
	default:
		return protocol.Thread{}, errors.New("unknown automation target")
	}
	if unlock != nil {
		defer unlock()
	}
	if strings.TrimSpace(th.TargetID) == "" {
		return protocol.Thread{}, errors.New("No device or machine to run on")
	}
	if proj != nil {
		// The project's folder on this target, by the rule the turn uses (TON-367).
		th.Cwd = s.storedProjectFolder(ctx, th)
		if th.Harness == "" {
			th.Harness = proj.DefaultHarness
		}
	}
	if th.Harness == "" {
		th.Harness = protocol.HarnessID(s.cfg.DefaultHarness)
	}
	if a.ModelKey != "" {
		// A pinned model never substitutes: the run uses exactly this model or fails.
		th.Harness = harnessOrDefault(protocol.HarnessID(a.Harness), string(th.Harness))
		th.ModelKey, th.RouteID = a.ModelKey, a.RouteID
	}
	// Check the final selection too: an unpinned run inherits its crew or project route.
	if _, foreign := s.foreignPersonalRoute(ctx, a.WorkspaceID, a.RunAsUserID, th.RouteID); foreign {
		return protocol.Thread{}, errors.New("The selected model uses another member's personal key")
	}
	th.Visibility = s.resolveRunVisibility(ctx, a.WorkspaceID, visibility)
	if p, ok := s.runAsPrincipal(ctx, a.WorkspaceID, a.RunAsUserID); ok && machineID == "" {
		if tgt, err := s.db.GetTarget(ctx, th.TargetID); err == nil && !s.targetUsableBy(ctx, p, tgt) {
			return protocol.Thread{}, errors.New("The run would use another member's personal device")
		}
	}
	if tgt, err := s.db.GetTarget(ctx, th.TargetID); err == nil && proj != nil {
		if why := proj.PlaceProblem(tgt); why != "" {
			return protocol.Thread{}, errors.New(why)
		}
	}
	created, err := s.db.CreateThread(ctx, th)
	if err != nil {
		return protocol.Thread{}, err
	}
	if machineID != "" {
		if err := s.db.SetThreadMachineID(ctx, created.ID, machineID); err != nil {
			return protocol.Thread{}, err
		}
	}
	if s.realtimeHub != nil {
		cp := created
		ev := protocol.WorkspaceEvent{WorkspaceID: created.WorkspaceID, Type: "thread.created", ThreadID: created.ID, Thread: &cp}
		if ev.ScopeToThread(created) {
			s.realtimeHub.BroadcastWorkspaceEvent(ev)
		}
	}
	return created, nil
}

// resolveRunVisibility is handleCreateThread's rule: the requested visibility (a captain's, for
// its crew), else the workspace default; private only where the workspace allows it.
func (s *Server) resolveRunVisibility(ctx context.Context, workspaceID, requested string) string {
	ws, err := s.db.GetWorkspace(ctx, workspaceID)
	switch requested {
	case "private":
		if err == nil && !ws.AllowPrivateThreads {
			return "workspace"
		}
		return "private"
	case "workspace":
		return "workspace"
	}
	if err == nil && ws.DefaultThreadVisibility == "private" && ws.AllowPrivateThreads {
		return "private"
	}
	return "workspace"
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// startTurnFrom is a StartTurnInput for a message a person caused (an approval decision).
func startTurnFrom(userID string, cause protocol.Cause, message string, src *protocol.MessageSource) turn.StartTurnInput {
	if cause.By != userID {
		cause = protocol.Cause{By: userID}
	}
	return turn.StartTurnInput{Message: message, UserID: userID, AutoWake: true, Source: src}.CausedAs(cause)
}
