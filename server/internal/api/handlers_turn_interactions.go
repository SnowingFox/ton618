package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/hiddentoken"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func (s *Server) handleAskBtw(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	th, ok := s.loadWritableRunnableThread(w, r, threadID)
	if !ok {
		return
	}
	var in struct {
		Question    string                    `json:"question"`
		Attachments []protocol.TurnAttachment `json:"attachments"`
	}
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Question) == "" && len(in.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "question or attachments is required")
		return
	}
	if resolvedAtts, status, code, msg := s.resolveUploadedAttachments(r.Context(), r, threadID, in.Attachments); status != 0 {
		writeError(w, status, code, msg)
		return
	} else {
		in.Attachments = resolvedAtts
	}
	if err := harness.ValidateAttachments(in.Attachments); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_attachment", err.Error())
		return
	}
	s.auditSideQuestion(r, th)
	ans, err := s.coordinator.AskBtw(auth.WithCause(r.Context(), s.causedBy(r)), threadID, in.Question, in.Attachments)
	if err != nil {
		var routeErr *turn.RouteError
		switch {
		case writeProjectFolderError(w, err):
		case errors.As(err, &routeErr):
			writeError(w, http.StatusBadRequest, routeErr.Code, routeErr.Message)
		case errors.Is(err, db.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "thread not found")
		default:
			writeError(w, http.StatusInternalServerError, "btw_failed", hiddentoken.Hide(err.Error()))
		}
		return
	}
	writeJSON(w, http.StatusOK, ans)
}

func (s *Server) handleDeleteBtw(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableThread(w, r, threadID); !ok {
		return
	}
	btwID := strings.TrimSpace(chi.URLParam(r, "btwId"))
	if btwID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "btwId is required")
		return
	}
	if err := s.db.DeleteBtwEntry(r.Context(), threadID, btwID); err != nil {
		handleDBError(w, err, "delete btw entry failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleClearBtw(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableThread(w, r, threadID); !ok {
		return
	}
	if err := s.db.ClearBtwEntries(r.Context(), threadID); err != nil {
		handleDBError(w, err, "clear btw entries failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDecidePlan(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	planID := strings.TrimSpace(chi.URLParam(r, "planId"))
	var in struct {
		Decision       protocol.PlanDecision `json:"decision"`
		Markdown       string                `json:"markdown"`
		Feedback       string                `json:"feedback"`
		PermissionMode string                `json:"permissionMode"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	// Approving leaves plan mode and runs with bypassPermissions whatever permissionMode the
	// client sends; DecidePlan persists both once the planning turn has ended, so a refused
	// decision changes nothing.
	if err := s.coordinator.DecidePlan(auth.WithCause(r.Context(), s.causedBy(r)), threadID, planID, in.Decision, in.Markdown, in.Feedback); err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound), errors.Is(err, turn.ErrPlanNotFound):
			writeError(w, http.StatusNotFound, "not_found", err.Error())
		case errors.Is(err, turn.ErrInvalidPlanDecision):
			writeError(w, http.StatusBadRequest, "invalid_decision", err.Error())
		case errors.Is(err, turn.ErrPlanAlreadyDecided):
			writeError(w, http.StatusConflict, "plan_already_decided", "This plan was already decided.")
		case errors.Is(err, turn.ErrPlanTurnBusy):
			writeError(w, http.StatusConflict, "plan_turn_busy", "The planning turn is still stopping. Try again in a moment.")
		case errors.Is(err, turn.ErrSenderNotDeviceOwner):
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeError(w, http.StatusConflict, "turn_already_active", "Another turn is running on this thread. Wait for it to finish or stop it, then build the plan.")
		default:
			writeError(w, http.StatusInternalServerError, "plan_decide_failed", err.Error())
		}
		return
	}
	s.recordCaptainCrewDecision(r, threadID, "plan")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleDecideApproval(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	approvalID := strings.TrimSpace(chi.URLParam(r, "approvalId"))
	var in struct {
		Decision protocol.ApprovalDecision `json:"decision"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.coordinator.DecideApproval(auth.WithCause(r.Context(), s.causedBy(r)), threadID, approvalID, in.Decision); err != nil {
		if errors.Is(err, turn.ErrTurnOwnerOnly) {
			writeError(w, http.StatusForbidden, "turn_owner_only", "Only the member whose turn this is can approve its steps.")
			return
		}
		if errors.Is(err, turn.ErrPendingNotFound) {
			writeError(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, "approval_failed", err.Error())
		return
	}
	s.recordCaptainCrewDecision(r, threadID, "approve")
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleAnswerQuestion(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	questionID := strings.TrimSpace(chi.URLParam(r, "questionId"))
	var in struct {
		Answers protocol.QuestionAnswers `json:"answers"`
		Skipped bool                     `json:"skipped"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if err := s.coordinator.AnswerQuestion(auth.WithCause(r.Context(), s.causedBy(r)), threadID, questionID, in.Answers, in.Skipped); err != nil {
		if errors.Is(err, turn.ErrTurnOwnerOnly) {
			writeError(w, http.StatusForbidden, "turn_owner_only", "Only the member whose turn this is can answer its questions.")
			return
		}
		if errors.Is(err, turn.ErrPendingNotFound) {
			writeError(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, "question_failed", err.Error())
		return
	}
	s.recordCaptainCrewDecision(r, threadID, "answer")
	w.WriteHeader(http.StatusNoContent)
}

// handleResumeTask continues a stopped/interrupted Claude Code subagent (body: optional
// `{message}`). 202 `{resumed, taskId, steered, steerId?, turnId}`: steered into the live turn
// when one accepts input, else a new turn was started, or (`queued`) it starts when the running one ends.
func (s *Server) handleResumeTask(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	taskID := strings.TrimSpace(chi.URLParam(r, "taskId"))
	var in struct {
		Message string `json:"message"`
	}
	if err := decodeText(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	res, err := s.coordinator.ResumeTask(auth.WithCause(r.Context(), s.causedBy(r)), threadID, taskID, in.Message)
	if err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound), errors.Is(err, turn.ErrTaskNotFound):
			writeError(w, http.StatusNotFound, "not_found", err.Error())
		case errors.Is(err, turn.ErrTaskNotResumable):
			writeError(w, http.StatusConflict, "task_not_resumable", err.Error())
		case errors.Is(err, turn.ErrSenderNotDeviceOwner):
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeTurnBusy(w, err)
		default:
			writeError(w, http.StatusInternalServerError, "resume_task_failed", err.Error())
		}
		return
	}
	out := struct {
		Resumed bool   `json:"resumed"`
		TaskID  string `json:"taskId"`
		Steered bool   `json:"steered"`
		SteerID string `json:"steerId,omitempty"`
		TurnID  string `json:"turnId"`
		Queued  bool   `json:"queued,omitempty"`
	}{Resumed: true, TaskID: res.TaskID, Queued: res.Send.Queued != nil}
	if res.Send.Steer != nil {
		out.Steered = true
		out.SteerID = res.Send.Steer.SteerID
		out.TurnID = res.Send.Steer.TurnID
	} else if res.Send.Turn != nil {
		out.TurnID = res.Send.Turn.ID
	}
	writeJSON(w, http.StatusAccepted, out)
}

func (s *Server) handleStopTask(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableThread(w, r, threadID); !ok {
		return
	}
	taskID := strings.TrimSpace(chi.URLParam(r, "taskId"))
	if taskID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "taskId is required")
		return
	}
	if err := s.coordinator.StopTask(r.Context(), threadID, taskID); err != nil {
		if errors.Is(err, db.ErrNotFound) || errors.Is(err, turn.ErrTaskNotFound) {
			writeError(w, http.StatusNotFound, "not_found", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "stop_task_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
