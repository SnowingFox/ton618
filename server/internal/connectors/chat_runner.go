package connectors

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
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
			r.m.log.Printf("connector %s: %s message %s: %v", r.conn.ID, r.provider.Kind(), msg.MessageID, err)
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
	userID, ok, err := r.identify(ctx, msg)
	if err != nil || !ok {
		return err
	}
	if handled, err := r.command(ctx, msg, userID); handled || err != nil {
		return err
	}
	return r.m.deliverChat(ctx, r.provider, r.conn, msg, userID)
}

// identify maps msg's external sender to a ton618 workspace member and enforces access policy.
// ok=false means processing stops here (a bind link or refusal was sent).
func (r *chatRunner) identify(ctx context.Context, msg ChatMessage) (string, bool, error) {
	// Single bound group (Workstreams): enforce before linking so DMs and other groups never
	// receive bind links or wake the workstream. Fail closed on transient thread lookup errors.
	wsThread, isWorkstream, err := r.m.isWorkstreamBot(ctx, r.conn.BotID)
	if err != nil {
		return "", false, err
	}
	boundID, _ := r.m.boundGroup(ctx, r.conn)
	if isWorkstream && boundID == "" {
		r.replyNotice(ctx, msg, "This workstream hasn't bound a "+r.provider.Label(r.conn)+" group yet. Bind one in ton618 first.")
		return "", false, nil
	}
	if boundID != "" {
		if msg.ChatKind == ChatKindDM {
			r.replyNotice(ctx, msg, "This bot is bound to a single group and only answers @-mentions there.")
			return "", false, nil
		}
		if msg.ChatID != boundID {
			r.replyNotice(ctx, msg, "This bot is bound to a different group and only answers @-mentions there.")
			return "", false, nil
		}
	}
	if checker, ok := r.provider.(ChatAccessChecker); ok && msg.ChatKind != ChatKindDM {
		if allowed, refusal := checker.AllowGroupChats(ctx, r.conn); !allowed {
			r.replyNotice(ctx, msg, firstNonEmpty(refusal, "I only answer direct messages here. Message me directly instead."))
			return "", false, nil
		}
	}
	ids := r.m.deps.Identities
	if ids == nil {
		r.setNotice(fmt.Sprintf("Ignored a message from %s: account linking isn't available on this server.", firstNonEmpty(msg.SenderID, "an unknown sender")))
		return "", false, nil
	}
	userID, err := ids.LinkedUser(ctx, r.conn.ID, msg.SenderID)
	if err != nil {
		return "", false, err
	}
	if userID == "" {
		return "", false, r.sendBindLink(ctx, msg)
	}
	member, err := ids.IsWorkspaceMember(ctx, r.conn.WorkspaceID, userID)
	if err != nil {
		return "", false, err
	}
	if !member {
		r.replyNotice(ctx, msg, "Sorry, your ton618 account is no longer a member of the workspace this bot belongs to, so it can't take requests from you. Ask a workspace admin to invite you again.")
		return "", false, nil
	}
	if isWorkstream && !protocol.IsWorkstreamMember(wsThread, userID) {
		r.replyNotice(ctx, msg, "Sorry, you're not a member of this workstream. Ask its owner to invite you in ton618.")
		return "", false, nil
	}
	if checker, ok := r.provider.(ChatAccessChecker); ok {
		if allowed, refusal := checker.CheckAccess(ctx, r.conn, userID, msg); !allowed {
			r.replyNotice(ctx, msg, firstNonEmpty(refusal, "Sorry, this bot is limited to specific people and groups, and you're not on the list. Ask whoever manages it in ton618 to add you."))
			return "", false, nil
		}
	}
	return userID, true, nil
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
			r.m.log.Printf("connector %s: revoke unsent bind token: %v", r.conn.ID, rerr)
		}
		r.setNotice(fmt.Sprintf("Could not send the account link to %s: %v. They get a new link with their next message.", firstNonEmpty(msg.SenderID, "a new "+label+" user"), err))
		return fmt.Errorf("send binding link: %w", err)
	}
	r.setNotice("Sent a sign-in link to a new " + label + " user (" + msg.SenderID + "). Their message is delivered once they link their account.")
	return nil
}

func (r *chatRunner) replyNotice(ctx context.Context, msg ChatMessage, text string) {
	if err := r.provider.SendNotice(ctx, r.conn, msg, text); err != nil {
		r.m.log.Printf("connector %s: notice reply: %v", r.conn.ID, err)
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
		r.m.log.Printf("connector %s: unlink %s: %v", r.conn.ID, msg.SenderID, err)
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
func (r *chatRunner) command(ctx context.Context, msg ChatMessage, userID string) (bool, error) {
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
		iss, link, err := creator.CreateIssueFromChat(ctx, r.conn, userID, title, desc)
		if err != nil {
			r.m.log.Printf("connector %s: /issue: %v", r.conn.ID, err)
			r.setNotice("A /issue from chat failed: " + err.Error())
			r.replyNotice(ctx, msg, chatGenericIssueError)
			return true, nil
		}
		text := fmt.Sprintf("Created %s: %s", iss.Code, iss.Title)
		if link != "" {
			text += "\n" + link
		}
		r.replyNotice(ctx, msg, text)
		if convID := r.m.commandConversationChat(ctx, r.provider, r.conn, msg, userID); convID != "" {
			if rec, ok := r.m.deps.Store.(IssueOriginRecorder); ok && iss.ID != "" {
				if err := rec.SetIssueOriginConversation(ctx, iss.ID, convID); err != nil {
					r.m.log.Printf("connector %s: record issue origin: %v", r.conn.ID, err)
				}
			}
			r.m.logMessage(ctx, protocol.ConversationMessage{ConversationID: convID, Direction: "out", SenderKind: "connector", Text: text})
			r.m.broadcast(r.conn.ID, "")
		}
		return true, nil
	}
	return false, nil
}

// --- Provider-agnostic delivery, media, profiles, and replies ---

func chatInbound(p ChatProvider, msg ChatMessage) inbound {
	key := p.ConversationKey(msg)
	where := "direct message"
	root := ""
	switch msg.ChatKind {
	case ChatKindDM:
		where = "direct message"
	case ChatKindTopic:
		root = firstNonEmpty(msg.RootID, msg.MessageID)
		where = "topic in group chat " + msg.ChatID
	default:
		where = "group chat " + msg.ChatID
		if msg.ThreadID != "" {
			root = firstNonEmpty(msg.RootID, msg.MessageID)
			where = "topic in group chat " + msg.ChatID
		}
	}
	return inbound{
		externalID:  p.ExternalMessageID(msg.MessageID),
		externalKey: key,
		sender:      firstNonEmpty(msg.SenderID, "unknown"),
		where:       where,
		text:        msg.Text,
		meta: protocol.ExternalConversationMeta{
			ChatID:           msg.ChatID,
			ChatType:         msg.ChatType,
			RootMessageID:    root,
			ReplyToMessageID: msg.MessageID,
			ThreadID:         msg.ThreadID,
			SenderOpenID:     msg.SenderID,
			Title:            where,
		},
	}
}

func cleanProviderName(p ChatProvider, s string) string {
	if pr, ok := p.(ChatProfileResolver); ok {
		return pr.CleanDisplayName(s)
	}
	return strings.TrimSpace(s)
}

func (m *Manager) chatSenderProfile(ctx context.Context, p ChatProvider, c protocol.Connector, externalUserID string) ChatProfile {
	if externalUserID == "" {
		return ChatProfile{}
	}
	pr, ok := p.(ChatProfileResolver)
	if !ok {
		return ChatProfile{}
	}
	return m.profiles.getWithCleaner(c.ID+"|u|"+externalUserID, pr.CleanDisplayName, func() ChatProfile {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		v, err := pr.ResolveUserProfile(cctx, c, externalUserID)
		if err != nil {
			return ChatProfile{}
		}
		return v
	})
}

func (m *Manager) chatGroupProfile(ctx context.Context, p ChatProvider, c protocol.Connector, chatID string) ChatProfile {
	if chatID == "" {
		return ChatProfile{}
	}
	pr, ok := p.(ChatProfileResolver)
	if !ok {
		return ChatProfile{}
	}
	return m.profiles.getWithCleaner(c.ID+"|c|"+chatID, pr.CleanDisplayName, func() ChatProfile {
		cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		v, err := pr.ResolveChatProfile(cctx, c, chatID)
		if err != nil {
			return ChatProfile{}
		}
		return v
	})
}

func (m *Manager) chatLinkedName(ctx context.Context, p ChatProvider, c protocol.Connector, externalUserID, userID string) string {
	uid := strings.TrimSpace(userID)
	if uid == "" && externalUserID != "" && m.deps.Identities != nil {
		if linked, err := m.deps.Identities.LinkedUser(ctx, c.ID, externalUserID); err == nil && linked != "" {
			uid = linked
		}
	}
	if uid == "" && externalUserID != "" {
		if inst, ok := p.(ChatInstallerResolver); ok && inst.InstallerExternalID(c) == externalUserID {
			uid = m.connectorOwner(ctx, c)
		}
	}
	if uid == "" {
		return ""
	}
	return m.ton618UserProfile(ctx, uid).Name
}

// deliverChat builds the bot's inbound turn (group context, provider IDs, media, sender profile,
// typing indicator) and delivers it through Manager.deliver.
func (m *Manager) deliverChat(ctx context.Context, p ChatProvider, c protocol.Connector, msg ChatMessage, userID string) error {
	in := chatInbound(p, msg)
	in.userID = userID

	var body []string
	if msg.ChatKind != ChatKindDM {
		if gc, ok := p.(ChatGroupContextProvider); ok {
			if ctxBlock := gc.GroupContext(ctx, c, msg); ctxBlock != "" {
				body = append(body, ctxBlock)
			}
		}
	}
	if fm, ok := p.(ChatIDsFormatter); ok {
		if ids := fm.FormatIDsBlock(msg); ids != "" {
			body = append(body, ids)
		}
	}
	images, files := m.chatInboundMedia(ctx, p, c, msg, userID)
	in.attachments = images
	text := msg.Text
	if len(files) > 0 {
		text = strings.TrimSpace(text + "\n" + strings.Join(files, "\n"))
	}
	body = append(body, text)
	in.text = strings.TrimSpace(strings.Join(body, "\n\n"))
	in.preview = msg.Text

	senderProf := m.chatSenderProfile(ctx, p, c, msg.SenderID)
	if senderProf.Name == "" && msg.SenderName != "" {
		senderProf.Name = cleanProviderName(p, msg.SenderName)
	}
	in.senderName = firstNonEmpty(senderProf.Name, m.chatLinkedName(ctx, p, c, msg.SenderID, userID))
	in.metaSender = firstNonEmpty(msg.SenderID, "unknown")
	if senderProf.Name != "" {
		in.metaSender = senderProf.Name + " (" + in.metaSender + ")"
	}
	if msg.ChatKind == ChatKindDM {
		in.displayName = senderProf.Name
		in.avatarURL = senderProf.AvatarURL
	} else {
		chatProf := m.chatGroupProfile(ctx, p, c, msg.ChatID)
		in.displayName = chatProf.Name
		in.avatarURL = chatProf.AvatarURL
	}
	if in.senderName != "" {
		in.sender = in.senderName + " (" + firstNonEmpty(msg.SenderID, "unknown") + ")"
	}
	in.onPaused = func() {
		if err := p.SendNotice(ctx, c, msg, "This conversation is paused in ton618, so I'm not answering here for now."); err != nil {
			m.log.Printf("connector %s: paused notice: %v", c.ID, err)
		}
	}

	var typing ChatTypingHandle
	if tp, ok := p.(ChatTypingProvider); ok {
		// For personal-captain chats (not bound single-group workstreams with queued turns), keep
		// one typing reaction per conversation by clearing an earlier unanswered message's reaction.
		if boundID, _ := m.boundGroup(ctx, c); boundID == "" {
			if prev, found := m.findConversation(ctx, c.ID, in.externalKey); found {
				m.clearChatTyping(ctx, p, c, prev)
			}
		}
		if h, err := tp.StartTyping(ctx, c, msg); err == nil && h.ReactionID != "" {
			if h.MessageID == "" {
				h.MessageID = msg.MessageID
			}
			typing = h
			in.meta.TypingMessageID = h.MessageID
			in.meta.TypingReactionID = h.ReactionID
		}
	}

	if convID, err := m.deliver(ctx, c, in); err != nil {
		if typing.ReactionID != "" {
			if convID != "" {
				_, _ = m.takeTyping(convID, typing.MessageID)
				_ = m.deps.Store.ClearConversationTyping(context.WithoutCancel(ctx), convID, typing.MessageID, typing.ReactionID)
			}
			if tp, ok := p.(ChatTypingProvider); ok {
				_ = tp.ClearTyping(context.WithoutCancel(ctx), c, typing)
			}
		}
		if errors.Is(err, ErrConversationPaused) {
			return nil
		}
		return err
	}
	return nil
}

// chatInboundMedia downloads inbound images (and files when an AttachmentSaver is configured) as
// turn attachments and describes files by key so agents can also fetch them with `ton connectors file`.
func (m *Manager) chatInboundMedia(ctx context.Context, p ChatProvider, c protocol.Connector, msg ChatMessage, userID string) ([]protocol.TurnAttachment, []string) {
	if len(msg.Media) == 0 {
		return nil, nil
	}
	maxImageBytes := p.Capabilities().MaxImageBytes
	if maxImageBytes <= 0 {
		maxImageBytes = LarkMaxImageBytes
	}
	var attachments []protocol.TurnAttachment
	var files []string
	imageCount := 0
	for i, md := range msg.Media {
		switch md.Kind {
		case ChatMediaImage:
			if imageCount >= chatMaxInboundImages {
				files = append(files, fmt.Sprintf("[image %s: more images than fit in one turn; fetch with `ton connectors file <conversationId> %s --message %s`]", md.Key, md.Key, msg.MessageID))
				continue
			}
			rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			res, err := p.DownloadMedia(rctx, c, msg.MessageID, md.Key, ChatMediaImage)
			cancel()
			if err != nil {
				m.log.Printf("connector %s: download image %s: %v", c.ID, md.Key, err)
				files = append(files, "[image could not be downloaded: "+err.Error()+"]")
				continue
			}
			mime := imageMime(res)
			if mime == "" || len(res.Data) > maxImageBytes {
				files = append(files, fmt.Sprintf("[image %s (%s) not attached; fetch with `ton connectors file <conversationId> %s --message %s`]", md.Key, firstNonEmpty(mime, "unsupported type"), md.Key, msg.MessageID))
				continue
			}
			size := int64(len(res.Data))
			name := firstNonEmpty(res.FileName, md.Name, md.Key+imageExt(mime))
			att := protocol.TurnAttachment{
				ID:       fmt.Sprintf("%s-%s-%d", p.Kind(), msg.MessageID, i),
				Kind:     "image",
				Name:     name,
				MimeType: mime,
				Size:     &size,
			}
			if m.deps.Attachments != nil {
				if row, serr := m.deps.Attachments.SaveAttachment(ctx, c.WorkspaceID, userID, name, mime, res.Data); serr == nil {
					att.BlobID = row.ID
					att.DataURL = "/api/attachments/" + url.PathEscape(row.ID)
				} else {
					m.log.Printf("connector %s: save image attachment %s: %v (falling back to inline)", c.ID, md.Key, serr)
					att.DataURL = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(res.Data)
				}
			} else {
				att.DataURL = "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(res.Data)
			}
			attachments = append(attachments, att)
			imageCount++
		case ChatMediaFile:
			fileName := firstNonEmpty(md.Name, "file")
			if m.deps.Attachments != nil {
				rctx, cancel := context.WithTimeout(ctx, 45*time.Second)
				res, err := p.DownloadMedia(rctx, c, msg.MessageID, md.Key, ChatMediaFile)
				cancel()
				if err != nil {
					m.log.Printf("connector %s: download file %s: %v", c.ID, md.Key, err)
				} else if len(res.Data) > 0 && len(res.Data) <= LarkMaxResourceBytes {
					resolvedName := firstNonEmpty(res.FileName, fileName)
					mime := strings.TrimSpace(res.MimeType)
					if mime == "" {
						mime = http.DetectContentType(res.Data)
					}
					if row, serr := m.deps.Attachments.SaveAttachment(ctx, c.WorkspaceID, userID, resolvedName, mime, res.Data); serr == nil {
						sz := row.SizeBytes
						attachments = append(attachments, protocol.TurnAttachment{
							ID:       fmt.Sprintf("%s-%s-%d", p.Kind(), msg.MessageID, i),
							Kind:     "file",
							Name:     row.Filename,
							MimeType: row.MimeType,
							BlobID:   row.ID,
							Size:     &sz,
						})
					} else {
						m.log.Printf("connector %s: save file attachment %s: %v", c.ID, md.Key, serr)
					}
				}
			}
			files = append(files, fmt.Sprintf("[file %q key=%s: download with `ton connectors file <conversationId> %s --message %s`]", fileName, md.Key, md.Key, msg.MessageID))
		}
	}
	return attachments, files
}

func (m *Manager) rememberTyping(convID string, h ChatTypingHandle) {
	if convID == "" || h.MessageID == "" || h.ReactionID == "" {
		return
	}
	m.mu.Lock()
	if len(m.typingByMsg) >= 4096 {
		for k := range m.typingByMsg {
			delete(m.typingByMsg, k)
			break
		}
	}
	m.typingByMsg[convID+"|"+h.MessageID] = h
	m.mu.Unlock()
}

func (m *Manager) takeTyping(convID, msgID string) (ChatTypingHandle, bool) {
	if convID == "" || msgID == "" {
		return ChatTypingHandle{}, false
	}
	m.mu.Lock()
	k := convID + "|" + msgID
	h, ok := m.typingByMsg[k]
	if ok {
		delete(m.typingByMsg, k)
	}
	m.mu.Unlock()
	return h, ok
}

func (m *Manager) clearChatTypingForMessage(ctx context.Context, p ChatProvider, c protocol.Connector, conv protocol.ExternalConversation, targetMsgID string) {
	if targetMsgID != "" {
		if h, ok := m.takeTyping(conv.ID, targetMsgID); ok {
			if tp, ok := p.(ChatTypingProvider); ok {
				if err := tp.ClearTyping(ctx, c, h); err != nil {
					m.log.Printf("connector %s: clear typing reaction: %v", conv.ConnectorID, err)
				}
			}
			if conv.Meta.TypingMessageID == h.MessageID && conv.Meta.TypingReactionID == h.ReactionID {
				if err := m.deps.Store.ClearConversationTyping(ctx, conv.ID, h.MessageID, h.ReactionID); err != nil {
					m.log.Printf("connector %s: forget typing reaction: %v", conv.ConnectorID, err)
				}
			}
			return
		}
		if conv.Meta.TypingMessageID != "" && conv.Meta.TypingMessageID != targetMsgID {
			// Another newer queued message owns the conversation's latest typing reaction; keep it.
			return
		}
	}
	m.clearChatTyping(ctx, p, c, conv)
}

func (m *Manager) clearChatTyping(ctx context.Context, p ChatProvider, c protocol.Connector, conv protocol.ExternalConversation) {
	if conv.Meta.TypingMessageID == "" || conv.Meta.TypingReactionID == "" {
		return
	}
	_, _ = m.takeTyping(conv.ID, conv.Meta.TypingMessageID)
	if tp, ok := p.(ChatTypingProvider); ok {
		if err := tp.ClearTyping(ctx, c, ChatTypingHandle{MessageID: conv.Meta.TypingMessageID, ReactionID: conv.Meta.TypingReactionID}); err != nil {
			m.log.Printf("connector %s: clear typing reaction: %v", conv.ConnectorID, err)
		}
	}
	// Clear only the typing fields, and only while they still name this reaction.
	if err := m.deps.Store.ClearConversationTyping(ctx, conv.ID, conv.Meta.TypingMessageID, conv.Meta.TypingReactionID); err != nil {
		m.log.Printf("connector %s: forget typing reaction: %v", conv.ConnectorID, err)
	}
}

func (m *Manager) replyChat(ctx context.Context, p ChatProvider, c protocol.Connector, conv protocol.ExternalConversation, in ReplyInput) (protocol.ConnectorReplyResult, error) {
	kind := ChatKind(p.ConversationKind(conv))
	if kind == "" {
		kind = ChatKindGroup
	}
	replyMsgID := firstNonEmpty(strings.TrimSpace(in.ReplyToMessageID), conv.Meta.ReplyToMessageID)
	target := ChatReplyTarget{
		ChatID:           conv.Meta.ChatID,
		ChatKind:         kind,
		ChatType:         conv.Meta.ChatType,
		ReplyToMessageID: replyMsgID,
		RootMessageID:    conv.Meta.RootMessageID,
		ThreadID:         conv.Meta.ThreadID,
	}
	m.clearChatTypingForMessage(ctx, p, c, conv, replyMsgID)
	res, err := p.Reply(ctx, c, ChatReplyRequest{
		Target: target,
		Text:   in.Text,
		Files:  in.Files,
	})
	for _, id := range res.ExternalIDs {
		if id != "" {
			_, _ = m.deps.Store.MarkConnectorMessage(ctx, c.ID, p.ExternalMessageID(id))
		}
	}
	out := protocol.ConnectorReplyResult{
		ExternalMessageID: res.ExternalMessageID,
		ExternalIDs:       res.ExternalIDs,
		URL:               res.URL,
	}
	if out.ExternalMessageID == "" && len(out.ExternalIDs) > 0 {
		out.ExternalMessageID = out.ExternalIDs[len(out.ExternalIDs)-1]
	}
	return out, err
}

func (m *Manager) commandConversationChat(ctx context.Context, p ChatProvider, c protocol.Connector, msg ChatMessage, userID string) string {
	in := chatInbound(p, msg)
	senderProf := m.chatSenderProfile(ctx, p, c, msg.SenderID)
	if senderProf.Name == "" && msg.SenderName != "" {
		senderProf.Name = cleanProviderName(p, msg.SenderName)
	}
	in.senderName = firstNonEmpty(senderProf.Name, m.chatLinkedName(ctx, p, c, msg.SenderID, userID))
	in.metaSender = firstNonEmpty(msg.SenderID, "unknown")
	if senderProf.Name != "" {
		in.metaSender = senderProf.Name + " (" + in.metaSender + ")"
	}
	if msg.ChatKind == ChatKindDM {
		in.displayName = senderProf.Name
		in.avatarURL = senderProf.AvatarURL
	} else {
		chatProf := m.chatGroupProfile(ctx, p, c, msg.ChatID)
		in.displayName = chatProf.Name
		in.avatarURL = chatProf.AvatarURL
	}
	meta := in.meta
	meta.Sender = in.metaSender
	meta.Where = in.where
	if prev, ok := m.findConversation(ctx, c.ID, in.externalKey); ok {
		meta = prev.Meta
	}
	threadID := c.BotID
	if m.integrationsEnabled(ctx, c) {
		threadID = ""
	}
	conv, err := m.deps.Store.UpsertExternalConversation(ctx, protocol.ExternalConversation{
		ConnectorID: c.ID, ExternalKey: in.externalKey, ThreadID: threadID, Meta: meta,
		DisplayName: in.displayName, AvatarURL: in.avatarURL,
	})
	if err != nil {
		m.log.Printf("connector %s: command conversation: %v", c.ID, err)
		return ""
	}
	m.logMessage(ctx, protocol.ConversationMessage{
		ConversationID: conv.ID, Direction: "in", SenderKind: "external",
		SenderID: msg.SenderID, SenderName: in.senderName, Text: msg.Text, ExternalID: in.externalID,
	})
	return conv.ID
}

// DeliverLinkedChat delivers a message that was held while its sender linked their account, now
// as userID. Works for any registered ChatProvider.
func (m *Manager) DeliverLinkedChat(ctx context.Context, connectorID string, msg ChatMessage, userID string) error {
	c, err := m.deps.Store.GetConnector(ctx, connectorID)
	if err != nil {
		return err
	}
	if !c.Enabled {
		return ErrConnectorDisabled
	}
	p, ok := m.provider(c.Kind)
	if !ok {
		return ErrConnectorDisabled
	}
	if msg.Provider == "" {
		msg.Provider = p.Kind()
	}
	r := &chatRunner{m: m, provider: p, conn: c, rep: &reporter{m: m, id: c.ID}}
	wsThread, isWorkstream, err := m.isWorkstreamBot(ctx, c.BotID)
	if err != nil {
		return err
	}
	boundID, _ := m.boundGroup(ctx, c)
	if isWorkstream && boundID == "" {
		r.replyNotice(ctx, msg, "You're linked, but this workstream hasn't bound a "+p.Label(c)+" group yet. Bind one in ton618 first.")
		return nil
	}
	if boundID != "" && (msg.ChatKind == ChatKindDM || msg.ChatID != boundID) {
		r.replyNotice(ctx, msg, "You're linked, but this bot is bound to a single group and only answers @-mentions there.")
		return nil
	}
	if isWorkstream && !protocol.IsWorkstreamMember(wsThread, userID) {
		r.replyNotice(ctx, msg, "You're linked, but you're not a member of this workstream. Ask its owner to invite you in ton618.")
		return nil
	}
	if checker, ok := p.(ChatAccessChecker); ok {
		if msg.ChatKind != ChatKindDM {
			if allowed, refusal := checker.AllowGroupChats(ctx, c); !allowed {
				r.replyNotice(ctx, msg, firstNonEmpty(refusal, "I only answer direct messages here. Message me directly instead."))
				return nil
			}
		}
		if allowed, refusal := checker.CheckAccess(ctx, c, userID, msg); !allowed {
			r.replyNotice(ctx, msg, firstNonEmpty(refusal, "You're linked, but this bot is limited to specific people and groups, and you're not on the list. Ask whoever manages it in ton618 to add you."))
			return nil
		}
	}
	if msg.ChatKind == ChatKindDM {
		linked := "You're linked"
		if name := m.ton618UserProfile(ctx, userID).Name; name != "" {
			linked += " to " + name + "'s ton618 account"
		}
		r.replyNotice(ctx, msg, linked+". Working on your message now. Not you? Send /unlink.")
	} else {
		// Groups see only that work started; who the account belongs to goes privately by DM.
		r.replyNotice(ctx, msg, "You're linked. Working on your message now.")
		if err := m.NotifyChatLinked(ctx, connectorID, msg.SenderID, userID); err != nil {
			m.log.Printf("connector %s: linked notice: %v", c.ID, err)
		}
	}
	if handled, err := r.command(ctx, msg, userID); handled || err != nil {
		return err
	}
	if err := m.deliverChat(ctx, p, c, msg, userID); err != nil {
		m.log.Printf("connector %s: deliver held message %s: %v", c.ID, msg.MessageID, err)
		r.replyNotice(ctx, msg, "Linked, but your message could not reach the bot. Please send it again.")
		return err
	}
	return nil
}

// NotifyChatLinked sends a private DM telling externalUserID their chat account is now linked to
// userID's ton618 account. Works for any registered ChatProvider.
func (m *Manager) NotifyChatLinked(ctx context.Context, connectorID, externalUserID, userID string) error {
	c, err := m.deps.Store.GetConnector(ctx, connectorID)
	if err != nil {
		return err
	}
	p, ok := m.provider(c.Kind)
	if !ok || !c.Enabled || externalUserID == "" {
		return ErrConnectorDisabled
	}
	text := "Your chat account is now linked"
	if name := m.ton618UserProfile(ctx, userID).Name; name != "" {
		text += " to " + name + "'s ton618 account"
	}
	text += ". Not you? Send /unlink."
	return p.SendDirectMessage(ctx, c, externalUserID, text)
}

// ConversationFile downloads an inbound image or file from a chat conversation through its
// registered ChatProvider (for `ton connectors file` and attachment previews).
func (m *Manager) ConversationFile(ctx context.Context, conversationID, key, messageID string) (ChatMedia, error) {
	conv, err := m.deps.Store.GetExternalConversation(ctx, conversationID)
	if err != nil {
		return ChatMedia{}, err
	}
	c, err := m.deps.Store.GetConnector(ctx, conv.ConnectorID)
	if err != nil {
		return ChatMedia{}, err
	}
	p, ok := m.provider(c.Kind)
	if !ok {
		return ChatMedia{}, fmt.Errorf("connector kind %q does not support conversation files", c.Kind)
	}
	msgID := firstNonEmpty(messageID, conv.Meta.ReplyToMessageID)
	if msgID == "" {
		return ChatMedia{}, fmt.Errorf("conversation has no %s message", p.Label(c))
	}
	kind := ChatMediaFile
	if inf, ok := p.(ChatMediaKindInferrer); ok {
		kind = inf.InferMediaKind(key)
	}
	res, err := p.DownloadMedia(ctx, c, msgID, key, kind)
	if err != nil {
		return ChatMedia{}, err
	}
	if res.MimeType == "" {
		res.MimeType = http.DetectContentType(res.Data)
	}
	return res, nil
}

// ListGroups returns the group chats / channels a connector's bot belongs to, when its provider
// implements ChatGroupLister.
func (m *Manager) ListGroups(ctx context.Context, connectorID string) ([]ChatGroup, error) {
	c, err := m.deps.Store.GetConnector(ctx, connectorID)
	if err != nil {
		return nil, err
	}
	p, ok := m.provider(c.Kind)
	if !ok {
		return nil, fmt.Errorf("connector kind %q does not support chat groups", c.Kind)
	}
	lister, ok := p.(ChatGroupLister)
	if !ok {
		return nil, fmt.Errorf("%s provider does not support listing groups", p.Label(c))
	}
	return lister.ListGroups(ctx, c)
}

func (m *Manager) isWorkstreamBot(ctx context.Context, botID string) (protocol.Thread, bool, error) {
	if strings.TrimSpace(botID) == "" {
		return protocol.Thread{}, false, nil
	}
	tg, ok := m.deps.Store.(ThreadGetter)
	if !ok {
		return protocol.Thread{}, false, nil
	}
	th, err := tg.GetThread(ctx, botID)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return protocol.Thread{}, false, nil
		}
		return protocol.Thread{}, false, err
	}
	return th, protocol.IsWorkstream(th), nil
}

func (m *Manager) boundGroup(ctx context.Context, c protocol.Connector) (chatID, groupName string) {
	if bs, ok := m.deps.Store.(ChatBindingStore); ok {
		if b, err := bs.GetChatBindingByConnector(ctx, c.ID); err == nil && strings.TrimSpace(b.ExternalChatID) != "" {
			return strings.TrimSpace(b.ExternalChatID), strings.TrimSpace(b.ExternalChatName)
		}
		if c.BotID != "" {
			if b, err := bs.GetChatBindingByThread(ctx, c.BotID); err == nil && b.ConnectorID == c.ID && strings.TrimSpace(b.ExternalChatID) != "" {
				return strings.TrimSpace(b.ExternalChatID), strings.TrimSpace(b.ExternalChatName)
			}
		}
	}
	p, ok := m.provider(c.Kind)
	if !ok {
		return "", ""
	}
	bp, ok := p.(ChatBoundGroupProvider)
	if !ok {
		return "", ""
	}
	return bp.BoundGroup(ctx, c)
}

func (m *Manager) markConversationReplied(convID, replyToMsgID string) {
	if convID == "" || replyToMsgID == "" {
		return
	}
	m.mu.Lock()
	if len(m.repliedMsg) >= 4096 {
		for k := range m.repliedMsg {
			delete(m.repliedMsg, k)
			break
		}
	}
	m.repliedMsg[convID+"|"+replyToMsgID] = struct{}{}
	m.mu.Unlock()
}

func (m *Manager) isConversationReplied(convID, replyToMsgID string) bool {
	if convID == "" || replyToMsgID == "" {
		return false
	}
	m.mu.Lock()
	_, ok := m.repliedMsg[convID+"|"+replyToMsgID]
	m.mu.Unlock()
	return ok
}

// ConversationMessageLister reads a conversation's logged messages (satisfied by *db.DB).
type ConversationMessageLister interface {
	ListConversationMessages(ctx context.Context, conversationID string, limit int) ([]protocol.ConversationMessage, error)
}

func (m *Manager) hasOutboundReplySince(ctx context.Context, conversationID, startedAt string) bool {
	lister, ok := m.deps.Store.(ConversationMessageLister)
	if !ok || strings.TrimSpace(startedAt) == "" {
		return false
	}
	startTime, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(startedAt))
	if err != nil {
		return false
	}
	msgs, err := lister.ListConversationMessages(ctx, conversationID, 10)
	if err != nil {
		return false
	}
	for i := len(msgs) - 1; i >= 0; i-- {
		if msgs[i].Direction != "out" || msgs[i].SenderKind != "bot" {
			continue
		}
		if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(msgs[i].CreatedAt)); err == nil && !t.Before(startTime) {
			return true
		}
	}
	return false
}

// NotifyTurnCompleted mirrors the final assistant answer of a connector-originated (or
// connector-steered) turn on a bound-group / Workstream thread back to the bound external group,
// unless the agent already replied explicitly via `ton connectors reply` (ReplyWith). Wire it to
// turn.Coordinator.SetOnTurnCompleted.
//
// Personal-captain integration threads are skipped (they explicitly call `ton connectors reply`).
func (m *Manager) NotifyTurnCompleted(th protocol.Thread, tr protocol.TurnRecord, status protocol.TurnStatus, finalText string, steerSources ...*protocol.MessageSource) {
	type convTargets struct {
		convID string
		author string
		msgIDs []string
	}
	byConv := make(map[string]*convTargets)
	var order []string
	collect := func(src *protocol.MessageSource) {
		if src == nil || src.Kind != protocol.MessageSourceConnector {
			return
		}
		convID := strings.TrimSpace(src.ConversationID)
		if convID == "" {
			return
		}
		entry, ok := byConv[convID]
		if !ok {
			entry = &convTargets{convID: convID}
			byConv[convID] = entry
			order = append(order, convID)
		}
		if a := strings.TrimSpace(src.Author); a != "" {
			entry.author = a
		}
		addMsgID := func(raw string) {
			mid := strings.TrimSpace(raw)
			if mid == "" {
				return
			}
			for _, existing := range entry.msgIDs {
				if existing == mid {
					return
				}
			}
			entry.msgIDs = append(entry.msgIDs, mid)
		}
		for _, mid := range src.MergedMessageIDs {
			addMsgID(mid)
		}
		addMsgID(src.ExternalMessageID)
	}
	collect(tr.Source)
	for _, src := range steerSources {
		collect(src)
	}
	if len(order) == 0 {
		return
	}

	ctx, cancel := context.WithTimeout(m.baseCtx, 2*time.Minute)
	defer cancel()

	for _, convID := range order {
		entry := byConv[convID]
		conv, err := m.deps.Store.GetExternalConversation(ctx, convID)
		if err != nil {
			continue
		}
		c, err := m.deps.Store.GetConnector(ctx, conv.ConnectorID)
		if err != nil || !c.Enabled {
			continue
		}
		p, ok := m.provider(c.Kind)
		if !ok {
			continue
		}
		// Only bound-group / Workstream threads whose conversation still matches the currently
		// bound group auto-mirror replies; personal captains running integration threads keep
		// explicit `ton connectors reply`, and rebinding never leaks into an old group.
		boundID, _ := m.boundGroup(ctx, c)
		if boundID == "" || strings.TrimSpace(conv.Meta.ChatID) != boundID || conv.ThreadID != c.BotID || th.ID != c.BotID {
			for _, mid := range entry.msgIDs {
				m.clearChatTypingForMessage(ctx, p, c, conv, mid)
			}
			continue
		}
		msgIDs := entry.msgIDs
		hasExplicitIDs := len(msgIDs) > 0
		if !hasExplicitIDs && strings.TrimSpace(conv.Meta.ReplyToMessageID) != "" {
			msgIDs = []string{strings.TrimSpace(conv.Meta.ReplyToMessageID)}
		}
		alreadyReplied := false
		for _, mid := range msgIDs {
			if m.isConversationReplied(conv.ID, mid) {
				alreadyReplied = true
				break
			}
		}
		if !alreadyReplied && !hasExplicitIDs && m.hasOutboundReplySince(ctx, conv.ID, tr.StartedAt) {
			alreadyReplied = true
		}
		if alreadyReplied {
			for _, mid := range msgIDs {
				m.clearChatTypingForMessage(ctx, p, c, conv, mid)
			}
			continue
		}
		targetMsgID := ""
		if len(msgIDs) > 0 {
			targetMsgID = msgIDs[len(msgIDs)-1]
			// Clear typing reactions on any earlier steered messages before replying to the latest one.
			for _, earlier := range msgIDs[:len(msgIDs)-1] {
				m.clearChatTypingForMessage(ctx, p, c, conv, earlier)
			}
		}
		switch status {
		case protocol.TurnStatusCompleted:
			reply := strings.TrimSpace(finalText)
			if reply == "" {
				m.clearChatTypingForMessage(ctx, p, c, conv, targetMsgID)
				continue
			}
			if _, err := m.ReplyWith(ctx, conv.ID, ReplyInput{Text: reply, ReplyToMessageID: targetMsgID}); err != nil {
				m.log.Printf("connector %s: mirror workstream reply to %s: %v", c.ID, conv.ID, err)
			}
		case protocol.TurnStatusFailed:
			reason := firstNonEmpty(tr.ErrorMessage, tr.ErrorCode, "turn failed")
			author := cleanProviderName(p, entry.author)
			m.setStatus(c.ID, protocol.ConnectorStatusRunning, "A message from "+firstNonEmpty(author, "the group")+" failed: "+reason)
			if _, err := m.ReplyWith(ctx, conv.ID, ReplyInput{Text: chatTurnFailedText, ReplyToMessageID: targetMsgID}); err != nil {
				m.log.Printf("connector %s: send failure notice to %s: %v", c.ID, conv.ID, err)
			}
		case protocol.TurnStatusCancelled:
			m.clearChatTypingForMessage(ctx, p, c, conv, targetMsgID)
		}
	}
}

// NotifyMessagesDropped clears typing reactions left on queued or setup-buffered connector
// messages that were withdrawn, dropped (e.g. removed Workstream member or synchronous StartTurn
// failure), or cancelled before launch. When notifyFailure is true on a still-bound Workstream
// group, it also posts the generic failure notice and records reason in the connector notice.
func (m *Manager) NotifyMessagesDropped(th protocol.Thread, sources []*protocol.MessageSource, notifyFailure bool, reason string) {
	if len(sources) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(m.baseCtx, 30*time.Second)
	defer cancel()
	for _, src := range sources {
		if src == nil || src.Kind != protocol.MessageSourceConnector {
			continue
		}
		convID := strings.TrimSpace(src.ConversationID)
		if convID == "" {
			continue
		}
		conv, err := m.deps.Store.GetExternalConversation(ctx, convID)
		if err != nil {
			continue
		}
		c, err := m.deps.Store.GetConnector(ctx, conv.ConnectorID)
		if err != nil || !c.Enabled {
			continue
		}
		p, ok := m.provider(c.Kind)
		if !ok {
			continue
		}
		targetMsgID := firstNonEmpty(strings.TrimSpace(src.ExternalMessageID), conv.Meta.ReplyToMessageID)
		for _, mid := range src.MergedMessageIDs {
			if trimmed := strings.TrimSpace(mid); trimmed != "" && trimmed != targetMsgID {
				m.clearChatTypingForMessage(ctx, p, c, conv, trimmed)
			}
		}
		boundID, _ := m.boundGroup(ctx, c)
		if notifyFailure && boundID != "" && strings.TrimSpace(conv.Meta.ChatID) == boundID && conv.ThreadID == th.ID {
			if reason != "" {
				author := cleanProviderName(p, src.Author)
				m.setStatus(c.ID, protocol.ConnectorStatusRunning, "A message from "+firstNonEmpty(author, "the group")+" could not start a turn: "+reason)
			}
			if _, rerr := m.replyChat(ctx, p, c, conv, ReplyInput{Text: chatTurnFailedText, ReplyToMessageID: targetMsgID}); rerr == nil {
				m.markConversationReplied(conv.ID, targetMsgID)
				m.logMessage(ctx, protocol.ConversationMessage{ConversationID: conv.ID, Direction: "out", SenderKind: "connector", Text: chatTurnFailedText})
				m.broadcast(c.ID, "")
			}
			continue
		}
		m.clearChatTypingForMessage(ctx, p, c, conv, targetMsgID)
	}
}
