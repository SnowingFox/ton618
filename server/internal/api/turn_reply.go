package api

import (
	"context"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turnblocks"
)

const (
	maxReplySenderNameRunes = 80
	maxReplyPreviewRunes    = 240
)

// resolveTurnReplyTo validates and sanitizes a client-supplied reply reference against thread
// (TON-316):
//   - verifies replyTo.TurnID exists and belongs to thread (no cross-thread leaks),
//   - validates messageKey,
//   - derives/verifies senderName from the referenced turn and thread,
//   - collapses preview to a clean single line clamped safely on UTF-8 rune boundaries.
func (s *Server) resolveTurnReplyTo(
	ctx context.Context,
	thread protocol.Thread,
	in *protocol.TurnReplyRef,
) (*protocol.TurnReplyRef, int, string, string) {
	if in == nil {
		return nil, 0, "", ""
	}
	turnID := strings.TrimSpace(in.TurnID)
	if turnID == "" {
		return nil, http.StatusBadRequest, "invalid_reply_to", "replyTo.turnId is required"
	}
	refTurn, err := s.db.GetTurn(ctx, turnID)
	if err != nil || refTurn.ThreadID != thread.ID {
		return nil, http.StatusBadRequest, "invalid_reply_to", "replied message was not found in this thread"
	}
	msgKey := strings.TrimSpace(in.MessageKey)
	if msgKey != "" && !reactionMessageKeyRe.MatchString(msgKey) {
		return nil, http.StatusBadRequest, "invalid_reply_to", "invalid replyTo.messageKey"
	}

	senderName := s.deriveReplySenderName(ctx, thread, refTurn, msgKey, in.SenderName)
	preview := sanitizeReplyText(in.Preview, maxReplyPreviewRunes)
	if preview == "" {
		preview = s.fallbackReplyPreview(ctx, thread, refTurn, msgKey)
	}

	ref := &protocol.TurnReplyRef{
		TurnID:     refTurn.ID,
		MessageKey: msgKey,
		SenderName: senderName,
		Preview:    preview,
	}
	if msgKey == "user" {
		ref.Chars = utf8.RuneCountInString(strings.TrimSpace(refTurn.UserMessage))
		for _, a := range refTurn.Attachments {
			switch strings.ToLower(a.Kind) {
			case "image":
				ref.Images++
			case "file":
				ref.Files++
			}
		}
	} else {
		ref.Chars = utf8.RuneCountInString(s.quotedAnswer(ctx, thread, refTurn, msgKey))
	}
	return ref, 0, "", ""
}

func (s *Server) deriveReplySenderName(
	ctx context.Context,
	thread protocol.Thread,
	refTurn protocol.TurnRecord,
	msgKey string,
	clientSenderName string,
) string {
	if msgKey == "user" {
		if refTurn.Source != nil {
			if author := sanitizeReplyText(refTurn.Source.Author, maxReplySenderNameRunes); author != "" {
				return author
			}
			if title := sanitizeReplyText(refTurn.Source.Title, maxReplySenderNameRunes); title != "" {
				return title
			}
		}
		if uid := strings.TrimSpace(refTurn.UserID); uid != "" {
			if u, err := s.db.GetUser(ctx, uid); err == nil {
				if name := sanitizeReplyText(u.Name, maxReplySenderNameRunes); name != "" {
					return name
				}
				if email := sanitizeReplyText(u.Email, maxReplySenderNameRunes); email != "" {
					return email
				}
			}
		} else if name := sanitizeReplyText(clientSenderName, maxReplySenderNameRunes); name != "" {
			// Local single-user turns may have no user_id; keep sanitized client label.
			return name
		}
		return "You"
	}

	if thread.IsCaptain {
		if title := sanitizeReplyText(thread.Title, maxReplySenderNameRunes); title != "" {
			return title
		}
	}
	if botID := strings.TrimSpace(thread.IntegrationBotID); botID != "" {
		if bot, err := s.db.GetThread(ctx, botID); err == nil && bot.WorkspaceID == thread.WorkspaceID {
			if title := sanitizeReplyText(bot.Title, maxReplySenderNameRunes); title != "" {
				return title
			}
		}
	}
	return "Assistant"
}

func (s *Server) fallbackReplyPreview(
	ctx context.Context,
	thread protocol.Thread,
	refTurn protocol.TurnRecord,
	msgKey string,
) string {
	if msgKey == "user" {
		if p := sanitizeReplyText(refTurn.UserMessage, maxReplyPreviewRunes); p != "" {
			return p
		}
		if len(refTurn.Attachments) > 0 {
			return "Attachment"
		}
		return ""
	}
	return sanitizeReplyText(s.quotedAnswer(ctx, thread, refTurn, msgKey), maxReplyPreviewRunes)
}

// quotedAnswer is the whole text of the answer that a quote points to.
func (s *Server) quotedAnswer(ctx context.Context, thread protocol.Thread, refTurn protocol.TurnRecord, msgKey string) string {
	blocks, err := s.db.ListBlocksForTurn(ctx, thread.ID, refTurn.ID)
	if err != nil || len(blocks) == 0 {
		return ""
	}
	if strings.HasPrefix(msgKey, "assistant:") {
		blockID := strings.TrimPrefix(msgKey, "assistant:")
		for _, blk := range blocks {
			if blk.ID == blockID && blk.Kind == protocol.BlockKindText {
				return withoutMarker(blk.Content)
			}
		}
	}
	ends, asked, _ := turnblocks.Load(thread.ID, blocks).Said(!thread.IsCaptain || refTurn.Source.FromPerson())
	answer, _ := protocol.AnswerOf(ends, asked)
	return answer.Text
}

// withoutMarker is a captain's text as the chat shows it, never with [no-reply] under it.
func withoutMarker(text string) string {
	if note, silent := protocol.SilentReply(text); silent {
		return note
	}
	return text
}

// sanitizeReplyText strips control characters, collapses all whitespace to single spaces,
// and truncates safely on UTF-8 rune boundaries so multi-byte text (CJK, emoji) is never split.
func sanitizeReplyText(raw string, maxRunes int) string {
	if strings.TrimSpace(raw) == "" || maxRunes <= 0 {
		return ""
	}
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw)
	collapsed := strings.Join(strings.Fields(cleaned), " ")
	if collapsed == "" {
		return ""
	}
	return clampReplyRunes(collapsed, maxRunes)
}

func clampReplyRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	n := 0
	for i := range s {
		if n == maxRunes {
			return strings.TrimRightFunc(s[:i], unicode.IsSpace)
		}
		n++
	}
	return s
}
