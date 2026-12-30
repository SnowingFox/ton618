package turn

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	maxReplyPromptSenderRunes  = 80
	maxReplyPromptSnippetRunes = 200
)

// readOriginalNote tells an agent how to read what a compaction has left out (TON-635).
const readOriginalNote = "## Earlier messages\nton618 keeps this conversation in full, also after your context was compacted. Before you act on something you only know from a summary, " +
	"read it: `ton threads chat me` (`--before <turn>` = older, `--from person` = only what people wrote, `--ref <ref> -o <dir>` = one message in full with its images and files)."

type steerReplyToKey struct{}

// WithSteerReplyTo records the structured reply reference a steer was sent with (TON-316).
func WithSteerReplyTo(ctx context.Context, replyTo *protocol.TurnReplyRef) context.Context {
	if replyTo == nil || strings.TrimSpace(replyTo.TurnID) == "" {
		return ctx
	}
	return context.WithValue(ctx, steerReplyToKey{}, cloneTurnReplyRef(replyTo))
}

// SteerReplyToFrom returns the TurnReplyRef recorded in ctx by WithSteerReplyTo.
func SteerReplyToFrom(ctx context.Context) *protocol.TurnReplyRef {
	if ctx == nil {
		return nil
	}
	v, _ := ctx.Value(steerReplyToKey{}).(*protocol.TurnReplyRef)
	return cloneTurnReplyRef(v)
}

func cloneTurnReplyRef(ref *protocol.TurnReplyRef) *protocol.TurnReplyRef {
	if ref == nil || strings.TrimSpace(ref.TurnID) == "" {
		return nil
	}
	cp := *ref
	return &cp
}

func cleanReplyPromptPiece(raw string, maxRunes int) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, raw)
	collapsed := strings.Join(strings.Fields(cleaned), " ")
	if collapsed == "" || maxRunes <= 0 {
		return ""
	}
	n := 0
	for i := range collapsed {
		if n == maxRunes {
			return strings.TrimRightFunc(collapsed[:i], unicode.IsSpace)
		}
		n++
	}
	return collapsed
}

// formatReplyPromptPrefix renders a concise, single-line reply context header for the harness
// prompt (`[Replying to <senderName>: <snippet>]\n`) while keeping persisted/rendered userMessage
// clean (TON-316).
func formatReplyPromptPrefix(ref *protocol.TurnReplyRef) string {
	if ref == nil || strings.TrimSpace(ref.TurnID) == "" {
		return ""
	}
	sender := cleanReplyPromptPiece(ref.SenderName, maxReplyPromptSenderRunes)
	if sender == "" {
		sender = "previous message"
	}
	snippet := cleanReplyPromptPiece(ref.Preview, maxReplyPromptSnippetRunes)
	head := "Replying to " + sender
	if snippet != "" {
		head += ": " + snippet
	}
	if rest := restOfQuoted(ref, utf8.RuneCountInString(snippet)); rest != "" {
		head += " … (" + rest + ")"
	}
	return "[" + head + "]\n"
}

// restOfQuoted tells the agent what a quote leaves out and how to read all of it, "" when the quote is the whole message. After
// a compaction, or when its turn was stopped, the agent may never have seen the message itself (TON-635).
func restOfQuoted(ref *protocol.TurnReplyRef, shown int) string {
	var parts []string
	if ref.Chars > shown+shown/4 { // the quote has one space where the message has several
		parts = append(parts, fmt.Sprintf("the first %d of %d characters", shown, ref.Chars))
	}
	for _, c := range []struct {
		n    int
		name string
	}{{ref.Images, "image"}, {ref.Files, "file"}} {
		if c.n == 1 {
			parts = append(parts, "1 "+c.name)
		} else if c.n > 1 {
			parts = append(parts, fmt.Sprintf("%d %ss", c.n, c.name))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	of := ref.TurnID
	if ref.MessageKey != "user" {
		of += "/answer"
	}
	return strings.Join(parts, ", ") + "; all of it: `ton threads chat me --ref " + of + "`, with `-o <dir>` also its images and files"
}

// stripSteerReplyPrefixes removes any reply context headers that ton618 injected into the harness
// steer prompt so the displayed/persisted turn_steered text stays clean (TON-316).
func stripSteerReplyPrefixes(text string, prefixes []string) string {
	if text == "" || len(prefixes) == 0 {
		return text
	}
	out := text
	for _, p := range prefixes {
		if p == "" {
			continue
		}
		// Leading prefix (single steer or first steer in a coalesced batch).
		if strings.HasPrefix(out, p) {
			out = strings.TrimPrefix(out, p)
			continue
		}
		// Prefix of a later coalesced steer joined with "\n\n".
		out = strings.Replace(out, "\n\n"+p, "\n\n", 1)
		// Empty-text attachment-only steer where trailing newline may have been trimmed.
		trimmedP := strings.TrimSuffix(p, "\n")
		if out == trimmedP {
			out = ""
		}
	}
	return out
}
