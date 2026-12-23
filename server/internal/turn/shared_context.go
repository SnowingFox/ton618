package turn

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// SharedContext is what a crew may read of its captain (TON-428). The captain's brief is a summary; Asked holds what
// people wrote in the captain's chat before the captain sent it.
type SharedContext struct {
	Captain protocol.Thread
	Asked   []protocol.ChatMessage
}

// SharedContextProvider returns the shared context of a crew, or ok = false when the crew may not read its captain.
// source is the message that starts the turn, userID the person it acts for.
type SharedContextProvider func(ctx context.Context, crew protocol.Thread, userID string, source *protocol.MessageSource) (SharedContext, bool)

const (
	sharedContextTimeout = 2 * time.Second
	sharedAskedMax       = 4   // messages
	sharedAskedRunes     = 700 // of each
)

// SetSharedContextProvider configures where a crew's "Shared context" section comes from.
func (c *Coordinator) SetSharedContextProvider(fn SharedContextProvider) {
	c.cfgMu.Lock()
	c.sharedContext = fn
	c.cfgMu.Unlock()
}

// sharedContextSection returns the section for the crew's instructions, and the note that goes behind its captain's
// brief. Both are empty for anyone but crew, and on any error: it never delays or fails a turn.
func (c *Coordinator) sharedContextSection(ctx context.Context, crew protocol.Thread, userID string, source *protocol.MessageSource) (section, note string) {
	if crew.IsCaptain || strings.TrimSpace(crew.CaptainID) == "" {
		return "", ""
	}
	c.cfgMu.RLock()
	fn := c.sharedContext
	c.cfgMu.RUnlock()
	if fn == nil {
		return "", ""
	}
	ctx, cancel := context.WithTimeout(ctx, sharedContextTimeout)
	defer cancel()
	shared, ok := fn(ctx, crew, userID, source)
	if !ok {
		return "", ""
	}
	if source != nil && source.Relation == "captain" && len(shared.Asked) > 0 {
		note = briefNote(shared)
	}
	return FormatSharedContext(shared), note
}

// briefNote stands right behind the brief, where a model weighs it. In a trial, crew read the request but didn't say
// what the brief left out while this was only in their instructions.
func briefNote(shared SharedContext) string {
	ref := firstNonEmptyStr(strings.TrimSpace(shared.Captain.Code), shared.Captain.ID)
	reads := make([]string, 0, sharedAskedMax)
	for _, m := range shared.Asked[max(0, len(shared.Asked)-sharedAskedMax):] {
		reads = append(reads, fmt.Sprintf("`ton threads chat %s --ref %s`", ref, m.Ref))
	}
	return "\n\n[ton618: this brief is your captain's summary of what a person asked for. Before you start, read the request itself: " + strings.Join(reads, ", ") +
		". Then, still before you start, list every visible part of the request and of any reference in it (page, HTML, picture), from top to bottom, and mark each one: in the brief, or not. " +
		"A reference is part of the request, also where the brief only takes its style. Do what the brief says. End your last message with the line \"Not in the brief:\" and every part you marked so, " +
		"by name; \"nothing\" only when your list has none. Your captain decides about those parts; don't build them unasked.]"
}

// FormatSharedContext tells a crew who its captain is, what people asked for, and how to read more.
func FormatSharedContext(shared SharedContext) string {
	ref := firstNonEmptyStr(strings.TrimSpace(shared.Captain.Code), shared.Captain.ID)
	var sb strings.Builder
	fmt.Fprintf(&sb, "## Shared context\nYour captain is `%s` %q (id `%s`). You can read everything it can show you. This may help your work:\n", ref, collapseCaptainPreview(shared.Captain.Title, 60), shared.Captain.ID)
	fmt.Fprintf(&sb, "- Its chat, the best place to start: `ton threads chat %s` (`--from person` = only what people wrote, in full; `--ref <ref> -o <dir>` = one message with its images and files).\n", ref)
	fmt.Fprintf(&sb, "- Its work, step by step: `ton threads show %s --blocks --tail 40`.\n", ref)
	fmt.Fprintf(&sb, "- Other crew: `ton bots crew %s`, then `ton threads chat <code>` or `ton threads peek <code>`.\n", ref)
	sb.WriteString("- Issues, plans, files and notes: `ton issues list`, `ton flows list`, `ton drive ls -r`, `ton memory ls`.")
	if len(shared.Asked) == 0 {
		return sb.String()
	}
	sb.WriteString("\n\nThe brief is your captain's summary. People wrote this in its chat (quoted, newest last):\n")
	asked := shared.Asked
	if n := len(asked) - sharedAskedMax; n > 0 {
		fmt.Fprintf(&sb, "(%d earlier: `ton threads chat %s --from person`)\n", n, ref)
		asked = asked[n:]
	}
	for _, m := range asked {
		sb.WriteString(formatAsked(ref, m))
	}
	sb.WriteString("When a quote is cut or names images or files, read that message in full before you start.")
	return sb.String()
}

func formatAsked(captain string, m protocol.ChatMessage) string {
	text := strings.TrimSpace(m.Text)
	length := utf8.RuneCountInString(text)
	var notes []string
	if length > sharedAskedRunes {
		text = string([]rune(text)[:sharedAskedRunes]) + " …"
		notes = append(notes, fmt.Sprintf("the first %d of %d characters", sharedAskedRunes, length))
	}
	images, files := 0, 0
	for _, a := range m.Attachments {
		switch a.Kind {
		case "image":
			images++
		case "file", "mention":
			files++
		}
	}
	for _, c := range []struct {
		n    int
		name string
	}{{images, "image"}, {files, "file"}} {
		if c.n == 1 {
			notes = append(notes, "1 "+c.name)
		} else if c.n > 1 {
			notes = append(notes, fmt.Sprintf("%d %ss", c.n, c.name))
		}
	}
	head := fmt.Sprintf("- `ton threads chat %s --ref %s`", captain, m.Ref)
	if len(notes) > 0 {
		head += " (" + strings.Join(notes, ", ") + ")"
	}
	return head + "\n  > " + strings.ReplaceAll(text, "\n", "\n  > ") + "\n"
}
