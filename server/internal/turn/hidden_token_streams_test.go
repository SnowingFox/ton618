package turn_test

import (
	"context"
	"encoding/json"
	"math/rand"
	"regexp"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

const (
	ownToken    = "ton_tt_0aB1cD2eF3gH4iJ5kL6mN7oP8qR9sT0uV1wX2yZ3aB4c"
	gitHubToken = "ghs_A1b2A1b2A1b2A1b2A1b2A1b2A1b2A1b2A1b2"
)

// streamed is one way in which an agent's text arrives in pieces.
type streamed struct {
	name  string
	piece func(string) protocol.StreamEvent
	// before and end are the events around the pieces.
	before, end []protocol.StreamEvent
	// read returns the text as the stored block has it.
	read func(protocol.ChatBlock) string
	kind protocol.BlockKind
}

func streams() []streamed {
	tool := []protocol.StreamEvent{{Type: "tool_call_started", CallID: "c", ToolName: "Bash"}}
	return []streamed{
		{name: "text", kind: protocol.BlockKindText, read: func(b protocol.ChatBlock) string { return b.Content },
			piece: func(s string) protocol.StreamEvent {
				return protocol.StreamEvent{Type: "text_delta", BlockID: "t1", Delta: s}
			}},
		{name: "text without a block id", kind: protocol.BlockKindText, read: func(b protocol.ChatBlock) string { return b.Content },
			piece: func(s string) protocol.StreamEvent { return protocol.StreamEvent{Type: "text_delta", Delta: s} }},
		{name: "thinking", kind: protocol.BlockKindThinking, read: func(b protocol.ChatBlock) string { return b.Content },
			piece: func(s string) protocol.StreamEvent {
				return protocol.StreamEvent{Type: "thinking_delta", BlockID: "th1", Delta: s}
			}, end: []protocol.StreamEvent{{Type: "thinking_done", BlockID: "th1"}}},
		{name: "tool input", kind: protocol.BlockKindToolCall, before: tool, read: func(b protocol.ChatBlock) string { s, _ := b.Input["_partialInput"].(string); return s },
			piece: func(s string) protocol.StreamEvent {
				return protocol.StreamEvent{Type: "tool_call_delta", CallID: "c", InputDelta: s}
			}},
		{name: "tool output", kind: protocol.BlockKindToolCall, before: tool, read: func(b protocol.ChatBlock) string { s, _ := b.Output.(string); return s },
			piece: func(s string) protocol.StreamEvent {
				return protocol.StreamEvent{Type: "tool_call_delta", CallID: "c", OutputDelta: s}
			}, end: []protocol.StreamEvent{{Type: "tool_call_completed", CallID: "c"}}},
		{name: "task output", kind: protocol.BlockKindTask, before: []protocol.StreamEvent{{Type: "task_started", TaskID: "k", Task: &protocol.BackgroundTask{ID: "k", Title: "build"}}},
			read: func(b protocol.ChatBlock) string { return b.Task.Output },
			piece: func(s string) protocol.StreamEvent {
				return protocol.StreamEvent{Type: "task_updated", TaskID: "k", OutputDelta: s}
			}, end: []protocol.StreamEvent{{Type: "task_completed", TaskID: "k"}}},
	}
}

// seen is everything of a thread that is stored or sent: its events, then its blocks.
func seen(t *testing.T, store *memStore, threadID string) string {
	t.Helper()
	store.mu.Lock()
	defer store.mu.Unlock()
	raw, err := json.Marshal([]any{store.events[threadID], store.blocks[threadID]})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func emitAll(t *testing.T, n *turn.Normalizer, evs ...protocol.StreamEvent) {
	t.Helper()
	for _, ev := range evs {
		if _, err := n.Emit(context.Background(), ev); err != nil {
			t.Fatal(err)
		}
	}
}

func blockOf(t *testing.T, store *memStore, threadID string, kind protocol.BlockKind) protocol.ChatBlock {
	t.Helper()
	store.mu.Lock()
	defer store.mu.Unlock()
	for _, b := range store.blocks[threadID] {
		if b.Kind == kind {
			return b
		}
	}
	t.Fatalf("no %s block", kind)
	return protocol.ChatBlock{}
}

// startOfToken is what can stand before a hidden token: the beginning of it that was sent before the rest came. Six
// characters after the prefix tell nothing.
var startOfToken = regexp.MustCompile(`(t|to|ton|ton_|ton_t|ton_tt|ton_tt_[A-Za-z0-9]{0,6}|g|gh|ghs|ghs_[A-Za-z0-9]{0,6})(\[hidden token\]|\[redacted GitHub token\])`)

func withoutStart(s string) string {
	for {
		out := startOfToken.ReplaceAllString(s, "$2")
		if out == s {
			return s
		}
		s = out // the "t" of "agent" before it looks like one more
	}
}

// A token that arrives in pieces is hidden like one that arrives whole, wherever it is cut.
func TestATokenInPiecesIsHidden(t *testing.T) {
	for _, s := range streams() {
		t.Run(s.name, func(t *testing.T) {
			for token, shown := range map[string]string{ownToken: "[hidden token]", gitHubToken: "[redacted GitHub token]"} {
				for _, cuts := range [][]int{{1}, {3}, {7}, {20}, {len(token) - 1}, {2, 9, 30}} {
					store := newMemStore()
					n := turn.NewNormalizer(store, nil, protocol.Thread{ID: "th"}, "tu", "", "")
					emitAll(t, n, s.before...)
					text, last := "before="+token+" after", 0
					for _, c := range cuts {
						emitAll(t, n, s.piece(text[last:len("before=")+c]))
						last = len("before=") + c
					}
					emitAll(t, n, s.piece(text[last:]))
					emitAll(t, n, s.end...)
					emitAll(t, n, protocol.StreamEvent{Type: "turn_completed"})
					n.FlushDirty(context.Background())
					if got := s.read(blockOf(t, store, "th", s.kind)); withoutStart(got) != "before="+shown+" after" {
						t.Errorf("cut at %v: %q", cuts, got)
					}
					if all := seen(t, store, "th"); strings.Contains(all, token[12:30]) {
						t.Errorf("cut at %v: a part of the token is stored: %s", cuts, all)
					}
				}
			}
		})
	}
}

// recorder keeps the text pieces in the order in which clients get them.
type recorder struct {
	turn.Broadcaster
	mu  sync.Mutex
	evs []protocol.StreamEvent
}

func (r *recorder) BroadcastThreadEvent(rec protocol.ThreadEventRecord) {
	r.mu.Lock()
	r.evs = append(r.evs, rec.Event)
	r.mu.Unlock()
}
func (r *recorder) BroadcastWorkspaceEvent(protocol.WorkspaceEvent) {}

func (r *recorder) all() (out []string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ev := range r.evs {
		out = append(out, ev.Type+":"+ev.Delta+ev.InputDelta+ev.OutputDelta)
	}
	return out
}

// Ordinary text goes out at once and whole, also an end like the "t" of "agent" that a token could begin with.
func TestOrdinaryTextIsNotHeldBack(t *testing.T) {
	for _, s := range streams() {
		r := &recorder{}
		store := newMemStore()
		n := turn.NewNormalizer(store, r, protocol.Thread{ID: "th"}, "tu", "", "")
		n.StoreEveryPiece() // else a tool's input waits a tenth of a second for more (TON-635)
		emitAll(t, n, s.before...)
		before, whole := len(r.all()), ""
		for _, piece := range []string{"The agent", " is still g", "oing on, keys start with ton_sk_", " like ton_sk_ab12cd", "."} {
			emitAll(t, n, s.piece(piece))
			whole += piece
			got := r.all()
			if len(got) == before || !strings.HasSuffix(got[len(got)-1], ":"+piece) {
				t.Fatalf("%s: %q did not go out at once: %q", s.name, piece, got)
			}
		}
		n.FlushDirty(context.Background())
		if got := s.read(blockOf(t, store, "th", s.kind)); got != whole {
			t.Errorf("%s: %q, want %q", s.name, got, whole)
		}
	}
}

// What was sent already can still become a token: the rest of it is hidden.
func TestTheRestOfATokenIsHidden(t *testing.T) {
	r := &recorder{}
	n := turn.NewNormalizer(newMemStore(), r, protocol.Thread{ID: "th"}, "tu", "", "")
	for i := range len(ownToken) {
		emitAll(t, n, protocol.StreamEvent{Type: "text_delta", BlockID: "t1", Delta: ownToken[i : i+1]})
	}
	emitAll(t, n, protocol.StreamEvent{Type: "text_delta", BlockID: "t1", Delta: " ok"})
	if got := n.AccumulatedText(); got != ownToken[:13]+"[hidden token] ok" {
		t.Fatalf("%q", got)
	}
}

// A turn can be stopped inside a token, and a result can be cut there.
func TestATokenThatIsCutOffIsHidden(t *testing.T) {
	for _, s := range streams() {
		for _, k := range []int{7 + 16, 7 + 30, len(ownToken) - 1} {
			store := newMemStore()
			n := turn.NewNormalizer(store, nil, protocol.Thread{ID: "th"}, "tu", "", "")
			emitAll(t, n, s.before...)
			emitAll(t, n, s.piece("it is "+ownToken[:20]), s.piece(ownToken[20:k]), protocol.StreamEvent{Type: "turn_cancelled"})
			n.FlushDirty(context.Background())
			if got := s.read(blockOf(t, store, "th", s.kind)); got != "it is [hidden token]" || strings.Contains(seen(t, store, "th"), ownToken[:14]) {
				t.Errorf("%s, %d characters: %q", s.name, k, got)
			}
		}
	}
}

// Any text in any pieces comes out whole and in order, whatever ends the turn.
func TestNothingIsLostOrReordered(t *testing.T) {
	rnd := rand.New(rand.NewSource(3))
	parts := []string{ownToken, gitHubToken, "ton_", "t", "ton_tt_", "ton_sk_ab12cd", "gh", "ghs_x", " and ", "\n", "日本", "words of an agent", "github_pat_"}
	ends := []protocol.StreamEvent{{Type: "turn_completed"}, {Type: "turn_failed", Message: "no"}, {Type: "turn_cancelled"}, {}}
	for round := range 300 {
		store := newMemStore()
		r := &recorder{}
		n := turn.NewNormalizer(store, r, protocol.Thread{ID: "th"}, "tu", "", "")
		var whole string
		for range 1 + rnd.Intn(6) {
			whole += parts[rnd.Intn(len(parts))]
		}
		for rest := whole; rest != ""; {
			k := 1 + rnd.Intn(len(rest))
			for !utf8.ValidString(rest[:k]) {
				k++
			}
			emitAll(t, n, protocol.StreamEvent{Type: "text_delta", BlockID: "t1", Delta: rest[:k]})
			if rnd.Intn(3) == 0 { // beside the agent
				emitAll(t, n, protocol.StreamEvent{Type: "task_updated", TaskID: "k", LiveActivity: "Working"})
			}
			rest = rest[k:]
		}
		if end := ends[round%len(ends)]; end.Type != "" {
			emitAll(t, n, end)
		} else {
			n.FlushDirty(context.Background())
		}
		want := strings.NewReplacer(ownToken, "[hidden token]", gitHubToken, "[redacted GitHub token]").Replace(whole)
		// Two tokens in a row are one longer run of characters for the first of them.
		if strings.Contains(whole, ownToken+"t") || strings.Contains(whole, ownToken+"g") || strings.Contains(whole, gitHubToken+"t") || strings.Contains(whole, gitHubToken+"g") || strings.Contains(whole, ownToken+"w") || strings.Contains(whole, gitHubToken+"w") {
			continue
		}
		got := blockOf(t, store, "th", protocol.BlockKindText).Content
		if withoutStart(got) != withoutStart(want) {
			t.Fatalf("%q came out as %q", whole, got)
		}
		var sent string
		for _, ev := range r.evs {
			sent += ev.Delta
		}
		if sent != got || n.AccumulatedText() != got {
			t.Fatalf("%q is stored, %q was sent, %q is kept", got, sent, n.AccumulatedText())
		}
	}
}

// What waits is sent before the event that ends its block.
func TestAnOpenEndComesBeforeWhatFollows(t *testing.T) {
	for _, tc := range []struct {
		name string
		next protocol.StreamEvent
	}{
		{"a tool", protocol.StreamEvent{Type: "tool_call_started", CallID: "c", ToolName: "Bash"}},
		{"thinking", protocol.StreamEvent{Type: "thinking_delta", BlockID: "th2", Delta: "hm."}},
		{"another text", protocol.StreamEvent{Type: "text_delta", BlockID: "t2", Delta: "Next."}},
		{"a question", protocol.StreamEvent{Type: "question_requested", QuestionID: "q"}},
		{"a plan", protocol.StreamEvent{Type: "plan_proposed", PlanID: "p", Markdown: "# Do it"}},
		{"the wait for tasks", protocol.StreamEvent{Type: "turn_waiting", WaitingOn: new(int)}},
		{"the end", protocol.StreamEvent{Type: "turn_completed"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &recorder{}
			n := turn.NewNormalizer(newMemStore(), r, protocol.Thread{ID: "th"}, "tu", "", "")
			emitAll(t, n, protocol.StreamEvent{Type: "text_delta", BlockID: "t1", Delta: "see " + ownToken[:17]}, tc.next)
			got := r.all()
			if len(got) != 3 || got[0] != "text_delta:see " || got[1] != "text_delta:"+ownToken[:17] || !strings.HasPrefix(got[2], tc.next.Type) {
				t.Errorf("sent: %q", got)
			}
		})
	}
}

// Tokens in the other texts of an event, and in what subagents write.
func TestTokensInEveryFieldOfAnEvent(t *testing.T) {
	yes := true
	for name, ev := range map[string]protocol.StreamEvent{
		"tool start":    {Type: "tool_call_started", CallID: "c", ToolName: "Bash", Input: map[string]any{"command": "curl -H 'Bearer " + ownToken + "'"}},
		"tool result":   {Type: "tool_call_completed", CallID: "c", Output: map[string]any{"stdout": []any{ownToken}}, Error: "exit 1: " + ownToken, Diff: json.RawMessage(`{"patch":"+` + ownToken + `"}`)},
		"plan":          {Type: "plan_proposed", PlanID: "p", Title: ownToken, Markdown: "use " + ownToken},
		"question":      {Type: "question_requested", QuestionID: "q", Questions: []protocol.QuestionItem{{Prompt: "Is " + ownToken + " right?"}}},
		"approval":      {Type: "approval_requested", ApprovalID: "a", Reason: ownToken, Input: map[string]any{"command": ownToken}},
		"diff":          {Type: "diff_snapshot", BlockID: "d", Files: []protocol.DiffFileSummary{{Path: "a", Patch: "+" + ownToken}}},
		"error":         {Type: "turn_failed", Message: "401 for " + ownToken},
		"retry":         {Type: "turn_retrying", Message: "again with " + ownToken},
		"task start":    {Type: "task_started", TaskID: "k", Task: &protocol.BackgroundTask{ID: "k", Title: ownToken, Prompt: ownToken, Command: ownToken}},
		"task result":   {Type: "task_completed", TaskID: "k", Summary: ownToken, Output: ownToken},
		"subagent text": {Type: "task_updated", TaskID: "k", LiveActivity: "Running " + ownToken, Step: &protocol.ChatBlock{ID: "s", Kind: protocol.BlockKindText, Content: "I see " + ownToken}},
		"subagent text so far": {Type: "task_updated", TaskID: "k", Step: &protocol.ChatBlock{ID: "s", Kind: protocol.BlockKindText, Streaming: &yes,
			Content: "I see " + ownToken[:30]}},
		"subagent tool": {Type: "task_updated", TaskID: "k", Step: &protocol.ChatBlock{ID: "s", Kind: protocol.BlockKindToolCall, Input: map[string]any{"command": ownToken}, Output: ownToken}},
		"another agent's message": {Type: "turn_steered", SteerID: "s", SteerText: "use " + ownToken, Text: "use " + ownToken,
			Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "x"}},
	} {
		t.Run(name, func(t *testing.T) {
			store := newMemStore()
			before, _ := json.Marshal(ev)
			n := turn.NewNormalizer(store, nil, protocol.Thread{ID: "th"}, "tu", "", "")
			emitAll(t, n, ev)
			if all := seen(t, store, "th"); strings.Contains(all, ownToken[7:20]) || !strings.Contains(all, "[hidden token]") {
				t.Errorf("stored: %s", all)
			}
			if after, _ := json.Marshal(ev); string(after) != string(before) {
				t.Errorf("the event of the agent program was changed: %s", after)
			}
		})
	}
}

// The person's own message stays: the agent needs what they pasted.
func TestAPersonsMessageStays(t *testing.T) {
	for _, src := range []*protocol.MessageSource{nil, {Kind: protocol.MessageSourceConnector}, {Kind: protocol.MessageSourceIssueComment, AuthorKind: "user"}} {
		store := newMemStore()
		n := turn.NewNormalizer(store, nil, protocol.Thread{ID: "th"}, "tu", "", "")
		emitAll(t, n, protocol.StreamEvent{Type: "turn_started", UserMessage: ownToken, Source: src},
			protocol.StreamEvent{Type: "turn_steered", SteerID: "s", SteerText: "use " + ownToken, Source: src},
			protocol.StreamEvent{Type: "question_answered", QuestionID: "q", Answers: protocol.QuestionAnswers{"q": ownToken}})
		if n := strings.Count(seen(t, store, "th"), ownToken); n < 4 {
			t.Errorf("source %+v: the message is there %d times", src, n)
		}
	}
}
