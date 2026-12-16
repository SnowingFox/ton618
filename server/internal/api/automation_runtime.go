package api

import (
	"context"
	"errors"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/automations"
	"github.com/SnowingFox/ton618/server/internal/db"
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
	if s.realtimeHub != nil {
		h.Broadcast = s.realtimeHub.BroadcastWorkspaceEvent
	}
	return h
}

// SetAutomations attaches the automations service (main wires it after both exist).
func (s *Server) SetAutomations(svc *automations.Service) { s.automations = svc }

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
// a member of the workspace, can see and write the captain (or see the project), and can use
// the pinned model's route. An error disables the automation with that reason.
func (s *Server) checkAutomationRunAs(ctx context.Context, a db.AutomationRecord) error {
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
	case protocol.AutomationTargetProject:
		proj, err := s.db.GetProject(ctx, a.ProjectID)
		if err != nil {
			return errors.New("The project was removed")
		}
		if !s.canAccessProject(p, proj) {
			return errors.New("Its run-as person can no longer see this project")
		}
		if a.StandingThreadID != "" {
			if th, err := s.db.GetThread(ctx, a.StandingThreadID); err == nil && !s.canWriteThread(ctx, p, th) {
				return errors.New("Its run-as person can no longer use the standing thread")
			}
		}
	}
	if a.RouteID != "" {
		if _, foreign := s.foreignPersonalRoute(ctx, a.WorkspaceID, a.RunAsUserID, a.RouteID); foreign {
			return errors.New("The pinned model uses another member's personal key")
		}
	}
	return nil
}

// checkWakeupSender re-checks that the person a wake-up runs as may still write the thread.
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
	return nil
}

// createAutomationRunThread starts the thread a run works in, as the run-as user:
//   - captain target: a crew thread of the captain, on the captain's crew target and model;
//   - project target: a thread in the project, on its target and defaults.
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
	switch protocol.AutomationTargetKind(a.TargetKind) {
	case protocol.AutomationTargetCaptain:
		cap, err := s.db.GetThread(ctx, a.CaptainID)
		if err != nil {
			return protocol.Thread{}, errors.New("The captain was removed")
		}
		d := crewDefaultsFor(cap)
		th.CaptainID = cap.ID
		th.ProjectID = cap.ProjectID
		th.Visibility = cap.Visibility
		th.EditorUserIDs = append([]string{cap.CreatedByUserID}, cap.EditorUserIDs...)
		th.TargetID = d.targetID
		th.Harness = d.harness
		th.ModelKey, th.RouteID = d.modelKey, d.routeID
		if d.effort != "" {
			th.Effort = d.effort
		}
		if d.machineID != "" {
			if m, err := s.db.GetMachine(ctx, d.machineID); err == nil && m.TargetID != "" {
				th.TargetID = m.TargetID
			}
		}
		if th.TargetID == "" {
			th.TargetID = cap.TargetID
		}
		if th.ProjectID != "" && th.TargetID == cap.TargetID {
			th.Cwd = ""
		}
		if th.Cwd == "" && th.TargetID == cap.TargetID {
			th.Cwd = cap.Cwd
		}
	case protocol.AutomationTargetProject:
		proj, err := s.db.GetProject(ctx, a.ProjectID)
		if err != nil {
			return protocol.Thread{}, errors.New("The project was removed")
		}
		th.ProjectID = proj.ID
		th.TargetID = proj.TargetID
		th.Cwd = proj.Cwd
		th.Harness = proj.DefaultHarness
		th.ModelKey, th.RouteID = proj.DefaultModelKey, proj.DefaultRouteID
		th.Visibility = "workspace"
	default:
		return protocol.Thread{}, errors.New("unknown automation target")
	}
	if th.TargetID == "" {
		th.TargetID = db.DefaultLocalTargetID
	}
	if th.Harness == "" {
		th.Harness = protocol.HarnessID(s.cfg.DefaultHarness)
	}
	if a.ModelKey != "" {
		// A pinned model never substitutes: the run uses exactly this model or fails.
		th.Harness = harnessOrDefault(protocol.HarnessID(a.Harness), string(th.Harness))
		th.ModelKey, th.RouteID = a.ModelKey, a.RouteID
	}
	if p, ok := s.runAsPrincipal(ctx, a.WorkspaceID, a.RunAsUserID); ok {
		if tgt, err := s.db.GetTarget(ctx, th.TargetID); err == nil && !s.targetUsableBy(ctx, p, tgt) {
			return protocol.Thread{}, errors.New("The run would use another member's personal device")
		}
	}
	created, err := s.db.CreateThread(ctx, th)
	if err != nil {
		return protocol.Thread{}, err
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

// startTurnFrom is a StartTurnInput for a message a person caused (an approval decision).
func startTurnFrom(userID, message string, src *protocol.MessageSource) turn.StartTurnInput {
	return turn.StartTurnInput{Message: message, UserID: userID, AutoWake: true, Source: src}
}
