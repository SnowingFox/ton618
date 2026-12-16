package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-120: a thread that runs on someone's personal device is driven only by that device's
// owner. Seeing the thread (workspace visibility) is not enough to run agents on, read git
// state from, or create worktrees on another person's computer. Admins are no exception.
//
// The owner rule comes from targetUsableBy: a personal device (paired/enrolled, not shared)
// is usable only by the user who added it. Turn tokens carry the thread owner's user id, so
// an agent's own follow-up work on its thread keeps working.

// errCodePersonalDevice is the error code for a refused action on a colleague's device.
const errCodePersonalDevice = "personal_device"

// personalDeviceMessage is the calm route error a refused sender sees.
const personalDeviceMessage = "This thread runs on a teammate's personal device. Only its owner can run it. Pick your own device or a shared one to continue."

// personalDeviceOwner returns the owner of the personal device target targetID runs on
// (its own device target, or an SSH/docker target reached through that device), "" when the
// target runs anywhere else: a shared device, a pool host, a cloud machine, a server node.
func (s *Server) personalDeviceOwner(ctx context.Context, targetID string) string {
	targetID = strings.TrimSpace(targetID)
	if s.db == nil || targetID == "" {
		return ""
	}
	tgt, err := s.db.GetTarget(ctx, targetID)
	if err != nil || tgt.MachineID != "" || strings.TrimSpace(tgt.NodeID) == "" {
		return ""
	}
	n, err := s.db.GetNode(ctx, tgt.NodeID)
	if err != nil || (n.Kind != "device" && n.Kind != "ssh") || n.Access == deviceAccessShared {
		return ""
	}
	return strings.TrimSpace(n.OwnerUserID)
}

// threadDeviceUsableBy reports whether p may run work on the device thread t runs on: true
// unless t runs on a personal device that p does not own.
func (s *Server) threadDeviceUsableBy(ctx context.Context, p auth.Principal, t protocol.Thread) bool {
	owner := s.personalDeviceOwner(ctx, t.TargetID)
	if owner == "" {
		return true
	}
	uid := strings.TrimSpace(p.UserID)
	if uid == "" && p.Kind == auth.PrincipalLocalOwner {
		uid = s.userID
	}
	return uid != "" && uid == owner
}

// loadRunnableThread is loadAccessibleThread for routes that run something on the thread's
// target (turns, steers, btw, worktrees, git, checkout retry, files): 404 when the caller can't
// see the thread, 403 personal_device when it runs on a personal device the caller doesn't own.
func (s *Server) loadRunnableThread(w http.ResponseWriter, r *http.Request, threadID string) (protocol.Thread, bool) {
	th, ok := s.loadAccessibleThread(w, r, threadID)
	if !ok {
		return protocol.Thread{}, false
	}
	if !s.threadDeviceUsableBy(r.Context(), auth.FromContext(r.Context()), th) {
		s.auditDenied(r, auth.FromContext(r.Context()), "thread "+th.ID+" runs on another user's personal device")
		writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
		return protocol.Thread{}, false
	}
	return th, true
}

// turnSenderMayUseThreadDevice is wired into the coordinator (SetSenderDeviceCheck): the
// defense-in-depth re-check in StartTurn/SendOrSteer with the sender's user id. Internal wakes
// (crew updates, plan decisions, task resumes) carry no sender and act as the thread owner;
// a sender who is the thread's creator always passes the owner check below.
func (s *Server) turnSenderMayUseThreadDevice(ctx context.Context, t protocol.Thread, senderUserID string) bool {
	senderUserID = strings.TrimSpace(senderUserID)
	if senderUserID == "" {
		return true
	}
	p := auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: t.WorkspaceID, UserID: senderUserID}
	return s.threadDeviceUsableBy(ctx, p, t)
}

// authorizeThreadDeviceWS guards WS thread commands that run on the device (turn.steer).
func (s *Server) authorizeThreadDeviceWS(ctx context.Context, workspaceID, userID, threadID string) bool {
	if s.db == nil {
		return true
	}
	th, err := s.db.GetThread(ctx, threadID)
	if err != nil {
		return false
	}
	p := auth.FromContext(ctx)
	if p.WorkspaceID == "" {
		p.WorkspaceID = workspaceID
	}
	if p.UserID == "" {
		p.UserID = userID
	}
	return s.threadDeviceUsableBy(ctx, p, th)
}
