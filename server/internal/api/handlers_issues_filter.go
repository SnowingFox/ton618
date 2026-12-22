package api

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// issueListFilter parses the GET /api/issues (and /issues/counts) query into a filter. empty is
// true when a referenced captain, parent, thread or assignee is unavailable to the caller: the
// answer is "no issues" (still sent in the caller's response shape). ok is false after an error
// response was written.
func (s *Server) issueListFilter(w http.ResponseWriter, r *http.Request) (filter db.IssueFilter, empty bool, ok bool) {
	wsID := s.callerWorkspaceID(r)
	q := r.URL.Query()

	statusRaw := strings.TrimSpace(q.Get("status"))
	if statusRaw != "" && !strings.EqualFold(statusRaw, "open") {
		norm := protocol.NormalizeIssueStatus(statusRaw)
		if !protocol.IsValidIssueStatus(norm) {
			writeError(w, http.StatusBadRequest, "validation_error", fmt.Sprintf("invalid issue status %q", statusRaw))
			return filter, false, false
		}
		statusRaw = string(norm)
	}

	filter = db.IssueFilter{
		OwnedWorkstreams: q.Get("ownedWorkstreams") == "true",
		WorkspaceID:      wsID,
		ProjectID:        strings.TrimSpace(q.Get("projectId")),
		CaptainID:        strings.TrimSpace(q.Get("captainId")),
		Status:           statusRaw,
		OpenRequests:     q.Get("answerable") == "true",
		RootOnly:         strings.EqualFold(q.Get("rootOnly"), "true") || q.Get("rootOnly") == "1",
		Query:            strings.TrimSpace(q.Get("q")),
	}
	if filter.CaptainID != "" {
		id, ok := s.resolveCaptainRef(r, filter.CaptainID)
		if !ok {
			return filter, true, true
		}
		filter.CaptainID = id
	}

	p := auth.FromContext(r.Context())
	if parentRef := strings.TrimSpace(q.Get("parentIssueId")); parentRef != "" {
		parent, err := s.db.GetIssue(r.Context(), wsID, parentRef)
		if err != nil || !s.canAccessIssue(r.Context(), p, parent) {
			return filter, true, true
		}
		filter.ParentIssueID = parent.ID
	}
	if threadRef := strings.TrimSpace(q.Get("threadId")); threadRef != "" {
		if th, err := s.db.GetThreadByIDOrCode(r.Context(), wsID, threadRef); err == nil {
			if !s.canAccessThread(p, th) {
				return filter, true, true
			}
			filter.LinkedThreadID = th.ID
		} else {
			filter.LinkedThreadID = threadRef
		}
	}
	// assignee=<thread id or code>: issues assigned to that thread. For a bot this also
	// matches the issues it owns (captainId) that nobody is assigned to yet.
	if assigneeRef := strings.TrimSpace(q.Get("assignee")); assigneeRef != "" {
		if th, err := s.db.GetThreadByIDOrCode(r.Context(), wsID, assigneeRef); err == nil {
			if !s.canAccessThread(p, th) {
				return filter, true, true
			}
			if th.IsCaptain {
				filter.AssigneeBotID = th.ID
			} else {
				filter.AssignedThreadID = th.ID
			}
		} else {
			filter.AssignedThreadID = assigneeRef
		}
	}
	// mentions=<thread id or code>: issues whose description or a comment contains
	// @<thread title> or @<thread code>. An unknown value is matched as @<value>.
	if mentionRef := strings.TrimSpace(q.Get("mentions")); mentionRef != "" {
		if th, err := s.db.GetThreadByIDOrCode(r.Context(), wsID, mentionRef); err == nil && s.canAccessThread(p, th) {
			filter.MentionTokens = []string{th.Title, th.Code}
		} else {
			filter.MentionTokens = []string{strings.TrimPrefix(mentionRef, "@")}
		}
	}
	if rawLim := strings.TrimSpace(q.Get("limit")); rawLim != "" {
		if n, err := strconv.Atoi(rawLim); err == nil {
			filter.Limit = n
		}
	}
	if rawOff := strings.TrimSpace(q.Get("offset")); rawOff != "" {
		if n, err := strconv.Atoi(rawOff); err == nil {
			filter.Offset = n
		}
	}
	if err := s.issueListPanelFilter(r, &filter); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "invalid cursor: ask for the first page again")
		return filter, false, false
	}
	s.issueListVisibilityFilter(r, &filter)
	filter.EditableByViewer = filter.OpenRequests && p.Kind != auth.PrincipalLocalOwner
	return filter, false, true
}
