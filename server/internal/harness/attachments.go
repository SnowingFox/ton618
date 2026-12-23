package harness

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/target"
)

const (
	// MaxAttachmentsPerTurn is the hard upper bound on attachments accepted per turn or steer.
	MaxAttachmentsPerTurn = 10
	// MaxImageAttachmentBytes is the maximum decoded byte size per image attachment (10 MiB).
	MaxImageAttachmentBytes = 10 * 1024 * 1024
	// MaxFileAttachmentBytes is the maximum byte size per uploaded file attachment (95 MiB).
	// Leaves ~5 MB headroom for multipart framing under Cloudflare's 100 MB free-plan request limit.
	MaxFileAttachmentBytes = 95 * 1024 * 1024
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

// ValidateAttachments checks upload attachment count, image MIME types (png/jpeg/gif/webp),
// decoded image sizes (<= 10 MiB), and blob-backed file sizes (<= 95 MiB).
func ValidateAttachments(attachments []protocol.TurnAttachment) error {
	uploadCount := 0
	for i, att := range attachments {
		kind := strings.ToLower(strings.TrimSpace(att.Kind))
		if kind != "skill" && kind != "clipboard" && !IsEntityMention(kind) {
			uploadCount++
			if uploadCount > MaxAttachmentsPerTurn {
				return fmt.Errorf("too many attachments: maximum %d per message, got %d", MaxAttachmentsPerTurn, uploadCount)
			}
		}
		if kind == "file" && att.Size != nil && *att.Size > MaxFileAttachmentBytes {
			label := strings.TrimSpace(att.Name)
			if label == "" {
				label = fmt.Sprintf("#%d", i+1)
			}
			return fmt.Errorf("file attachment %s exceeds maximum size of 95 MB", label)
		}
		if kind != "image" {
			continue
		}
		// Uploaded images are references (a blobId, or a server attachment URL such as
		// /api/threads/{id}/attachments/{attId}), not inline bytes: validate their MIME type and
		// size here. The coordinator hydrates their bytes from blobstore before any harness sees
		// them, so the base64 decoder never runs on a URL.
		if IsImageReference(att) {
			mimeType := strings.ToLower(strings.TrimSpace(att.MimeType))
			if mimeType == "image/jpg" {
				mimeType = "image/jpeg"
			}
			if _, ok := AllowedImageMimeTypes[mimeType]; !ok {
				label := strings.TrimSpace(att.Name)
				if label == "" {
					label = fmt.Sprintf("#%d", i+1)
				}
				return fmt.Errorf("invalid image attachment %s: unsupported image mimeType %q (allowed: image/png, image/jpeg, image/gif, image/webp)", label, mimeType)
			}
			if att.Size != nil && *att.Size > MaxImageAttachmentBytes {
				label := strings.TrimSpace(att.Name)
				if label == "" {
					label = fmt.Sprintf("#%d", i+1)
				}
				return fmt.Errorf("invalid image attachment %s: image size %d bytes exceeds maximum 10 MB (%d bytes)", label, *att.Size, MaxImageAttachmentBytes)
			}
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

// ErrImageNotLoaded is returned when an image attachment has no usable bytes: no inline data
// URL, a URL that was never hydrated from blobstore, or corrupt data.
var ErrImageNotLoaded = errors.New("image could not be loaded; remove it and attach it again")

// IsAttachmentURL reports whether s is a URL rather than inline image data: a browser blob: or
// http(s): URL, or a server attachment path (/api/attachments/{id},
// /api/threads/{id}/attachments/{attId}). These are references, never base64.
func IsAttachmentURL(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" {
		return false
	}
	lower := strings.ToLower(s)
	return strings.HasPrefix(lower, "blob:") ||
		strings.HasPrefix(lower, "http://") ||
		strings.HasPrefix(lower, "https://") ||
		strings.HasPrefix(s, "/")
}

// IsImageReference reports whether an image attachment refers to an uploaded blob (blobId, or a
// server attachment URL) instead of carrying inline data. Such images are hydrated from
// blobstore before a harness sees them.
func IsImageReference(att protocol.TurnAttachment) bool {
	if strings.HasPrefix(strings.TrimSpace(att.DataURL), "data:") {
		return false
	}
	return strings.TrimSpace(att.BlobID) != "" || IsAttachmentURL(att.DataURL)
}

// DecodeImageAttachment extracts and validates the MIME type and raw bytes of an image TurnAttachment.
func DecodeImageAttachment(att protocol.TurnAttachment) (*DecodedImage, error) {
	mimeType := strings.ToLower(strings.TrimSpace(att.MimeType))
	rawData := strings.TrimSpace(att.DataURL)
	if rawData == "" {
		return nil, ErrImageNotLoaded
	}
	if IsAttachmentURL(rawData) {
		// A stored attachment URL or a browser blob: URL reached the decoder without being
		// hydrated from blobstore first. Never decode it as base64.
		return nil, ErrImageNotLoaded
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
			return nil, fmt.Errorf("%w: the image data is corrupt", ErrImageNotLoaded)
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

// IsEntityMention reports whether an attachment kind is an @-mentioned workspace entity
// (thread, issue, PR, captain, person, device or subagent) rather than a file or upload.
func IsEntityMention(kind string) bool {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "thread", "issue", "pr", "captain", "person", "device", "subagent":
		return true
	}
	return false
}

// mentionHint renders one @-mentioned entity as a line that tells the agent what it is and how
// to look at it with the ton CLI.
func mentionHint(att protocol.TurnAttachment) string {
	name := strings.TrimSpace(att.Name)
	ref := strings.TrimSpace(att.Ref)
	quoted := func() string {
		if name == "" || name == ref {
			return ""
		}
		return fmt.Sprintf(" %q", name)
	}
	switch strings.ToLower(strings.TrimSpace(att.Kind)) {
	case "thread":
		if ref == "" {
			return "- [thread]" + quoted()
		}
		return fmt.Sprintf("- [thread] %s%s — read it with `ton threads show %s --ai` (now: `ton threads peek %s`)", ref, quoted(), ref, ref)
	case "captain":
		if ref == "" {
			return "- [captain]" + quoted()
		}
		return fmt.Sprintf("- [captain] %s%s — hand it work with `ton threads send %s \"...\"`", ref, quoted(), ref)
	case "issue":
		if ref == "" {
			return "- [issue]" + quoted()
		}
		return fmt.Sprintf("- [issue] %s%s — read it with `ton issues show %s`", ref, quoted(), ref)
	case "pr":
		if ref == "" {
			return "- [pull request]" + quoted()
		}
		return fmt.Sprintf("- [pull request]%s %s", quoted(), ref)
	case "device":
		if ref == "" {
			return "- [device]" + quoted()
		}
		return fmt.Sprintf("- [device]%s — `ton devices show %s`", quoted(), ref)
	case "subagent":
		return fmt.Sprintf("- [subagent]%s (task %s, launched in this thread)", quoted(), ref)
	case "person":
		if ref == "" {
			return "- [person]" + quoted()
		}
		return fmt.Sprintf("- [person]%s <%s>", quoted(), ref)
	}
	return ""
}

// withMentionToken leads a "Mentioned:" line with the token the message uses for it (TON-186),
// so "@captain:ton618" in the text maps to "- @captain:ton618 → [captain] TH-74 ...".
func withMentionToken(line, token string) string {
	token = strings.TrimPrefix(strings.TrimSpace(token), "@")
	if token == "" || strings.ContainsAny(token, " \t\n") {
		return line
	}
	return "- @" + token + " → " + strings.TrimPrefix(line, "- ")
}

// FormatPromptWithFileAttachments appends `@path` file/mention references to text while leaving
// image and skill attachments to be passed natively by each harness runner. @-mentioned
// workspace entities (threads, issues, PRs, captains, people, devices, subagents) are listed
// under "Mentioned:" with the CLI command that opens each one.
func FormatPromptWithFileAttachments(text string, attachments []protocol.TurnAttachment) string {
	var refs []string
	var mentions []string
	var drivePaths []string
	for _, att := range attachments {
		kind := strings.ToLower(strings.TrimSpace(att.Kind))
		if dp := strings.TrimSpace(att.DrivePath); dp != "" && (kind == "image" || kind == "file") {
			drivePaths = append(drivePaths, dp)
		}
		if kind == "image" || kind == "skill" || kind == "clipboard" || IsSharedRef(kind) {
			continue
		}
		if IsEntityMention(kind) {
			if line := mentionHint(att); line != "" {
				mentions = append(mentions, withMentionToken(line, att.Token))
			}
			continue
		}
		p := strings.TrimSpace(att.Path)
		if p != "" {
			refs = append(refs, "@"+p)
		} else if name := strings.TrimSpace(att.Name); name != "" {
			refs = append(refs, name)
		}
	}
	shared := SharedRefsText(attachments)
	if len(refs) == 0 && len(mentions) == 0 && len(drivePaths) == 0 && shared == "" {
		return text
	}
	out := MessageText(text)
	if len(refs) > 0 {
		if out == "" {
			out = strings.Join(refs, " ")
		} else {
			out += "\n\n" + strings.Join(refs, "\n")
		}
	}
	if shared != "" {
		out = strings.TrimSpace(out + "\n\n" + shared)
	}
	if len(drivePaths) > 0 {
		block := "Saved in Captain Drive: " + strings.Join(drivePaths, ", ")
		if out == "" {
			out = block
		} else {
			out += "\n\n" + block
		}
	}
	if len(mentions) > 0 {
		block := "Mentioned:\n" + strings.Join(mentions, "\n")
		if out == "" {
			out = block
		} else {
			out += "\n\n" + block
		}
	}
	return out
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
// and returns the list of file paths plus an idempotent cleanup function.
func WriteTempImageFiles(attachments []protocol.TurnAttachment) ([]string, func(), error) {
	images, err := ExtractImageAttachments(attachments)
	if err != nil {
		return nil, func() {}, err
	}
	return writeTempImageFilesLocal(images)
}

// WriteTempImageFilesOnTarget materializes decoded image attachments directly onto execTarget
// (local OS temp dir for *target.LocalTarget, or target-side /tmp via ExecStream for Cloud
// sandboxes, paired devices, SSH, and Docker targets) and returns target-side file paths plus an
// idempotent cleanup function (TON-265).
func WriteTempImageFilesOnTarget(ctx context.Context, execTarget target.ExecutionTarget, attachments []protocol.TurnAttachment) ([]string, func(), error) {
	images, err := ExtractImageAttachments(attachments)
	if err != nil {
		return nil, func() {}, err
	}
	if len(images) == 0 {
		return nil, func() {}, nil
	}
	if target.IsHostLocal(execTarget) {
		return writeTempImageFilesLocal(images)
	}
	if execTarget == nil {
		return nil, func() {}, errors.New("execution target is required")
	}

	remoteSubDirs := []string{"ton618-img-" + uuid.NewString()}
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			cleanCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = target.RemoveDirUnder(cleanCtx, execTarget, "/tmp", remoteSubDirs, false)
		})
	}
	paths := make([]string, 0, len(images))
	for i, img := range images {
		ext := AllowedImageMimeTypes[img.MimeType]
		if ext == "" {
			ext = ".png"
		}
		fileName := fmt.Sprintf("image-%02d%s", i+1, ext)
		fp, err := target.WriteFileStreamUnder(ctx, execTarget, "/tmp", remoteSubDirs, fileName, bytes.NewReader(img.Bytes))
		if err != nil {
			cleanup()
			return nil, func() {}, fmt.Errorf("stage temp image %s on target: %w", fileName, err)
		}
		paths = append(paths, fp)
	}
	return paths, cleanup, nil
}

func writeTempImageFilesLocal(images []*DecodedImage) ([]string, func(), error) {
	if len(images) == 0 {
		return nil, func() {}, nil
	}
	dir, err := os.MkdirTemp("", "ton618-img-*")
	if err != nil {
		return nil, func() {}, fmt.Errorf("create temp image dir: %w", err)
	}
	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			_ = os.RemoveAll(dir)
		})
	}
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
