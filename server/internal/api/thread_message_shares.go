package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// An agent hands things over with its message (TON-428): files of its captain's Drive, and messages of a thread. The
// message stores references only (harness.QuoteRef, DriveRef). People and agents read the source itself, so a change
// of who may read it counts at once, also for old messages.

// messageShares is what a message names. Quotes are refs of `ton threads chat`, "<thread>:<ref>" or a ref of the
// sender's own chat.
type messageShares struct {
	Drive  []string `json:"drive,omitempty"`
	Quotes []string `json:"quotes,omitempty"`
}

func (m messageShares) empty() bool { return len(m.Drive) == 0 && len(m.Quotes) == 0 }

// shareError is a mistake in the request, told as it is.
type shareError struct{ message string }

func (e shareError) Error() string { return e.message }

// prepareShares makes the references for target, which may not be stored yet (a new crew). All or nothing.
func (s *Server) prepareShares(r *http.Request, sender, target protocol.Thread, in messageShares) ([]protocol.TurnAttachment, error) {
	ctx := r.Context()
	var atts []protocol.TurnAttachment
	if len(in.Drive) > 0 {
		captain, err := s.captainOf(ctx, sender)
		if err != nil {
			return nil, err
		}
		if s.drive == nil || !s.drive.Ready() || !canShareChat(target, captain) {
			return nil, shareError{"this thread may not get files of that Drive: more people can see the thread than the Drive"}
		}
		for _, path := range in.Drive {
			stat, err := s.drive.Stat(ctx, captain.ID, strings.TrimSpace(path))
			if err != nil || stat.Entry.Kind != protocol.DriveEntryKindFile {
				return nil, shareError{fmt.Sprintf("no file %q in the Drive of %s", path, captain.Code)}
			}
			atts = append(atts, harness.DriveRef(captain.ID, stat.Entry.ID, stat.Entry.Version))
		}
	}
	for _, quote := range in.Quotes {
		from, m, err := s.quotedMessage(r, sender, quote)
		if err != nil {
			return nil, err
		}
		if !canShareChat(target, from) {
			return nil, shareError{fmt.Sprintf("more people can see the receiving thread than %s: that message can't be quoted there", from.Code)}
		}
		atts = append(atts, harness.QuoteRef(from.ID, m.Ref))
	}
	return atts, nil
}

// quotedMessage reads "<thread>:<ref>", or a ref of the sender's own chat. The sender must be able to see that thread.
func (s *Server) quotedMessage(r *http.Request, sender protocol.Thread, quote string) (protocol.Thread, protocol.ChatMessage, error) {
	quote = strings.TrimSpace(quote)
	from, ref := sender, quote
	if name, rest, ok := strings.Cut(quote, ":"); ok {
		th, err := s.db.GetThreadByIDOrCode(r.Context(), sender.WorkspaceID, name)
		if err != nil || !s.threadRefAccessible(r, th.ID) {
			return protocol.Thread{}, protocol.ChatMessage{}, shareError{fmt.Sprintf("no thread %q to quote from", name)}
		}
		from, ref = th, rest
	}
	m, err := s.chatMessage(r.Context(), from, ref)
	if errors.Is(err, db.ErrNotFound) {
		name := firstNonEmptyStr(from.Code, from.ID)
		err = shareError{fmt.Sprintf("no message %q in %s: see `ton threads chat %s`", ref, name, name)}
	}
	return from, m, err
}

// chatMessage is one message of a thread, by its ref.
func (s *Server) chatMessage(ctx context.Context, th protocol.Thread, ref string) (protocol.ChatMessage, error) {
	turnID, _, _ := strings.Cut(ref, "/")
	chat, err := s.db.ThreadChat(ctx, th, db.ChatQuery{Turns: 1, TurnID: turnID})
	if err != nil {
		return protocol.ChatMessage{}, err
	}
	for _, m := range chat.Messages {
		if m.Ref == ref {
			return m, nil
		}
	}
	return protocol.ChatMessage{}, db.ErrNotFound
}

// captainOf is the captain whose Drive a thread uses: itself, or the captain it works for. The person the thread acts
// for must be able to read it.
func (s *Server) captainOf(ctx context.Context, th protocol.Thread) (protocol.Thread, error) {
	if th.IsCaptain {
		return th, nil
	}
	captain, err := s.db.GetThread(ctx, firstNonEmptyStr(th.CaptainID, th.IntegrationBotID))
	if err != nil || !captain.IsCaptain || !drive.CanShareCaptainDrive(th, captain) || !s.canAccessThread(auth.FromContext(ctx), captain) {
		return protocol.Thread{}, shareError{"this thread has no captain whose Drive it could share"}
	}
	return captain, nil
}

func writeShareError(w http.ResponseWriter, err error) {
	var mistake shareError
	if errors.As(err, &mistake) {
		writeError(w, http.StatusBadRequest, "invalid_share", mistake.message)
		return
	}
	handleDBError(w, err, "could not hand that over")
}

// sharesForNewCrew is prepareShares for a crew that is about to be created. The one who shares is the agent that
// creates it, else the captain it is created for.
func (s *Server) sharesForNewCrew(w http.ResponseWriter, r *http.Request, captain *protocol.Thread, crew protocol.Thread, in messageShares, atts []protocol.TurnAttachment) ([]protocol.TurnAttachment, bool) {
	if in.empty() {
		return nil, true
	}
	sender, isAgent := s.steerAgentThread(r)
	if !isAgent && captain != nil {
		sender = *captain
	}
	if sender.ID == "" {
		writeShareError(w, shareError{"only a captain or its crew can hand over Drive files or messages"})
		return nil, false
	}
	shared, err := s.prepareShares(r, sender, crew, in)
	if err == nil {
		if verr := harness.ValidateAttachments(append(append([]protocol.TurnAttachment(nil), atts...), shared...)); verr != nil {
			err = shareError{verr.Error()}
		}
	}
	if err != nil {
		writeShareError(w, err)
		return nil, false
	}
	return shared, true
}

// handleGetDriveEntryByID is one version of a Drive file by the id a message holds, with the rule of the Drive for
// whoever asks now. A moved file keeps its id; a deleted one is not found.
// Route: GET /api/drive/{captainId}/by-id/{entryId}?v=
func (s *Server) handleGetDriveEntryByID(w http.ResponseWriter, r *http.Request) {
	bot, ok := s.loadDriveBot(w, r, false)
	if !ok {
		return
	}
	version, _ := strconv.Atoi(r.URL.Query().Get("v"))
	entry, err := s.db.GetDriveEntryByID(r.Context(), bot.ID, chi.URLParam(r, "entryId"))
	var meta drive.FileMeta
	if err == nil {
		meta, err = s.drive.LookupFileMeta(r.Context(), bot.ID, entry.Path, max(version, 0))
	}
	if err != nil {
		writeDriveError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, protocol.SharedDriveFile{CaptainID: bot.ID, EntryID: entry.ID, Path: meta.Path, Name: meta.Name, Version: meta.Version,
		MimeType: meta.MimeType, SizeBytes: meta.SizeBytes, URL: drive.VersionContentURLWithSHA(bot.ID, meta.Path, meta.Version, meta.SHA256)})
}
