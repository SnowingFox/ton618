package connectors

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/SnowingFox/ton618/server/internal/errkind"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// --- Provider-agnostic delivery, media, and profiles ---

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
func (m *Manager) deliverChat(ctx context.Context, p ChatProvider, c protocol.Connector, msg ChatMessage, userID, boundGroupName string) error {
	in := chatInbound(p, msg)
	in.userID = userID
	in.boundGroupName = boundGroupName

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
			m.log.Printf("connector %s: paused notice: %s", c.ID, errkind.Of(err))
		}
	}

	in.onHeld = func() {
		if err := p.SendNotice(ctx, c, msg, protocol.TurnHoldMessage); err != nil {
			m.log.Printf("connector %s: update notice: %s", c.ID, errkind.Of(err))
		}
	}

	var typing ChatTypingHandle
	if tp, ok := p.(ChatTypingProvider); ok {
		// For personal-captain chats (not bound workstreams with queued turns), keep
		// one typing reaction per conversation by clearing an earlier unanswered message's reaction.
		if !c.IsWorkstreamsScope() {
			if boundID, _ := m.boundGroup(ctx, c); boundID == "" {
				if prev, found := m.findConversation(ctx, c.ID, in.externalKey); found {
					m.clearChatTyping(ctx, p, c, prev)
				}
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
				m.log.Printf("connector %s: download image %s: %s", c.ID, md.Key, errkind.Of(err))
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
					m.log.Printf("connector %s: save image attachment %s: %s (falling back to inline)", c.ID, md.Key, errkind.Of(serr))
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
					m.log.Printf("connector %s: download file %s: %s", c.ID, md.Key, errkind.Of(err))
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
						m.log.Printf("connector %s: save file attachment %s: %s", c.ID, md.Key, errkind.Of(serr))
					}
				}
			}
			files = append(files, fmt.Sprintf("[file %q key=%s: download with `ton connectors file <conversationId> %s --message %s`]", fileName, md.Key, md.Key, msg.MessageID))
		}
	}
	return attachments, files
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
	if !c.IsWorkstreamsScope() && m.integrationsEnabled(ctx, c) {
		threadID = ""
	}
	conv, err := m.deps.Store.UpsertExternalConversation(ctx, protocol.ExternalConversation{
		ConnectorID: c.ID, ExternalKey: in.externalKey, ThreadID: threadID, Meta: meta,
		DisplayName: in.displayName, AvatarURL: in.avatarURL,
	})
	if err != nil {
		m.log.Printf("connector %s: command conversation: %s", c.ID, errkind.Of(err))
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
	target, err := m.resolveChatTarget(ctx, p, c, msg)
	if err != nil {
		return err
	}
	if target.refusal != "" {
		r.replyNotice(ctx, msg, "You're linked, but "+strings.ToLower(target.refusal[:1])+target.refusal[1:])
		return nil
	}
	if target.workstream && !protocol.IsWorkstreamMember(target.thread, userID) {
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
			m.log.Printf("connector %s: linked notice: %s", c.ID, errkind.Of(err))
		}
	}
	routed := c
	routed.BotID = target.botID(c)
	if handled, err := r.command(ctx, routed, msg, userID); handled || err != nil {
		return err
	}
	if err := m.deliverChat(ctx, p, routed, msg, userID, target.boundGroupName); err != nil {
		m.log.Printf("connector %s: deliver held message %s: %s", c.ID, msg.MessageID, errkind.Of(err))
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
