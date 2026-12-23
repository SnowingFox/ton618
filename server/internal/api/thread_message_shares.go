package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/blobstore"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// An agent hands things over with its message (TON-428): files of its captain's Drive, and messages of a thread with
// everything on them. The receiving thread gets attachments of its own, on the stored bytes, so they show in its chat
// and reach its agent like an upload does.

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

const maxQuotedBytes = 2 << 20

// prepareShares adds the shares of sender to body and makes their attachments for target, which may not be stored yet
// (a new crew). All or nothing. bindShares gives the attachments to the stored thread.
func (s *Server) prepareShares(r *http.Request, sender, target protocol.Thread, in messageShares, body string) (string, []protocol.TurnAttachment, error) {
	if in.empty() {
		return body, nil, nil
	}
	if s.blobs == nil {
		return "", nil, shareError{"attachment storage is not configured"}
	}
	ctx := r.Context()
	_, userID := s.machineWorkspace(r)
	var atts []protocol.TurnAttachment
	add := func(name, mimeType, blobKey, sha, drivePath string, size int64) error {
		kind, err := inferAttachmentKind("", mimeType, size)
		if err != nil {
			return shareError{err.Error()}
		}
		att, err := s.attachStoredBlob(ctx, target, userID, kind, name, mimeType, blobKey, sha, size)
		if err == nil {
			att.DrivePath = drivePath
			atts = append(atts, att)
		}
		return err
	}
	if len(in.Drive) > 0 {
		captain, err := s.captainOf(ctx, sender)
		if err != nil {
			return "", nil, err
		}
		if s.drive == nil || !s.drive.Ready() || !drive.CanShareCaptainDrive(target, captain) {
			return "", nil, shareError{"this thread may not get files of that Drive: more people can see the thread than the Drive"}
		}
		for _, path := range in.Drive {
			meta, err := s.drive.LookupFileMeta(ctx, captain.ID, strings.TrimSpace(path), 0)
			if err != nil {
				return "", nil, shareError{fmt.Sprintf("no file %q in the Drive of %s", path, captain.Code)}
			}
			if err := add(meta.Name, meta.MimeType, meta.BlobKey, meta.SHA256, meta.Path, meta.SizeBytes); err != nil {
				return "", nil, err
			}
		}
	}
	for _, quote := range in.Quotes {
		from, m, err := s.quotedMessage(r, sender, quote)
		if err != nil {
			return "", nil, err
		}
		if !canShareChat(target, from) {
			return "", nil, shareError{fmt.Sprintf("more people can see the receiving thread than %s: that message can't be quoted there", from.Code)}
		}
		body = strings.TrimSpace(body + "\n\n" + quoteText(from, m))
		if long := strings.TrimSpace(m.Text); len(long) > inlineQuoteBytes {
			att, err := s.attachText(ctx, target, userID, "message-"+firstNonEmptyStr(from.Code, "thread")+"-"+shortRef(m.Ref)+".txt", long)
			if err != nil {
				return "", nil, err
			}
			atts = append(atts, att)
		}
		for _, a := range m.Attachments {
			if harness.IsEntityMention(a.Kind) {
				atts = append(atts, a)
				continue
			}
			row, err := s.db.GetThreadUploadedAttachment(ctx, from.ID, firstNonEmptyStr(a.BlobID, a.ID))
			if errors.Is(err, db.ErrNotFound) {
				row, err = s.db.GetThreadUploadedAttachment(ctx, from.ID, a.ID)
			}
			if errors.Is(err, db.ErrNotFound) {
				body += fmt.Sprintf("\n(%s of that message is not stored as a file: `ton threads chat %s --ref %s`)", firstNonEmptyStr(a.Name, a.Kind), from.Code, m.Ref)
				continue
			}
			if err != nil {
				return "", nil, err
			}
			if err := add(firstNonEmptyStr(a.Name, row.Filename), row.MimeType, row.BlobKey, row.SHA256, "", row.SizeBytes); err != nil {
				return "", nil, err
			}
			atts[len(atts)-1].DrivePath = a.DrivePath
		}
	}
	return body, atts, nil
}

func (s *Server) bindShares(ctx context.Context, threadID string, atts []protocol.TurnAttachment) error {
	for i, a := range atts {
		if a.BlobID == "" {
			continue // a mention
		}
		if err := s.db.MarkUploadedAttachmentAttached(ctx, a.BlobID, threadID); err != nil {
			return err
		}
		if a.Kind == "image" {
			atts[i].DataURL = "/api/threads/" + url.PathEscape(threadID) + "/attachments/" + url.PathEscape(a.ID)
		}
	}
	return nil
}

// inlineQuoteBytes is how much of a quoted message stands in the text; a longer one is attached in full.
const inlineQuoteBytes = 4000

func quoteText(from protocol.Thread, m protocol.ChatMessage) string {
	who := map[string]string{"person": "a person", "self": "the thread itself", "thread": "another thread", "system": "ton618"}[m.From]
	text := strings.TrimSpace(m.Text)
	note := ""
	if len(text) > inlineQuoteBytes {
		text = strings.ToValidUTF8(text[:inlineQuoteBytes], "") + " …"
		note = ", cut here and attached in full"
	}
	// The chat draws it as a card (packages/views/thread/quoted-message.tsx reads this line).
	return fmt.Sprintf("[quoted from the chat of %s, written by %s%s · ref %s]\n> %s", firstNonEmptyStr(from.Code, from.ID), who, note, m.Ref, strings.ReplaceAll(text, "\n", "\n> "))
}

func shortRef(ref string) string {
	return strings.NewReplacer("/", "-").Replace(ref[:min(8, len(ref))])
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
	turnID, _, _ := strings.Cut(ref, "/")
	chat, err := s.db.ThreadChat(r.Context(), from, db.ChatQuery{Turns: 1, TurnID: turnID})
	if err != nil && !errors.Is(err, db.ErrNotFound) {
		return protocol.Thread{}, protocol.ChatMessage{}, err
	}
	for _, m := range chat.Messages {
		if m.Ref == ref {
			return from, m, nil
		}
	}
	return protocol.Thread{}, protocol.ChatMessage{}, shareError{fmt.Sprintf("no message %q in %s: see `ton threads chat %s`", ref, firstNonEmptyStr(from.Code, from.ID), firstNonEmptyStr(from.Code, from.ID))}
}

// captainOf is the captain whose Drive a thread uses: itself, or the captain it works for.
func (s *Server) captainOf(ctx context.Context, th protocol.Thread) (protocol.Thread, error) {
	if th.IsCaptain {
		return th, nil
	}
	captain, err := s.db.GetThread(ctx, firstNonEmptyStr(th.CaptainID, th.IntegrationBotID))
	if err != nil || !captain.IsCaptain || !drive.CanShareCaptainDrive(th, captain) {
		return protocol.Thread{}, shareError{"this thread has no captain whose Drive it could share"}
	}
	return captain, nil
}

func (s *Server) attachText(ctx context.Context, target protocol.Thread, userID, name, text string) (protocol.TurnAttachment, error) {
	if len(text) > maxQuotedBytes {
		return protocol.TurnAttachment{}, shareError{"that message is longer than 2 MB"}
	}
	sha := sha256Hex(text)
	key := blobstore.ContentKey("attachments/"+target.WorkspaceID, sha)
	if _, err := s.blobs.Put(ctx, key, strings.NewReader(text), blobstore.WithContentType("text/plain; charset=utf-8"),
		blobstore.WithCacheControl(blobstore.ImmutableCacheControl), blobstore.WithContentLength(int64(len(text))), blobstore.WithSHA256(sha)); err != nil {
		return protocol.TurnAttachment{}, fmt.Errorf("store the quoted message: %w", err)
	}
	return s.attachStoredBlob(ctx, target, userID, "file", name, "text/plain", key, sha, int64(len(text)))
}

// attachStoredBlob gives target an attachment on bytes that are stored already.
func (s *Server) attachStoredBlob(ctx context.Context, target protocol.Thread, userID, kind, name, mimeType, blobKey, sha string, size int64) (protocol.TurnAttachment, error) {
	row, err := s.db.CreateUploadedAttachmentWithQuotaAndBlobLock(ctx, protocol.UploadedAttachment{
		ID: "att-" + uuid.NewString(), WorkspaceID: target.WorkspaceID, UserID: userID, BlobKey: blobKey, Filename: sanitizeAttachmentFilename(name),
		MimeType: mimeType, SizeBytes: size, SHA256: sha,
	}, s.attachmentWorkspaceQuotaBytes(), func(ctx context.Context, _ int64) error {
		ok, err := s.blobs.Exists(ctx, blobKey)
		if err == nil && !ok {
			err = blobstore.ErrNotFound
		}
		return err
	})
	if errors.Is(err, db.ErrAttachmentQuotaExceeded) {
		return protocol.TurnAttachment{}, shareError{"Workspace attachment storage quota exceeded"}
	}
	if err != nil {
		return protocol.TurnAttachment{}, fmt.Errorf("attach %s: %w", name, err)
	}
	return protocol.TurnAttachment{ID: row.ID, Kind: kind, Name: row.Filename, MimeType: mimeType, BlobID: row.ID, Size: &size}, nil
}

func writeShareError(w http.ResponseWriter, err error) {
	var mistake shareError
	if errors.As(err, &mistake) {
		writeError(w, http.StatusBadRequest, "invalid_share", mistake.message)
		return
	}
	handleDBError(w, err, "could not attach that")
}

// briefWithShares is prepareShares for a crew that is about to be created. The one who shares is the agent that
// creates it, else the captain it is created for.
func (s *Server) briefWithShares(w http.ResponseWriter, r *http.Request, captain *protocol.Thread, crew protocol.Thread, in messageShares, brief string, atts []protocol.TurnAttachment) (string, []protocol.TurnAttachment, bool) {
	if in.empty() {
		return brief, nil, true
	}
	sender, isAgent := s.steerAgentThread(r)
	if !isAgent && captain != nil {
		sender = *captain
	}
	if sender.ID == "" {
		writeShareError(w, shareError{"only a captain or its crew can hand over Drive files or messages"})
		return "", nil, false
	}
	brief, shared, err := s.prepareShares(r, sender, crew, in, brief)
	if err == nil {
		if verr := harness.ValidateAttachments(append(append([]protocol.TurnAttachment(nil), atts...), shared...)); verr != nil {
			err = shareError{verr.Error()}
		}
	}
	if err != nil {
		writeShareError(w, err)
		return "", nil, false
	}
	return brief, shared, true
}
