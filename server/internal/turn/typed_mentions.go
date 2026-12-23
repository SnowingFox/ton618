package turn

import (
	"context"
	"regexp"
	"strings"
	"time"
	"unicode"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-186: a message names a workspace entity with a typed token, `@captain:ton618`,
// `@thread:TH-74`, `@issue:TON-57`. The composer attaches what it inserts, so the prompt's
// "Mentioned:" block already explains those. A token typed by hand (or sent by the CLI) has no
// attachment: resolveTypedMentions adds one, so the agent sees the same line either way.

// typedMentionRE matches `@kind:value` at the start of the text or after a non-word character.
// The value stops at separators (`,` `;` brackets, quotes), so `@captain:a,@captain:b` is two.
var typedMentionRE = regexp.MustCompile(`(?:^|[^\w.+-])@(captain|thread|issue):([^\s@,;()\[\]{}<>"'，。！？；：、（）【】「」『』]+)`)

// trailingMentionPunct is punctuation that ends a sentence, not the token.
const trailingMentionPunct = ".,!?;:)]}'\"…。，！？；：、）】」』"

// maxTypedMentions caps lookups per message.
const maxTypedMentions = 8

// TypedMention is one `@kind:value` token in a message.
type TypedMention struct {
	Kind  string // captain | thread | issue
	Value string
}

// Token is the token as written, without "@".
func (m TypedMention) Token() string { return m.Kind + ":" + m.Value }

// ParseTypedMentions returns the `@captain:`/`@thread:`/`@issue:` tokens in text, in order,
// without duplicates, trailing punctuation trimmed.
func ParseTypedMentions(text string) []TypedMention {
	if !strings.Contains(text, "@") {
		return nil
	}
	var out []TypedMention
	seen := map[string]bool{}
	for _, m := range typedMentionRE.FindAllStringSubmatch(text, -1) {
		value := strings.TrimRight(m[2], trailingMentionPunct)
		if value == "" {
			continue
		}
		tm := TypedMention{Kind: m[1], Value: value}
		key := strings.ToLower(tm.Token())
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, tm)
		if len(out) >= maxTypedMentions {
			break
		}
	}
	return out
}

// mentionSlug is the composer's name slug: lowercase letters and digits (any script), the rest
// collapsed to single dashes.
func mentionSlug(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if isSlugRune(r) {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}

func isSlugRune(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// MentionLookup is the optional store capability (implemented by *db.DB) behind typed mentions.
type MentionLookup interface {
	GetThreadByIDOrCode(ctx context.Context, workspaceID, ref string) (protocol.Thread, error)
	ListThreads(ctx context.Context, f db.ThreadFilter) ([]protocol.Thread, error)
	GetIssue(ctx context.Context, workspaceID, idOrCode string) (protocol.Issue, error)
}

// threadVisibleTo reports whether userID may see th (a workspace thread, or a private one they
// created or edit). An empty userID sees workspace threads only.
func threadVisibleTo(th protocol.Thread, userID string) bool {
	audience := protocol.ThreadAudience(th)
	if audience == nil {
		return true
	}
	for _, id := range audience {
		if id != "" && id == strings.TrimSpace(userID) {
			return true
		}
	}
	return false
}

// ResolveTypedMentions returns attachments for the typed tokens in text that no attachment
// already covers, resolved in workspaceID as viewerUserID sees it. Unknown tokens are skipped.
func ResolveTypedMentions(
	ctx context.Context,
	store MentionLookup,
	workspaceID, viewerUserID, text string,
	existing []protocol.TurnAttachment,
) []protocol.TurnAttachment {
	typed := ParseTypedMentions(text)
	if len(typed) == 0 || store == nil {
		return nil
	}
	covered := map[string]bool{}
	for _, att := range existing {
		if t := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(att.Token), "@")); t != "" {
			covered[t] = true
		}
	}
	var captains []protocol.Thread
	captainsLoaded := false
	var out []protocol.TurnAttachment
	for _, tm := range typed {
		if covered[strings.ToLower(tm.Token())] {
			continue
		}
		switch tm.Kind {
		case "thread":
			th, err := store.GetThreadByIDOrCode(ctx, workspaceID, tm.Value)
			if err != nil || !threadVisibleTo(th, viewerUserID) {
				continue
			}
			kind := "thread"
			if th.IsCaptain {
				kind = "captain"
			}
			out = append(out, protocol.TurnAttachment{
				ID: kind + ":" + th.ID, Kind: kind, Name: th.Title, Ref: firstNonEmptyString(th.Code, th.ID), Token: tm.Token(),
			})
		case "captain":
			if !captainsLoaded {
				captainsLoaded = true
				yes := true
				captains, _ = store.ListThreads(ctx, db.ThreadFilter{
					WorkspaceID: workspaceID, ViewerUserID: viewerUserID, IsCaptain: &yes, Limit: 200,
				})
			}
			want := strings.ToLower(tm.Value)
			var hit *protocol.Thread
			for i := range captains {
				c := &captains[i]
				if mentionSlug(c.Title) == want || strings.EqualFold(c.Code, tm.Value) || c.ID == tm.Value {
					hit = c
					break
				}
			}
			if hit == nil {
				continue
			}
			out = append(out, protocol.TurnAttachment{
				ID: "captain:" + hit.ID, Kind: "captain", Name: hit.Title, Ref: firstNonEmptyString(hit.Code, hit.ID), Token: tm.Token(),
			})
		case "issue":
			iss, err := store.GetIssue(db.WithIssueViewer(ctx, viewerUserID, ""), workspaceID, tm.Value)
			if err != nil || (iss.ProjectOnlyUserID != "" && iss.ProjectOnlyUserID != viewerUserID) {
				continue
			}
			// A typed reference confers no access. Resolve the current audience,
			// including removals since an earlier turn in this conversation.
			if owner := firstNonEmptyString(iss.WorkstreamID, iss.CaptainID, iss.AssignedThreadID); owner != "" {
				th, err := store.GetThreadByIDOrCode(ctx, workspaceID, owner)
				if err != nil || th.ID != owner || !threadVisibleTo(th, viewerUserID) {
					continue
				}
			}
			out = append(out, protocol.TurnAttachment{
				ID: "issue:" + iss.ID, Kind: "issue", Name: iss.Title, Ref: firstNonEmptyString(iss.Code, iss.ID), Token: tm.Token(),
			})
		}
		covered[strings.ToLower(tm.Token())] = true
	}
	return out
}

// withTypedMentions appends attachments for hand-typed `@captain:` / `@thread:` / `@issue:`
// tokens in text that the sender's attachments don't already explain. Best effort: a lookup
// failure leaves the message as it is.
func (c *Coordinator) withTypedMentions(
	ctx context.Context,
	thread protocol.Thread,
	senderUserID, text string,
	atts []protocol.TurnAttachment,
) []protocol.TurnAttachment {
	if !strings.Contains(text, "@") {
		return atts
	}
	store, ok := c.store.(MentionLookup)
	if !ok {
		return atts
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	viewer := c.typedMentionViewer(lookupCtx, thread, senderUserID)
	extra := ResolveTypedMentions(lookupCtx, store, thread.WorkspaceID, viewer, text, atts)
	if len(extra) == 0 {
		return atts
	}
	out := make([]protocol.TurnAttachment, 0, len(atts)+len(extra))
	out = append(out, atts...)
	return append(out, extra...)
}

// typedMentionViewer is whose visibility resolves typed mentions: the sender, else whom the turn
// acts for. An integration thread with no sender (a system wake) acts for the last person who
// wrote in that chat, never for the captain's owner, so the owner's private threads stay out
// (TON-134); with nobody known, only workspace threads resolve.
func (c *Coordinator) typedMentionViewer(ctx context.Context, thread protocol.Thread, senderUserID string) string {
	if s := strings.TrimSpace(senderUserID); s != "" {
		return s
	}
	if thread.IntegrationBotID != "" && !thread.IsCaptain {
		return c.lastIntegrationSender(ctx, thread.ID)
	}
	return TurnActingUser(thread, "")
}

// withTypedMentionsFor is withTypedMentions for a thread id: the thread is loaded only when the
// text has a typed token.
func (c *Coordinator) withTypedMentionsFor(
	ctx context.Context,
	threadID, senderUserID, text string,
	atts []protocol.TurnAttachment,
) []protocol.TurnAttachment {
	if len(ParseTypedMentions(text)) == 0 {
		return atts
	}
	thread, err := c.store.GetThread(ctx, threadID)
	if err != nil {
		return atts
	}
	return c.withTypedMentions(ctx, thread, senderUserID, text, atts)
}
