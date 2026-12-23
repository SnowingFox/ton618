package connectors

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	larkim "github.com/larksuite/oapi-sdk-go/v3/service/im/v1"
)

// Lark media limits from the Open Platform docs: message resources download up to 100 MB,
// image uploads up to 10 MB and file uploads up to 30 MB.
const (
	LarkMaxResourceBytes = 100 << 20
	LarkMaxImageBytes    = 10 << 20
	LarkMaxFileBytes     = 30 << 20
)

// LarkHistoryMessage is one message from a chat's recent history (group context).
type LarkHistoryMessage struct {
	MessageID    string
	SenderID     string
	SenderIDType string // "open_id" | "app_id" | ...
	SenderType   string // "user" | "app"
	// SenderTrust classifies the sender relative to this workspace/bot (populated by
	// larkGroupContext): "member", "non_member", "bot", or "" / "unlinked".
	SenderTrust string
	MsgType     string
	Content     string
	CreateTime  time.Time
}

// LarkResource is a downloaded image or file of a message.
type LarkResource = ChatMedia

// --- SDK implementation of the media, history and reaction calls ---

func (a *sdkLarkAPI) Send(ctx context.Context, receiveIDType, receiveID, msgType, content, key string) (string, error) {
	body := larkim.NewCreateMessageReqBodyBuilder().ReceiveId(receiveID).MsgType(msgType).Content(content)
	if key != "" {
		body.Uuid(key)
	}
	req := larkim.NewCreateMessageReqBuilder().ReceiveIdType(receiveIDType).Body(body.Build()).Build()
	resp, err := a.client.Im.V1.Message.Create(ctx, req)
	if err != nil {
		return "", err
	}
	if !resp.Success() {
		return "", fmt.Errorf("lark send: %s (code %d)", resp.Msg, resp.Code)
	}
	if resp.Data != nil && resp.Data.MessageId != nil {
		return *resp.Data.MessageId, nil
	}
	return "", nil
}

func (a *sdkLarkAPI) RecentMessages(ctx context.Context, chatID string, limit int) ([]LarkHistoryMessage, error) {
	if limit <= 0 {
		limit = 20
	}
	req := larkim.NewListMessageReqBuilder().
		ContainerIdType("chat").
		ContainerId(chatID).
		SortType("ByCreateTimeDesc").
		PageSize(limit).
		Build()
	resp, err := a.client.Im.V1.Message.List(ctx, req)
	if err != nil {
		return nil, err
	}
	if !resp.Success() {
		return nil, fmt.Errorf("lark history: %s (code %d)", resp.Msg, resp.Code)
	}
	var out []LarkHistoryMessage
	if resp.Data == nil {
		return out, nil
	}
	for _, m := range resp.Data.Items {
		if m == nil || (m.Deleted != nil && *m.Deleted) {
			continue
		}
		h := LarkHistoryMessage{MessageID: deref(m.MessageId), MsgType: deref(m.MsgType)}
		if m.Sender != nil {
			h.SenderID = deref(m.Sender.Id)
			h.SenderIDType = deref(m.Sender.IdType)
			h.SenderType = deref(m.Sender.SenderType)
		}
		if m.Body != nil {
			h.Content = deref(m.Body.Content)
		}
		if ms, err := strconv.ParseInt(deref(m.CreateTime), 10, 64); err == nil {
			h.CreateTime = time.UnixMilli(ms).UTC()
		}
		out = append(out, h)
	}
	return out, nil
}

func (a *sdkLarkAPI) Resource(ctx context.Context, messageID, fileKey, kind string) (LarkResource, error) {
	if kind != "image" {
		kind = "file"
	}
	req := larkim.NewGetMessageResourceReqBuilder().MessageId(messageID).FileKey(fileKey).Type(kind).Build()
	resp, err := a.client.Im.V1.MessageResource.Get(ctx, req)
	if err != nil {
		return LarkResource{}, err
	}
	if !resp.Success() {
		return LarkResource{}, fmt.Errorf("lark resource: %s (code %d)", resp.Msg, resp.Code)
	}
	if resp.File == nil {
		return LarkResource{}, errors.New("lark resource: empty body")
	}
	data, err := io.ReadAll(io.LimitReader(resp.File, LarkMaxResourceBytes+1))
	if err != nil {
		return LarkResource{}, err
	}
	if len(data) > LarkMaxResourceBytes {
		return LarkResource{}, errors.New("lark resource is larger than 100 MB")
	}
	out := LarkResource{Data: data, FileName: resp.FileName}
	if resp.ApiResp != nil {
		out.MimeType = strings.TrimSpace(strings.Split(resp.Header.Get("Content-Type"), ";")[0])
	}
	return out, nil
}

func (a *sdkLarkAPI) UploadImage(ctx context.Context, data []byte) (string, error) {
	req := larkim.NewCreateImageReqBuilder().
		Body(larkim.NewCreateImageReqBodyBuilder().ImageType("message").Image(bytes.NewReader(data)).Build()).
		Build()
	resp, err := a.client.Im.V1.Image.Create(ctx, req)
	if err != nil {
		return "", err
	}
	if !resp.Success() {
		return "", fmt.Errorf("lark image upload: %s (code %d)", resp.Msg, resp.Code)
	}
	if resp.Data == nil || resp.Data.ImageKey == nil {
		return "", errors.New("lark image upload returned no image_key")
	}
	return *resp.Data.ImageKey, nil
}

func (a *sdkLarkAPI) UploadFile(ctx context.Context, name string, data []byte) (string, error) {
	req := larkim.NewCreateFileReqBuilder().
		Body(larkim.NewCreateFileReqBodyBuilder().
			FileType(LarkFileType(name)).
			FileName(name).
			File(bytes.NewReader(data)).
			Build()).
		Build()
	resp, err := a.client.Im.V1.File.Create(ctx, req)
	if err != nil {
		return "", err
	}
	if !resp.Success() {
		return "", fmt.Errorf("lark file upload: %s (code %d)", resp.Msg, resp.Code)
	}
	if resp.Data == nil || resp.Data.FileKey == nil {
		return "", errors.New("lark file upload returned no file_key")
	}
	return *resp.Data.FileKey, nil
}

func (a *sdkLarkAPI) AddReaction(ctx context.Context, messageID, emoji string) (string, error) {
	req := larkim.NewCreateMessageReactionReqBuilder().
		MessageId(messageID).
		Body(larkim.NewCreateMessageReactionReqBodyBuilder().
			ReactionType(larkim.NewEmojiBuilder().EmojiType(emoji).Build()).
			Build()).
		Build()
	resp, err := a.client.Im.V1.MessageReaction.Create(ctx, req)
	if err != nil {
		return "", err
	}
	if !resp.Success() {
		return "", fmt.Errorf("lark reaction: %s (code %d)", resp.Msg, resp.Code)
	}
	if resp.Data != nil && resp.Data.ReactionId != nil {
		return *resp.Data.ReactionId, nil
	}
	return "", nil
}

func (a *sdkLarkAPI) RemoveReaction(ctx context.Context, messageID, reactionID string) error {
	req := larkim.NewDeleteMessageReactionReqBuilder().MessageId(messageID).ReactionId(reactionID).Build()
	resp, err := a.client.Im.V1.MessageReaction.Delete(ctx, req)
	if err != nil {
		return err
	}
	if !resp.Success() {
		return fmt.Errorf("lark reaction delete: %s (code %d)", resp.Msg, resp.Code)
	}
	return nil
}

// LarkFileType maps a file name to the upload file_type Lark expects (opus, mp4, pdf, doc, xls,
// ppt, or stream for anything else).
func LarkFileType(name string) string {
	ext := strings.ToLower(name)
	if i := strings.LastIndexByte(ext, '.'); i >= 0 {
		ext = ext[i+1:]
	} else {
		ext = ""
	}
	switch ext {
	case "opus":
		return "opus"
	case "mp4":
		return "mp4"
	case "pdf":
		return "pdf"
	case "doc", "docx":
		return "doc"
	case "xls", "xlsx", "csv":
		return "xls"
	case "ppt", "pptx":
		return "ppt"
	default:
		return "stream"
	}
}

// NopLarkAPI implements every LarkAPI call except BotInfo as a no-op. Fakes that only care about
// a few calls embed it.
type NopLarkAPI struct{}

func (NopLarkAPI) Reply(context.Context, string, string, string, bool, string) (string, error) {
	return "", nil
}
func (NopLarkAPI) Send(context.Context, string, string, string, string, string) (string, error) {
	return "", nil
}
func (NopLarkAPI) ResolveEmails(context.Context, []string) (map[string]string, error) {
	return map[string]string{}, nil
}
func (NopLarkAPI) RecentMessages(context.Context, string, int) ([]LarkHistoryMessage, error) {
	return nil, nil
}
func (NopLarkAPI) Resource(context.Context, string, string, string) (LarkResource, error) {
	return LarkResource{}, errors.New("no resource")
}
func (NopLarkAPI) UploadImage(context.Context, []byte) (string, error)         { return "", nil }
func (NopLarkAPI) UploadFile(context.Context, string, []byte) (string, error)  { return "", nil }
func (NopLarkAPI) AddReaction(context.Context, string, string) (string, error) { return "", nil }
func (NopLarkAPI) RemoveReaction(context.Context, string, string) error        { return nil }
