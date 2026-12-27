package turn_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/node"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// switchedNodes is one computer that can be off.
type switchedNodes struct {
	stubNodeResolver
	off *atomic.Bool
}

func (n switchedNodes) GetNode(id string) (node.NodeRuntime, bool) {
	if n.off.Load() {
		return nil, false
	}
	return n.stubNodeResolver.GetNode(id)
}

func (n switchedNodes) DefaultNode() (node.NodeRuntime, bool) { return n.GetNode("") }

// The first message of a new thread waits for its computer, longer than other failed starts are tried, and starts once.
func TestFirstMessageWaitsForItsComputer(t *testing.T) {
	for name, src := range map[string]*protocol.MessageSource{
		"of a person":  nil,
		"of a captain": {Kind: protocol.MessageSourceThread, ThreadID: "captain"},
	} {
		t.Run(name, func(t *testing.T) {
			e := newHoldEnv(t)
			ctx := context.Background()
			off := &atomic.Bool{}
			off.Store(true)
			c := e.serverOnNodes(switchedNodes{stubNodeResolver{rt: &stubNodeRuntime{tgt: &stubTarget{}}}, off})
			th := e.thread(false)
			res, why, err := c.StartOrKeep(ctx, th.ID, turn.StartTurnInput{Message: "count the refunds", UserID: db.DefaultUserID, Source: src})
			if err != nil || why != turn.KeptOffline || res.Turn != nil || res.Queued == nil || res.Queued.Held {
				t.Fatalf("first message = %+v, %q, %v, want it stored", res, why, err)
			}
			for range 12 { // other start errors are given up after 5
				c.SweepQueues(ctx)
			}
			e.noneStarted()
			if q := c.QueuedMessages(ctx, th.ID); len(q) != 1 || q[0].Message != "count the refunds" || q[0].StartError != "" {
				t.Fatalf("queue = %+v, want it still waiting", q)
			}
			off.Store(false)
			c.SweepQueues(ctx)
			e.waitStarted()
			c.SweepQueues(ctx)
			e.noneStarted()
			if got := e.messages(th.ID); len(got) != 1 || got[0] != "count the refunds" {
				t.Fatalf("turns = %q", got)
			}
			if q := c.QueuedMessages(ctx, th.ID); len(q) != 0 {
				t.Fatalf("queue = %+v, want it empty", q)
			}
		})
	}
}

// Somebody found the new thread and was faster: the first message waits behind that turn and is not lost.
func TestFirstMessageBehindAnotherTurn(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	th := e.thread(false)
	if _, err := c.StartOrHold(ctx, th.ID, turn.StartTurnInput{Message: "faster", UserID: db.DefaultUserID}); err != nil {
		t.Fatal(err)
	}
	e.waitStarted()
	res, why, err := c.StartOrKeep(ctx, th.ID, turn.StartTurnInput{Message: "first", UserID: db.DefaultUserID})
	if err != nil || why != turn.KeptBehind || res.Queued == nil {
		t.Fatalf("first message = %+v, %q, %v, want it stored", res, why, err)
	}
	e.finish <- struct{}{}
	e.waitStarted()
	if got := e.messages(th.ID); len(got) != 2 || got[1] != "first" {
		t.Fatalf("turns = %q", got)
	}
}

// Anything else is an error, and nothing is stored.
func TestFirstMessageThatCannotBeSentIsNotKept(t *testing.T) {
	e := newHoldEnv(t)
	ctx := context.Background()
	c := e.server()
	th := e.thread(false)
	bad := []protocol.TurnAttachment{{ID: "a", Kind: "image", Name: "a.png", MimeType: "image/png"}}
	res, why, err := c.StartOrKeep(ctx, th.ID, turn.StartTurnInput{Message: "look", UserID: db.DefaultUserID, Attachments: bad})
	if !errors.Is(err, turn.ErrInvalidInput) || why != "" || res.Queued != nil {
		t.Fatalf("first message = %+v, %q, %v", res, why, err)
	}
	if q := c.QueuedMessages(ctx, th.ID); len(q) != 0 || len(e.messages(th.ID)) != 0 {
		t.Fatalf("queue = %+v", q)
	}
}
