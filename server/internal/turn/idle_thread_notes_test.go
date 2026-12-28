package turn_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// A message that a thread was told to read with its next turn keeps it, whether it came before the sweep looked or after (TON-610).
func TestAnIdleThreadWithANewMessageStays(t *testing.T) {
	for _, when := range []string{"before selection", "after selection", "ordinary queue", "no new message"} {
		t.Run(when, func(t *testing.T) {
			e := newHoldEnv(t)
			c := e.server()
			th, from := e.thread(false), e.thread(false)
			ctx := context.Background()
			cutoff := time.Now().UTC().AddDate(0, 0, -30)
			if _, err := e.store.Pool().Exec(ctx, "UPDATE threads SET last_activity_at=$2, updated_at=$2 WHERE id=$1", th.ID, cutoff.AddDate(0, 0, -1)); err != nil {
				t.Fatal(err)
			}
			tell := func() {
				t.Helper()
				res, err := c.Tell(ctx, th.ID, turn.StartTurnInput{Message: "Please use the revised figures", UserID: db.DefaultUserID, AutoWake: true, Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: from.ID, NoReply: true}}, turn.TellNoReply)
				if err != nil || res.Queued == nil || res.Queued.Waits != protocol.QueuedWaitsNextTurn {
					t.Fatalf("tell: %+v / %v", res, err)
				}
			}
			count := func() (n int) {
				if err := e.store.Pool().QueryRow(ctx, "SELECT count(*) FROM thread_notes WHERE thread_id=$1 AND read_at IS NULL", th.ID).Scan(&n); err != nil {
					t.Fatal(err)
				}
				return
			}
			if when == "before selection" {
				tell()
			}
			ids, err := e.store.ListIdleThreads(ctx, cutoff, 200)
			if err != nil {
				t.Fatal(err)
			}
			listed := slices.Contains(ids, th.ID)
			if when != "before selection" && !listed {
				t.Fatal("setup: old thread not idle")
			}
			if when == "after selection" {
				tell()
			}
			if when == "ordinary queue" {
				e.hold(c)
				e.keep(c, th.ID, turn.StartTurnInput{UserID: db.DefaultUserID, Message: "Please use the revised figures"})
			}
			before := count()
			if (when == "after selection" || when == "before selection") && before != 1 {
				t.Fatal("new note missing")
			}
			gone, err := e.store.DeleteIdleThread(ctx, th.ID, cutoff)
			after := count()
			t.Logf("listed=%t unread %d -> %d, deleted=%t err=%v", listed, before, after, slices.Contains(gone.Threads, th.ID), err)
			if when == "no new message" {
				if err != nil || !slices.Contains(gone.Threads, th.ID) {
					t.Error("idle control")
				}
				return
			}
			if !errors.Is(err, db.ErrThreadInUse) || after != before {
				t.Error("thread with pending message did not survive")
			}
		})
	}
}
