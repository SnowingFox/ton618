package db_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/SnowingFox/ton618/server/internal/db"
	"github.com/SnowingFox/ton618/server/internal/protocol"
)

type crewFixture struct {
	t       *testing.T
	store   *db.DB
	captain protocol.Thread
}

func newCrewFixture(t *testing.T, store *db.DB) crewFixture {
	f := crewFixture{t: t, store: store}
	f.captain = f.thread("", protocol.ThreadStatusIdle)
	return f
}

func (f crewFixture) thread(captainID string, status protocol.ThreadStatus) protocol.Thread {
	f.t.Helper()
	th, err := f.store.CreateThread(context.Background(), protocol.Thread{
		WorkspaceID: db.DefaultWorkspaceID, TargetID: db.DefaultLocalTargetID, Cwd: f.t.TempDir(), Title: "batch " + uuid.NewString()[:6],
		TitleSource: "user", Harness: protocol.HarnessClaudeCode, IsCaptain: captainID == "", CaptainID: captainID,
	})
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() { _ = f.store.DeleteThread(context.Background(), th.ID) })
	if status != protocol.ThreadStatusIdle {
		f.set(th, status)
	}
	return th
}

func (f crewFixture) set(th protocol.Thread, status protocol.ThreadStatus) {
	f.t.Helper()
	if err := f.store.UpdateThreadStatus(context.Background(), th.ID, status); err != nil {
		f.t.Fatal(err)
	}
}

// claim takes the captain's due wake and returns "" or its members as "state state".
func (f crewFixture) claim() (string, string) {
	f.t.Helper()
	w, ok, err := f.store.ClaimCrewBatchWake(context.Background(), f.captain.ID)
	if err != nil {
		f.t.Fatal(err)
	}
	if !ok {
		return "", ""
	}
	var states []string
	for _, m := range w.Members {
		states = append(states, m.State)
	}
	return w.BatchID, strings.Join(states, " ")
}

const (
	idle     = protocol.ThreadStatusIdle
	running  = protocol.ThreadStatusRunning
	failed   = protocol.ThreadStatusError
	question = protocol.ThreadStatusAwaitingQuestion
)

// TON-357 review H2: whichever way the last crew stops, the batch owes the captain one wake.
func TestCrewBatchEndsHoweverTheLastCrewStops(t *testing.T) {
	ctx := context.Background()
	store := openTestDB(t)
	for name, tc := range map[string]struct {
		stop func(f crewFixture, th protocol.Thread) error
		want string
	}{
		"finished": {func(f crewFixture, th protocol.Thread) error { return f.store.UpdateThreadStatus(ctx, th.ID, idle) }, "finished"},
		"failed":   {func(f crewFixture, th protocol.Thread) error { return f.store.UpdateThreadStatus(ctx, th.ID, failed) }, "failed"},
		"removed from crew": {func(f crewFixture, th protocol.Thread) error {
			_, err := f.store.SetThreadCaptain(ctx, th.ID, "")
			return err
		}, "released"},
		"handed to another captain": {func(f crewFixture, th protocol.Thread) error {
			_, err := f.store.SetThreadCaptain(ctx, th.ID, f.thread("", idle).ID)
			return err
		}, "released"},
		"archived while it waits": {func(f crewFixture, th protocol.Thread) error {
			cur, err := f.store.GetThread(ctx, th.ID)
			if err != nil {
				return err
			}
			cur.Archived = true
			_, err = f.store.UpdateThread(ctx, cur)
			return err
		}, "archived"},
		"deleted": {func(f crewFixture, th protocol.Thread) error { return f.store.DeleteThread(ctx, th.ID) }, "deleted"},
		"reset after a crash": {func(f crewFixture, th protocol.Thread) error {
			_, err := f.store.ReconcileOrphanedActiveStateForThreads(ctx, []string{th.ID})
			return err
		}, "finished"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newCrewFixture(t, store)
			a, b := f.thread(f.captain.ID, running), f.thread(f.captain.ID, question)
			f.set(a, idle)
			if id, _ := f.claim(); id != "" {
				t.Fatal("a wake while a crew still waits")
			}
			if err := tc.stop(f, b); err != nil {
				t.Fatal(err)
			}
			id, states := f.claim()
			if id == "" || states != "finished "+tc.want {
				t.Fatalf("wake = %q with members %q, want one with %q", id, states, "finished "+tc.want)
			}
			if again, _ := f.claim(); again != "" {
				t.Fatal("the same wake was handed out twice")
			}
		})
	}
}

// TON-357 review H1: a late answer to an earlier batch is not the summary of the next one.
func TestCrewBatchSummaryBelongsToItsOwnBatch(t *testing.T) {
	ctx := context.Background()
	f := newCrewFixture(t, openTestDB(t))
	a := f.thread(f.captain.ID, running)
	first, err := f.store.NoteCrewReport(ctx, f.captain.ID)
	if err != nil || first == "" {
		t.Fatalf("report of the first job: batch %q, %v", first, err)
	}
	f.set(a, idle)
	f.set(a, running) // A separate job on the same crew, before the captain answered.
	if err := f.store.SummarizeCrewBatches(ctx, f.captain.ID, "turn-old", []string{first}); err != nil {
		t.Fatal(err)
	}
	f.set(a, idle)
	second, _ := f.claim()
	if second == "" || second == first {
		t.Fatalf("the second job's wake is for batch %q (first was %q)", second, first)
	}
	if again, _ := f.claim(); again != "" {
		t.Fatal("the summarised batch still owes a wake")
	}
}

// Work that goes on before anyone heard it had ended is the same batch: a question sent as a plain
// message ends the crew's turn, the captain's answer starts it again.
func TestCrewBatchContinuesUntilItIsReported(t *testing.T) {
	ctx := context.Background()
	f := newCrewFixture(t, openTestDB(t))
	a := f.thread(f.captain.ID, running)
	f.set(a, idle)
	f.set(a, running)
	if id, _ := f.claim(); id != "" {
		t.Fatal("a wake while the crew works again")
	}
	f.set(a, idle)
	id, _ := f.claim()
	if id == "" {
		t.Fatal("no wake at the end")
	}
	if err := f.store.ConfirmCrewBatchWake(ctx, id); err != nil {
		t.Fatal(err)
	}
	f.set(a, running)
	f.set(a, idle)
	if next, _ := f.claim(); next == "" || next == id {
		t.Fatalf("work after a delivered wake must be a new batch, got %q", next)
	}
}

// TON-357 review M6: crew that stop at the same moment, and servers that deliver at the same moment,
// still give one wake.
func TestCrewBatchWakeIsClaimedOnce(t *testing.T) {
	ctx := context.Background()
	f := newCrewFixture(t, openTestDB(t))
	var crew []protocol.Thread
	for range 8 {
		crew = append(crew, f.thread(f.captain.ID, running))
	}
	var wg sync.WaitGroup
	for _, th := range crew {
		wg.Go(func() { f.set(th, idle) })
	}
	wg.Wait()
	var claims atomic.Int32
	for range 8 {
		wg.Go(func() {
			if _, ok, err := f.store.ClaimCrewBatchWake(ctx, f.captain.ID); err != nil {
				t.Error(err)
			} else if ok {
				claims.Add(1)
			}
		})
	}
	wg.Wait()
	if n := claims.Load(); n != 1 {
		t.Fatalf("%d servers got the wake, want 1", n)
	}
	var batches int
	if err := f.store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM crew_batches WHERE captain_id = $1`, f.captain.ID).Scan(&batches); err != nil || batches != 1 {
		t.Fatalf("%d batches, %v, want 1", batches, err)
	}
}

func TestCrewBatchLeavesOthersAlone(t *testing.T) {
	ctx := context.Background()
	f := newCrewFixture(t, openTestDB(t))
	a := f.thread(f.captain.ID, running)
	// Deleting a captain while its crew works must not break the crew's own writes.
	if err := f.store.DeleteThread(ctx, f.captain.ID); err != nil {
		t.Fatal(err)
	}
	if err := f.store.UpdateThreadStatus(ctx, a.ID, idle); err != nil {
		t.Fatalf("crew of a deleted captain: %v", err)
	}
	owed, err := f.store.CaptainsOwedCrewWake(ctx)
	if err != nil || strings.Contains(fmt.Sprint(owed), f.captain.ID) {
		t.Fatalf("owed %v, %v", owed, err)
	}
}

// The trigger runs inside every write that starts or stops a crew. Crews of two captains that start,
// stop, move between them and are deleted at once must never deadlock or fail.
func TestCrewBatchTriggerNeverDeadlocks(t *testing.T) {
	ctx := context.Background()
	store := openTestDB(t)
	one, two := newCrewFixture(t, store), newCrewFixture(t, store)
	var wg sync.WaitGroup
	for i := range 12 {
		own, other := one, two
		if i%2 == 1 {
			own, other = two, one
		}
		th := own.thread(own.captain.ID, idle)
		wg.Go(func() {
			for step := range 15 {
				var err error
				switch step % 5 {
				case 0, 3:
					err = store.UpdateThreadStatus(ctx, th.ID, running)
				case 1:
					_, err = store.SetThreadCaptain(ctx, th.ID, other.captain.ID)
				case 2:
					err = store.UpdateThreadStatus(ctx, th.ID, idle)
				case 4:
					_, err = store.SetThreadCaptain(ctx, th.ID, own.captain.ID)
				}
				if err != nil {
					t.Errorf("crew %d step %d: %v", i, step, err)
					return
				}
			}
			if err := store.DeleteThread(ctx, th.ID); err != nil {
				t.Errorf("delete crew %d: %v", i, err)
			}
		})
	}
	wg.Wait()
	for _, f := range []crewFixture{one, two} {
		var open int
		if err := store.Pool().QueryRow(ctx, `SELECT COUNT(*) FROM crew_batches WHERE captain_id = $1 AND finished_at IS NULL`, f.captain.ID).Scan(&open); err != nil || open != 0 {
			t.Fatalf("%d batches still open with nobody working, %v", open, err)
		}
	}
}
