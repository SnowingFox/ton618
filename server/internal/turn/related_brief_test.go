package turn

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/protocol"
)

func TestWorkspaceCLIBriefTellsAgentsToCheckPeers(t *testing.T) {
	for _, th := range []protocol.Thread{
		{ID: "t-1", Code: "TH-1"},
		{ID: "c-1", Code: "TH-2", CaptainID: "bot-1", Branch: "feat/x", WorktreePath: "/w"},
	} {
		brief := BuildWorkspaceCLIBrief(th, "http://x")
		if lines := strings.Count(brief, "\n") + 1; lines > 10 {
			t.Fatalf("brief must stay <= 10 lines, got %d:\n%s", lines, brief)
		}
		for _, want := range []string{"`galaxia threads related`", "`galaxia threads peek TH-n`", "`galaxia threads tell TH-n"} {
			if !strings.Contains(brief, want) {
				t.Errorf("brief missing %q:\n%s", want, brief)
			}
		}
	}
	captain := BuildCaptainSystemBrief(protocol.Thread{ID: "cap-1", Title: "Ops", IsCaptain: true}, nil, "http://x")
	if !strings.Contains(captain, "`galaxia threads peek <id|TH-n>`") {
		t.Fatalf("captain brief should mention peek:\n%s", captain)
	}
}

func TestFormatRelatedThreadsBrief(t *testing.T) {
	if got := FormatRelatedThreadsBrief(nil, 5); got != "" {
		t.Fatalf("no peers -> empty, got %q", got)
	}
	items := []protocol.RelatedThread{
		{ThreadID: "a", Code: "TH-14", Title: "Auth API", Status: protocol.ThreadStatusRunning, Relations: []string{"fellow crew", "sub-issue TON-9"}, Branch: "galaxia/ton-9"},
		{ThreadID: "b", Code: "TH-15", Title: "Docs", Status: protocol.ThreadStatusAwaitingQuestion, NeedsYou: true, Relations: []string{"fellow crew"}},
		{ThreadID: "c", Code: "TH-3", Title: "Lead", Status: protocol.ThreadStatusIdle, Relations: []string{"captain"}, Branch: "main"},
	}
	got := FormatRelatedThreadsBrief(items, 2)
	want := "## Related threads\n" +
		"- `TH-14` [running] Auth API (fellow crew, sub-issue TON-9) on `galaxia/ton-9`\n" +
		"- `TH-15` [needs you] Docs (fellow crew)\n" +
		"- ... more: `galaxia threads related`\n" +
		"Check before touching the same files: `galaxia threads peek <code>`; coordinate with `galaxia threads tell <code> \"...\"`."
	if got != want {
		t.Fatalf("brief:\n%s\nwant:\n%s", got, want)
	}
	if lines := strings.Count(FormatRelatedThreadsBrief(append(items, items...), relatedBriefMax), "\n") + 1; lines > 8 {
		t.Fatalf("section must stay short, got %d lines", lines)
	}
}

func TestRelatedThreadsSectionOnlyForCrewAndNeverFails(t *testing.T) {
	c := &Coordinator{}
	crew := protocol.Thread{ID: "c-1", CaptainID: "bot-1"}
	if got := c.relatedThreadsSection(context.Background(), crew); got != "" {
		t.Fatalf("no provider -> empty, got %q", got)
	}
	calls := 0
	c.SetRelatedThreadsProvider(func(_ context.Context, th protocol.Thread, limit int) ([]protocol.RelatedThread, error) {
		calls++
		if limit != relatedBriefMax+1 {
			t.Errorf("limit = %d", limit)
		}
		if th.ID == "err" {
			return nil, errors.New("db down")
		}
		return []protocol.RelatedThread{{ThreadID: "x", Code: "TH-9", Title: "Peer", Status: protocol.ThreadStatusRunning, Relations: []string{"fellow crew"}}}, nil
	})
	if got := c.relatedThreadsSection(context.Background(), crew); !strings.Contains(got, "`TH-9` [running] Peer (fellow crew)") {
		t.Fatalf("crew section: %q", got)
	}
	if got := c.relatedThreadsSection(context.Background(), protocol.Thread{ID: "err", CaptainID: "bot-1"}); got != "" {
		t.Fatalf("error -> empty, got %q", got)
	}
	for _, th := range []protocol.Thread{{ID: "solo"}, {ID: "bot-1", IsCaptain: true}} {
		if got := c.relatedThreadsSection(context.Background(), th); got != "" {
			t.Fatalf("%s gets no section, got %q", th.ID, got)
		}
	}
	if calls != 2 {
		t.Fatalf("provider calls = %d, want 2 (crew only)", calls)
	}
}
