package api

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/bothome"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/memory"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const memoryHomeIOShortTimeout = 5 * time.Second

func memoryUpdatedEvent(bot protocol.Thread) (protocol.WorkspaceEvent, bool) {
	if bot.WorkspaceID == "" || bot.ID == "" {
		return protocol.WorkspaceEvent{}, false
	}
	ev := protocol.WorkspaceEvent{
		WorkspaceID: bot.WorkspaceID,
		Type:        protocol.MemoryUpdatedEvent,
		ThreadID:    bot.ID,
		TS:          time.Now().UTC().Format(time.RFC3339Nano),
	}
	if bot.Visibility == "private" {
		audience := protocol.ThreadAudience(bot)
		if len(audience) == 0 {
			return protocol.WorkspaceEvent{}, false // fail closed
		}
		ev.OnlyUserIDs = audience
	}
	return ev, true
}

func (s *Server) broadcastMemoryUpdated(bot protocol.Thread) {
	if s.realtimeHub == nil {
		return
	}
	if ev, ok := memoryUpdatedEvent(bot); ok {
		s.realtimeHub.BroadcastWorkspaceEvent(ev)
	}
}

// loadMemoryBot resolves captain {id} (UUID or TH-n code) and enforces Captain/Workstream memory ACLs:
//   - humans: canAccessThread for reads (404 on miss/private), canWriteThread for writes (403 read_only);
//   - turn tokens: own captain, its integration threads, or its crew whose readers are a subset of
//     the captain's readers (drive.CanShareCaptainDrive). Private captain memory never leaks.
func (s *Server) loadMemoryBot(w http.ResponseWriter, r *http.Request, write bool) (protocol.Thread, bool, bool) {
	if s.db == nil {
		writeError(w, http.StatusServiceUnavailable, "db_unavailable", "database is not configured")
		return protocol.Thread{}, false, false
	}
	ref := strings.TrimSpace(chi.URLParam(r, "id"))
	if ref == "" {
		writeError(w, http.StatusBadRequest, "validation_error", "captain id is required")
		return protocol.Thread{}, false, false
	}
	wsID := s.callerWorkspaceID(r)
	bot, err := s.db.GetThreadByIDOrCode(r.Context(), wsID, ref)
	if err != nil {
		handleDBError(w, err, "captain not found")
		return protocol.Thread{}, false, false
	}
	p := auth.FromContext(r.Context())
	if !bot.IsCaptain || !s.inCallerWorkspace(p, bot.WorkspaceID) {
		writeError(w, http.StatusNotFound, "not_found", "captain not found")
		return protocol.Thread{}, false, false
	}
	if p.Kind == auth.PrincipalTurn {
		owns := s.turnThreadOwnsCaptainDrive(r, bot)
		if write {
			if !owns {
				s.auditDenied(r, p, "turn token writing captain memory "+bot.ID)
				writeError(w, http.StatusForbidden, "forbidden", "agents may only write to their own captain's memory")
				return protocol.Thread{}, false, false
			}
			if !s.requireBotDeviceUsable(w, r, bot) {
				return protocol.Thread{}, false, false
			}
			return bot, true, true
		}
		if owns {
			if !s.requireBotDeviceUsable(w, r, bot) {
				return protocol.Thread{}, false, false
			}
			return bot, true, true
		}
		own, ok := s.effectiveDriveCallerThread(r.Context(), p.ThreadID)
		if !ok || !drive.CanShareCaptainDrive(own, bot) || !s.canAccessThread(p, bot) {
			writeError(w, http.StatusNotFound, "not_found", "captain not found")
			return protocol.Thread{}, false, false
		}
		if !s.requireBotDeviceUsable(w, r, bot) {
			return protocol.Thread{}, false, false
		}
		return bot, false, true
	}
	if !s.canAccessThread(p, bot) {
		writeError(w, http.StatusNotFound, "not_found", "captain not found")
		return protocol.Thread{}, false, false
	}
	if !s.requireBotDeviceUsable(w, r, bot) {
		return protocol.Thread{}, false, false
	}
	canEdit := s.canWriteThread(r.Context(), writerPrincipal(r), bot)
	if !canEdit {
		if acting, ok := s.actingThread(r); ok && (acting.ID == bot.ID || ((acting.CaptainID == bot.ID || acting.IntegrationBotID == bot.ID) && drive.CanShareCaptainDrive(acting, bot))) {
			canEdit = true
		}
	}
	if write && !canEdit {
		writeReadOnly(w)
		return protocol.Thread{}, false, false
	}
	return bot, canEdit, true
}

type memoryAuthor struct {
	source         protocol.CaptainMemorySource
	sourceThreadID string
	authorUserID   string
	authorName     string
}

func (s *Server) memoryAuthorFromRequest(r *http.Request) memoryAuthor {
	p := auth.FromContext(r.Context())
	if p.Kind == auth.PrincipalTurn && p.ThreadID != "" {
		// Always preserve the real token thread ID (never collapse a side thread to its parent)
		// so side threads get accurate provenance and cannot impersonate parent-authored entries.
		tid := p.ThreadID
		name := p.ThreadID
		if s.db != nil {
			if own, err := s.db.GetThread(r.Context(), p.ThreadID); err == nil {
				if code := strings.TrimSpace(own.Code); code != "" {
					name = code
				} else if title := strings.TrimSpace(own.Title); title != "" {
					name = title
				}
			}
		}
		return memoryAuthor{
			source:         protocol.MemorySourceAgent,
			sourceThreadID: tid,
			authorName:     name,
		}
	}
	if acting, ok := s.actingThread(r); ok {
		name := strings.TrimSpace(acting.Code)
		if name == "" {
			name = strings.TrimSpace(acting.Title)
		}
		if name == "" {
			name = acting.ID
		}
		return memoryAuthor{
			source:         protocol.MemorySourceAgent,
			sourceThreadID: acting.ID,
			authorName:     name,
		}
	}
	uid := s.callerUserID(r)
	name := ""
	if uid != "" && s.db != nil {
		if u, err := s.db.GetUser(r.Context(), uid); err == nil {
			name = strings.TrimSpace(u.Name)
			if name == "" {
				name = strings.TrimSpace(u.Email)
			}
		}
	}
	if name == "" {
		name = "Owner"
	}
	return memoryAuthor{
		source:       protocol.MemorySourcePerson,
		authorUserID: uid,
		authorName:   name,
	}
}

// enforceTurnTokenEntryOwnership ensures agent turns (both turn tokens and local-mode acting
// agent threads) may add entries and edit/delete only entries authored by their own real thread ID
// (never collapsing side threads onto their parent captain) — never entries created by humans,
// imports, or other threads.
func (s *Server) enforceTurnTokenEntryOwnership(w http.ResponseWriter, r *http.Request, entry protocol.CaptainMemory, action string) bool {
	p := auth.FromContext(r.Context())
	var callerThreadID string
	switch {
	case p.Kind == auth.PrincipalTurn:
		callerThreadID = p.ThreadID
	default:
		acting, isAgent := s.actingThread(r)
		if !isAgent {
			return true
		}
		callerThreadID = acting.ID
	}
	if entry.Source == protocol.MemorySourceAgent && entry.SourceThreadID != "" && entry.SourceThreadID == callerThreadID {
		return true
	}
	s.auditDenied(r, p, "agent "+action+" memory entry "+entry.ID+" owned by "+string(entry.Source)+"/"+entry.SourceThreadID)
	writeError(w, http.StatusForbidden, "forbidden", "agents may only "+action+" memory entries they created")
	return false
}

func (s *Server) botDeviceUsableFromContext(ctx context.Context, bot protocol.Thread) bool {
	return s.threadDeviceUsableBy(ctx, auth.FromContext(ctx), bot)
}

// ensureCaptainMemoryImported imports a captain's pre-existing MEMORY.md into Postgres once on
// first read. When legacyHint is provided (non-nil), it is used directly instead of probing the target.
func (s *Server) ensureCaptainMemoryImported(ctx context.Context, bot protocol.Thread, legacyHint *string) {
	if s.db == nil {
		return
	}
	imported, err := s.db.HasImportedCaptainMemory(ctx, bot.ID)
	if err != nil || imported {
		return
	}

	unlock := lockBotFiles(bot.ID)
	defer unlock()

	if imported, err = s.db.HasImportedCaptainMemory(ctx, bot.ID); err != nil || imported {
		return
	}

	var (
		raw        string
		haveSource bool
	)
	switch {
	case legacyHint != nil:
		raw = *legacyHint
		haveSource = true
	case db.IsCloudTargetID(bot.TargetID):
		if snap, found, serr := s.db.GetBotHomeSnapshot(ctx, bot.ID); serr == nil {
			if found {
				raw = snap.Memory
			}
			haveSource = true
		}
	default:
		if strings.TrimSpace(bot.BotHome) == "" {
			haveSource = true
		} else if s.botDeviceUsableFromContext(ctx, bot) {
			if _, execTarget, terr := s.execTargetFor(ctx, bot.TargetID); terr == nil {
				readCtx, cancel := context.WithTimeout(ctx, memoryHomeIOShortTimeout)
				content, _, rerr := bothome.ReadFile(readCtx, execTarget, bot.BotHome, bothome.MemoryFile)
				cancel()
				if rerr == nil {
					raw = content
					haveSource = true
				}
			}
		}
	}

	if !haveSource {
		return
	}

	parsed := memory.ParseLegacyMemoryMD(raw)
	items := make([]db.CaptainMemoryImportItem, 0, len(parsed))
	for _, line := range parsed {
		items = append(items, db.CaptainMemoryImportItem{
			Kind:        line.Kind,
			Text:        line.Text,
			Pinned:      line.Pinned,
			CreatedAt:   line.CreatedAt,
			Fingerprint: line.Fingerprint,
		})
	}
	if _, err := s.db.ImportCaptainMemories(ctx, bot.WorkspaceID, bot.ID, bothome.Hash(raw), items); err != nil {
		log.Printf("memory: import legacy MEMORY.md for %s: %s", bot.ID, errkind.Of(err))
	}
}

// loadCaptainMemoryForPreamble is wired into Coordinator.SetCaptainMemoryProvider so captain and
// integration turns always inject durable Postgres memory (importing legacy MEMORY.md on first read).
func (s *Server) loadCaptainMemoryForPreamble(ctx context.Context, bot protocol.Thread, legacyMemoryMD *string) ([]protocol.CaptainMemory, int, bool, error) {
	if s.db == nil {
		return nil, 0, false, nil
	}
	if legacyMemoryMD != nil { // else the file wasn't read, and the import waits for a turn or a request that can read it
		s.ensureCaptainMemoryImported(ctx, bot, legacyMemoryMD)
	}
	entries, counts, err := s.db.ListCaptainMemories(ctx, db.CaptainMemoryFilter{
		CaptainID:       bot.ID,
		IncludeArchived: false,
		Limit:           200,
	})
	if err != nil {
		return nil, 0, false, err
	}
	return entries, counts.Active, true, nil
}

// mirrorCaptainMemoryToHome serializes DB read + mirror write per captain across all active entries
// so concurrent mutations cannot overwrite newer state with a stale read and >500-entry captains
// never suffer silent truncation in MEMORY.md or Cloud home snapshots. A memory that isn't imported yet
// is only in that file or snapshot, so it stays as it is; the first change after the import writes all of it.
func (s *Server) mirrorCaptainMemoryToHome(ctx context.Context, bot protocol.Thread, byThreadID string) string {
	unlock := lockBotFiles(bot.ID)
	entries, err := s.db.ListAllActiveCaptainMemories(ctx, bot.ID)
	if err != nil {
		unlock()
		log.Printf("memory: list for mirror %s: %s", bot.ID, errkind.Of(err))
		return ""
	}
	rendered := memory.RenderMirrorMarkdown(entries)

	if imported, err := s.db.HasImportedCaptainMemory(ctx, bot.ID); err != nil {
		log.Printf("memory: import state for mirror %s: %s", bot.ID, errkind.Of(err))
	} else if !imported {
		log.Printf("memory: no mirror for %s: its MEMORY.md isn't imported yet", bot.ID)
	} else if db.IsCloudTargetID(bot.TargetID) {
		if err := s.db.UpdateBotHomeSnapshotMemory(ctx, bot.ID, rendered); err != nil {
			log.Printf("memory: update cloud home snapshot %s: %s", bot.ID, errkind.Of(err))
		}
	} else if strings.TrimSpace(bot.BotHome) != "" && s.botDeviceUsableFromContext(ctx, bot) {
		if _, execTarget, terr := s.execTargetFor(ctx, bot.TargetID); terr == nil {
			writeCtx, cancel := context.WithTimeout(ctx, memoryHomeIOShortTimeout)
			werr := bothome.WriteFile(writeCtx, execTarget, bot.BotHome, bothome.MemoryFile, rendered)
			cancel()
			if werr != nil {
				log.Printf("memory: mirror MEMORY.md for %s: %s", bot.ID, errkind.Of(werr))
			}
		}
	}
	unlock()

	s.noteOwnerEdit(bot.ID, byThreadID)
	s.broadcastMemoryUpdated(bot)
	return rendered
}

func (s *Server) buildLegacyBotMemoryResponse(ctx context.Context, bot protocol.Thread, rendered string) protocol.BotMemory {
	home := bot.BotHome
	var execTarget target.ExecutionTarget
	if !db.IsCloudTargetID(bot.TargetID) && strings.TrimSpace(home) != "" && s.botDeviceUsableFromContext(ctx, bot) {
		if _, tgt, terr := s.execTargetFor(ctx, bot.TargetID); terr == nil {
			execTarget = tgt
		}
	}
	ioCtx, cancel := context.WithTimeout(ctx, memoryHomeIOShortTimeout)
	defer cancel()
	if execTarget != nil {
		return s.botMemoryPayload(ioCtx, bot, execTarget, home, rendered)
	}
	return protocol.BotMemory{
		BotID:     bot.ID,
		Home:      home,
		Memory:    rendered,
		LineCount: bothome.CountMemoryLines(rendered),
		LineCap:   bothome.MemoryLineCap,
		Notes:     []protocol.BotMemoryNote{},
	}
}
