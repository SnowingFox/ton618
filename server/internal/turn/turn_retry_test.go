package turn_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// slowSettings holds the first start of a turn while it reads its settings: messages go into it, and its agent isn't there yet.
type slowSettings struct {
	*db.DB
	once          sync.Once
	reached, goOn chan struct{}
}

func (s *slowSettings) ListMCPServersForUser(context.Context, string, string, string) ([]protocol.MCPServer, error) {
	s.once.Do(func() { close(s.reached); <-s.goOn })
	return nil, nil
}

// retryEnv is a thread with a first turn that is done and a second one, "Reformat the docs", that failed: with three messages
// in it that came while it started.
type retryEnv struct {
	*holdEnv
	t       *testing.T
	th      protocol.Thread
	c       *turn.Coordinator
	old     protocol.TurnRecord
	prompts chan harness.TurnRequest
	mu      sync.Mutex
	outcome harness.TurnOutcome // of the turns from now on
}

func (e *retryEnv) set(o harness.TurnOutcome) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.outcome = o
}

func (e *retryEnv) idle() {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := e.c.WaitThreadIdle(ctx, e.th.ID); err != nil {
		e.t.Fatal(err)
	}
}

var refusedToStart = harness.TurnOutcome{ErrorCode: harness.BypassPermissionsErrorCode, ErrorMessage: "bypassPermissions mode is disabled by settings"}

func newRetryEnv(t *testing.T) *retryEnv {
	t.Helper()
	ctx := context.Background()
	e := &retryEnv{holdEnv: newHoldEnv(t), t: t, prompts: make(chan harness.TurnRequest, 8), outcome: refusedToStart}
	e.th = e.thread(false)
	if _, err := e.store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: e.th.ID, UserID: db.DefaultUserID, UserMessage: "first", Status: protocol.TurnStatusCompleted}, nil, nil); err != nil {
		t.Fatal(err)
	}
	store := &slowSettings{DB: e.store, reached: make(chan struct{}), goOn: make(chan struct{})}
	e.wrap = func(harness.Runner) harness.Runner {
		return &fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, r harness.TurnRequest, cb harness.Callbacks) (*harness.TurnOutcome, error) {
			e.prompts <- r
			e.mu.Lock()
			out := e.outcome
			e.mu.Unlock()
			if out.FinalText != "" {
				cb.OnEvent(protocol.StreamEvent{Type: "text_delta", TurnID: r.TurnID, Delta: out.FinalText})
			}
			return &out, nil
		}}
	}
	e.c = e.serverOn(store)
	var err error
	if e.old, err = e.c.StartTurn(ctx, e.th.ID, turn.StartTurnInput{Message: "Reformat the docs", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	<-store.reached
	for _, in := range []turn.StartTurnInput{
		{Message: "Keep all examples", UserID: db.DefaultUserID, ReplyTo: &protocol.TurnReplyRef{TurnID: e.old.ID, SenderName: "Ada", Preview: "Reformat"}},
		{Message: "The tests are green", UserID: db.DefaultUserID, Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: "crew", ThreadCode: "TH-7"}},
		{UserID: db.DefaultUserID, Attachments: []protocol.TurnAttachment{{ID: "f", Kind: "file", Name: "notes.txt", Path: "/tmp/notes.txt"}}},
	} {
		if res, err := e.c.SendOrSteer(ctx, e.th.ID, in); err != nil || res.Steer == nil {
			t.Fatalf("add %+v: %+v, %v", in, res, err)
		}
	}
	close(store.goOn)
	e.idle()
	e.has(<-e.prompts)
	return e
}

// has: the agent got all messages, each once and in their order, and the page shows them in the thread's last turn.
func (e *retryEnv) has(r harness.TurnRequest) {
	e.t.Helper()
	at := -1
	for _, text := range []string{"Reformat the docs", "[Replying to Ada: Reformat]", "Keep all examples", "The tests are green"} {
		i := strings.Index(r.Prompt, text)
		if i <= at || strings.Count(r.Prompt, text) != 1 {
			e.t.Fatalf("%q is at %d, once: %v, in %q", text, i, strings.Count(r.Prompt, text) == 1, r.Prompt)
		}
		at = i
	}
	if len(r.Attachments) != 1 || r.Attachments[0].Name != "notes.txt" {
		e.t.Fatalf("files = %+v", r.Attachments)
	}
	e.idle()
	d, err := e.store.GetThreadDetail(context.Background(), e.th.ID)
	if err != nil {
		e.t.Fatal(err)
	}
	last := d.Turns[len(d.Turns)-1]
	var shown []protocol.ChatBlock
	for _, b := range d.Blocks {
		if b.Kind == protocol.BlockKindSteer {
			shown = append(shown, b)
		}
	}
	if len(d.Turns) != 2 || last.UserMessage != "Reformat the docs" || len(shown) != 3 || slices.ContainsFunc(shown, func(b protocol.ChatBlock) bool { return b.TurnID != last.ID }) ||
		shown[0].Text != "Keep all examples" || !shown[0].FromPerson || shown[0].ReplyTo == nil || shown[0].ReplyTo.TurnID != last.ID ||
		shown[1].Text != "The tests are green" || shown[1].Source == nil || shown[1].Source.ThreadCode != "TH-7" || shown[1].FromPerson ||
		len(shown[2].Attachments) != 1 {
		e.t.Fatalf("turns %+v, messages %+v", d.Turns, shown)
	}
}

// TON-551: somebody's words are in the failed turn, so a retry runs it with all of them. Also the second and the third time.
func TestARetryHasEveryMessageThatWasAdded(t *testing.T) {
	ctx := context.Background()
	as := turn.StartTurnInput{UserID: db.DefaultUserID}
	for name, again := range map[string]func(e *retryEnv, id string) (protocol.TurnRecord, error){
		"by itself": func(e *retryEnv, id string) (protocol.TurnRecord, error) {
			return e.c.RetryLastTurn(ctx, e.th.ID, id, as, false)
		},
		"with Retry": func(e *retryEnv, id string) (protocol.TurnRecord, error) {
			return e.c.RetryLastTurn(ctx, e.th.ID, id, as, true)
		},
		"an old page": func(e *retryEnv, id string) (protocol.TurnRecord, error) {
			return e.c.EditTurn(ctx, e.th.ID, id, "Reformat the docs", as)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			e := newRetryEnv(t)
			id := e.old.ID
			for range 2 {
				next, err := again(e, id)
				if err != nil || next.ID == id || next.TurnIndex != e.old.TurnIndex {
					t.Fatalf("%+v, %v", next, err)
				}
				e.has(<-e.prompts)
				id = next.ID
			}
		})
	}
}

// The agent has worked and then failed. Only a person takes that away, and the messages stay.
func TestOnlyAPersonsRetryDropsTheAgentsWork(t *testing.T) {
	ctx := context.Background()
	as := turn.StartTurnInput{UserID: db.DefaultUserID}
	e := newRetryEnv(t)
	e.set(harness.TurnOutcome{FinalText: "I start", ErrorCode: "provider_error", ErrorMessage: "overloaded"})
	next, err := e.c.RetryLastTurn(ctx, e.th.ID, e.old.ID, as, false)
	if err != nil {
		t.Fatal(err)
	}
	e.has(<-e.prompts)
	if _, err := e.c.RetryLastTurn(ctx, e.th.ID, next.ID, as, false); !errors.Is(err, db.ErrTurnHasMore) {
		t.Fatalf("by itself: %v", err)
	}
	if _, err := e.c.RetryLastTurn(ctx, e.th.ID, next.ID, as, true); err != nil {
		t.Fatal(err)
	}
	e.has(<-e.prompts)
}

// An edit with another text is the person's own decision about the message: it replaces the turn as before.
func TestAnEditIsNoRetry(t *testing.T) {
	e := newRetryEnv(t)
	if _, err := e.c.EditTurn(context.Background(), e.th.ID, e.old.ID, "Only the readme", turn.StartTurnInput{UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	if r := <-e.prompts; !strings.Contains(r.Prompt, "Only the readme") || strings.Contains(r.Prompt, "Keep all examples") {
		t.Fatalf("prompt %q", r.Prompt)
	}
	e.idle()
}

// An older page sends its Retry as an edit. When something newer is in the thread, that would have gone with the old turn.
func TestAnOldPagesRetryTakesNothingNewerAway(t *testing.T) {
	ctx := context.Background()
	e := newRetryEnv(t)
	e.set(harness.TurnOutcome{FinalText: "Done"})
	if _, err := e.c.StartTurn(ctx, e.th.ID, turn.StartTurnInput{Message: "New work", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	<-e.prompts
	e.idle()
	if _, err := e.c.EditTurn(ctx, e.th.ID, e.old.ID, "Reformat the docs", turn.StartTurnInput{UserID: db.DefaultUserID}); !errors.Is(err, db.ErrNotLastTurn) {
		t.Fatalf("edit: %v", err)
	}
	if turns, _ := e.store.ListTurns(ctx, e.th.ID); len(turns) != 3 || turns[2].UserMessage != "New work" {
		t.Fatalf("turns %+v", turns)
	}
}

// raceStore lets something happen right before a turn is stored.
type raceStore struct {
	*db.DB
	once   sync.Once
	before func()
}

func (s *raceStore) StartThreadTurn(ctx context.Context, tr protocol.TurnRecord, queued []string, settings *protocol.Thread) (protocol.TurnRecord, error) {
	s.once.Do(s.before)
	return s.DB.StartThreadTurn(ctx, tr, queued, settings)
}

// Every way to run a message again leaves it where it is when the new turn can't be stored, also when nothing was added to it
// (TH-2784): the computer is away, another server was faster, or turns are held.
func TestARefusedRetryLeavesTheMessage(t *testing.T) {
	ctx := context.Background()
	as := turn.StartTurnInput{UserID: db.DefaultUserID}
	ways := map[string]func(c *turn.Coordinator, old protocol.TurnRecord) (protocol.TurnRecord, error){
		"checkout": func(c *turn.Coordinator, old protocol.TurnRecord) (protocol.TurnRecord, error) {
			return c.RetryCheckout(ctx, old.ThreadID, as)
		},
		"an old page": func(c *turn.Coordinator, old protocol.TurnRecord) (protocol.TurnRecord, error) {
			return c.EditTurn(ctx, old.ThreadID, old.ID, old.UserMessage, as)
		},
		"Retry": func(c *turn.Coordinator, old protocol.TurnRecord) (protocol.TurnRecord, error) {
			return c.RetryLastTurn(ctx, old.ThreadID, old.ID, as, true)
		},
	}
	for name, again := range ways {
		for _, added := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, added %t", name, added), func(t *testing.T) {
				e := newHoldEnv(t)
				failed := func() protocol.TurnRecord {
					t.Helper()
					th := e.thread(false)
					old, err := e.store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: th.ID, UserID: db.DefaultUserID, UserMessage: "Fix it", Status: protocol.TurnStatusRunning}, nil, nil)
					if err != nil {
						t.Fatal(err)
					}
					if added {
						if _, err := e.store.AppendEvent(ctx, th.ID, old.ID, "turn_steered", protocol.StreamEvent{Type: "turn_steered", TurnID: old.ID, SteerID: "s-" + old.ID, Text: "all of it", FromPerson: true}); err != nil {
							t.Fatal(err)
						}
					}
					if old, err = e.store.UpdateTurnStatus(ctx, old.ID, protocol.TurnStatusFailed, turn.ErrorCodeCheckoutFailed, "no", nil); err != nil {
						t.Fatal(err)
					}
					return old
				}
				stays := func(old protocol.TurnRecord, want ...string) {
					t.Helper()
					q, err := e.store.ListThreadQueuedMessages(ctx, old.ThreadID)
					list, _ := e.store.AddedMessages(ctx, old.ThreadID, old.ID)
					if _, gone := e.store.GetTurn(ctx, old.ID); gone != nil || err != nil || len(q) != 0 || (len(list) == 1) != added || !slices.Equal(e.messages(old.ThreadID), want) {
						t.Errorf("turns %q, waiting %+v, added %+v, %v, %v", e.messages(old.ThreadID), q, list, gone, err)
					}
				}

				old := failed()
				if _, err := again(e.serverOnNodes(noNodes{}), old); !errors.Is(err, turn.ErrComputerOffline) {
					t.Errorf("the computer is away: %v", err)
				}
				stays(old, "Fix it")

				old = failed()
				first := e.serverOn(&raceStore{DB: e.store, before: func() {
					if _, err := e.store.StartThreadTurn(ctx, protocol.TurnRecord{ThreadID: old.ThreadID, UserID: db.DefaultUserID, UserMessage: "New work", Status: protocol.TurnStatusCompleted}, nil, nil); err != nil {
						t.Error(err)
					}
				}})
				if _, err := again(first, old); !errors.Is(err, db.ErrNotLastTurn) {
					t.Errorf("another server was faster: %v", err)
				}
				stays(old, "Fix it", "New work")

				old = failed()
				c := e.server()
				e.hold(c)
				rec, err := again(c, old)
				if name == "Retry" || added {
					if !errors.Is(err, db.ErrTurnsHeld) {
						t.Errorf("held: %+v, %v", rec, err)
					}
					stays(old, "Fix it")
					return
				}
				q, qerr := e.store.ListThreadQueuedMessages(ctx, old.ThreadID)
				if err != nil || rec.ID != "" || qerr != nil || len(q) != 1 || q[0].Message != "Fix it" || len(e.messages(old.ThreadID)) != 0 {
					t.Errorf("held: %+v, %v, waiting %+v, turns %q", rec, err, q, e.messages(old.ThreadID))
				}
			})
		}
	}
}

// noNodes: no computer is connected.
type noNodes struct{}

func (noNodes) GetNode(string) (node.NodeRuntime, bool) { return nil, false }
func (noNodes) DefaultNode() (node.NodeRuntime, bool)   { return nil, false }
