package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

func (s *Server) handleSendTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	thread, ok := s.loadWritableRunnableThread(w, r, threadID)
	if !ok {
		return
	}
	var in struct {
		Message        string                    `json:"message"`
		Attachments    []protocol.TurnAttachment `json:"attachments"`
		Harness        protocol.HarnessID        `json:"harness"`
		ModelKey       string                    `json:"modelKey"`
		RouteID        string                    `json:"routeId"`
		Effort         protocol.EffortLevel      `json:"effort"`
		FastMode       *bool                     `json:"fastMode"`
		PlanMode       *bool                     `json:"planMode"`
		PermissionMode string                    `json:"permissionMode"`
		// Intent: the message was sent as a command (TON-176); unknown values are dropped.
		Intent  string                 `json:"intent"`
		ReplyTo *protocol.TurnReplyRef `json:"replyTo"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Message) == "" && len(in.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "message or attachments is required")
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
	replyTo, rStatus, rCode, rMsg := s.resolveTurnReplyTo(r.Context(), thread, in.ReplyTo)
	if rStatus != 0 {
		writeError(w, rStatus, rCode, rMsg)
		return
	}
	if !s.turnKeepsPermissionMode(w, r, threadID, in.PermissionMode) {
		return
	}
	if !s.enforceOutcomeThreadGate(w, r, thread) {
		return
	}
	// Starting a turn on an idle crew thread counts toward its captain's maxConcurrentCrew
	// (agents could otherwise create idle crew and send to each). Steering a running one
	// doesn't add a running crew, so the thread itself is not counted.
	if th, err := s.db.GetThread(r.Context(), threadID); err == nil && th.CaptainID != "" && th.Status == protocol.ThreadStatusIdle {
		if bot, err := s.db.GetThread(r.Context(), th.CaptainID); err == nil && bot.IsCaptain {
			unlock, ok := s.crewLimitAllowsExcluding(w, r, bot, th.ID)
			if !ok {
				return
			}
			defer unlock()
		}
	}

	// A per-send route switch must be the caller's own or shared. The thread's current route is
	// left to the turn, which fails calmly when it is another member's personal one.
	wsID, callerUserID := s.machineWorkspace(r)
	if in.RouteID != thread.RouteID && !s.refuseForeignPersonalRoute(w, r, wsID, in.RouteID) {
		return
	}
	// Per-send overrides apply onto the thread: the result must still fit together (TON-144).
	if in.Harness != "" || strings.TrimSpace(in.ModelKey) != "" || strings.TrimSpace(in.RouteID) != "" {
		h, mk, rid := thread.Harness, thread.ModelKey, thread.RouteID
		if in.Harness != "" {
			h = in.Harness
		}
		if v := strings.TrimSpace(in.ModelKey); v != "" {
			mk = v
		}
		if v := strings.TrimSpace(in.RouteID); v != "" {
			rid = v
		}
		if !s.refuseIncompatibleModel(w, r, h, rid, mk) {
			return
		}
	}
	in.Attachments = s.saveOwnerAttachmentsToDrive(r.Context(), r, thread, in.Attachments)
	input := turn.StartTurnInput{
		Message:        in.Message,
		Attachments:    in.Attachments,
		Harness:        in.Harness,
		ModelKey:       strings.TrimSpace(in.ModelKey),
		RouteID:        strings.TrimSpace(in.RouteID),
		Effort:         in.Effort,
		FastMode:       in.FastMode,
		PlanMode:       in.PlanMode,
		PermissionMode: strings.TrimSpace(in.PermissionMode),
		UserID:         callerUserID,
		Intent:         protocol.NormalizeTurnIntent(in.Intent),
		ReplyTo:        replyTo,
	}
	// What the running turn doesn't take waits on the server (202 queued) and becomes a turn when that
	// one ends. Behind another member's turn in a workstream it keeps the thread's settings (TON-228).
	send := s.coordinator.SendOrSteer
	if protocol.IsWorkstream(thread) {
		send = func(ctx context.Context, threadID string, input turn.StartTurnInput) (turn.SendResult, error) {
			qr, err := s.coordinator.SendOrQueue(ctx, threadID, input)
			return qr.SendResult, err
		}
	}
	res, err := send(s.withSteerSenderOf(r.Context(), r), threadID, input)
	if err != nil {
		writeSendTurnError(w, err)
		return
	}
	if res.Queued != nil {
		writeQueued(w, res.Queued)
		return
	}
	if res.Steer != nil {
		// A live turn accepted the message as a steer: 202 with a body the client can tell apart
		// from a TurnRecord (`steered: true`).
		writeJSON(w, http.StatusAccepted, struct {
			Steered bool   `json:"steered"`
			SteerID string `json:"steerId"`
			TurnID  string `json:"turnId"`
			Status  string `json:"status"`
		}{Steered: true, SteerID: res.Steer.SteerID, TurnID: res.Steer.TurnID, Status: res.Steer.Status})
		return
	}
	if res.Turn != nil && protocol.UsesChatLayout(thread) {
		res.Turn.SenderUserID = callerUserID // the chat draws who sent it (TON-228)
	}
	writeJSON(w, http.StatusCreated, s.turnForViewer(r, res.Turn))
}

// agentSenderThread is the agent thread making this request: the turn token's thread, or for
// a local-owner caller (an agent on the server's own computer) the ActingThreadHeader thread.
// ok is false for the owner's own requests.
func (s *Server) agentSenderThread(r *http.Request) (protocol.Thread, bool) {
	p := auth.FromContext(r.Context())
	threadID := ""
	switch p.Kind {
	case auth.PrincipalTurn:
		threadID = strings.TrimSpace(p.ThreadID)
	case auth.PrincipalLocalOwner:
		threadID = strings.TrimSpace(r.Header.Get(ActingThreadHeader))
	}
	if threadID == "" || s.db == nil {
		return protocol.Thread{}, false
	}
	th, err := s.db.GetThread(r.Context(), threadID)
	if err != nil {
		return protocol.Thread{}, false
	}
	return th, true
}

// threadMessageHeader is the plain-text first line the receiving agent sees; the UI draws the
// structured Source instead.
func threadMessageHeader(sender protocol.Thread) string {
	ref := strings.TrimSpace(sender.Code)
	if ref == "" {
		ref = sender.ID
	}
	title := strings.Join(strings.Fields(sender.Title), " ")
	if title == "" {
		return "[message from " + ref + "]"
	}
	return fmt.Sprintf("[message from %s %q]", ref, title)
}

// handleSendThreadMessage is `ton threads tell`: an agent thread messages another thread as
// itself. It steers the target's live turn or starts one, like POST /turns, but the turn or
// steer records the sender so the UI does not draw it as the owner's own message.
func (s *Server) handleSendThreadMessage(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	target, ok := s.loadWritableRunnableThread(w, r, threadID)
	if !ok {
		return
	}
	sender, isAgent := s.agentSenderThread(r)
	if !isAgent {
		writeError(w, http.StatusBadRequest, "no_sender",
			"only an agent thread can send a thread message; use POST /turns (ton threads send) as the owner")
		return
	}
	if sender.ID == target.ID {
		writeError(w, http.StatusBadRequest, "validation_error", "a thread cannot message itself")
		return
	}
	var in struct {
		Message     string                    `json:"message"`
		Attachments []protocol.TurnAttachment `json:"attachments"`
		Done        bool                      `json:"done"`    // the crew's job for its captain is finished
		NoReply     bool                      `json:"noReply"` // one-way: it never starts a turn
		Now         bool                      `json:"now"`     // urgent: an idle captain gets it at once
		messageShares
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	source := threadMessageSource(sender, target, in.Done)
	source.TurnID = s.sendingTurn(r, sender)
	if in.Done && source.Report != protocol.CrewReportDone {
		writeError(w, http.StatusBadRequest, "not_your_captain", "only crew can report a job as done, to its own captain")
		return
	}
	if in.NoReply && (in.Done || in.Now) {
		writeError(w, http.StatusBadRequest, "validation_error", "a message that needs no reply can't be --done or --now")
		return
	}
	if in.NoReply && (len(in.Attachments) > 0 || !in.empty()) {
		writeError(w, http.StatusBadRequest, "validation_error", "a message that needs no reply carries text only: send files and quotes without --no-reply")
		return
	}
	if source.NoReply = in.NoReply; in.NoReply && target.IsCaptain && !sender.IsCaptain {
		source.Report = protocol.CrewReportRoutine // nobody has to answer it, so its owner isn't told either
	}
	body := strings.TrimSpace(in.Message)
	if body == "" && len(in.Attachments) == 0 && in.empty() {
		writeError(w, http.StatusBadRequest, "validation_error", "message or attachments is required")
		return
	}
	if resolvedAtts, status, code, msg := s.resolveUploadedAttachments(r.Context(), r, target.ID, in.Attachments); status != 0 {
		writeError(w, status, code, msg)
		return
	} else {
		in.Attachments = resolvedAtts
	}
	shared, err := s.prepareShares(r, sender, target, in.messageShares)
	if err != nil {
		writeShareError(w, err)
		return
	}
	in.Attachments = append(in.Attachments, shared...)
	if err := harness.ValidateAttachments(in.Attachments); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_attachment", err.Error())
		return
	}
	if !s.enforceOutcomeThreadGate(w, r, target) {
		return
	}
	// Starting a turn on an idle crew thread counts toward its captain's maxConcurrentCrew.
	if !in.NoReply && target.CaptainID != "" && target.Status == protocol.ThreadStatusIdle {
		if bot, err := s.db.GetThread(r.Context(), target.CaptainID); err == nil && bot.IsCaptain {
			unlock, ok := s.crewLimitAllowsExcluding(w, r, bot, target.ID)
			if !ok {
				return
			}
			defer unlock()
		}
	}

	message := threadMessageHeader(sender)
	if body != "" {
		message += "\n" + body
	}
	if in.Done {
		message += "\n" + turn.CrewDoneNote
	}
	mode := turn.TellRoutine
	switch {
	case in.NoReply:
		mode = turn.TellNoReply
		message += "\n" + turn.NoReplyNote
	case in.Done, in.Now:
		mode = turn.TellNow
	}
	_, callerUserID := s.machineWorkspace(r)
	res, err := s.coordinator.Tell(r.Context(), target.ID, turn.StartTurnInput{
		Message:     message,
		Attachments: in.Attachments,
		UserID:      callerUserID,
		AutoWake:    true,
		Source:      source,
	}, mode)
	if err != nil {
		writeSendTurnError(w, err)
		return
	}
	s.recordCaptainCrewReply(r, target, "tell", &res)
	if res.Queued != nil {
		writeQueued(w, res.Queued)
		return
	}
	if res.Steer != nil {
		writeJSON(w, http.StatusAccepted, struct {
			Steered bool   `json:"steered"`
			SteerID string `json:"steerId"`
			TurnID  string `json:"turnId"`
			Status  string `json:"status"`
		}{Steered: true, SteerID: res.Steer.SteerID, TurnID: res.Steer.TurnID, Status: res.Steer.Status})
		return
	}
	writeJSON(w, http.StatusCreated, s.turnForViewer(r, res.Turn))
}

func (s *Server) handleEditTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	thread, ok := s.loadWritableRunnableThread(w, r, threadID)
	if !ok {
		return
	}
	turnID := strings.TrimSpace(chi.URLParam(r, "turnId"))
	var in struct {
		Message        string                     `json:"message"`
		Attachments    *[]protocol.TurnAttachment `json:"attachments"`
		Harness        protocol.HarnessID         `json:"harness"`
		ModelKey       string                     `json:"modelKey"`
		RouteID        string                     `json:"routeId"`
		Effort         protocol.EffortLevel       `json:"effort"`
		FastMode       *bool                      `json:"fastMode"`
		PlanMode       *bool                      `json:"planMode"`
		PermissionMode string                     `json:"permissionMode"`
		Intent         string                     `json:"intent"`
		ReplyTo        *protocol.TurnReplyRef     `json:"replyTo"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	var attachments []protocol.TurnAttachment
	attachmentsProvided := in.Attachments != nil
	if attachmentsProvided {
		attachments = *in.Attachments
	}
	if strings.TrimSpace(in.Message) == "" && attachmentsProvided && len(attachments) == 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "message or attachments is required")
		return
	}
	if attachmentsProvided && len(attachments) > 0 {
		if resolvedAtts, status, code, msg := s.resolveUploadedAttachments(r.Context(), r, threadID, attachments); status != 0 {
			writeError(w, status, code, msg)
			return
		} else {
			attachments = resolvedAtts
		}
	}

	if !s.enforceOutcomeThreadGate(w, r, thread) {
		return
	}
	wsID, callerUserID := s.machineWorkspace(r)
	if in.RouteID != thread.RouteID && !s.refuseForeignPersonalRoute(w, r, wsID, in.RouteID) {
		return
	}
	replyTo, rStatus, rCode, rMsg := s.resolveTurnReplyTo(r.Context(), thread, in.ReplyTo)
	if rStatus != 0 {
		writeError(w, rStatus, rCode, rMsg)
		return
	}
	if attachmentsProvided && len(attachments) > 0 {
		attachments = s.saveOwnerAttachmentsToDrive(r.Context(), r, thread, attachments)
	}
	rec, err := s.coordinator.EditTurn(r.Context(), threadID, turnID, in.Message, turn.StartTurnInput{
		Attachments:         attachments,
		AttachmentsProvided: attachmentsProvided,
		Harness:             in.Harness,
		ModelKey:            strings.TrimSpace(in.ModelKey),
		RouteID:             strings.TrimSpace(in.RouteID),
		Effort:              in.Effort,
		FastMode:            in.FastMode,
		PlanMode:            in.PlanMode,
		PermissionMode:      strings.TrimSpace(in.PermissionMode),
		UserID:              callerUserID,
		Intent:              protocol.NormalizeTurnIntent(in.Intent),
		ReplyTo:             replyTo,
	})
	if err != nil {
		switch {
		case errors.Is(err, turn.ErrWorkstreamHistoryShared):
			writeError(w, http.StatusForbidden, "workstream_history_shared", err.Error())
		case errors.Is(err, db.ErrNotFound), errors.Is(err, turn.ErrTurnNotFound):
			writeError(w, http.StatusNotFound, "not_found", err.Error())
		case errors.Is(err, turn.ErrSenderNotDeviceOwner):
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
		case errors.Is(err, turn.ErrParentThreadUnavailable):
			writeError(w, http.StatusConflict, "parent_thread_unavailable", err.Error())
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeTurnBusy(w, err)
		default:
			writeError(w, http.StatusInternalServerError, "edit_turn_failed", err.Error())
		}
		return
	}
	if rec.ID == "" { // stored: turns are held
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, http.StatusCreated, s.turnForViewer(r, &rec))
}

func (s *Server) handleCancelTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableThread(w, r, threadID); !ok {
		return
	}
	if err := s.coordinator.CancelTurn(r.Context(), threadID); err != nil {
		if errors.Is(err, turn.ErrNoActiveTurn) {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		writeError(w, http.StatusInternalServerError, "cancel_failed", err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleSteerTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	thread, ok := s.loadWritableRunnableThread(w, r, threadID)
	if !ok {
		return
	}
	var in struct {
		Text        string                    `json:"text"`
		Attachments []protocol.TurnAttachment `json:"attachments"`
		Intent      string                    `json:"intent"`
		ReplyTo     *protocol.TurnReplyRef    `json:"replyTo"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Text) == "" && len(in.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "text or attachments is required")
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
	replyTo, rStatus, rCode, rMsg := s.resolveTurnReplyTo(r.Context(), thread, in.ReplyTo)
	if rStatus != 0 {
		writeError(w, rStatus, rCode, rMsg)
		return
	}
	if !s.enforceOutcomeThreadGate(w, r, thread) {
		return
	}
	in.Attachments = s.saveOwnerAttachmentsToDrive(r.Context(), r, thread, in.Attachments)
	_, callerUserID := s.machineWorkspace(r)
	res, err := s.coordinator.SteerOrQueue(s.withSteerSenderOf(r.Context(), r), threadID, turn.StartTurnInput{
		Message:     in.Text,
		Attachments: in.Attachments,
		UserID:      callerUserID,
		Intent:      protocol.NormalizeTurnIntent(in.Intent),
		ReplyTo:     replyTo,
	})
	switch {
	case err == nil && res.Queued != nil: // the running turn doesn't take it: it runs next
		writeQueued(w, res.Queued)
	case err == nil:
		writeJSON(w, http.StatusOK, res.Steer)
	case errors.Is(err, turn.ErrTurnOwnerOnly):
		writeTurnBusy(w, err)
	case errors.Is(err, turn.ErrNoActiveTurn):
		writeError(w, http.StatusConflict, "no_active_turn", err.Error())
	case errors.Is(err, db.ErrQueueFull), errors.Is(err, turn.ErrSenderNotDeviceOwner):
		writeSendTurnError(w, err)
	case errors.Is(err, harness.ErrInputUnknown):
		writeError(w, http.StatusInternalServerError, "steer_unknown", err.Error())
	default:
		writeError(w, http.StatusInternalServerError, "steer_failed", err.Error())
	}
}

// handleRetryCheckout re-runs a thread whose project checkout failed (the Retry fix action).
func (s *Server) handleRetryCheckout(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	if s.coordinator.IsTurnActive(threadID) {
		writeError(w, http.StatusConflict, "turn_already_active", "the thread is already running")
		return
	}
	rec, err := s.coordinator.RetryCheckout(r.Context(), threadID, turn.StartTurnInput{UserID: s.callerUserID(r)})
	if err != nil {
		if errors.Is(err, turn.ErrWorkstreamHistoryShared) || errors.Is(err, turn.ErrWorkstreamNotMember) {
			writeError(w, http.StatusConflict, "workstream_retry_refused", err.Error())
			return
		}
		if errors.Is(err, turn.ErrNothingToRetry) {
			writeError(w, http.StatusConflict, "nothing_to_retry", err.Error())
			return
		}
		if errors.Is(err, turn.ErrSenderNotDeviceOwner) {
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
			return
		}
		if errors.Is(err, turn.ErrParentThreadUnavailable) {
			writeError(w, http.StatusConflict, "parent_thread_unavailable", err.Error())
			return
		}
		writeError(w, http.StatusInternalServerError, "retry_failed", err.Error())
		return
	}
	if rec.ID == "" {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	writeJSON(w, http.StatusAccepted, s.turnForViewer(r, &rec))
}

func (s *Server) handleCancelSteer(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableThread(w, r, threadID); !ok {
		return
	}
	steerID := strings.TrimSpace(chi.URLParam(r, "steerId"))
	if steerID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "steerId is required")
		return
	}
	err := s.coordinator.CancelSteer(r.Context(), threadID, steerID)
	if err != nil {
		switch {
		case errors.Is(err, harness.ErrSteerAlreadyDelivered):
			writeError(w, http.StatusConflict, "already_delivered", "steer message was already consumed by the harness")
		case errors.Is(err, turn.ErrNoActiveTurn):
			writeError(w, http.StatusConflict, "already_delivered", "no active turn on this thread")
		case errors.Is(err, harness.ErrSteerNotFound):
			writeError(w, http.StatusNotFound, "not_found", "steer not found")
		default:
			writeError(w, http.StatusInternalServerError, "cancel_steer_failed", err.Error())
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRewindTurn(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	rewound, ok := s.loadWritableRunnableThread(w, r, threadID)
	if !ok {
		return
	}
	turnID := strings.TrimSpace(chi.URLParam(r, "turnId"))
	var in struct {
		RestoreFiles bool `json:"restoreFiles"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(rewound.ParentThreadID) != "" {
		// A side thread never changed files; restoring would touch its parent's checkout.
		in.RestoreFiles = false
	}
	res, err := s.coordinator.RewindTurn(turn.WithSender(r.Context(), s.callerUserID(r)), threadID, turnID, in.RestoreFiles)
	if err != nil {
		switch {
		case errors.Is(err, turn.ErrWorkstreamHistoryShared):
			writeError(w, http.StatusForbidden, "workstream_history_shared", err.Error())
		case errors.Is(err, db.ErrNotFound), errors.Is(err, turn.ErrTurnNotFound):
			writeError(w, http.StatusNotFound, "not_found", err.Error())
		case errors.Is(err, turn.ErrSenderNotDeviceOwner):
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeTurnBusy(w, err)
		default:
			writeError(w, http.StatusInternalServerError, "rewind_failed", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleCompactThread(w http.ResponseWriter, r *http.Request) {
	threadID := strings.TrimSpace(chi.URLParam(r, "id"))
	if _, ok := s.loadWritableRunnableThread(w, r, threadID); !ok {
		return
	}
	if err := s.coordinator.CompactThread(r.Context(), threadID); err != nil {
		switch {
		case errors.Is(err, db.ErrNotFound):
			writeError(w, http.StatusNotFound, "not_found", "thread not found")
		case errors.Is(err, turn.ErrSenderNotDeviceOwner):
			writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
		case errors.Is(err, turn.ErrTurnAlreadyActive):
			writeTurnBusy(w, err)
		default:
			writeError(w, http.StatusInternalServerError, "compact_failed", err.Error())
		}
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeSendTurnError maps a SendOrSteer / SendOrQueue failure to its HTTP error.
func writeSendTurnError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "thread not found")
	case errors.Is(err, turn.ErrSenderNotDeviceOwner):
		writeError(w, http.StatusForbidden, errCodePersonalDevice, personalDeviceMessage)
	case errors.Is(err, turn.ErrSideThreadHarnessLocked):
		writeError(w, http.StatusBadRequest, "side_thread_harness_locked", err.Error())
	case errors.Is(err, turn.ErrParentThreadUnavailable):
		writeError(w, http.StatusConflict, "parent_thread_unavailable", err.Error())
	case errors.Is(err, turn.ErrWorkstreamNotMember):
		writeError(w, http.StatusForbidden, protocol.ErrCodeWorkstreamNotMember, err.Error())
	case errors.Is(err, turn.ErrWaitsWithoutFiles):
		writeError(w, http.StatusConflict, "waits_without_files", err.Error())
	case errors.Is(err, turn.ErrWorkstreamCloudOnly):
		writeError(w, http.StatusBadRequest, protocol.ErrCodeWorkstreamCloudOnly, protocol.WorkstreamCloudOnlyMessage)
	case errors.Is(err, db.ErrQueueFull):
		writeError(w, http.StatusTooManyRequests, "queue_full", err.Error())
	case errors.Is(err, turn.ErrPlanNeedsIdle):
		writeError(w, http.StatusConflict, "plan_needs_idle", err.Error())
	case errors.Is(err, turn.ErrTurnAlreadyActive):
		writeTurnBusy(w, err)
	case db.Away(err):
		writeError(w, http.StatusServiceUnavailable, errCodeDatabaseAway, databaseAwayMessage)
	default:
		writeError(w, http.StatusInternalServerError, "start_turn_failed", err.Error())
	}
}
