package harness_test

import (
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// @-mentioned entities are listed under "Mentioned:" with the CLI command that opens them;
// files keep their @path reference and images/skills stay native.
func TestFormatPromptWithEntityMentions(t *testing.T) {
	got := harness.FormatPromptWithFileAttachments("look at these", []protocol.TurnAttachment{
		{ID: "f", Kind: "mention", Name: "main.go", Path: "server/main.go"},
		{ID: "t", Kind: "thread", Name: "Docs site", Ref: "TH-12"},
		{ID: "i", Kind: "issue", Name: "Fix login", Ref: "TON-57"},
		{ID: "p", Kind: "pr", Name: "ton618#37", Ref: "https://github.com/acme/ton618/pull/37"},
		{ID: "c", Kind: "captain", Name: "Ops", Ref: "TH-74"},
		{ID: "d", Kind: "device", Name: "box-1", Ref: "m-123"},
		{ID: "s", Kind: "skill", Name: "review"},
	})
	for _, want := range []string{
		"look at these",
		"@server/main.go",
		"Mentioned:",
		"- [thread] TH-12 \"Docs site\" — read it with `ton threads show TH-12 --ai` (now: `ton threads peek TH-12`)",
		"- [issue] TON-57 \"Fix login\" — read it with `ton issues show TON-57`",
		"- [pull request] \"ton618#37\" https://github.com/acme/ton618/pull/37",
		"- [captain] TH-74 \"Ops\" — hand it work with `ton threads send TH-74 \"...\"`",
		"- [device] \"box-1\" — `ton devices show m-123`",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("prompt missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "review") {
		t.Fatalf("skill attachments stay native, got:\n%s", got)
	}
}

// Mentions don't count toward the per-turn upload limit.
func TestValidateAttachmentsIgnoresEntityMentions(t *testing.T) {
	var atts []protocol.TurnAttachment
	for i := 0; i < harness.MaxAttachmentsPerTurn+5; i++ {
		atts = append(atts, protocol.TurnAttachment{ID: "t", Kind: "thread", Name: "x", Ref: "TH-1"})
	}
	if err := harness.ValidateAttachments(atts); err != nil {
		t.Fatalf("entity mentions should not hit the upload limit: %v", err)
	}
}
