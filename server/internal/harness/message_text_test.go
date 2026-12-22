package harness_test

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// A pasted snippet starts with an indented line (TON-220): the agent must get it as it was sent.
const indentedSnippet = "    if ok:\n\n        run()\n    # end"

func TestPromptWithFileKeepsFirstLineIndentation(t *testing.T) {
	file := []protocol.TurnAttachment{{ID: "f", Kind: "mention", Name: "main.go", Path: "main.go"}}
	for _, tc := range []struct{ name, text, want string }{
		{"indented first line", indentedSnippet, indentedSnippet + "\n\n@main.go"},
		{"blank lines around it", "\n  \r\n" + indentedSnippet + "\n \n", indentedSnippet + "\n\n@main.go"},
		{"a space before a command", " /compact", "/compact\n\n@main.go"},
		{"an indented // comment", "    // note\n    x()", "    // note\n    x()\n\n@main.go"},
		{"an indented /* comment", "\n    /* note */\n    x()", "    /* note */\n    x()\n\n@main.go"},
		{"an indented path", "    /usr/bin/env\n    x", "    /usr/bin/env\n    x\n\n@main.go"},
		{"an indented lone slash", "    / x", "    / x\n\n@main.go"},
		{"a space before a plugin command", " /docs:write-page now", "/docs:write-page now\n\n@main.go"},
		{"only whitespace", " \n\t\n ", "@main.go"},
	} {
		if got := harness.FormatPromptWithFileAttachments(tc.text, file); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Claude Code gets steers from one sender that are still queued as one message.
func TestFoldedSteersKeepFirstLineIndentation(t *testing.T) {
	cli := newSteerQueueCLI(2)
	steerable, active, _ := startSteerQueueTurn(t, cli)
	for i, text := range []string{indentedSnippet, "\n" + indentedSnippet} {
		id := []string{"11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"}[i]
		if _, err := steerable.SteerWithOptions(context.Background(), harness.SteerInput{SteerID: id, Text: text, Origin: "person:a"}); err != nil {
			t.Fatal(err)
		}
	}
	waitSteerQueueTurn(t, active)
	got, _, ok := cli.frameText("22222222-2222-4222-8222-222222222222")
	if want := strings.Join([]string{indentedSnippet, indentedSnippet}, "\n\n"); !ok || got != want {
		t.Fatalf("folded steer = %q, want %q", got, want)
	}
}
