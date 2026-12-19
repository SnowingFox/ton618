package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// nullableStringField distinguishes an omitted JSON field from an explicit null or string value.
type nullableStringField struct {
	Set   bool
	Value string
}

func (f *nullableStringField) UnmarshalJSON(data []byte) error {
	f.Set = true
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "null" {
		f.Value = ""
		return nil
	}
	var s string
	if err := json.Unmarshal(data, &s); err != nil {
		return err
	}
	f.Value = strings.TrimSpace(s)
	return nil
}

// ActingThreadHeader is sent by the `galaxia` CLI inside an agent turn ($GALAXIA_THREAD_ID), so issue
// changes made by an agent are attributed to its bot or crew thread instead of the person whose
// credentials the CLI uses. See mayActAsThread for whom it is honoured.
const ActingThreadHeader = "X-Galaxia-Acting-Thread"

// LegacyActingThreadHeader is the pre-rename (TON-187) name: still accepted on read.
const LegacyActingThreadHeader = "X-Ton618-Acting-Thread"

// actingThreadFrom returns the acting-thread header a request carries: the current name, else
// the pre-rename one (older CLI/desktop builds).
func actingThreadFrom(r *http.Request) string {
	if v := strings.TrimSpace(r.Header.Get(ActingThreadHeader)); v != "" {
		return v
	}
	return strings.TrimSpace(r.Header.Get(LegacyActingThreadHeader))
}

// clearSessionCookies clears both the current and the pre-rename (TON-187) session cookies, so
// signing out also ends a browser tab that still holds the old cookie.
func clearSessionCookies(w http.ResponseWriter) {
	for _, name := range []string{auth.SessionCookie, auth.LegacySessionCookie} {
		http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	}
}

// issueActor identifies who is changing an issue, from the authenticated caller only: a turn token
// acts as its own thread; the local owner or a signed-in user acts as the thread named by
// ActingThreadHeader when mayActAsThread allows it; everyone else acts as the calling user.
// Threads act as kind bot (bot thread) or thread, named by title, falling back to code; users are
// named by their display name when known.
func (s *Server) issueActor(r *http.Request) db.IssueActor {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	threadID := ""
	switch p.Kind {
	case auth.PrincipalTurn:
		threadID = strings.TrimSpace(p.ThreadID)
	case auth.PrincipalLocalOwner, auth.PrincipalUser:
		threadID = actingThreadFrom(r)
	}
	var th protocol.Thread
	found := false
	if threadID != "" && s.db != nil {
		if got, err := s.db.GetThread(ctx, threadID); err == nil {
			th, found = got, true
		}
	}
	if threadID != "" && p.Kind != auth.PrincipalTurn && !(found && s.mayActAsThread(ctx, p, th)) {
		threadID = "" // unknown or someone else's thread: the caller acts as themselves
	}
	if threadID != "" {
		actor := db.IssueActor{Kind: protocol.IssueActorThread, ID: threadID}
		if found {
			if th.IsCaptain {
				actor.Kind = protocol.IssueActorBot
			}
			actor.Name = strings.TrimSpace(th.Title)
			if actor.Name == "" {
				actor.Name = strings.TrimSpace(th.Code)
			}
		}
		return actor
	}
	actor := db.IssueActor{Kind: protocol.IssueActorUser, ID: s.callerUserID(r)}
	if actor.ID != "" && s.db != nil {
		if u, err := s.db.GetUser(ctx, actor.ID); err == nil {
			actor.Name = strings.TrimSpace(u.Name)
		}
	}
	return actor
}

// mayActAsThread reports whether a local-owner or signed-in caller may have its issue changes
// attributed to th (ActingThreadHeader). The local owner may act as any thread. A signed-in user
// (session or API key) may act only as a thread of their workspace that they created, or that
// belongs to a bot they created: agents on a paired device run the `galaxia` CLI with their owner's
// sign-in. Acting as a thread only narrows a request: thread and bot comments wake no agent and
// never answer a needs_you issue.
func (s *Server) mayActAsThread(ctx context.Context, p auth.Principal, th protocol.Thread) bool {
	switch p.Kind {
	case auth.PrincipalLocalOwner:
		return true
	case auth.PrincipalUser:
		uid := strings.TrimSpace(p.UserID)
		if uid == "" || !s.canAccessThread(p, th) {
			return false
		}
		if strings.TrimSpace(th.CreatedByUserID) == uid {
			return true
		}
		if capID := strings.TrimSpace(th.CaptainID); capID != "" && s.db != nil {
			if bot, err := s.db.GetThread(ctx, capID); err == nil && bot.WorkspaceID == th.WorkspaceID {
				return strings.TrimSpace(bot.CreatedByUserID) == uid
			}
		}
	}
	return false
}

// issueActorContext returns r's context carrying issueActor(r) for the issue events the
// repository writes.
func (s *Server) issueActorContext(r *http.Request) context.Context {
	return db.WithIssueActor(r.Context(), s.issueActor(r))
}

// parseDueAtInput validates a dueAt request value (RFC3339 or YYYY-MM-DD; "" clears it) and
// returns the canonical RFC3339 UTC form.
func parseDueAtInput(raw string) (string, error) {
	t, err := db.ParseIssueDueAt(raw)
	if err != nil || t == nil {
		return "", err
	}
	return t.UTC().Format(time.RFC3339), nil
}

func (s *Server) broadcastIssueEvent(evType, issueID string, iss *protocol.Issue, workspaceID ...string) {
	if s.realtimeHub == nil {
		return
	}
	var cp *protocol.Issue
	if iss != nil {
		v := *iss
		cp = &v
	}
	ws := ""
	if iss != nil {
		ws = iss.WorkspaceID
	}
	if ws == "" && len(workspaceID) > 0 {
		ws = workspaceID[0]
	}
	if ws == "" {
		// Without a workspace the hub would send the event to the default workspace's sockets.
		return
	}
	s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
		WorkspaceID: ws,
		Type:        evType,
		IssueID:     issueID,
		Issue:       cp,
	})
}

func (s *Server) handleListIssues(w http.ResponseWriter, r *http.Request) {
	wsID := s.callerWorkspaceID(r)
	q := r.URL.Query()

	statusRaw := strings.TrimSpace(q.Get("status"))
	if statusRaw != "" && !strings.EqualFold(statusRaw, "open") {
		norm := protocol.NormalizeIssueStatus(statusRaw)
		if !protocol.IsValidIssueStatus(norm) {
			writeError(w, http.StatusBadRequest, "validation_error", fmt.Sprintf("invalid issue status %q", statusRaw))
			return
		}
		statusRaw = string(norm)
	}

	filter := db.IssueFilter{
		WorkspaceID: wsID,
		ProjectID:   strings.TrimSpace(q.Get("projectId")),
		CaptainID:   strings.TrimSpace(q.Get("captainId")),
		Status:      statusRaw,
		RootOnly:    strings.EqualFold(q.Get("rootOnly"), "true") || q.Get("rootOnly") == "1",
		Query:       strings.TrimSpace(q.Get("q")),
	}
	if threadCodeRe.MatchString(filter.CaptainID) {
		id, ok := s.resolveCaptainRef(r, filter.CaptainID)
		if !ok {
			writeJSON(w, http.StatusOK, []protocol.Issue{})
			return
		}
		filter.CaptainID = id
	}

	if parentRef := strings.TrimSpace(q.Get("parentIssueId")); parentRef != "" {
		if parent, err := s.db.GetIssue(r.Context(), wsID, parentRef); err == nil {
			filter.ParentIssueID = parent.ID
		} else {
			filter.ParentIssueID = parentRef
		}
	}
	p := auth.FromContext(r.Context())
	if threadRef := strings.TrimSpace(q.Get("threadId")); threadRef != "" {
		if th, err := s.db.GetThreadByIDOrCode(r.Context(), wsID, threadRef); err == nil {
			if !s.canAccessThread(p, th) {
				writeJSON(w, http.StatusOK, []protocol.Issue{})
				return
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
				writeJSON(w, http.StatusOK, []protocol.Issue{})
				return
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

	items, err := s.db.ListIssues(r.Context(), filter)
	if err != nil {
		handleDBError(w, err, "list issues failed")
		return
	}
	writeJSON(w, http.StatusOK, items)
}

func (s *Server) handleCreateIssue(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProjectID         string   `json:"projectId"`
		CaptainID         string   `json:"captainId"`
		Title             string   `json:"title"`
		Description       string   `json:"description"`
		Status            string   `json:"status"`
		Priority          string   `json:"priority"`
		ParentIssueID     string   `json:"parentIssueId"`
		AssignedThreadID  string   `json:"assignedThreadId"`
		Labels            []string `json:"labels"`
		GitHubIssueURL    string   `json:"githubIssueUrl"`
		GitHubIssueNumber int      `json:"githubIssueNumber"`
		DueAt             string   `json:"dueAt"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	title := strings.TrimSpace(in.Title)
	if title == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "title is required")
		return
	}
	status := protocol.NormalizeIssueStatus(in.Status)
	if !protocol.IsValidIssueStatus(status) {
		writeError(w, http.StatusBadRequest, "validation_error", fmt.Sprintf("invalid issue status %q", in.Status))
		return
	}
	priority := protocol.NormalizeIssuePriority(in.Priority)
	if !protocol.IsValidIssuePriority(priority) {
		writeError(w, http.StatusBadRequest, "validation_error", fmt.Sprintf("invalid issue priority %q", in.Priority))
		return
	}
	dueAt, err := parseDueAtInput(in.DueAt)
	if err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		return
	}

	ctx := s.issueActorContext(r)
	wsID := s.callerWorkspaceID(r)
	projectID := strings.TrimSpace(in.ProjectID)
	if !s.projectAccessibleBy(r, projectID) {
		writeError(w, http.StatusNotFound, "not_found", "project not found")
		return
	}
	captainID, ok := s.resolveCaptainRef(r, in.CaptainID)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "captain not found")
		return
	}
	parentIssueID := strings.TrimSpace(in.ParentIssueID)
	assignedThreadID := strings.TrimSpace(in.AssignedThreadID)

	if parentIssueID != "" {
		parent, err := s.db.GetIssue(ctx, wsID, parentIssueID)
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				writeError(w, http.StatusBadRequest, "validation_error", "parent issue not found")
				return
			}
			handleDBError(w, err, "parent issue not found")
			return
		}
		parentIssueID = parent.ID
		if projectID == "" && parent.ProjectID != "" {
			projectID = parent.ProjectID
		}
	}
	if assignedThreadID != "" {
		th, err := s.db.GetThreadByIDOrCode(ctx, wsID, assignedThreadID)
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				writeError(w, http.StatusBadRequest, "validation_error", "assigned thread not found")
				return
			}
			handleDBError(w, err, "assigned thread not found")
			return
		}
		assignedThreadID = th.ID
	}

	created, err := s.db.CreateIssue(ctx, protocol.Issue{
		WorkspaceID:       wsID,
		ProjectID:         projectID,
		CaptainID:         captainID,
		Title:             title,
		Description:       in.Description,
		Status:            status,
		Priority:          priority,
		ParentIssueID:     parentIssueID,
		AssignedThreadID:  assignedThreadID,
		Labels:            in.Labels,
		GitHubIssueURL:    strings.TrimSpace(in.GitHubIssueURL),
		GitHubIssueNumber: in.GitHubIssueNumber,
		DueAt:             dueAt,
	})
	if err != nil {
		handleDBError(w, err, "create issue failed")
		return
	}

	s.broadcastIssueEvent("issue.created", created.ID, &created)
	writeJSON(w, http.StatusCreated, created)
}

func (s *Server) handleGetIssue(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	wsID := s.callerWorkspaceID(r)
	detail, err := s.db.GetIssueDetail(r.Context(), wsID, id)
	if err != nil {
		handleDBError(w, err, "issue not found")
		return
	}
	writeJSON(w, http.StatusOK, detail)
}

// handleListIssueEvents returns an issue's activity timeline, oldest first (newest `limit`
// events, default 200). filter: all (default) | comments (kind commented) | agents (actor
// kind thread, bot or system).
func (s *Server) handleListIssueEvents(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	filter, ok := db.NormalizeIssueEventFilter(r.URL.Query().Get("filter"))
	if !ok {
		writeError(w, http.StatusBadRequest, "validation_error", "filter must be 'all', 'comments' or 'agents'")
		return
	}
	limit := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil {
			limit = n
		}
	}
	iss, err := s.db.GetIssue(r.Context(), s.callerWorkspaceID(r), id)
	if err != nil {
		handleDBError(w, err, "issue not found")
		return
	}
	events, err := s.db.ListIssueEvents(r.Context(), iss.ID, filter, limit)
	if err != nil {
		handleDBError(w, err, "list issue events failed")
		return
	}
	writeJSON(w, http.StatusOK, events)
}

func (s *Server) handleUpdateIssue(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	ctx := s.issueActorContext(r)
	wsID := s.callerWorkspaceID(r)

	existing, err := s.db.GetIssue(ctx, wsID, id)
	if err != nil {
		handleDBError(w, err, "issue not found")
		return
	}

	var in struct {
		Title            *string             `json:"title"`
		Description      *string             `json:"description"`
		Status           *string             `json:"status"`
		Priority         *string             `json:"priority"`
		ParentIssueID    nullableStringField `json:"parentIssueId"`
		AssignedThreadID nullableStringField `json:"assignedThreadId"`
		CaptainID        nullableStringField `json:"captainId"`
		Labels           *[]string           `json:"labels"`
		DueAt            nullableStringField `json:"dueAt"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	// Only the fields in the request are written, onto the locked current row, so concurrent
	// PATCHes of different fields both survive.
	var patch db.IssuePatch
	if in.Title != nil {
		trimmed := strings.TrimSpace(*in.Title)
		if trimmed == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "title cannot be empty")
			return
		}
		patch.Title = &trimmed
	}
	if in.Description != nil {
		patch.Description = in.Description
	}
	if in.Status != nil {
		norm := protocol.NormalizeIssueStatus(*in.Status)
		if !protocol.IsValidIssueStatus(norm) {
			writeError(w, http.StatusBadRequest, "validation_error", fmt.Sprintf("invalid issue status %q", *in.Status))
			return
		}
		patch.Status = &norm
	}
	if in.Priority != nil {
		norm := protocol.NormalizeIssuePriority(*in.Priority)
		if !protocol.IsValidIssuePriority(norm) {
			writeError(w, http.StatusBadRequest, "validation_error", fmt.Sprintf("invalid issue priority %q", *in.Priority))
			return
		}
		patch.Priority = &norm
	}
	if in.ParentIssueID.Set {
		parentID := ""
		if in.ParentIssueID.Value != "" {
			parent, pErr := s.db.GetIssue(ctx, wsID, in.ParentIssueID.Value)
			if pErr != nil {
				if errors.Is(pErr, db.ErrNotFound) {
					writeError(w, http.StatusBadRequest, "validation_error", "parent issue not found")
					return
				}
				handleDBError(w, pErr, "parent issue not found")
				return
			}
			if parent.ID == existing.ID {
				writeError(w, http.StatusBadRequest, "validation_error", "issue cannot be its own parent")
				return
			}
			parentID = parent.ID
		}
		patch.ParentIssueID = &parentID
	}
	if in.AssignedThreadID.Set {
		threadID := ""
		if in.AssignedThreadID.Value != "" {
			th, tErr := s.db.GetThreadByIDOrCode(ctx, wsID, in.AssignedThreadID.Value)
			if tErr != nil {
				if errors.Is(tErr, db.ErrNotFound) {
					writeError(w, http.StatusBadRequest, "validation_error", "assigned thread not found")
					return
				}
				handleDBError(w, tErr, "assigned thread not found")
				return
			}
			threadID = th.ID
		}
		patch.AssignedThreadID = &threadID
	}
	if in.CaptainID.Set {
		captainID, ok := s.resolveCaptainRef(r, in.CaptainID.Value)
		if !ok {
			writeError(w, http.StatusNotFound, "not_found", "captain not found")
			return
		}
		patch.CaptainID = &captainID
	}
	if in.Labels != nil {
		patch.Labels = in.Labels
	}
	if in.DueAt.Set {
		due, dErr := parseDueAtInput(in.DueAt.Value)
		if dErr != nil {
			writeError(w, http.StatusBadRequest, "validation_error", dErr.Error())
			return
		}
		patch.DueAt = &due
	}

	updated, err := s.db.UpdateIssueFields(ctx, wsID, existing.ID, patch)
	if err != nil {
		handleDBError(w, err, "issue not found")
		return
	}

	s.broadcastIssueEvent("issue.updated", updated.ID, &updated)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteIssue(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	ctx := r.Context()
	wsID := s.callerWorkspaceID(r)

	existing, err := s.db.GetIssue(ctx, wsID, id)
	if err != nil {
		handleDBError(w, err, "issue not found")
		return
	}
	if err := s.db.DeleteIssue(ctx, wsID, existing.ID); err != nil {
		handleDBError(w, err, "issue not found")
		return
	}

	s.broadcastIssueEvent("issue.deleted", existing.ID, nil, existing.WorkspaceID)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAddIssueLink(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	ctx := s.issueActorContext(r)
	wsID := s.callerWorkspaceID(r)

	iss, err := s.db.GetIssue(ctx, wsID, id)
	if err != nil {
		handleDBError(w, err, "issue not found")
		return
	}

	var in struct {
		Kind     protocol.IssueLinkKind `json:"kind"`
		ThreadID string                 `json:"threadId"`
		Repo     string                 `json:"repo"`
		PRNumber int                    `json:"prNumber"`
		PRURL    string                 `json:"prUrl"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	kind := protocol.IssueLinkKind(strings.ToLower(strings.TrimSpace(string(in.Kind))))
	link := protocol.IssueLink{
		IssueID: iss.ID,
		Kind:    kind,
	}

	switch kind {
	case protocol.IssueLinkThread:
		threadRef := strings.TrimSpace(in.ThreadID)
		if threadRef == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "threadId is required for thread link")
			return
		}
		th, tErr := s.db.GetThreadByIDOrCode(ctx, wsID, threadRef)
		if tErr != nil {
			handleDBError(w, tErr, "thread not found")
			return
		}
		link.ThreadID = th.ID
	case protocol.IssueLinkPR:
		prURL := strings.TrimSpace(in.PRURL)
		if prURL == "" {
			writeError(w, http.StatusBadRequest, "validation_error", "prUrl is required for pr link")
			return
		}
		repo := strings.TrimSpace(in.Repo)
		prNum := in.PRNumber
		if m := ghPRURLRe.FindStringSubmatch(prURL); len(m) >= 4 {
			if repo == "" {
				repo = m[1] + "/" + m[2]
			}
			if prNum <= 0 {
				if n, nErr := strconv.Atoi(m[3]); nErr == nil {
					prNum = n
				}
			}
		}
		link.Repo = repo
		link.PRNumber = prNum
		link.PRURL = prURL
	default:
		writeError(w, http.StatusBadRequest, "validation_error", "kind must be 'thread' or 'pr'")
		return
	}

	saved, err := s.db.AddIssueLink(ctx, link)
	if err != nil {
		handleDBError(w, err, "add issue link failed")
		return
	}

	if refreshed, rErr := s.db.GetIssue(ctx, wsID, iss.ID); rErr == nil {
		s.broadcastIssueEvent("issue.updated", refreshed.ID, &refreshed)
	}
	writeJSON(w, http.StatusCreated, saved)
}

func (s *Server) handleRemoveIssueLink(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	linkID := strings.TrimSpace(chi.URLParam(r, "linkId"))
	ctx := s.issueActorContext(r)
	wsID := s.callerWorkspaceID(r)

	iss, err := s.db.GetIssue(ctx, wsID, id)
	if err != nil {
		handleDBError(w, err, "issue not found")
		return
	}
	if err := s.db.RemoveIssueLink(ctx, iss.ID, linkID); err != nil {
		handleDBError(w, err, "issue link not found")
		return
	}

	if refreshed, rErr := s.db.GetIssue(ctx, wsID, iss.ID); rErr == nil {
		s.broadcastIssueEvent("issue.updated", refreshed.ID, &refreshed)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAddIssueComment(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	actor := s.issueActor(r)
	ctx := db.WithIssueActor(r.Context(), actor)
	wsID := s.callerWorkspaceID(r)

	iss, err := s.db.GetIssue(ctx, wsID, id)
	if err != nil {
		handleDBError(w, err, "issue not found")
		return
	}

	// authorKind, authorId and authorName in the body are ignored (TON-125): the author is always
	// the authenticated caller (issueActor). Honouring them let a member post as another member and
	// wake that member's agents as them.
	var in struct {
		Body string `json:"body"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	body := strings.TrimSpace(in.Body)
	if body == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "comment body is required")
		return
	}

	comment, err := s.db.AddIssueComment(ctx, protocol.IssueComment{
		IssueID:    iss.ID,
		AuthorKind: string(actor.Kind),
		AuthorID:   actor.ID,
		AuthorName: actor.Name,
		Body:       body,
	})
	if err != nil {
		handleDBError(w, err, "add issue comment failed")
		return
	}

	targetIssue := iss
	if refreshed, rErr := s.db.GetIssue(ctx, wsID, iss.ID); rErr == nil {
		targetIssue = refreshed
		s.broadcastIssueEvent("issue.updated", refreshed.ID, &refreshed)
	}
	writeJSON(w, http.StatusCreated, comment)
	s.maybeWakeOnIssueComment(writerPrincipal(r), wsID, s.callerUserID(r), actor, targetIssue, comment)
}

// maybeWakeOnIssueComment wakes the issue's agents for a person's comment. The woken turn runs as
// senderUserID, the authenticated caller who wrote it (never the thread's owner), so it carries
// only that person's own identity, routes and credentials; and it wakes only threads the caller may
// access. Agent comments, and comments without a known person behind them, wake nobody.
func (s *Server) maybeWakeOnIssueComment(p auth.Principal, wsID, senderUserID string, callerActor db.IssueActor, iss protocol.Issue, comment protocol.IssueComment) {
	if s.coordinator == nil || s.db == nil {
		return
	}
	// Gate on the authenticated caller's kind: a bot or crew thread's comment must never start an
	// auto-wake loop.
	if callerActor.Kind != protocol.IssueActorUser {
		return
	}
	senderUserID = strings.TrimSpace(senderUserID)
	if senderUserID == "" || senderUserID != strings.TrimSpace(comment.AuthorID) {
		return
	}
	go func() {
		wakeCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		candidates := s.issueCommentWakeCandidates(wakeCtx, p, wsID, senderUserID, iss)
		writable := make(map[string]bool, len(candidates))
		for _, th := range candidates {
			// A comment wakes only threads its author may change (TON-116): starting a turn
			// on someone else's read-only thread is a write.
			writable[th.ID] = s.canWriteThread(wakeCtx, p, th)
		}
		targets := turn.ResolveIssueCommentWakeTargets(iss, comment, candidates)
		for _, targetID := range targets {
			if !writable[targetID] {
				continue
			}
			if err := s.coordinator.NotifyIssueComment(wakeCtx, targetID, iss, comment, senderUserID); err != nil {
				log.Printf("issues: wake %s for comment on %s: %v", targetID, iss.Code, err)
			}
		}
	}()
}

// issueCommentWakeCandidates lists the threads a comment on iss may wake (workspace captains and the
// issue's assigned, captain and linked threads), keeping only those p may access: a comment never
// wakes another workspace's thread or someone else's private thread.
func (s *Server) issueCommentWakeCandidates(ctx context.Context, p auth.Principal, wsID, viewerUserID string, iss protocol.Issue) []protocol.Thread {
	if s.db == nil {
		return nil
	}
	isCap := true
	captains, _ := s.db.ListThreads(ctx, db.ThreadFilter{
		WorkspaceID:  wsID,
		ViewerUserID: viewerUserID,
		IsCaptain:    &isCap,
		Limit:        200,
	})
	seen := make(map[string]bool, len(captains)+len(iss.Links)+2)
	out := make([]protocol.Thread, 0, len(captains)+len(iss.Links)+2)
	for _, th := range captains {
		if id := strings.TrimSpace(th.ID); id != "" && !seen[id] {
			seen[id] = true
			out = append(out, th)
		}
	}
	addByID := func(id string) {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		if th, err := s.db.GetThread(ctx, id); err == nil && s.canAccessThread(p, th) {
			out = append(out, th)
		}
	}
	addByID(iss.AssignedThreadID)
	addByID(iss.CaptainID)
	for _, lk := range iss.Links {
		if lk.Kind == protocol.IssueLinkThread {
			addByID(lk.ThreadID)
		}
	}
	return out
}

type rawGHIssue struct {
	Number    int               `json:"number"`
	Title     string            `json:"title"`
	URL       string            `json:"url"`
	State     string            `json:"state"`
	Labels    []json.RawMessage `json:"labels"`
	Body      string            `json:"body"`
	UpdatedAt string            `json:"updatedAt"`
}

func parseGHIssueListJSON(raw []byte) ([]protocol.GitHubIssueSummary, error) {
	var items []rawGHIssue
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, err
	}
	out := make([]protocol.GitHubIssueSummary, 0, len(items))
	for _, it := range items {
		if it.Number <= 0 || strings.TrimSpace(it.URL) == "" {
			continue
		}
		var labels []string
		for _, rawLbl := range it.Labels {
			var s string
			if json.Unmarshal(rawLbl, &s) == nil {
				if trimmed := strings.TrimSpace(s); trimmed != "" {
					labels = append(labels, trimmed)
				}
				continue
			}
			var obj struct {
				Name string `json:"name"`
			}
			if json.Unmarshal(rawLbl, &obj) == nil {
				if trimmed := strings.TrimSpace(obj.Name); trimmed != "" {
					labels = append(labels, trimmed)
				}
			}
		}
		out = append(out, protocol.GitHubIssueSummary{
			Number:    it.Number,
			Title:     strings.TrimSpace(it.Title),
			URL:       strings.TrimSpace(it.URL),
			State:     strings.ToLower(strings.TrimSpace(it.State)),
			Labels:    labels,
			Body:      it.Body,
			UpdatedAt: strings.TrimSpace(it.UpdatedAt),
		})
	}
	return out, nil
}

func normalizeGitHubIssueState(raw string, defaultState string) (string, bool) {
	st := strings.ToLower(strings.TrimSpace(raw))
	if st == "" {
		return defaultState, true
	}
	switch st {
	case "open", "closed", "all":
		return st, true
	default:
		return "", false
	}
}

func (s *Server) fetchProjectGitHubIssues(ctx context.Context, proj protocol.Project, state string) ([]protocol.GitHubIssueSummary, error) {
	// The GitHub App first (no gh, no online device); gh on the target is the fallback.
	if slug := projectRepoSlug(proj); slug != "" {
		issues, err := s.appRepoIssues(ctx, proj.WorkspaceID, slug, state)
		if err == nil {
			return issues, nil
		}
		if !errors.Is(err, errNoAppRepo) {
			return nil, errors.New(githubErrorMessage(err))
		}
		if isCloudProject(proj) {
			return nil, errors.New("Connect GitHub (Settings → Integrations → GitHub) and add " + slug + " to the installation to import its issues.")
		}
	}
	cwd := strings.TrimSpace(proj.Cwd)
	if cwd == "" {
		return []protocol.GitHubIssueSummary{}, nil
	}

	// TON-126: gh on the project's device runs with that device owner's login; never on a
	// teammate's personal device.
	if tgt, tErr := s.db.GetTarget(ctx, proj.TargetID); tErr == nil && !s.canAccessTarget(ctx, auth.FromContext(ctx), tgt) {
		return nil, errTeammateDevice
	}
	_, execTarget, err := s.execTargetFor(ctx, proj.TargetID)
	if err != nil {
		return nil, err
	}

	queryCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()

	fullRepo := ""
	if remRes, rerr := execTarget.ExecOnce(queryCtx, target.ExecRequest{
		Command: "git",
		Args:    []string{"remote", "get-url", "origin"},
		Cwd:     cwd,
		Timeout: 3 * time.Second,
	}); rerr == nil && remRes != nil && remRes.ExitCode == 0 {
		fullRepo, _ = parseGitHubRepoFromURL(remRes.Stdout)
	}

	ghArgs := []string{
		"issue", "list",
		"--state", state,
		"--limit", "40",
		"--json", "number,title,url,state,labels,body,updatedAt",
	}

	var stdout string
	res, execErr := execTarget.ExecOnce(queryCtx, target.ExecRequest{
		Command: "gh",
		Args:    ghArgs,
		Cwd:     cwd,
		Timeout: 10 * time.Second,
	})
	if execErr == nil && res != nil && res.ExitCode == 0 {
		stdout = res.Stdout
	} else if fullRepo != "" {
		// Fall back to host local `gh -R owner/repo` (e.g. Docker/SSH devboxes without gh auth).
		if hostTarget, herr := s.serverHostLocalTarget(); herr == nil {
			hostArgs := append([]string{"issue", "list", "-R", fullRepo}, ghArgs[2:]...)
			if hres, herr2 := hostTarget.ExecOnce(queryCtx, target.ExecRequest{
				Command: "gh",
				Args:    hostArgs,
				Timeout: 10 * time.Second,
			}); herr2 == nil && hres != nil && hres.ExitCode == 0 {
				stdout = hres.Stdout
			} else if herr2 != nil {
				execErr = herr2
			} else if hres != nil && strings.TrimSpace(hres.Stderr) != "" {
				execErr = errors.New(strings.TrimSpace(hres.Stderr))
			}
		}
	}

	if strings.TrimSpace(stdout) == "" {
		if execErr != nil {
			return nil, execErr
		}
		if res != nil && res.ExitCode != 0 && strings.TrimSpace(res.Stderr) != "" {
			return nil, errors.New(strings.TrimSpace(res.Stderr))
		}
		return []protocol.GitHubIssueSummary{}, nil
	}

	issues, err := parseGHIssueListJSON([]byte(stdout))
	if err != nil {
		return nil, fmt.Errorf("parse github issues: %w", err)
	}
	return issues, nil
}

func (s *Server) handleListProjectGitHubIssues(w http.ResponseWriter, r *http.Request) {
	proj, ok := s.loadAccessibleProject(w, r, chi.URLParam(r, "id"))
	if !ok {
		return
	}
	state, ok := normalizeGitHubIssueState(r.URL.Query().Get("state"), "open")
	if !ok {
		writeError(w, http.StatusBadRequest, "validation_error", "state must be 'open', 'closed', or 'all'")
		return
	}

	issues, err := s.fetchProjectGitHubIssues(r.Context(), proj, state)
	if err != nil {
		writeError(w, http.StatusBadGateway, "github_issues_failed", err.Error())
		return
	}
	if issues == nil {
		issues = []protocol.GitHubIssueSummary{}
	}
	writeJSON(w, http.StatusOK, issues)
}

func (s *Server) handleImportGitHubIssues(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ProjectID string `json:"projectId"`
		CaptainID string `json:"captainId"`
		Numbers   []int  `json:"numbers"`
		State     string `json:"state"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	projectID := strings.TrimSpace(in.ProjectID)
	if projectID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "projectId is required")
		return
	}

	defaultState := "open"
	if len(in.Numbers) > 0 {
		defaultState = "all"
	}
	state, ok := normalizeGitHubIssueState(in.State, defaultState)
	if !ok {
		writeError(w, http.StatusBadRequest, "validation_error", "state must be 'open', 'closed', or 'all'")
		return
	}

	ctx := s.issueActorContext(r)
	wsID := s.callerWorkspaceID(r)
	proj, ok := s.loadAccessibleProject(w, r, projectID)
	if !ok {
		return
	}

	ghIssues, err := s.fetchProjectGitHubIssues(ctx, proj, state)
	if err != nil {
		writeError(w, http.StatusBadGateway, "github_issues_failed", err.Error())
		return
	}

	var wantNums map[int]bool
	if len(in.Numbers) > 0 {
		wantNums = make(map[int]bool, len(in.Numbers))
		for _, n := range in.Numbers {
			if n > 0 {
				wantNums[n] = true
			}
		}
	}

	existingByURL := make(map[string]bool)
	if existing, lErr := s.db.ListIssues(ctx, db.IssueFilter{WorkspaceID: wsID, ProjectID: proj.ID, Limit: 500}); lErr == nil {
		for _, iss := range existing {
			if iss.GitHubIssueURL != "" {
				existingByURL[iss.GitHubIssueURL] = true
			}
		}
	}

	captainID, ok := s.resolveCaptainRef(r, in.CaptainID)
	if !ok {
		writeError(w, http.StatusNotFound, "not_found", "captain not found")
		return
	}
	imported := make([]protocol.Issue, 0, len(ghIssues))
	for _, ghIss := range ghIssues {
		if wantNums != nil && !wantNums[ghIss.Number] {
			continue
		}
		wasExisting := existingByURL[ghIss.URL]
		var status protocol.IssueStatus
		if !wasExisting {
			if strings.EqualFold(ghIss.State, "closed") {
				status = protocol.IssueStatusDone
			} else {
				status = protocol.IssueStatusTodo
			}
		}

		saved, uErr := s.db.UpsertGitHubIssue(ctx, protocol.Issue{
			WorkspaceID:       wsID,
			ProjectID:         proj.ID,
			CaptainID:         captainID,
			Title:             ghIss.Title,
			Description:       ghIss.Body,
			Status:            status,
			Labels:            ghIss.Labels,
			GitHubIssueURL:    ghIss.URL,
			GitHubIssueNumber: ghIss.Number,
		})
		if uErr != nil {
			handleDBError(w, uErr, "import github issue failed")
			return
		}
		if !wasExisting {
			s.broadcastIssueEvent("issue.created", saved.ID, &saved)
			existingByURL[saved.GitHubIssueURL] = true
		} else {
			s.broadcastIssueEvent("issue.updated", saved.ID, &saved)
		}
		imported = append(imported, saved)
	}

	writeJSON(w, http.StatusOK, imported)
}
