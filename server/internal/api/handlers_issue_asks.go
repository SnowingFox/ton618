package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// mountIssueRoutes attaches native issue endpoints, including structured asks (TON-244).
func (s *Server) mountIssueRoutes(api chi.Router) {
	api.Get("/issues", s.handleListIssues)
	api.Post("/issues", s.handleCreateIssue)
	api.Post("/issues/import-github", s.handleImportGitHubIssues)
	api.Get("/issues/{id}", s.handleGetIssue)
	api.Get("/issues/{id}/events", s.handleListIssueEvents)
	api.Patch("/issues/{id}", s.handleUpdateIssue)
	api.Delete("/issues/{id}", s.handleDeleteIssue)
	api.Post("/issues/{id}/links", s.handleAddIssueLink)
	api.Delete("/issues/{id}/links/{linkId}", s.handleRemoveIssueLink)
	api.Post("/issues/{id}/comments", s.handleAddIssueComment)
	api.Post("/issues/{id}/ask", s.handleAskIssue)
	api.Post("/issues/{id}/answer", s.handleAnswerIssueAsk)
}

// issueTurnMayWrite is the TurnTokenMayCall rule for /api/issues writes: agents may create,
// update, comment, link, import, and ask on issues, but may never delete issues (except a
// captain's own via captainTurnMayCall) or answer an issue ask (humans decide).
func issueTurnMayWrite(method string, seg []string) bool {
	if len(seg) >= 3 && seg[2] == "answer" {
		return false
	}
	return method == http.MethodPost || method == http.MethodPatch
}

// canAnswerIssue reports whether r's caller is a human who may edit iss and therefore answer
// its "Needs you" ask. Turn tokens and acting-thread agents are always refused. When the issue
// is bound to a private captain/thread the caller cannot see, notFound is true so handlers
// return 404 without leaking existence.
func (s *Server) canAnswerIssue(r *http.Request, iss protocol.Issue) (allowed bool, notFound bool) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	if p.Kind == auth.PrincipalTurn {
		return false, false
	}
	if s.issueActor(r).Kind != protocol.IssueActorUser {
		return false, false
	}
	if p.Kind == auth.PrincipalLocalOwner {
		return true, false
	}
	return s.canHumanEditIssue(ctx, p, iss)
}

// canHumanEditIssue enforces edit permission for a human workspace member on iss.
//   - Workspace isolation is already enforced by GetIssue(ctx, wsID, id).
//   - If iss belongs to a captain, the caller must be able to see that captain (else 404) and
//     must be allowed to write the captain (creator/editor), a workspace admin, or allowed to
//     write the issue's assigned thread.
//   - Else if iss has an assigned thread, the same rule applies to that thread.
//   - Else (unassigned, captain-less workspace issue), any workspace member with write scope may edit.
func (s *Server) canHumanEditIssue(ctx context.Context, p auth.Principal, iss protocol.Issue) (allowed bool, notFound bool) {
	if s.db == nil {
		return true, false
	}
	if capID := strings.TrimSpace(iss.CaptainID); capID != "" {
		if capTh, err := s.db.GetThread(ctx, capID); err == nil {
			if !s.canAccessThread(p, capTh) {
				return false, true
			}
			if isWorkspaceAdmin(p) || s.canWriteThread(ctx, p, capTh) {
				return true, false
			}
			if aid := strings.TrimSpace(iss.AssignedThreadID); aid != "" {
				if ath, aErr := s.db.GetThread(ctx, aid); aErr == nil && s.canWriteThread(ctx, p, ath) {
					return true, false
				}
			}
			return false, false
		}
	}
	if aid := strings.TrimSpace(iss.AssignedThreadID); aid != "" {
		if ath, err := s.db.GetThread(ctx, aid); err == nil {
			if !s.canAccessThread(p, ath) {
				return false, true
			}
			return isWorkspaceAdmin(p) || s.canWriteThread(ctx, p, ath), false
		}
	}
	return true, false
}

// canAskIssue reports whether r's caller may post a structured "Needs you" ask on iss.
// Both turn tokens (captains/crew) and humans who can edit the issue may ask.
func (s *Server) canAskIssue(r *http.Request, iss protocol.Issue) (allowed bool, notFound bool) {
	ctx := r.Context()
	p := auth.FromContext(ctx)
	if p.Kind == auth.PrincipalLocalOwner {
		return true, false
	}
	if p.Kind == auth.PrincipalTurn {
		if capID := strings.TrimSpace(iss.CaptainID); capID != "" && s.db != nil {
			if capTh, err := s.db.GetThread(ctx, capID); err == nil {
				if p.ThreadID == capTh.ID || s.canAccessThread(p, capTh) {
					return true, false
				}
				if selfTh, sErr := s.db.GetThread(ctx, p.ThreadID); sErr == nil && strings.TrimSpace(selfTh.CaptainID) == capTh.ID {
					return true, false
				}
				return false, true
			}
		}
		return true, false
	}
	// Acting-thread local/user CLI: allow if the acting thread belongs to the issue's captain or caller can edit.
	if actor := s.issueActor(r); actor.Kind != protocol.IssueActorUser && actor.ID != "" && s.db != nil {
		if capID := strings.TrimSpace(iss.CaptainID); capID != "" {
			if capTh, err := s.db.GetThread(ctx, capID); err == nil {
				if actor.ID == capTh.ID || s.canAccessThread(p, capTh) {
					return true, false
				}
				if selfTh, sErr := s.db.GetThread(ctx, actor.ID); sErr == nil && strings.TrimSpace(selfTh.CaptainID) == capTh.ID {
					return true, false
				}
				return false, true
			}
		}
		return true, false
	}
	return s.canHumanEditIssue(ctx, p, iss)
}

func (s *Server) annotateIssueDetailPermissions(r *http.Request, detail *protocol.IssueDetail) {
	if detail == nil {
		return
	}
	canAns, _ := s.canAnswerIssue(r, detail.Issue)
	detail.CanAnswer = &canAns
}

// issueCommentContext attaches the authenticated actor and whether the caller may reopen a
// legacy needs_you issue via a comment (read-only viewers cannot clear needs_you or wake).
func (s *Server) issueCommentContext(r *http.Request, iss protocol.Issue, actor db.IssueActor) (context.Context, bool) {
	canEdit := false
	if actor.Kind == protocol.IssueActorUser {
		canEdit, _ = s.canAnswerIssue(r, iss)
	}
	ctx := db.WithIssueActor(r.Context(), actor)
	ctx = db.WithIssueCommentCanReopen(ctx, canEdit)
	return ctx, canEdit
}

func (s *Server) handleAskIssue(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	ctx := s.issueActorContext(r)
	wsID := s.callerWorkspaceID(r)

	iss, err := s.db.GetIssue(ctx, wsID, id)
	if err != nil {
		handleDBError(w, err, "issue not found")
		return
	}
	if ok, notFound := s.canAskIssue(r, iss); !ok {
		if notFound {
			writeError(w, http.StatusNotFound, "not_found", "issue not found")
			return
		}
		writeError(w, http.StatusForbidden, "forbidden", "you do not have permission to ask on this issue")
		return
	}

	var in struct {
		Question   string                    `json:"question"`
		Context    string                    `json:"context"`
		Options    []protocol.IssueAskOption `json:"options"`
		AllowOther *bool                     `json:"allowOther"`
		For        string                    `json:"for"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	updated, err := s.db.CreateIssueAsk(ctx, wsID, iss.ID, db.CreateIssueAskInput{
		Question:   in.Question,
		Context:    in.Context,
		Options:    in.Options,
		AllowOther: in.AllowOther,
		For:        in.For,
	})
	if err != nil {
		if db.IsIssueAskValidationError(err) {
			writeError(w, http.StatusBadRequest, "validation_error", err.Error())
			return
		}
		handleDBError(w, err, "create issue ask failed")
		return
	}

	s.broadcastIssueEvent("issue.updated", updated.ID, &updated)
	writeJSON(w, http.StatusCreated, updated)
}

func (s *Server) handleAnswerIssueAsk(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	actor := s.issueActor(r)
	ctx := db.WithIssueActor(r.Context(), actor)
	wsID := s.callerWorkspaceID(r)

	iss, err := s.db.GetIssue(ctx, wsID, id)
	if err != nil {
		handleDBError(w, err, "issue not found")
		return
	}
	if ok, notFound := s.canAnswerIssue(r, iss); !ok {
		if notFound {
			writeError(w, http.StatusNotFound, "not_found", "issue not found")
			return
		}
		msg := "you can view this issue but not answer its ask; ask its owner for edit access"
		if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn || actor.Kind != protocol.IssueActorUser {
			msg = "only a person who can edit the issue may answer; agents cannot answer asks"
		}
		writeError(w, http.StatusForbidden, "forbidden", msg)
		return
	}

	var in struct {
		AskID  string `json:"askId"`
		Answer string `json:"answer"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	res, err := s.db.AnswerIssueAsk(ctx, wsID, iss.ID, db.AnswerIssueAskInput{
		AskID:  in.AskID,
		Answer: in.Answer,
	})
	if err != nil {
		switch {
		case db.IsIssueAskValidationError(err):
			writeError(w, http.StatusBadRequest, "validation_error", err.Error())
		case errors.Is(err, db.ErrNoPendingAsk):
			writeError(w, http.StatusConflict, "no_pending_ask", err.Error())
		case errors.Is(err, db.ErrAskConflict):
			writeError(w, http.StatusConflict, "ask_conflict", err.Error())
		default:
			handleDBError(w, err, "answer issue ask failed")
		}
		return
	}

	s.broadcastIssueEvent("issue.updated", res.Issue.ID, &res.Issue)
	writeJSON(w, http.StatusOK, res.Issue)
	s.maybeWakeOnIssueAskAnswer(writerPrincipal(r), wsID, s.callerUserID(r), actor, res.Issue, res.Ask)
}

func (s *Server) maybeWakeOnIssueAskAnswer(p auth.Principal, wsID, senderUserID string, callerActor db.IssueActor, iss protocol.Issue, ask protocol.IssueAsk) {
	if s.coordinator == nil || s.db == nil {
		return
	}
	if callerActor.Kind != protocol.IssueActorUser {
		return
	}
	senderUserID = strings.TrimSpace(senderUserID)
	if senderUserID == "" || senderUserID != strings.TrimSpace(callerActor.ID) {
		return
	}
	go func() {
		wakeCtx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		candidates := s.issueAskWakeCandidates(wakeCtx, p, iss, ask)
		writable := make([]protocol.Thread, 0, len(candidates))
		for _, th := range candidates {
			if s.canWriteThread(wakeCtx, p, th) {
				writable = append(writable, th)
			}
		}
		targetID := turn.ResolveIssueAskAnswerWakeTarget(iss, ask, writable)
		if targetID == "" {
			return
		}
		if err := s.coordinator.NotifyIssueAskAnswer(wakeCtx, targetID, iss, ask, callerActor.Name, senderUserID); err != nil {
			log.Printf("issues: wake %s for ask answer on %s: %v", targetID, iss.Code, err)
		}
	}()
}

func (s *Server) issueAskWakeCandidates(ctx context.Context, p auth.Principal, iss protocol.Issue, ask protocol.IssueAsk) []protocol.Thread {
	if s.db == nil {
		return nil
	}
	// For a bot/thread ask, only the asking thread itself is eligible: never fall back to a
	// different thread when the asking thread is archived or inaccessible.
	var ids []string
	if ask.AskedByKind == protocol.IssueActorBot || ask.AskedByKind == protocol.IssueActorThread {
		ids = []string{ask.AskedByID}
	} else {
		ids = []string{iss.AssignedThreadID, iss.CaptainID}
	}
	seen := make(map[string]bool, len(ids))
	out := make([]protocol.Thread, 0, len(ids))
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if th, err := s.db.GetThread(ctx, id); err == nil && s.canAccessThread(p, th) {
			out = append(out, th)
		}
	}
	return out
}
