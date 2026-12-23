package harness

import (
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestClipboardIsOnlyPresentation(t *testing.T) {
	marker := protocol.TurnAttachment{Kind: "clipboard", Name: "Clipboard", Ref: "ranges"}
	atts := []protocol.TurnAttachment{marker}
	if got := FormatPromptWithFileAttachments("question\n\noriginal", atts); got != "question\n\noriginal" {
		t.Fatalf("unexpected extra context %q", got)
	}
	for i := 0; i < MaxAttachmentsPerTurn; i++ {
		atts = append(atts, protocol.TurnAttachment{Kind: "file", Name: "notes.md"})
	}
	if err := ValidateAttachments(atts); err != nil {
		t.Fatal(err)
	}
}
