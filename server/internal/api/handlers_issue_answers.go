package api

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

const (
	// maxIssueAnswerItems matches the most requests the chat lists for one captain.
	maxIssueAnswerItems = 250
	// issueAnswersTimeout bounds a submission that goes on after its browser went away.
	issueAnswersTimeout = 60 * time.Second
	// issueAnswersLease is when an owner without results is surely gone.
	issueAnswersLease          = issueAnswersTimeout + 15*time.Second
	maxIssueAnswerSubmissionID = 100
)

type issueAnswerItem struct {
	IssueID string `json:"issueId"`
	AskID   string `json:"askId"`
	Answer  string `json:"answer,omitempty"`
	Skipped bool   `json:"skipped,omitempty"`
}

type issueAnswerStatus string

const (
	// issueAnswerSent: this answer or skip counts, now or in an earlier try whose reply got lost.
	issueAnswerSent issueAnswerStatus = "sent"
	// issueAnswerTaken: the question was answered or skipped before (By, Skipped).
	issueAnswerTaken issueAnswerStatus = "taken"
	// issueAnswerChanged: the question was replaced or withdrawn.
	issueAnswerChanged issueAnswerStatus = "changed"
	issueAnswerFailed  issueAnswerStatus = "failed"
)

type issueAnswerResult struct {
	IssueID string            `json:"issueId"`
	AskID   string            `json:"askId"`
	Status  issueAnswerStatus `json:"status"`
	// Issue is the issue as it is now, when the caller may see it.
	Issue *protocol.Issue `json:"issue,omitempty"`
	// By and Skipped say how a taken question was closed.
	By      string `json:"by,omitempty"`
	Skipped bool   `json:"skipped,omitempty"`
	Code    string `json:"code,omitempty"`
	Error   string `json:"error,omitempty"`
}

// issueAskRefusal is why an answer did not go through, as an HTTP reply or one item's result.
type issueAskRefusal struct {
	status    int
	code, msg string
	cause     error
}

// loadAnswerableIssue reads an issue the caller may answer. Access is checked per issue.
func (s *Server) loadAnswerableIssue(r *http.Request, idOrCode string) (protocol.Issue, *issueAskRefusal) {
	iss, err := s.db.GetIssue(r.Context(), s.callerWorkspaceID(r), strings.TrimSpace(idOrCode))
	if err != nil {
		status, code, msg := dbErrorResponse(err, "issue not found")
		return protocol.Issue{}, &issueAskRefusal{status, code, msg, err}
	}
	if ok, notFound := s.canAnswerIssue(r, iss); notFound {
		return protocol.Issue{}, &issueAskRefusal{status: http.StatusNotFound, code: "not_found", msg: "issue not found"}
	} else if !ok {
		msg := "you can view this issue but not answer its ask; ask its owner for edit access"
		if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn || s.issueActor(r).Kind != protocol.IssueActorUser {
			msg = "only a person who can edit the issue may answer; agents cannot answer asks"
		}
		return protocol.Issue{}, &issueAskRefusal{status: http.StatusForbidden, code: "forbidden", msg: msg}
	}
	return iss, nil
}

// resolveIssueAsk answers or skips one question and tells the workspace. Waking the asker is left
// to the caller, so several answers become one message.
func (s *Server) resolveIssueAsk(ctx context.Context, actor db.IssueActor, iss protocol.Issue, in db.AnswerIssueAskInput) (db.AnswerIssueAskResult, *issueAskRefusal) {
	res, err := s.db.AnswerIssueAsk(db.WithIssueActor(ctx, actor), iss.WorkspaceID, iss.ID, in)
	switch {
	case err == nil:
		s.broadcastIssueEvent("issue.updated", res.Issue.ID, &res.Issue)
		s.syncWorkstreamIssueForIssue(res.Issue)
		return res, nil
	case db.IsIssueAskValidationError(err):
		return res, &issueAskRefusal{http.StatusBadRequest, "validation_error", err.Error(), err}
	case errors.Is(err, db.ErrNoPendingAsk):
		return res, &issueAskRefusal{http.StatusConflict, "no_pending_ask", err.Error(), err}
	case errors.Is(err, db.ErrAskConflict):
		return res, &issueAskRefusal{http.StatusConflict, "ask_conflict", err.Error(), err}
	}
	status, code, msg := dbErrorResponse(err, "issue not found")
	return res, &issueAskRefusal{status, code, msg, err}
}

// handleSubmitIssueAnswers answers or skips several questions in one request (TON-387). Every item
// stands alone, with the checks of a single answer, and gets its own result, so one lost race never
// holds back the rest. Each thread that asked hears once, with all answers for it. Copies of one
// submission (same person, submissionId and answers), at the same time or later, have one owner: only
// it answers and wakes, and the others get its result.
func (s *Server) handleSubmitIssueAnswers(w http.ResponseWriter, r *http.Request) {
	var in struct {
		SubmissionID string            `json:"submissionId"`
		Items        []issueAnswerItem `json:"items"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if len(in.Items) == 0 || len(in.Items) > maxIssueAnswerItems {
		writeError(w, http.StatusBadRequest, "validation_error", fmt.Sprintf("send 1 to %d answers", maxIssueAnswerItems))
		return
	}
	if in.SubmissionID == "" || len(in.SubmissionID) > maxIssueAnswerSubmissionID {
		writeError(w, http.StatusBadRequest, "validation_error", "submissionId is required")
		return
	}
	// A closed tab must not leave a submission half done, with answers nobody is told about.
	browser := r.Context()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(browser), issueAnswersTimeout)
	defer cancel()
	r = r.WithContext(ctx)

	actor := s.issueActor(r)
	key := issueAnswerSubmissionKey(s.callerWorkspaceID(r), actor.ID, in.SubmissionID, in.Items)
	stored, err := s.awaitIssueAnswerSubmission(ctx, browser, key)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusServiceUnavailable, "still_sending", "these answers are still being sent; try again in a moment")
			return
		}
		handleDBError(w, err, "submission not found")
		return
	}
	if stored != nil {
		writeJSON(w, http.StatusOK, map[string]any{"results": s.withCurrentIssues(r, stored)})
		return
	}

	results := make([]issueAnswerResult, len(in.Items))
	for i, item := range in.Items {
		item.IssueID, item.AskID = strings.TrimSpace(item.IssueID), strings.TrimSpace(item.AskID)
		results[i] = s.submitIssueAnswer(r, actor, key, item)
	}
	// Finishing comes first and gives the right to wake. Without it nobody is told yet: the same
	// submission sent again finds the answers noted and finishes.
	asks, err := s.finishIssueAnswerSubmission(ctx, key, results)
	if err != nil {
		log.Printf("issues: finish a submission of %d answers: %s", len(results), errkind.Of(err))
		writeError(w, http.StatusServiceUnavailable, "not_finished", "your answers were not passed on yet; send them again")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": results})
	s.wakeOnIssueAskAnswers(writerPrincipal(r), s.cause(r), s.callerUserID(r), actor, withResultIssues(asks, results))
}

// withResultIssues pairs each closed question with its issue after the answer.
func withResultIssues(asks []protocol.IssueAsk, results []issueAnswerResult) []turn.ResolvedIssueAsk {
	resolved := make([]turn.ResolvedIssueAsk, 0, len(asks))
	for _, ask := range asks {
		i := slices.IndexFunc(results, func(r issueAnswerResult) bool {
			return r.AskID == ask.ID && r.Issue != nil && r.Issue.ID == ask.IssueID
		})
		if i >= 0 {
			resolved = append(resolved, turn.ResolvedIssueAsk{Issue: *results[i].Issue, Ask: ask})
		}
	}
	return resolved
}

// issueAnswerSubmissionKey includes the person and the answers, so an id alone never gives anybody a
// result that is not theirs.
func issueAnswerSubmissionKey(workspaceID, actorID, submissionID string, items []issueAnswerItem) string {
	raw, _ := json.Marshal([]any{workspaceID, actorID, submissionID, items}) // strings and booleans only
	return fmt.Sprintf("%x", sha256.Sum256(raw))
}

// awaitIssueAnswerSubmission returns nil when the caller owns the submission, else the owner's
// results as soon as they are there. It holds no connection while it waits.
func (s *Server) awaitIssueAnswerSubmission(ctx, browser context.Context, key string) ([]issueAnswerResult, error) {
	for {
		owner, raw, err := s.db.ClaimIssueAnswerSubmission(ctx, key, time.Now(), issueAnswersLease)
		if err != nil || owner {
			return nil, err
		}
		if raw != nil {
			results := []issueAnswerResult{}
			return results, json.Unmarshal(raw, &results)
		}
		select {
		case <-time.After(100 * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-browser.Done():
			return nil, browser.Err()
		}
	}
}

// finishIssueAnswerSubmission keeps what happened to each question, without copying the issues, and
// returns every question the submission closed.
func (s *Server) finishIssueAnswerSubmission(ctx context.Context, key string, results []issueAnswerResult) ([]protocol.IssueAsk, error) {
	bare := slices.Clone(results)
	for i := range bare {
		bare[i].Issue = nil
	}
	raw, err := json.Marshal(bare)
	if err != nil {
		return nil, err
	}
	return s.db.FinishIssueAnswerSubmission(ctx, key, raw)
}

// withCurrentIssues adds the issues as they are now to stored results, as far as the caller may see them.
func (s *Server) withCurrentIssues(r *http.Request, results []issueAnswerResult) []issueAnswerResult {
	for i := range results {
		if results[i].Status == issueAnswerFailed {
			continue
		}
		if iss, refusal := s.loadAnswerableIssue(r, results[i].IssueID); refusal == nil {
			s.redactInaccessibleIssue(r.Context(), auth.FromContext(r.Context()), &iss)
			results[i].Issue = &iss
		}
	}
	return results
}

// submitIssueAnswer resolves one item. The question it closes is noted in the submission.
func (s *Server) submitIssueAnswer(r *http.Request, actor db.IssueActor, submission string, item issueAnswerItem) issueAnswerResult {
	ctx := r.Context()
	out := issueAnswerResult{IssueID: item.IssueID, AskID: item.AskID, Status: issueAnswerFailed}
	fail := func(refusal *issueAskRefusal) issueAnswerResult {
		out.Code, out.Error = refusal.code, refusal.msg
		return out
	}
	show := func(iss protocol.Issue) {
		s.redactInaccessibleIssue(ctx, auth.FromContext(ctx), &iss)
		out.Issue = &iss
	}
	iss, refusal := s.loadAnswerableIssue(r, item.IssueID)
	if refusal != nil {
		return fail(refusal)
	}
	res, refusal := s.resolveIssueAsk(ctx, actor, iss, db.AnswerIssueAskInput{AskID: item.AskID, Answer: item.Answer, Skipped: item.Skipped, Submission: submission})
	if refusal == nil {
		out.Status = issueAnswerSent
		show(res.Issue)
		return out
	}
	if !errors.Is(refusal.cause, db.ErrNoPendingAsk) && !errors.Is(refusal.cause, db.ErrAskConflict) {
		return fail(refusal)
	}

	closed, found, err := s.db.IssueAskResolutionOf(ctx, iss.ID, item.AskID)
	if err == nil {
		iss, err = s.db.GetIssue(ctx, iss.WorkspaceID, iss.ID)
	}
	if err != nil {
		_, code, msg := dbErrorResponse(err, "issue not found")
		return fail(&issueAskRefusal{code: code, msg: msg})
	}
	show(iss)
	switch {
	case !found:
		out.Status = issueAnswerChanged
	case closed.ByID == actor.ID && closed.Skipped == item.Skipped && closed.Answer == strings.TrimSpace(item.Answer):
		out.Status = issueAnswerSent
	default:
		out.Status, out.By, out.Skipped = issueAnswerTaken, closed.ByName, closed.Skipped
	}
	return out
}

// wakeOnIssueAskAnswers tells each thread that asked, once, what a person just answered or skipped.
func (s *Server) wakeOnIssueAskAnswers(p auth.Principal, cause protocol.Cause, senderUserID string, actor db.IssueActor, resolved []turn.ResolvedIssueAsk) {
	senderUserID = strings.TrimSpace(senderUserID)
	if s.coordinator == nil || s.db == nil || len(resolved) == 0 || actor.Kind != protocol.IssueActorUser ||
		senderUserID == "" || senderUserID != strings.TrimSpace(actor.ID) {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(auth.WithCauseOf(context.Background(), cause), 30*time.Second)
		defer cancel()
		var targets []string
		perTarget := make(map[string][]turn.ResolvedIssueAsk)
		for _, a := range resolved {
			var writable []protocol.Thread
			for _, th := range s.issueAskWakeCandidates(ctx, p, a.Issue, a.Ask) {
				if s.canWriteThread(ctx, p, th) {
					writable = append(writable, th)
				}
			}
			id := turn.ResolveIssueAskAnswerWakeTarget(a.Issue, a.Ask, writable)
			if id == "" {
				continue
			}
			if perTarget[id] == nil {
				targets = append(targets, id)
			}
			perTarget[id] = append(perTarget[id], a)
		}
		for _, id := range targets {
			if err := s.coordinator.NotifyIssueAskAnswers(ctx, id, perTarget[id], actor.Name, senderUserID); err != nil {
				log.Printf("issues: wake %s for %d ask answers: %s", id, len(perTarget[id]), errkind.Of(err))
			}
		}
	}()
}
