package db_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

// crewUpdates makes crew turns and their updates for one captain.
type crewUpdates struct {
	t       *testing.T
	store   *db.DB
	captain protocol.Thread
}

func (f crewUpdates) turn(threadID, message string) db.CrewUpdate {
	f.t.Helper()
	tr, err := f.store.CreateTurn(context.Background(), protocol.TurnRecord{ThreadID: threadID, UserMessage: message, Status: protocol.TurnStatusCompleted})
	if err != nil {
		f.t.Fatal(err)
	}
	return db.CrewUpdate{TurnID: tr.ID, TurnIndex: tr.TurnIndex, BotID: f.captain.ID, ThreadID: threadID, Status: "completed", Summary: message}
}

func (f crewUpdates) put(u db.CrewUpdate, want bool) {
	f.t.Helper()
	if pending, err := f.store.PutCrewUpdate(context.Background(), u); err != nil || pending != want {
		f.t.Fatalf("put %q: pending %v, %v, want %v", u.Summary, pending, err, want)
	}
}

func (f crewUpdates) deliver(us ...db.CrewUpdate) error {
	src := &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate}
	for _, u := range us {
		src.Items = append(src.Items, protocol.MessageSourceItem{ThreadID: u.ThreadID, UpdateID: u.TurnID})
	}
	_, err := f.store.EnqueueThreadMessage(context.Background(), protocol.QueuedMessage{ThreadID: f.captain.ID, Message: "[crew update]", Source: src, Held: true}, f.captain.WorkspaceID)
	return err
}

func (f crewUpdates) left(of []db.CrewUpdate, want ...db.CrewUpdate) {
	f.t.Helper()
	ids := func(us []db.CrewUpdate) (out []string) {
		for _, u := range us {
			out = append(out, u.TurnID)
		}
		slices.Sort(out)
		return out
	}
	got, err := f.store.CrewUpdatesLeft(context.Background(), ids(of))
	slices.Sort(got)
	if err != nil || !slices.Equal(got, ids(want)) {
		f.t.Fatalf("left %q, %v, want %q", got, err, ids(want))
	}
}

func newCrewUpdates(t *testing.T) (f crewUpdates, crew, other protocol.Thread) {
	store, th := holdStore(t)
	return crewUpdates{t, store, th}, newWorkstreamRow(t, store, th.WorkspaceID), newWorkstreamRow(t, store, th.WorkspaceID)
}

// The update of a turn arrives once: saved again after a lost answer, taken over by another server, sent
// twice, before and after its delivery.
func TestCrewUpdateArrivesOnce(t *testing.T) {
	f, crew, _ := newCrewUpdates(t)
	ctx := context.Background()
	u := f.turn(crew.ID, "done")
	f.put(u, true)
	f.put(u, true) // the answer was lost
	if left, err := f.store.TakeLeftCrewUpdates(ctx, time.Minute, time.Hour); err != nil || slices.Contains(left, u) {
		t.Fatalf("a fresh update was taken from its server: %+v, %v", left, err)
	}
	if _, err := f.store.Pool().Exec(ctx, `UPDATE crew_updates SET taken_at = taken_at - INTERVAL '2 minutes' WHERE turn_id = $1`, u.TurnID); err != nil {
		t.Fatal(err)
	}
	if left, err := f.store.TakeLeftCrewUpdates(ctx, time.Minute, time.Hour); err != nil || !slices.Contains(left, u) {
		t.Fatalf("left updates = %+v, %v", left, err)
	}
	if err := f.deliver(u); err != nil {
		t.Fatal(err)
	}
	f.put(u, false)
	if err := f.deliver(u); !errors.Is(err, db.ErrCrewUpdateGone) {
		t.Fatalf("a second delivery = %v", err)
	}
	src := &protocol.MessageSource{Kind: protocol.MessageSourceCrewUpdate, Items: []protocol.MessageSourceItem{{UpdateID: u.TurnID}}}
	if _, err := f.store.CreateTurn(ctx, protocol.TurnRecord{ThreadID: f.captain.ID, UserMessage: "[crew update]", Source: src}); !errors.Is(err, db.ErrCrewUpdateGone) {
		t.Fatalf("a second delivery as a turn = %v", err)
	}
}

// A message settles all its updates or none. A delivered one settles those of earlier turns of the same crew
// thread, never of a later turn or of another thread. One that is saved after a later turn's is settled.
func TestCrewUpdatesSettleInTurnOrder(t *testing.T) {
	f, crew, second := newCrewUpdates(t)
	one, two, three, four, other, unsaved := f.turn(crew.ID, "one"), f.turn(crew.ID, "two"), f.turn(crew.ID, "three"), f.turn(crew.ID, "four"), f.turn(second.ID, "other"), f.turn(second.ID, "unsaved")
	f.put(two, true)
	f.put(three, true)
	f.put(four, true)
	f.put(other, true)
	f.put(one, false) // late: the captain gets the later ones
	all := []db.CrewUpdate{one, two, three, four, other}
	if err := f.deliver(other, unsaved); !errors.Is(err, db.ErrCrewUpdateGone) {
		t.Fatalf("with one that is not there = %v", err)
	}
	f.left(all, two, three, four, other)
	if q, _ := f.store.ListThreadQueuedMessages(context.Background(), f.captain.ID); len(q) != 0 {
		t.Fatalf("a refused message was stored: %+v", q)
	}
	if err := f.deliver(three); err != nil {
		t.Fatal(err)
	}
	f.left(all, four, other)
}
