package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// listAutomationsParam maps ?automations= to the list filter: shown | only, else hidden.
func listAutomationsParam(raw string) string {
	switch strings.TrimSpace(raw) {
	case "shown", "only":
		return strings.TrimSpace(raw)
	}
	return "hidden"
}

func (s *Server) handleListThreads(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	filter := db.ThreadFilter{
		WorkspaceID:     s.callerWorkspaceID(r),
		ViewerUserID:    s.callerUserID(r),
		ProjectID:       strings.TrimSpace(q.Get("projectId")),
		TargetID:        strings.TrimSpace(q.Get("targetId")),
		Status:          protocol.ThreadStatus(strings.TrimSpace(q.Get("status"))),
		Query:           strings.TrimSpace(q.Get("q")),
		IncludeArchived: strings.EqualFold(q.Get("archived"), "true"),
		ArchivedOnly:    strings.EqualFold(q.Get("archived"), "only"),
		CaptainID:       strings.TrimSpace(q.Get("captainId")),
		// automations=shown|only and automationId=<id> (TON-168): threads automation runs started.
		// Lists people browse hide them unless asked; internal callers see every thread.
		Automations:  listAutomationsParam(q.Get("automations")),
		AutomationID: strings.TrimSpace(q.Get("automationId")),
	}
	if threadCodeRe.MatchString(filter.CaptainID) {
		th, ok := s.lookupThreadCode(r.Context(), auth.FromContext(r.Context()), filter.CaptainID)
		if !ok || !th.IsCaptain {
			writeJSON(w, http.StatusOK, []protocol.Thread{})
			return
		}
		filter.CaptainID = th.ID
	}
	// participant=me|<userId> (TON-161): threads that user created or may edit. Visibility is
	// unchanged, so another member's private threads stay hidden whatever is asked.
	if part := strings.TrimSpace(q.Get("participant")); part != "" {
		if strings.EqualFold(part, "me") {
			filter.ParticipantUserID = s.callerUserID(r)
			// Local mode: rows without a creator are the local owner's own (older builds).
			filter.ParticipantIncludeUnowned = s.cfg.AuthMode != "jwt"
			if filter.ParticipantUserID == "" && !filter.ParticipantIncludeUnowned {
				writeJSON(w, http.StatusOK, []protocol.Thread{})
				return
			}
			if filter.ParticipantUserID == "" {
				// Only unowned rows match: use a value no creator column can hold.
				filter.ParticipantUserID = "~unowned~"
			}
		} else {
			filter.ParticipantUserID = part
		}
		// role=creator: only threads that user created (the sidebar, TON-161); default is
		// creator or editor (the Threads page's My threads).
		filter.ParticipantCreatorOnly = strings.EqualFold(strings.TrimSpace(q.Get("role")), "creator")
	}
	if rawCap := strings.TrimSpace(q.Get("isCaptain")); rawCap != "" {
		b := strings.EqualFold(rawCap, "true") || rawCap == "1"
		filter.IsCaptain = &b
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

	threads, err := s.db.ListThreads(r.Context(), filter)
	if err != nil {
		handleDBError(w, err, "list threads failed")
		return
	}
	if s.coordinator != nil {
		for i := range threads {
			if s.coordinator.IsTurnActive(threads[i].ID) && threads[i].Status == protocol.ThreadStatusIdle {
				threads[i].Status = protocol.ThreadStatusRunning
			}
		}
	}
	s.fillUnread(r, threads)
	writeJSON(w, http.StatusOK, threads)
}

// fillUnread sets Thread.Unread for the caller's own "Mark as unread" marks (TON-170). Best
// effort: a failed lookup leaves everything read rather than failing the list.
func (s *Server) fillUnread(r *http.Request, threads []protocol.Thread) {
	uid := s.callerUserID(r)
	if uid == "" || len(threads) == 0 {
		return
	}
	ids := make([]string, len(threads))
	for i := range threads {
		ids[i] = threads[i].ID
	}
	unread, err := s.db.UnreadThreadIDs(r.Context(), uid, ids)
	if err != nil {
		return
	}
	for i := range threads {
		threads[i].Unread = unread[threads[i].ID]
	}
}

// handleMarkThreadRead / handleMarkThreadUnread: the caller's personal read state (TON-170).
// Anyone who can see the thread may mark it for themselves (viewers included); it changes
// nothing for anyone else, so it is not a write to the thread and is never broadcast.
func (s *Server) handleMarkThreadRead(w http.ResponseWriter, r *http.Request) {
	s.setThreadUnread(w, r, false)
}

func (s *Server) handleMarkThreadUnread(w http.ResponseWriter, r *http.Request) {
	s.setThreadUnread(w, r, true)
}

func (s *Server) setThreadUnread(w http.ResponseWriter, r *http.Request, unread bool) {
	th, ok := s.loadAccessibleThread(w, r, strings.TrimSpace(chi.URLParam(r, "id")))
	if !ok {
		return
	}
	uid := s.callerUserID(r)
	if uid == "" || auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		writeError(w, http.StatusForbidden, "forbidden", "read state belongs to a person")
		return
	}
	if err := s.db.SetThreadUnread(r.Context(), th.ID, uid, unread); err != nil {
		handleDBError(w, err, "could not update read state")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": th.ID, "unread": unread})
}

func parseBoolQuery(q url.Values, key string) bool {
	v := strings.TrimSpace(q.Get(key))
	return v == "1" || strings.EqualFold(v, "true")
}

// allowedAttachmentImageMIME restricts served thread attachment bytes to safe raster image types
// (explicitly excluding SVG and non-image types to prevent stored XSS).
var allowedAttachmentImageMIME = map[string]bool{
	"image/png":  true,
	"image/jpeg": true,
	"image/gif":  true,
	"image/webp": true,
	"image/avif": true,
}

func (s *Server) handleGetThread(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	th, ok := s.loadAccessibleThread(w, r, id)
	if !ok {
		return
	}
	q := r.URL.Query()
	var opts db.ThreadDetailOptions
	if rawLim := strings.TrimSpace(q.Get("limitTurns")); rawLim != "" {
		if n, err := strconv.Atoi(rawLim); err == nil && n > 0 {
			if n > 200 {
				n = 200
			}
			opts.LimitTurns = n
		}
	}
	opts.CompactAttachments = parseBoolQuery(q, "compactAttachments")
	// The top-level tasks list duplicates every task block; only send it on request.
	opts.IncludeTasks = parseBoolQuery(q, "includeTasks")

	detail, err := s.db.GetThreadDetailWindow(r.Context(), id, opts)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return
	}
	// The caller's own unread mark (TON-170). Reads never clear it (the detail refetches on
	// focus and events); the client clears it once when the person opens the thread.
	if uid := s.callerUserID(r); uid != "" {
		if unread, err := s.db.UnreadThreadIDs(r.Context(), uid, []string{id}); err == nil {
			detail.Thread.Unread = unread[id]
		}
		detail.OnlyViewer = s.threadOnlyViewer(r.Context(), detail.Thread, uid)
	}
	if s.coordinator != nil {
		if activeTurnID := s.coordinator.ActiveTurnID(id); activeTurnID != "" {
			waitingOn := s.coordinator.ActiveTurnWaitingOn(id)
			detail.LiveActive = true
			detail.ActiveTurnID = activeTurnID
			if detail.Thread.Status == protocol.ThreadStatusIdle {
				detail.Thread.Status = protocol.ThreadStatusRunning
			}
			for i := range detail.Turns {
				if detail.Turns[i].ID == activeTurnID {
					if detail.Turns[i].Status != protocol.TurnStatusRunning &&
						detail.Turns[i].Status != protocol.TurnStatusQueued {
						detail.Turns[i].Status = protocol.TurnStatusRunning
						detail.Turns[i].CompletedAt = ""
					}
					if waitingOn > 0 {
						detail.Turns[i].WaitingOnTasks = waitingOn
					}
					detail.Turns[i].Reconnecting = s.coordinator.ActiveTurnReconnecting(id)
				}
			}
		}
	}
	if protocol.IsWorkstream(th) || protocol.UsesChatLayout(th) {
		// A chat shows who sent each message (TON-228); a workstream also who is waiting.
		fillTurnSenders(detail.Turns)
		if len(detail.Turns) > 0 {
			reactions, rErr := s.db.ListTurnReactionsForTurns(r.Context(), id, turnIDsOf(detail.Turns))
			if rErr != nil {
				handleDBError(w, rErr, "thread reactions lookup failed")
				return
			}
			detail.Reactions = reactions
		}
	}
	if s.coordinator != nil {
		detail.QueuedMessages = s.coordinator.QueuedMessages(r.Context(), id)
	}
	writeJSON(w, http.StatusOK, detail)
}

// fillTurnSenders exposes each turn's sender (turns.user_id) on a workstream's turns, so the
// chat draws the right person's avatar and name.
func fillTurnSenders(turns []protocol.TurnRecord) {
	for i := range turns {
		turns[i].SenderUserID = strings.TrimSpace(turns[i].UserID)
	}
}

func turnIDsOf(turns []protocol.TurnRecord) []string {
	ids := make([]string, 0, len(turns))
	for _, t := range turns {
		if id := strings.TrimSpace(t.ID); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

func (s *Server) handleGetThreadHistory(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	th, ok := s.loadAccessibleThread(w, r, id)
	if !ok {
		return
	}
	q := r.URL.Query()
	rawBefore := strings.TrimSpace(q.Get("beforeTurnIndex"))
	if rawBefore == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "beforeTurnIndex is required")
		return
	}
	beforeTurnIndex, err := strconv.Atoi(rawBefore)
	if err != nil || beforeTurnIndex < 0 {
		writeError(w, http.StatusBadRequest, "validation_error", "beforeTurnIndex must be a non-negative integer")
		return
	}
	limit := 12
	if rawLim := strings.TrimSpace(q.Get("limit")); rawLim != "" {
		if n, parseErr := strconv.Atoi(rawLim); parseErr == nil && n > 0 {
			limit = n
		}
	}
	compactAttachments := parseBoolQuery(q, "compactAttachments")

	page, err := s.db.ListThreadHistoryPage(r.Context(), id, beforeTurnIndex, limit, compactAttachments)
	if err != nil {
		handleDBError(w, err, "thread history lookup failed")
		return
	}
	if protocol.IsWorkstream(th) || protocol.UsesChatLayout(th) {
		fillTurnSenders(page.Turns)
		if len(page.Turns) > 0 {
			reactions, rErr := s.db.ListTurnReactionsForTurns(r.Context(), id, turnIDsOf(page.Turns))
			if rErr != nil {
				handleDBError(w, rErr, "thread reactions lookup failed")
				return
			}
			page.Reactions = reactions
		}
	}
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleGetThreadAttachment(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	th, ok := s.loadAccessibleThread(w, r, id)
	if !ok {
		return
	}
	attachmentID := strings.TrimSpace(chi.URLParam(r, "attachmentId"))
	if attachmentID == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "attachmentId is required")
		return
	}

	// 1. Blob-backed attachment (TON-85): stream straight from blobstore after workspace + thread check.
	if s.blobs != nil {
		if row, err := s.db.GetThreadUploadedAttachment(r.Context(), id, attachmentID); err == nil {
			if row.WorkspaceID == "" || th.WorkspaceID == "" || row.WorkspaceID == th.WorkspaceID {
				s.streamUploadedAttachment(w, r, row)
				return
			}
			writeError(w, http.StatusNotFound, "not_found", "attachment not found")
			return
		} else if !errors.Is(err, db.ErrNotFound) {
			handleDBError(w, err, "attachment not found")
			return
		}
	}

	// 2. Legacy inline base64 dataUrl attachment stored on the turn/steer record.
	dataURL, fallbackMIME, err := s.db.GetThreadAttachmentDataURL(r.Context(), id, attachmentID)
	if err != nil {
		handleDBError(w, err, "attachment not found")
		return
	}

	contentType, rawBytes, status, code, msg := decodeAttachmentImageDataURL(dataURL, fallbackMIME)
	if status != http.StatusOK {
		writeError(w, status, code, msg)
		return
	}

	// The bytes are stored on the turn record and never change under this id (TON-93): keep
	// them for a year, and answer a forced reload with 304 instead of the decoded image.
	sum := sha256.Sum256(rawBytes)
	etag := strongETag(hex.EncodeToString(sum[:]))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	setCacheHeaders(w, cacheImmutablePrivate, etag, time.Time{})
	if requestNotModified(r, etag, time.Time{}) {
		writeNotModified(w)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.Itoa(len(rawBytes)))
	w.WriteHeader(http.StatusOK)
	if r.Method != http.MethodHead {
		_, _ = w.Write(rawBytes)
	}
}

func decodeAttachmentImageDataURL(dataURL, fallbackMIME string) (string, []byte, int, string, string) {
	trimmed := strings.TrimSpace(dataURL)
	if len(trimmed) < 5 || !strings.EqualFold(trimmed[:5], "data:") {
		return "", nil, http.StatusUnsupportedMediaType, "unsupported_media_type", "attachment is not a base64 data URL"
	}
	meta, encoded, ok := strings.Cut(trimmed[5:], ",")
	if !ok {
		return "", nil, http.StatusBadRequest, "invalid_attachment", "malformed attachment data URL"
	}

	parts := strings.Split(meta, ";")
	rawMIME := strings.TrimSpace(parts[0])
	isBase64 := false
	for _, p := range parts[1:] {
		if strings.EqualFold(strings.TrimSpace(p), "base64") {
			isBase64 = true
			break
		}
	}
	if !isBase64 {
		return "", nil, http.StatusUnsupportedMediaType, "unsupported_media_type", "attachment data URL must be base64-encoded"
	}

	if rawMIME == "" {
		rawMIME = strings.TrimSpace(fallbackMIME)
	}
	mediaType := strings.ToLower(strings.TrimSpace(rawMIME))
	if parsed, _, err := mime.ParseMediaType(mediaType); err == nil && parsed != "" {
		mediaType = strings.ToLower(parsed)
	}
	if !allowedAttachmentImageMIME[mediaType] {
		return "", nil, http.StatusUnsupportedMediaType, "unsupported_media_type", "attachment image MIME type is not allowed"
	}

	cleaned := strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, encoded)
	rawBytes, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		rawBytes, err = base64.RawStdEncoding.DecodeString(cleaned)
		if err != nil {
			return "", nil, http.StatusBadRequest, "invalid_attachment", "invalid base64 attachment payload"
		}
	}
	return mediaType, rawBytes, http.StatusOK, "", ""
}

func (s *Server) handleDeleteThread(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	existing, ok := s.loadDeletableThread(w, r, id)
	if !ok || s.refuseSandboxLoss(w, r, existing) {
		return
	}
	if s.coordinator != nil && s.coordinator.IsTurnActive(id) {
		_ = s.coordinator.CancelTurn(r.Context(), id)
	}
	if strings.TrimSpace(existing.ParentThreadID) == "" {
		s.cancelSideTurns(r.Context(), existing.WorkspaceID, id)
	}
	// A deleted captain's crew would otherwise lose their captain and fall into the owner's
	// thread list; archive them first, as DELETE /bots/{id} does.
	if existing.IsCaptain {
		if err := s.archiveBotCrew(r.Context(), existing.WorkspaceID, existing.ID); err != nil {
			handleDBError(w, err, "archive crew failed")
			return
		}
	}
	driveBlobKeys, err := s.db.DeleteThreadReturningDriveBlobs(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "thread not found")
		return
	}
	s.cleanupOrphanDriveBlobs(r.Context(), driveBlobKeys)
	// Its cloud sandbox ends with it (the row stays as history). Deleting a side thread never
	// ends its parent's shared sandbox (TON-217). Triggered after DB deletion succeeds so a failed
	// DELETE never destroys the live sandbox.
	if strings.TrimSpace(existing.ParentThreadID) == "" {
		s.endCloudSandbox(r.Context(), id, protocol.CloudEndThreadDeleted)
	}
	go s.recheckCloudWSThread(id)
	if s.realtimeHub != nil {
		ev := protocol.WorkspaceEvent{
			WorkspaceID: existing.WorkspaceID,
			Type:        "thread.deleted",
			ThreadID:    id,
		}
		if ev.ScopeToThread(existing) {
			s.realtimeHub.BroadcastWorkspaceEvent(ev)
		}
	}
	w.WriteHeader(http.StatusNoContent)
}
