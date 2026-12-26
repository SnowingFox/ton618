package turn_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
	"github.com/SnowingFox/ton618/server/internal/turn"
)

// One crew update is one wake, whichever turn reads it. A turn reads at most 50 notes besides the one that starts it,
// so behind 50 others the update waits for the next turn, and only that one counts.
func TestACrewUpdateCountsOnceBehindOtherNotes(t *testing.T) {
	for _, others := range []int{49, 50} {
		t.Run(fmt.Sprint(others), func(t *testing.T) {
			ctx := context.Background()
			e := newPayEnv(t)
			put := func(message string, wakes bool, source *protocol.MessageSource) {
				t.Helper()
				if _, err := e.store.PutNote(ctx, db.Note{ThreadID: e.bot.ID, WorkspaceID: e.ws, UserID: e.alice, CausedBy: e.alice, Message: message, Wakes: wakes, Source: source}); err != nil {
					t.Fatal(err)
				}
			}
			told := &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: e.crew.ID}
			put("msg-due", true, told)
			for i := range others {
				put(fmt.Sprintf("other-%d.", i), false, told)
			}
			tr, err := e.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: e.crew.ID, UserID: e.alice, CausedBy: e.alice, UserMessage: "work", Status: protocol.TurnStatusCompleted})
			if err != nil {
				t.Fatal(err)
			}
			put("msg-update", true, &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate, Report: protocol.CrewReportRoutine,
				Items: []protocol.MessageSourceItem{{ThreadID: e.crew.ID, Status: "completed", TurnID: tr.ID}}})
			e.windowOver(e.c)
			id := e.waitStarted()
			e.reads(id, "msg-due", "other-0.")
			first := strings.Contains(e.told(id), "msg-update")
			if n := e.c.AutoWakes(e.bot.ID); first != (others == 49) || (n == 1) != first {
				t.Fatalf("the first turn has the update: %v, %d wakes", first, n)
			}
			e.endTurn(e.c, e.bot.ID)
			if !first {
				e.windowOver(e.c)
				e.reads(e.waitStarted(), "msg-update")
			}
			if n := e.c.AutoWakes(e.bot.ID); n != 1 {
				t.Fatalf("%d wakes for one update", n)
			}
		})
	}
}

// A reminder that waits behind a running turn counts when its own turn starts. One that its route refuses never does.
func TestAQueuedReminderCountsWhenItsTurnStarts(t *testing.T) {
	ctx := context.Background()
	for name, needs := range map[string]bool{"its turn starts": false, "its route refuses it": true} {
		t.Run(name, func(t *testing.T) {
			e := newPayEnv(t)
			e.writes(e.bob, e.bot, "bob at work") // a turn of his takes nothing that acts for Alice
			if needs {
				e.needsPerson()
			}
			if err := e.c.AutoWakeCaptain(ctx, e.bot.ID, "msg-reminder", &protocol.MessageSource{Kind: protocol.MessageSourceFlow}, ""); err != nil {
				t.Fatal(err)
			}
			if n := e.c.AutoWakes(e.bot.ID); n != 0 {
				t.Fatalf("%d wakes counted while it waits", n)
			}
			e.endTurn(e.c, e.bot.ID)
			if needs {
				e.c.DrainThreadQueue(ctx, e.bot.ID)
				e.noneStarted()
			} else {
				e.reads(e.waitStarted(), "msg-reminder")
			}
			if n := e.c.AutoWakes(e.bot.ID); (n == 1) == needs {
				t.Fatalf("%d wakes counted", n)
			}
		})
	}
}

// A server before migration 126 still runs next to this one, and writes what waits for the owner without for_owner.
func TestWhatAnOlderServerWritesStillWaitsForTheOwner(t *testing.T) {
	ctx := context.Background()
	e := newPayEnv(t)
	for id, message := range map[string]string{"-his": "msg-his\n" + turn.WaitedNote, "-plain": "msg-plain"} {
		if _, err := e.store.Pool().Exec(ctx, `INSERT INTO thread_notes (id, thread_id, workspace_id, user_id, message, source) VALUES ($1, $2, $3, $4, $5, '{"kind":"thread","threadCode":"TH-7"}')`,
			e.bot.ID+id, e.bot.ID, e.ws, e.alice, message); err != nil {
			t.Fatal(err)
		}
	}
	if waits, err := e.store.WaitsForOwner(ctx, e.bot.ID); err != nil || len(waits) != 1 || waits[0].ThreadCode != "TH-7" {
		t.Fatalf("Alice sees %+v, %v, want his", waits, err)
	}
	e.budget() // of unknown cause, like both notes
	id := e.waitStarted()
	e.reads(id, "msg-budget", "msg-plain")
	if told := e.told(id); strings.Contains(told, "msg-his") {
		t.Fatalf("a turn that started by itself was told %q", told)
	}
	e.endTurn(e.c, e.bot.ID)
	e.aliceReads("msg-his")
}

// Messages of one thread still become one turn when only one of them counts as a wake, and that turn counts once.
func TestAWakeMergesWithTheMessagesAroundIt(t *testing.T) {
	ctx := context.Background()
	e := newPayEnv(t)
	for i, counts := range []bool{false, true, false} {
		if _, err := e.store.EnqueueThreadMessage(ctx, protocol.QueuedMessage{ThreadID: e.bot.ID, SenderUserID: e.alice, CausedBy: e.alice, Message: fmt.Sprintf("msg-%d", i),
			Source: &protocol.MessageSource{Kind: protocol.MessageSourceThread, ThreadID: e.crew.ID}, Options: &protocol.QueuedTurnOptions{AutoWake: true, CountsAsWake: counts}}, e.ws); err != nil {
			t.Fatal(err)
		}
	}
	e.c.DrainThreadQueue(ctx, e.bot.ID)
	e.reads(e.waitStarted(), "msg-0", "msg-1", "msg-2")
	if n := e.c.AutoWakes(e.bot.ID); n != 1 {
		t.Fatalf("%d wakes", n)
	}
}
