package api

import (
	"context"
	"log"
	"net/http"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/auth"
	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/drive"
	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// saveOwnerAttachmentsToDrive mirrors human-pasted/uploaded images and files sent into a Captain
// thread (including Workstreams) into Captain Drive under `owner/YYYY-MM-DD/<name>` (TON-239).
//
// Blob-backed attachments reuse the exact content-addressed blob already stored by
// POST /api/attachments/upload (zero byte copy), deduplicate by sha256, and attach `DrivePath`
// to each returned TurnAttachment while keeping inline display intact. Failures are logged and
// never block the message send.
func (s *Server) saveOwnerAttachmentsToDrive(
	ctx context.Context,
	r *http.Request,
	thread protocol.Thread,
	atts []protocol.TurnAttachment,
) []protocol.TurnAttachment {
	if len(atts) == 0 || !thread.IsCaptain || s.drive == nil || !s.drive.Ready() || s.db == nil {
		return atts
	}
	if !protocol.AutoSaveUploadsToDrive(thread) {
		return atts
	}
	// Only mirror human pastes/uploads — never agent turn tokens or local CLI calls acting as an agent.
	if auth.FromContext(r.Context()).Kind == auth.PrincipalTurn {
		return atts
	}
	if _, isAgent := s.actingThread(r); isAgent {
		return atts
	}

	author := s.driveAuthorFromRequest(r)
	author.ThreadID = thread.ID

	out := append([]protocol.TurnAttachment(nil), atts...)
	for i := range out {
		att := out[i]
		kind := strings.ToLower(strings.TrimSpace(att.Kind))
		if kind != "image" && kind != "file" {
			continue
		}

		if blobID := strings.TrimSpace(att.BlobID); blobID != "" {
			row, err := s.db.GetUploadedAttachment(ctx, blobID)
			if err != nil {
				log.Printf("drive: auto-save lookup attachment %s for captain %s: %s", blobID, thread.ID, errkind.Of(err))
				continue
			}
			if row.WorkspaceID != thread.WorkspaceID ||
				row.ThreadID != thread.ID ||
				strings.TrimSpace(row.BlobKey) == "" ||
				strings.TrimSpace(row.SHA256) == "" {
				continue
			}
			name := strings.TrimSpace(att.Name)
			if name == "" {
				name = row.Filename
			}
			entry, _, err := s.drive.SaveOwnerBlobRef(ctx, drive.SaveOwnerBlobRefInput{
				WorkspaceID: thread.WorkspaceID,
				CaptainID:   thread.ID,
				Filename:    name,
				MimeType:    row.MimeType,
				BlobKey:     row.BlobKey,
				SHA256:      row.SHA256,
				SizeBytes:   row.SizeBytes,
				Author:      author,
				Note:        db.UploadSavedFromChat,
			})
			if err != nil {
				log.Printf("drive: auto-save attachment %s for captain %s: %s", blobID, thread.ID, errkind.Of(err))
				continue
			}
			out[i].DrivePath = entry.Path
			continue
		}

		// Inline data-URL image fallback (e.g. direct API clients or turn edits without blobId).
		if kind == "image" && strings.HasPrefix(strings.TrimSpace(att.DataURL), "data:") {
			decoded, err := harness.DecodeImageAttachment(att)
			if err != nil || len(decoded.Bytes) == 0 {
				continue
			}
			name := strings.TrimSpace(att.Name)
			if name == "" {
				name = "image" + harness.AllowedImageMimeTypes[decoded.MimeType]
			}
			entry, _, err := s.drive.SaveOwnerBytes(ctx, drive.SaveOwnerBytesInput{
				WorkspaceID: thread.WorkspaceID,
				CaptainID:   thread.ID,
				Filename:    name,
				MimeType:    decoded.MimeType,
				Data:        decoded.Bytes,
				Author:      author,
				Note:        db.UploadSavedFromChat,
			})
			if err != nil {
				log.Printf("drive: auto-save inline image %s for captain %s: %s", att.ID, thread.ID, errkind.Of(err))
				continue
			}
			out[i].DrivePath = entry.Path
		}
	}
	return out
}
