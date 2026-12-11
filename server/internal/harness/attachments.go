package harness

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

const (
	// MaxAttachmentsPerTurn is the hard upper bound on attachments accepted per turn or steer.
	MaxAttachmentsPerTurn = 10
	// MaxImageAttachmentBytes is the maximum decoded byte size per image attachment (10 MiB).
	MaxImageAttachmentBytes = 10 * 1024 * 1024
)

// DecodedImage holds a validated image attachment ready to send to any harness.
type DecodedImage struct {
	Name     string
	MimeType string
	Base64   string
	Bytes    []byte
}

// AllowedImageMimeTypes lists the image MIME types accepted across Claude, Codex, and OpenCode.
var AllowedImageMimeTypes = map[string]string{
	"image/png":  ".png",
	"image/jpeg": ".jpg",
	"image/jpg":  ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

// ValidateAttachments checks upload attachment count, image MIME types (png/jpeg/gif/webp), and decoded image sizes (<= 10 MiB).
func ValidateAttachments(attachments []protocol.TurnAttachment) error {
	uploadCount := 0
	for i, att := range attachments {
		kind := strings.ToLower(strings.TrimSpace(att.Kind))
		if kind != "skill" {
			uploadCount++
			if uploadCount > MaxAttachmentsPerTurn {
				return fmt.Errorf("too many attachments: maximum %d per message, got %d", MaxAttachmentsPerTurn, uploadCount)
			}
		}
		if kind != "image" {
			continue
		}
		if _, err := DecodeImageAttachment(att); err != nil {
			label := strings.TrimSpace(att.Name)
			if label == "" {
				label = fmt.Sprintf("#%d", i+1)
			}
			return fmt.Errorf("invalid image attachment %s: %w", label, err)
		}
	}
	return nil
}

// DecodeImageAttachment extracts and validates the MIME type and raw bytes of an image TurnAttachment.
func DecodeImageAttachment(att protocol.TurnAttachment) (*DecodedImage, error) {
	mimeType := strings.ToLower(strings.TrimSpace(att.MimeType))
	rawData := strings.TrimSpace(att.DataURL)
	if rawData == "" {
		return nil, errors.New("image dataUrl is required")
	}

	b64Payload := rawData
	if strings.HasPrefix(rawData, "data:") {
		comma := strings.IndexByte(rawData, ',')
		if comma < 0 {
			return nil, errors.New("malformed data URL (missing comma separator)")
		}
		header := rawData[len("data:"):comma]
		b64Payload = strings.TrimSpace(rawData[comma+1:])
		if semi := strings.IndexByte(header, ';'); semi >= 0 {
			headerMime := strings.ToLower(strings.TrimSpace(header[:semi]))
			if headerMime != "" {
				mimeType = headerMime
			}
		} else if header != "" {
			mimeType = strings.ToLower(strings.TrimSpace(header))
		}
	}

	if mimeType == "image/jpg" {
		mimeType = "image/jpeg"
	}
	if _, ok := AllowedImageMimeTypes[mimeType]; !ok {
		return nil, fmt.Errorf("unsupported image mimeType %q (allowed: image/png, image/jpeg, image/gif, image/webp)", mimeType)
	}

	cleanedB64 := strings.NewReplacer("\r", "", "\n", "", " ", "", "\t", "").Replace(b64Payload)
	if cleanedB64 == "" {
		return nil, errors.New("empty base64 image payload")
	}
	// Quick pre-check before allocating full decoded slice (base64 expands 3 bytes -> 4 chars).
	if int64(len(cleanedB64)*3/4) > MaxImageAttachmentBytes+4 {
		return nil, fmt.Errorf("image exceeds maximum size of 10 MB")
	}
	decoded, err := base64.StdEncoding.DecodeString(cleanedB64)
	if err != nil {
		decoded, err = base64.RawStdEncoding.DecodeString(cleanedB64)
		if err != nil {
			return nil, fmt.Errorf("invalid base64 image data: %w", err)
		}
	}
	if len(decoded) == 0 {
		return nil, errors.New("empty image payload")
	}
	if int64(len(decoded)) > MaxImageAttachmentBytes {
		return nil, fmt.Errorf("image size %d bytes exceeds maximum 10 MB (%d bytes)", len(decoded), MaxImageAttachmentBytes)
	}

	return &DecodedImage{
		Name:     strings.TrimSpace(att.Name),
		MimeType: mimeType,
		Base64:   base64.StdEncoding.EncodeToString(decoded),
		Bytes:    decoded,
	}, nil
}

// ExtractImageAttachments returns all decoded image attachments from the slice.
func ExtractImageAttachments(attachments []protocol.TurnAttachment) ([]*DecodedImage, error) {
	var out []*DecodedImage
	for _, att := range attachments {
		if strings.ToLower(strings.TrimSpace(att.Kind)) != "image" {
			continue
		}
		img, err := DecodeImageAttachment(att)
		if err != nil {
			return nil, err
		}
		out = append(out, img)
	}
	return out, nil
}

// FormatPromptWithFileAttachments appends `@path` file/mention references to text while leaving
// image and skill attachments to be passed natively by each harness runner.
func FormatPromptWithFileAttachments(text string, attachments []protocol.TurnAttachment) string {
	var refs []string
	for _, att := range attachments {
		kind := strings.ToLower(strings.TrimSpace(att.Kind))
		if kind == "image" || kind == "skill" {
			continue
		}
		p := strings.TrimSpace(att.Path)
		if p != "" {
			refs = append(refs, "@"+p)
		} else if name := strings.TrimSpace(att.Name); name != "" {
			refs = append(refs, name)
		}
	}
	if len(refs) == 0 {
		return text
	}
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return strings.Join(refs, " ")
	}
	return trimmed + "\n\n" + strings.Join(refs, "\n")
}

// BuildClaudeUserContent builds the `message.content` value for Claude stream-json user frames.
// When image attachments are present, it returns a content array containing image blocks
// (`{type:"image", source:{type:"base64", media_type, data}}`) followed by the text block.
// Otherwise it returns the plain text string.
func BuildClaudeUserContent(text string, attachments []protocol.TurnAttachment) (any, error) {
	promptText := FormatPromptWithFileAttachments(text, attachments)
	images, err := ExtractImageAttachments(attachments)
	if err != nil {
		return nil, err
	}
	if len(images) == 0 {
		return promptText, nil
	}
	blocks := make([]map[string]any, 0, len(images)+1)
	for _, img := range images {
		blocks = append(blocks, map[string]any{
			"type": "image",
			"source": map[string]any{
				"type":       "base64",
				"media_type": img.MimeType,
				"data":       img.Base64,
			},
		})
	}
	if strings.TrimSpace(promptText) != "" {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": promptText,
		})
	}
	return blocks, nil
}

// WriteTempImageFiles materializes decoded image attachments into a temporary directory on local disk
// and returns the list of file paths plus a cleanup function.
func WriteTempImageFiles(attachments []protocol.TurnAttachment) ([]string, func(), error) {
	images, err := ExtractImageAttachments(attachments)
	if err != nil {
		return nil, func() {}, err
	}
	if len(images) == 0 {
		return nil, func() {}, nil
	}
	dir, err := os.MkdirTemp("", "ton618-img-*")
	if err != nil {
		return nil, func() {}, fmt.Errorf("create temp image dir: %w", err)
	}
	cleanup := func() { _ = os.RemoveAll(dir) }
	paths := make([]string, 0, len(images))
	for i, img := range images {
		ext := AllowedImageMimeTypes[img.MimeType]
		if ext == "" {
			ext = ".png"
		}
		fp := filepath.Join(dir, fmt.Sprintf("image-%02d%s", i+1, ext))
		if err := os.WriteFile(fp, img.Bytes, 0o600); err != nil {
			cleanup()
			return nil, func() {}, fmt.Errorf("write temp image %s: %w", fp, err)
		}
		paths = append(paths, fp)
	}
	return paths, cleanup, nil
}
