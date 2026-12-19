package turn

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	// relatedBriefMax caps the threads listed in a crew turn's "Related threads" section.
	relatedBriefMax     = 5
	relatedBriefTimeout = 2 * time.Second
)

// relatedThreadsSection is the short "Related threads" section for a crew thread's turn: up to
// relatedBriefMax peers (captain, fellow crew, threads on the same issues or branch), running
// first. Empty for bots and standalone threads, without a provider, with no peers, or on any
// error or timeout: it must never delay or fail a turn.
func (c *Coordinator) relatedThreadsSection(ctx context.Context, thread protocol.Thread) string {
	if thread.IsCaptain || strings.TrimSpace(thread.CaptainID) == "" {
		return ""
	}
	c.cfgMu.RLock()
	fn := c.relatedProvider
	c.cfgMu.RUnlock()
	if fn == nil {
		return ""
	}
	relCtx, cancel := context.WithTimeout(ctx, relatedBriefTimeout)
	defer cancel()
	items, err := fn(relCtx, thread, relatedBriefMax+1)
	if err != nil {
		return ""
	}
	return FormatRelatedThreadsBrief(items, relatedBriefMax)
}

// FormatRelatedThreadsBrief renders related threads as a heading plus one line each (at most max
// lines and a "more" pointer). Empty when there are none.
func FormatRelatedThreadsBrief(items []protocol.RelatedThread, max int) string {
	if len(items) == 0 {
		return ""
	}
	var sb strings.Builder
	sb.WriteString("## Related threads\n")
	for i, it := range items {
		if i >= max {
			sb.WriteString("- ... more: `galaxia threads related`\n")
			break
		}
		code := strings.TrimSpace(it.Code)
		if code == "" {
			code = it.ThreadID
		}
		status := string(it.Status)
		if it.NeedsYou && it.Status != protocol.ThreadStatusError {
			status = "needs you"
		}
		line := fmt.Sprintf("- `%s` [%s] %s (%s)", code, status, collapseCaptainPreview(it.Title, 60), strings.Join(it.Relations, ", "))
		if b := strings.TrimSpace(it.Branch); b != "" && b != "main" && b != "master" {
			line += " on `" + b + "`"
		}
		sb.WriteString(line + "\n")
	}
	sb.WriteString("Check before touching the same files: `galaxia threads peek <code>`; coordinate with `galaxia threads tell <code> \"...\"`.")
	return sb.String()
}
