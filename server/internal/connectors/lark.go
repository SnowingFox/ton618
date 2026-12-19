package connectors

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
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
	// Reply answers messageID with a message of msgType ("text" | "post" | "interactive" |
	// "image" | "file") and JSON content, returning the new message id.
	Reply(ctx context.Context, messageID, msgType, content string, inThread bool) (string, error)
	// Send posts a new message to receiveID of receiveIDType ("chat_id" | "open_id"), returning its id.
	Send(ctx context.Context, receiveIDType, receiveID, msgType, content string) (string, error)
	// ResolveEmails maps emails to open_ids (requires the contact:user.id:readonly scope).
	ResolveEmails(ctx context.Context, emails []string) (map[string]string, error)
	// RecentMessages returns a chat's newest messages, newest first.
	RecentMessages(ctx context.Context, chatID string, limit int) ([]LarkHistoryMessage, error)
	// Resource downloads an image ("image") or file ("file") attached to a message.
	Resource(ctx context.Context, messageID, fileKey, kind string) (LarkResource, error)
	// UploadImage and UploadFile store media for outbound messages and return its key.
	UploadImage(ctx context.Context, data []byte) (string, error)
	UploadFile(ctx context.Context, name string, data []byte) (string, error)
	// AddReaction puts an emoji reaction on a message and returns the reaction id.
	AddReaction(ctx context.Context, messageID, emoji string) (string, error)
	RemoveReaction(ctx context.Context, messageID, reactionID string) error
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

// LarkProfile is a resolved display name and avatar URL for a Lark person or chat.
type LarkProfile struct {
	Name      string
	AvatarURL string
}

// ChatProfile returns a chat's name and avatar URL (GET /open-apis/im/v1/chats/{chat_id}).
func (a *sdkLarkAPI) ChatProfile(ctx context.Context, chatID string) (LarkProfile, error) {
	resp, err := a.client.Get(ctx, "/open-apis/im/v1/chats/"+url.PathEscape(chatID), nil, larkcore.AccessTokenTypeTenant)
	if err != nil {
		return LarkProfile{}, err
	}
	var body struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			Name   string `json:"name"`
			Avatar string `json:"avatar"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp.RawBody, &body); err != nil {
		return LarkProfile{}, err
	}
	if isLarkScopeCode(body.Code) {
		return LarkProfile{}, ErrLarkChatScope
	}
	if body.Code != 0 {
		return LarkProfile{}, fmt.Errorf("chat info: %s (code %d)", body.Msg, body.Code)
	}
	return LarkProfile{
		Name:      strings.TrimSpace(body.Data.Name),
		AvatarURL: strings.TrimSpace(body.Data.Avatar),
	}, nil
}

// ChatName returns a chat's name (GET /open-apis/im/v1/chats/{chat_id}).
func (a *sdkLarkAPI) ChatName(ctx context.Context, chatID string) (string, error) {
	p, err := a.ChatProfile(ctx, chatID)
	return p.Name, err
}

// UserProfile returns a user's display name and avatar URL. GET /open-apis/contact/v3/users/{open_id}
// answers with code 0 even without a contact scope, but then leaves name and avatar out; those
// fields need contact:user.base:readonly (and the user inside the app's contact data range). When
// they are missing it falls back to POST /open-apis/contact/v3/users/basic_batch, which returns
// just the name, ignores the data range, and needs contact:user.basic_profile:readonly. With
// neither scope the error is ErrLarkContactScope.
func (a *sdkLarkAPI) UserProfile(ctx context.Context, openID string) (LarkProfile, error) {
	resp, err := a.client.Get(ctx, "/open-apis/contact/v3/users/"+url.PathEscape(openID)+"?user_id_type=open_id", nil, larkcore.AccessTokenTypeTenant)
	if err != nil {
		return LarkProfile{}, err
	}
	var body struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			User struct {
				Name   string `json:"name"`
				EnName string `json:"en_name"`
				Avatar struct {
					Avatar72     string `json:"avatar_72"`
					Avatar240    string `json:"avatar_240"`
					Avatar640    string `json:"avatar_640"`
					AvatarOrigin string `json:"avatar_origin"`
				} `json:"avatar"`
			} `json:"user"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp.RawBody, &body); err != nil {
		return LarkProfile{}, err
	}
	var p LarkProfile
	if body.Code == 0 {
		u := body.Data.User
		p = LarkProfile{
			Name:      strings.TrimSpace(firstNonEmpty(u.Name, u.EnName)),
			AvatarURL: strings.TrimSpace(firstNonEmpty(u.Avatar.Avatar240, u.Avatar.Avatar72, u.Avatar.Avatar640, u.Avatar.AvatarOrigin)),
		}
	}
	if p.Name != "" {
		return p, nil
	}
	name, berr := a.basicUserName(ctx, openID)
	if berr == nil && name != "" {
		p.Name = name
		return p, nil
	}
	// A missing scope is the actionable answer (adding it fixes the name), even when the full
	// lookup failed for another reason such as the user being outside the contact data range.
	if errors.Is(berr, ErrLarkContactScope) || isLarkScopeCode(body.Code) {
		return LarkProfile{}, ErrLarkContactScope
	}
	if body.Code != 0 {
		return LarkProfile{}, fmt.Errorf("user info: %s (code %d)", body.Msg, body.Code)
	}
	if berr != nil {
		return LarkProfile{}, berr
	}
	return LarkProfile{}, ErrLarkContactScope
}

// basicUserName returns a user's name (POST /open-apis/contact/v3/users/basic_batch).
func (a *sdkLarkAPI) basicUserName(ctx context.Context, openID string) (string, error) {
	resp, err := a.client.Post(ctx, "/open-apis/contact/v3/users/basic_batch?user_id_type=open_id",
		map[string][]string{"user_ids": {openID}}, larkcore.AccessTokenTypeTenant)
	if err != nil {
		return "", err
	}
	var body struct {
		Code int    `json:"code"`
		Msg  string `json:"msg"`
		Data struct {
			Users []struct {
				UserID string `json:"user_id"`
				Name   string `json:"name"`
			} `json:"users"`
		} `json:"data"`
	}
	if err := json.Unmarshal(resp.RawBody, &body); err != nil {
		return "", err
	}
	if isLarkScopeCode(body.Code) {
		return "", ErrLarkContactScope
	}
	if body.Code != 0 {
		return "", fmt.Errorf("user name: %s (code %d)", body.Msg, body.Code)
	}
	for _, u := range body.Data.Users {
		if name := strings.TrimSpace(u.Name); name != "" {
			return name, nil
		}
	}
	return "", nil
}

// ErrLarkContactScope means the app may not read people's names: it lacks
// contact:user.base:readonly and contact:user.basic_profile:readonly (LarkContactScopes).
var ErrLarkContactScope = errors.New("lark app lacks a contact scope to read user names")

// ErrLarkChatScope means the app may not read group chats' names (it lacks im:chat:readonly).
var ErrLarkChatScope = errors.New("lark app lacks im:chat:readonly to read chat names")

// LarkContactScopes are the scopes that let a bot show people's names and avatars.
var LarkContactScopes = []string{"contact:user.base:readonly", "contact:user.basic_profile:readonly"}

// isLarkScopeCode reports whether a Lark error code means a missing app scope
// (99991672: "Access denied. One of the following scopes is required", 99991679: user scope).
func isLarkScopeCode(code int) bool {
	return code == 99991672 || code == 99991679
}

// UserName returns a user's name (GET /open-apis/contact/v3/users/{open_id}); needs a contact scope.
func (a *sdkLarkAPI) UserName(ctx context.Context, openID string) (string, error) {
	p, err := a.UserProfile(ctx, openID)
	return p.Name, err
}

// newLarkEventDispatcher routes the events a QR-created app is subscribed to. Reactions arrive
// because the app may add the "Typing" reaction (im:message.reactions:write_only); they carry
// nothing the connector uses, so they get no-op handlers instead of the SDK logging
// "not found handler" for every one.
func newLarkEventDispatcher(onMessage func(context.Context, *larkim.P2MessageReceiveV1) error) *dispatcher.EventDispatcher {
	handler := dispatcher.NewEventDispatcher("", "").
		OnP2MessageReceiveV1(onMessage).
		OnP2MessageReactionCreatedV1(func(context.Context, *larkim.P2MessageReactionCreatedV1) error { return nil }).
		OnP2MessageReactionDeletedV1(func(context.Context, *larkim.P2MessageReactionDeletedV1) error { return nil })
	handler.Config.Logger = quietLarkLogger{}
	return handler
}

type sdkLarkStream struct {
	client *larkws.Client
}

func newSDKLarkStream(cfg protocol.LarkConnectorConfig, onMessage func(context.Context, *larkim.P2MessageReceiveV1) error, hooks LarkStreamHooks) LarkStream {
	handler := newLarkEventDispatcher(onMessage)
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

// The runner lives in lark_inbound.go.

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
	// MsgType is the Lark message type (text, post, image, file, ...).
	MsgType string
	// Media lists the images and files the message carries (image_key / file_key).
	Media []LarkMedia
}

// LarkMedia is an image or file attached to an inbound message.
type LarkMedia struct {
	Kind string // "image" | "file"
	Key  string // image_key or file_key
	Name string // file name (files only)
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

	out.MsgType = deref(msg.MessageType)
	out.Media = larkContentMedia(out.MsgType, deref(msg.Content))
	text := larkContentText(out.MsgType, deref(msg.Content))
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
	Tag      string `json:"tag"`
	Text     string `json:"text"`
	Href     string `json:"href"`
	UserID   string `json:"user_id"`
	Name     string `json:"user_name"`
	Lang     string `json:"language"`
	ImageKey string `json:"image_key"`
	FileKey  string `json:"file_key"`
}

type larkPostBody struct {
	Title   string           `json:"title"`
	Content [][]larkPostNode `json:"content"`
}

// parseLarkPost decodes post content, plain or wrapped in a locale key ({"zh_cn": {...}}).
func parseLarkPost(content string) larkPostBody {
	var body larkPostBody
	if err := json.Unmarshal([]byte(content), &body); err != nil || (body.Title == "" && len(body.Content) == 0) {
		var byLocale map[string]larkPostBody
		if json.Unmarshal([]byte(content), &byLocale) != nil {
			return larkPostBody{}
		}
		for _, v := range byLocale {
			return v
		}
	}
	return body
}

func larkPostText(content string) string {
	body := parseLarkPost(content)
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

// larkContentMedia lists the images and files in message content: the image of an image
// message, the file of a file message, and the images inside a post.
func larkContentMedia(msgType, content string) []LarkMedia {
	switch msgType {
	case "image":
		var c struct {
			ImageKey string `json:"image_key"`
		}
		if json.Unmarshal([]byte(content), &c) == nil && c.ImageKey != "" {
			return []LarkMedia{{Kind: "image", Key: c.ImageKey}}
		}
	case "file":
		var c struct {
			FileKey  string `json:"file_key"`
			FileName string `json:"file_name"`
		}
		if json.Unmarshal([]byte(content), &c) == nil && c.FileKey != "" {
			return []LarkMedia{{Kind: "file", Key: c.FileKey, Name: c.FileName}}
		}
	case "post":
		body := parseLarkPost(content)
		var out []LarkMedia
		for _, para := range body.Content {
			for _, n := range para {
				if n.Tag == "img" && n.ImageKey != "" {
					out = append(out, LarkMedia{Kind: "image", Key: n.ImageKey})
				}
			}
		}
		return out
	}
	return nil
}

// --- Reply & test ---

// larkTextLimit is the largest chunk sent per Lark message (well under the 30 KB message limit).
const larkTextLimit = 6000

// LarkPayload is one outbound Lark message.
type LarkPayload struct{ MsgType, Content string }

// LarkReplyPayloads converts reply text into Lark messages: plain text when short and free of
// markdown, otherwise interactive cards with a markdown element, split into chunks. imageKeys
// (already uploaded) go into the last card; with no text they are sent as image messages.
func LarkReplyPayloads(text string, imageKeys ...string) []LarkPayload {
	var out []LarkPayload
	chunks := splitText(text, larkTextLimit)
	if len(chunks) == 0 {
		for _, k := range imageKeys {
			b, _ := json.Marshal(map[string]string{"image_key": k})
			out = append(out, LarkPayload{"image", string(b)})
		}
		return out
	}
	for i, chunk := range chunks {
		last := i == len(chunks)-1
		if utf8Len(chunk) <= 1500 && !looksLikeMarkdown(chunk) && !(last && len(imageKeys) > 0) {
			b, _ := json.Marshal(map[string]string{"text": chunk})
			out = append(out, LarkPayload{"text", string(b)})
			continue
		}
		var keys []string
		if last {
			keys = imageKeys
		}
		out = append(out, LarkPayload{"interactive", LarkCard(chunk, keys)})
	}
	return out
}

// LarkCard builds a card (JSON 2.0) with a markdown body and images below it. The chat list
// preview shows the first line of the text.
func LarkCard(markdown string, imageKeys []string) string {
	elements := []map[string]any{}
	if strings.TrimSpace(markdown) != "" {
		elements = append(elements, map[string]any{"tag": "markdown", "content": markdown})
	}
	for _, k := range imageKeys {
		elements = append(elements, map[string]any{
			"tag": "img", "img_key": k, "alt": map[string]string{"tag": "plain_text", "content": ""},
		})
	}
	card := map[string]any{
		"schema": "2.0",
		"config": map[string]any{
			"width_mode": "fill",
			"summary":    map[string]string{"content": truncateRunes(firstLine(markdown), 60)},
		},
		"body": map[string]any{"elements": elements},
	}
	b, _ := json.Marshal(card)
	return string(b)
}

var markdownRe = regexp.MustCompile("(?m)(```|\\*\\*|^#{1,6} |^\\s*[-*] |^\\s*\\d+\\. |\\[[^\\]]+\\]\\([^)]+\\)|`[^`]+`|^\\|.*\\|\\s*$)")

func looksLikeMarkdown(s string) bool { return markdownRe.MatchString(s) }

func utf8Len(s string) int { return len([]rune(s)) }

// ReplyFile is an image or file an agent sends with a reply.
type ReplyFile struct {
	Name string
	Data []byte
}

// ReplyInput is what an agent sends to an external conversation.
type ReplyInput struct {
	Text  string
	Files []ReplyFile
	// FromOwner marks a reply typed by a person in galaxia (the Integrations view) rather than the
	// captain's turn; SenderID / SenderName say who, for the conversation log.
	FromOwner  bool
	SenderID   string
	SenderName string
}

// isReplyImage reports whether a reply file can go out as an inline image (type and size).
func isReplyImage(f ReplyFile) bool {
	if len(f.Data) == 0 || len(f.Data) > LarkMaxImageBytes {
		return false
	}
	switch http.DetectContentType(f.Data) {
	case "image/png", "image/jpeg", "image/gif", "image/webp", "image/bmp":
		return true
	}
	return false
}

func (m *Manager) replyLark(ctx context.Context, c protocol.Connector, conv protocol.ExternalConversation, in ReplyInput) (protocol.ConnectorReplyResult, error) {
	target := firstNonEmpty(conv.Meta.ReplyToMessageID, conv.Meta.RootMessageID)
	if target == "" {
		return protocol.ConnectorReplyResult{}, errors.New("conversation has no Lark message to reply to")
	}
	api := m.larkAPI(c)
	inThread := conv.Meta.ChatType != "p2p" && conv.Meta.RootMessageID != "" && conv.Meta.RootMessageID != conv.Meta.ReplyToMessageID
	m.clearLarkTyping(ctx, api, conv)

	// Upload media first: images go inline, everything else (or an image Lark refuses) as files.
	var imageKeys []string
	var fileKeys []string
	for _, f := range in.Files {
		if isReplyImage(f) {
			if key, err := api.UploadImage(ctx, f.Data); err == nil {
				imageKeys = append(imageKeys, key)
				continue
			} else {
				m.log.Printf("connector %s: upload image %s: %v (sending as a file)", c.ID, f.Name, err)
			}
		}
		if len(f.Data) > LarkMaxFileBytes {
			return protocol.ConnectorReplyResult{}, fmt.Errorf("%s is larger than the 30 MB Lark file limit", f.Name)
		}
		key, err := api.UploadFile(ctx, firstNonEmpty(f.Name, "file"), f.Data)
		if err != nil {
			return protocol.ConnectorReplyResult{}, fmt.Errorf("upload %s: %w", f.Name, err)
		}
		fileKeys = append(fileKeys, key)
	}

	payloads := LarkReplyPayloads(in.Text, imageKeys...)
	for _, k := range fileKeys {
		b, _ := json.Marshal(map[string]string{"file_key": k})
		payloads = append(payloads, LarkPayload{"file", string(b)})
	}
	var ids []string
	for _, p := range payloads {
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

// clearLarkTyping removes the "Typing" reaction left on the sender's message and forgets it.
func (m *Manager) clearLarkTyping(ctx context.Context, api LarkAPI, conv protocol.ExternalConversation) {
	if conv.Meta.TypingMessageID == "" || conv.Meta.TypingReactionID == "" {
		return
	}
	if err := api.RemoveReaction(ctx, conv.Meta.TypingMessageID, conv.Meta.TypingReactionID); err != nil {
		m.log.Printf("connector %s: clear typing reaction: %v", conv.ConnectorID, err)
	}
	// Clear only the typing fields, and only if they still name this reaction: conv may be a stale
	// copy, and upserting it whole would revert a newer message's reply target and typing state.
	if err := m.deps.Store.ClearConversationTyping(ctx, conv.ID, conv.Meta.TypingMessageID, conv.Meta.TypingReactionID); err != nil {
		m.log.Printf("connector %s: forget typing reaction: %v", conv.ConnectorID, err)
	}
}

// LarkFile downloads an image or file of a message in a Lark conversation, for `galaxia connectors
// file`. key is the image_key or file_key from the turn; messageID defaults to the conversation's
// latest inbound message.
func (m *Manager) LarkFile(ctx context.Context, conversationID, key, messageID string) (LarkResource, error) {
	conv, err := m.deps.Store.GetExternalConversation(ctx, conversationID)
	if err != nil {
		return LarkResource{}, err
	}
	c, err := m.deps.Store.GetConnector(ctx, conv.ConnectorID)
	if err != nil {
		return LarkResource{}, err
	}
	if c.Kind != protocol.ConnectorKindLark {
		return LarkResource{}, errors.New("not a Lark conversation")
	}
	msgID := firstNonEmpty(messageID, conv.Meta.ReplyToMessageID)
	if msgID == "" {
		return LarkResource{}, errors.New("conversation has no Lark message")
	}
	kind := "file"
	if strings.HasPrefix(key, "img_") {
		kind = "image"
	}
	res, err := m.larkAPI(c).Resource(ctx, msgID, key, kind)
	if err != nil {
		return LarkResource{}, err
	}
	if res.MimeType == "" {
		res.MimeType = http.DetectContentType(res.Data)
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
	if c.FirstMessageAt == "" && res.LongConnection {
		msg += " Waiting for the first message: send the bot a message in " + larkCloud(c.Lark.Domain) + "."
	}
	res.Message = msg
	return res
}

func larkCloud(domain string) string {
	if strings.EqualFold(domain, "lark") {
		return "Lark"
	}
	return "Feishu"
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
