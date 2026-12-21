package turn

import (
	"context"
	"fmt"
	"strings"
	"unicode"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	maxReplyPromptSenderRunes  = 80
	maxReplyPromptSnippetRunes = 200
)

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
	if snippet == "" {
		return fmt.Sprintf("[Replying to %s]\n", sender)
	}
	return fmt.Sprintf("[Replying to %s: %s]\n", sender, snippet)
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
