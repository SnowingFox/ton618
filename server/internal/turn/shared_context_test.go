package turn

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestFormatSharedContextLeadsBackToWhatPeopleAskedFor(t *testing.T) {
	captain := protocol.Thread{ID: "cap-1", Code: "TH-5", Title: "captain", IsCaptain: true}
	got := FormatSharedContext(SharedContext{Captain: captain, Asked: []protocol.ChatMessage{{
		Ref: "t-4/s-1", From: "person", Text: "Align the panel\n" + strings.Repeat("字", 5000),
		Attachments: []protocol.TurnAttachment{{Kind: "image"}, {Kind: "image"}, {Kind: "file"}, {Kind: "thread"}},
	}}})
	for _, want := range []string{
		"`TH-5` \"captain\" (id `cap-1`)", "`ton threads chat TH-5`", "`ton threads show TH-5 --blocks", "`ton bots crew TH-5`", "`ton issues list`", "`ton drive ls -r`",
		"This may help your work", "`ton threads chat TH-5 --ref t-4/s-1` (the first 700 of 5016 characters, 2 images, 1 file)", "  > Align the panel\n  > 字", "read that message in full before you start",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	if n := len([]rune(got)); n > 2200 {
		t.Errorf("a long paste makes the section %d characters", n)
	}
	if plain := FormatSharedContext(SharedContext{Captain: captain}); strings.Contains(plain, "The brief is") || !strings.Contains(plain, "ton threads chat TH-5") {
		t.Errorf("without a request of a person:\n%s", plain)
	}
	many := make([]protocol.ChatMessage, 6)
	for i := range many {
		many[i] = protocol.ChatMessage{Ref: string(rune('a' + i)), Text: "x"}
	}
	if got := FormatSharedContext(SharedContext{Captain: captain, Asked: many}); !strings.Contains(got, "(2 earlier:") || strings.Contains(got, "--ref b`") || !strings.Contains(got, "--ref f`") {
		t.Errorf("the newest four of six:\n%s", got)
	}
}

func TestSharedContextIsForCrewOnly(t *testing.T) {
	c := &Coordinator{}
	asked := 0
	c.SetSharedContextProvider(func(_ context.Context, _ protocol.Thread, userID string, _ *protocol.MessageSource) (SharedContext, bool) {
		asked++
		if userID != "u" {
			t.Errorf("asked for %q", userID)
		}
		return SharedContext{Captain: protocol.Thread{ID: "c", Code: "TH-1"}, Asked: []protocol.ChatMessage{{Ref: "t-1", Text: "x"}}}, asked < 3
	})
	for _, th := range []protocol.Thread{{ID: "x"}, {ID: "x", IsCaptain: true, CaptainID: "c"}} {
		if got, note := c.sharedContextSection(t.Context(), th, "u", nil); got+note != "" || asked != 0 {
			t.Fatalf("%+v got %q", th, got+note)
		}
	}
	crew := protocol.Thread{ID: "x", CaptainID: "c"}
	if got, note := c.sharedContextSection(t.Context(), crew, "u", nil); !strings.Contains(got, "## Shared context") || note != "" {
		t.Fatalf("crew got %q, and without a brief the note %q", got, note)
	}
	brief := &protocol.MessageSource{Kind: protocol.MessageSourceThread, Relation: "captain"}
	if _, note := c.sharedContextSection(t.Context(), crew, "u", brief); !strings.Contains(note, "`ton threads chat TH-1 --ref t-1`") || !strings.Contains(note, "Not in the brief:") {
		t.Fatalf("behind the brief: %q", note)
	}
	if got, note := c.sharedContextSection(t.Context(), crew, "u", brief); got+note != "" {
		t.Fatalf("a crew that may not read its captain got %q", got+note)
	}
}
