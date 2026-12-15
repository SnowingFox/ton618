package harness_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// TON-87: an image whose dataUrl is a URL (a compact /api/threads/... attachment URL, an
// /api/attachments/{id} URL, or a browser blob: URL) must never reach the base64 decoder. The
// decoder refuses it with ErrImageNotLoaded, never "illegal base64 data at input byte N".
func TestDecodeImageAttachmentRejectsURLsClearly(t *testing.T) {
	for _, dataURL := range []string{
		"/api/threads/187211d8-0368-4878-8c48-c4449ed9c2eb/attachments/att-46a69ec7",
		"/api/attachments/att-04eda601-873e-4264-9fc5-d2c42c2a1871",
		"http://127.0.0.1:8618/api/attachments/att-04eda601",
		"https://ton618.ai-skills.sh/api/threads/t1/attachments/a1",
		"blob:http://127.0.0.1:5178/3f2a9c1b-1234-4abc",
		"",
	} {
		_, err := harness.DecodeImageAttachment(protocol.TurnAttachment{
			ID: "a1", Kind: "image", Name: "image.png", MimeType: "image/png", DataURL: dataURL,
		})
		if !errors.Is(err, harness.ErrImageNotLoaded) {
			t.Fatalf("DecodeImageAttachment(%q) = %v, want ErrImageNotLoaded", dataURL, err)
		}
		if strings.Contains(err.Error(), "base64") {
			t.Fatalf("DecodeImageAttachment(%q) leaked a base64 error: %v", dataURL, err)
		}
	}

	// Corrupt inline data is reported as an unloadable image, not a base64 parse error.
	_, err := harness.DecodeImageAttachment(protocol.TurnAttachment{
		Kind: "image", Name: "bad.png", MimeType: "image/png", DataURL: "data:image/png;base64,@@@not-base64@@@",
	})
	if !errors.Is(err, harness.ErrImageNotLoaded) || strings.Contains(err.Error(), "illegal base64") {
		t.Fatalf("corrupt data URL error = %v", err)
	}
}

// A stored or uploaded image travels as a reference and is validated by its metadata; the
// coordinator hydrates its bytes before any harness sees it.
func TestValidateAttachmentsAcceptsImageReferences(t *testing.T) {
	sz := int64(348)
	refs := []protocol.TurnAttachment{
		{ID: "a1", Kind: "image", Name: "image.png", MimeType: "image/png", BlobID: "att-1", Size: &sz},
		{ID: "a2", Kind: "image", Name: "image.png", MimeType: "image/png", DataURL: "/api/threads/t1/attachments/a2"},
		{ID: "a3", Kind: "image", Name: "image.png", MimeType: "image/png", BlobID: "att-3", DataURL: "http://127.0.0.1:8618/api/attachments/att-3"},
	}
	if err := harness.ValidateAttachments(refs); err != nil {
		t.Fatalf("ValidateAttachments(references) = %v", err)
	}
	big := int64(harness.MaxImageAttachmentBytes + 1)
	err := harness.ValidateAttachments([]protocol.TurnAttachment{
		{ID: "a4", Kind: "image", Name: "huge.png", MimeType: "image/png", BlobID: "att-4", Size: &big},
	})
	if err == nil || !strings.Contains(err.Error(), "10 MB") {
		t.Fatalf("oversized reference = %v, want a 10 MB error", err)
	}
	// Building harness content from an unhydrated reference fails clearly, not with base64.
	_, err = harness.BuildClaudeUserContent("describe", refs[1:2])
	if !errors.Is(err, harness.ErrImageNotLoaded) {
		t.Fatalf("BuildClaudeUserContent(unhydrated) = %v, want ErrImageNotLoaded", err)
	}
}

func TestIsAttachmentURL(t *testing.T) {
	for s, want := range map[string]bool{
		"/api/threads/x/attachments/y":                 true,
		"/api/attachments/att-1":                       true,
		"blob:http://127.0.0.1:5178/abc":               true,
		"http://127.0.0.1:8618/api/attachments/att-1":  true,
		"data:image/png;base64,iVBORw0KGgo=":           false,
		"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJ": false,
		"": false,
	} {
		if got := harness.IsAttachmentURL(s); got != want {
			t.Errorf("IsAttachmentURL(%q) = %v, want %v", s, got, want)
		}
	}
}
