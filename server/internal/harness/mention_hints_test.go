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
		{ID: "p", Kind: "pr", Name: "galaxia#37", Ref: "https://github.com/acme/galaxia/pull/37"},
		{ID: "c", Kind: "captain", Name: "Ops", Ref: "TH-74"},
		{ID: "d", Kind: "device", Name: "box-1", Ref: "m-123"},
		{ID: "s", Kind: "skill", Name: "review"},
	})
	for _, want := range []string{
		"look at these",
		"@server/main.go",
		"Mentioned:",
		"- [thread] TH-12 \"Docs site\" — read it with `galaxia threads show TH-12 --ai` (now: `galaxia threads peek TH-12`)",
		"- [issue] TON-57 \"Fix login\" — read it with `galaxia issues show TON-57`",
		"- [pull request] \"galaxia#37\" https://github.com/acme/galaxia/pull/37",
		"- [captain] TH-74 \"Ops\" — hand it work with `galaxia threads send TH-74 \"...\"`",
		"- [device] \"box-1\" — `galaxia devices show m-123`",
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

// A mention picked in the composer carries its token (TON-186): the hint line leads with it so
// the model maps "@captain:galaxia" in the text to the captain, on turns and on steers alike.
func TestFormatPromptLeadsWithMentionToken(t *testing.T) {
	atts := []protocol.TurnAttachment{
		{ID: "captain:c1", Kind: "captain", Name: "galaxia", Ref: "TH-74", Token: "captain:galaxia"},
		{ID: "thread:t1", Kind: "thread", Name: "Docs site", Ref: "TH-12", Token: "thread:TH-12"},
		{ID: "person:u1", Kind: "person", Name: "Ada", Ref: "ada@example.com", Token: "person:ada"},
		{ID: "mention:f", Kind: "mention", Name: "main.go", Path: "server/main.go", Token: "file:server/main.go"},
	}
	text := "ask @captain:galaxia about @thread:TH-12, cc @person:ada, see @file:server/main.go"
	got := harness.FormatPromptWithFileAttachments(text, atts)
	for _, want := range []string{
		text,
		"- @captain:galaxia → [captain] TH-74 \"galaxia\" — hand it work with `galaxia threads send TH-74 \"...\"`",
		"- @thread:TH-12 → [thread] TH-12 \"Docs site\"",
		"- @person:ada → [person] \"Ada\" <ada@example.com>",
		"@server/main.go",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("prompt missing %q:\n%s", want, got)
		}
	}
	// The steer path builds its content with the same formatter.
	content, err := harness.BuildClaudeUserContent(text, atts)
	if err != nil {
		t.Fatal(err)
	}
	if s, ok := content.(string); !ok || !strings.Contains(s, "- @captain:galaxia → [captain] TH-74") {
		t.Fatalf("steer content missing the captain line: %#v", content)
	}
}
