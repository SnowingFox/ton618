package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// Access control, ownership and target checks for automations (TON-168, TON-254).
//
// Ownership follows run_as_user_id (the person whose access, devices and personal routes the
// automation executes with). CreatedByUserID is only a fallback for legacy rows with no
// run_as_user_id — once RunAsUserID is set and differs from the caller, CreatedByUserID grants
// no edit, approval, or run rights. Workspace admins who are not the run-as owner get moderation
// controls only (disable or delete, or decline a pending draft); they never mutate substantive
// fields, enable, or trigger runs under another member's run_as_user_id.

// automationVisible reports whether the caller is in the automation's workspace and can see its target.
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

// isAutomationOwner reports whether p is the human owner of a (its run-as user, or its creator
// only when no run-as user is recorded).
func (s *Server) isAutomationOwner(p auth.Principal, a db.AutomationRecord) bool {
	if p.Kind != auth.PrincipalLocalOwner && p.Kind != auth.PrincipalUser {
		return false
	}
	uid := s.principalUserID(p)
	if uid == "" {
		return false
	}
	if a.RunAsUserID != "" {
		return uid == a.RunAsUserID
	}
	return uid == a.CreatedByUserID
}

// automationCanAdminModerate reports whether p is a human workspace admin/owner who may pause
// (disable), delete, or decline pending drafts for moderation.
func (s *Server) automationCanAdminModerate(p auth.Principal) bool {
	if p.Kind != auth.PrincipalLocalOwner && p.Kind != auth.PrincipalUser {
		return false
	}
	return isWorkspaceAdmin(p)
}

// automationEditable reports whether the caller may make full edits to a: its run-as owner, or
// the captain's own turn editing an automation it drafted for itself (pending drafts, or approved
// automations only while the turn acts for the run-as owner). Non-owner workspace admins and
// non-run-as creators are excluded so substantive edits can never execute under another user's
// run_as_user_id.
func (s *Server) automationEditable(r *http.Request, a db.AutomationRecord) bool {
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn {
		th, ok := s.actingThread(r)
		if !ok || !th.IsCaptain || th.ID != a.CaptainID || a.CreatedByThreadID != th.ID {
			return false
		}
		if a.Approval == string(protocol.AutomationApprovalPending) {
			return true
		}
		uid := s.principalUserID(p)
		return a.RunAsUserID != "" && uid != "" && uid == a.RunAsUserID
	}
	return s.isAutomationOwner(p, a)
}

// automationCanDelete reports whether the caller may delete a: its owner or a workspace admin
// (moderation). Agents never delete automations.
func (s *Server) automationCanDelete(r *http.Request, a db.AutomationRecord) bool {
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn {
		return false
	}
	return s.isAutomationOwner(p, a) || s.automationCanAdminModerate(p)
}

// automationRunnable reports whether the caller may trigger a manual or test run of a: its run-as
// owner, or (for non-test runs only) its own captain's turn acting for the run-as owner.
func (s *Server) automationRunnable(r *http.Request, a db.AutomationRecord, test bool) bool {
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn {
		if test {
			return false
		}
		th, ok := s.actingThread(r)
		if !ok || !th.IsCaptain || a.CaptainID == "" || th.ID != a.CaptainID {
			return false
		}
		uid := s.principalUserID(p)
		return a.RunAsUserID != "" && uid != "" && uid == a.RunAsUserID
	}
	return s.isAutomationOwner(p, a)
}

// automationCanDecide reports whether the caller may approve or decline a pending draft (human
// actors only): approving is strictly owner-only so a non-owner workspace admin cannot take over
// run_as_user_id or enable another member's draft; workspace admins may still decline pending
// drafts for moderation.
func (s *Server) automationCanDecide(r *http.Request, a db.AutomationRecord, approve bool) bool {
	p := auth.FromContext(r.Context())
	if s.isAutomationOwner(p, a) {
		return true
	}
	return !approve && s.automationCanAdminModerate(p)
}

// resolveAutomationRunAs returns the authenticated human user id to assign as run_as_user_id.
// In jwt mode an empty caller user id fails closed rather than falling back to the local owner.
func (s *Server) resolveAutomationRunAs(r *http.Request) (string, bool) {
	uid := s.callerUserID(r)
	if uid == "" && s.cfg.AuthMode != "jwt" {
		uid = s.userID
	}
	return uid, uid != ""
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

// isDisableOnlyAutomationPatch reports whether in strictly disables the automation (`{"enabled": false}`)
// without setting or modifying any other field. Non-owner workspace admins are restricted to this
// moderation-only PATCH so they can stop an automation without editing or re-arming it.
func isDisableOnlyAutomationPatch(in protocol.UpdateAutomationInput) bool {
	return in.Enabled != nil && !*in.Enabled &&
		in.Name == nil &&
		in.Description == nil &&
		in.Instructions == nil &&
		in.TargetKind == nil &&
		in.CaptainID == nil &&
		in.ProjectID == nil &&
		in.ThreadMode == nil &&
		in.Harness == nil &&
		in.ModelKey == nil &&
		in.RouteID == nil &&
		in.MaxRunsPerDay == nil &&
		in.Preflight == nil &&
		in.NotifyOnFailure == nil &&
		in.Triggers == nil
}

// automationSubstanceChanged reports whether an update changes what an automation does: its
// instructions, triggers, target, thread mode, model, run condition, failure notifications,
// daily cap, or enabling it.
func automationSubstanceChanged(before, after db.AutomationRow, in protocol.UpdateAutomationInput) bool {
	return in.Triggers != nil ||
		before.Instructions != after.Instructions ||
		before.Preflight != after.Preflight ||
		before.TargetKind != after.TargetKind || before.CaptainID != after.CaptainID || before.ProjectID != after.ProjectID ||
		before.ThreadMode != after.ThreadMode ||
		before.ModelKey != after.ModelKey || before.RouteID != after.RouteID || before.Harness != after.Harness ||
		before.MaxRunsPerDay != after.MaxRunsPerDay ||
		before.NotifyOnFailure != after.NotifyOnFailure ||
		(in.Enabled != nil && *in.Enabled && !before.Enabled)
}

// automationTarget resolves and checks the captain or project an automation runs in, including
// write access and personal-device ownership for human callers.
func (s *Server) automationTarget(w http.ResponseWriter, r *http.Request, kind protocol.AutomationTargetKind, captainRef, projectRef string) (protocol.AutomationTargetKind, string, string, bool) {
	captainRef, projectRef = strings.TrimSpace(captainRef), strings.TrimSpace(projectRef)
	if kind == "" {
		if projectRef != "" && captainRef == "" {
			kind = protocol.AutomationTargetProject
		} else {
			kind = protocol.AutomationTargetCaptain
		}
	}
	p := auth.FromContext(r.Context())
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
		if p.Kind == auth.PrincipalTurn {
			if th, ok := s.actingThread(r); !ok || !th.IsCaptain || th.ID != id {
				writeError(w, http.StatusForbidden, "forbidden", "an agent can only draft automations for its own captain")
				return "", "", "", false
			}
			return kind, id, "", true
		}
		cap, err := s.db.GetThread(r.Context(), id)
		if err != nil {
			writeError(w, http.StatusNotFound, "not_found", "captain not found")
			return "", "", "", false
		}
		if !s.canWriteThread(r.Context(), writerPrincipal(r), cap) {
			writeReadOnly(w)
			return "", "", "", false
		}
		if !s.threadDeviceUsableBy(r.Context(), p, cap) {
			s.auditDenied(r, p, "automation target captain "+cap.ID+" runs on another user's personal device")
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
			return "", "", "", false
		}
		if strings.TrimSpace(cap.TargetID) != "" {
			if tgt, err := s.db.GetTarget(r.Context(), cap.TargetID); err == nil && !s.targetUsableBy(r.Context(), p, tgt) {
				s.auditDenied(r, p, "automation target captain "+cap.ID+" target "+cap.TargetID+" is unusable by caller")
				writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
				return "", "", "", false
			}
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
		if p.Kind == auth.PrincipalTurn {
			writeError(w, http.StatusForbidden, "forbidden", "agents draft automations for their captain, not for projects")
			return "", "", "", false
		}
		if strings.TrimSpace(proj.TargetID) != "" {
			if tgt, err := s.db.GetTarget(r.Context(), proj.TargetID); err == nil && !s.targetUsableBy(r.Context(), p, tgt) {
				s.auditDenied(r, p, "automation target project "+proj.ID+" runs on another user's personal device")
				writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
				return "", "", "", false
			}
		}
		return kind, "", proj.ID, true
	}
	writeError(w, http.StatusBadRequest, "validation_error", "targetKind must be captain or project")
	return "", "", "", false
}

// automationIdempotencyMatches verifies that an existing automation returned on an Idempotency-Key
// hit belongs to the caller, remains visible to them, and targets the same captain/project (TON-280).
func (s *Server) automationIdempotencyMatches(r *http.Request, rec db.AutomationRecord, kind protocol.AutomationTargetKind, captainID, projectID string) bool {
	if !s.automationVisible(r, rec) {
		return false
	}
	if rec.TargetKind != string(kind) || rec.CaptainID != captainID || rec.ProjectID != projectID {
		return false
	}
	p := auth.FromContext(r.Context())
	uid := s.callerUserID(r)
	if p.Kind == auth.PrincipalTurn {
		th, ok := s.actingThread(r)
		if !ok || rec.CreatedByThreadID != th.ID {
			return false
		}
		return rec.CreatedByUserID == "" || rec.CreatedByUserID == uid
	}
	if rec.CreatedByThreadID != s.draftingCaptain(r) || !s.isAutomationOwner(p, rec) {
		return false
	}
	return rec.CreatedByUserID == "" || rec.CreatedByUserID == uid
}

// automationCrewTargetUsable verifies that a human caller may use a captain's configured crew
// target when an automation creates fresh crew threads (`threadMode != single`).
func (s *Server) automationCrewTargetUsable(w http.ResponseWriter, r *http.Request, kind protocol.AutomationTargetKind, captainID string, mode protocol.AutomationThreadMode) bool {
	if kind != protocol.AutomationTargetCaptain || mode == protocol.AutomationThreadSingle || strings.TrimSpace(captainID) == "" {
		return true
	}
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn {
		return true
	}
	cap, err := s.db.GetThread(r.Context(), captainID)
	if err != nil {
		return true
	}
	if d := crewDefaultsFor(cap); d.machineID == "" && strings.TrimSpace(d.targetID) != "" {
		if tgt, err := s.db.GetTarget(r.Context(), d.targetID); err == nil && !s.targetUsableBy(r.Context(), p, tgt) {
			s.auditDenied(r, p, "automation crew target "+d.targetID+" runs on another user's personal device")
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
			return false
		}
	}
	return true
}
