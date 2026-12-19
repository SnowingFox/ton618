package turn

import (
	"context"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type fakeMentionStore struct {
	threads []protocol.Thread
	issues  []protocol.Issue
}

func (f fakeMentionStore) GetThreadByIDOrCode(_ context.Context, _ string, ref string) (protocol.Thread, error) {
	for _, th := range f.threads {
		if th.ID == ref || strings.EqualFold(th.Code, ref) {
			return th, nil
		}
	}
	return protocol.Thread{}, db.ErrNotFound
}

func (f fakeMentionStore) ListThreads(_ context.Context, flt db.ThreadFilter) ([]protocol.Thread, error) {
	var out []protocol.Thread
	for _, th := range f.threads {
		if flt.IsCaptain != nil && th.IsCaptain != *flt.IsCaptain {
			continue
		}
		if !threadVisibleTo(th, flt.ViewerUserID) {
			continue
		}
		out = append(out, th)
	}
	return out, nil
}

func (f fakeMentionStore) GetIssue(_ context.Context, _ string, code string) (protocol.Issue, error) {
	for _, iss := range f.issues {
		if strings.EqualFold(iss.Code, code) {
			return iss, nil
		}
	}
	return protocol.Issue{}, db.ErrNotFound
}

func TestParseTypedMentions(t *testing.T) {
	got := ParseTypedMentions("hey @captain:galaxia, look at @thread:TH-74. dup @captain:galaxia mail a@captain:x @issue:TON-57）")
	want := []string{"captain:galaxia", "thread:TH-74", "issue:TON-57"}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for i, tm := range got {
		if tm.Token() != want[i] {
			t.Fatalf("token %d = %q, want %q", i, tm.Token(), want[i])
		}
	}
	pair := ParseTypedMentions("@captain:a,@captain:b; (@thread:TH-1)")
	if len(pair) != 3 || pair[0].Value != "a" || pair[1].Value != "b" || pair[2].Value != "TH-1" {
		t.Fatalf("separators end a token: %+v", pair)
	}
	if ParseTypedMentions("plain @TH-74 and @someone") != nil {
		t.Fatal("unprefixed tokens are not typed mentions")
	}
}

func TestMentionSlugMatchesComposer(t *testing.T) {
	for in, want := range map[string]string{
		"galaxia":          "galaxia",
		"  Captain  Ops ": "captain-ops",
		"Ops / Release!":  "ops-release",
		"运维 Bot":          "运维-bot",
	} {
		if got := mentionSlug(in); got != want {
			t.Fatalf("mentionSlug(%q) = %q, want %q", in, got, want)
		}
	}
}

// Hand-typed tokens resolve to the same attachments the picker would add; tokens already
// attached, unknown ones and private threads the sender can't see are skipped.
func TestResolveTypedMentions(t *testing.T) {
	store := fakeMentionStore{
		threads: []protocol.Thread{
			{ID: "cap-1", Code: "TH-74", Title: "galaxia", IsCaptain: true, Visibility: "workspace"},
			{ID: "th-2", Code: "TH-12", Title: "Docs site", Visibility: "workspace"},
			{ID: "th-3", Code: "TH-99", Title: "Secret", Visibility: "private", CreatedByUserID: "u-other"},
		},
		issues: []protocol.Issue{{ID: "iss-1", Code: "TON-57", Title: "Fix login"}},
	}
	text := "@captain:galaxia and @thread:TH-12, @thread:TH-74 @thread:TH-99 @issue:TON-57 @captain:nobody @thread:TH-1"
	existing := []protocol.TurnAttachment{{ID: "thread:th-2", Kind: "thread", Name: "Docs site", Ref: "TH-12", Token: "thread:TH-12"}}
	got := ResolveTypedMentions(context.Background(), store, "ws", "u-me", text, existing)

	byToken := map[string]protocol.TurnAttachment{}
	for _, att := range got {
		byToken[att.Token] = att
	}
	if len(got) != 3 {
		t.Fatalf("want 3 new attachments, got %+v", got)
	}
	if a := byToken["captain:galaxia"]; a.Kind != "captain" || a.Ref != "TH-74" || a.ID != "captain:cap-1" || a.Name != "galaxia" {
		t.Fatalf("captain: %+v", a)
	}
	// A thread token naming a captain is attached as the captain it is.
	if a := byToken["thread:TH-74"]; a.Kind != "captain" || a.Ref != "TH-74" {
		t.Fatalf("thread token on a captain: %+v", a)
	}
	if a := byToken["issue:TON-57"]; a.Kind != "issue" || a.Ref != "TON-57" {
		t.Fatalf("issue: %+v", a)
	}
	if _, ok := byToken["thread:TH-99"]; ok {
		t.Fatal("a private thread the sender can't see must not resolve")
	}
	if _, ok := byToken["thread:TH-12"]; ok {
		t.Fatal("an attached token is not added twice")
	}
	// The creator of the private thread does see it.
	mine := ResolveTypedMentions(context.Background(), store, "ws", "u-other", "@thread:TH-99", nil)
	if len(mine) != 1 || mine[0].Ref != "TH-99" {
		t.Fatalf("creator should resolve their private thread: %+v", mine)
	}
}

// A system wake on an integration thread (no sender) resolves typed mentions as the chat's last
// sender, never as the captain's owner: the owner's private threads stay out of its prompt.
func TestTypedMentionViewerOnIntegrationThread(t *testing.T) {
	store := newCheckoutTestStore()
	store.threads["int-1"] = protocol.Thread{ID: "int-1", IntegrationBotID: "cap-1", CreatedByUserID: "u-owner"}
	store.threads["plain"] = protocol.Thread{ID: "plain", CreatedByUserID: "u-owner"}
	c := NewCoordinator(store, nil, nil, nil, nil)
	ctx := context.Background()

	if got := c.typedMentionViewer(ctx, store.threads["int-1"], ""); got != "" {
		t.Fatalf("no chat sender yet: want nobody (workspace threads only), got %q", got)
	}
	store.turns["t1"] = protocol.TurnRecord{ID: "t1", ThreadID: "int-1", TurnIndex: 1, UserID: "u-chat"}
	if got := c.typedMentionViewer(ctx, store.threads["int-1"], ""); got != "u-chat" {
		t.Fatalf("system wake: want the last chat sender, got %q", got)
	}
	if got := c.typedMentionViewer(ctx, store.threads["int-1"], "u-sender"); got != "u-sender" {
		t.Fatalf("an explicit sender wins, got %q", got)
	}
	if got := c.typedMentionViewer(ctx, store.threads["plain"], ""); got != "u-owner" {
		t.Fatalf("a plain thread acts for its owner, got %q", got)
	}
}
