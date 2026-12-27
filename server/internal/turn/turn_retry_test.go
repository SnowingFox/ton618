package turn_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/harness"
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

// Found by TH-2764: a message that somebody adds while the turn starts belongs to that turn. When its agent then refuses to
// start, a retry must not run the first message alone (TON-535).
func TestARetryKeepsWhatWasAddedWhileTheTurnStarted(t *testing.T) {
	for name, added := range map[string]turn.StartTurnInput{
		"nothing":   {},
		"a message": {Message: "Keep all examples", UserID: db.DefaultUserID},
		"a file":    {UserID: db.DefaultUserID, Attachments: []protocol.TurnAttachment{{ID: "f", Kind: "file", Name: "notes.txt", Path: "/tmp/notes.txt"}}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			e := newHoldEnv(t)
			th := e.thread(false)
			store := &slowSettings{DB: e.store, reached: make(chan struct{}), goOn: make(chan struct{})}
			prompts := make(chan string, 4)
			e.wrap = func(harness.Runner) harness.Runner {
				return &fakeRunner{id: protocol.HarnessClaudeCode, run: func(_ context.Context, r harness.TurnRequest, _ harness.Callbacks) (*harness.TurnOutcome, error) {
					prompts <- r.Prompt
					return &harness.TurnOutcome{ErrorCode: harness.BypassPermissionsErrorCode, ErrorMessage: "bypassPermissions mode is disabled by settings"}, nil
				}}
			}
			c := e.serverOn(store)
			old, err := c.StartTurn(ctx, th.ID, turn.StartTurnInput{Message: "Reformat the docs", UserID: db.DefaultUserID})
			if err != nil {
				t.Fatal(err)
			}
			<-store.reached
			more := added.Message != "" || len(added.Attachments) > 0
			if more {
				if res, err := c.SendOrSteer(ctx, th.ID, added); err != nil || res.Steer == nil {
					t.Fatalf("add: %+v, %v", res, err)
				}
			}
			close(store.goOn)
			if err := c.WaitThreadIdle(ctx, th.ID); err != nil {
				t.Fatal(err)
			}
			if first := <-prompts; !strings.Contains(first, "Reformat the docs") || !strings.Contains(first, added.Message) {
				t.Fatalf("first prompt %q", first)
			}
			_, err = c.RetryLastTurn(ctx, th.ID, old.ID, db.DefaultUserID, protocol.Cause{})
			if waitErr := c.WaitThreadIdle(ctx, th.ID); waitErr != nil {
				t.Fatal(waitErr)
			}
			turns, _ := e.store.ListTurns(ctx, th.ID)
			blocks, _ := e.store.ListBlocks(ctx, th.ID)
			if !more {
				if err != nil || len(turns) != 1 || turns[0].ID == old.ID || !strings.Contains(<-prompts, "Reformat the docs") {
					t.Fatalf("retry: %v, turns %+v", err, turns)
				}
				return
			}
			kept := false
			for _, b := range blocks {
				kept = kept || b.Kind == protocol.BlockKindSteer && b.TurnID == old.ID && b.Text == added.Message && len(b.Attachments) == len(added.Attachments)
			}
			if !errors.Is(err, db.ErrTurnHasMore) || len(turns) != 1 || turns[0].ID != old.ID || !kept || len(prompts) != 0 {
				t.Fatalf("retry: %v, turns %+v, blocks %+v", err, turns, blocks)
			}
		})
	}
}
