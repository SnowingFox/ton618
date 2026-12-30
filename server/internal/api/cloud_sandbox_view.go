package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/sandbox"
)

// sandboxView is a sandbox as p may see it, with what sandboxAccess says about it. An admin sees that one of somebody's
// own project runs and can stop it, but not which project or thread it is.
func (s *Server) sandboxView(ctx context.Context, p auth.Principal, row db.CloudSandboxRow, full, manage bool) protocol.CloudSandbox {
	v := s.cloud.View(row)
	switch {
	case !s.maySeeOnly(p, row.ProjectOnlyUserID):
		return hiddenSandbox(v)
	case !full && manage:
		out := managedSandbox(v)
		if row.ThreadID != "" { // they may only not know another thread that works in it (TON-430)
			if th, err := s.db.GetThread(ctx, row.ThreadID); err == nil && s.canAccessThread(p, th) {
				out.ThreadID, out.Thread = v.ThreadID, v.Thread
			}
		}
		return out
	case !full:
		out := stateOnly(v)
		if row.ThreadID != "" { // they may only know another thread that works in it (TON-430)
			if th, err := s.db.GetThread(ctx, row.ThreadID); err != nil || !s.canAccessThread(p, th) {
				out.ThreadID, out.Thread = "", nil
			}
		}
		return out
	}
	v.RoomRunsOut = s.cloud.RoomRunsOut(ctx, row)
	return v
}

// opensSandboxThread reports whether the caller can open the thread that r belongs to. When it is deleted, only the person
// whose sandbox it is still learns about it. A row without a thread has nothing to open.
func (s *Server) opensSandboxThread(ctx context.Context, c cloudCaller, r db.CloudSandboxRow) bool {
	if r.ThreadID == "" {
		return true
	}
	th, known := c.threads[r.ThreadID]
	if !known {
		err := error(db.ErrNotFound)
		if c.threads == nil {
			th, err = s.db.GetThread(ctx, r.ThreadID)
		}
		if err != nil {
			return errors.Is(err, db.ErrNotFound) && c.userID != "" && c.userID == r.OwnerUserID
		}
	}
	return s.canAccessThread(c.p, th)
}

// opensOtherThreads reports whether the caller can open all the other threads that ever worked on the disk of r. As in
// opensSandboxThread, only the person of the sandbox learns about a deleted one. What can't be read counts as a no.
func (s *Server) opensOtherThreads(ctx context.Context, c cloudCaller, r db.CloudSandboxRow) bool {
	if r.ID == "" { // a row made up to ask about something else
		return true
	}
	members, threads := c.members[r.ID], c.threads
	if c.members == nil {
		var err error
		if threads, c.members, err = s.threadsOfSandboxes(ctx, []db.CloudSandboxRow{r}); err != nil {
			return false
		}
		members = c.members[r.ID]
	}
	for _, m := range members {
		th, known := threads[m.ThreadID]
		switch {
		case m.ThreadID == r.ThreadID:
		case !known:
			if c.userID == "" || c.userID != r.OwnerUserID {
				return false
			}
		case !s.canAccessThread(c.p, th):
			return false
		}
	}
	return true
}

// threadsOfSandboxes reads the threads of a list's rows at once, and who ever worked in the shared ones.
func (s *Server) threadsOfSandboxes(ctx context.Context, rows []db.CloudSandboxRow) (map[string]protocol.Thread, map[string][]db.CloudMember, error) {
	ids, boxes := make([]string, 0, len(rows)), rowIDs(rows)
	for _, r := range rows {
		if r.ThreadID != "" {
			ids = append(ids, r.ThreadID)
		}
	}
	members, err := s.db.MembersOfCloudSandboxes(ctx, boxes)
	if err != nil {
		return nil, nil, err
	}
	for _, all := range members {
		for _, m := range all {
			ids = append(ids, m.ThreadID)
		}
	}
	threads, err := s.db.ListThreadsByIDs(ctx, ids)
	out := make(map[string]protocol.Thread, len(threads))
	for _, th := range threads {
		out[th.ID] = th
	}
	return out, members, err
}

// matchTells reports whether it would say too much that row matches f: what it is for, or which thread it is.
func matchTells(f db.CloudSandboxFilter, row db.CloudSandboxRow, seesProject, seesThread bool) bool {
	if !seesProject && f.ThreadID+f.ProjectID+f.Query != "" {
		return true
	}
	return !seesThread && (f.ThreadID != "" || asksForThread(f, row))
}

// asksForThread reports whether f searches for the very thread that row belongs to.
func asksForThread(f db.CloudSandboxFilter, row db.CloudSandboxRow) bool {
	return f.Query != "" && (f.Query == row.ThreadID || strings.EqualFold(f.Query, row.ThreadCode))
}

// managersByThread splits the people who manage sb by whether they can open every thread on its disk. Nobody can when they
// can't be read.
func (s *Server) managersByThread(ctx context.Context, sb protocol.CloudSandbox, managers map[string]bool) (opens, rest []string) {
	row := db.CloudSandboxRow{ID: sb.ID, WorkspaceID: sb.WorkspaceID, ThreadID: sb.ThreadID, OwnerUserID: sb.OwnerUserID}
	threads, members, err := map[string]protocol.Thread{}, map[string][]db.CloudMember{}, error(nil)
	if s.db != nil {
		threads, members, err = s.threadsOfSandboxes(ctx, []db.CloudSandboxRow{row})
	}
	for id := range managers {
		c := cloudCaller{p: auth.Principal{Kind: auth.PrincipalUser, WorkspaceID: sb.WorkspaceID, UserID: id}, userID: id, threads: threads, members: members}
		if s.cfg.AuthMode != "jwt" && id == s.userID {
			c.p.Kind = auth.PrincipalLocalOwner
		}
		if err == nil && s.opensSandboxThread(ctx, c, row) && s.opensOtherThreads(ctx, c, row) {
			opens = append(opens, id)
		} else {
			rest = append(rest, id)
		}
	}
	return opens, rest
}

// managedSandbox is what somebody who manages a sandbox learns about it when they can't open its thread: whose it is, in
// which project, how big it is and what it costs. Neither the thread nor a text that can name its work.
func managedSandbox(v protocol.CloudSandbox) protocol.CloudSandbox {
	out := hiddenSandbox(v)
	out.WorkspaceID, out.OwnerUserID, out.OwnerName, out.ProjectID, out.ProjectName = v.WorkspaceID, v.OwnerUserID, v.OwnerName, v.ProjectID, v.ProjectName
	out.VCPU, out.MemoryMB, out.DiskMB = v.VCPU, v.MemoryMB, v.DiskMB
	out.RunSeconds, out.MeteredAt, out.CostMicros, out.Runs = v.RunSeconds, v.MeteredAt, v.CostMicros, v.Runs
	out.LastRunningAt, out.LastActiveAt, out.WorkLost, out.SavedAt = v.LastRunningAt, v.LastActiveAt, v.WorkLost, v.SavedAt
	return out
}

// hiddenSandbox is all that others learn about a sandbox of somebody's own project: that it runs, how
// big it is, since when, and until when it is kept. Its id and the numbers of its use and failure are what stops it.
func hiddenSandbox(v protocol.CloudSandbox) protocol.CloudSandbox {
	return protocol.CloudSandbox{ID: v.ID, Kind: v.Kind, State: v.State, Display: v.Display, Busy: v.Busy, Size: v.Size, ProviderLabel: v.ProviderLabel,
		ServiceName: v.ServiceName, Unavailable: v.Unavailable, RequestedAt: v.RequestedAt, StartedAt: v.StartedAt, PausedAt: v.PausedAt,
		ExpiresAt: v.ExpiresAt, EndedAt: v.EndedAt, EndReason: v.EndReason,
		Used: v.Used, UseCount: v.UseCount, Failure: v.Failure, SavesFirst: v.SavesFirst, Spare: v.Spare, KeepUntil: v.KeepUntil}
}

// stateOnly strips what a thread viewer who is not the owner may not see. That the work is not saved, and until
// when it is kept, matters to everybody who writes in the thread. The reason can name files.
func stateOnly(v protocol.CloudSandbox) protocol.CloudSandbox {
	out := protocol.CloudSandbox{ID: v.ID, Kind: v.Kind, ThreadID: v.ThreadID, Thread: v.Thread, State: v.State, Display: v.Display,
		Busy: v.Busy, StartedFrom: v.StartedFrom, ProviderLabel: v.ProviderLabel, ServiceName: v.ServiceName, Size: v.Size,
		RequestID: v.RequestID, Unavailable: v.Unavailable, RequestedAt: v.RequestedAt, StartedAt: v.StartedAt, EndedAt: v.EndedAt,
		EndReason: v.EndReason, ExpiresAt: v.ExpiresAt, PausedAt: v.PausedAt,
		Used: v.Used, KeepUntil: v.KeepUntil, WorkLost: v.WorkLost, SavedAt: v.SavedAt, SavedPulls: v.SavedPulls}
	switch v.StateReason {
	case protocol.CloudStateNotPushed, protocol.CloudStateLeftOut, protocol.CloudStateWaits, protocol.CloudStateUnproven:
		out.StateReason, out.Pushed = v.StateReason, v.Pushed // the files and the reason can name what is in the work
		if len(v.Files) > 0 && v.Pushed == db.CloudPushedAll {
			out.StateReason = protocol.CloudStateLeftOut // that some are only there, without their names
		}
	}
	return out
}

// POST /api/cloud/sandboxes/{id}/warned {use, failure}: the app showed its person this warning that work in their sandbox
// is not saved. Only after that, and three days, may such work end at its date (TON-362). Somebody else's look is no
// warning, and neither is one at an earlier problem.
func (s *Server) handleCloudWarned(w http.ResponseWriter, r *http.Request) {
	row, c, ok, _, _ := s.loadCloudSandbox(w, r)
	if !ok {
		return
	}
	if c.p.Kind == auth.PrincipalTurn || (row.OwnerUserID != "" && row.OwnerUserID != c.userID) {
		writeError(w, http.StatusForbidden, "forbidden", "only the sandbox's owner can confirm that")
		return
	}
	var seen protocol.CloudDiskUse
	if err := decodeJSON(r, &seen); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	switch counted, err := s.cloud.PersonWarned(r.Context(), seenDisk(row.ID, seen)); {
	case err != nil:
		handleDBError(w, err, "could not record it")
	case !counted:
		writeError(w, http.StatusConflict, "sandbox_changed", "the sandbox is not as you saw it any more")
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

// GET /api/admin/cloud/kept: sandboxes that need an operator.
func (s *Server) handleAdminCloudKept(w http.ResponseWriter, r *http.Request) {
	if !s.requireCloudOperator(w, r) {
		return
	}
	kept, err := s.cloud.KeptOverview(r.Context())
	if err != nil {
		handleDBError(w, err, "could not list sandboxes")
		return
	}
	every := slices.Concat(kept.CantPause, kept.CantSave, kept.Leftovers)
	all, err := s.operatorSees(r, every...)
	if err != nil {
		handleDBError(w, err, "could not list sandboxes")
		return
	}
	shared, err := s.sharedThreads(r.Context(), every, s.operatorOpens(r))
	if err != nil {
		handleDBError(w, err, "could not list sandboxes")
		return
	}
	copies, err := s.cloud.CopyLimitsReached(r.Context())
	if err != nil {
		handleDBError(w, err, "could not read the limits for copies")
		return
	}
	view := func(rows []db.CloudSandboxRow) []protocol.CloudSandbox {
		out := make([]protocol.CloudSandbox, 0, len(rows))
		for _, row := range rows {
			v := s.operatorView(auth.FromContext(r.Context()), row, all(row))
			v.CloudSharedThreads = shared[row.ID]
			out = append(out, v)
		}
		return out
	}
	writeJSON(w, http.StatusOK, protocol.CloudKept{CantPause: view(kept.CantPause), CantSave: view(kept.CantSave), Leftovers: view(kept.Leftovers), Waiting: kept.Waiting, ForPerson: kept.ForPerson, NearLimit: kept.NearLimit, Copies: copies})
}

// POST /api/admin/cloud/sandboxes/{id}/end {use, failure}: an operator ends a disk that no thread uses any more. Like
// everybody, they decide about exactly the disk and use they saw.
func (s *Server) handleAdminCloudEnd(w http.ResponseWriter, r *http.Request) {
	if !s.requireCloudOperator(w, r) {
		return
	}
	var seen protocol.CloudDiskUse
	if err := decodeJSON(r, &seen); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	row, err := s.db.GetCloudSandbox(r.Context(), id)
	if err != nil || !row.Spare {
		writeError(w, http.StatusNotFound, "not_found", "no such sandbox without a thread")
		return
	}
	if row.UseCount > 0 && !s.requirePerson(w, r, appAction{"end a sandbox with work that isn't saved", "End it", "/admin/cloud"}) {
		return
	}
	all, err := s.operatorSees(r, row)
	if err != nil {
		handleDBError(w, err, "could not read the sandbox")
		return
	}
	out, err := s.cloud.Kill(r.Context(), id, sandbox.Seen{Disk: seenDisk(id, seen), NoSave: true},
		sandbox.Actor{Kind: protocol.CloudActorUser, ID: s.callerUserID(r)}, protocol.CloudEndAdmin)
	if err != nil {
		writeCloudActionError(w, err, all(row))
		return
	}
	writeJSON(w, http.StatusOK, s.operatorView(auth.FromContext(r.Context()), out, all(row)))
}
