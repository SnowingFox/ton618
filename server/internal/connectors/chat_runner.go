package connectors

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	// chatBindTTL is how long a one-time account binding link stays valid.
	chatBindTTL = 15 * time.Minute
	// chatBindResend is the minimum gap between two binding links sent to the same sender.
	chatBindResend = 10 * time.Minute
	// chatBindPruneEvery and chatBindKeep govern periodic cleanup of expired/used bind tokens.
	chatBindPruneEvery = 15 * time.Minute
	chatBindKeep       = 24 * time.Hour
	// chatMaxInboundImages caps the images attached to one turn.
	chatMaxInboundImages = 4
	// chatHandleTimeout bounds one message's delivery, including waiting for another person's turn.
	chatHandleTimeout = 30 * time.Minute
)

const (
	// chatGenericIssueError is what external chats see when /issue fails; details stay in the notice.
	chatGenericIssueError = "Couldn't create the issue. Try again, or ask whoever manages this bot in ton618."
	// chatTurnFailedText is what external chats see when a turn fails to launch; details stay in the notice.
	chatTurnFailedText = "Sorry, I couldn't start on that. Whoever manages this bot in ton618 can see why."
	chatHelpText       = "Talk to me in plain language and I'll get to work. In groups, @-mention me.\n\n" +
		"Commands:\n" +
		"/issue <title>  Create a ton618 issue. Lines after the first become its description.\n" +
		"/unlink  Unlink your ton618 account from this bot.\n" +
		"/help  Show this message."
)

// chatRunner drives one enabled ChatProvider connector: validates credentials, runs the inbound
// stream, enforces mention detection, identity mapping, commands, and hands messages to Manager.
type chatRunner struct {
	m        *Manager
	provider ChatProvider
	conn     protocol.Connector

	bot      ChatBotIdentity
	rep      *reporter
	notice   string
	noticeMu sync.Mutex
}

func (r *chatRunner) run(ctx context.Context, rep *reporter) error {
	r.rep = rep
	if err := r.provider.ValidateConfig(r.conn); err != nil {
		return err
	}
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	bot, err := r.provider.BotIdentity(callCtx, r.conn)
	cancel()
	if err != nil {
		return fmt.Errorf("%s credentials check failed: %w", r.provider.Kind(), err)
	}
	r.bot = bot

	label := r.provider.Label(r.conn)
	err = r.provider.Run(ctx, r.conn, bot, r.onMessage, ChatStreamHooks{
		OnReady:        func() { rep.running(r.currentNotice()) },
		OnReconnecting: func() { rep.set(protocol.ConnectorStatusStarting, "Reconnecting to "+label+"…") },
		OnError: func(err error) {
			if err != nil && ctx.Err() == nil {
				rep.set(protocol.ConnectorStatusError, label+" connection: "+err.Error())
			}
		},
	})
	if ctx.Err() != nil {
		return nil
	}
	if err == nil {
		err = fmt.Errorf("%s long connection closed", r.provider.Kind())
	}
	return err
}

func (r *chatRunner) currentNotice() string {
	r.noticeMu.Lock()
	defer r.noticeMu.Unlock()
	return r.notice
}

func (r *chatRunner) setNotice(n string) {
	r.noticeMu.Lock()
	r.notice = n
	r.noticeMu.Unlock()
	if r.rep != nil {
		r.rep.running(n)
	}
}

// onMessage filters and deduplicates one inbound chat event synchronously, then processes the
// slow path asynchronously so the provider's event loop acknowledges promptly.
func (r *chatRunner) onMessage(ctx context.Context, msg ChatMessage) error {
	if msg.MessageID == "" || msg.ChatID == "" {
		return nil
	}
	if msg.Provider == "" {
		msg.Provider = r.provider.Kind()
	}
	if msg.SenderIsBot {
		return nil // other bots/apps: never answer (loop guard)
	}
	if msg.ChatKind != ChatKindDM && !r.provider.MentionDetected(msg, r.bot) {
		return nil // groups/channels: only when the bot is @-mentioned
	}
	if strings.TrimSpace(msg.Text) == "" && len(msg.Media) == 0 {
		return nil
	}
	externalID := r.provider.ExternalMessageID(msg.MessageID)
	if !r.m.claim(ctx, r.conn.ID, externalID) {
		return nil
	}
	go func() {
		hctx, cancel := context.WithTimeout(r.m.baseCtx, chatHandleTimeout)
		defer cancel()
		if err := r.handle(hctx, msg); err != nil {
			r.m.log.Printf("connector %s: %s message %s: %s", r.conn.ID, r.provider.Kind(), msg.MessageID, errkind.Of(err))
			r.m.unclaim(r.conn.ID, externalID)
			r.setNotice("Last message could not reach the bot: " + err.Error())
		}
	}()
	return nil
}

// handle runs the slow path for one claimed inbound message.
func (r *chatRunner) handle(ctx context.Context, msg ChatMessage) error {
	if ids := r.m.deps.Identities; ids != nil {
		if first, err := ids.MarkFirstMessage(ctx, r.conn.ID); err == nil && first {
			r.m.broadcast(r.conn.ID, protocol.ConnectorStatusRunning)
		}
	}
	// /unlink works for anyone linked, before membership or access checks, so former workspace
	// members can still unlink their chat account.
	if name, _, ok := ParseChatCommand(msg.Text); ok && name == "unlink" {
		r.unlink(ctx, msg)
		return nil
	}
	userID, target, ok, err := r.identify(ctx, msg)
	if err != nil || !ok {
		return err
	}
	routed := r.conn
	routed.BotID = target.botID(r.conn)
	if handled, err := r.command(ctx, routed, msg, userID); handled || err != nil {
		return err
	}
	return r.m.deliverChat(ctx, r.provider, routed, msg, userID, target.boundGroupName)
}

// identify maps msg's external sender to a ton618 workspace member and enforces access policy.
// ok=false means processing stops here (a bind link or refusal was sent).
func (r *chatRunner) identify(ctx context.Context, msg ChatMessage) (string, resolvedChatTarget, bool, error) {
	// Resolve Workstream binding before linking so DMs and unbound groups never receive bind links.
	target, err := r.m.resolveChatTarget(ctx, r.provider, r.conn, msg)
	if err != nil {
		return "", resolvedChatTarget{}, false, err
	}
	if target.refusal != "" {
		r.replyNotice(ctx, msg, target.refusal)
		return "", target, false, nil
	}
	if checker, ok := r.provider.(ChatAccessChecker); ok && msg.ChatKind != ChatKindDM {
		if allowed, refusal := checker.AllowGroupChats(ctx, r.conn); !allowed {
			r.replyNotice(ctx, msg, firstNonEmpty(refusal, "I only answer direct messages here. Message me directly instead."))
			return "", target, false, nil
		}
	}
	ids := r.m.deps.Identities
	if ids == nil {
		r.setNotice(fmt.Sprintf("Ignored a message from %s: account linking isn't available on this server.", firstNonEmpty(msg.SenderID, "an unknown sender")))
		return "", target, false, nil
	}
	userID, err := ids.LinkedUser(ctx, r.conn.ID, msg.SenderID)
	if err != nil {
		return "", target, false, err
	}
	if userID == "" {
		return "", target, false, r.sendBindLink(ctx, msg)
	}
	member, err := ids.IsWorkspaceMember(ctx, r.conn.WorkspaceID, userID)
	if err != nil {
		return "", target, false, err
	}
	if !member {
		r.replyNotice(ctx, msg, "Sorry, your ton618 account is no longer a member of the workspace this bot belongs to, so it can't take requests from you. Ask a workspace admin to invite you again.")
		return "", target, false, nil
	}
	if target.workstream && !protocol.IsWorkstreamMember(target.thread, userID) {
		r.replyNotice(ctx, msg, "Sorry, you're not a member of this workstream. Ask its owner to invite you in ton618.")
		return "", target, false, nil
	}
	if checker, ok := r.provider.(ChatAccessChecker); ok {
		if allowed, refusal := checker.CheckAccess(ctx, r.conn, userID, msg); !allowed {
			r.replyNotice(ctx, msg, firstNonEmpty(refusal, "Sorry, this bot is limited to specific people and groups, and you're not on the list. Ask whoever manages it in ton618 to add you."))
			return "", target, false, nil
		}
	}
	return userID, target, true, nil
}

// sendBindLink sends an unlinked sender a one-time link to connect their ton618 account.
// In groups the link is delivered privately via DM and the group gets only a generic note.
func (r *chatRunner) sendBindLink(ctx context.Context, msg ChatMessage) error {
	base := strings.TrimRight(strings.TrimSpace(r.m.deps.PublicURL), "/")
	if base == "" {
		r.setNotice(fmt.Sprintf("%s wrote to the bot but is not linked, and this server has no public URL (TON618_PUBLIC_URL) to send them a link.", firstNonEmpty(msg.SenderID, "Someone")))
		return nil
	}
	token, hash, err := newBindToken()
	if err != nil {
		return err
	}
	pending, _ := json.Marshal(chatPendingFrom(msg))
	now := time.Now()
	fresh, err := r.m.deps.Identities.IssueBindToken(ctx, r.conn.ID, msg.SenderID, "", hash, pending, now.Add(chatBindTTL), now.Add(-chatBindResend))
	if err != nil {
		return err
	}
	if !fresh {
		return nil // a link went out a moment ago; it now carries this newer message
	}
	bindPath := "/connectors/" + string(r.provider.Kind()) + "/bind"
	if bp, ok := r.provider.(ChatBindPathProvider); ok && strings.TrimSpace(bp.BindPath()) != "" {
		bindPath = bp.BindPath()
	}
	link := base + bindPath + "?token=" + url.QueryEscape(token)
	label := r.provider.Label(r.conn)
	text := "Hi! Before I can help, link your ton618 account (one time). Open this link and sign in:\n" + link +
		"\n\nThe link is only for you: it works once, expires in 15 minutes, and asks you to confirm with " + label + ". I'll pick up your message as soon as you're linked."
	if msg.ChatKind == ChatKindDM {
		err = r.provider.SendNotice(ctx, r.conn, msg, text)
	} else {
		// Group/channel: send the link privately and keep the group reply generic.
		err = r.provider.SendDirectMessage(ctx, r.conn, msg.SenderID, text)
		if err == nil {
			r.replyNotice(ctx, msg, "I sent you a direct message to link your ton618 account first.")
		}
	}
	if err != nil {
		// Without revoking, the stored link would block a new one for chatBindResend while the
		// sender never received it.
		if rerr := r.m.deps.Identities.RevokeBindToken(context.WithoutCancel(ctx), r.conn.ID, hash); rerr != nil {
			r.m.log.Printf("connector %s: revoke unsent bind token: %s", r.conn.ID, errkind.Of(rerr))
		}
		r.setNotice(fmt.Sprintf("Could not send the account link to %s: %v. They get a new link with their next message.", firstNonEmpty(msg.SenderID, "a new "+label+" user"), err))
		return fmt.Errorf("send binding link: %w", err)
	}
	r.setNotice("Sent a sign-in link to a new " + label + " user (" + msg.SenderID + "). Their message is delivered once they link their account.")
	return nil
}

func (r *chatRunner) replyNotice(ctx context.Context, msg ChatMessage, text string) {
	if err := r.provider.SendNotice(ctx, r.conn, msg, text); err != nil {
		r.m.log.Printf("connector %s: notice reply: %s", r.conn.ID, errkind.Of(err))
	}
}

func (r *chatRunner) unlink(ctx context.Context, msg ChatMessage) {
	u, ok := r.m.deps.Identities.(IdentityUnlinker)
	if !ok || msg.SenderID == "" {
		r.replyNotice(ctx, msg, "Unlinking isn't available on this server.")
		return
	}
	userID, err := u.UnlinkSender(ctx, r.conn.ID, msg.SenderID)
	if err != nil {
		r.m.log.Printf("connector %s: unlink %s: %s", r.conn.ID, msg.SenderID, errkind.Of(err))
		r.replyNotice(ctx, msg, "Couldn't unlink right now. Please try again.")
		return
	}
	if userID == "" {
		r.replyNotice(ctx, msg, "This chat account isn't linked to a ton618 account.")
		return
	}
	r.replyNotice(ctx, msg, "Unlinked. I won't take requests from you until you link again; your next message gets a new link.")
	r.m.broadcast(r.conn.ID, "")
	if b := r.m.deps.Broadcaster; b != nil {
		ev := AccountLinkEvent(r.conn, userID, protocol.ConnectorAccountUnlinkedEvent, "", "chat")
		if ev.Linked != nil && r.conn.Kind != protocol.ConnectorKindLark {
			ev.Linked.Cloud = r.provider.Label(r.conn)
		}
		b.BroadcastWorkspaceEvent(ev)
	}
}

// command answers /help and /issue. handled=false passes other text through to the bot.
func (r *chatRunner) command(ctx context.Context, c protocol.Connector, msg ChatMessage, userID string) (bool, error) {
	name, args, ok := ParseChatCommand(msg.Text)
	if !ok {
		return false, nil
	}
	switch name {
	case "help":
		r.replyNotice(ctx, msg, chatHelpText)
		return true, nil
	case "issue":
		title, desc, _ := strings.Cut(args, "\n")
		title, desc = strings.TrimSpace(title), strings.TrimSpace(desc)
		if title == "" {
			r.replyNotice(ctx, msg, "Usage: /issue <title>\nAnything on the following lines becomes the description.")
			return true, nil
		}
		creator := r.m.deps.Issues
		if creator == nil {
			r.replyNotice(ctx, msg, "Creating issues from chat isn't available on this server.")
			return true, nil
		}
		iss, link, err := creator.CreateIssueFromChat(ctx, c, userID, title, desc)
		if err != nil {
			r.m.log.Printf("connector %s: /issue: %s", c.ID, errkind.Of(err))
			r.setNotice("A /issue from chat failed: " + err.Error())
			r.replyNotice(ctx, msg, chatGenericIssueError)
			return true, nil
		}
		text := fmt.Sprintf("Created %s: %s", iss.Code, iss.Title)
		if link != "" {
			text += "\n" + link
		}
		r.replyNotice(ctx, msg, text)
		if convID := r.m.commandConversationChat(ctx, r.provider, c, msg, userID); convID != "" {
			if rec, ok := r.m.deps.Store.(IssueOriginRecorder); ok && iss.ID != "" {
				if err := rec.SetIssueOriginConversation(ctx, iss.ID, convID); err != nil {
					r.m.log.Printf("connector %s: record issue origin: %s", c.ID, errkind.Of(err))
				}
			}
			r.m.logMessage(ctx, protocol.ConversationMessage{ConversationID: convID, Direction: "out", SenderKind: "connector", Text: text})
			r.m.broadcast(c.ID, "")
		}
		return true, nil
	}
	return false, nil
}
