package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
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
const personalDeviceMessage = "You don’t have access to this thread’s device. Choose a device you can use to continue."

// Recheck access for each sender, including on a previously shared thread.
// The owner check in turn routing independently covers unattended wakes.
func (s *Server) threadDeviceUsableBy(ctx context.Context, p auth.Principal, t protocol.Thread) bool {
	if s.db == nil || t.TargetID == "" || isCloudTargetID(t.TargetID) {
		return true
	}
	tgt, err := s.db.GetTarget(ctx, t.TargetID)
	if err != nil {
		return errors.Is(err, db.ErrNotFound)
	}
	return s.targetUsableBy(ctx, p, tgt)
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
