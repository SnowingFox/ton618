package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// mountIssueRoutes attaches native issue endpoints, including structured asks (TON-244).
func (s *Server) mountIssueRoutes(api chi.Router) {
	api.Get("/issues", s.handleListIssues)
	api.Get("/issues/counts", s.handleIssueCounts)
	api.Get("/issues/groups", s.handleIssueGroups)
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
	api.Post("/issues/answers", s.handleSubmitIssueAnswers)
}

// issueTurnMayWrite is the TurnTokenMayCall rule for /api/issues writes: agents may create,
// update, comment, link, import, and ask on issues, but may never delete issues (except a
// captain's own via captainTurnMayCall) or answer or skip an issue ask (humans decide).
func issueTurnMayWrite(method string, seg []string) bool {
	if len(seg) >= 3 && seg[2] == "answer" || len(seg) == 2 && seg[1] == "answers" {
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
	return s.canHumanEditIssue(ctx, p, iss)
}

// canAskIssue reports whether r's caller may post a structured "Needs you" ask on iss.
// Both turn tokens (scoped to their own captain / assigned issues) and humans who can edit the
// issue may ask.
func (s *Server) canAskIssue(r *http.Request, iss protocol.Issue) (allowed bool, notFound bool) {
	return s.canWriteIssue(r, iss)
}

// filterAnswerableIssues is GET /api/issues?answerable=true: the open requests the caller may answer,
// by the rule of canAnswerIssue. An agent answers none.
func (s *Server) filterAnswerableIssues(r *http.Request, items []protocol.Issue) []protocol.Issue {
	ctx, out := r.Context(), []protocol.Issue{}
	p := auth.FromContext(ctx)
	if s.db == nil || p.Kind == auth.PrincipalTurn || s.issueActor(r).Kind != protocol.IssueActorUser {
		return out
	}
	loaded := s.issueThreads(ctx, items)
	for _, iss := range items {
		if ok, _ := s.canHumanEditIssueWith(ctx, p, iss, loaded); ok {
			out = append(out, iss)
		}
	}
	s.redactInaccessibleIssueLinks(ctx, p, out)
	return out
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
	if err := decodeText(r, &in); err != nil {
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
	s.markAskingCaptainTurn(r)
	writeJSON(w, http.StatusCreated, updated)
}

// handleAnswerIssueAsk resolves the pending ask with `{askId, answer}`, or gives up on it with
// `{askId, skipped: true}`. Both need the same access and lose a race with a 409.
func (s *Server) handleAnswerIssueAsk(w http.ResponseWriter, r *http.Request) {
	actor := s.issueActor(r)
	iss, refusal := s.loadAnswerableIssue(r, chi.URLParam(r, "id"))
	if refusal != nil {
		writeError(w, refusal.status, refusal.code, refusal.msg)
		return
	}
	var in struct {
		AskID   string `json:"askId"`
		Answer  string `json:"answer"`
		Skipped bool   `json:"skipped"`
	}
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, refusal := s.resolveIssueAsk(r.Context(), actor, iss, db.AnswerIssueAskInput{AskID: in.AskID, Answer: in.Answer, Skipped: in.Skipped})
	if refusal != nil {
		writeError(w, refusal.status, refusal.code, refusal.msg)
		return
	}
	writeJSON(w, http.StatusOK, res.Issue)
	s.wakeOnIssueAskAnswers(writerPrincipal(r), s.cause(r), s.callerUserID(r), actor, []turn.ResolvedIssueAsk{{Issue: res.Issue, Ask: res.Ask}})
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
