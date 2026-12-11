package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"strings"
	"sync"
	"time"

	lark "github.com/larksuite/oapi-sdk-go/v3"
	larkcore "github.com/larksuite/oapi-sdk-go/v3/core"
	"github.com/larksuite/oapi-sdk-go/v3/event/dispatcher"
	larkcontact "github.com/larksuite/oapi-sdk-go/v3/service/contact/v3"
	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// LarkBot identifies the Lark app's bot user.
type LarkBot struct {
	OpenID string
	Name   string
}

// LarkAPI is the slice of the Lark OpenAPI the connector uses. The default implementation wraps
// the official SDK; tests use a fake.
type LarkAPI interface {
	// BotInfo returns the app's bot identity (also a credential check).
	BotInfo(ctx context.Context) (LarkBot, error)
	// Reply answers messageID with a message of msgType ("text" | "post") and JSON content,
	// returning the new message id.
	Reply(ctx context.Context, messageID, msgType, content string, inThread bool) (string, error)
	// ResolveEmails maps emails to open_ids (requires the contact:user.id:readonly scope).
	ResolveEmails(ctx context.Context, emails []string) (map[string]string, error)
}

// LarkStream is a running long connection that delivers events until ctx ends.
type LarkStream interface {
	Start(ctx context.Context) error
}

// LarkStreamHooks receives long-connection lifecycle callbacks.
type LarkStreamHooks struct {
	OnReady        func()
	OnReconnecting func()
	OnError        func(error)
}

// LarkStreamFactory opens a long connection that calls onMessage for each im.message.receive_v1 event.
type LarkStreamFactory func(cfg protocol.LarkConnectorConfig, onMessage func(context.Context, *larkim.P2MessageReceiveV1) error, hooks LarkStreamHooks) LarkStream

// LarkBaseURL returns the OpenAPI base URL for a connector domain ("feishu" default, or "lark").
func LarkBaseURL(domain string) string {
	if strings.EqualFold(strings.TrimSpace(domain), "lark") {
		return lark.LarkBaseUrl
	}
	return lark.FeishuBaseUrl
}

// --- SDK implementation ---

type sdkLarkAPI struct {
	client *lark.Client
}

func newSDKLarkAPI(cfg protocol.LarkConnectorConfig) LarkAPI {
	return &sdkLarkAPI{client: lark.NewClient(cfg.AppID, cfg.AppSecret,
		lark.WithOpenBaseUrl(LarkBaseURL(cfg.Domain)),
		lark.WithReqTimeout(20*time.Second),
		lark.WithLogLevel(larkcore.LogLevelError),
		lark.WithLogger(quietLarkLogger{}),
	)}
}

func (a *sdkLarkAPI) BotInfo(ctx context.Context) (LarkBot, error) {
	resp, err := a.client.Get(ctx, "/open-apis/bot/v3/info", nil, larkcore.AccessTokenTypeTenant)
	if err != nil {
		// Errors from fetching the tenant access token mean the app id/secret pair is wrong.
		var cePtr *larkcore.CodeError
		var ceVal larkcore.CodeError
		switch {
		case errors.As(err, &cePtr):
			ceVal = *cePtr
		case errors.As(err, &ceVal):
		default:
			return LarkBot{}, err
		}
		return LarkBot{}, fmt.Errorf("app ID or App Secret rejected (%s, code %d); check both on the app's Credentials page and the domain (feishu/lark)", ceVal.Msg, ceVal.Code)
	}
	var body struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Bot  struct {
			OpenID  string `json:"open_id"`
			AppName string `json:"app_name"`
		} `json:"bot"`
	}
	if err := json.Unmarshal(resp.RawBody, &body); err != nil {
		return LarkBot{}, fmt.Errorf("parse bot info (HTTP %d): %w", resp.StatusCode, err)
	}
	if body.Code != 0 {
		return LarkBot{}, fmt.Errorf("lark bot info: %s (code %d)", body.Msg, body.Code)
	}
	if body.Bot.OpenID == "" {
		return LarkBot{}, errors.New("lark bot info has no open_id: enable the Bot capability for this app")
	}
	return LarkBot{OpenID: body.Bot.OpenID, Name: body.Bot.AppName}, nil
}

func (a *sdkLarkAPI) Reply(ctx context.Context, messageID, msgType, content string, inThread bool) (string, error) {
	req := larkim.NewReplyMessageReqBuilder().
		MessageId(messageID).
		Body(larkim.NewReplyMessageReqBodyBuilder().
			MsgType(msgType).
			Content(content).
			ReplyInThread(inThread).
			Build()).
		Build()
	resp, err := a.client.Im.V1.Message.Reply(ctx, req)
	if err != nil {
		return "", err
	}
	if !resp.Success() {
		return "", fmt.Errorf("lark reply: %s (code %d)", resp.Msg, resp.Code)
	}
	if resp.Data != nil && resp.Data.MessageId != nil {
		return *resp.Data.MessageId, nil
	}
	return "", nil
}

func (a *sdkLarkAPI) ResolveEmails(ctx context.Context, emails []string) (map[string]string, error) {
	out := make(map[string]string, len(emails))
	if len(emails) == 0 {
		return out, nil
	}
	req := larkcontact.NewBatchGetIdUserReqBuilder().
		UserIdType("open_id").
		Body(larkcontact.NewBatchGetIdUserReqBodyBuilder().Emails(emails).Build()).
		Build()
	resp, err := a.client.Contact.V3.User.BatchGetId(ctx, req)
	if err != nil {
		return nil, err
	}
	if !resp.Success() {
		return nil, fmt.Errorf("resolve emails: %s (code %d)", resp.Msg, resp.Code)
	}
	if resp.Data != nil {
		for _, u := range resp.Data.UserList {
			if u != nil && u.Email != nil && u.UserId != nil && *u.UserId != "" {
				out[strings.ToLower(*u.Email)] = *u.UserId
			}
		}
	}
	return out, nil
}

type sdkLarkStream struct {
	client *larkws.Client
}

func newSDKLarkStream(cfg protocol.LarkConnectorConfig, onMessage func(context.Context, *larkim.P2MessageReceiveV1) error, hooks LarkStreamHooks) LarkStream {
	handler := dispatcher.NewEventDispatcher("", "").OnP2MessageReceiveV1(onMessage)
	handler.Config.Logger = quietLarkLogger{}
	opts := []larkws.ClientOption{
		larkws.WithEventHandler(handler),
		larkws.WithDomain(LarkBaseURL(cfg.Domain)),
		larkws.WithLogLevel(larkcore.LogLevelError),
		larkws.WithLogger(quietLarkLogger{}),
	}
	if hooks.OnReady != nil {
		opts = append(opts, larkws.WithOnReady(hooks.OnReady), larkws.WithOnReconnected(hooks.OnReady))
	}
	if hooks.OnReconnecting != nil {
		opts = append(opts, larkws.WithOnReconnecting(hooks.OnReconnecting))
	}
	if hooks.OnError != nil {
		opts = append(opts, larkws.WithOnError(hooks.OnError))
	}
	return &sdkLarkStream{client: larkws.NewClient(cfg.AppID, cfg.AppSecret, opts...)}
}

func (s *sdkLarkStream) Start(ctx context.Context) error { return s.client.Start(ctx) }

// quietLarkLogger keeps the SDK's errors in the server log and drops its chatter.
type quietLarkLogger struct{}

func (quietLarkLogger) Debug(context.Context, ...interface{}) {}
func (quietLarkLogger) Info(context.Context, ...interface{})  {}
func (quietLarkLogger) Warn(context.Context, ...interface{})  {}
func (quietLarkLogger) Error(_ context.Context, args ...interface{}) {
	log.Printf("[connectors] lark sdk: %v", fmt.Sprint(args...))
}

// --- Runner ---

type larkRunner struct {
	m    *Manager
	conn protocol.Connector
	cfg  protocol.LarkConnectorConfig

	bot     LarkBot
	allowed map[string]bool // open_id / union_id / user_id
	rep     *reporter
	notice  string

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

	allowed, unresolved := r.resolveAllowed(ctx, api)
	r.allowed = allowed
	switch {
	case len(allowed) == 0:
		r.notice = "No allowed users: every message is ignored. Add your open_id (ou_…) or email under Allowed users."
	case len(unresolved) > 0:
		r.notice = "Could not resolve " + strings.Join(unresolved, ", ") + " to open_ids (grant contact:user.id:readonly or use open_ids)."
	}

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

// resolveAllowed turns the configured allowed users (open_id, union_id, user_id or email) into a set
// of ids, resolving emails through the contact API.
func (r *larkRunner) resolveAllowed(ctx context.Context, api LarkAPI) (map[string]bool, []string) {
	allowed := make(map[string]bool)
	var emails []string
	for _, u := range normalizeList(r.cfg.AllowedUsers) {
		if strings.Contains(u, "@") {
			emails = append(emails, strings.ToLower(u))
			continue
		}
		allowed[u] = true
	}
	if len(emails) == 0 {
		return allowed, nil
	}
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	resolved, err := api.ResolveEmails(callCtx, emails)
	if err != nil {
		r.m.log.Printf("connector %s: resolve allowed emails: %v", r.conn.ID, err)
		return allowed, emails
	}
	var unresolved []string
	for _, e := range emails {
		if id := resolved[e]; id != "" {
			allowed[id] = true
		} else {
			unresolved = append(unresolved, e)
		}
	}
	return allowed, unresolved
}

// LarkMessage is a normalized im.message.receive_v1 event.
type LarkMessage struct {
	MessageID   string
	RootID      string
	ThreadID    string
	ChatID      string
	ChatType    string // "p2p" | "group"
	SenderIDs   []string
	SenderOpen  string
	SenderType  string
	Text        string
	MentionsBot bool
}

// NormalizeLarkMessage extracts the fields the connector needs, turns text/post content into plain
// text, strips the bot's @-mention and spells out other mentions as @Name.
func NormalizeLarkMessage(ev *larkim.P2MessageReceiveV1, botOpenID string) (LarkMessage, bool) {
	if ev == nil || ev.Event == nil || ev.Event.Message == nil {
		return LarkMessage{}, false
	}
	msg := ev.Event.Message
	out := LarkMessage{
		MessageID: deref(msg.MessageId),
		RootID:    deref(msg.RootId),
		ThreadID:  deref(msg.ThreadId),
		ChatID:    deref(msg.ChatId),
		ChatType:  deref(msg.ChatType),
	}
	if s := ev.Event.Sender; s != nil {
		out.SenderType = deref(s.SenderType)
		if s.SenderId != nil {
			out.SenderOpen = deref(s.SenderId.OpenId)
			for _, id := range []string{deref(s.SenderId.OpenId), deref(s.SenderId.UnionId), deref(s.SenderId.UserId)} {
				if id != "" {
					out.SenderIDs = append(out.SenderIDs, id)
				}
			}
		}
	}
	if out.MessageID == "" || out.ChatID == "" {
		return LarkMessage{}, false
	}

	text := larkContentText(deref(msg.MessageType), deref(msg.Content))
	for _, m := range msg.Mentions {
		if m == nil {
			continue
		}
		key := deref(m.Key)
		isBot := botOpenID != "" && m.Id != nil && deref(m.Id.OpenId) == botOpenID
		if isBot {
			out.MentionsBot = true
		}
		if key == "" {
			continue
		}
		replacement := ""
		if !isBot {
			replacement = "@" + strings.TrimSpace(deref(m.Name))
		}
		text = strings.ReplaceAll(text, key, replacement)
	}
	out.Text = strings.TrimSpace(collapseSpaces(text))
	return out, true
}

var spaceRunRe = regexp.MustCompile(`[ \t]{2,}`)

func collapseSpaces(s string) string {
	lines := strings.Split(s, "\n")
	for i, l := range lines {
		lines[i] = strings.TrimSpace(spaceRunRe.ReplaceAllString(l, " "))
	}
	return strings.Join(lines, "\n")
}

// larkContentText converts message content JSON to plain text.
func larkContentText(msgType, content string) string {
	switch msgType {
	case "text":
		var c struct {
			Text string `json:"text"`
		}
		if json.Unmarshal([]byte(content), &c) == nil {
			return c.Text
		}
	case "post":
		return larkPostText(content)
	case "image":
		return "[image]"
	case "file":
		var c struct {
			FileName string `json:"file_name"`
		}
		_ = json.Unmarshal([]byte(content), &c)
		return strings.TrimSpace("[file] " + c.FileName)
	case "audio":
		return "[audio]"
	case "media":
		return "[video]"
	case "sticker":
		return "[sticker]"
	case "interactive":
		return "[card]"
	}
	if msgType == "" {
		return ""
	}
	return "[" + msgType + " message]"
}

type larkPostNode struct {
	Tag    string `json:"tag"`
	Text   string `json:"text"`
	Href   string `json:"href"`
	UserID string `json:"user_id"`
	Name   string `json:"user_name"`
	Lang   string `json:"language"`
}

type larkPostBody struct {
	Title   string           `json:"title"`
	Content [][]larkPostNode `json:"content"`
}

func larkPostText(content string) string {
	var body larkPostBody
	if err := json.Unmarshal([]byte(content), &body); err != nil || (body.Title == "" && len(body.Content) == 0) {
		// Some payloads wrap the post in a locale key ({"zh_cn": {...}}).
		var byLocale map[string]larkPostBody
		if json.Unmarshal([]byte(content), &byLocale) != nil {
			return ""
		}
		for _, v := range byLocale {
			body = v
			break
		}
	}
	var sb strings.Builder
	if t := strings.TrimSpace(body.Title); t != "" {
		sb.WriteString(t + "\n")
	}
	for _, para := range body.Content {
		for _, n := range para {
			switch n.Tag {
			case "text", "md":
				sb.WriteString(n.Text)
			case "a":
				if n.Text != "" && n.Href != "" && n.Text != n.Href {
					sb.WriteString(n.Text + " (" + n.Href + ")")
				} else {
					sb.WriteString(firstNonEmpty(n.Href, n.Text))
				}
			case "at":
				sb.WriteString(firstNonEmpty(n.UserID, "@"+n.Name))
			case "code_block":
				sb.WriteString("\n```" + n.Lang + "\n" + n.Text + "\n```\n")
			case "img":
				sb.WriteString("[image]")
			case "media":
				sb.WriteString("[video]")
			default:
				sb.WriteString(n.Text)
			}
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

func (r *larkRunner) isAllowed(m LarkMessage) bool {
	for _, id := range m.SenderIDs {
		if r.allowed[id] {
			return true
		}
	}
	return false
}

// onMessage handles one im.message.receive_v1 event: filter, dedupe, then deliver asynchronously so
// the long connection acknowledges the event promptly.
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
	if !r.isAllowed(msg) {
		r.setNotice(fmt.Sprintf("Ignored a message from %s (not in allowed users). Add it to Allowed users to let them talk to the bot.", firstNonEmpty(msg.SenderOpen, "an unknown sender")))
		return nil
	}
	if msg.Text == "" {
		return nil
	}
	externalID := "lark:" + msg.MessageID
	if !r.m.claim(ctx, r.conn.ID, externalID) {
		return nil
	}
	in := larkInbound(msg)
	go func() {
		dctx, cancel := context.WithTimeout(r.m.baseCtx, 2*time.Minute)
		defer cancel()
		if _, err := r.m.deliver(dctx, r.conn, in); err != nil {
			r.m.log.Printf("connector %s: deliver lark message %s: %v", r.conn.ID, msg.MessageID, err)
			r.m.unclaim(r.conn.ID, externalID)
			r.rep.running("Last message could not reach the bot: " + err.Error())
		}
	}()
	return nil
}

// larkInbound maps a Lark message to a conversation: a direct chat is one conversation; in a group,
// each @-mention starts a conversation keyed by its thread root, and replies in that thread join it.
func larkInbound(msg LarkMessage) inbound {
	key := "lark:" + msg.ChatID
	where := "direct message"
	root := ""
	if msg.ChatType != "p2p" {
		root = firstNonEmpty(msg.RootID, msg.MessageID)
		key += ":" + root
		where = "group chat " + msg.ChatID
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
			Title:            where,
		},
	}
}

// --- Reply & test ---

// larkTextLimit is the largest chunk sent per Lark message (well under the 30 KB post limit).
const larkTextLimit = 6000

// LarkReplyPayloads converts reply text into Lark messages: plain text when short and free of
// markdown, otherwise post messages with a markdown node, split into chunks.
func LarkReplyPayloads(text string) []struct{ MsgType, Content string } {
	var out []struct{ MsgType, Content string }
	for _, chunk := range splitText(text, larkTextLimit) {
		if utf8Len(chunk) <= 1500 && !looksLikeMarkdown(chunk) {
			b, _ := json.Marshal(map[string]string{"text": chunk})
			out = append(out, struct{ MsgType, Content string }{"text", string(b)})
			continue
		}
		post := map[string]any{
			"zh_cn": map[string]any{
				"title":   "",
				"content": [][]map[string]string{{{"tag": "md", "text": chunk}}},
			},
		}
		b, _ := json.Marshal(post)
		out = append(out, struct{ MsgType, Content string }{"post", string(b)})
	}
	return out
}

var markdownRe = regexp.MustCompile("(?m)(```|\\*\\*|^#{1,6} |^\\s*[-*] |^\\s*\\d+\\. |\\[[^\\]]+\\]\\([^)]+\\)|`[^`]+`)")

func looksLikeMarkdown(s string) bool { return markdownRe.MatchString(s) }

func utf8Len(s string) int { return len([]rune(s)) }

func (m *Manager) replyLark(ctx context.Context, c protocol.Connector, conv protocol.ExternalConversation, text string) (protocol.ConnectorReplyResult, error) {
	target := firstNonEmpty(conv.Meta.ReplyToMessageID, conv.Meta.RootMessageID)
	if target == "" {
		return protocol.ConnectorReplyResult{}, errors.New("conversation has no Lark message to reply to")
	}
	api := m.larkAPI(c)
	inThread := conv.Meta.ChatType != "p2p" && conv.Meta.RootMessageID != "" && conv.Meta.RootMessageID != conv.Meta.ReplyToMessageID
	var ids []string
	for _, p := range LarkReplyPayloads(text) {
		id, err := api.Reply(ctx, target, p.MsgType, p.Content, inThread)
		if err != nil {
			return protocol.ConnectorReplyResult{ExternalIDs: ids}, err
		}
		if id != "" {
			ids = append(ids, id)
			_, _ = m.deps.Store.MarkConnectorMessage(ctx, c.ID, "lark:"+id)
		}
	}
	res := protocol.ConnectorReplyResult{ExternalIDs: ids}
	if len(ids) > 0 {
		res.ExternalMessageID = ids[len(ids)-1]
	}
	return res, nil
}

func (m *Manager) testLark(ctx context.Context, c protocol.Connector) protocol.ConnectorTestResult {
	if c.Lark == nil || strings.TrimSpace(c.Lark.AppID) == "" || strings.TrimSpace(c.Lark.AppSecret) == "" {
		return protocol.ConnectorTestResult{Message: "App ID and App Secret are required."}
	}
	callCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	bot, err := m.larkAPI(c).BotInfo(callCtx)
	if err != nil {
		return protocol.ConnectorTestResult{Message: "Lark rejected the credentials: " + err.Error()}
	}
	name := firstNonEmpty(bot.Name, "unnamed")
	msg := fmt.Sprintf("Connected as bot %q (%s).", name, bot.OpenID)
	res := protocol.ConnectorTestResult{OK: true, BotName: bot.Name}
	switch m.runnerStatus(c.ID) {
	case protocol.ConnectorStatusRunning:
		res.LongConnection = true
		msg = fmt.Sprintf("Connected as bot %q · long connection ready.", name)
	case protocol.ConnectorStatusStarting:
		msg += " The long connection is still opening."
	case protocol.ConnectorStatusError:
		msg += " Credentials work, but the long connection is failing: subscribe im.message.receive_v1 in long-connection mode and publish a version."
	default:
		if !c.Enabled {
			msg += " The connector is disabled, so no long connection is open."
		}
	}
	if len(normalizeList(c.Lark.AllowedUsers)) == 0 {
		msg += " No allowed users yet: every message will be ignored."
	}
	res.Message = msg
	return res
}

func deref(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
