package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/memory"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func (s *Server) handleListCaptainMemory(w http.ResponseWriter, r *http.Request) {
	bot, canEdit, ok := s.loadMemoryBot(w, r, false)
	if !ok {
		return
	}
	s.ensureCaptainMemoryImported(r.Context(), bot, nil)

	kind := protocol.CaptainMemoryKind(strings.ToLower(strings.TrimSpace(r.URL.Query().Get("kind"))))
	if kind != "" && !protocol.ValidCaptainMemoryKind(kind) {
		writeError(w, http.StatusBadRequest, "validation_error", "kind must be one of decision, convention, preference, learning, fact")
		return
	}
	includeArchived := r.URL.Query().Get("includeArchived") == "1" || strings.EqualFold(r.URL.Query().Get("includeArchived"), "true")
	limit := 200
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 && n <= 500 {
			limit = n
		}
	}
	offset := 0
	if raw := strings.TrimSpace(r.URL.Query().Get("offset")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 0 {
			writeError(w, http.StatusBadRequest, "validation_error", "offset must be a non-negative integer")
			return
		}
		offset = n
	}

	page, err := s.db.ListCaptainMemoriesPage(r.Context(), db.CaptainMemoryFilter{
		CaptainID:       bot.ID,
		Kind:            kind,
		Query:           strings.TrimSpace(r.URL.Query().Get("q")),
		IncludeArchived: includeArchived,
		Limit:           limit,
		Offset:          offset,
	})
	if err != nil {
		handleDBError(w, err, "failed to list captain memory")
		return
	}
	writeJSON(w, http.StatusOK, protocol.CaptainMemoryListResponse{
		CaptainID:  bot.ID,
		Entries:    page.Entries,
		Counts:     page.Counts,
		CanEdit:    canEdit,
		HasMore:    page.HasMore,
		NextOffset: page.NextOffset,
	})
}

func (s *Server) handleGetCaptainMemoryEntry(w http.ResponseWriter, r *http.Request) {
	bot, _, ok := s.loadMemoryBot(w, r, false)
	if !ok {
		return
	}
	s.ensureCaptainMemoryImported(r.Context(), bot, nil)

	entryID := strings.TrimSpace(chi.URLParam(r, "entryId"))
	entry, err := s.db.GetCaptainMemory(r.Context(), bot.ID, entryID)
	if err != nil {
		if errors.Is(err, db.ErrAmbiguousMemoryID) {
			writeError(w, http.StatusConflict, "ambiguous_id", "more than one memory entry matches that prefix; pass a longer id")
			return
		}
		handleDBError(w, err, "memory entry not found")
		return
	}
	writeJSON(w, http.StatusOK, entry)
}

func (s *Server) handleCreateCaptainMemory(w http.ResponseWriter, r *http.Request) {
	bot, _, ok := s.loadMemoryBot(w, r, true)
	if !ok {
		return
	}
	var in struct {
		Kind   string `json:"kind"`
		Text   string `json:"text"`
		Detail string `json:"detail"`
		Pinned bool   `json:"pinned"`
		Dedupe bool   `json:"dedupe"`
		By     string `json:"by"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	kind := protocol.CaptainMemoryKind(strings.ToLower(strings.TrimSpace(in.Kind)))
	if kind == "" {
		kind = protocol.MemoryKindFact
	}
	if !protocol.ValidCaptainMemoryKind(kind) {
		writeError(w, http.StatusBadRequest, "validation_error", "kind must be one of decision, convention, preference, learning, fact")
		return
	}
	cleanText, cleanDetail, err := memory.ValidateEntry(in.Text, in.Detail)
	if err != nil {
		code := "validation_error"
		if errors.Is(err, memory.ErrSecretDetected) {
			code = "secret_detected"
		}
		writeError(w, http.StatusBadRequest, code, err.Error())
		return
	}

	s.ensureCaptainMemoryImported(r.Context(), bot, nil)
	author := s.memoryAuthorFromRequest(r)

	entry, created, err := s.db.CreateCaptainMemory(r.Context(), db.CreateCaptainMemoryInput{
		WorkspaceID:    bot.WorkspaceID,
		CaptainID:      bot.ID,
		Kind:           kind,
		Text:           cleanText,
		Detail:         cleanDetail,
		Source:         author.source,
		SourceThreadID: author.sourceThreadID,
		AuthorUserID:   author.authorUserID,
		AuthorName:     author.authorName,
		Pinned:         in.Pinned,
		DedupeActive:   in.Dedupe,
	})
	if err != nil {
		handleDBError(w, err, "failed to create memory entry")
		return
	}

	by := strings.TrimSpace(in.By)
	if by == "" {
		by = author.sourceThreadID
	}
	if created {
		s.mirrorCaptainMemoryToHome(r.Context(), bot, by)
	}
	counts, err := s.db.CaptainMemoryCounts(r.Context(), bot.ID)
	if err != nil {
		handleDBError(w, err, "failed to load memory counts")
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, status, protocol.CaptainMemoryMutationResponse{
		Entry:   entry,
		Created: created,
		Counts:  counts,
	})
}

func (s *Server) handleUpdateCaptainMemory(w http.ResponseWriter, r *http.Request) {
	bot, _, ok := s.loadMemoryBot(w, r, true)
	if !ok {
		return
	}
	s.ensureCaptainMemoryImported(r.Context(), bot, nil)

	entryID := strings.TrimSpace(chi.URLParam(r, "entryId"))
	existing, err := s.db.GetCaptainMemory(r.Context(), bot.ID, entryID)
	if err != nil {
		if errors.Is(err, db.ErrAmbiguousMemoryID) {
			writeError(w, http.StatusConflict, "ambiguous_id", "more than one memory entry matches that prefix; pass a longer id")
			return
		}
		handleDBError(w, err, "memory entry not found")
		return
	}
	if !s.enforceTurnTokenEntryOwnership(w, r, existing, "edit") {
		return
	}

	var in struct {
		Kind     *string `json:"kind"`
		Text     *string `json:"text"`
		Detail   *string `json:"detail"`
		Pinned   *bool   `json:"pinned"`
		Archived *bool   `json:"archived"`
		By       string  `json:"by"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}

	var patch db.CaptainMemoryPatch
	if in.Kind != nil {
		k := protocol.CaptainMemoryKind(strings.ToLower(strings.TrimSpace(*in.Kind)))
		if !protocol.ValidCaptainMemoryKind(k) {
			writeError(w, http.StatusBadRequest, "validation_error", "kind must be one of decision, convention, preference, learning, fact")
			return
		}
		patch.Kind = &k
	}

	nextText := existing.Text
	nextDetail := existing.Detail
	if in.Text != nil {
		nextText = *in.Text
	}
	if in.Detail != nil {
		nextDetail = *in.Detail
	}
	if in.Text != nil || in.Detail != nil {
		cleanText, cleanDetail, verr := memory.ValidateEntry(nextText, nextDetail)
		if verr != nil {
			code := "validation_error"
			if errors.Is(verr, memory.ErrSecretDetected) {
				code = "secret_detected"
			}
			writeError(w, http.StatusBadRequest, code, verr.Error())
			return
		}
		if in.Text != nil {
			patch.Text = &cleanText
		}
		if in.Detail != nil {
			patch.Detail = &cleanDetail
		}
	}
	patch.Pinned = in.Pinned
	patch.Archived = in.Archived

	updated, err := s.db.UpdateCaptainMemory(r.Context(), bot.ID, existing.ID, patch)
	if err != nil {
		handleDBError(w, err, "failed to update memory entry")
		return
	}

	author := s.memoryAuthorFromRequest(r)
	by := strings.TrimSpace(in.By)
	if by == "" {
		by = author.sourceThreadID
	}
	s.mirrorCaptainMemoryToHome(r.Context(), bot, by)

	counts, err := s.db.CaptainMemoryCounts(r.Context(), bot.ID)
	if err != nil {
		handleDBError(w, err, "failed to load memory counts")
		return
	}
	writeJSON(w, http.StatusOK, protocol.CaptainMemoryMutationResponse{
		Entry:  updated,
		Counts: counts,
	})
}

func (s *Server) handleDeleteCaptainMemory(w http.ResponseWriter, r *http.Request) {
	bot, _, ok := s.loadMemoryBot(w, r, true)
	if !ok {
		return
	}
	s.ensureCaptainMemoryImported(r.Context(), bot, nil)

	entryID := strings.TrimSpace(chi.URLParam(r, "entryId"))
	existing, err := s.db.GetCaptainMemory(r.Context(), bot.ID, entryID)
	if err != nil {
		if errors.Is(err, db.ErrAmbiguousMemoryID) {
			writeError(w, http.StatusConflict, "ambiguous_id", "more than one memory entry matches that prefix; pass a longer id")
			return
		}
		handleDBError(w, err, "memory entry not found")
		return
	}
	if !s.enforceTurnTokenEntryOwnership(w, r, existing, "delete") {
		return
	}

	if err := s.db.DeleteCaptainMemory(r.Context(), bot.ID, existing.ID); err != nil {
		handleDBError(w, err, "memory entry not found")
		return
	}

	author := s.memoryAuthorFromRequest(r)
	s.mirrorCaptainMemoryToHome(r.Context(), bot, author.sourceThreadID)

	counts, err := s.db.CaptainMemoryCounts(r.Context(), bot.ID)
	if err != nil {
		handleDBError(w, err, "failed to load memory counts")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"deleted": true,
		"id":      existing.ID,
		"counts":  counts,
	})
}

// handleGetBotMemoryLegacy serves GET /api/bots/{id}/memory backed by the DB memory store while
// preserving the legacy BotMemory JSON payload (MEMORY.md mirror + best-effort memory/*.md notes).
func (s *Server) handleGetBotMemoryLegacy(w http.ResponseWriter, r *http.Request) {
	bot, _, ok := s.loadMemoryBot(w, r, false)
	if !ok {
		return
	}
	if !s.requireBotDeviceUsable(w, r, bot) {
		return
	}
	s.ensureCaptainMemoryImported(r.Context(), bot, nil)

	entries, err := s.db.ListAllActiveCaptainMemories(r.Context(), bot.ID)
	if err != nil {
		handleDBError(w, err, "failed to load bot memory")
		return
	}
	rendered := memory.RenderMirrorMarkdown(entries)
	writeJSON(w, http.StatusOK, s.buildLegacyBotMemoryResponse(r.Context(), bot, rendered))
}

// handleAddBotMemoryLegacy serves POST /api/bots/{id}/memory backed by the DB memory store with
// secret scrubbing, active deduplication, and best-effort MEMORY.md mirroring.
func (s *Server) handleAddBotMemoryLegacy(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Fact string `json:"fact"`
		Date string `json:"date"`
		Kind string `json:"kind"`
		By   string `json:"by"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	fact := strings.TrimSpace(in.Fact)
	if fact == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "fact is required")
		return
	}
	if strings.ContainsAny(fact, "\r\n") {
		writeError(w, http.StatusBadRequest, "validation_error", "a fact is one line; put longer notes in detail")
		return
	}
	cleanText, _, err := memory.ValidateEntry(fact, "")
	if err != nil {
		code := "validation_error"
		if errors.Is(err, memory.ErrSecretDetected) {
			code = "secret_detected"
		}
		writeError(w, http.StatusBadRequest, code, err.Error())
		return
	}
	var createdAt time.Time
	date := strings.TrimSpace(in.Date)
	if date != "" {
		parsed, perr := time.Parse("2006-01-02", date)
		if perr != nil {
			writeError(w, http.StatusBadRequest, "validation_error", "date must be YYYY-MM-DD")
			return
		}
		createdAt = parsed.UTC()
	}
	kind := protocol.CaptainMemoryKind(strings.ToLower(strings.TrimSpace(in.Kind)))
	if kind == "" {
		kind = protocol.MemoryKindFact
	}
	if !protocol.ValidCaptainMemoryKind(kind) {
		writeError(w, http.StatusBadRequest, "validation_error", "kind must be one of decision, convention, preference, learning, fact")
		return
	}

	bot, canEdit, ok := s.loadMemoryBot(w, r, false)
	if !ok {
		return
	}
	if !s.requireBotDeviceUsable(w, r, bot) {
		return
	}
	if !canEdit {
		p := auth.FromContext(r.Context())
		if p.Kind == auth.PrincipalTurn {
			s.auditDenied(r, p, "turn token writing captain memory "+bot.ID)
			writeError(w, http.StatusForbidden, "forbidden", "agents may only write to their own captain's memory")
			return
		}
		writeReadOnly(w)
		return
	}
	s.ensureCaptainMemoryImported(r.Context(), bot, nil)
	author := s.memoryAuthorFromRequest(r)

	_, added, err := s.db.CreateCaptainMemory(r.Context(), db.CreateCaptainMemoryInput{
		WorkspaceID:    bot.WorkspaceID,
		CaptainID:      bot.ID,
		Kind:           kind,
		Text:           cleanText,
		Source:         author.source,
		SourceThreadID: author.sourceThreadID,
		AuthorUserID:   author.authorUserID,
		AuthorName:     author.authorName,
		CreatedAt:      createdAt,
		DedupeActive:   true,
	})
	if err != nil {
		handleDBError(w, err, "failed to save bot memory")
		return
	}

	by := strings.TrimSpace(in.By)
	if by == "" {
		by = author.sourceThreadID
	}
	var rendered string
	if added {
		rendered = s.mirrorCaptainMemoryToHome(r.Context(), bot, by)
	} else {
		entries, lerr := s.db.ListAllActiveCaptainMemories(r.Context(), bot.ID)
		if lerr == nil {
			rendered = memory.RenderMirrorMarkdown(entries)
		}
	}

	out := s.buildLegacyBotMemoryResponse(r.Context(), bot, rendered)
	out.Added = &added
	status := http.StatusOK
	if added {
		status = http.StatusCreated
	}
	writeJSON(w, status, out)
}
