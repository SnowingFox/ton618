package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// deleteAfterSaving runs a deletion. When it is refused because of work on a shared disk and the person chose to save that first
// (?save=1), the disk is saved for exactly this deletion, which counts no other save (TON-430). problem is why that didn't work.
// A save takes minutes, so after it mayStill asks again whether they may delete it: db.ErrNotFound when not.
func (s *Server) deleteAfterSaving(r *http.Request, mayStill func(ctx context.Context, p auth.Principal) (bool, error), remove func(proofs []db.CloudSaveProof) error) (problem string, err error) {
	var proofs []db.CloudSaveProof
	for {
		err = remove(proofs)
		var unsaved *db.SharedWorkUnsavedError
		if !errors.As(err, &unsaved) || r.URL.Query().Get("save") != "1" || s.cloud == nil {
			return "", err
		}
		id := unsaved.Disk.ID
		if slices.ContainsFunc(proofs, func(p db.CloudSaveProof) bool { return p.SandboxID == id }) {
			return "the sandbox was used again after the save", err
		}
		c := s.cloudCallerOf(r)
		row, gerr := s.db.GetCloudSandbox(r.Context(), id)
		if gerr != nil {
			return "", gerr
		}
		_, _, manage := s.sandboxAccess(r.Context(), c, row)
		if !manage || c.turnThread != "" {
			return "only the sandbox's owner or a workspace admin can save it", err
		}
		saved, serr := s.cloud.SaveNow(r.Context(), id, sandbox.Actor{Kind: protocol.CloudActorUser, ID: c.userID})
		if saved.State == protocol.CloudSandboxPaused {
			s.flushSandboxShellSessions(id, "paused")
		}
		now, member, merr := s.principalNow(r.Context(), auth.FromContext(r.Context()))
		if merr != nil {
			return "", merr
		}
		may := false
		if member {
			if may, merr = mayStill(r.Context(), now); merr != nil {
				return "", merr
			}
		}
		if !may {
			return "", db.ErrNotFound
		}
		if serr != nil {
			return cloudActionProblem(serr, s.seesInFullNow(r.Context(), c, now, id)), err
		}
		if saved.SaveUntil == nil {
			return "the save has no result", err
		}
		proofs = append(proofs, db.CloudSaveProof{SandboxID: id, Until: *saved.SaveUntil})
	}
}

// principalNow is p with the role that they have in the workspace at this moment, not when the request came, and never more
// than the request had. member is false when they have left it.
func (s *Server) principalNow(ctx context.Context, p auth.Principal) (now auth.Principal, member bool, err error) {
	if s.cfg.AuthMode == "jwt" && p.UserID != "" {
		role, err := s.db.GetWorkspaceMemberRole(ctx, p.WorkspaceID, p.UserID)
		if errors.Is(err, db.ErrNotFound) {
			return p, false, nil
		}
		if err != nil {
			return p, false, err
		}
		if now := auth.Role(role); p.Role.AtLeast(now) {
			p.Role = now
		}
	}
	return p, true, nil
}

// seesInFullNow reports whether a caller, as now, may read what is on the disk of a sandbox at this moment. A save takes
// minutes, and its reason names files. false when it can't be read.
func (s *Server) seesInFullNow(ctx context.Context, c cloudCaller, now auth.Principal, sandboxID string) bool {
	row, err := s.db.GetCloudSandbox(ctx, sandboxID)
	if err != nil {
		return false
	}
	c.p, c.admin = now, c.admin && isWorkspaceAdmin(now)
	_, full, _ := s.sandboxAccess(ctx, c, row)
	return full
}

// refusedForSharedWork answers a deletion that was refused because work is only on a disk that several threads share: nobody
// would get at it any more (TON-430). It names the threads that the caller can open and counts the others. false: err is
// something else, or nil, and nothing was answered.
func (s *Server) refusedForSharedWork(w http.ResponseWriter, r *http.Request, problem string, err error) bool {
	var unsaved *db.SharedWorkUnsavedError
	if !errors.As(err, &unsaved) {
		return false
	}
	p := auth.FromContext(r.Context())
	names, hidden := []protocol.CloudThreadRef{}, len(unsaved.Threads)
	if threads, lerr := s.db.ListThreadsByIDs(r.Context(), unsaved.Threads); lerr == nil {
		for _, id := range unsaved.Threads {
			for _, th := range threads {
				if th.ID == id && s.canAccessThread(p, th) {
					names, hidden = append(names, protocol.CloudThreadRef{ID: th.ID, Code: th.Code, Title: th.Title}), hidden-1
				}
			}
		}
	}
	whose := fmt.Sprintf("%d threads", hidden)
	if hidden == 1 {
		whose = "a thread"
	}
	if len(names) > 0 {
		whose = firstNonEmpty(names[0].Code, names[0].Title, "a thread")
		switch more := len(names) + hidden - 1; {
		case more == 1:
			whose += " and 1 more thread"
		case more > 1:
			whose += fmt.Sprintf(" and %d more threads", more)
		}
	}
	message := "Nothing was deleted: work of " + whose + " is only in a cloud sandbox that several threads share. Save it now, or end that sandbox first"
	if problem != "" {
		message = "Nothing was deleted: " + problem
	}
	writeJSON(w, http.StatusConflict, map[string]any{"code": "shared_sandbox_unsaved", "error": message, "message": message,
		"details": map[string]any{"sandbox": unsaved.Disk.ID, "threads": names, "hidden": hidden}})
	return true
}
