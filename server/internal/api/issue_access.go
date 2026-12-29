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

// issueEvent builds a realtime WorkspaceEvent for an issue, scoped to the issue's owning captain
// (or assigned thread when captain-less) so private captains' and private threads' issues never
// broadcast workspace-wide (TON-261). Returns (_, false) on fail-closed lookup errors.
func (s *Server) issueEvent(ctx context.Context, evType, issueID string, iss *protocol.Issue, scopeThread *protocol.Thread, workspaceID ...string) (protocol.WorkspaceEvent, bool) {
	ws := ""
	if iss != nil {
		if !validIssueScope(*iss) {
			return protocol.WorkspaceEvent{}, false
		}
		ws = iss.WorkspaceID
	}
	if ws == "" && len(workspaceID) > 0 {
		ws = workspaceID[0]
	}
	if ws == "" {
		// Without a workspace the hub would send the event to the default workspace's sockets.
		return protocol.WorkspaceEvent{}, false
	}
	ev := protocol.WorkspaceEvent{
		WorkspaceID: ws,
		Type:        evType,
		IssueID:     issueID,
	}
	if scopeThread != nil {
		if !ev.ScopeToThread(*scopeThread) {
			return ev, false
		}
	} else if s.db != nil && iss != nil {
		targetID := strings.TrimSpace(iss.CaptainID)
		if targetID == "" {
			targetID = strings.TrimSpace(iss.AssignedThreadID)
		}
		if targetID != "" {
			th, err := s.db.GetThread(ctx, targetID)
			if err != nil {
				return ev, false
			}
			if !ev.ScopeToThread(th) {
				return ev, false
			}
		}
	}
	if iss != nil && iss.ProjectOnlyUserID != "" && !intersectDeviceAudience(&ev, []string{iss.ProjectOnlyUserID}) {
		return ev, false
	}
	if evType != "issue.deleted" && iss != nil {
		cp := *iss
		// A shared event has no single viewer. Lists refetch viewer-specific
		// counts and related issue references after the notification.
		cp.SubIssueCount, cp.SubIssueDoneCount = 0, 0
		if s.db != nil && cp.ParentIssueID != "" {
			visible, _ := s.db.VisibleIssueIDs(db.WithIssueViewer(ctx, "", ""), []string{cp.ParentIssueID})
			if !visible[cp.ParentIssueID] {
				cp.ParentIssueID = ""
			}
		}
		if s.db != nil && len(cp.Links) > 0 {
			cp.Links = s.filterBroadcastIssueLinks(ctx, cp.Links, cp.CaptainID)
		}
		ev.Issue = &cp
	}
	return ev, true
}

func (s *Server) broadcastIssueEvent(evType, issueID string, iss *protocol.Issue, workspaceID ...string) {
	s.broadcastIssueEventContext(context.Background(), evType, issueID, iss, workspaceID...)
}

func (s *Server) broadcastIssueEventContext(ctx context.Context, evType, issueID string, iss *protocol.Issue, workspaceID ...string) {
	if s.realtimeHub == nil || ctx.Err() != nil {
		return
	}
	if ev, ok := s.issueEvent(ctx, evType, issueID, iss, nil, workspaceID...); ok && ctx.Err() == nil {
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
}

func (s *Server) broadcastIssueDeleted(existing protocol.Issue) {
	if s.realtimeHub == nil {
		return
	}
	var scope *protocol.Thread
	if s.db != nil {
		tid := strings.TrimSpace(existing.CaptainID)
		if tid == "" {
			tid = strings.TrimSpace(existing.AssignedThreadID)
		}
		if tid != "" {
			th, err := s.db.GetThread(context.Background(), tid)
			if err != nil {
				return
			}
			scope = &th
		}
	}
	if ev, ok := s.issueEvent(context.Background(), "issue.deleted", existing.ID, &existing, scope, existing.WorkspaceID); ok {
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
}

// A draining older writer might try to reassign an issue without knowing
// its primary relationship. Never fall back to a broader audience.
func validIssueScope(iss protocol.Issue) bool {
	return iss.WorkstreamID == "" || (iss.CaptainID == iss.WorkstreamID && iss.AssignedThreadID == iss.WorkstreamID)
}

// canAccessIssue reports whether p may view iss (TON-261):
//   - workspace must match p's workspace;
//   - when iss belongs to a captain, p must be able to access that captain (or p is a turn token
//     whose own thread is explicitly assigned to iss);
//   - when iss has no captain but has an assigned thread, p must be able to access that thread;
//   - when its project is one person's, p must be that person (TON-369).
func (s *Server) canAccessIssue(ctx context.Context, p auth.Principal, iss protocol.Issue) bool {
	return s.canAccessIssueWith(ctx, p, iss, nil)
}

// canAccessIssueWith is canAccessIssue reading owning threads from loaded (batch-loaded by the
// caller) when present, so a list checks N issues with one thread query instead of N.
func (s *Server) canAccessIssueWith(ctx context.Context, p auth.Principal, iss protocol.Issue, loaded map[string]protocol.Thread) bool {
	if !validIssueScope(iss) || !s.inCallerWorkspace(p, iss.WorkspaceID) || !s.maySeeOnly(p, iss.ProjectOnlyUserID) {
		return false
	}
	if s.db == nil {
		return true
	}
	thread := func(id string) (protocol.Thread, error) { return s.issueThread(ctx, loaded, id) }
	if capID := strings.TrimSpace(iss.CaptainID); capID != "" {
		capTh, err := thread(capID)
		if err != nil {
			return false
		}
		if s.canAccessThread(p, capTh) {
			return true
		}
		// An old turn token can outlive the private captain's owner.
		// Assignment must not reopen the room after that owner disappears.
		if capTh.Visibility == "private" && capTh.CreatedByUserID == "" {
			return false
		}
		return p.Kind == auth.PrincipalTurn && p.ThreadID != "" && strings.TrimSpace(iss.AssignedThreadID) == p.ThreadID
	}
	if aid := strings.TrimSpace(iss.AssignedThreadID); aid != "" {
		ath, err := thread(aid)
		if err != nil {
			return false
		}
		return s.canAccessThread(p, ath)
	}
	return true
}

func (s *Server) issueThread(ctx context.Context, loaded map[string]protocol.Thread, id string) (protocol.Thread, error) {
	if th, ok := loaded[id]; ok {
		return th, nil
	}
	return s.db.GetThread(ctx, id)
}

// canHumanEditIssue reports whether a human principal p may mutate/delete/comment/answer iss:
//   - 404 (notFound=true) whenever !canAccessIssue;
//   - captain-owned issue: caller must have canWriteThread on the captain (or on the assigned thread);
//   - captain-less assigned issue: caller must have canWriteThread on the assigned thread;
//   - captain-less, unassigned workspace issue: any workspace member with threads write scope.
func (s *Server) canHumanEditIssue(ctx context.Context, p auth.Principal, iss protocol.Issue) (allowed bool, notFound bool) {
	return s.canHumanEditIssueWith(ctx, p, iss, nil)
}

// canHumanEditIssueWith is canHumanEditIssue reading owning threads from loaded when present.
func (s *Server) canHumanEditIssueWith(ctx context.Context, p auth.Principal, iss protocol.Issue, loaded map[string]protocol.Thread) (allowed bool, notFound bool) {
	if !s.canAccessIssueWith(ctx, p, iss, loaded) {
		return false, true
	}
	if s.db == nil || p.Kind == auth.PrincipalLocalOwner {
		return true, false
	}
	if capID := strings.TrimSpace(iss.CaptainID); capID != "" {
		capTh, err := s.issueThread(ctx, loaded, capID)
		if err != nil {
			return false, errors.Is(err, db.ErrNotFound)
		}
		if !s.canAccessThread(p, capTh) {
			return false, true
		}
		if s.canWriteThread(ctx, p, capTh) {
			return true, false
		}
		if aid := strings.TrimSpace(iss.AssignedThreadID); aid != "" {
			if ath, aErr := s.issueThread(ctx, loaded, aid); aErr == nil && s.canWriteThread(ctx, p, ath) {
				return true, false
			}
		}
		return false, false
	}
	if aid := strings.TrimSpace(iss.AssignedThreadID); aid != "" {
		ath, err := s.issueThread(ctx, loaded, aid)
		if err != nil {
			return false, errors.Is(err, db.ErrNotFound)
		}
		if !s.canAccessThread(p, ath) {
			return false, true
		}
		return s.canWriteThread(ctx, p, ath), false
	}
	return true, false
}

// canWriteIssue reports whether r's caller (human, turn token, or acting-thread agent) may mutate,
// delete, link, unlink, comment, or ask on iss (TON-261).
//   - Returns (false, true) -> 404 when the caller cannot see iss.
//   - Agents (turn tokens and acting-thread CLIs) are scoped to their own captain's issues, issues
//     assigned to themselves (or their crew), and unassigned captain-less workspace issues.
//   - Humans require canHumanEditIssue (canWriteThread on the owning captain or assigned thread).
func (s *Server) canWriteIssue(r *http.Request, iss protocol.Issue) (allowed bool, notFound bool) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	if !s.canAccessIssue(ctx, p, iss) {
		return false, true
	}
	if s.db == nil {
		return true, false
	}
	if acting, isAgent := s.actingThread(r); isAgent {
		selfCap := captainOf(acting)
		if capID := strings.TrimSpace(iss.CaptainID); capID != "" {
			if (selfCap != "" && capID == selfCap) || strings.TrimSpace(iss.AssignedThreadID) == acting.ID {
				return true, false
			}
			return false, false
		}
		if aid := strings.TrimSpace(iss.AssignedThreadID); aid != "" {
			if aid == acting.ID {
				return true, false
			}
			ath, err := s.db.GetThread(ctx, aid)
			if err != nil {
				return false, errors.Is(err, db.ErrNotFound)
			}
			return s.canWriteThread(ctx, writerPrincipal(r), ath), false
		}
		return true, false
	}
	if p.Kind == auth.PrincipalTurn {
		return false, false
	}
	return s.canHumanEditIssue(ctx, p, iss)
}

func (s *Server) loadAccessibleIssue(w http.ResponseWriter, r *http.Request, wsID, ref string) (protocol.Issue, bool) {
	ctx := r.Context()
	iss, err := s.db.GetIssue(ctx, wsID, ref)
	if err != nil {
		handleDBError(w, err, "issue not found")
		return protocol.Issue{}, false
	}
	if !s.canAccessIssue(ctx, auth.FromContext(ctx), iss) {
		writeError(w, http.StatusNotFound, "not_found", "issue not found")
		return protocol.Issue{}, false
	}
	return iss, true
}

func (s *Server) loadWritableIssue(w http.ResponseWriter, r *http.Request, wsID, ref string) (protocol.Issue, bool) {
	iss, ok := s.loadAccessibleIssue(w, r, wsID, ref)
	if !ok {
		return protocol.Issue{}, false
	}
	allowed, notFound := s.canWriteIssue(r, iss)
	if notFound {
		writeError(w, http.StatusNotFound, "not_found", "issue not found")
		return protocol.Issue{}, false
	}
	if !allowed {
		s.auditDenied(r, auth.FromContext(r.Context()), "unauthorized issue write "+iss.ID)
		writeError(w, http.StatusForbidden, "forbidden", "you can view this issue but not change it; ask its captain's owner for edit access")
		return protocol.Issue{}, false
	}
	return iss, true
}

// resolveWritableCaptainRef resolves ref to a captain ID the caller may attach issues to:
//   - 404 when unknown, not a captain, or !canAccessThread (no existence oracle);
//   - 403 when an agent targets another captain or a human lacks canWriteThread on the captain.
func (s *Server) resolveWritableCaptainRef(w http.ResponseWriter, r *http.Request, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", true
	}
	ctx := r.Context()
	p := auth.FromContext(ctx)
	th, err := s.db.GetThreadByIDOrCode(ctx, s.callerWorkspaceID(r), ref)
	if err != nil || !th.IsCaptain || !s.canAccessThread(p, th) {
		writeError(w, http.StatusNotFound, "not_found", "captain not found")
		return "", false
	}
	if acting, isAgent := s.actingThread(r); isAgent {
		if captainOf(acting) != th.ID {
			s.auditDenied(r, p, "agent tried to attach issue to another captain "+th.ID)
			writeError(w, http.StatusForbidden, "forbidden", "agents may only attach issues to their own captain")
			return "", false
		}
		return th.ID, true
	}
	if p.Kind == auth.PrincipalTurn {
		s.auditDenied(r, p, "turn token without a thread")
		writeError(w, http.StatusForbidden, "forbidden", "turn token without a thread")
		return "", false
	}
	if !s.canWriteThread(ctx, p, th) {
		s.auditDenied(r, p, "read-only captain "+th.ID)
		writeReadOnly(w)
		return "", false
	}
	return th.ID, true
}

// resolveWritableIssueThread resolves assignedThreadId or link.ThreadID for an issue mutation
// (TON-261): 404 if missing or !canAccessThread (hiding private threads), 403 if !canWriteThread.
func (s *Server) resolveWritableIssueThread(w http.ResponseWriter, r *http.Request, wsID, ref string) (string, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", true
	}
	ctx := r.Context()
	p := auth.FromContext(ctx)
	th, err := s.db.GetThreadByIDOrCode(ctx, wsID, ref)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "not_found", "thread not found")
			return "", false
		}
		handleDBError(w, err, "thread not found")
		return "", false
	}
	if !s.canAccessThread(p, th) {
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
		return "", false
	}
	if s.readsOnly(ctx, th) {
		s.auditDenied(r, p, "a captain's agent gives a person's thread an issue "+th.ID)
		writePersonThread(w)
		return "", false
	}
	if !s.canWriteThread(ctx, writerPrincipal(r), th) {
		s.auditDenied(r, p, "read-only issue thread "+th.ID)
		writeReadOnly(w)
		return "", false
	}
	return th.ID, true
}

func (s *Server) withIssueViewer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var viewer db.IssueFilter
		s.issueListVisibilityFilter(r, &viewer)
		next.ServeHTTP(w, r.WithContext(db.WithIssueViewer(r.Context(), viewer.ViewerUserID, viewer.ViewerThreadID)))
	})
}

func (s *Server) issueListVisibilityFilter(r *http.Request, f *db.IssueFilter) {
	p := auth.FromContext(r.Context())
	f.EnforceVisibility = true
	f.ViewerUserID = s.principalUserID(p)
	if p.Kind == auth.PrincipalTurn {
		f.ViewerThreadID = strings.TrimSpace(p.ThreadID)
	}
}

// issueThreads loads every owning captain and assigned thread of items in one query (TON-338): a
// GetThread per row made a 5,000-row read cost 5,000 thread lookups. Missing ids fall back to a
// single lookup, which fails closed exactly like before.
func (s *Server) issueThreads(ctx context.Context, items []protocol.Issue) map[string]protocol.Thread {
	seen := make(map[string]bool)
	var ids []string
	for _, iss := range items {
		for _, id := range []string{strings.TrimSpace(iss.CaptainID), strings.TrimSpace(iss.AssignedThreadID)} {
			if id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	loaded := make(map[string]protocol.Thread, len(ids))
	if threads, err := s.db.ListThreadsByIDs(ctx, ids); err == nil {
		for _, th := range threads {
			loaded[th.ID] = th
		}
	}
	return loaded
}

func (s *Server) filterAccessibleIssues(ctx context.Context, p auth.Principal, items []protocol.Issue) []protocol.Issue {
	if len(items) == 0 || s.db == nil {
		if items == nil {
			return []protocol.Issue{}
		}
		return items
	}
	loaded := s.issueThreads(ctx, items)
	out := make([]protocol.Issue, 0, len(items))
	for _, iss := range items {
		if s.canAccessIssueWith(ctx, p, iss, loaded) {
			out = append(out, iss)
		}
	}
	s.redactInaccessibleIssueLinks(ctx, p, out)
	return out
}

func (s *Server) redactInaccessibleIssue(ctx context.Context, p auth.Principal, iss *protocol.Issue) {
	if iss == nil {
		return
	}
	batch := []protocol.Issue{*iss}
	s.redactInaccessibleIssueLinks(ctx, p, batch)
	*iss = batch[0]
}

func (s *Server) redactInaccessibleIssueLinks(ctx context.Context, p auth.Principal, issues []protocol.Issue) {
	if len(issues) == 0 || s.db == nil {
		return
	}
	seen := make(map[string]bool)
	var ids []string
	for _, iss := range issues {
		for _, lk := range iss.Links {
			if lk.Kind == protocol.IssueLinkThread {
				if id := strings.TrimSpace(lk.ThreadID); id != "" && !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
		}
	}
	if len(ids) == 0 {
		return
	}
	loaded, err := s.db.ListThreadsByIDs(ctx, ids)
	byID := make(map[string]protocol.Thread, len(loaded))
	if err == nil {
		for _, th := range loaded {
			byID[th.ID] = th
		}
	}
	for i := range issues {
		if len(issues[i].Links) == 0 {
			continue
		}
		kept := make([]protocol.IssueLink, 0, len(issues[i].Links))
		for _, lk := range issues[i].Links {
			if lk.Kind == protocol.IssueLinkThread && strings.TrimSpace(lk.ThreadID) != "" {
				th, ok := byID[lk.ThreadID]
				if !ok || !s.canAccessThread(p, th) {
					continue
				}
			}
			kept = append(kept, lk)
		}
		issues[i].Links = kept
	}
}

func (s *Server) filterBroadcastIssueLinks(ctx context.Context, links []protocol.IssueLink, captainID string) []protocol.IssueLink {
	seen := make(map[string]bool)
	var ids []string
	for _, lk := range links {
		if lk.Kind == protocol.IssueLinkThread {
			if id := strings.TrimSpace(lk.ThreadID); id != "" && !seen[id] {
				seen[id] = true
				ids = append(ids, id)
			}
		}
	}
	if len(ids) == 0 {
		return links
	}
	loaded, err := s.db.ListThreadsByIDs(ctx, ids)
	byID := make(map[string]protocol.Thread, len(loaded))
	if err == nil {
		for _, th := range loaded {
			byID[th.ID] = th
		}
	}
	kept := make([]protocol.IssueLink, 0, len(links))
	for _, lk := range links {
		if lk.Kind == protocol.IssueLinkThread && strings.TrimSpace(lk.ThreadID) != "" {
			th, ok := byID[lk.ThreadID]
			if !ok || (th.Visibility == "private" && th.ID != captainID) {
				continue
			}
		}
		kept = append(kept, lk)
	}
	return kept
}

// listOpenIssuesForBot feeds the captain preamble's "## Open issues" section, scoped so one
// captain never pulls issues belonging to another user's private captain even on a shared project.
func (s *Server) listOpenIssuesForBot(ctx context.Context, workspaceID, projectID, captainID string) ([]protocol.Issue, error) {
	if s.db == nil {
		return nil, nil
	}
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	const maxBotOpenIssues = 25
	seen := make(map[string]bool)
	out := make([]protocol.Issue, 0, maxBotOpenIssues)
	appendUnique := func(items []protocol.Issue) {
		for _, iss := range items {
			if seen[iss.ID] || len(out) >= maxBotOpenIssues || (iss.WorkstreamID != "" && iss.WorkstreamID != captainID) {
				continue
			}
			seen[iss.ID] = true
			out = append(out, iss)
		}
	}
	filter := db.IssueFilter{WorkspaceID: workspaceID, Status: "open", Limit: maxBotOpenIssues, EnforceVisibility: true}
	if cid := strings.TrimSpace(captainID); cid != "" {
		capTh, err := s.db.GetThread(ctx, cid)
		if err != nil {
			return nil, err
		}
		if capTh.WorkspaceID != workspaceID || protocol.IsOwnerlessPrivateWorkstream(capTh) {
			return nil, nil
		}
		filter.ViewerUserID = strings.TrimSpace(capTh.CreatedByUserID)
		filter.ViewerThreadID = cid
		ctx = db.WithIssueViewer(ctx, filter.ViewerUserID, cid)
		filter.CaptainID = cid
		if items, err := s.db.ListIssues(ctx, filter); err == nil {
			appendUnique(items)
		}
		// A team conversation must not receive the creator's personal project backlog.
		if protocol.IsWorkstream(capTh) {
			return out, nil
		}
		filter.CaptainID = ""
	}
	if pid := strings.TrimSpace(projectID); pid != "" && len(out) < maxBotOpenIssues {
		filter.ProjectID = pid
		if items, err := s.db.ListIssues(ctx, filter); err == nil {
			appendUnique(items)
		}
	}
	return out, nil
}

// filterAccessibleIssueEvents drops timeline entries whose referenced thread or sub-issue is
// private and inaccessible to p so private titles cannot leak through issue activity feeds.
func (s *Server) filterAccessibleIssueEvents(ctx context.Context, p auth.Principal, wsID string, events []protocol.IssueEvent) []protocol.IssueEvent {
	if len(events) == 0 || s.db == nil {
		if events == nil {
			return []protocol.IssueEvent{}
		}
		return events
	}
	var threadIDs []string
	seenTh := make(map[string]bool)
	addTh := func(id string) {
		id = strings.TrimSpace(id)
		if id != "" && !seenTh[id] {
			seenTh[id] = true
			threadIDs = append(threadIDs, id)
		}
	}
	for _, ev := range events {
		if tid, _ := ev.Data["threadId"].(string); tid != "" {
			addTh(tid)
		}
		if ev.Kind == protocol.IssueEventAssigneeChanged {
			addTh(ev.From)
			addTh(ev.To)
		}
	}
	thByID := make(map[string]protocol.Thread, len(threadIDs))
	if len(threadIDs) > 0 {
		loaded, err := s.db.ListThreadsByIDs(ctx, threadIDs)
		if err != nil {
			return []protocol.IssueEvent{}
		}
		for _, th := range loaded {
			thByID[th.ID] = th
		}
	}
	thOK := func(id string) bool {
		id = strings.TrimSpace(id)
		if id == "" {
			return true
		}
		th, ok := thByID[id]
		if !ok {
			return false
		}
		return s.canAccessThread(p, th)
	}
	subOKCache := make(map[string]bool)
	subOK := func(id string) bool {
		id = strings.TrimSpace(id)
		if id == "" {
			return true
		}
		if ok, cached := subOKCache[id]; cached {
			return ok
		}
		sub, err := s.db.GetIssue(ctx, wsID, id)
		if err != nil {
			subOKCache[id] = false
			return false
		}
		ok := s.canAccessIssue(ctx, p, sub)
		subOKCache[id] = ok
		return ok
	}
	out := make([]protocol.IssueEvent, 0, len(events))
	for _, ev := range events {
		if tid, _ := ev.Data["threadId"].(string); tid != "" && !thOK(tid) {
			continue
		}
		if ev.Kind == protocol.IssueEventAssigneeChanged && (!thOK(ev.From) || !thOK(ev.To)) {
			continue
		}
		sid, _ := ev.Data["subIssueId"].(string)
		pid, _ := ev.Data["parentIssueId"].(string)
		prev, _ := ev.Data["fromParentIssueId"].(string)
		if !subOK(sid) || !subOK(pid) || !subOK(prev) {
			continue
		}
		out = append(out, ev)
	}
	return out
}
