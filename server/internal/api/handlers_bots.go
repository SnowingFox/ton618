package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/bothome"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

// Bots are Captains with a home folder (SOUL.md, MEMORY.md, memory/) on their execution target.
// /api/bots aliases /api/captains; the soul and memory endpoints live here.

const botHomeRequestTimeout = 25 * time.Second

// botFileLocks serializes this server's read-modify-writes of one bot's files.
var botFileLocks sync.Map

func lockBotFiles(botID string) func() {
	v, _ := botFileLocks.LoadOrStore(botID, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// prepareNewBotHome creates a new bot's home on its target before the bot's thread exists,
// so the thread can start there. soul/crewRules/notes seed SOUL.md, CREW.md and NOTES.md
// (empty values fall back to default starters).
func (s *Server) prepareNewBotHome(ctx context.Context, botID, name, description, soul, crewRules, notes, targetID string) (string, error) {
	_, execTarget, err := s.execTargetFor(ctx, targetID)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, botHomeRequestTimeout)
	defer cancel()
	files, err := bothome.Ensure(ctx, execTarget, bothome.Spec{
		ID:          botID,
		Name:        name,
		Soul:        soul,
		Description: description,
		CrewRules:   crewRules,
		Notes:       notes,
	})
	if err != nil {
		return "", err
	}
	return files.Dir, nil
}

// botHomeContext loads bot {id}, resolves its target and makes sure its home exists (existing
// captains get theirs here or on their next turn). Writes the HTTP error and returns ok=false on failure.
func (s *Server) botHomeContext(w http.ResponseWriter, r *http.Request) (protocol.Thread, target.ExecutionTarget, bothome.Files, bool) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	bot, err := s.db.GetThread(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "bot not found")
		return protocol.Thread{}, nil, bothome.Files{}, false
	}
	if !bot.IsCaptain {
		writeError(w, http.StatusNotFound, "not_found", "bot not found")
		return protocol.Thread{}, nil, bothome.Files{}, false
	}
	_, execTarget, err := s.execTargetFor(r.Context(), bot.TargetID)
	if err != nil {
		writeTargetResolveError(w, err)
		return protocol.Thread{}, nil, bothome.Files{}, false
	}
	ctx, cancel := context.WithTimeout(r.Context(), botHomeRequestTimeout)
	defer cancel()
	files, err := bothome.Ensure(ctx, execTarget, bothome.Spec{
		ID:          bot.ID,
		Name:        bot.Title,
		Dir:         bot.BotHome,
		Description: bot.CaptainDescription,
	})
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			writeError(w, http.StatusGatewayTimeout, "bot_home_timeout", "the bot's machine did not answer in time")
			return protocol.Thread{}, nil, bothome.Files{}, false
		}
		writeError(w, http.StatusBadGateway, "bot_home_failed", err.Error())
		return protocol.Thread{}, nil, bothome.Files{}, false
	}
	if files.Dir != bot.BotHome {
		if err := s.db.SetThreadBotHome(r.Context(), bot.ID, files.Dir); err == nil {
			bot.BotHome = files.Dir
			if updated, err := s.db.GetThread(r.Context(), bot.ID); err == nil {
				s.broadcastThreadUpdated(updated)
			}
		}
	}
	return bot, execTarget, files, true
}

// noteOwnerEdit tells the coordinator the bot's files changed from outside its own session, so its
// next turn carries the new text. by is the thread id the caller says it runs in ($TON618_THREAD_ID).
func (s *Server) noteOwnerEdit(botID, by string) {
	if s.coordinator == nil || strings.TrimSpace(by) == botID {
		return
	}
	s.coordinator.NoteBotFilesEdited(botID)
}

func (s *Server) handleGetBot(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	bot, err := s.db.GetThread(r.Context(), id)
	if err != nil {
		handleDBError(w, err, "bot not found")
		return
	}
	if !bot.IsCaptain {
		writeError(w, http.StatusNotFound, "not_found", "bot not found")
		return
	}
	writeJSON(w, http.StatusOK, s.buildCaptainCard(r.Context(), bot))
}

func (s *Server) handleGetBotSoul(w http.ResponseWriter, r *http.Request) {
	bot, _, files, ok := s.botHomeContext(w, r)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, protocol.BotSoul{
		BotID:   bot.ID,
		Home:    files.Dir,
		Soul:    files.Soul,
		Starter: bothome.IsStarterSoul(files.Soul),
	})
}

func (s *Server) handlePutBotSoul(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Soul *string `json:"soul"`
		By   string  `json:"by"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if in.Soul == nil {
		writeError(w, http.StatusBadRequest, "validation_error", "soul is required")
		return
	}
	if len(*in.Soul) > 256*1024 {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "SOUL.md is limited to 256 KB")
		return
	}
	bot, execTarget, files, ok := s.botHomeContext(w, r)
	if !ok {
		return
	}
	unlock := lockBotFiles(bot.ID)
	defer unlock()
	text := *in.Soul
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	ctx, cancel := context.WithTimeout(r.Context(), botHomeRequestTimeout)
	defer cancel()
	if err := bothome.WriteFile(ctx, execTarget, files.Dir, bothome.SoulFile, text); err != nil {
		writeError(w, http.StatusBadGateway, "bot_home_failed", err.Error())
		return
	}
	s.noteOwnerEdit(bot.ID, in.By)
	writeJSON(w, http.StatusOK, protocol.BotSoul{
		BotID:   bot.ID,
		Home:    files.Dir,
		Soul:    text,
		Starter: bothome.IsStarterSoul(text),
	})
}

func (s *Server) botMemoryPayload(ctx context.Context, bot protocol.Thread, execTarget target.ExecutionTarget, home, memory string) protocol.BotMemory {
	out := protocol.BotMemory{
		BotID:     bot.ID,
		Home:      home,
		Memory:    memory,
		LineCount: bothome.CountMemoryLines(memory),
		LineCap:   bothome.MemoryLineCap,
		Notes:     []protocol.BotMemoryNote{},
	}
	notes, err := bothome.ListNotes(ctx, execTarget, home)
	if err != nil {
		log.Printf("bots: list memory notes for %s: %v", bot.ID, err)
		return out
	}
	for _, n := range notes {
		out.Notes = append(out.Notes, protocol.BotMemoryNote{
			Name:      n.Name,
			Path:      n.Path,
			Size:      n.Size,
			Content:   n.Content,
			Truncated: n.Truncated,
		})
	}
	return out
}

func (s *Server) handleGetBotMemory(w http.ResponseWriter, r *http.Request) {
	bot, execTarget, files, ok := s.botHomeContext(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), botHomeRequestTimeout)
	defer cancel()
	writeJSON(w, http.StatusOK, s.botMemoryPayload(ctx, bot, execTarget, files.Dir, files.Memory))
}

func (s *Server) handleAddBotMemory(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Fact string `json:"fact"`
		Date string `json:"date"`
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
		writeError(w, http.StatusBadRequest, "validation_error", "a fact is one line; put longer notes in memory/<topic>.md")
		return
	}
	date := strings.TrimSpace(in.Date)
	if date == "" {
		date = time.Now().Format("2006-01-02")
	} else if _, err := time.Parse("2006-01-02", date); err != nil {
		writeError(w, http.StatusBadRequest, "validation_error", "date must be YYYY-MM-DD")
		return
	}
	bot, execTarget, files, ok := s.botHomeContext(w, r)
	if !ok {
		return
	}
	unlock := lockBotFiles(bot.ID)
	defer unlock()
	ctx, cancel := context.WithTimeout(r.Context(), botHomeRequestTimeout)
	defer cancel()
	// Re-read under the lock: Ensure's copy may predate another writer.
	current, _, err := bothome.ReadFile(ctx, execTarget, files.Dir, bothome.MemoryFile)
	if err != nil {
		writeError(w, http.StatusBadGateway, "bot_home_failed", err.Error())
		return
	}
	next, added := bothome.AddMemoryFact(current, fact, date)
	if added {
		if err := bothome.WriteFile(ctx, execTarget, files.Dir, bothome.MemoryFile, next); err != nil {
			writeError(w, http.StatusBadGateway, "bot_home_failed", err.Error())
			return
		}
		s.noteOwnerEdit(bot.ID, in.By)
	}
	out := s.botMemoryPayload(ctx, bot, execTarget, files.Dir, next)
	out.Added = &added
	status := http.StatusOK
	if added {
		status = http.StatusCreated
	}
	writeJSON(w, status, out)
}

func writeBotFileError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, bothome.ErrInvalidPath), errors.Is(err, bothome.ErrInvalidDir):
		writeError(w, http.StatusBadRequest, "validation_error", err.Error())
	case errors.Is(err, bothome.ErrReadOnlyFile):
		writeError(w, http.StatusForbidden, "read_only_file", err.Error())
	case errors.Is(err, bothome.ErrSymlinkRejected):
		writeError(w, http.StatusForbidden, "symlink_rejected", err.Error())
	case errors.Is(err, bothome.ErrFileTooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", err.Error())
	case errors.Is(err, context.DeadlineExceeded):
		writeError(w, http.StatusGatewayTimeout, "bot_home_timeout", "the bot's machine did not answer in time")
	default:
		writeError(w, http.StatusBadGateway, "bot_home_failed", err.Error())
	}
}

// archiveBotCrew archives a deleted bot's crew threads. They keep their captain_id: bots manage
// their own sessions, so a deleted bot's crew stay out of the owner's thread list instead of
// being dumped into it (the archive still lists them).
func (s *Server) archiveBotCrew(ctx context.Context, workspaceID, botID string) error {
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	if s.coordinator != nil {
		crew, err := s.db.ListThreads(ctx, db.ThreadFilter{WorkspaceID: workspaceID, CaptainID: botID, Limit: 500})
		if err == nil {
			for _, th := range crew {
				if s.coordinator.IsTurnActive(th.ID) {
					_ = s.coordinator.CancelTurn(ctx, th.ID)
				}
			}
		}
	}
	archived, err := s.db.ArchiveCrew(ctx, workspaceID, botID)
	if err != nil {
		return err
	}
	for _, th := range archived {
		s.broadcastThreadUpdated(th)
	}
	return nil
}

// releaseBotCrew detaches every crew thread from a bot (captain_id cleared), handing them to the
// owner; used when a bot is demoted to a plain thread.
func (s *Server) releaseBotCrew(ctx context.Context, workspaceID, botID string) {
	if workspaceID == "" {
		workspaceID = s.workspaceID
	}
	crew, err := s.db.ListThreads(ctx, db.ThreadFilter{
		WorkspaceID:     workspaceID,
		CaptainID:       botID,
		IncludeArchived: true,
		Limit:           500,
	})
	if err != nil {
		return
	}
	for _, th := range crew {
		if updated, err := s.db.SetThreadCaptain(ctx, th.ID, ""); err == nil {
			s.broadcastThreadUpdated(updated)
		}
	}
}

func (s *Server) handleListBotFiles(w http.ResponseWriter, r *http.Request) {
	bot, execTarget, files, ok := s.botHomeContext(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), botHomeRequestTimeout)
	defer cancel()
	wsFiles, err := bothome.ListWorkspaceFiles(ctx, execTarget, files.Dir)
	if err != nil {
		writeBotFileError(w, err)
		return
	}
	entries := make([]protocol.BotFileEntry, 0, len(wsFiles))
	for _, f := range wsFiles {
		entries = append(entries, protocol.BotFileEntry{
			Path:       f.Path,
			Name:       f.Name,
			Category:   protocol.BotFileCategory(f.Category),
			Size:       f.Size,
			ModifiedAt: f.ModifiedAt,
			Excerpt:    f.Excerpt,
			Editable:   f.Editable,
		})
	}
	writeJSON(w, http.StatusOK, protocol.BotFilesResponse{
		BotID: bot.ID,
		Home:  files.Dir,
		Files: entries,
	})
}

func (s *Server) handleGetBotFile(w http.ResponseWriter, r *http.Request) {
	rel := strings.TrimSpace(r.URL.Query().Get("path"))
	if rel == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "path is required")
		return
	}
	cleanRel, err := bothome.ValidateRelPath(rel, false)
	if err != nil {
		writeBotFileError(w, err)
		return
	}
	bot, execTarget, files, ok := s.botHomeContext(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), botHomeRequestTimeout)
	defer cancel()
	content, size, truncated, found, err := bothome.ReadWorkspaceFile(ctx, execTarget, files.Dir, cleanRel)
	if err != nil {
		writeBotFileError(w, err)
		return
	}
	if !found {
		writeError(w, http.StatusNotFound, "not_found", "file not found")
		return
	}
	editable := !strings.EqualFold(cleanRel, bothome.AgentsFile) && !strings.EqualFold(cleanRel, bothome.ClaudeFile)
	writeJSON(w, http.StatusOK, protocol.BotFileContent{
		BotID:     bot.ID,
		Home:      files.Dir,
		Path:      cleanRel,
		Content:   content,
		Size:      size,
		Truncated: truncated,
		Editable:  editable,
	})
}

func (s *Server) handlePutBotFile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Path    string  `json:"path"`
		Content *string `json:"content"`
		By      string  `json:"by"`
	}
	if err := decodeJSON(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid_json", err.Error())
		return
	}
	if strings.TrimSpace(in.Path) == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "path is required")
		return
	}
	if in.Content == nil {
		writeError(w, http.StatusBadRequest, "validation_error", "content is required")
		return
	}
	cleanRel, err := bothome.ValidateRelPath(in.Path, true)
	if err != nil {
		writeBotFileError(w, err)
		return
	}
	if len(*in.Content) > bothome.MaxWorkspaceFileBytes {
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", bothome.ErrFileTooLarge.Error())
		return
	}
	bot, execTarget, files, ok := s.botHomeContext(w, r)
	if !ok {
		return
	}
	unlock := lockBotFiles(bot.ID)
	defer unlock()
	ctx, cancel := context.WithTimeout(r.Context(), botHomeRequestTimeout)
	defer cancel()
	if err := bothome.WriteWorkspaceFile(ctx, execTarget, files.Dir, cleanRel, *in.Content); err != nil {
		writeBotFileError(w, err)
		return
	}
	s.noteOwnerEdit(bot.ID, in.By)
	writeJSON(w, http.StatusOK, protocol.BotFileContent{
		BotID:    bot.ID,
		Home:     files.Dir,
		Path:     cleanRel,
		Content:  *in.Content,
		Size:     len(*in.Content),
		Editable: true,
	})
}

func (s *Server) handleDeleteBot(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(chi.URLParam(r, "id"))
	ctx := r.Context()
	bot, err := s.db.GetThread(ctx, id)
	if err != nil {
		handleDBError(w, err, "bot not found")
		return
	}
	if !bot.IsCaptain {
		writeError(w, http.StatusNotFound, "not_found", "bot not found")
		return
	}
	if s.coordinator != nil && s.coordinator.IsTurnActive(id) {
		_ = s.coordinator.CancelTurn(ctx, id)
	}
	if err := s.archiveBotCrew(ctx, bot.WorkspaceID, bot.ID); err != nil {
		handleDBError(w, err, "archive crew failed")
		return
	}
	if err := s.db.DeleteThread(ctx, bot.ID); err != nil {
		handleDBError(w, err, "bot not found")
		return
	}
	if s.realtimeHub != nil {
		s.realtimeHub.BroadcastWorkspaceEvent(protocol.WorkspaceEvent{
			Type:     "thread.deleted",
			ThreadID: bot.ID,
		})
	}
	w.WriteHeader(http.StatusNoContent)
}
