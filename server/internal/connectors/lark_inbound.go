package connectors

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// How a Lark message reaches a bot:
//
//  1. Only people (never other apps), and in groups only messages that @-mention the bot.
//  2. Commands (/help, /issue) are answered by the connector itself and never reach the bot.
//  3. The sender must be linked to a galaxia user who is still a member of the connector's
//     workspace. An unlinked sender gets a one-time link in a direct message; it works only for
//     them: the person who opens it signs in to galaxia, then to Feishu/Lark for this bot's app,
//     and the account Lark confirms must be the sender (TON-131). Then the message that
//     triggered the link is delivered. A link is never moved to another galaxia account; /unlink
//     removes it. Linked senders who left the workspace get a polite refusal.
//  4. A direct chat is one conversation, a group chat is one conversation, and a topic inside a
//     group is a conversation of its own. Each runs in its own integration thread under the
//     captain (TON-75), never in the captain's main chat. In groups the bot also sees the group's
//     recent messages as read-only context. A paused conversation is logged but not answered.
//  5. The bot's turn sees the Lark ids (chat_id, chat_type, message_id, thread_id,
//     sender_open_id), images as attachments, and files by key (`galaxia connectors file`).
//  6. A "Typing" reaction sits on the sender's message until the bot replies.

const (
	// larkBindTTL is how long a binding link works. A newer link revokes the older ones.
	larkBindTTL = 15 * time.Minute
	// larkBindResend is the minimum gap between two links sent to the same sender.
	larkBindResend = 10 * time.Minute
	// larkBindPruneEvery and larkBindKeep: the manager clears held messages of expired links and
	// drops used or expired link rows on this timer.
	larkBindPruneEvery = 15 * time.Minute
	larkBindKeep       = 24 * time.Hour
	// larkGroupContextLimit is how many recent group messages the bot sees with an @-mention.
	larkGroupContextLimit = 12
	// larkGroupContextWindow bounds how old those messages may be.
	larkGroupContextWindow = 2 * time.Hour
	// larkTypingEmoji is the reaction shown while the bot works on a message.
	larkTypingEmoji = "Typing"
	// larkMaxInboundImages caps the images attached to one turn.
	larkMaxInboundImages = 4
	// larkHandleTimeout bounds one message's delivery, including waiting for a turn another
	// person started in the same chat to finish.
	larkHandleTimeout = 30 * time.Minute
)

// LarkIdentityStore links Lark senders to galaxia users (satisfied by *db.DB).
type LarkIdentityStore interface {
	// LinkedUser returns the user linked to externalID on a connector ("" when none).
	LinkedUser(ctx context.Context, connectorID, externalID string) (string, error)
	// IsWorkspaceMember reports whether userID belongs to workspaceID.
	IsWorkspaceMember(ctx context.Context, workspaceID, userID string) (bool, error)
	// IssueBindToken stores the hash of a new one-time link for externalID with the pending
	// message and revokes the sender's older open links, unless one was issued since `since`
	// (then it refreshes that link's pending message and reports false).
	IssueBindToken(ctx context.Context, connectorID, externalID, externalName, tokenHash string, pending json.RawMessage, expires, since time.Time) (bool, error)
	// MarkFirstMessage records the connector's first message from a person; true only the first time.
	MarkFirstMessage(ctx context.Context, connectorID string) (bool, error)
	// RevokeBindToken deletes an unused link, used when it could not be sent so that the next
	// message issues a fresh one instead of waiting out the resend interval.
	RevokeBindToken(ctx context.Context, connectorID, tokenHash string) error
}

// BindTokenPruner clears the held message of expired links and drops link rows older than
// maxAge. The manager prunes at start and on a timer when its identity store implements it.
type BindTokenPruner interface {
	PruneBindTokens(ctx context.Context, maxAge time.Duration) error
}

// LarkSenderUnlinker removes a sender's link for /unlink, returning the galaxia user it pointed
// at ("" when the sender was not linked).
type LarkSenderUnlinker interface {
	UnlinkSender(ctx context.Context, connectorID, externalID string) (string, error)
}

// IssueCreator files galaxia issues for /issue (satisfied by the API server).
type IssueCreator interface {
	CreateIssueFromChat(ctx context.Context, c protocol.Connector, userID, title, description string) (protocol.Issue, string, error)
}

// LarkPending is the message held while its sender links their account (stored with the link).
type LarkPending struct {
	MessageID  string      `json:"messageId"`
	RootID     string      `json:"rootId,omitempty"`
	ThreadID   string      `json:"threadId,omitempty"`
	ChatID     string      `json:"chatId"`
	ChatType   string      `json:"chatType"`
	SenderOpen string      `json:"senderOpenId"`
	Text       string      `json:"text"`
	MsgType    string      `json:"msgType,omitempty"`
	Media      []LarkMedia `json:"media,omitempty"`
}

func (p LarkPending) message() LarkMessage {
	return LarkMessage{
		MessageID: p.MessageID, RootID: p.RootID, ThreadID: p.ThreadID, ChatID: p.ChatID,
		ChatType: p.ChatType, SenderOpen: p.SenderOpen, SenderIDs: []string{p.SenderOpen},
		SenderType: "user", Text: p.Text, MsgType: p.MsgType, Media: p.Media, MentionsBot: true,
	}
}

func pendingFrom(m LarkMessage) LarkPending {
	return LarkPending{
		MessageID: m.MessageID, RootID: m.RootID, ThreadID: m.ThreadID, ChatID: m.ChatID,
		ChatType: m.ChatType, SenderOpen: m.SenderOpen, Text: m.Text, MsgType: m.MsgType, Media: m.Media,
	}
}

// --- Runner ---

type larkRunner struct {
	m    *Manager
	conn protocol.Connector
	cfg  protocol.LarkConnectorConfig

	bot    LarkBot
	rep    *reporter
	notice string

	noticeMu sync.Mutex
}

func (r *larkRunner) run(ctx context.Context, rep *reporter) error {
	r.rep = rep
	if strings.TrimSpace(r.cfg.AppID) == "" || strings.TrimSpace(r.cfg.AppSecret) == "" {
		return errors.New("lark app id and app secret are required")
	}
	api := r.m.larkAPI(r.conn)
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	bot, err := api.BotInfo(callCtx)
	cancel()
	if err != nil {
		return fmt.Errorf("lark credentials check failed: %w", err)
	}
	r.bot = bot

	stream := r.m.deps.NewLarkStream(r.cfg, r.onMessage, LarkStreamHooks{
		OnReady:        func() { rep.running(r.currentNotice()) },
		OnReconnecting: func() { rep.set(protocol.ConnectorStatusStarting, "Reconnecting to Lark…") },
		OnError: func(err error) {
			if err != nil && ctx.Err() == nil {
				rep.set(protocol.ConnectorStatusError, "Lark connection: "+err.Error())
			}
		},
	})
	err = stream.Start(ctx)
	if ctx.Err() != nil {
		return nil
	}
	if err == nil {
		err = errors.New("lark long connection closed")
	}
	return err
}

func (r *larkRunner) currentNotice() string {
	r.noticeMu.Lock()
	defer r.noticeMu.Unlock()
	return r.notice
}

func (r *larkRunner) setNotice(n string) {
	r.noticeMu.Lock()
	r.notice = n
	r.noticeMu.Unlock()
	r.rep.running(n)
}

// onMessage handles one im.message.receive_v1 event: filter and dedupe here, then do the slow
// work (identity, commands, delivery) asynchronously so the long connection acknowledges the
// event promptly.
func (r *larkRunner) onMessage(ctx context.Context, ev *larkim.P2MessageReceiveV1) error {
	msg, ok := NormalizeLarkMessage(ev, r.bot.OpenID)
	if !ok {
		return nil
	}
	if msg.SenderType != "" && msg.SenderType != "user" {
		return nil // other bots/apps: never answer (loop guard)
	}
	if msg.ChatType != "p2p" && !msg.MentionsBot {
		return nil // groups: only when the bot is @-mentioned
	}
	if msg.Text == "" && len(msg.Media) == 0 {
		return nil
	}
	externalID := "lark:" + msg.MessageID
	if !r.m.claim(ctx, r.conn.ID, externalID) {
		return nil
	}
	go func() {
		hctx, cancel := context.WithTimeout(r.m.baseCtx, larkHandleTimeout)
		defer cancel()
		if err := r.handle(hctx, msg); err != nil {
			r.m.log.Printf("connector %s: lark message %s: %v", r.conn.ID, msg.MessageID, err)
			r.m.unclaim(r.conn.ID, externalID)
			r.setNotice("Last message could not reach the bot: " + err.Error())
		}
	}()
	return nil
}

// handle runs the slow path for one claimed message.
func (r *larkRunner) handle(ctx context.Context, msg LarkMessage) error {
	if ids := r.m.deps.Identities; ids != nil {
		if first, err := ids.MarkFirstMessage(ctx, r.conn.ID); err == nil && first {
			r.m.broadcast(r.conn.ID, protocol.ConnectorStatusRunning)
		}
	}
	// /unlink works for anyone linked, before any other check: someone who left the workspace or
	// isn't on the access list can still take their account back.
	if name, _, ok := ParseLarkCommand(msg.Text); ok && name == "unlink" {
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
	return r.m.deliverLark(ctx, r.conn, msg, userID)
}

// identify returns the galaxia user behind a message. ok=false means the message stops here (a
// link was sent or the sender was refused). Every message runs the whole check again: the
// group-chat switch, the account link, workspace membership, and the connector's access policy
// (TON-90), so a change to any of them applies to the very next message. There is no way
// around the link: the legacy "allowed without linking" list is gone (TON-133 L6), and the
// turn runs as the person found here (TON-134).
func (r *larkRunner) identify(ctx context.Context, msg LarkMessage) (string, bool, error) {
	ids := r.m.deps.Identities
	policy := r.m.currentLarkAccess(ctx, r.conn.ID, r.cfg)
	if msg.ChatType != "p2p" && !*policy.GroupChats {
		r.replyNotice(ctx, msg, "I only answer direct messages here. Message me directly instead.")
		return "", false, nil
	}
	if ids == nil {
		r.setNotice(fmt.Sprintf("Ignored a message from %s: account linking isn't available on this server.", firstNonEmpty(msg.SenderOpen, "an unknown sender")))
		return "", false, nil
	}
	userID, err := ids.LinkedUser(ctx, r.conn.ID, msg.SenderOpen)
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
		r.replyNotice(ctx, msg, "Sorry, your galaxia account is no longer a member of the workspace this bot belongs to, so it can't take requests from you. Ask a workspace admin to invite you again.")
		return "", false, nil
	}
	if !LarkAccessAllows(policy, userID, msg) {
		r.replyNotice(ctx, msg, "Sorry, this bot is limited to specific people and groups, and you're not on the list. Ask whoever manages it in galaxia to add you.")
		return "", false, nil
	}
	return userID, true, nil
}

// currentLarkAccess reads the connector's access policy from the store, so an edit applies to
// the next message even before its runner restarts; it falls back to the runner's copy.
func (m *Manager) currentLarkAccess(ctx context.Context, connectorID string, cfg protocol.LarkConnectorConfig) protocol.LarkAccessPolicy {
	if fresh, err := m.deps.Store.GetConnector(ctx, connectorID); err == nil && fresh.Lark != nil {
		return fresh.Lark.EffectiveLarkAccess()
	}
	return cfg.EffectiveLarkAccess()
}

// LarkAccessAllows applies a connector's access policy to a linked workspace member (userID)
// writing msg. Members mode lets every member in; allowlist mode only listed people, or anyone
// writing from a listed group chat. The group-chat switch is checked before linking.
func LarkAccessAllows(p protocol.LarkAccessPolicy, userID string, msg LarkMessage) bool {
	if msg.ChatType != "p2p" && p.GroupChats != nil && !*p.GroupChats {
		return false
	}
	if p.Mode != protocol.LarkAccessAllowlist {
		return true
	}
	for _, id := range p.People {
		if strings.TrimSpace(id) == userID && userID != "" {
			return true
		}
	}
	if msg.ChatType != "p2p" {
		for _, g := range p.Groups {
			if strings.TrimSpace(g) == msg.ChatID && msg.ChatID != "" {
				return true
			}
		}
	}
	return false
}

// sendBindLink DMs an unlinked sender a one-time link to connect their galaxia account. The link
// is never posted in a group: there, the bot only says to check the direct chat.
func (r *larkRunner) sendBindLink(ctx context.Context, msg LarkMessage) error {
	base := strings.TrimRight(strings.TrimSpace(r.m.deps.PublicURL), "/")
	if base == "" {
		r.setNotice(fmt.Sprintf("%s wrote to the bot but is not linked, and this server has no public URL (GALAXIA_PUBLIC_URL) to send them a link.", firstNonEmpty(msg.SenderOpen, "Someone")))
		return nil
	}
	token, hash, err := newBindToken()
	if err != nil {
		return err
	}
	pending, _ := json.Marshal(pendingFrom(msg))
	now := time.Now()
	fresh, err := r.m.deps.Identities.IssueBindToken(ctx, r.conn.ID, msg.SenderOpen, "", hash, pending, now.Add(larkBindTTL), now.Add(-larkBindResend))
	if err != nil {
		return err
	}
	if !fresh {
		return nil // a link went out a moment ago; it now carries this newer message
	}
	link := base + "/lark/bind?token=" + url.QueryEscape(token)
	api := r.m.larkAPI(r.conn)
	text := "Hi! Before I can help, link your galaxia account (one time). Open this link and sign in:\n" + link +
		"\n\nThe link is only for you: it works once, expires in 15 minutes, and asks you to confirm with " + larkCloud(r.cfg.Domain) + ". I'll pick up your message as soon as you're linked."
	body, _ := json.Marshal(map[string]string{"text": text})
	if msg.ChatType == "p2p" {
		_, err = api.Reply(ctx, msg.MessageID, "text", string(body), false)
	} else {
		// A group: send the link privately (a DM by open_id) and keep the group reply generic.
		_, err = api.Send(ctx, "open_id", msg.SenderOpen, "text", string(body))
		if err == nil {
			note, _ := json.Marshal(map[string]string{"text": "I sent you a direct message to link your galaxia account first."})
			_, _ = api.Reply(ctx, msg.MessageID, "text", string(note), msg.ThreadID != "" || msg.RootID != "")
		}
	}
	if err != nil {
		// Without this the stored link would block a new one for larkBindResend while the sender
		// never received it.
		if rerr := r.m.deps.Identities.RevokeBindToken(context.WithoutCancel(ctx), r.conn.ID, hash); rerr != nil {
			r.m.log.Printf("connector %s: revoke unsent bind token: %v", r.conn.ID, rerr)
		}
		r.setNotice(fmt.Sprintf("Could not send the account link to %s: %v. They get a new link with their next message.", firstNonEmpty(msg.SenderOpen, "a new Lark user"), err))
		return fmt.Errorf("send binding link: %w", err)
	}
	r.setNotice("Sent a sign-in link to a new Lark user (" + msg.SenderOpen + "). Their message is delivered once they link their account.")
	return nil
}

// replyNotice answers a message with a short plain-text notice from the connector.
func (r *larkRunner) replyNotice(ctx context.Context, msg LarkMessage, text string) {
	body, _ := json.Marshal(map[string]string{"text": text})
	inThread := msg.ChatType != "p2p" && (msg.ThreadID != "" || msg.RootID != "")
	if _, err := r.m.larkAPI(r.conn).Reply(ctx, msg.MessageID, "text", string(body), inThread); err != nil {
		r.m.log.Printf("connector %s: notice reply: %v", r.conn.ID, err)
	}
}

// unlink answers /unlink: the sender's link to a galaxia account is removed (their next message
// gets a new link), and that account is told in galaxia.
func (r *larkRunner) unlink(ctx context.Context, msg LarkMessage) {
	u, ok := r.m.deps.Identities.(LarkSenderUnlinker)
	if !ok || msg.SenderOpen == "" {
		r.replyNotice(ctx, msg, "Unlinking isn't available on this server.")
		return
	}
	userID, err := u.UnlinkSender(ctx, r.conn.ID, msg.SenderOpen)
	if err != nil {
		r.m.log.Printf("connector %s: unlink %s: %v", r.conn.ID, msg.SenderOpen, err)
		r.replyNotice(ctx, msg, "Couldn't unlink right now. Please try again.")
		return
	}
	if userID == "" {
		r.replyNotice(ctx, msg, "This chat account isn't linked to a galaxia account.")
		return
	}
	r.replyNotice(ctx, msg, "Unlinked. I won't take requests from you until you link again; your next message gets a new link.")
	r.m.broadcast(r.conn.ID, "")
	if b := r.m.deps.Broadcaster; b != nil {
		b.BroadcastWorkspaceEvent(AccountLinkEvent(r.conn, userID, protocol.ConnectorAccountUnlinkedEvent, "", "chat"))
	}
}

// AccountLinkEvent is the notice for userID (only them) that a chat account was linked to or
// unlinked from their galaxia account (TON-131). via is "chat" or "settings" on unlinks.
func AccountLinkEvent(c protocol.Connector, userID, evType, externalName, via string) protocol.WorkspaceEvent {
	domain, botName := "", ""
	if c.Lark != nil {
		domain, botName = c.Lark.Domain, c.Lark.BotName
	}
	return protocol.WorkspaceEvent{
		WorkspaceID: c.WorkspaceID,
		OnlyUserID:  userID,
		Type:        evType,
		Linked: &protocol.ConnectorLinkedAccount{
			ConnectorID: c.ID, ConnectorName: firstNonEmpty(botName, c.Name), BotID: c.BotID, BotName: c.BotName,
			Cloud: larkCloud(domain), ExternalName: externalName, Via: via,
			CreatedAt: time.Now().UTC().Format(time.RFC3339),
		},
	}
}

func newBindToken() (token, hash string, err error) {
	b := make([]byte, 24)
	if _, err := rand.Read(b); err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, HashBindToken(token), nil
}

// HashBindToken is how a binding link token is stored and looked up.
func HashBindToken(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

// --- Commands ---

// ParseLarkCommand splits a chat command ("/issue Fix login\nmore") into its name and the rest.
// ok=false when the text is not a command.
func ParseLarkCommand(text string) (name, args string, ok bool) {
	t := strings.TrimSpace(text)
	if !strings.HasPrefix(t, "/") {
		return "", "", false
	}
	first, rest, _ := strings.Cut(t, "\n")
	fields := strings.Fields(first)
	if len(fields) == 0 {
		return "", "", false
	}
	name = strings.ToLower(strings.TrimPrefix(fields[0], "/"))
	if name == "" {
		return "", "", false
	}
	args = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(first), fields[0]))
	if rest = strings.TrimSpace(rest); rest != "" {
		if args != "" {
			args += "\n" + rest
		} else {
			args = "\n" + rest
		}
	}
	return name, args, true
}

// larkGenericIssueError is what the chat sees when /issue fails; the error itself goes to the
// connector notice, never into the chat.
const larkGenericIssueError = "Couldn't create the issue. Try again, or ask whoever manages this bot in galaxia."

const larkHelpText = "Talk to me in plain language and I'll get to work. In groups, @-mention me.\n\n" +
	"Commands:\n" +
	"/issue <title>  Create a galaxia issue. Lines after the first become its description.\n" +
	"/unlink  Unlink your galaxia account from this bot.\n" +
	"/help  Show this message."

// command answers /help and /issue. handled=false lets other text (including unknown
// "/something") through to the bot.
func (r *larkRunner) command(ctx context.Context, msg LarkMessage, userID string) (bool, error) {
	name, args, ok := ParseLarkCommand(msg.Text)
	if !ok {
		return false, nil
	}
	switch name {
	case "help":
		r.replyNotice(ctx, msg, larkHelpText)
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
			// The chat gets a plain message; the details only go to the connector notice (L10).
			r.m.log.Printf("connector %s: /issue: %v", r.conn.ID, err)
			r.setNotice("A /issue from chat failed: " + err.Error())
			r.replyNotice(ctx, msg, larkGenericIssueError)
			return true, nil
		}
		text := fmt.Sprintf("Created %s: %s", iss.Code, iss.Title)
		if link != "" {
			text += "\n" + link
		}
		r.replyNotice(ctx, msg, text)
		// Show the command and its answer in the conversation, and remember the issue came from it.
		if convID := r.m.commandConversation(ctx, r.conn, msg, userID); convID != "" {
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

// --- Delivery ---

// larkInbound maps a message to its conversation (see LarkConversationKey) and turn header. A
// reply goes to the latest message; in a topic it stays in the topic (RootMessageID).
func larkInbound(msg LarkMessage) inbound {
	key := LarkConversationKey(msg.ChatID, msg.ChatType, msg.ThreadID)
	where := "direct message"
	root := ""
	if msg.ChatType != "p2p" {
		where = "group chat " + msg.ChatID
		if msg.ThreadID != "" {
			root = firstNonEmpty(msg.RootID, msg.MessageID)
			where = "topic in group chat " + msg.ChatID
		}
	}
	return inbound{
		externalID:  "lark:" + msg.MessageID,
		externalKey: key,
		sender:      firstNonEmpty(msg.SenderOpen, "unknown"),
		where:       where,
		text:        msg.Text,
		meta: protocol.ExternalConversationMeta{
			ChatID:           msg.ChatID,
			ChatType:         msg.ChatType,
			RootMessageID:    root,
			ReplyToMessageID: msg.MessageID,
			ThreadID:         msg.ThreadID,
			SenderOpenID:     msg.SenderOpen,
			Title:            where,
		},
	}
}

// LarkIDsBlock is the line of Lark ids each turn sees, so a bot with its own Lark access can
// look the message up. Empty ids are left out.
func LarkIDsBlock(msg LarkMessage) string {
	parts := []string{}
	add := func(k, v string) {
		if strings.TrimSpace(v) != "" {
			parts = append(parts, k+"="+v)
		}
	}
	add("chat_id", msg.ChatID)
	add("chat_type", msg.ChatType)
	add("message_id", msg.MessageID)
	add("thread_id", msg.ThreadID)
	add("sender_open_id", msg.SenderOpen)
	if len(parts) == 0 {
		return ""
	}
	return "[lark ids: " + strings.Join(parts, " ") + "]"
}

// deliverLark builds the bot's message (context, ids, media) and hands it to the bot thread, with
// a typing reaction on the sender's message until the bot replies.
func (m *Manager) deliverLark(ctx context.Context, c protocol.Connector, msg LarkMessage, userID string) error {
	api := m.larkAPI(c)
	in := larkInbound(msg)
	in.userID = userID

	var body []string
	if msg.ChatType != "p2p" {
		if ctxBlock := m.larkGroupContext(ctx, api, c, msg); ctxBlock != "" {
			body = append(body, ctxBlock)
		}
	}
	if ids := LarkIDsBlock(msg); ids != "" {
		body = append(body, ids)
	}
	images, files := m.larkInboundMedia(ctx, api, c, msg)
	in.attachments = images
	text := msg.Text
	if len(files) > 0 {
		text = strings.TrimSpace(text + "\n" + strings.Join(files, "\n"))
	}
	body = append(body, text)
	in.text = strings.TrimSpace(strings.Join(body, "\n\n"))
	in.preview = msg.Text
	senderProf := m.larkSenderProfile(ctx, c, api, msg.SenderOpen)
	in.senderName = firstNonEmpty(senderProf.Name, m.larkLinkedName(ctx, c, msg.SenderOpen, userID))
	in.metaSender = firstNonEmpty(msg.SenderOpen, "unknown")
	if senderProf.Name != "" {
		in.metaSender = senderProf.Name + " (" + in.metaSender + ")"
	}
	if msg.ChatType == "p2p" {
		in.displayName = senderProf.Name
		in.avatarURL = senderProf.AvatarURL
	} else {
		chatProf := m.larkChatProfile(ctx, c, api, msg.ChatID)
		in.displayName = chatProf.Name
		in.avatarURL = chatProf.AvatarURL
	}
	if in.senderName != "" {
		in.sender = in.senderName + " (" + firstNonEmpty(msg.SenderOpen, "unknown") + ")"
	}
	// Paused by the owner: log the message and say so once in the chat, without the captain.
	in.onPaused = func() {
		body, _ := json.Marshal(map[string]string{"text": "This conversation is paused in galaxia, so I'm not answering here for now."})
		if _, err := api.Reply(ctx, msg.MessageID, "text", string(body), msg.ChatType != "p2p" && msg.ThreadID != ""); err != nil {
			m.log.Printf("connector %s: paused notice: %v", c.ID, err)
		}
	}

	// One typing indicator per conversation: drop the one on an earlier, still unanswered message.
	if prev, ok := m.findConversation(ctx, c.ID, in.externalKey); ok {
		m.clearLarkTyping(ctx, api, prev)
	}
	reactionID := ""
	if id, err := api.AddReaction(ctx, msg.MessageID, larkTypingEmoji); err == nil {
		reactionID = id
	}
	if reactionID != "" {
		in.meta.TypingMessageID = msg.MessageID
		in.meta.TypingReactionID = reactionID
	}
	if _, err := m.deliver(ctx, c, in); err != nil {
		if reactionID != "" {
			_ = api.RemoveReaction(context.WithoutCancel(ctx), msg.MessageID, reactionID)
		}
		if errors.Is(err, ErrConversationPaused) {
			return nil
		}
		return err
	}
	return nil
}

// larkGroupContext renders the group's recent messages before msg as read-only context. Lark only
// lists a group's history to apps holding im:message.group_msg, a sensitive scope that QR setup
// does not request; without it (or on any other failure) the context is left out.
func (m *Manager) larkGroupContext(ctx context.Context, api LarkAPI, c protocol.Connector, msg LarkMessage) string {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	hist, err := api.RecentMessages(cctx, msg.ChatID, larkGroupContextLimit+1)
	if err != nil {
		m.log.Printf("connector %s: group context for %s unavailable (needs im:message.group_msg): %v", c.ID, msg.ChatID, err)
		return ""
	}
	return FormatLarkGroupContext(hist, msg.MessageID, time.Now())
}

// FormatLarkGroupContext renders history (newest first, as Lark returns it) oldest first,
// leaving out the current message and anything older than the context window.
func FormatLarkGroupContext(hist []LarkHistoryMessage, currentID string, now time.Time) string {
	var lines []string
	for _, h := range hist {
		if h.MessageID == currentID {
			continue
		}
		if !h.CreateTime.IsZero() && now.Sub(h.CreateTime) > larkGroupContextWindow {
			continue
		}
		text := strings.TrimSpace(collapseSpaces(larkContentText(h.MsgType, h.Content)))
		if text == "" {
			continue
		}
		who := firstNonEmpty(h.SenderID, "someone")
		if h.SenderType == "app" {
			who = "bot " + who
		}
		stamp := ""
		if !h.CreateTime.IsZero() {
			stamp = h.CreateTime.UTC().Format("15:04") + " "
		}
		lines = append(lines, fmt.Sprintf("%s%s: %s", stamp, who, truncateRunes(strings.ReplaceAll(text, "\n", " "), 300)))
		if len(lines) >= larkGroupContextLimit {
			break
		}
	}
	if len(lines) == 0 {
		return ""
	}
	// Lark lists newest first; show them in reading order.
	for i, j := 0, len(lines)-1; i < j; i, j = i+1, j-1 {
		lines[i], lines[j] = lines[j], lines[i]
	}
	return "[recent group messages, for context only, oldest first]\n" + strings.Join(lines, "\n") + "\n[end of context]"
}

// larkInboundMedia downloads the message's images as turn attachments (up to a few, each within
// the harness image limit) and lists its files by key so the bot can fetch them on demand.
func (m *Manager) larkInboundMedia(ctx context.Context, api LarkAPI, c protocol.Connector, msg LarkMessage) ([]protocol.TurnAttachment, []string) {
	var images []protocol.TurnAttachment
	var files []string
	for i, md := range msg.Media {
		switch md.Kind {
		case "image":
			if len(images) >= larkMaxInboundImages {
				files = append(files, fmt.Sprintf("[image %s: more images than fit in one turn; fetch with `galaxia connectors file <conversationId> %s --message %s`]", md.Key, md.Key, msg.MessageID))
				continue
			}
			rctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			res, err := api.Resource(rctx, msg.MessageID, md.Key, "image")
			cancel()
			if err != nil {
				m.log.Printf("connector %s: download image %s: %v", c.ID, md.Key, err)
				files = append(files, "[image could not be downloaded: "+err.Error()+"]")
				continue
			}
			mime := imageMime(res)
			if mime == "" || len(res.Data) > LarkMaxImageBytes {
				files = append(files, fmt.Sprintf("[image %s (%s) not attached; fetch with `galaxia connectors file <conversationId> %s --message %s`]", md.Key, firstNonEmpty(mime, "unsupported type"), md.Key, msg.MessageID))
				continue
			}
			size := int64(len(res.Data))
			images = append(images, protocol.TurnAttachment{
				ID:       fmt.Sprintf("lark-%s-%d", msg.MessageID, i),
				Kind:     "image",
				Name:     firstNonEmpty(res.FileName, md.Key+imageExt(mime)),
				MimeType: mime,
				DataURL:  "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(res.Data),
				Size:     &size,
			})
		case "file":
			files = append(files, fmt.Sprintf("[file %q key=%s: download with `galaxia connectors file <conversationId> %s --message %s`]", firstNonEmpty(md.Name, "file"), md.Key, md.Key, msg.MessageID))
		}
	}
	return images, files
}

func imageMime(res LarkResource) string {
	mime := strings.ToLower(res.MimeType)
	switch mime {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return mime
	case "image/jpg":
		return "image/jpeg"
	}
	sniffed := http.DetectContentType(res.Data)
	switch sniffed {
	case "image/png", "image/jpeg", "image/gif", "image/webp":
		return sniffed
	}
	return ""
}

func imageExt(mime string) string {
	switch mime {
	case "image/png":
		return ".png"
	case "image/jpeg":
		return ".jpg"
	case "image/gif":
		return ".gif"
	case "image/webp":
		return ".webp"
	}
	return ""
}

// DeliverLinkedLark delivers the message held while its sender linked their account, now as
// userID. It replies with an error notice in the chat when delivery fails.
func (m *Manager) DeliverLinkedLark(ctx context.Context, connectorID string, p LarkPending, userID string) error {
	c, err := m.deps.Store.GetConnector(ctx, connectorID)
	if err != nil {
		return err
	}
	if !c.Enabled || c.Kind != protocol.ConnectorKindLark {
		return ErrConnectorDisabled
	}
	msg := p.message()
	r := &larkRunner{m: m, conn: c, rep: &reporter{m: m, id: c.ID}}
	if c.Lark != nil {
		r.cfg = *c.Lark
	}
	// The held message faces the same access policy as any other (TON-90).
	if !LarkAccessAllows(r.cfg.EffectiveLarkAccess(), userID, msg) {
		r.replyNotice(ctx, msg, "You're linked, but this bot is limited to specific people and groups, and you're not on the list. Ask whoever manages it in galaxia to add you.")
		return nil
	}
	if msg.ChatType == "p2p" {
		linked := "You're linked"
		if name := r.m.galaxiaUserProfile(ctx, userID).Name; name != "" {
			linked += " to " + name + "'s galaxia account"
		}
		r.replyNotice(ctx, msg, linked+". Working on your message now. Not you? Send /unlink.")
	} else {
		// A group sees only that work started; who the account belongs to goes by DM.
		r.replyNotice(ctx, msg, "You're linked. Working on your message now.")
		if err := m.NotifyLarkLinked(ctx, connectorID, msg.SenderOpen, userID); err != nil {
			m.log.Printf("connector %s: linked notice: %v", c.ID, err)
		}
	}
	if handled, err := r.command(ctx, msg, userID); handled || err != nil {
		return err
	}
	if err := m.deliverLark(ctx, c, msg, userID); err != nil {
		m.log.Printf("connector %s: deliver held message %s: %v", c.ID, p.MessageID, err)
		r.replyNotice(ctx, msg, "Linked, but your message could not reach the bot. Please send it again.")
		return err
	}
	return nil
}

// NotifyLarkLinked tells a sender in a direct message that their chat account is now linked to
// userID's galaxia account, for links that deliver no held message (DeliverLinkedLark says it
// otherwise). Nothing is sent for a paused connector.
func (m *Manager) NotifyLarkLinked(ctx context.Context, connectorID, openID, userID string) error {
	c, err := m.deps.Store.GetConnector(ctx, connectorID)
	if err != nil {
		return err
	}
	if !c.Enabled || c.Kind != protocol.ConnectorKindLark || openID == "" {
		return ErrConnectorDisabled
	}
	text := "Your chat account is now linked"
	if name := m.galaxiaUserProfile(ctx, userID).Name; name != "" {
		text += " to " + name + "'s galaxia account"
	}
	text += ". Not you? Send /unlink."
	body, _ := json.Marshal(map[string]string{"text": text})
	_, err = m.larkAPI(c).Send(ctx, "open_id", openID, "text", string(body))
	return err
}

// ConversationFinder looks a conversation up by its external key (satisfied by *db.DB).
type ConversationFinder interface {
	GetExternalConversationByKey(ctx context.Context, connectorID, externalKey string) (protocol.ExternalConversation, error)
}

func (m *Manager) findConversation(ctx context.Context, connectorID, key string) (protocol.ExternalConversation, bool) {
	f, ok := m.deps.Store.(ConversationFinder)
	if !ok {
		return protocol.ExternalConversation{}, false
	}
	conv, err := f.GetExternalConversationByKey(ctx, connectorID, key)
	return conv, err == nil
}
